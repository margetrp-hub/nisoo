package main

import (
	"strings"
	"testing"
)

func TestCoreSchemaSeedsNisooGuideAndGenericConversationSkill(t *testing.T) {
	_, db := newTestCoreConfig(t)
	defer db.Close()
	var source, content string
	if err := db.QueryRow(`SELECT source_uri, content FROM knowledge_documents WHERE id = 'nisoo-getting-started'`).Scan(&source, &content); err != nil {
		t.Fatal(err)
	}
	if source != "https://nisoo.local/docs/getting-started" || !strings.Contains(content, "OpenAI SDK") {
		t.Fatalf("Nisoo guide source=%q content=%q", source, content)
	}
	var legacyEnabledPlugins int
	if err := db.QueryRow(`SELECT count(*) FROM agent_plugins WHERE id IN ('sub2api-channel-monitor', 'affiliate-invite') AND enabled = 1`).Scan(&legacyEnabledPlugins); err != nil {
		t.Fatal(err)
	}
	if legacyEnabledPlugins != 0 {
		t.Fatalf("fresh install must disable legacy/retired plugins by default, got %d enabled", legacyEnabledPlugins)
	}
	var requiredTools string
	if err := db.QueryRow(`SELECT required_tools_json FROM skills WHERE id = 'knowledge-gap-search'`).Scan(&requiredTools); err != nil {
		t.Fatal(err)
	}
	if requiredTools != `["grok_web_search"]` {
		t.Fatalf("knowledge gap tools = %s", requiredTools)
	}
}
