package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

const (
	mcpHostServerName = "erdai-mcp-host"
	maxMCPBatchSize   = 20
)

var mcpSessionIDPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)

func (g *Gateway) authorizeMCPRequest(r *http.Request, path string) bool {
	if g == nil || g.runtime == nil {
		return false
	}
	if path != "/mcp" && path != "/api/v1/mcp/host" {
		return g.runtime.authorized(r)
	}
	if g.runtime.authorized(r) {
		return true
	}
	mcpEnvToken := nisooEnv("MCP_SERVER_TOKEN")
	bearer := ""
	if authHeader := strings.TrimSpace(r.Header.Get("Authorization")); strings.HasPrefix(strings.ToLower(authHeader), "bearer ") {
		bearer = strings.TrimSpace(authHeader[7:])
	}
	adminHdr := strings.TrimSpace(requestAdminToken(r))
	if mcpEnvToken != "" && (tokenMatches(bearer, mcpEnvToken) || tokenMatches(adminHdr, mcpEnvToken)) {
		return true
	}
	if g.adminToken == "" && mcpEnvToken == "" {
		return false
	}
	if g.adminToken != "" && (tokenMatches(bearer, g.adminToken) || tokenMatches(adminHdr, g.adminToken)) {
		return true
	}
	if g.validAdminSession(r) && (!isUnsafeMethod(r.Method) || sameOriginRequest(r)) {
		return true
	}
	return false
}

func (h *localMCPHub) hostTools() []nativeMCPTool {
	base := localMCPTools()
	_, rt := h.snapshot()
	if rt == nil {
		return base
	}
	extended := []nativeMCPTool{
		{
			Name:        "memory_recall",
			Description: "读取 Nisoo 与用户的长期关系陪伴档案（支持按角色、分类或保留双时序历史演进过滤）。",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"personaId":      map[string]any{"type": "string"},
					"category":       map[string]any{"type": "string"},
					"includeHistory": map[string]any{"type": "boolean"},
					"limit":          map[string]any{"type": "integer", "minimum": 1, "maximum": 100},
				},
			},
		},
		{
			Name:        "memory_save",
			Description: "写入或演进一条 Nisoo 长期关系记忆（同标题新内容会自动将旧记录归档为双时序历史）。",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"title", "content"},
				"properties": map[string]any{
					"personaId":  map[string]any{"type": "string"},
					"category":   map[string]any{"type": "string"},
					"title":      map[string]any{"type": "string"},
					"content":    map[string]any{"type": "string"},
					"importance": map[string]any{"type": "integer", "minimum": 1, "maximum": 5},
					"pinned":     map[string]any{"type": "boolean"},
				},
			},
		},
		{
			Name:        "reminder_list",
			Description: "查询 Nisoo 当前的定时提醒与主动关怀任务列表。",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"personaId": map[string]any{"type": "string"},
					"status":    map[string]any{"type": "string"},
				},
			},
		},
		{
			Name:        "reminder_create",
			Description: "让 Nisoo 创建一条定时提醒（支持相对分钟 delayMinutes 或 ISO triggerAt，以及 daily/weekdays/weekly 重复规则）。",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"message"},
				"properties": map[string]any{
					"personaId":    map[string]any{"type": "string"},
					"title":        map[string]any{"type": "string"},
					"message":      map[string]any{"type": "string"},
					"delayMinutes": map[string]any{"type": "integer", "minimum": 1, "maximum": 43200},
					"triggerAt":    map[string]any{"type": "string"},
					"repeatRule":   map[string]any{"type": "string"},
				},
			},
		},
		{
			Name:        "companion_state",
			Description: "获取 Nisoo 当前的情绪状态、时段氛围与活跃记忆数量。",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"personaId": map[string]any{"type": "string"},
					"sessionId": map[string]any{"type": "string"},
				},
			},
		},
		{
			Name:        "companion_notify",
			Description: "向正在打开的 /chat 伴侣界面（可选附带 html/svg 画布内容或写入系统消息）主动发送一条实时通知。",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"text"},
				"properties": map[string]any{
					"title": map[string]any{"type": "string"},
					"text":  map[string]any{"type": "string"},
					"type":  map[string]any{"type": "string"},
				},
			},
		},
		{
			Name:        "web_read",
			Description: "安全抓取公开网页（支持 x.com/twitter.com 直链与普通文章/PDF）并提取去噪后的标题与干净 Markdown 正文，可选一键存入 Nisoo 知识库。",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"url"},
				"properties": map[string]any{
					"url":             map[string]any{"type": "string"},
					"maxChars":        map[string]any{"type": "integer", "minimum": 200, "maximum": 12000},
					"saveToKnowledge": map[string]any{"type": "boolean"},
					"namespace":       map[string]any{"type": "string"},
				},
			},
		},
		{
			Name:        "web_search",
			Description: "统一联网实时搜索（支持普通全网资讯与 X/Twitter 实时动态），返回带来源摘要。",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"query"},
				"properties": map[string]any{
					"query":  map[string]any{"type": "string"},
					"source": map[string]any{"type": "string", "enum": []string{"auto", "web", "x"}},
				},
			},
		},
		{
			Name:        "x_search",
			Description: "检索 X (Twitter) 实时推文动态与账号近期发言（支持传入检索词或博主 handle）。",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"query"},
				"properties": map[string]any{
					"query":  map[string]any{"type": "string"},
					"handle": map[string]any{"type": "string"},
				},
			},
		},
		{
			Name:        "rss_read",
			Description: "解析公开 RSS/Atom/JSON Feed（含 RSSHub 与 GitHub Releases），返回最新条目清单。",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"url"},
				"properties": map[string]any{
					"url":   map[string]any{"type": "string"},
					"limit": map[string]any{"type": "integer", "minimum": 1, "maximum": 20},
				},
			},
		},
		{
			Name:        "ops_status",
			Description: "查询配置的 OPS 站点分组服务监控状态、在线情况与倍率。",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"group": map[string]any{"type": "string"},
				},
			},
		},
	}
	return append(base, extended...)
}

