package main

import (
	"fmt"
	"strings"
	"testing"
)

func BenchmarkKeywordKnowledge(b *testing.B) {
	store, err := openCoreConfigStore(b.TempDir() + "/core.sqlite3")
	if err != nil {
		b.Fatal(err)
	}
	defer store.Close()
	if _, err = store.db.Exec(`INSERT INTO integration_settings (id,config_json,updated_at) VALUES ('retrieval_policy','{"mode":"keyword"}','') ON CONFLICT(id) DO UPDATE SET config_json=excluded.config_json`); err != nil {
		b.Fatal(err)
	}
	runtime := &AgentRuntime{configStore: store}
	ctx := withPatchRouteSkippedCheck(b.Context())
	for i := 0; i < 200; i++ {
		content := fmt.Sprintf("编号 CASE%05d。", i) + strings.Repeat("日常知识库的分块检索测试。", 100)
		if _, err = store.db.Exec(`INSERT INTO knowledge_documents (id,namespace,title,source_uri,content,content_hash,metadata_json,created_at,updated_at) VALUES (?, 'default','资料','',?,?,'{}','','')`, fmt.Sprint(i), content, knowledgeChunkHash(content)); err != nil {
			b.Fatal(err)
		}
	}
	for _, q := range []string{"CASE00123", "NOTFOUND"} {
		b.Run(q, func(b *testing.B) {
			search := func() {
				got, err := runtime.searchRuntimeKnowledge(ctx, "default", q)
				if err != nil || (len(got) > 0) != (q == "CASE00123") {
					b.Fatalf("%q: %d results, %v", q, len(got), err)
				}
			}
			search()
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				search()
			}
		})
	}
}
