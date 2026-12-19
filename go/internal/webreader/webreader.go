// Package webreader extracts clean readable Markdown and structured feed items
// from untrusted HTML and RSS/Atom/JSON feed payloads.
package webreader

import (
	"bytes"
	"errors"
	"html"
	"net/url"
	"strings"
	"time"

	readability "codeberg.org/readeck/go-readability/v2"
	htmltomarkdown "github.com/JohannesKaufmann/html-to-markdown/v2"
	"github.com/mmcdole/gofeed"
	xhtml "golang.org/x/net/html"
)

// ParsedFeedItem is a normalized RSS/Atom/JSON feed entry.
type ParsedFeedItem struct {
	Title     string `json:"title"`
	Link      string `json:"link"`
	Published string `json:"published,omitempty"`
	Summary   string `json:"summary,omitempty"`
}

// ExtractReadableWebpage extracts a title and readable Markdown body from raw HTML.
func ExtractReadableWebpage(rawHTML, rawURL string) (string, string) {
	parsedURL, _ := url.Parse(rawURL)

	if article, err := readability.FromReader(strings.NewReader(rawHTML), parsedURL); err == nil && article.Node != nil {
		title := CollapseInlineSpace(article.Title())
		var buf bytes.Buffer
		if renderErr := article.RenderHTML(&buf); renderErr == nil {
			if md, convErr := htmltomarkdown.ConvertString(buf.String()); convErr == nil {
				if trimmed := CollapseReadableLines(md); trimmed != "" {
					if title == "" {
						title, _ = SanitizeHTMLDocument(rawHTML)
					}
					return title, trimmed
				}
			}
		}
		var textBuf bytes.Buffer
		if textErr := article.RenderText(&textBuf); textErr == nil {
			if trimmed := CollapseReadableLines(textBuf.String()); trimmed != "" {
				if title == "" {
					title, _ = SanitizeHTMLDocument(rawHTML)
				}
				return title, trimmed
			}
		}
	}

	title, cleanHTML := SanitizeHTMLDocument(rawHTML)
	if cleanHTML != "" {
		if md, err := htmltomarkdown.ConvertString(cleanHTML); err == nil {
			if trimmed := CollapseReadableLines(md); trimmed != "" {
				return title, trimmed
			}
		}
	}
	return title, CollapseReadableLines(ExtractPlainTextFromHTML(rawHTML))
}

// SanitizeHTMLDocument strips comments, scripts, styles, noscript, and inline SVG nodes.
func SanitizeHTMLDocument(rawHTML string) (string, string) {
	doc, err := xhtml.Parse(strings.NewReader(rawHTML))
	if err != nil || doc == nil {
		return "", ""
	}
	title := ""
	var walk func(*xhtml.Node)
	walk = func(n *xhtml.Node) {
		for child := n.FirstChild; child != nil; {
			next := child.NextSibling
			if child.Type == xhtml.CommentNode {
				n.RemoveChild(child)
				child = next
				continue
			}
			if child.Type == xhtml.ElementNode {
				tag := strings.ToLower(child.Data)
				if tag == "title" && title == "" {
					title = CollapseInlineSpace(extractNodeText(child))
					n.RemoveChild(child)
					child = next
					continue
				}
				if tag == "script" || tag == "style" || tag == "noscript" || tag == "svg" {
					n.RemoveChild(child)
					child = next
					continue
				}
			}
			walk(child)
			child = next
		}
	}
	walk(doc)
	var buf bytes.Buffer
	if renderErr := xhtml.Render(&buf, doc); renderErr != nil {
		return title, ""
	}
	return title, buf.String()
}

func extractNodeText(n *xhtml.Node) string {
	if n == nil {
		return ""
	}
	if n.Type == xhtml.TextNode {
		return n.Data
	}
	if n.Type == xhtml.ElementNode {
		tag := strings.ToLower(n.Data)
		if tag == "script" || tag == "style" || tag == "noscript" || tag == "svg" {
			return ""
		}
	}
	var b strings.Builder
	for child := n.FirstChild; child != nil; child = child.NextSibling {
		b.WriteString(extractNodeText(child))
		if child.Type == xhtml.ElementNode {
			switch strings.ToLower(child.Data) {
			case "p", "div", "section", "article", "li", "br", "h1", "h2", "h3", "h4", "h5", "h6":
				b.WriteByte(' ')
			}
		}
	}
	return b.String()
}

// ExtractPlainTextFromHTML returns collapsed plain text extracted from HTML markup.
func ExtractPlainTextFromHTML(raw string) string {
	doc, err := xhtml.Parse(strings.NewReader(raw))
	if err != nil || doc == nil {
		return html.UnescapeString(raw)
	}
	return CollapseInlineSpace(extractNodeText(doc))
}

// CollapseInlineSpace collapses runs of whitespace into single spaces.
func CollapseInlineSpace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// CollapseReadableLines normalizes line endings and trims duplicate blank lines.
func CollapseReadableLines(s string) string {
	normalized := strings.ReplaceAll(s, "\r\n", "\n")
	lines := strings.Split(normalized, "\n")
	out := make([]string, 0, len(lines))
	lastBlank := false
	for _, line := range lines {
		compact := CollapseInlineSpace(line)
		if compact == "" {
			if len(out) > 0 && !lastBlank {
				out = append(out, "")
				lastBlank = true
			}
			continue
		}
		out = append(out, compact)
		lastBlank = false
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

// ParseFeedXML parses RSS, Atom, or JSON Feed bytes into up to limit normalized items.
func ParseFeedXML(body []byte, limit int) (string, string, []ParsedFeedItem, error) {
	parser := gofeed.NewParser()
	feed, err := parser.Parse(bytes.NewReader(body))
	if err != nil || feed == nil {
		return "", "", nil, errors.New("unsupported or malformed RSS/Atom feed")
	}
	format := strings.ToLower(strings.TrimSpace(feed.FeedType))
	if format == "" {
		format = "rss"
	}
	capHint := len(feed.Items)
	if limit > 0 && limit < capHint {
		capHint = limit
	}
	items := make([]ParsedFeedItem, 0, capHint)
	for _, entry := range feed.Items {
		if entry == nil {
			continue
		}
		if limit > 0 && len(items) >= limit {
			break
		}
		rawSummary := strings.TrimSpace(entry.Description)
		if rawSummary == "" {
			rawSummary = strings.TrimSpace(entry.Content)
		}
		summary := ""
		if rawSummary != "" {
			summary = truncateRunes(ExtractPlainTextFromHTML(rawSummary), 260)
		}
		published := strings.TrimSpace(entry.Published)
		if published == "" {
			published = strings.TrimSpace(entry.Updated)
		}
		if published == "" && entry.PublishedParsed != nil {
			published = entry.PublishedParsed.UTC().Format(time.RFC3339)
		} else if published == "" && entry.UpdatedParsed != nil {
			published = entry.UpdatedParsed.UTC().Format(time.RFC3339)
		}
		link := strings.TrimSpace(entry.Link)
		if link == "" && len(entry.Links) > 0 {
			link = strings.TrimSpace(entry.Links[0])
		}
		items = append(items, ParsedFeedItem{
			Title:     CollapseInlineSpace(html.UnescapeString(entry.Title)),
			Link:      link,
			Published: published,
			Summary:   summary,
		})
	}
	return CollapseInlineSpace(html.UnescapeString(feed.Title)), format, items, nil
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	runes := []rune(strings.TrimSpace(s))
	if len(runes) <= maxRunes {
		return string(runes)
	}
	return string(runes[:maxRunes])
}