func (h *localMCPHub) hostResources() []map[string]any {
	_, rt := h.snapshot()
	if rt == nil {
		return []map[string]any{}
	}
	return []map[string]any{
		{
			"uri":         "erdai://companion/state",
			"name":        "Nisoo 实时伴侣状态",
			"description": "当前活跃角色的时段氛围、心情标签与长期记忆数量。",
			"mimeType":    "application/json",
		},
		{
			"uri":         "erdai://companion/memories",
			"name":        "Nisoo 长期陪伴档案",
			"description": "最近活跃的双时序长期关系记忆（JSON）。",
			"mimeType":    "application/json",
		},
		{
			"uri":         "erdai://companion/reminders",
			"name":        "Nisoo 定时提醒清单",
			"description": "待触发与近期已触发的伴侣定时提醒（JSON）。",
			"mimeType":    "application/json",
		},
		{
			"uri":         "ui://nisoo/companion-card",
			"name":        "Nisoo 伴侣状态交互卡片 (MCP App UI)",
			"description": "可在支持 MCP Apps 的宿主或 Nisoo /chat 沙箱画布中渲染的 HTML 交互状态卡。",
			"mimeType":    "text/html;profile=mcp-app",
		},
	}
}

func countActiveRelationshipMemories(s *coreConfigStore, personaID string) int {
	if s == nil || s.db == nil {
		return 0
	}
	if err := ensureCompanionSchema(s.db); err != nil {
		return 0
	}
	rdb := s.readOrPrimaryDB()
	var count int
	if pid := strings.TrimSpace(personaID); pid != "" {
		_ = rdb.QueryRow(`SELECT COUNT(*) FROM relationship_memories WHERE (persona_id = ? OR persona_id = '') AND COALESCE(valid_until, '') = ''`, pid).Scan(&count)
	} else {
		_ = rdb.QueryRow(`SELECT COUNT(*) FROM relationship_memories WHERE COALESCE(valid_until, '') = ''`).Scan(&count)
	}
	return count
}

func countPendingCompanionReminders(s *coreConfigStore, personaID string) int {
	if s == nil || s.db == nil {
		return 0
	}
	if err := ensureCompanionSchema(s.db); err != nil {
		return 0
	}
	rdb := s.readOrPrimaryDB()
	var count int
	if pid := strings.TrimSpace(personaID); pid != "" {
		_ = rdb.QueryRow(`SELECT COUNT(*) FROM companion_reminders WHERE (persona_id = ? OR persona_id = '') AND status = 'pending'`, pid).Scan(&count)
	} else {
		_ = rdb.QueryRow(`SELECT COUNT(*) FROM companion_reminders WHERE status = 'pending'`).Scan(&count)
	}
	return count
}

