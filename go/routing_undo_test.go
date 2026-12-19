package main

import "testing"

func TestRoutingRevisionUndo(t *testing.T) {
	rt := newManagementRuntime(t)
	const path = "/api/v1/routing/control"
	read := func() mgmtRoutingControl {
		t.Helper()
		c, e := rt.configStore.mgmtRoutingControl()
		if e != nil {
			t.Fatal(e)
		}
		return c
	}
	put := func(code int, body map[string]any) {
		t.Helper()
		r := managementRequest(t, rt, "PUT", path, body, "admin")
		if r.Code != code {
			t.Fatalf("%d %s", r.Code, r.Body.String())
		}
	}
	initial := read()
	draft := map[string]any{"mode": "manual", "locks": map[string]string{}, "revision": initial.Revision}
	put(200, draft)
	saved := read()
	if saved.Previous == nil || saved.Previous.Mode != "auto" || saved.Revision == initial.Revision {
		t.Fatal(saved)
	}
	put(409, draft)
	draft["revision"] = saved.Revision
	put(200, draft)
	undo := map[string]any{"undo": true, "revision": saved.Revision}
	put(200, undo)
	put(409, undo)
	put(400, map[string]any{"undo": true})
	if c := read(); c.Mode != "auto" || c.Previous != nil || c.Revision == initial.Revision {
		t.Fatal(c)
	}
	ep := managementRequest(t, rt, "PUT", "/api/v1/model-endpoints/a", map[string]any{"provider": "test", "model": "a", "capabilities": []string{"chat"}}, "admin")
	if ep.Code != 200 {
		t.Fatal(ep.Body.String())
	}
	put(200, map[string]any{"mode": "manual", "locks": map[string]string{"chat": "a"}})
	locked := read()
	db := rt.configStore.db
	if _, e := db.Exec(`CREATE TRIGGER fail_undo BEFORE INSERT ON routing_undo BEGIN SELECT RAISE(ABORT,'rollback'); END`); e != nil {
		t.Fatal(e)
	}
	delete(draft, "revision")
	put(500, draft)
	if read().Revision != locked.Revision {
		t.Fatal("partial write")
	}
	if _, e := db.Exec("DROP TRIGGER fail_undo"); e != nil {
		t.Fatal(e)
	}
	put(200, draft)
	before := read()
	if _, e := db.Exec("DELETE FROM model_endpoints WHERE id='a'"); e != nil {
		t.Fatal(e)
	}
	put(409, map[string]any{"undo": true, "revision": before.Revision})
	if read().Revision != before.Revision {
		t.Fatal("stale endpoint restored")
	}
}
