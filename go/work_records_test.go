package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const workURL = "/api/v1/jobs/workspace"

func workFixture(t *testing.T) *AgentRuntime {
	rt := newManagementRuntime(t)
	rt.db = rt.configStore.db
	rt.aead = durableJobTestAEAD(t)
	return rt
}
func workCall(t *testing.T, rt *AgentRuntime, edit workEdit, code int) workRecord {
	t.Helper()
	rec := managementRequest(t, rt, "POST", workURL, edit, "admin")
	if rec.Code != code {
		t.Fatalf("%s: %d %s", edit.Action, rec.Code, rec.Body.String())
	}
	var body struct{ Data workRecord }
	managementData(t, rec, &body)
	return body.Data
}
func TestWorkHandoff(t *testing.T) {
	rt := workFixture(t)
	ctx := t.Context()
	for _, method := range []string{"GET", "POST"} {
		if rec := managementRequest(t, rt, method, workURL, nil, "runtime"); rec.Code != 401 {
			t.Fatal(rec.Code)
		}
	}
	create := workEdit{ID: "test-work", Action: "create", Goal: "核对收据", Project: "test"}
	workCall(t, rt, create, 200)
	v := workCall(t, rt, create, 200)
	if v.Revision != 1 {
		t.Fatal(v)
	}
	step := func(action string, code int) {
		t.Helper()
		next := workCall(t, rt, workEdit{ID: v.ID, Revision: v.Revision, Action: action, Result: "成果1", Rule: "已确认", Next: "查验", Target: "dsh"}, code)
		if code == 200 {
			v = next
		}
	}
	step("save", 200)
	step("rule", 200)
	if !v.RuleConfirmed {
		t.Fatal(v)
	}
	step("withdraw", 200)
	workCall(t, rt, workEdit{ID: v.ID, Revision: 2, Action: "save", Rule: "已确认"}, 409)
	step("offer", 200)
	step("save", 400)
	step("finish", 400)
	if v.Holder != "manual" || v.Offer == nil || v.Offer.IncludeResult {
		t.Fatal(v)
	}
	if _, err := rt.transitionDurableJob(ctx, v.ID, "resume", "admin"); err == nil {
		t.Fatal("queued a manual job")
	}
	if _, err := rt.updateDurableJobGoal(ctx, v.ID, "changed", "admin"); err == nil {
		t.Fatal("changed frozen goal")
	}
	rt.reconcileDurableJobs(ctx)
	if _, found, err := rt.claimDurableJob(ctx, "test"); err != nil || found {
		t.Fatal(found, err)
	}
	step("accept", 200)
	if v.Holder != "dsh" || v.Rule != "" || v.Offer != nil {
		t.Fatal(v)
	}
	step("finish", 200)
	step("reopen", 200)
	events, err := rt.durableJobEvents(ctx, v.ID)
	b, _ := json.Marshal(events)
	if err != nil || len(events) != v.Revision || strings.Contains(string(b), "成果1") {
		t.Fatal(err, string(b))
	}
	v.Offer = &workOffer{Target: "manual", Expires: time.Now().Add(-time.Minute)}
	if rt.editWork(&v, workEdit{Action: "accept", Target: "manual"}) == nil {
		t.Fatal("expired offer accepted")
	}
}
func TestWorkRevisionRace(t *testing.T) {
	rt := workFixture(t)
	v := workCall(t, rt, workEdit{ID: "race", Action: "create", Goal: "核对", Project: "sample"}, 200)
	var wg sync.WaitGroup
	codes := make(chan int, 2)
	for _, text := range []string{"left", "right"} {
		wg.Go(func() {
			rec := managementRequest(t, rt, "POST", workURL, workEdit{ID: v.ID, Revision: 1, Action: "save", Result: text}, "admin")
			codes <- rec.Code
		})
	}
	wg.Wait()
	close(codes)
	counts := map[int]int{}
	for c := range codes {
		counts[c]++
	}
	if counts[409] != 1 || counts[200] != 1 {
		t.Fatal(counts)
	}
}
func TestWorkFiles(t *testing.T) {
	rt := workFixture(t)
	dir := t.TempDir()
	if rec := managementRequest(t, rt, "PUT", "/api/v1/workbench/config", map[string]any{"workspaceDir": dir}, "admin"); rec.Code != 200 {
		t.Fatal(rec.Body.String())
	}
	for file, body := range map[string]string{"a.md": "first", "b.md": "second", "mine.md": "---\nprivacy: local_only\n---\nprivate"} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	v := workCall(t, rt, workEdit{ID: "files", Action: "create", Project: "p", Goal: "report"}, 200)
	edit := workEdit{ID: v.ID, Revision: 1, Action: "verify", Paths: []string{"b.md", "a.md"}}
	v = workCall(t, rt, edit, 200)
	if len(v.Files) != 2 || v.Files[0].Path != "a.md" || len(v.Files[0].Digest) != 64 {
		t.Fatal(v)
	}
	edit.Revision = 2
	edit.Paths = []string{"a.md", "mine.md"}
	workCall(t, rt, edit, 400)
	rows, err := rt.readWork(t.Context(), v.ID)
	if err != nil || len(rows) != 1 || rows[0].Revision != 2 || len(rows[0].Files) != 2 {
		t.Fatal(rows, err)
	}
}

