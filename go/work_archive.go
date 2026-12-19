package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"mime"
	"net/http"
	"strings"
	"time"
)

// handleWorkArchive exports a PRD 8.2 standard offline archive (.zip) containing
// README.md, task.json, events.jsonl and manifest.json (with SHA-256 digests, zero secrets).
func (a *AgentRuntime) handleWorkArchive(w http.ResponseWriter, r *http.Request) error {
	if r.Method != http.MethodGet {
		return mgmtMethodNotAllowed()
	}
	if a.aead == nil {
		return &coreAPIError{status: 503, code: "work_unavailable", message: "本机加密存储尚未就绪。"}
	}
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	if id == "" {
		return coreInvalid("请指定事务编号 id")
	}
	items, err := a.readWork(r.Context(), id)
	if err != nil {
		return err
	}
	if len(items) == 0 {
		return mgmtNotFound("work")
	}
	v := items[0]
	receipts, err := a.listExecutionReceipts(r.Context(), "", v.ID, 101)
	if err != nil {
		return err
	}
	eventsTruncated := len(receipts) > 100
	if eventsTruncated {
		receipts = receipts[:100]
	}

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	digests := map[string]string{}
	addEntry := func(name string, content []byte) error {
		fw, err := zw.Create(name)
		if err != nil {
			return err
		}
		if _, err := fw.Write(content); err != nil {
			return err
		}
		sum := sha256.Sum256(content)
		digests[name] = hex.EncodeToString(sum[:])
		return nil
	}

	readme := fmt.Sprintf("# Nisoo 事务离线标准归档\n\n- 事务编号: `%s`\n- 所属项目: %s\n- 目标: %s\n- 状态: `%s` (版本 v%d)\n- 负责管家: %s\n- 当前执行方: %s\n- 导出时间: %s\n\n## 成果摘要\n\n%s\n\n## 下一步\n\n%s\n\n> 本归档为纯本地离线包，不含任何 API 密钥或环境变量凭据。\n",
		v.ID, v.Project, v.Goal, v.Status, v.Revision,
		firstNonEmpty(v.StewardPersonaID, "未指定"), v.Holder,
		time.Now().UTC().Format(time.RFC3339),
		firstNonEmpty(v.Result, "（暂无）"),
		firstNonEmpty(v.Next, "（暂无）"),
	)
	if err := addEntry("README.md", []byte(readme)); err != nil {
		return err
	}

	taskJSON, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if err := addEntry("task.json", taskJSON); err != nil {
		return err
	}

	var eventsBuf bytes.Buffer
	for _, rc := range receipts {
		line, _ := json.Marshal(rc)
		eventsBuf.Write(line)
		eventsBuf.WriteByte('\n')
	}
	if eventsBuf.Len() == 0 {
		line, _ := json.Marshal(map[string]any{
			"event":    "snapshot",
			"workId":   v.ID,
			"revision": v.Revision,
			"status":   v.Status,
			"time":     v.Updated,
		})
		eventsBuf.Write(line)
		eventsBuf.WriteByte('\n')
	}
	if err := addEntry("events.jsonl", eventsBuf.Bytes()); err != nil {
		return err
	}

	manifestPayload := map[string]any{
		"format":          "nisoo-task-archive-v1",
		"workId":          v.ID,
		"revision":        v.Revision,
		"exportedAt":      time.Now().UTC().Format(time.RFC3339),
		"sha256":          digests,
		"secretsFree":     true,
		"eventsTruncated": eventsTruncated,
	}
	manifestJSON, _ := json.MarshalIndent(manifestPayload, "", "  ")
	if err := addEntry("manifest.json", manifestJSON); err != nil {
		return err
	}

	if err := zw.Close(); err != nil {
		return err
	}

	safeID := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-' {
			return r
		}
		return '_'
	}, v.ID)
	filename := fmt.Sprintf("nisoo-task-%s-v%d.zip", safeID, v.Revision)
	disposition := mime.FormatMediaType("attachment", map[string]string{"filename": filename})
	if disposition == "" {
		disposition = "attachment"
	}

	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", disposition)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(buf.Bytes())
	return nil
}
