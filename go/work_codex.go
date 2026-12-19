package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"nisoo/runner"
)

type workAssistantTurn struct {
	runner.AssistantReceipt
	ProviderRevision int                  `json:"providerRevision"`
	Provider         runner.LocalProvider `json:"provider"`
	Prompt           string               `json:"prompt"`
	Revision         int                  `json:"revision"`
}

func (v *workRecord) lastCodex() *workAssistantTurn {
	if len(v.Codex) == 0 {
		return nil
	}
	return &v.Codex[len(v.Codex)-1]
}
func (v *workRecord) pendingAssistant() (string, *workAssistantTurn) {
	if last := v.lastCodex(); last != nil && last.State == "pending" {
		return "codex", last
	}
	if len(v.DSH) > 0 && v.DSH[len(v.DSH)-1].State == "pending" {
		return "dsh", &v.DSH[len(v.DSH)-1]
	}
	return "", nil
}
func localProviderTable(agent string) string {
	if agent == "dsh" {
		return "local_dsh_provider"
	}
	return "local_codex_provider"
}
func isKnownLocalAssistant(ctx context.Context, a *AgentRuntime, agent string) bool {
	switch strings.ToLower(strings.TrimSpace(agent)) {
	case "", "codex", "dsh", "antigravity", "workbuddy", "claude", "gemini":
		return true
	}
	if a != nil {
		if m, ok := a.lookupAdapterManifest(ctx, agent); ok && m.Kind == "cli" && m.Category == "assistant" {
			return true
		}
	}
	return false
}

func (a *AgentRuntime) localProvider(r *http.Request, agent string) (*runner.LocalProvider, int) {
	if !localAssistantRequest(r) || !filepath.IsAbs(a.configStore.dbPath) {
		return nil, -1
	}
	agent = strings.ToLower(strings.TrimSpace(agent))
	var cfg runner.LocalProvider
	var rev int
	if agent == "" || agent == "codex" || agent == "dsh" {
		if err := a.configStore.db.QueryRowContext(r.Context(), "SELECT base,model,revision FROM "+localProviderTable(agent)+" WHERE id=1").Scan(&cfg.Base, &cfg.Model, &rev); err != nil {
			return nil, -1
		}
		if !cfg.Valid() || agent == "dsh" && cfg.Model != runner.DSHModel {
			return nil, rev
		}
		return &cfg, rev
	}
	if err := a.configStore.db.QueryRowContext(r.Context(), "SELECT base,model,revision FROM local_assistant_providers WHERE agent=?", agent).Scan(&cfg.Base, &cfg.Model, &rev); err != nil {
		return nil, 0
	}
	if !cfg.Valid() {
		return nil, rev
	}
	return &cfg, rev
}
func (a *AgentRuntime) setLocalProvider(r *http.Request) error {
	if !localAssistantRequest(r) || !filepath.IsAbs(a.configStore.dbPath) {
		return mgmtMethodNotAllowed()
	}
	var edit struct {
		Agent      string                `json:"agent"`
		Provider   *runner.LocalProvider `json:"provider"`
		Revision   *int                  `json:"revision"`
		Disconnect bool                  `json:"disconnect"`
	}
	if _, err := decodeCoreObject(r, coreFieldSet("agent", "provider", "revision", "disconnect"), "local provider", &edit); err != nil {
		return err
	}
	agent := strings.ToLower(strings.TrimSpace(edit.Agent))
	if !isKnownLocalAssistant(r.Context(), a, agent) {
		return coreInvalid("未知助手")
	}
	if edit.Revision == nil {
		return coreInvalid("缺少连接版本。")
	}
	cfg := runner.LocalProvider{}
	if !edit.Disconnect {
		if edit.Provider == nil || !edit.Provider.Valid() || sensitiveWorkText(edit.Provider.Model) || agent == "dsh" && edit.Provider.Model != runner.DSHModel {
			return coreInvalid("请输入本机端口和模型名称，请勿填写密钥。")
		}
		cfg = *edit.Provider
	}
	if agent == "" || agent == "codex" || agent == "dsh" {
		res, err := a.configStore.db.ExecContext(r.Context(), "UPDATE "+localProviderTable(agent)+" SET base=?,model=?,revision=revision+1 WHERE id=1 AND revision=?", cfg.Base, cfg.Model, *edit.Revision)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return routingConflict("连接已变化，请刷新后核对。")
		}
		return nil
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, _ = a.configStore.db.ExecContext(r.Context(), `INSERT OR IGNORE INTO local_assistant_providers(agent,base,model,revision,updated_at) VALUES(?,'','',0,?)`, agent, now)
	res, err := a.configStore.db.ExecContext(r.Context(), `UPDATE local_assistant_providers SET base=?,model=?,revision=revision+1,updated_at=? WHERE agent=? AND revision=?`, cfg.Base, cfg.Model, now, agent, *edit.Revision)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return routingConflict("连接已变化，请刷新后核对。")
	}
	return nil
}