func (h *localMCPHub) readHostResource(ctx context.Context, uri string) (map[string]any, error) {
	_, rt := h.snapshot()
	if rt == nil || rt.configStore == nil {
		return nil, errors.New("runtime store is unavailable")
	}
	switch strings.TrimSpace(uri) {
	case "erdai://companion/state":
		mood, moodLabel := rt.currentCompanionMood(ctx, "", "")
		memCount := countActiveRelationshipMemories(rt.configStore, "")
		encoded, _ := json.Marshal(map[string]any{
			"mood":        mood,
			"moodLabel":   moodLabel,
			"timeOfDay":   timeOfDayLabel(time.Now()),
			"memoryCount": memCount,
			"version":     nisooRuntimeVersion,
		})
		return map[string]any{
			"contents": []map[string]any{{"uri": uri, "mimeType": "application/json", "text": string(encoded)}},
		}, nil

	case "erdai://companion/memories":
		items, err := rt.configStore.listRelationshipMemoriesWithOptions("", "", false, 60)
		if err != nil {
			return nil, err
		}
		encoded, _ := json.Marshal(map[string]any{"items": items, "total": len(items)})
		return map[string]any{
			"contents": []map[string]any{{"uri": uri, "mimeType": "application/json", "text": string(encoded)}},
		}, nil

	case "erdai://companion/reminders":
		items, err := rt.configStore.listCompanionReminders("", "", 50)
		if err != nil {
			return nil, err
		}
		encoded, _ := json.Marshal(map[string]any{"items": items, "total": len(items)})
		return map[string]any{
			"contents": []map[string]any{{"uri": uri, "mimeType": "application/json", "text": string(encoded)}},
		}, nil

	case "ui://nisoo/companion-card", "ui://erdai/companion-card":
		mood, moodLabel := rt.currentCompanionMood(ctx, "", "")
		memCount := countActiveRelationshipMemories(rt.configStore, "")
		remCount := countPendingCompanionReminders(rt.configStore, "")
		cardHTML := buildCompanionMCPAppHTML(moodLabel, timeOfDayLabel(time.Now()), memCount, remCount, mood)
		return map[string]any{
			"contents": []map[string]any{{"uri": uri, "mimeType": "text/html;profile=mcp-app", "text": cardHTML}},
		}, nil

	default:
		return nil, errors.New("resource not found")
	}
}

func buildCompanionMCPAppHTML(moodLabel, timeLabel string, memCount, reminderCount int, rawMood string) string {
	return fmt.Sprintf(`<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8" />
<style>
  body { margin: 0; font-family: system-ui, -apple-system, sans-serif; background: radial-gradient(circle at top right, #1e293b, #0f172a); color: #f8fafc; padding: 20px; }
  .card { border: 1px solid rgba(148,163,184,0.28); border-radius: 16px; padding: 18px; background: rgba(15,23,42,0.85); box-shadow: 0 12px 30px rgba(0,0,0,0.35); }
  .head { display: flex; justify-content: space-between; align-items: center; margin-bottom: 14px; }
  .badge { font-size: 12px; padding: 4px 10px; border-radius: 999px; background: rgba(56,189,248,0.18); color: #7dd3fc; border: 1px solid rgba(56,189,248,0.35); }
  .grid { display: grid; grid-template-columns: repeat(3, 1fr); gap: 10px; }
  .stat { background: rgba(30,41,59,0.75); border-radius: 12px; padding: 12px; text-align: center; }
  .stat strong { display: block; font-size: 20px; color: #38bdf8; }
  .stat span { font-size: 12px; color: #94a3b8; }
</style>
</head>
<body>
  <div class="card">
    <div class="head">
      <div><strong>Nisoo · MCP App 状态卡</strong><div style="font-size:12px;color:#94a3b8;margin-top:3px;">v%s · %s</div></div>
      <span class="badge">%s</span>
    </div>
    <div class="grid">
      <div class="stat"><strong>%d</strong><span>活跃长期记忆</span></div>
      <div class="stat"><strong>%d</strong><span>待触发提醒</span></div>
      <div class="stat"><strong>%s</strong><span>情绪状态值</span></div>
    </div>
  </div>
</body>
</html>`,
		html.EscapeString(nisooRuntimeVersion),
		html.EscapeString(timeLabel),
		html.EscapeString(moodLabel),
		memCount,
		reminderCount,
		html.EscapeString(rawMood),
	)
}

