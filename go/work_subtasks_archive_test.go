package main

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func TestWorkSubtasksLimitsStewardDecouplingAndZipArchive(t *testing.T) {
	rt, err := NewAgentRuntime(RuntimeConfig{
		DatabasePath:       filepath.Join(t.TempDir(), "runtime.sqlite3"),
		ConfigDatabasePath: newTestCoreConfigPath(t),
		AdminToken:         "admin-test-token-abcdefghijklmnopqrstuvwxyz",
		RuntimeToken:       testRuntimeToken,
		EncryptionKey:      base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{8}, 32)),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	rt.cancel()
	rt.workers.Wait()

	postWork := func(payload map[string]any) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(payload)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/jobs/workspace", bytes.NewReader(raw))
		req.Header.Set(adminTokenHeader, rt.adminToken)
		rr := httptest.NewRecorder()
		if !rt.handleNativeManagement(rr, req, "/api/v1/jobs/workspace") {
			t.Fatalf("work route not handled")
		}
		return rr
	}

	// 1. Create work with explicit steward persona.
	r1 := postWork(map[string]any{"id": "wk-sub-1", "revision": 0, "action": "create", "project": "default", "goal": "发布检查", "stewardPersonaId": "aqi"})
	if r1.Code != http.StatusOK {
		t.Fatalf("create work failed: %d %s", r1.Code, r1.Body.String())
	}

	// 2. Start 2 concurrent subtasks on distinct target files -> OK.
	r2 := postWork(map[string]any{"id": "wk-sub-1", "revision": 1, "action": "subtask_upsert", "subtask": map[string]any{"id": "s1", "title": "前端校验", "targetPath": "webui/a.ts", "status": "running"}})
	if r2.Code != http.StatusOK {
		t.Fatalf("subtask 1 failed: %d %s", r2.Code, r2.Body.String())
	}
	// Same targetPath conflict blocked.
	rSame := postWork(map[string]any{"id": "wk-sub-1", "revision": 2, "action": "subtask_upsert", "subtask": map[string]any{"id": "s-conflict", "title": "冲突写", "targetPath": "webui/a.ts", "status": "running"}})
	if rSame.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on same targetPath concurrent write, got %d", rSame.Code)
	}
	r3 := postWork(map[string]any{"id": "wk-sub-1", "revision": 2, "action": "subtask_upsert", "subtask": map[string]any{"id": "s2", "title": "后端校验", "targetPath": "go/b.go", "status": "running"}})
	if r3.Code != http.StatusOK {
		t.Fatalf("subtask 2 failed: %d %s", r3.Code, r3.Body.String())
	}
	// 3rd concurrent running subtask blocked (max 2 pilot cap).
	r3rd := postWork(map[string]any{"id": "wk-sub-1", "revision": 3, "action": "subtask_upsert", "subtask": map[string]any{"id": "s3", "title": "第三并发", "targetPath": "go/c.go", "status": "running"}})
	if r3rd.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on 3rd concurrent running subtask, got %d", r3rd.Code)
	}

	// 3. Export standard ZIP archive and verify README.md, task.json, events.jsonl, manifest.json.
	archReq := httptest.NewRequest(http.MethodGet, "/api/v1/jobs/workspace/archive?id=wk-sub-1", nil)
	archReq.Header.Set(adminTokenHeader, rt.adminToken)
	archRR := httptest.NewRecorder()
	if !rt.handleNativeManagement(archRR, archReq, "/api/v1/jobs/workspace/archive") || archRR.Code != http.StatusOK {
		t.Fatalf("archive export failed: %d %s", archRR.Code, archRR.Body.String())
	}
	zr, err := zip.NewReader(bytes.NewReader(archRR.Body.Bytes()), int64(archRR.Body.Len()))
	if err != nil {
		t.Fatalf("invalid zip archive: %v", err)
	}
	found := map[string]bool{}
	for _, f := range zr.File {
		found[f.Name] = true
	}
	for _, want := range []string{"README.md", "task.json", "events.jsonl", "manifest.json"} {
		if !found[want] {
			t.Fatalf("standard archive missing %s (got %v)", want, found)
		}
	}
}
