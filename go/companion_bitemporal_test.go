package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestBiTemporalRelationshipMemoryEvolutionAndGraph(t *testing.T) {
	rt := newCompleteManagementRuntime(t)

	firstRes := managementRequest(t, rt, http.MethodPost, "/api/v1/relationship/memories", map[string]any{
		"personaId":  "erdai",
		"category":   "preference",
		"title":      "咖啡偏好",
		"content":    "以前喜欢喝「拿铁」，加两泵糖",
		"importance": 4,
		"pinned":     true,
	}, "admin")
	if firstRes.Code != http.StatusCreated {
		t.Fatalf("first create status = %d body=%s", firstRes.Code, firstRes.Body.String())
	}
	var firstEnv struct {
		Data relationshipMemoryRecord `json:"data"`
	}
	if err := json.Unmarshal(firstRes.Body.Bytes(), &firstEnv); err != nil {
		t.Fatal(err)
	}
	firstID := firstEnv.Data.ID
	if firstID == "" || firstEnv.Data.ValidFrom == "" {
		t.Fatalf("expected valid id and validFrom, got %+v", firstEnv.Data)
	}

	secondRes := managementRequest(t, rt, http.MethodPost, "/api/v1/relationship/memories", map[string]any{
		"personaId":  "erdai",
		"category":   "preference",
		"title":      "咖啡偏好",
		"content":    "最近改喝「冰美式」，晚上九点后不喝咖啡",
		"importance": 5,
		"pinned":     true,
	}, "admin")
	if secondRes.Code != http.StatusCreated {
		t.Fatalf("second create status = %d body=%s", secondRes.Code, secondRes.Body.String())
	}
	var secondEnv struct {
		Data relationshipMemoryRecord `json:"data"`
	}
	if err := json.Unmarshal(secondRes.Body.Bytes(), &secondEnv); err != nil {
		t.Fatal(err)
	}
	if secondEnv.Data.SupersededID != firstID {
		t.Fatalf("expected supersededId=%q, got %+v", firstID, secondEnv.Data)
	}

	// Default list should contain only active memory (冰美式), excluding superseded history (拿铁).
	activeRes := managementRequest(t, rt, http.MethodGet, "/api/v1/relationship/memories?personaId=erdai", nil, "admin")
	if activeRes.Code != http.StatusOK {
		t.Fatalf("active list status = %d", activeRes.Code)
	}
	var activeEnv struct {
		Data struct {
			Items []relationshipMemoryRecord `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(activeRes.Body.Bytes(), &activeEnv); err != nil {
		t.Fatal(err)
	}
	if len(activeEnv.Data.Items) != 1 || activeEnv.Data.Items[0].ID != secondEnv.Data.ID {
		t.Fatalf("expected single active memory %q, got %+v", secondEnv.Data.ID, activeEnv.Data.Items)
	}

	// History query must preserve both active and superseded versions linked together.
	histRes := managementRequest(t, rt, http.MethodGet, "/api/v1/relationship/memories?personaId=erdai&includeHistory=1", nil, "admin")
	if histRes.Code != http.StatusOK {
		t.Fatalf("history list status = %d", histRes.Code)
	}
	var histEnv struct {
		Data struct {
			Items []relationshipMemoryRecord `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(histRes.Body.Bytes(), &histEnv); err != nil {
		t.Fatal(err)
	}
	if len(histEnv.Data.Items) != 2 {
		t.Fatalf("expected 2 items in bi-temporal history, got %d", len(histEnv.Data.Items))
	}
	var foundOld, foundNew bool
	for _, it := range histEnv.Data.Items {
		if it.ID == firstID && it.ValidUntil != "" && it.SupersededBy == secondEnv.Data.ID {
			foundOld = true
		}
		if it.ID == secondEnv.Data.ID && it.ValidUntil == "" {
			foundNew = true
		}
	}
	if !foundOld || !foundNew {
		t.Fatalf("unexpected evolution chain: %+v", histEnv.Data.Items)
	}

	// Prompt formatting must inject only current active memory, never stale history.
	prompt := rt.configStore.formatRelationshipMemoryPrompt("erdai", 10)
	if prompt == "" || !strings.Contains(prompt, "冰美式") || strings.Contains(prompt, "拿铁") {
		t.Fatalf("unexpected formatted prompt: %s", prompt)
	}

	// Graph endpoint returns core + category + memories + entities + superseded_by edge.
	graphRes := managementRequest(t, rt, http.MethodGet, "/api/v1/relationship/memories/graph?personaId=erdai", nil, "admin")
	if graphRes.Code != http.StatusOK {
		t.Fatalf("graph status = %d body=%s", graphRes.Code, graphRes.Body.String())
	}
	var graphEnv struct {
		Data struct {
			Nodes []memoryGraphNode `json:"nodes"`
			Edges []memoryGraphEdge `json:"edges"`
			Stats struct {
				ActiveCount  int `json:"activeCount"`
				HistoryCount int `json:"historyCount"`
			} `json:"stats"`
		} `json:"data"`
	}
	if err := json.Unmarshal(graphRes.Body.Bytes(), &graphEnv); err != nil {
		t.Fatal(err)
	}
	if graphEnv.Data.Stats.ActiveCount != 1 || graphEnv.Data.Stats.HistoryCount != 1 {
		t.Fatalf("unexpected graph stats: %+v", graphEnv.Data.Stats)
	}
	hasSupersedeEdge := false
	for _, e := range graphEnv.Data.Edges {
		if e.Kind == "superseded_by" && e.From == "mem:"+firstID && e.To == "mem:"+secondEnv.Data.ID {
			hasSupersedeEdge = true
		}
	}
	if !hasSupersedeEdge {
		t.Fatalf("expected superseded_by edge in graph edges: %+v", graphEnv.Data.Edges)
	}
}
