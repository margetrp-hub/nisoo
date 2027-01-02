package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"nisoo-core/internal/textguard"
)

const (
	codexTracesLatestPath      = "/api/v1/traces/codex/latest"
	executionReceiptItemPrefix = "/api/v1/execution-receipts/"
	maxCodexTraceReadBytes     = 2 << 20 // 2 MiB safety cap per JSONL file
)

type traceThinkingStep struct {
	Index     int    `json:"index"`
	Kind      string `json:"kind"` // thinking | tool | result | note
	Title     string `json:"title,omitempty"`
	Text      string `json:"text"`
	Status    string `json:"status,omitempty"`
	Timestamp string `json:"timestamp,omitempty"`
}

type traceToolCallView struct {
	Name     string `json:"name"`
	Target   string `json:"target,omitempty"`
	Status   string `json:"status"`
	Duration string `json:"duration,omitempty"`
	Output   string `json:"output,omitempty"`
}

type codexTraceSummary struct {
	SessionFile      string              `json:"sessionFile"`
	Model            string              `json:"model,omitempty"`
	UpdatedAt        string              `json:"updatedAt,omitempty"`
	ThinkingSteps    []traceThinkingStep `json:"thinkingSteps"`
	ToolCalls        []traceToolCallView `json:"toolCalls"`
	InputTokens      int                 `json:"inputTokens,omitempty"`
	OutputTokens     int                 `json:"outputTokens,omitempty"`
	ReasoningTokens  int                 `json:"reasoningTokens,omitempty"`
	TokenSource      string              `json:"tokenSource"` // subscription | api | local
	Truncated        bool                `json:"truncated,omitempty"`
}

type receiptTraceDetailView struct {
	ReceiptID     string              `json:"receiptId"`
	WorkerRole    string              `json:"workerRole"`
	EngineLabel   string              `json:"engineLabel"`
	TokenSource   string              `json:"tokenSource"`
	State         string              `json:"state"`
	HonestyMark   string              `json:"honestyMark"`
	Waypoints     []string            `json:"waypoints"`
	Summary       string              `json:"summary"`
	Duration      string              `json:"duration,omitempty"`
	Tokens        string              `json:"tokens,omitempty"`
	ThinkingSteps []traceThinkingStep `json:"thinkingSteps"`
	ToolCalls     []traceToolCallView `json:"toolCalls"`
	Diff          string              `json:"diff,omitempty"`
	Output        string              `json:"output,omitempty"`
	CodexSource   string              `json:"codexSource,omitempty"`
}

func resolveCodexSessionsDir() string {
	if custom := strings.TrimSpace(os.Getenv("NISOO_CODEX_SESSIONS_DIR")); custom != "" {
		return filepath.Clean(custom)
	}
	if codexHome := strings.TrimSpace(os.Getenv("CODEX_HOME")); codexHome != "" {
		return filepath.Join(filepath.Clean(codexHome), "sessions")
	}
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return ""
	}
	return filepath.Join(home, ".codex", "sessions")
}

func findLatestCodexSessionFile(rootDir string) (string, time.Time, error) {
	if strings.TrimSpace(rootDir) == "" {
		return "", time.Time{}, os.ErrNotExist
	}
	info, err := os.Stat(rootDir)
	if err != nil || !info.IsDir() {
		return "", time.Time{}, os.ErrNotExist
	}
	var latestPath string
	var latestMod time.Time
	visited := 0
	_ = filepath.WalkDir(rootDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if d.IsDir() {
			return nil
		}
		visited++
		if visited > 1500 {
			return fs.SkipAll
		}
		if !strings.HasSuffix(strings.ToLower(d.Name()), ".jsonl") {
			return nil
		}
		fi, sErr := d.Info()
		if sErr != nil {
			return nil
		}
		if latestPath == "" || fi.ModTime().After(latestMod) {
			latestPath = path
			latestMod = fi.ModTime()
		}
		return nil
	})
	if latestPath == "" {
		return "", time.Time{}, os.ErrNotExist
	}
	return latestPath, latestMod, nil
}

