package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func simpleTextPDF(text string) []byte {
	content := "BT /F1 12 Tf 72 720 Td (" + text + ") Tj ET"
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(content), content),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
	}
	var output bytes.Buffer
	output.WriteString("%PDF-1.4\n")
	offsets := make([]int, len(objects)+1)
	for index, object := range objects {
		offsets[index+1] = output.Len()
		fmt.Fprintf(&output, "%d 0 obj\n%s\nendobj\n", index+1, object)
	}
	xref := output.Len()
	fmt.Fprintf(&output, "xref\n0 %d\n0000000000 65535 f \n", len(offsets))
	for index := 1; index < len(offsets); index++ {
		fmt.Fprintf(&output, "%010d 00000 n \n", offsets[index])
	}
	fmt.Fprintf(&output, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets), xref)
	return output.Bytes()
}

func officeArchive(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var output bytes.Buffer
	archive := zip.NewWriter(&output)
	for name, content := range files {
		part, err := archive.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = part.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	return output.Bytes()
}

func TestExtractDocumentSupportsOfficeAndText(t *testing.T) {
	docx := officeArchive(t, map[string]string{
		"word/document.xml": `<document><body><p><r><t>你好</t></r><r><tab/></r><r><t>豆包</t></r></p></body></document>`,
	})
	pptx := officeArchive(t, map[string]string{
		"ppt/slides/slide2.xml": `<sld><p><r><t>第二页</t></r></p></sld>`,
		"ppt/slides/slide1.xml": `<sld><p><r><t>第一页</t></r></p></sld>`,
	})
	xlsx := officeArchive(t, map[string]string{
		"xl/sharedStrings.xml":     `<sst><si><t>姓名</t></si><si><t>豆包</t></si></sst>`,
		"xl/worksheets/sheet1.xml": `<worksheet><sheetData><row><c r="A1" t="s"><v>0</v></c><c r="B1" t="s"><v>1</v></c></row></sheetData></worksheet>`,
	})

	tests := []struct {
		name, extension string
		data            []byte
		contains        []string
	}{
		{"docx", ".docx", docx, []string{"你好", "豆包"}},
		{"pptx", ".pptx", pptx, []string{"第 1 页", "第一页", "第 2 页", "第二页"}},
		{"xlsx", ".xlsx", xlsx, []string{"工作表 1", "A1=姓名", "B1=豆包"}},
		{"pdf", ".pdf", simpleTextPDF("Quarter revenue increased twenty percent."), []string{"Quarter revenue", "twenty percent"}},
		{"text", ".txt", []byte("一二三四五"), []string{"一二三四五"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			text, truncated, err := extractDocument(test.data, test.extension, 1000)
			if err != nil || truncated {
				t.Fatalf("extract = %q, truncated=%v, err=%v", text, truncated, err)
			}
			for _, expected := range test.contains {
				if !strings.Contains(text, expected) {
					t.Fatalf("extracted text missing %q: %s", expected, text)
				}
			}
		})
	}
	text, truncated, err := extractDocument([]byte("一二三四五"), ".txt", 3)
	if err != nil || !truncated || text != "一二三" {
		t.Fatalf("unicode truncation = %q, truncated=%v, err=%v", text, truncated, err)
	}
}

func TestReadDocumentAttachmentUsesOnlyCurrentFileAttachment(t *testing.T) {
	docx := officeArchive(t, map[string]string{
		"word/document.xml": `<document><body><p><r><t>季度收入增长百分之二十。</t></r></p></body></document>`,
	})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(docx)
	}))
	defer server.Close()
	endpoint, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	endpoint.Host = "localhost:" + endpoint.Port()

	_, db := newTestCoreConfig(t)
	runtime := &AgentRuntime{configStore: &coreConfigStore{db: db}, client: server.Client()}
	defer runtime.configStore.Close()
	run := runRecord{Attachments: []transportAttachment{{
		ID: "report", Kind: "file", SourceURL: endpoint.String(), Name: "report.docx",
	}}}
	result, err := runtime.readDocumentAttachment(context.Background(), run, "report")
	if err != nil {
		t.Fatal(err)
	}
	var payload struct {
		OK        bool   `json:"ok"`
		Content   string `json:"content"`
		Truncated bool   `json:"truncated"`
	}
	if err = json.Unmarshal([]byte(result.Content), &payload); err != nil {
		t.Fatal(err)
	}
	if !payload.OK || payload.Truncated || !strings.Contains(payload.Content, "季度收入增长") {
		t.Fatalf("document result = %+v", payload)
	}
	if _, err = runtime.readDocumentAttachment(context.Background(), run, "missing"); err == nil {
		t.Fatal("missing attachment was accepted")
	}
	run.Attachments[0].Kind = "image"
	if _, err = runtime.readDocumentAttachment(context.Background(), run, "report"); err == nil {
		t.Fatal("non-file attachment was accepted")
	}
}