func (h *localMCPHub) executeHostTool(ctx context.Context, name string, args map[string]any) (any, error) {
	trimmed := strings.TrimSpace(name)
	db, rt := h.snapshot()
	if rt == nil {
		return executeLocalMCPTool(db, trimmed, args)
	}
	switch trimmed {
	case "time_now", "knowledge_search", "task_status":
		return executeLocalMCPTool(db, trimmed, args)

	case "memory_recall":
		pid, _ := args["personaId"].(string)
		cat, _ := args["category"].(string)
		incHist, _ := args["includeHistory"].(bool)
		limit := 40
		if raw, ok := args["limit"].(float64); ok && raw >= 1 && raw <= 100 {
			limit = int(raw)
		}
		items, err := rt.configStore.listRelationshipMemoriesWithOptions(pid, cat, incHist, limit)
		if err != nil {
			return nil, err
		}
		return map[string]any{"items": items, "total": len(items)}, nil

	case "memory_save":
		pid, _ := args["personaId"].(string)
		cat, _ := args["category"].(string)
		title, _ := args["title"].(string)
		content, _ := args["content"].(string)
		pinned, _ := args["pinned"].(bool)
		importance := 4
		if raw, ok := args["importance"].(float64); ok && raw >= 1 && raw <= 5 {
			importance = int(raw)
		}
		saved, err := rt.configStore.upsertRelationshipMemory(relationshipMemoryRecord{
			PersonaID:  pid,
			Category:   cat,
			Title:      title,
			Content:    content,
			Importance: importance,
			Pinned:     pinned,
		})
		if err != nil {
			return nil, err
		}
		return saved, nil

	case "reminder_list":
		pid, _ := args["personaId"].(string)
		status, _ := args["status"].(string)
		items, err := rt.configStore.listCompanionReminders(pid, status, 50)
		if err != nil {
			return nil, err
		}
		return map[string]any{"items": items, "total": len(items)}, nil

	case "reminder_create":
		pid, _ := args["personaId"].(string)
		title, _ := args["title"].(string)
		msg, _ := args["message"].(string)
		triggerAt, _ := args["triggerAt"].(string)
		repeatRule, _ := args["repeatRule"].(string)
		if strings.TrimSpace(triggerAt) == "" {
			delay := 15
			if raw, ok := args["delayMinutes"].(float64); ok && raw >= 1 && raw <= 43200 {
				delay = int(raw)
			}
			triggerAt = time.Now().UTC().Add(time.Duration(delay) * time.Minute).Format(time.RFC3339)
		}
		created, err := rt.configStore.createCompanionReminder(companionReminderRecord{
			PersonaID:    pid,
			Title:        title,
			Message:      msg,
			TriggerAt:    triggerAt,
			RepeatRule:   repeatRule,
			QuietRespect: true,
		})
		if err != nil {
			return nil, err
		}
		return created, nil

	case "companion_state":
		pid, _ := args["personaId"].(string)
		sid, _ := args["sessionId"].(string)
		mood, moodLabel := rt.currentCompanionMood(ctx, pid, sid)
		memCount := countActiveRelationshipMemories(rt.configStore, pid)
		return map[string]any{
			"personaId":   pid,
			"mood":        mood,
			"moodLabel":   moodLabel,
			"timeOfDay":   timeOfDayLabel(time.Now()),
			"memoryCount": memCount,
			"version":     nisooRuntimeVersion,
		}, nil

	case "companion_notify":
		title, _ := args["title"].(string)
		text, _ := args["text"].(string)
		evType, _ := args["type"].(string)
		if strings.TrimSpace(text) == "" {
			return nil, errors.New("text is required")
		}
		if strings.TrimSpace(evType) == "" {
			evType = "proactive_message"
		}
		rt.publishCompanionEvent(companionEvent{
			Type:      evType,
			Title:     strings.TrimSpace(title),
			Text:      strings.TrimSpace(text),
			CreatedAt: companionNowISO(),
		})
		return map[string]any{"ok": true, "delivered": true}, nil

	case "web_read":
		rawURL, _ := args["url"].(string)
		saveToKnowledge, _ := args["saveToKnowledge"].(bool)
		namespace, _ := args["namespace"].(string)
		maxChars := defaultWebReaderMaxChars
		if raw, ok := args["maxChars"].(float64); ok && raw >= 200 && raw <= hardWebReaderMaxChars {
			maxChars = int(raw)
		}
		return rt.extractWebPageDocumentNative(ctx, rawURL, maxChars, saveToKnowledge, namespace)

	case "web_search":
		query, _ := args["query"].(string)
		source, _ := args["source"].(string)
		query = strings.TrimSpace(query)
		if query == "" {
			return nil, errors.New("query is required")
		}
		if strings.EqualFold(strings.TrimSpace(source), "x") && !queryPrefersXSearch(query) {
			query = "X (Twitter) " + query
		}
		text, sources, err := rt.grokResearch(ctx, query)
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"ok":      true,
			"query":   query,
			"source":  firstNonEmpty(strings.TrimSpace(source), "auto"),
			"summary": text,
			"sources": sources,
		}, nil

	case "x_search":
		query, _ := args["query"].(string)
		handle, _ := args["handle"].(string)
		query = strings.TrimSpace(query)
		handle = strings.TrimPrefix(strings.TrimSpace(handle), "@")
		if handle != "" {
			if query == "" {
				query = "去X看 @" + handle + " 最新推文"
			} else if !strings.Contains(strings.ToLower(query), strings.ToLower(handle)) {
				query = "X @" + handle + " " + query
			}
		}
		if query == "" {
			return nil, errors.New("query or handle is required")
		}
		if !queryPrefersXSearch(query) {
			query = "X (Twitter) " + query
		}
		text, sources, err := rt.grokResearch(ctx, query)
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"ok":      true,
			"query":   query,
			"source":  "x",
			"summary": text,
			"sources": sources,
		}, nil

	case "rss_read":
		rawURL, _ := args["url"].(string)
		limit := intArgument(args, "limit", defaultRSSFeedLimit)
		if limit < 1 {
			limit = 1
		}
		if limit > hardMaxRSSFeedLimit {
			limit = hardMaxRSSFeedLimit
		}
		res, err := rt.executeFetchRSSFeedToolNative(ctx, rawURL, limit)
		if err != nil {
			return nil, err
		}
		var out any
		if json.Unmarshal([]byte(res.Content), &out) == nil {
			return out, nil
		}
		return map[string]any{"ok": true, "raw": res.Content}, nil

	case "ops_status":
		group, _ := args["group"].(string)
		res, err := rt.queryOPSNative(ctx, group)
		if err != nil {
			return nil, err
		}
		var out any
		if json.Unmarshal([]byte(res.Content), &out) == nil {
			return out, nil
		}
		return map[string]any{"ok": true, "raw": res.Content}, nil

	case "project_context_read":
		return mcpProjectContextRead(ctx, rt.configStore.db, args)

	case "project_candidate_submit":
		return mcpProjectCandidateSubmit(ctx, rt.configStore.db, args)

	default:
		return nil, errors.New("tool is not available")
	}
}

