package main

import (
	"fmt"
	"slices"
	"testing"
	"time"
)

// TestLocalFTS5TenThousandDocsLatencyGate enforces PRD §10.1:
// 10,000 local knowledge records exact/FTS5 search P95 <= 500ms on SQLite WAL.
func TestLocalFTS5TenThousandDocsLatencyGate(t *testing.T) {
	store, db := newTestCoreConfig(t)
	defer db.Close()
	_ = store

	tx, err := db.Begin()
	if err != nil {
		t.Fatalf("begin seed tx: %v", err)
	}
	stmt, err := tx.Prepare(`INSERT INTO knowledge_chunks_fts(chunk_id, namespace, title, content) VALUES (?, 'default', ?, ?)`)
	if err != nil {
		_ = tx.Rollback()
		t.Fatalf("prepare fts insert: %v", err)
	}
	for i := 0; i < 10000; i++ {
		title := fmt.Sprintf("项目文档-%05d 架构与发布记录", i)
		body := fmt.Sprintf("Nisoo 本地优先工作区第 %05d 号资料，涵盖版本 v1.4.%d 验收清单与回执编号 REC-%05d。", i, i%10, i)
		if _, err := stmt.Exec(fmt.Sprintf("chunk-%05d", i), title, body); err != nil {
			_ = stmt.Close()
			_ = tx.Rollback()
			t.Fatalf("insert row %d: %v", i, err)
		}
	}
	_ = stmt.Close()
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit 10k fts rows: %v", err)
	}

	queries := []string{
		`"REC-09876"`, `"REC-00123"`, `"REC-05432"`, `"项目文档-07777"`, `"项目文档-02048"`,
		`"v1.4.7"`, `"REC-09999"`, `"REC-04200"`, `"项目文档-00001"`, `"REC-06500"`,
		`"REC-01111"`, `"REC-03333"`, `"REC-08888"`, `"项目文档-09000"`, `"REC-07123"`,
		`"REC-02500"`, `"REC-04999"`, `"REC-08001"`, `"项目文档-05000"`, `"REC-09500"`,
	}
	durations := make([]time.Duration, 0, len(queries))
	for _, q := range queries {
		start := time.Now()
		rows, qErr := db.Query(`SELECT chunk_id, bm25(knowledge_chunks_fts) FROM knowledge_chunks_fts WHERE knowledge_chunks_fts MATCH ? AND namespace = 'default' ORDER BY bm25(knowledge_chunks_fts) LIMIT 10`, q)
		if qErr != nil {
			t.Fatalf("fts query %s: %v", q, qErr)
		}
		hits := 0
		for rows.Next() {
			var id string
			var score float64
			if err := rows.Scan(&id, &score); err != nil {
				_ = rows.Close()
				t.Fatalf("scan: %v", err)
			}
			hits++
		}
		_ = rows.Close()
		elapsed := time.Since(start)
		if hits == 0 {
			t.Fatalf("expected hits for %s, got 0", q)
		}
		durations = append(durations, elapsed)
	}
	slices.Sort(durations)
	p50 := durations[len(durations)/2]
	p95 := durations[(len(durations)*95)/100]
	t.Logf("10,000-row FTS5 trigram search latency: p50=%v p95=%v max=%v", p50, p95, durations[len(durations)-1])
	if p95 > 500*time.Millisecond {
		t.Fatalf("PRD §10.1 gate violated: 10k local FTS5 search P95=%v > 500ms", p95)
	}
}