func TestReadDocumentToolIsExposedOnlyForReadableDocuments(t *testing.T) {
	tool := runtimeTool{
		Name: "read_document", AdapterRef: "core:read_document", ApprovalMode: "auto",
		InputSchema: map[string]any{"type": "object"},
	}
	policy := runtimeToolPolicy{Authority: "member", Tools: []runtimeTool{tool}}
	if definitions := authorizedToolDefinitions(policy, false, "看看附件", false); len(definitions) != 0 {
		t.Fatalf("document tool leaked without attachment: %+v", definitions)
	}
	if definitions := authorizedToolDefinitions(policy, false, "看看附件", true); len(definitions) != 1 {
		t.Fatalf("document tool missing with attachment: %+v", definitions)
	}
	documentPolicy := defaultDocumentPolicy()
	if !hasReadableDocumentAttachment([]transportAttachment{{Kind: "file", Name: "report.pdf"}}, documentPolicy) {
		t.Fatal("PDF attachment was not treated as readable")
	}
	if !hasReadableDocumentAttachment([]transportAttachment{{Kind: "file", Name: "report.xlsx"}}, documentPolicy) {
		t.Fatal("XLSX attachment was not treated as readable")
	}
}

func TestRecentDocumentReferenceIsScopedAndRequiresFollowUpIntent(t *testing.T) {
	runtime := newDormantRuntime(t)
	defer runtime.Close()
	run := runRecord{
		Transport: "qq_official", ConversationRef: "private:member-1",
		Attachments: []transportAttachment{{
			ID: "report", Kind: "file", SourceURL: "https://example.com/report.pdf", Name: "report.pdf",
		}},
	}
	runtime.rememberRecentDocuments(run)

	continued := run
	continued.Attachments = nil
	attachments := runtime.recentDocuments(continued, "帮我总结一下")
	if len(attachments) != 1 || attachments[0].Name != "report.pdf" {
		t.Fatalf("recent attachment = %+v", attachments)
	}
	if values := runtime.recentDocuments(continued, "今天天气怎么样"); len(values) != 0 {
		t.Fatalf("unrelated message reused attachments: %+v", values)
	}
	continued.ConversationRef = "private:member-2"
	if values := runtime.recentDocuments(continued, "总结这份文件"); len(values) != 0 {
		t.Fatalf("attachment crossed conversation: %+v", values)
	}
}

func TestRecentImageReferenceIsScopedAndRequiresImageFollowUpIntent(t *testing.T) {
	runtime := newDormantRuntime(t)
	defer runtime.Close()
	run := runRecord{
		Transport: "qq_official", ConversationRef: "group:group-1",
		Attachments: []transportAttachment{{
			ID: "image-1", Kind: "image", SourceURL: "https://example.com/image.jpg", Name: "image.jpg",
		}},
	}
	runtime.rememberRecentDocuments(run)
	continued := run
	continued.Attachments = nil
	attachments := runtime.recentDocuments(continued, "@豆包 这是谁")
	if len(attachments) != 1 || attachments[0].Kind != "image" {
		t.Fatalf("recent image attachment = %+v", attachments)
	}
	if values := runtime.recentDocuments(continued, "今天天气怎么样"); len(values) != 0 {
		t.Fatalf("unrelated message reused image: %+v", values)
	}
	continued.ConversationRef = "group:group-2"
	if values := runtime.recentDocuments(continued, "看看这张图"); len(values) != 0 {
		t.Fatalf("image crossed conversation: %+v", values)
	}
}