func TestWorkWriteOnce(t *testing.T) {
	rt := workFixture(t)
	dir := t.TempDir()
	if rec := managementRequest(t, rt, "PUT", "/api/v1/workbench/config", map[string]any{"workspaceDir": dir}, "admin"); rec.Code != 200 {
		t.Fatal(rec.Body.String())
	}
	v := workCall(t, rt, workEdit{Action: "create", ID: "approval", Goal: "review", Project: "test"}, 200)
	step := func(action string) {
		t.Helper()
		v = workCall(t, rt, workEdit{Action: action, ID: v.ID, Revision: v.Revision, Result: "ready"}, 200)
	}
	step("save")
	step("plan")
	target := filepath.Join(dir, v.Plan.Path)
	step("reject")
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatal("rejected write")
	}
	step("plan")
	expired := *v.Plan
	expired.Expires = time.Now().Add(-time.Minute)
	copy := v
	copy.Plan = &expired
	if rt.editWork(&copy, workEdit{Action: "approve"}) == nil {
		t.Fatal("approved expired plan")
	}
	if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
		t.Fatal(err)
	}
	target = filepath.Join(dir, v.Plan.Path)
	if err := os.WriteFile(target, []byte("user"), 0600); err != nil {
		t.Fatal(err)
	}
	step("approve")
	if v.Plan.State != "occupied" {
		t.Fatal(v)
	}
	if b, _ := os.ReadFile(target); string(b) != "user" {
		t.Fatal("user file overwritten")
	}
	step("plan")
	rev := v.Revision
	step("approve")
	if v.Plan.State != "verified" {
		t.Fatal(v.Plan)
	}
	workCall(t, rt, workEdit{ID: v.ID, Action: "approve", Revision: rev}, 409)
	body, err := os.ReadFile(filepath.Join(dir, v.Plan.Path))
	if err != nil || !strings.Contains(string(body), "privacy: local_only") {
		t.Fatal(err)
	}
	step("plan")
	if err = rt.editWork(&v, workEdit{Action: "approve"}); err != nil {
		t.Fatal(err)
	}
	v.Revision++
	if err = rt.persistWork(t.Context(), v, durableJobCheckpointed, "approve"); err != nil {
		t.Fatal(err)
	}
	rt.reconcileDurableJobs(t.Context())
	step("reconcile")
	if v.Plan.State != "unknown" {
		t.Fatal(v)
	}
	if _, err := os.Stat(filepath.Join(dir, v.Plan.Path)); !os.IsNotExist(err) {
		t.Fatal("replayed write")
	}
	step("abandon")
}

func TestWorkProgress(t *testing.T) {
	rt := workFixture(t)
	v := workCall(t, rt, workEdit{ID: "events", Action: "create", Project: "private-project", Source: "private-session", Goal: "核对资料"}, 200)
	for _, action := range []string{"save", "rule", "withdraw", "plan"} {
		v = workCall(t, rt, workEdit{ID: v.ID, Revision: v.Revision, Action: action, Result: "private-result", Next: "private-next", Rule: "private-rule"}, 200)
	}
	url := workURL + "?view=progress&id=" + v.ID
	for _, path := range []string{url, "/api/v1/memories", "/api/v1/memories/1"} {
		if rec := managementRequest(t, rt, "GET", path, nil, "runtime"); rec.Code != 401 {
			t.Fatal(path, rec.Code)
		}
	}
	rec := managementRequest(t, rt, "GET", url, nil, "admin")
	if rec.Code != 200 || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatal(rec.Code, rec.Header())
	}
	for _, private := range []string{"private-", v.Plan.Path, v.Plan.Digest, "holder", "payload", "approvalToken"} {
		if strings.Contains(rec.Body.String(), private) {
			t.Fatal("unexpected detail in progress", private)
		}
	}
	var body struct {
		Data struct {
			Revision    int
			Goal, State string
			Events      []struct {
				ID   int64
				Kind string
			}
		}
	}
	managementData(t, rec, &body)
	d := body.Data
	if d.Revision != v.Revision || d.Goal != v.Goal || d.State != "proposed" || len(d.Events) != d.Revision || d.Events[0].Kind != "work_plan" {
		t.Fatal(d)
	}
	for i := 1; i < len(d.Events); i++ {
		if d.Events[i].ID >= d.Events[i-1].ID {
			t.Fatal(d.Events)
		}
	}
	rt.workFileActions.Store(v.ID, struct{}{})
	for _, action := range []string{"abandon", "reconcile", "approve"} {
		workCall(t, rt, workEdit{ID: v.ID, Revision: v.Revision, Action: action}, 409)
	}
	rt.workFileActions.Delete(v.ID)
	workCall(t, rt, workEdit{ID: v.ID, Revision: v.Revision, Action: "reject"}, 200)
	workCall(t, rt, workEdit{ID: v.ID, Revision: v.Revision, Action: "approve"}, 409)
}
