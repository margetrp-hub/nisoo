package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"path"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	defaultWebReaderMaxChars = 4800
	hardWebReaderMaxChars    = 12000
	chatAutoWebReadMaxChars  = 2400
)

var chatURLCandidatePattern = regexp.MustCompile(`https?://[^\s<>"'` + "`" + `\)\]]+`)

type webReadResult struct {
	OK               bool   `json:"ok"`
	URL              string `json:"url"`
	Title            string `json:"title"`
	ContentType      string `json:"contentType"`
	Markdown         string `json:"markdown"`
	Excerpt          string `json:"excerpt"`
	CharCount        int    `json:"charCount"`
	Truncated        bool   `json:"truncated"`
	SavedToKnowledge bool   `json:"savedToKnowledge,omitempty"`
	SavedDocID       string `json:"savedDocId,omitempty"`
	Namespace        string `json:"namespace,omitempty"`
}

func extractFirstChatPublicURL(text string) string {
	matches := chatURLCandidatePattern.FindAllString(text, 4)
	for _, raw := range matches {
		trimmed := strings.TrimRight(raw, ".,;:!?，。！？、；：）】》\"'")
		if trimmed == "" {
			continue
		}
		lower := strings.ToLower(trimmed)
		if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") {
			continue
		}
		ext := strings.ToLower(path.Ext(strings.SplitN(strings.SplitN(lower, "?", 2)[0], "#", 2)[0]))
		switch ext {
		case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".svg", ".ico", ".bmp", ".mp3", ".wav", ".ogg", ".m4a", ".mp4", ".webm":
			continue
		}
		return trimmed
	}
	return ""
}

func (a *AgentRuntime) extractWebPageDocument(
	ctx context.Context,
	rawURL string,
	maxChars int,
	saveToKnowledge bool,
	namespace string,
) (webReadResult, error) {
	out, _, err := a.executeUnifiedMCPWebRead(ctx, rawURL, maxChars, saveToKnowledge, namespace)
	return out, err
}

func (a *AgentRuntime) finalizeWebReadResult(
	finalURL, title, contentType, markdown string,
	maxChars int,
	saveToKnowledge bool,
	namespace string,
) (webReadResult, error) {
	if strings.TrimSpace(title) == "" {
		title = truncateRunes(finalURL, 72)
	}
	charCount := utf8.RuneCountInString(markdown)
	truncated := false
	excerpt := markdown
	if charCount > maxChars {
		excerpt = truncateRunesExact(markdown, maxChars) + "\n...(正文已按长度上限截断)"
		truncated = true
	}
	out := webReadResult{
		OK:          true,
		URL:         finalURL,
		Title:       title,
		ContentType: strings.TrimSpace(strings.Split(contentType, ";")[0]),
		Markdown:    excerpt,
		Excerpt:     truncateRunes(collapseInlineSpace(excerpt), 280),
		CharCount:   charCount,
		Truncated:   truncated,
	}
	if saveToKnowledge && a.configStore != nil && a.configStore.db != nil && strings.TrimSpace(markdown) != "" {
		docID, ns, saveErr := a.configStore.saveWebReaderDocument(title, finalURL, markdown, namespace)
		if saveErr != nil {
			return webReadResult{}, saveErr
		}
		out.SavedToKnowledge = true
		out.SavedDocID = docID
		out.Namespace = ns
	}
	return out, nil
}

func (a *AgentRuntime) extractWebPageDocumentNative(
	ctx context.Context,
	rawURL string,
	maxChars int,
	saveToKnowledge bool,
	namespace string,
) (webReadResult, error) {
	return a.extractWebPageDocumentNativeWithOptions(ctx, rawURL, maxChars, saveToKnowledge, namespace, false)
}