func sanitizeTraceText(raw string, maxRunes int) string {
	_, cleaned, _ := textguard.SanitizeCommandReceipt("", strings.TrimSpace(raw), maxRunes*4)
	return truncateRunes(strings.TrimSpace(cleaned), maxRunes)
}

func parseCodexJSONLFile(filePath string, maxSteps int) (codexTraceSummary, error) {
	if maxSteps <= 0 || maxSteps > 80 {
		maxSteps = 30
	}
	out := codexTraceSummary{
		SessionFile:   filepath.Base(filePath),
		ThinkingSteps: []traceThinkingStep{},
		ToolCalls:     []traceToolCallView{},
		TokenSource:   "subscription",
	}
	f, err := os.Open(filePath)
	if err != nil {
		return out, err
	}
	defer f.Close()
	if fi, sErr := f.Stat(); sErr == nil {
		out.UpdatedAt = fi.ModTime().UTC().Format(time.RFC3339)
		if fi.Size() > maxCodexTraceReadBytes {
			_, _ = f.Seek(fi.Size()-maxCodexTraceReadBytes, 0)
			out.Truncated = true
		}
	}

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 512*1024)
	callIndexByID := map[string]int{}
	stepIdx := 0

	appendThinking := func(kind, title, text, status, ts string) {
		clean := sanitizeTraceText(text, 800)
		if clean == "" {
			return
		}
		stepIdx++
		out.ThinkingSteps = append(out.ThinkingSteps, traceThinkingStep{
			Index:     stepIdx,
			Kind:      kind,
			Title:     truncateRunes(strings.TrimSpace(title), 72),
			Text:      clean,
			Status:    status,
			Timestamp: ts,
		})
	}

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || !strings.HasPrefix(line, "{") {
			continue
		}
		var env map[string]any
		if json.Unmarshal([]byte(line), &env) != nil {
			continue
		}
		ts, _ := env["timestamp"].(string)
		topType, _ := env["type"].(string)
		payload, _ := env["payload"].(map[string]any)
		if payload == nil {
			payload = env
		}
		pType, _ := payload["type"].(string)

		if model, ok := payload["model"].(string); ok && strings.TrimSpace(model) != "" {
			out.Model = strings.TrimSpace(model)
		}

		switch {
		case pType == "reasoning" || topType == "reasoning" || pType == "agent_reasoning":
			// Support Codex summary array (`summary: [{text: "..."}]`) or plain `text`/`reasoning`
			if summaryArr, ok := payload["summary"].([]any); ok {
				for _, entry := range summaryArr {
					if m, ok := entry.(map[string]any); ok {
						if txt, ok := m["text"].(string); ok {
							appendThinking("thinking", "", txt, "verified", ts)
						}
					} else if s, ok := entry.(string); ok {
						appendThinking("thinking", "", s, "verified", ts)
					}
				}
			}
			for _, field := range []string{"text", "reasoning", "thinking"} {
				if txt, ok := payload[field].(string); ok && strings.TrimSpace(txt) != "" {
					appendThinking("thinking", "推理过程", txt, "verified", ts)
				}
			}
		case pType == "function_call" || pType == "custom_tool_call" || pType == "tool_call":
			name, _ := payload["name"].(string)
			callID, _ := payload["call_id"].(string)
			argsStr, _ := payload["arguments"].(string)
			if argsStr == "" {
				if inputStr, ok := payload["input"].(string); ok {
					argsStr = inputStr
				}
			}
			target := extractTraceToolTarget(name, argsStr)
			call := traceToolCallView{
				Name:   firstNonEmpty(strings.TrimSpace(name), "tool"),
				Target: target,
				Status: "running",
			}
			out.ToolCalls = append(out.ToolCalls, call)
			if callID != "" {
				callIndexByID[callID] = len(out.ToolCalls) - 1
			}
		case pType == "function_call_output" || pType == "custom_tool_call_output":
			callID, _ := payload["call_id"].(string)
			rawOut, _ := payload["output"].(string)
			cleanOut := sanitizeTraceText(rawOut, 400)
			if idx, ok := callIndexByID[callID]; ok && idx >= 0 && idx < len(out.ToolCalls) {
				out.ToolCalls[idx].Status = "verified"
				if strings.Contains(strings.ToLower(cleanOut), "error") || strings.Contains(strings.ToLower(cleanOut), "exit code: 1") {
					out.ToolCalls[idx].Status = "failed"
				}
				out.ToolCalls[idx].Output = cleanOut
			}
		case pType == "token_count":
			if info, ok := payload["info"].(map[string]any); ok {
				if total, ok := info["total_token_usage"].(map[string]any); ok {
					out.InputTokens = anyToInt(total["input_tokens"])
					out.OutputTokens = anyToInt(total["output_tokens"])
					out.ReasoningTokens = anyToInt(total["reasoning_output_tokens"])
				}
			}
		}
	}
	if len(out.ThinkingSteps) > maxSteps {
		out.ThinkingSteps = out.ThinkingSteps[len(out.ThinkingSteps)-maxSteps:]
	}
	if len(out.ToolCalls) > maxSteps {
		out.ToolCalls = out.ToolCalls[len(out.ToolCalls)-maxSteps:]
	}
	return out, nil
}

