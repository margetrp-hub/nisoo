package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWebReaderExtractAndSaveToKnowledge(t *testing.T) {
	rt := newCompleteManagementRuntime(t)
	rt.webFetchAllowLoopbackForTest = true

	pageSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html>
<html>
<head><title>Erdaí 架构手记</title></head>
<body>
  <nav>导航栏 首页 关于 退出</nav>
  <main>
    <article>
      <h1>阿栖双时序记忆与沙箱画布设计</h1>
      <p>阿栖通过双时序记忆记录用户偏好的演变过程，而不会粗暴丢弃历史。</p>
      <p>配合独立隔离的 HTML/SVG 沙箱画布，所有小工具都能在安全环境中直接运行。</p>
    </article>
  </main>
  <footer>版权所有</footer>
</body>
</html>`))
	}))
	defer pageSrv.Close()

	res := managementRequest(t, rt, http.MethodPost, "/api/v1/reader/extract", map[string]any{
		"url":             pageSrv.URL + "/article/v028",
		"saveToKnowledge": true,
		"namespace":       "reader-notes",
	}, "admin")
	if res.Code != http.StatusOK {
		t.Fatalf("reader extract failed: status=%d body=%s", res.Code, res.Body.String())
	}
	var env struct {
		Data webReadResult `json:"data"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	if !env.Data.OK || !strings.Contains(env.Data.Title, "架构") || !strings.Contains(env.Data.Markdown, "双时序记忆") {
		t.Fatalf("unexpected reader result: %+v", env.Data)
	}
	if !env.Data.SavedToKnowledge || env.Data.SavedDocID == "" || env.Data.Namespace != "reader-notes" {
		t.Fatalf("expected knowledge save metadata, got %+v", env.Data)
	}

	var storedTitle string
	if err := rt.configStore.db.QueryRow(`SELECT title FROM knowledge_documents WHERE id = ?`, env.Data.SavedDocID).Scan(&storedTitle); err != nil {
		t.Fatalf("expected saved document in DB: %v", err)
	}
	if storedTitle == "" {
		t.Fatal("stored title is empty")
	}
}

func TestWebReaderBlocksPrivateNetworkSSRF(t *testing.T) {
	rt := newCompleteManagementRuntime(t)
	rt.webFetchAllowLoopbackForTest = false

	res := managementRequest(t, rt, http.MethodPost, "/api/v1/reader/extract", map[string]any{
		"url": "http://169.254.169.254/latest/meta-data/",
	}, "admin")
	if res.Code == http.StatusOK {
		t.Fatalf("expected SSRF private network block, got 200: %s", res.Body.String())
	}
}