func (h *localMCPHub) dispatchStreamableRequest(ctx context.Context, req localMCPRequest) map[string]any {
	if req.JSONRPC != "2.0" || strings.TrimSpace(req.Method) == "" {
		return localMCPError(req.ID, -32600, "invalid request")
	}
	if strings.HasPrefix(req.Method, "notifications/") && len(req.ID) == 0 {
		return nil
	}
	if req.Method == "notifications/initialized" {
		return nil
	}
	switch req.Method {
	case "initialize":
		caps := map[string]any{
			"tools": map[string]any{"listChanged": false},
		}
		if _, rt := h.snapshot(); rt != nil {
			caps["resources"] = map[string]any{"subscribe": false, "listChanged": false}
		}
		return localMCPResponse(req.ID, map[string]any{
			"protocolVersion": nativeMCPProtocolVersion,
			"capabilities":    caps,
			"serverInfo":      map[string]string{"name": mcpHostServerName, "version": nisooRuntimeVersion},
		})

	case "ping":
		return localMCPResponse(req.ID, map[string]any{})

	case "tools/list":
		return localMCPResponse(req.ID, map[string]any{"tools": h.hostTools()})

	case "tools/call":
		var params struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		if json.Unmarshal(req.Params, &params) != nil {
			return localMCPError(req.ID, -32602, "invalid tool arguments")
		}
		value, err := h.executeHostTool(ctx, params.Name, params.Arguments)
		return localMCPResponse(req.ID, localMCPToolResult(value, err))

	case "resources/list":
		return localMCPResponse(req.ID, map[string]any{"resources": h.hostResources()})

	case "resources/read":
		var params struct {
			URI string `json:"uri"`
		}
		if json.Unmarshal(req.Params, &params) != nil || strings.TrimSpace(params.URI) == "" {
			return localMCPError(req.ID, -32602, "resource uri is required")
		}
		res, err := h.readHostResource(ctx, params.URI)
		if err != nil {
			return localMCPError(req.ID, -32002, err.Error())
		}
		return localMCPResponse(req.ID, res)

	default:
		return localMCPError(req.ID, -32601, "method not found")
	}
}