var errAssistantStopped = errors.New("local assistant stopped by user")

// The stop request names the revision shown before the user confirmed sending.
// A delayed click cannot interrupt another turn or a local file operation.
type activeAssistantTurn struct {
	revision int
	cancel   context.CancelCauseFunc
}

func (a *AgentRuntime) stopWorkAssistant(w http.ResponseWriter, r *http.Request, e workEdit) error {
	if !localAssistantRequest(r) {
		return mgmtMethodNotAllowed()
	}
	active, _ := a.workFileActions.Load(e.ID)
	turn, ok := active.(activeAssistantTurn)
	if !ok || turn.revision != e.Revision {
		return workConflict()
	}
	turn.cancel(errAssistantStopped)
	// Only the original request can persist the terminal receipt.
	mgmtWriteData(w, http.StatusAccepted, map[string]bool{"requested": true})
	return nil
}

func (a *AgentRuntime) askWorkAssistant(w http.ResponseWriter, r *http.Request, v workRecord, e workEdit) error {
	agent := "codex"
	history := &v.Codex
	provider := e.Codex
	if e.Action == "dsh_request" {
		agent = "dsh"
		history = &v.DSH
		provider = e.DSH
	}
	cfg, revision := a.localProvider(r, agent)
	if cfg == nil || revision != e.ProviderRevision || provider == nil || *cfg != *provider {
		return coreInvalid("本机助手配置不可用或已变化，请重新确认。")
	}
	if v.Status != durableJobCheckpointed || v.Offer != nil || v.Holder != "manual" || v.Plan != nil && (v.Plan.State == "proposed" || v.Plan.State == "unknown") {
		return coreInvalid("请先结束当前操作并由本人接手。")
	}
	prompt := strings.TrimSpace(e.Question)
	if prompt == "" || len([]rune(prompt)) > 4000 || sensitiveWorkText(prompt) {
		return coreInvalid("问题为空、超过 4000 字或可能包含凭据。")
	}
	runCtx, stop := context.WithCancelCause(r.Context())
	defer stop(nil)
	if _, busy := a.workFileActions.LoadOrStore(v.ID, activeAssistantTurn{v.Revision, stop}); busy {
		return workConflict()
	}
	defer a.workFileActions.Delete(v.ID)
	thread, prior := "", ""
	if _, pending := v.pendingAssistant(); pending != nil {
		return workConflict()
	}
	if len(*history) > 0 {
		last := (*history)[len(*history)-1]
		if !e.NewThread {
			if last.ProviderRevision != revision || last.Provider != *cfg || last.State != "completed" {
				return coreInvalid("原会话已中断或连接已变，请确认新会话。")
			}
			thread, prior = last.Thread, last.Turn
		}
	}
	if v.Plan != nil {
		v.Receipts = append(v.Receipts, *v.Plan)
		v.Plan = nil
	}
	*history = append(*history, workAssistantTurn{Provider: *cfg, ProviderRevision: revision, Prompt: prompt, Revision: v.Revision, AssistantReceipt: runner.AssistantReceipt{State: "pending", Thread: thread}})
	v.Revision++
	v.Updated = mgmtNow()
	if err := a.persistWork(r.Context(), v, v.Status, e.Action); err != nil {
		return err
	}
	// Only the revision winner can start a turn. A stale/pending turn is never replayed.
	home := filepath.Join(filepath.Dir(a.configStore.dbPath), "native", agent, fmt.Sprintf("%x", sha256.Sum256([]byte(v.ID))))
	var receipt runner.AssistantReceipt
	var transcript []string
	for _, old := range (*history)[:len(*history)-1] {
		if thread != "" && old.Thread == thread && old.State == "completed" {
			transcript = append(transcript, old.Prompt, old.Reply)
		}
	}
	transcript = append(transcript, prompt)
	if agent == "dsh" {
		receipt = cfg.AskDSH(runCtx, home, thread, transcript)
	} else {
		receipt = cfg.Ask(runCtx, home, thread, prior, transcript)
	}
	if errors.Is(context.Cause(runCtx), errAssistantStopped) && (receipt.State == "unknown" || receipt.State == "unavailable") {
		receipt.State = "local_stopped"
	}
	if receipt.State != "completed" {
		receipt.Reply = ""
	}
	(*history)[len(*history)-1].AssistantReceipt = receipt
	v.Revision++
	v.Updated = mgmtNow()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
	defer cancel()
	if err := a.persistWork(ctx, v, v.Status, agent+"_"+receipt.State); err != nil {
		return err
	}
	mgmtWriteData(w, 200, v)
	return nil
}
