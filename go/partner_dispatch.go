package main

// Partner dispatch: she (the companion persona) is the single entry point;
// partner Bots behind bot2api-compatible endpoints do the work. A partner is
// one endpoint instance (one base URL + model), because bot2api's model field
// selects a platform, not a specific account — two Muse partners are two
// endpoints, never two accounts stuffed into one pool by nisoo.
//
// Registry comes from NISOO_PARTNERS_JSON (inline) or NISOO_PARTNERS_FILE:
//   [{"id":"muse-a","name":"Muse A","baseUrl":"http://127.0.0.1:9101",
//     "model":"muse-spark","apiKeyEnv":"NISOO_PARTNER_MUSE_A_KEY",
//     "capabilities":["code","research"],"simulated":true}]
// API keys are read from the named environment variable at call time and are
// never logged or returned. Ledger rows reuse swarm_delegations; duration,
// usage and attempts ride in result_summary as JSON.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

const partnerHTTPTimeout = 180 * time.Second

const (
	partnersPath         = "/api/v1/partners"
	partnersDispatchPath = "/api/v1/partners/dispatch"
	partnersBatchPath    = "/api/v1/partners/dispatch/batch"
	partnersDecidePath   = "/api/v1/partners/decide"
	partnersLedgerPath   = "/api/v1/partners/ledger"
)

type partnerConfig struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	BaseURL      string   `json:"baseUrl"`
	Model        string   `json:"model"`
	APIKeyEnv    string   `json:"apiKeyEnv,omitempty"`
	Capabilities []string `json:"capabilities,omitempty"`
	Simulated    bool     `json:"simulated,omitempty"`
}

type partnerView struct {
	partnerConfig
	Available bool   `json:"available"`
	Detail    string `json:"detail,omitempty"`
	InFlight  int    `json:"inFlight"`
}

var partnerInFlight = struct {
	sync.Mutex
	m map[string]int
}{m: map[string]int{}}

func partnerLoadRegistry() ([]partnerConfig, error) {
	raw := strings.TrimSpace(os.Getenv("NISOO_PARTNERS_JSON"))
	if raw == "" {
		if path := strings.TrimSpace(os.Getenv("NISOO_PARTNERS_FILE")); path != "" {
			data, err := os.ReadFile(path)
			if err != nil {
				return nil, err
			}
			raw = strings.TrimSpace(string(data))
		}
	}
	if raw == "" {
		// Single-endpoint convenience: one bot2api gateway as one partner.
		if base := strings.TrimSpace(os.Getenv("NISOO_BOT2API_BASE_URL")); base != "" {
			if err := validatePartnerBaseURL(base); err != nil {
				return nil, err
			}
			return []partnerConfig{{
				ID: "bot2api", Name: "bot2api 伙伴", BaseURL: strings.TrimRight(base, "/"),
				Model:     firstNonEmpty(strings.TrimSpace(os.Getenv("NISOO_BOT2API_MODEL")), "muse-spark"),
				APIKeyEnv: "NISOO_BOT2API_API_KEY",
			}}, nil
		}
		return nil, nil
	}
	var partners []partnerConfig
	if err := json.Unmarshal([]byte(raw), &partners); err != nil {
		return nil, fmt.Errorf("partner registry: %w", err)
	}
	for i := range partners {
		partners[i].BaseURL = strings.TrimRight(strings.TrimSpace(partners[i].BaseURL), "/")
		if partners[i].Model == "" {
			partners[i].Model = "muse-spark"
		}
		if partners[i].Name == "" {
			partners[i].Name = partners[i].ID
		}
		if err := validatePartnerBaseURL(partners[i].BaseURL); err != nil {
			return nil, err
		}
	}
	return partners, nil
}

func partnerHTTPClient() *http.Client {
	return partnerHardenedClient()
}

func partnerRequest(ctx context.Context, p partnerConfig, method, path string, body []byte) (*http.Response, error) {
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, p.BaseURL+path, reader)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if p.APIKeyEnv != "" {
		if key := os.Getenv(p.APIKeyEnv); key != "" {
			req.Header.Set("Authorization", "Bearer "+key)
		}
	}
	return partnerHTTPClient().Do(req)
}