func (a *AgentRuntime) extractWebPageDocumentNativeWithOptions(
	ctx context.Context,
	rawURL string,
	maxChars int,
	saveToKnowledge bool,
	namespace string,
	skipFxTwitter bool,
) (webReadResult, error) {
	if a == nil {
		return webReadResult{}, errors.New("runtime is unavailable")
	}
	if maxChars <= 0 {
		maxChars = defaultWebReaderMaxChars
	}
	if maxChars < 200 {
		maxChars = 200
	}
	if maxChars > hardWebReaderMaxChars {
		maxChars = hardWebReaderMaxChars
	}
	if !skipFxTwitter {
		if title, md, finalURL, ok := a.tryFetchXPostViaFxTwitter(ctx, rawURL); ok {
			return a.finalizeWebReadResult(finalURL, title, "text/markdown", md, maxChars, saveToKnowledge, namespace)
		}
	}
	finalURL, contentType, body, err := a.safeFetchURL(ctx, rawURL)
	if err != nil {
		return webReadResult{}, err
	}
	rawText := string(body)
	lowerCT := strings.ToLower(contentType)
	title := ""
	var markdown string
	head := strings.ToLower(utf8Prefix(rawText, 256))
	if strings.Contains(lowerCT, "html") ||
		strings.Contains(head, "<html") ||
		strings.Contains(head, "<body") {
		title, markdown = extractReadableWebpage(rawText, finalURL)
	} else {
		markdown = collapseReadableLines(rawText)
	}
	return a.finalizeWebReadResult(finalURL, title, contentType, markdown, maxChars, saveToKnowledge, namespace)
}

