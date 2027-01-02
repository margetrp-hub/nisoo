package main

import (
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"nisoo/runner"
)

const nativeAssistantsPath = "/api/v1/system/native-assistants"

type nativeAssistantState struct {
	probe    sync.Mutex
	revision atomic.Uint64
}

type localProviderSlot struct {
	Provider *runner.LocalProvider `json:"provider,omitempty"`
	Revision int                   `json:"revision"`
}

type assistantManifest struct {
	LocalDSH         *runner.LocalProvider        `json:"localDsh,omitempty"`
	DSHRevision      int                          `json:"dshRevision"`
	ProviderRevision int                          `json:"providerRevision"`
	LocalCodex       *runner.LocalProvider        `json:"localCodex,omitempty"`
	LocalProviders   map[string]localProviderSlot `json:"localProviders,omitempty"`
	SchemaVersion    int                          `json:"schemaVersion"`
	Revision         uint64                       `json:"revision"`
	Device           string                       `json:"device"`
	CheckedAt        time.Time                    `json:"checkedAt"`
	ExpiresAt        time.Time                    `json:"expiresAt"`
	ExecutionEnabled bool                         `json:"executionEnabled"`
	Items            []runner.Assistant           `json:"items"`
}

// Discovery never starts a process. A manual local check accepts no user command,
// path, workspace data or credentials. Never cache results across clients.
func (a *AgentRuntime) handleNativeAssistants(w http.ResponseWriter, r *http.Request) error {
	if r.Method == http.MethodPut {
		if err := a.setLocalProvider(r); err != nil {
			return err
		}
	} else if r.Method != http.MethodGet && r.Method != http.MethodPost {
		return mgmtMethodNotAllowed()
	}
	w.Header().Set("Cache-Control", "no-store")
	if !localAssistantRequest(r) {
		mgmtWriteData(w, http.StatusOK, map[string]any{"schemaVersion": 1, "device": "remote", "executionEnabled": false, "items": []runner.Assistant{}})
		return nil
	}
	check := r.Method == http.MethodPost
	state := &a.nativeAssistants
	if check {
		if !state.probe.TryLock() {
			writeJSON(w, http.StatusConflict, map[string]any{"error": map[string]string{"code": "probe_busy", "message": "本机正在检测，请稍后重试。"}})
			return nil
		}
		defer state.probe.Unlock()
	}
	var fallback string
	if db := a.configStore.dbPath; db != "" && db != ":memory:" && !strings.HasPrefix(db, "file:") {
		fallback, _ = filepath.Abs(filepath.Dir(db))
	}
	items := runner.Inspect(r.Context(), check, fallback)
	if codyncItem := runner.InspectCodync(r.Context(), check); codyncItem.Status != "missing" {
		items = append(items, codyncItem)
	}
	for _, custom := range a.listCustomAdapterManifests(r.Context()) {
		if custom.Kind == "cli" && custom.Category == "assistant" && custom.Protocol == "acp_stdio" && custom.Binary != "" {
			items = append(items, runner.InspectCustomACP(r.Context(), runner.ACPSpec{
				ID:              custom.ID,
				Binary:          custom.Binary,
				Args:            custom.Args,
				ExpectedVersion: custom.VersionRange,
			}, check, fallback))
		}
	}
	now := time.Now().UTC()
	cfg, revision := a.localProvider(r, "codex")
	dsh, drev := a.localProvider(r, "dsh")
	slots := map[string]localProviderSlot{
		"codex": {Provider: cfg, Revision: revision},
		"dsh":   {Provider: dsh, Revision: drev},
	}
	execEnabled := cfg != nil || dsh != nil
	for _, item := range items {
		if item.ID == "codex" || item.ID == "dsh" {
			continue
		}
		p, rev := a.localProvider(r, item.ID)
		slots[item.ID] = localProviderSlot{Provider: p, Revision: rev}
		if p != nil {
			execEnabled = true
		}
	}
	mgmtWriteData(w, http.StatusOK, assistantManifest{LocalDSH: dsh, DSHRevision: drev, ProviderRevision: revision, LocalCodex: cfg, LocalProviders: slots, ExecutionEnabled: execEnabled, SchemaVersion: 1, Revision: state.revision.Add(1), Device: "core", CheckedAt: now, ExpiresAt: now.Add(5 * time.Minute), Items: items})
	return nil
}

func localAssistantRequest(r *http.Request) bool {
	return isLoopbackRemoteAddr(r.RemoteAddr) && r.Header.Get("Forwarded") == "" && r.Header.Get("X-Forwarded-For") == "" && r.Header.Get("X-Real-IP") == ""
}