// partnerProbe discovers a partner via bot2api's GET /v1/models.
func partnerProbe(ctx context.Context, p partnerConfig) partnerView {
	view := partnerView{partnerConfig: p}
	partnerInFlight.Lock()
	view.InFlight = partnerInFlight.m[p.ID]
	partnerInFlight.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	resp, err := partnerRequest(ctx, p, http.MethodGet, "/v1/models", nil)
	if err != nil {
		view.Detail = "unreachable: " + truncateRunes(err.Error(), 160)
		return view
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		view.Detail = fmt.Sprintf("models probe HTTP %d", resp.StatusCode)
		return view
	}
	var payload struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		view.Detail = "models probe: invalid JSON"
		return view
	}
	for _, m := range payload.Data {
		if m.ID == p.Model {
			view.Available = true
			view.Detail = fmt.Sprintf("%d models, %s present", len(payload.Data), p.Model)
			return view
		}
	}
	view.Detail = fmt.Sprintf("%d models, %s absent", len(payload.Data), p.Model)
	return view
}

func (a *AgentRuntime) handlePartners(w http.ResponseWriter, r *http.Request) error {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		return mgmtMethodNotAllowed()
	}
	partners, err := partnerLoadRegistry()
	if err != nil {
		return coreInvalid(err.Error())
	}
	views := make([]partnerView, len(partners))
	var wg sync.WaitGroup
	for i, p := range partners {
		wg.Add(1)
		go func(i int, p partnerConfig) {
			defer wg.Done()
			views[i] = partnerProbe(r.Context(), p)
		}(i, p)
	}
	wg.Wait()
	mgmtWriteData(w, http.StatusOK, map[string]any{"partners": views})
	return nil
}

type partnerDispatchRequest struct {
	Goal       string `json:"goal"`
	Context    string `json:"context"`
	PartnerID  string `json:"partnerId"`
	Capability string `json:"capability"`
	PersonaID  string `json:"personaId"`
	Stream     bool   `json:"stream"`
	// Mode: "propose" (default, read-only: partner returns text/proposal,
	// nisoo executes nothing) or "write" (partner may cause side effects;
	// timeout then means unknown, never auto-redispatch).
	Mode           string `json:"mode,omitempty"`
	IdempotencyKey string `json:"idempotencyKey,omitempty"`
}

type partnerAttempt struct {
	PartnerID  string `json:"partnerId"`
	OK         bool   `json:"ok"`
	DurationMs int64  `json:"durationMs"`
	Error      string `json:"error,omitempty"`
}

type partnerDispatchResult struct {
	DelegationID string           `json:"delegationId"`
	PartnerID    string           `json:"partnerId,omitempty"`
	PartnerName  string           `json:"partnerName,omitempty"`
	Simulated    bool             `json:"simulated,omitempty"`
	SelectionWhy string           `json:"selectionWhy"`
	State        string           `json:"state"`
	Result       string           `json:"result,omitempty"`
	Summary      string           `json:"summary,omitempty"`
	Usage        map[string]any   `json:"usage,omitempty"`
	Model        string           `json:"model,omitempty"`
	DurationMs   int64            `json:"durationMs"`
	StreamChunks int              `json:"streamChunks,omitempty"`
	Mode         string           `json:"mode,omitempty"`
	ResultHash   string           `json:"resultHash,omitempty"`
	Attempts     []partnerAttempt `json:"attempts"`
	Error        string           `json:"error,omitempty"`
}