func TestImageFollowUpIntentRecognizesOriginQuestions(t *testing.T) {
	for _, message := range []string{
		"告诉我里面人物的原型是谁", "这张图出自什么作品", "图中人物是谁",
		"@豆包 你去找找。答复我", "@豆包 其他日期呢", "告诉我发生了什么",
		"看看这个报错", "怎么回事", "帮我看看这是啥",
	} {
		if !imageFollowUpIntent(message) {
			t.Fatalf("image origin question not recognized: %q", message)
		}
	}
	for _, unrelated := range []string{"今天天气怎么样", "晚饭吃啥", "早安"} {
		if imageFollowUpIntent(unrelated) {
			t.Fatalf("unrelated message falsely matched imageFollowUpIntent: %q", unrelated)
		}
	}
}

func TestRecentAttachmentsWithinRespectsWindowAndSenderIsolation(t *testing.T) {
	runtime := newDormantRuntime(t)
	defer runtime.Close()
	now := time.Now().UTC()

	fresh := runRecord{
		AgentInstanceID: "instance-a", Transport: "qq_official", TransportInstance: "qq-a",
		ConversationRef: "group:g1", SenderRef: "sender-a", ThreadKey: "thread-1",
		MessageID: "msg-fresh", CreatedAt: now.Add(-15 * time.Second).Format(time.RFC3339Nano),
		Attachments: []transportAttachment{{
			ID: "fresh-img", Kind: "image", SourceURL: "https://example.com/fresh.png", Name: "fresh.png",
		}},
	}
	runtime.rememberRecentDocuments(fresh)

	probe := runRecord{
		AgentInstanceID: "instance-a", Transport: "qq_official", TransportInstance: "qq-a",
		ConversationRef: "group:g1", SenderRef: "sender-a", ThreadKey: "thread-1",
	}
	if got := runtime.recentAttachmentsWithin(probe, recentMentionAttachmentWindow); len(got) != 1 || got[0].ID != "fresh-img" {
		t.Fatalf("fresh same-sender probe = %+v, want fresh-img", got)
	}
	otherSender := probe
	otherSender.SenderRef = "sender-b"
	if got := runtime.recentAttachmentsWithin(otherSender, recentMentionAttachmentWindow); len(got) != 0 {
		t.Fatalf("other sender inherited fresh attachment: %+v", got)
	}
	quoted := otherSender
	quoted.ReplyToMessageID = "msg-fresh"
	if got := runtime.recentAttachmentsWithin(quoted, recentMentionAttachmentWindow); len(got) != 1 || got[0].ID != "fresh-img" {
		t.Fatalf("explicit reply quote failed to resolve attachment: %+v", got)
	}

	// Simulate an observed attachment older than 90s: pure @ should not auto-attach,
	// while explicit follow-up intent still can within the cache TTL.
	stale := runRecord{
		AgentInstanceID: "instance-a", Transport: "qq_official", TransportInstance: "qq-a",
		ConversationRef: "group:g1", SenderRef: "sender-stale", ThreadKey: "thread-1",
		MessageID: "msg-stale", CreatedAt: now.Add(-180 * time.Second).Format(time.RFC3339Nano),
		Attachments: []transportAttachment{{
			ID: "stale-img", Kind: "image", SourceURL: "https://example.com/stale.png", Name: "stale.png",
		}},
	}
	runtime.rememberRecentDocuments(stale)
	staleProbe := probe
	staleProbe.SenderRef = "sender-stale"
	if got := runtime.recentAttachmentsWithin(staleProbe, recentMentionAttachmentWindow); len(got) != 0 {
		t.Fatalf("stale attachment leaked into short mention window: %+v", got)
	}
	if got := runtime.recentDocuments(staleProbe, "@豆包 看看这个报错"); len(got) != 1 || got[0].ID != "stale-img" {
		t.Fatalf("explicit follow-up question missed cached image: %+v", got)
	}
}