func (h *localMCPHub) handleStreamableHTTP(w http.ResponseWriter, r *http.Request, path string) {
	if strings.EqualFold(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")), "cross-site") {
		writeJSON(w, http.StatusForbidden, localMCPError(nil, -32003, "cross-site MCP requests are forbidden"))
		return
	}
	if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" && !sameOriginRequest(r) {
		writeJSON(w, http.StatusForbidden, localMCPError(nil, -32003, "untrusted MCP request origin"))
		return
	}
	switch r.Method {
	case http.MethodGet:
		if strings.Contains(strings.ToLower(r.Header.Get("Accept")), "text/event-stream") {
			h.serveSSE(w, r)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":              true,
			"name":            mcpHostServerName,
			"version":         nisooRuntimeVersion,
			"protocolVersion": nativeMCPProtocolVersion,
			"transport":       "streamable-http",
			"endpoint":        path,
			"toolsCount":      len(h.hostTools()),
			"resourcesCount":  len(h.hostResources()),
		})
	case http.MethodDelete:
		w.WriteHeader(http.StatusNoContent)
	case http.MethodPost:
		body, err := io.ReadAll(io.LimitReader(r.Body, nativeMCPMaxResponse+1))
		if err != nil || int64(len(body)) > nativeMCPMaxResponse {
			writeJSON(w, http.StatusBadRequest, localMCPError(nil, -32700, "invalid MCP request body"))
			return
		}
		trimmed := strings.TrimSpace(string(body))
		if trimmed == "" {
			writeJSON(w, http.StatusBadRequest, localMCPError(nil, -32600, "empty request body"))
			return
		}
		sid := strings.TrimSpace(r.Header.Get("Mcp-Session-Id"))
		if sid != "" && !mcpSessionIDPattern.MatchString(sid) {
			writeJSON(w, http.StatusBadRequest, localMCPError(nil, -32600, "invalid Mcp-Session-Id"))
			return
		}
		if sid == "" {
			if gen, idErr := randomID("mcps"); idErr == nil {
				sid = gen
			}
		}
		if sid != "" {
			w.Header().Set("Mcp-Session-Id", sid)
		}

		// Handle JSON-RPC batch arrays as well as single request objects.
		if strings.HasPrefix(trimmed, "[") {
			var batch []localMCPRequest
			if json.Unmarshal([]byte(trimmed), &batch) != nil || len(batch) == 0 {
				writeJSON(w, http.StatusBadRequest, localMCPError(nil, -32700, "parse error"))
				return
			}
			if len(batch) > maxMCPBatchSize {
				writeJSON(w, http.StatusBadRequest, localMCPError(nil, -32600, "MCP batch exceeds maximum allowed size"))
				return
			}
			var responses []map[string]any
			for _, req := range batch {
				if resp := h.dispatchStreamableRequest(r.Context(), req); resp != nil {
					responses = append(responses, resp)
				}
			}
			if len(responses) == 0 {
				w.WriteHeader(http.StatusAccepted)
				return
			}
			writeJSON(w, http.StatusOK, responses)
			return
		}

		var single localMCPRequest
		if json.Unmarshal([]byte(trimmed), &single) != nil {
			writeJSON(w, http.StatusBadRequest, localMCPError(nil, -32700, "parse error"))
			return
		}
		resp := h.dispatchStreamableRequest(r.Context(), single)
		if resp == nil {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		writeJSON(w, http.StatusOK, resp)
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
	}
}