// selectPartners orders candidates: explicit partner first; otherwise
// capability match, then fewest in-flight, then registry order. The reason
// string is returned so the user can see why she picked that partner.
func selectPartners(partners []partnerConfig, req partnerDispatchRequest) ([]partnerConfig, string) {
	if req.PartnerID != "" {
		for _, p := range partners {
			if p.ID == req.PartnerID {
				rest := []partnerConfig{}
				for _, q := range partners {
					if q.ID != p.ID {
						rest = append(rest, q)
					}
				}
				return append([]partnerConfig{p}, rest...), "用户手动指定 " + p.Name + "，失败时按注册顺序改派"
			}
		}
		return nil, "指定伙伴不存在: " + req.PartnerID
	}
	type scored struct {
		p     partnerConfig
		score int
		idx   int
	}
	partnerInFlight.Lock()
	defer partnerInFlight.Unlock()
	var list []scored
	for i, p := range partners {
		score := -partnerInFlight.m[p.ID] * 10
		if req.Capability != "" {
			for _, c := range p.Capabilities {
				if c == req.Capability {
					score += 100
				}
			}
		}
		list = append(list, scored{p, score, i})
	}
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].score != list[j].score {
			return list[i].score > list[j].score
		}
		return list[i].idx < list[j].idx
	})
	out := make([]partnerConfig, len(list))
	for i, s := range list {
		out[i] = s.p
	}
	why := "按在途最少优先"
	if req.Capability != "" {
		why = "能力匹配「" + req.Capability + "」优先，其次在途最少"
	}
	if len(out) > 0 {
		why += "，首选 " + out[0].Name
	}
	return out, why
}

// partnerWireMessage is one OpenAI-compatible chat message sent to a partner.
type partnerWireMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// partnerChat calls bot2api's OpenAI-compatible POST /v1/chat/completions.
// She assembles the dispatch context; the partner only sees the task brief.
func partnerChat(ctx context.Context, p partnerConfig, persona, goal, contextHint string, stream bool) (string, map[string]any, int, error) {
	brief := "你是 nisoo 的伙伴 Bot，由陪伴角色「" + persona + "」派单。只完成下面这一单，结论先行，简洁可核查。默认只产出结果文本/提案，不要声称已执行任何写操作，落地由用户批准后决定。\n任务：" + goal
	if strings.TrimSpace(contextHint) != "" {
		brief += "\n背景：" + contextHint
	}
	return partnerChatMessages(ctx, p, []partnerWireMessage{
		{Role: "system", Content: "你是被派单的伙伴 Bot，交付结果给派单的陪伴角色汇总。"},
		{Role: "user", Content: brief},
	}, stream)
}