func TestRecentImageLocalPathPersistsAndFollowUpCarriesForward(t *testing.T) {
	runtime := newDormantRuntime(t)
	defer runtime.Close()
	run := runRecord{
		Transport: "qq_official", ConversationRef: "group:group-local", SenderRef: "owner-1",
		Attachments: []transportAttachment{{
			ID: "local-img-1", Kind: "image", LocalPath: "/erdai-media/meme_timeline.png", Name: "meme_timeline.png",
		}},
	}
	runtime.rememberRecentDocuments(run)
	for _, follow := range []string{"@豆包 你去找找。答复我", "@豆包 其他日期呢"} {
		continued := run
		continued.Attachments = nil
		attachments := runtime.recentDocuments(continued, follow)
		if len(attachments) != 1 || attachments[0].LocalPath != "/erdai-media/meme_timeline.png" {
			t.Fatalf("follow-up %q did not carry local image: %+v", follow, attachments)
		}
	}
}

func TestRecentAttachmentHistoryKeepsMultipleImagesInNewestFirstOrder(t *testing.T) {
	runtime := newDormantRuntime(t)
	defer runtime.Close()
	base := runRecord{AgentInstanceID: "instance-a", Transport: "qq_official", TransportInstance: "qq-a", ConversationRef: "group:group-1"}
	for _, name := range []string{"one.jpg", "two.jpg", "three.jpg"} {
		run := base
		run.Attachments = []transportAttachment{{Kind: "image", SourceURL: "https://example.com/" + name, Name: name}}
		runtime.rememberRecentDocuments(run)
	}
	continued := base
	images := runtime.recentDocuments(continued, "看看刚才发的图")
	if len(images) != 3 || images[0].Name != "three.jpg" || images[2].Name != "one.jpg" {
		t.Fatalf("recent image history = %+v", images)
	}
}

func TestRecentAttachmentsAreIsolatedBySenderThreadAndMessage(t *testing.T) {
	runtime := newDormantRuntime(t)
	defer runtime.Close()
	base := runRecord{AgentInstanceID: "instance-a", Transport: "qq_official", TransportInstance: "qq-a", ConversationRef: "group:group-1"}
	for _, value := range []struct {
		sender, thread, messageID, name string
	}{
		{sender: "member-a", thread: "thread-1", messageID: "message-a", name: "a.jpg"},
		{sender: "member-b", thread: "thread-1", messageID: "message-b", name: "b.jpg"},
		{sender: "member-a", thread: "thread-2", messageID: "message-c", name: "c.jpg"},
	} {
		run := base
		run.SenderRef, run.ThreadKey, run.MessageID = value.sender, value.thread, value.messageID
		run.Attachments = []transportAttachment{{Kind: "image", SourceURL: "https://example.com/" + value.name, Name: value.name}}
		runtime.rememberRecentDocuments(run)
	}
	for _, value := range []struct {
		sender, thread, want string
	}{
		{sender: "member-a", thread: "thread-1", want: "a.jpg"},
		{sender: "member-b", thread: "thread-1", want: "b.jpg"},
		{sender: "member-a", thread: "thread-2", want: "c.jpg"},
	} {
		run := base
		run.SenderRef, run.ThreadKey = value.sender, value.thread
		got := runtime.recentDocuments(run, "\u56fe\u4e2d\u4eba\u7269\u662f\u8c01")
		if len(got) != 1 || got[0].Name != value.want {
			t.Fatalf("scope %s/%s returned %+v, want %s", value.sender, value.thread, got, value.want)
		}
	}
	otherInstance := base
	otherInstance.AgentInstanceID = "instance-b"
	if values := runtime.recentDocuments(otherInstance, "\u56fe\u4e2d\u4eba\u7269\u662f\u8c01"); len(values) != 0 {
		t.Fatalf("attachment crossed agent instance: %+v", values)
	}
	quoted := base
	quoted.SenderRef, quoted.ThreadKey, quoted.ReplyToMessageID = "member-b", "thread-1", "message-a"
	got := runtime.recentDocuments(quoted, "\u56fe\u4e2d\u4eba\u7269\u662f\u8c01")
	if len(got) != 1 || got[0].Name != "a.jpg" {
		t.Fatalf("explicit quote did not resolve the referenced attachment: %+v", got)
	}
}