func extractTraceToolTarget(name, args string) string {
	args = strings.TrimSpace(args)
	if args == "" {
		return ""
	}
	var obj map[string]any
	if json.Unmarshal([]byte(args), &obj) == nil {
		for _, k := range []string{"cmd", "command", "path", "file_path", "target", "query", "url"} {
			if v, ok := obj[k].(string); ok && strings.TrimSpace(v) != "" {
				return sanitizeTraceText(v, 160)
			}
		}
	}
	if strings.Contains(strings.ToLower(name), "patch") {
		for _, line := range strings.Split(args, "\n") {
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, "*** Update File:") || strings.HasPrefix(trimmed, "*** Add File:") {
				return sanitizeTraceText(trimmed, 160)
			}
		}
	}
	return sanitizeTraceText(args, 140)
}

func anyToInt(v any) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case int64:
		return int(n)
	default:
		return 0
	}
}

func buildReceiptTraceDetail(rec executionReceiptRecord) receiptTraceDetailView {
	p := rec.Payload
	if p == nil {
		p = map[string]any{}
	}
	workerRole := strings.TrimSpace(strFromAny(p["workerRole"]))
	engineLabel := strings.TrimSpace(strFromAny(p["engineLabel"]))
	if engineLabel == "" {
		engineLabel = strings.TrimSpace(strFromAny(p["agent"]))
	}
	if engineLabel == "" {
		engineLabel = rec.Source
	}
	if workerRole == "" {
		switch strings.ToLower(engineLabel) {
		case "codex", "claude", "dsh":
			workerRole = "工程手"
		case "grok", "browser", "search":
			workerRole = "调研手"
		default:
			if rec.Kind == "diff_card" {
				workerRole = "代码变更"
			} else {
				workerRole = "后台工种"
			}
		}
	}
	tokenSource := strings.TrimSpace(strFromAny(p["tokenSource"]))
	if tokenSource == "" {
		low := strings.ToLower(engineLabel)
		if strings.Contains(low, "codex") || strings.Contains(low, "cli") || strings.Contains(low, "magpie") {
			tokenSource = "subscription"
		} else if strings.Contains(low, "ollama") || strings.Contains(low, "local") {
			tokenSource = "local"
		} else {
			tokenSource = "api"
		}
	}
	summary := firstNonEmpty(
		strings.TrimSpace(strFromAny(p["pipeline"])),
		strings.TrimSpace(strFromAny(p["summary"])),
		strings.TrimSpace(strFromAny(p["filePath"])),
		workerRole+" 执行",
	)
	detail := receiptTraceDetailView{
		ReceiptID:     rec.ID,
		WorkerRole:    workerRole,
		EngineLabel:   engineLabel,
		TokenSource:   tokenSource,
		State:         rec.State,
		HonestyMark:   rec.HonestyMark,
		Waypoints:     rec.Waypoints,
		Summary:       summary,
		Duration:      strings.TrimSpace(strFromAny(p["duration"])),
		Tokens:        strings.TrimSpace(strFromAny(p["tokens"])),
		ThinkingSteps: []traceThinkingStep{},
		ToolCalls:     []traceToolCallView{},
		Diff:          strings.TrimSpace(firstNonEmpty(strFromAny(p["diff"]), strFromAny(p["patch"]))),
		Output:        strings.TrimSpace(strFromAny(p["output"])),
	}

	// Extract thinking steps from payload.thinking / payload.reasoning
	for _, key := range []string{"thinking", "reasoning", "reasoningSteps"} {
		raw, ok := p[key]
		if !ok || raw == nil {
			continue
		}
		switch v := raw.(type) {
		case string:
			if clean := sanitizeTraceText(v, 2400); clean != "" {
				for idx, seg := range strings.Split(clean, "\n\n") {
					seg = strings.TrimSpace(seg)
					if seg == "" {
						continue
					}
					detail.ThinkingSteps = append(detail.ThinkingSteps, traceThinkingStep{
						Index:  len(detail.ThinkingSteps) + 1,
						Kind:   "thinking",
						Title:  "推理段落",
						Text:   seg,
						Status: rec.HonestyMark,
					})
					if idx >= 12 {
						break
					}
				}
			}
		case []any:
			for _, item := range v {
				switch entry := item.(type) {
				case string:
					if clean := sanitizeTraceText(entry, 800); clean != "" {
						detail.ThinkingSteps = append(detail.ThinkingSteps, traceThinkingStep{
							Index:  len(detail.ThinkingSteps) + 1,
							Kind:   "thinking",
							Text:   clean,
							Status: rec.HonestyMark,
						})
					}
				case map[string]any:
					txt := sanitizeTraceText(firstNonEmpty(strFromAny(entry["text"]), strFromAny(entry["content"])), 800)
					if txt != "" {
						detail.ThinkingSteps = append(detail.ThinkingSteps, traceThinkingStep{
							Index:     len(detail.ThinkingSteps) + 1,
							Kind:      firstNonEmpty(strFromAny(entry["kind"]), "thinking"),
							Title:     strFromAny(entry["title"]),
							Text:      txt,
							Status:    firstNonEmpty(strFromAny(entry["status"]), rec.HonestyMark),
							Timestamp: strFromAny(entry["timestamp"]),
						})
					}
				}
			}
		}
	}

	// Extract toolCalls if attached
	if rawCalls, ok := p["toolCalls"].([]any); ok {
		for _, item := range rawCalls {
			if m, ok := item.(map[string]any); ok {
				detail.ToolCalls = append(detail.ToolCalls, traceToolCallView{
					Name:     firstNonEmpty(strFromAny(m["name"]), "tool"),
					Target:   sanitizeTraceText(strFromAny(m["target"]), 180),
					Status:   firstNonEmpty(strFromAny(m["status"]), rec.HonestyMark),
					Duration: strFromAny(m["duration"]),
					Output:   sanitizeTraceText(strFromAny(m["output"]), 400),
				})
			}
		}
	}

	// Optionally enrich with linked Codex CLI JSONL session file when explicitly attached and safe
	if codexFile := strings.TrimSpace(strFromAny(p["codexSessionFile"])); codexFile != "" {
		baseDir := resolveCodexSessionsDir()
		if baseDir != "" {
			cleaned := filepath.Clean(codexFile)
			rel, rErr := filepath.Rel(baseDir, cleaned)
			if rErr == nil && !strings.HasPrefix(rel, "..") && strings.HasSuffix(strings.ToLower(cleaned), ".jsonl") {
				if parsed, pErr := parseCodexJSONLFile(cleaned, 24); pErr == nil {
					detail.CodexSource = parsed.SessionFile
					if len(detail.ThinkingSteps) == 0 {
						detail.ThinkingSteps = parsed.ThinkingSteps
					}
					if len(detail.ToolCalls) == 0 {
						detail.ToolCalls = parsed.ToolCalls
					}
				}
			}
		}
	}
	return detail
}

