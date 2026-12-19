package webreader

import (
	"strings"
	"testing"
)

func TestExtractReadableWebpageStripsScriptsAndKeepsArticle(t *testing.T) {
	t.Parallel()
	htmlDoc := `<!doctype html><html><head><title>Nisoo Notes</title><script>alert(1)</script><style>body{color:red}</style></head><body><main><article><h1>Local-First Workspace</h1><p>Nisoo stores personal rules and project memory locally.</p></article></main></body></html>`
	title, md := ExtractReadableWebpage(htmlDoc, "https://example.com/post")
	if !strings.Contains(title, "Nisoo Notes") {
		t.Fatalf("unexpected title %q", title)
	}
	if !strings.Contains(md, "personal rules") || strings.Contains(md, "alert(1)") {
		t.Fatalf("unexpected markdown %q", md)
	}
}

func TestParseFeedXMLParsesAtomEntries(t *testing.T) {
	t.Parallel()
	atom := `<?xml version="1.0" encoding="UTF-8"?><feed xmlns="http://www.w3.org/2005/Atom"><title>Nisoo Releases</title><entry><title>v1.4.0</title><link rel="alternate" href="https://github.com/margetrp-hub/nisoo/releases/tag/v1.4.0"/><updated>2026-12-19T00:00:00Z</updated><content type="html">&lt;p&gt;Unified sidebar &amp;amp; streaming approvals.&lt;/p&gt;</content></entry></feed>`
	title, format, items, err := ParseFeedXML([]byte(atom), 5)
	if err != nil {
		t.Fatalf("ParseFeedXML failed: %v", err)
	}
	if title != "Nisoo Releases" || format != "atom" || len(items) != 1 || items[0].Title != "v1.4.0" {
		t.Fatalf("unexpected feed parse result: title=%q format=%q items=%+v", title, format, items)
	}
}