func (s *coreConfigStore) saveWebReaderDocument(title, sourceURL, markdown, rawNamespace string) (string, string, error) {
	if s == nil || s.db == nil {
		return "", "", errors.New("knowledge database is unavailable")
	}
	nsInput := strings.TrimSpace(rawNamespace)
	if nsInput == "" {
		_ = s.db.QueryRow(`SELECT knowledge_namespace FROM runtime_config WHERE id = 1`).Scan(&nsInput)
	}
	namespace, err := normalizeCoreNamespace(nsInput)
	if err != nil {
		namespace = "default"
	}
	if err = s.ensureKnowledgeBaseNamespace(namespace); err != nil {
		return "", "", err
	}
	cleanContent := strings.TrimSpace(markdown)
	if cleanContent == "" {
		return "", "", coreInvalid("extracted webpage content is empty")
	}
	sum := sha256.Sum256([]byte(cleanContent))
	contentHash := hex.EncodeToString(sum[:])
	now := mgmtNow()
	metaRaw, _ := json.Marshal(map[string]any{
		"source":     "web_reader",
		"source_uri": sourceURL,
		"fetched_at": now,
	})

	// Return existing document if identical content already lives in this namespace.
	var existingID string
	if err = s.db.QueryRow(`SELECT id FROM knowledge_documents WHERE namespace = ? AND content_hash = ?`, namespace, contentHash).
		Scan(&existingID); err == nil && existingID != "" {
		if _, updErr := s.db.Exec(`UPDATE knowledge_documents SET title = ?, source_uri = ?, updated_at = ? WHERE id = ?`,
			truncateRunes(title, 180), sourceURL, now, existingID); updErr != nil {
			return "", "", updErr
		}
		return existingID, namespace, nil
	} else if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", "", err
	}

	// Update existing document when same URL was previously ingested with older content.
	var sameURLID string
	if err = s.db.QueryRow(`SELECT id FROM knowledge_documents WHERE namespace = ? AND source_uri = ?`, namespace, sourceURL).
		Scan(&sameURLID); err == nil && sameURLID != "" {
		_, err = s.db.Exec(`
			UPDATE knowledge_documents
			SET title = ?, content = ?, content_hash = ?, metadata_json = ?, updated_at = ?
			WHERE id = ?
		`, truncateRunes(title, 180), cleanContent, contentHash, string(metaRaw), now, sameURLID)
		if err != nil {
			return "", "", err
		}
		return sameURLID, namespace, nil
	} else if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", "", err
	}

	docID, idErr := randomID("doc")
	if idErr != nil {
		return "", "", idErr
	}
	_, err = s.db.Exec(`
		INSERT INTO knowledge_documents (
			id, namespace, title, source_uri, content, content_hash, metadata_json, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, docID, namespace, truncateRunes(title, 180), sourceURL, cleanContent, contentHash, string(metaRaw), now, now)
	if err != nil {
		return "", "", err
	}
	return docID, namespace, nil
}

func (a *AgentRuntime) handleWebReaderExtractAPI(w http.ResponseWriter, r *http.Request) error {
	if r.Method != http.MethodPost {
		return mgmtMethodNotAllowed()
	}
	var payload struct {
		URL             string `json:"url"`
		MaxChars        int    `json:"maxChars"`
		SaveToKnowledge bool   `json:"saveToKnowledge"`
		Namespace       string `json:"namespace"`
	}
	if _, err := decodeCoreObject(r, coreFieldSet("url", "maxChars", "saveToKnowledge", "namespace"), "web reader request", &payload); err != nil {
		return err
	}
	rawURL := strings.TrimSpace(payload.URL)
	if rawURL == "" {
		return coreInvalid("url is required")
	}
	reqCtx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	res, err := a.extractWebPageDocument(reqCtx, rawURL, payload.MaxChars, payload.SaveToKnowledge, payload.Namespace)
	if err != nil {
		errMsg := err.Error()
		switch {
		case strings.Contains(errMsg, "blocked_private_network"):
			return coreInvalid("blocked_private_network")
		case strings.Contains(errMsg, "url is required"),
			strings.Contains(errMsg, "url is invalid"),
			strings.Contains(errMsg, "only http and https URLs are allowed"),
			strings.Contains(errMsg, "url host is missing"):
			return coreInvalid(errMsg)
		}
		return &coreAPIError{status: http.StatusBadGateway, code: "web_read_failed", message: errMsg}
	}
	mgmtWriteData(w, http.StatusOK, res)
	return nil
}

func (a *AgentRuntime) enrichMobileMessagesWithWebReader(
	ctx context.Context,
	messages []openAIChatMsgInput,
	latestUserText string,
	sink *streamEventSink,
) ([]openAIChatMsgInput, map[string]any) {
	detectedURL := extractFirstChatPublicURL(latestUserText)
	if detectedURL == "" {
		return messages, nil
	}
	if sink != nil && sink.OnStatus != nil {
		sink.OnStatus("正在净读网页正文…")
	}
	readCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	res, err := a.extractWebPageDocument(readCtx, detectedURL, chatAutoWebReadMaxChars, false, "")
	if err != nil {
		log.Printf("[nisoo:web-read] auto read %s failed: %v", detectedURL, err)
		if sink != nil && sink.OnStatus != nil {
			sink.OnStatus("网页净读失败，已按原链接文本继续")
		}
		return messages, nil
	}
	if strings.TrimSpace(res.Markdown) == "" {
		return messages, nil
	}
	injectedBlock := "\n\n[网页净读摘要 | 标题：" + res.Title + " | 链接：" + res.URL + "]\n" + res.Markdown
	cloned := make([]openAIChatMsgInput, len(messages))
	copy(cloned, messages)
	for i := len(cloned) - 1; i >= 0; i-- {
		if !strings.EqualFold(strings.TrimSpace(cloned[i].Role), "user") {
			continue
		}
		txt, imgs := extractOpenAIMessageContent(cloned[i].Content)
		if len(imgs) == 0 {
			rawStr, _ := json.Marshal(strings.TrimSpace(txt) + injectedBlock)
			cloned[i].Content = rawStr
		} else {
			parts := make([]any, 0, len(imgs)+1)
			parts = append(parts, map[string]any{"type": "text", "text": strings.TrimSpace(txt) + injectedBlock})
			for _, img := range imgs {
				parts = append(parts, map[string]any{"type": "image_url", "image_url": map[string]any{"url": img}})
			}
			rawParts, _ := json.Marshal(parts)
			cloned[i].Content = rawParts
		}
		break
	}
	return cloned, map[string]any{
		"url":       res.URL,
		"title":     res.Title,
		"charCount": res.CharCount,
	}
}
