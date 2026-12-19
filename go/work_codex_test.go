package main

import (
	"context"
	"errors"
	"net/http/httptest"
	"nisoo/runner"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocalCodexSettingsAndRecovery(t *testing.T) {
	rt := workFixture(t)
	rt.configStore.dbPath = filepath.Join(t.TempDir(), "core.sqlite")
	if _, err := rt.configStore.db.Exec("CREATE TABLE local_codex_provider(id INTEGER PRIMARY KEY,base TEXT, model TEXT,revision INTEGER);INSERT INTO local_codex_provider VALUES(1,'','',0)"); err != nil {
		t.Fatal(err)
	}
	request := func(body, forward string, want int) {
		t.Helper()
		r := httptest.NewRequest("PUT", nativeAssistantsPath, strings.NewReader(body))
		r.RemoteAddr = "127.0.0.1:7"
		r.Header.Set(adminTokenHeader, managementAdminToken)
		r.Header.Set("X-Forwarded-For", forward)
		w := httptest.NewRecorder()
		rt.handleNativeManagement(w, r, nativeAssistantsPath)
		if w.Code != want {
			t.Fatalf("got %d %s", w.Code, w.Body.String())
		}
	}
	const body = `{"revision":0,"provider":{"base":"http://127.0.0.1:4444/v1","model":"fixture"}}`
	request(body, "192.0.2.1", 405)
	request(strings.ReplaceAll(body, "127.0.0.1", "example.invalid"), "", 400)
	request(body, "", 200)
	request(body, "", 409)
	v := workCall(t, rt, workEdit{ID: "work-probe", Action: "create", Goal: "private", Project: "sample"}, 200)
	r := httptest.NewRequest("POST", workURL, nil)
	r.RemoteAddr = "127.0.0.1:7"
	cfg, rev := rt.localProvider(r, "codex")
	if cfg == nil || rev != 1 {
		t.Fatal(rev)
	}
	edit := workEdit{ID: v.ID, Action: "codex_request", Revision: v.Revision, Question: "question", Codex: cfg, ProviderRevision: rev}
	rt.workFileActions.Store(v.ID, struct{}{})
	if err := rt.askWorkAssistant(httptest.NewRecorder(), r, v, edit); err == nil {
		t.Fatal("duplicate request accepted")
	}
	rt.workFileActions.Delete(v.ID)
	request(`{"revision":1,"disconnect":true}`, "", 200)
	if err := rt.askWorkAssistant(httptest.NewRecorder(), r, v, edit); err == nil {
		t.Fatal("disconnected provider accepted")
	}
	request(strings.Replace(body, `"revision":0`, `"revision":2`, 1), "", 200)
	if err := rt.askWorkAssistant(httptest.NewRecorder(), r, v, edit); err == nil {
		t.Fatal("stale approval accepted")
	}
	v.Codex = []workAssistantTurn{{AssistantReceipt: runner.AssistantReceipt{State: "pending"}}}
	v.Revision++
	if err := rt.persistWork(t.Context(), v, v.Status, "codex_request"); err != nil {
		t.Fatal(err)
	}
	workCall(t, rt, workEdit{ID: v.ID, Action: "save", Revision: v.Revision}, 409)
	after := workCall(t, rt, workEdit{ID: v.ID, Action: "codex_abandon", Revision: v.Revision}, 200)
	if after.lastCodex().State != "unknown" {
		t.Fatal(after)
	}
}

func TestWorkCodexStopIsBoundToOriginalTurn(t *testing.T) {
	rt := workFixture(t)
	ctx, stop := context.WithCancelCause(t.Context())
	defer stop(nil)
	const id = "work-stop"
	request := func(rev int, forward string, want int) {
		t.Helper()
		r := httptest.NewRequest("POST", workURL, nil)
		r.RemoteAddr = "127.0.0.1:7"
		r.Header.Set("Forwarded", forward)
		w := httptest.NewRecorder()
		err := rt.stopWorkAssistant(w, r, workEdit{ID: id, Revision: rev})
		if err != nil {
			if e, ok := err.(*coreAPIError); !ok || e.status != want {
				t.Fatalf("stop: %v, want %d", err, want)
			}
		} else if w.Code != want {
			t.Fatalf("got %d want %d", w.Code, want)
		}
	}
	request(5, "", 409)
	rt.workFileActions.Store(id, struct{}{})
	request(5, "", 409)
	rt.workFileActions.Store(id, activeAssistantTurn{5, stop})
	request(5, "for=192.0.2.1", 405)
	request(4, "", 409)
	if ctx.Err() != nil {
		t.Fatal("unrelated stop was applied")
	}
	request(5, "", 202)
	if !errors.Is(context.Cause(ctx), errAssistantStopped) {
		t.Fatal("missing stop signal")
	}
	request(5, "", 202)
	rt.workFileActions.Delete(id)
	request(5, "", 409)
}