func strFromAny(v any) string {
	s, _ := v.(string)
	return s
}

func (a *AgentRuntime) handleCodexTracesLatest(w http.ResponseWriter, r *http.Request) error {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		return mgmtMethodNotAllowed()
	}
	dir := resolveCodexSessionsDir()
	filePath, _, err := findLatestCodexSessionFile(dir)
	if err != nil {
		mgmtWriteData(w, http.StatusOK, map[string]any{
			"available": false,
			"sessionsDir": dir,
			"trace":     nil,
		})
		return nil
	}
	parsed, err := parseCodexJSONLFile(filePath, 30)
	if err != nil {
		return err
	}
	mgmtWriteData(w, http.StatusOK, map[string]any{
		"available":   true,
		"sessionsDir": dir,
		"trace":       parsed,
	})
	return nil
}

func (a *AgentRuntime) handleExecutionReceiptSubroute(w http.ResponseWriter, r *http.Request, path string) error {
	w.Header().Set("Cache-Control", "no-store")
	rest := strings.TrimPrefix(path, executionReceiptItemPrefix)
	if strings.HasSuffix(rest, "/trace") {
		if r.Method != http.MethodGet {
			return mgmtMethodNotAllowed()
		}
		id, err := parseCorePathID(strings.TrimSuffix(rest, "/trace"))
		if err != nil {
			return err
		}
		rec, err := a.getExecutionReceipt(r.Context(), id)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) || strings.Contains(err.Error(), "no rows") {
				return mgmtNotFound("execution receipt")
			}
			return err
		}
		mgmtWriteData(w, http.StatusOK, buildReceiptTraceDetail(rec))
		return nil
	}
	if strings.HasSuffix(rest, "/rerun") {
		if r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		id, err := parseCorePathID(strings.TrimSuffix(rest, "/rerun"))
		if err != nil {
			return err
		}
		orig, err := a.getExecutionReceipt(r.Context(), id)
		if err != nil {
			return mgmtNotFound("execution receipt")
		}
		var body struct {
			OverrideEngine  string `json:"overrideEngine"`
			OverrideTokenID string `json:"overrideTokenId"`
			Note            string `json:"note"`
		}
		if r.ContentLength > 0 {
			_, _ = decodeCoreObject(r, coreFieldSet("overrideEngine", "overrideTokenId", "note"), "rerun receipt", &body)
		}
		nextPayload := map[string]any{}
		for k, v := range orig.Payload {
			nextPayload[k] = v
		}
		nextPayload["rerunOf"] = orig.ID
		if eng := strings.TrimSpace(body.OverrideEngine); eng != "" {
			nextPayload["engineLabel"] = truncateRunes(eng, 64)
		}
		if tok := strings.TrimSpace(body.OverrideTokenID); tok != "" {
			nextPayload["overrideTokenId"] = truncateRunes(tok, 64)
		}
		if note := strings.TrimSpace(body.Note); note != "" {
			nextPayload["rerunNote"] = truncateRunes(note, 240)
		}
		nextPayload["thinking"] = []string{
			"已收到单步重跑请求（原回执 " + orig.ID + "），准备按指定引擎重新执行。",
		}
		evID, _ := randomID("rerun")
		created, err := a.upsertExecutionReceipt(r.Context(), executionReceiptRecord{
			WorkspaceID: orig.WorkspaceID,
			SessionID:   orig.SessionID,
			WorkID:      orig.WorkID,
			RunID:       orig.RunID,
			Source:      orig.Source,
			EventID:     evID,
			Seq:         orig.Seq + 1,
			Kind:        orig.Kind,
			State:       "running",
			Payload:     nextPayload,
		})
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusCreated, created)
		return nil
	}
	return mgmtNotFound("execution receipt route")
}

// sortStringsStable avoids unused import issues when needed elsewhere.
var _ = sort.Strings