func TestOfficeDocumentRequestIntentSeparatesCreateFromRead(t *testing.T) {
	for _, message := range []string{"帮我做一个word，里面放豆包", "生成一份 Word 文档", "导出excel表格", "做个ppt"} {
		if !officeDocumentRequestIntent(message) {
			t.Fatalf("document creation not recognized: %q", message)
		}
	}
	for _, message := range []string{"我有个word附件", "帮我看看这个word", "读取这份文档"} {
		if officeDocumentRequestIntent(message) {
			t.Fatalf("document read was mistaken for creation: %q", message)
		}
	}
}

func TestDocumentRuntimeZipBombAggregateCapAndSlideNumericOrder(t *testing.T) {
	// 1. Numeric ordering for PPTX slides (slide2.xml must precede slide10.xml).
	slideFiles := map[string]string{}
	for _, n := range []int{10, 2, 1, 9, 3, 8, 4, 7, 5, 6} {
		slideFiles[fmt.Sprintf("ppt/slides/slide%d.xml", n)] = fmt.Sprintf(`<sld><p><r><t>SLIDE-%d</t></r></p></sld>`, n)
	}
	pptxData := officeArchive(t, slideFiles)
	pptxText, truncated, err := extractDocumentContext(context.Background(), pptxData, ".pptx", 20000)
	if err != nil || truncated {
		t.Fatalf("extractDocumentContext(pptx) = %q truncated=%v err=%v", pptxText, truncated, err)
	}
	idx2 := strings.Index(pptxText, "SLIDE-2")
	idx10 := strings.Index(pptxText, "SLIDE-10")
	if idx2 < 0 || idx10 < 0 || idx2 >= idx10 {
		t.Fatalf("slides sorted lexicographically instead of numerically: idx2=%d idx10=%d text=%q", idx2, idx10, pptxText)
	}
	if !strings.Contains(pptxText, "第 2 页\nSLIDE-2") || !strings.Contains(pptxText, "第 10 页\nSLIDE-10") {
		t.Fatalf("unexpected numbered slide headers: %q", pptxText)
	}

	// 2. Numeric ordering for XLSX worksheets (sheet2.xml must precede sheet10.xml).
	sheetFiles := map[string]string{}
	for _, n := range []int{10, 2, 1, 3} {
		sheetFiles[fmt.Sprintf("xl/worksheets/sheet%d.xml", n)] = fmt.Sprintf(
			`<worksheet><sheetData><row><c r="A1" t="inlineStr"><is><t>SHEET-%d</t></is></c></row></sheetData></worksheet>`, n,
		)
	}
	xlsxData := officeArchive(t, sheetFiles)
	xlsxText, truncated, err := extractDocumentContext(context.Background(), xlsxData, ".xlsx", 20000)
	if err != nil || truncated {
		t.Fatalf("extractDocumentContext(xlsx) = %q truncated=%v err=%v", xlsxText, truncated, err)
	}
	s2 := strings.Index(xlsxText, "SHEET-2")
	s10 := strings.Index(xlsxText, "SHEET-10")
	if s2 < 0 || s10 < 0 || s2 >= s10 {
		t.Fatalf("worksheets sorted lexicographically: s2=%d s10=%d text=%q", s2, s10, xlsxText)
	}

	// 3. Aggregate zip-bomb cap across multiple parts (each part < per-part limit,
	//    but aggregate uncompressed bytes exceed archive budget 8*len(data)+1MB).
	bombFiles := map[string]string{}
	commentPad := "<!-- " + strings.Repeat("a", 120*1024) + " -->"
	for i := 1; i <= 20; i++ {
		bombFiles[fmt.Sprintf("ppt/slides/slide%d.xml", i)] = `<sld>` + commentPad + `<p><r><t>ok</t></r></p></sld>`
	}
	bombData := officeArchive(t, bombFiles)
	if _, _, err := extractDocumentContext(context.Background(), bombData, ".pptx", 20000); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("expected aggregate zip bomb rejection, got err=%v (compressed=%d bytes)", err, len(bombData))
	}

	// 4. Context cancellation aborts extraction cleanly.
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := extractDocumentContext(cancelled, pptxData, ".pptx", 20000); err == nil {
		t.Fatal("expected cancelled context to abort document extraction")
	}
}