// partnerChatMessages is the shared transport under dispatch and partner
// chats: same hardened request channel, same SSE aggregation, but the caller
// assembles the full multi-turn message list (direct chat sends the raw
// conversation, group chat sends a labelled transcript).
func partnerChatMessages(ctx context.Context, p partnerConfig, messages []partnerWireMessage, stream bool) (string, map[string]any, int, error) {
	payload, _ := json.Marshal(map[string]any{
		"model":    p.Model,
		"stream":   stream,
		"messages": messages,
	})
	partnerInFlight.Lock()
	partnerInFlight.m[p.ID]++
	partnerInFlight.Unlock()
	defer func() {
		partnerInFlight.Lock()
		partnerInFlight.m[p.ID]--
		partnerInFlight.Unlock()
	}()
	resp, err := partnerRequest(ctx, p, http.MethodPost, "/v1/chat/completions", payload)
	if err != nil {
		return "", nil, 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		return "", nil, 0, fmt.Errorf("partner HTTP %d: %s", resp.StatusCode, truncateRunes(strings.TrimSpace(string(data)), 300))
	}
	if stream {
		var sb strings.Builder
		var usage map[string]any
		chunks := 0
		scanner := bufio.NewScanner(resp.Body)
		scanner.Buffer(make([]byte, 64<<10), 1<<20)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if !strings.HasPrefix(line, "data:") {
				continue
			}
			data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			if data == "[DONE]" {
				break
			}
			var chunk struct {
				Choices []struct {
					Delta struct {
						Content string `json:"content"`
					} `json:"delta"`
				} `json:"choices"`
				Usage map[string]any `json:"usage"`
				Error *struct {
					Message string `json:"message"`
				} `json:"error"`
			}
			if json.Unmarshal([]byte(data), &chunk) != nil {
				continue
			}
			if chunk.Error != nil {
				return "", nil, chunks, errors.New(chunk.Error.Message)
			}
			for _, c := range chunk.Choices {
				if c.Delta.Content != "" {
					sb.WriteString(c.Delta.Content)
					chunks++
				}
			}
			if chunk.Usage != nil {
				usage = chunk.Usage
			}
		}
		if err := scanner.Err(); err != nil {
			return "", nil, chunks, err
		}
		if sb.Len() == 0 {
			return "", nil, chunks, errors.New("partner stream returned no content")
		}
		return sb.String(), usage, chunks, nil
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return "", nil, 0, err
	}
	var completion struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Usage map[string]any `json:"usage"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(data, &completion); err != nil {
		return "", nil, 0, fmt.Errorf("partner response: %w", err)
	}
	if completion.Error != nil {
		return "", nil, 0, errors.New(completion.Error.Message)
	}
	if len(completion.Choices) == 0 || strings.TrimSpace(completion.Choices[0].Message.Content) == "" {
		return "", nil, 0, errors.New("partner returned no content")
	}
	return completion.Choices[0].Message.Content, completion.Usage, 0, nil
}

func (a *AgentRuntime) dispatchToPartner(ctx context.Context, req partnerDispatchRequest) partnerDispatchResult {
	if err := validatePartnerBrief(req); err != nil {
		return partnerDispatchResult{State: "failed", Error: err.Error()}
	}
	return a.dispatchIdempotentPersistent(ctx, req.IdempotencyKey, func() partnerDispatchResult {
		return a.dispatchToPartnerOnce(ctx, req)
	})
}

func (a *AgentRuntime) dispatchToPartnerOnce(ctx context.Context, req partnerDispatchRequest) partnerDispatchResult {
	start := time.Now()
	persona := firstNonEmpty(strings.TrimSpace(req.PersonaID), "她")
	mode := firstNonEmpty(strings.TrimSpace(req.Mode), "propose")
	result := partnerDispatchResult{State: "failed", Mode: mode}
	partners, err := partnerLoadRegistry()
	if err != nil || len(partners) == 0 {
		result.Error = "伙伴注册表为空：设置 NISOO_PARTNERS_JSON/FILE 或 NISOO_BOT2API_BASE_URL"
		if err != nil {
			result.Error = err.Error()
		}
		return result
	}
	candidates, why := selectPartners(partners, req)
	result.SelectionWhy = why
	if len(candidates) == 0 {
		result.Error = why
		return result
	}
	rec, _ := a.upsertSwarmDelegation(ctx, swarmDelegationRecord{
		FromAgent: persona, ToAgent: candidates[0].ID,
		Goal: truncateRunes(req.Goal, 500), State: "running",
	})
	result.DelegationID = rec.DelegationID

	var lastErr error
	for _, p := range candidates {
		attemptStart := time.Now()
		content, usage, chunks, callErr := partnerChat(ctx, p, persona, req.Goal, req.Context, req.Stream)
		attempt := partnerAttempt{PartnerID: p.ID, OK: callErr == nil, DurationMs: time.Since(attemptStart).Milliseconds()}
		if callErr != nil {
			attempt.Error = truncateRunes(callErr.Error(), 300)
			lastErr = callErr
		}
		result.Attempts = append(result.Attempts, attempt)
		if callErr != nil {
			if mode == "write" && partnerCallTimedOut(callErr) {
				// Timeout != not executed. A write-class task may already
				// have landed; redispatching could double-execute. Park it
				// as unknown for human verification instead.
				result.PartnerID = p.ID
				result.PartnerName = p.Name
				result.State = "unknown"
				break
			}
			continue // 只读/提案单失败改派下一位伙伴
		}
		result.PartnerID = p.ID
		result.PartnerName = p.Name
		result.Simulated = p.Simulated
		result.Result = content
		result.Usage = usage
		result.Model = p.Model
		result.StreamChunks = chunks
		result.State = "awaiting_decision"
		result.ResultHash = partnerResultHash(content)
		first := strings.TrimSpace(strings.SplitN(content, "\n", 2)[0])
		result.Summary = persona + "：这单我派给了 " + p.Name + "，它交回来了。结论是「" + truncateRunes(first, 120) + "」。你批准我就记账落地，打回我让它重做或换一位。"
		break
	}
	result.DurationMs = time.Since(start).Milliseconds()
	if result.State == "unknown" {
		result.Error = "写类任务超时，结果未知（可能已执行），未自动改派，需人工核查: " + truncateRunes(lastErr.Error(), 300)
	} else if result.State != "awaiting_decision" && lastErr != nil {
		result.Error = truncateRunes(lastErr.Error(), 400)
	}
	ledger, _ := json.Marshal(map[string]any{
		"partnerId": result.PartnerID, "model": result.Model, "simulated": result.Simulated,
		"selectionWhy": result.SelectionWhy, "durationMs": result.DurationMs,
		"usage": result.Usage, "attempts": result.Attempts,
		"summary": result.Summary, "result": truncateRunes(result.Result, 2000),
		"mode": mode, "resultHash": result.ResultHash, "idempotencyKey": req.IdempotencyKey,
	})
	rec.ToAgent = firstNonEmpty(result.PartnerID, candidates[0].ID)
	// swarm_delegations.state has a CHECK constraint; map our decision-gate
	// states onto its vocabulary (awaiting_decision -> waiting_human).
	rec.State = map[string]string{"awaiting_decision": "waiting_human", "failed": "failed", "unknown": "unknown_after_crash"}[result.State]
	if rec.State == "" {
		rec.State = "failed"
	}
	rec.ResultSummary = truncateRunes(string(ledger), 4000)
	rec.ErrorMessage = result.Error
	if _, err := a.upsertSwarmDelegation(context.WithoutCancel(ctx), rec); err != nil && result.Error == "" {
		result.Error = "台账落库失败: " + err.Error()
	}
	// TECH-DEBT E5: mirror every partner decision gate as a canonical approval_card in execution_receipts
	// so the unified board and /api/v1/approvals/decide share one source of truth with /api/v1/partners/decide.
	if rec.State == "waiting_human" && rec.DelegationID != "" && a.configStore != nil && a.configStore.db != nil {
		_, _ = a.upsertExecutionReceipt(context.WithoutCancel(ctx), executionReceiptRecord{
			WorkID:  rec.DelegationID,
			Source:  "partner_dispatch",
			EventID: "partner:" + rec.DelegationID,
			Seq:     1,
			Kind:    "approval_card",
			State:   "pending",
			Payload: map[string]any{
				"delegationId": rec.DelegationID,
				"partnerId":    result.PartnerID,
				"partnerName":  result.PartnerName,
				"target":       truncateRunes(req.Goal, 200),
				"scope":        "partner_decision_gate",
				"resultHash":   result.ResultHash,
				"summary":      truncateRunes(result.Summary, 400),
			},
		})
	}
	return result
}

func (a *AgentRuntime) handlePartnerDispatch(w http.ResponseWriter, r *http.Request) error {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		return mgmtMethodNotAllowed()
	}
	var req partnerDispatchRequest
	if _, err := decodeCoreObject(r, coreFieldSet("goal", "context", "partnerId", "capability", "personaId", "stream", "mode", "idempotencyKey"), "partner dispatch", &req); err != nil {
		return err
	}
	if strings.TrimSpace(req.Goal) == "" {
		return coreInvalid("缺少 goal")
	}
	if err := validatePartnerBrief(req); err != nil {
		return err
	}
	mgmtWriteData(w, http.StatusOK, a.dispatchToPartner(r.Context(), req))
	return nil
}

// Batch dispatch runs tasks concurrently — parallel lines must not queue
// behind each other on one partner when another partner is idle.
func (a *AgentRuntime) handlePartnerDispatchBatch(w http.ResponseWriter, r *http.Request) error {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		return mgmtMethodNotAllowed()
	}
	var body struct {
		Tasks []partnerDispatchRequest `json:"tasks"`
	}
	if _, err := decodeCoreObject(r, coreFieldSet("tasks"), "partner dispatch batch", &body); err != nil {
		return err
	}
	if len(body.Tasks) == 0 || len(body.Tasks) > 16 {
		return coreInvalid("tasks 需为 1-16 单")
	}
	for _, task := range body.Tasks {
		if strings.TrimSpace(task.Goal) == "" {
			return coreInvalid("缺少 goal")
		}
		if err := validatePartnerBrief(task); err != nil {
			return err
		}
	}
	start := time.Now()
	results := make([]partnerDispatchResult, len(body.Tasks))
	var wg sync.WaitGroup
	for i, task := range body.Tasks {
		wg.Add(1)
		go func(i int, task partnerDispatchRequest) {
			defer wg.Done()
			results[i] = a.dispatchToPartner(r.Context(), task)
		}(i, task)
	}
	wg.Wait()
	mgmtWriteData(w, http.StatusOK, map[string]any{
		"results": results, "wallMs": time.Since(start).Milliseconds(),
	})
	return nil
}

// Decision gate: nothing a partner returns is final until the user approves.
// Only the user side may decide: management auth (admin token) is enforced
// upstream, and a partner's own API key is explicitly refused so a partner
// can never approve its own work. Approval binds delegationId + resultHash;
// the conditional UPDATE makes repeat/concurrent decisions succeed once.
func (a *AgentRuntime) handlePartnerDecide(w http.ResponseWriter, r *http.Request) error {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		return mgmtMethodNotAllowed()
	}
	if partnerCredentialPresented(r) && !tokenMatches(requestAdminToken(r), a.adminToken) {
		return &coreAPIError{status: http.StatusForbidden, code: "partner_cannot_decide", message: "伙伴凭证不能调用决策门，批准只能由用户侧完成"}
	}
	var body struct {
		DelegationID string `json:"delegationId"`
		Decision     string `json:"decision"` // approve | reject
		Note         string `json:"note"`
		ResultHash   string `json:"resultHash,omitempty"`
	}
	if _, err := decodeCoreObject(r, coreFieldSet("delegationId", "decision", "note", "resultHash"), "partner decide", &body); err != nil {
		return err
	}
	state := map[string]string{"approve": "completed", "reject": "cancelled"}[body.Decision]
	publicState := map[string]string{"approve": "approved", "reject": "rejected"}[body.Decision]
	if body.DelegationID == "" || state == "" {
		return coreInvalid("需要 delegationId 与 decision=approve|reject")
	}
	var currentState, resultSummary string
	err := a.configStore.db.QueryRowContext(r.Context(),
		`SELECT state, result_summary FROM swarm_delegations WHERE delegation_id=?`, body.DelegationID).
		Scan(&currentState, &resultSummary)
	if err != nil {
		return &coreAPIError{status: http.StatusNotFound, code: "not_found", message: "该单不存在"}
	}
	var ledger struct {
		ResultHash string `json:"resultHash"`
	}
	_ = json.Unmarshal([]byte(resultSummary), &ledger)
	if body.ResultHash != "" && ledger.ResultHash != "" && !tokenMatches(body.ResultHash, ledger.ResultHash) {
		return &coreAPIError{status: http.StatusConflict, code: "result_hash_mismatch", message: "结果已变化，批准绑定的 resultHash 不匹配，请重新查看后再批"}
	}
	if currentState != "waiting_human" {
		return &coreAPIError{status: http.StatusConflict, code: "already_decided", message: "该单已决策或不在待决策状态"}
	}
	res, err := a.configStore.db.ExecContext(r.Context(),
		`UPDATE swarm_delegations SET state=?, error_message=?, updated_at=?
		 WHERE delegation_id=? AND state='waiting_human'`,
		state, truncateRunes(strings.TrimSpace(body.Note), 300), mgmtNow(), body.DelegationID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 { // lost a concurrent decide race
		return &coreAPIError{status: http.StatusConflict, code: "already_decided", message: "该单已被并发决策"}
	}
	// TECH-DEBT E5: settle the linked canonical approval_card in execution_receipts atomically.
	if a.configStore != nil && a.configStore.db != nil {
		nowStr := mgmtNow()
		_, _ = a.configStore.db.ExecContext(r.Context(),
			`UPDATE execution_receipts
			 SET state=?, decided_by=?, decided_at=?, updated_at=?, action_version=action_version+1
			 WHERE source='partner_dispatch' AND event_id=? AND state='pending'`,
			publicState, "admin-client", nowStr, nowStr, "partner:"+body.DelegationID)
	}
	mgmtWriteData(w, http.StatusOK, map[string]any{
		"delegationId": body.DelegationID, "state": publicState, "resultHash": ledger.ResultHash,
	})
	return nil
}
