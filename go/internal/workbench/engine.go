// Package workbench manages the local personal space vault, markdown notes,
// link graph, and privacy filters for Nisoo.
package workbench

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

type snapshotFlightCall struct {
	done chan struct{}
	snap *indexSnapshot
	err  error
}

type snapshotFlightGroup struct {
	mu    sync.Mutex
	calls map[string]*snapshotFlightCall
}

func (g *snapshotFlightGroup) Do(key string, fn func() (*indexSnapshot, error)) (*indexSnapshot, error) {
	g.mu.Lock()
	if g.calls == nil {
		g.calls = make(map[string]*snapshotFlightCall)
	}
	if c, ok := g.calls[key]; ok {
		g.mu.Unlock()
		<-c.done
		return c.snap, c.err
	}
	c := &snapshotFlightCall{done: make(chan struct{})}
	g.calls[key] = c
	g.mu.Unlock()

	defer func() {
		g.mu.Lock()
		delete(g.calls, key)
		g.mu.Unlock()
		close(c.done)
	}()
	c.snap, c.err = fn()
	return c.snap, c.err
}

const (
	indexCacheTTL  = 15 * time.Second
	maxScanFiles   = 4000
	maxReadFileLen = 512 * 1024
)

var (
	wikiLinkPattern   = regexp.MustCompile(`\[\[([^\]|#]+)(?:[|#][^\]]*)?\]\]`)
	mdLinkPattern     = regexp.MustCompile(`\[[^\]]*\]\(([^)]+\.md(?:#[^)]*)?)\)`)
	taskItemPattern   = regexp.MustCompile(`^\s*[-*]\s+\[([ xX])\]\s+(.+?)\s*$`)
	headingPattern    = regexp.MustCompile(`^\s*#\s+(.+?)\s*$`)
	multiSpacePattern = regexp.MustCompile(`\s+`)
)

// NoteSummary describes a scanned Markdown note in the user's personal space.
type NoteSummary struct {
	ID         string   `json:"id"`
	Path       string   `json:"path"`
	Title      string   `json:"title"`
	Section    string   `json:"section"`
	Category   string   `json:"category"` // note | goal | digest
	Excerpt    string   `json:"excerpt"`
	Tags       []string `json:"tags,omitempty"`
	Links      []string `json:"links,omitempty"`
	Backlinks  []string `json:"backlinks,omitempty"`
	Words      int      `json:"words"`
	LocalOnly  bool     `json:"localOnly"`
	ModifiedAt string   `json:"modifiedAt"`
	SourceURL  string   `json:"sourceUrl,omitempty"`
}

// NoteDetail contains the full content of a note.
type NoteDetail struct {
	NoteSummary
	Content string `json:"content"`
}

// GoalItem represents an actionable task line extracted from Markdown files.
type GoalItem struct {
	ID       string `json:"id"`
	Text     string `json:"text"`
	Done     bool   `json:"done"`
	NotePath string `json:"notePath"`
	Title    string `json:"title"`
}

// RepoStatus summarizes an optional Git repository found inside the workspace.
type RepoStatus struct {
	Name       string `json:"name"`
	Path       string `json:"path"`
	Branch     string `json:"branch"`
	Commit     string `json:"commit"`
	DirtyCount int    `json:"dirtyCount"`
	InProgress bool   `json:"inProgress"`
}

// AssetInventory holds strictly local-only device/endpoint metadata loaded from
// an optional user-provided <workspace>/.erdai-assets.json file.
// It is NEVER returned to LLM/AI tool calls.
type AssetInventory struct {
	Configured bool             `json:"configured"`
	LocalOnly  bool             `json:"localOnly"`
	Items      []map[string]any `json:"items"`
}

// GraphNode is a node in the workspace knowledge star-map.
type GraphNode struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Section   string `json:"section"`
	Category  string `json:"category"`
	Words     int    `json:"words"`
	Degree    int    `json:"degree"`
	LocalOnly bool   `json:"localOnly"`
}

// GraphEdge is a semantic link in the workspace knowledge star-map.
type GraphEdge struct {
	Source string `json:"source"`
	Target string `json:"target"`
}

// GraphPayload is returned to the UI star-map renderer.
type GraphPayload struct {
	Ready bool        `json:"ready"`
	Nodes []GraphNode `json:"nodes"`
	Edges []GraphEdge `json:"edges"`
}

// SpaceFacets describes which organic UI facets are currently unlocked.
type SpaceFacets struct {
	Notes   bool `json:"notes"`
	Graph   bool `json:"graph"`
	Goals   bool `json:"goals"`
	Digests bool `json:"digests"`
	Assets  bool `json:"assets"`
}

// SpaceOverview summarizes the live organic state of the user's personal space.
type SpaceOverview struct {
	RootDir        string         `json:"rootDir"`
	ExperienceMode string         `json:"experienceMode"`
	TotalNotes     int            `json:"totalNotes"`
	TotalLinks     int            `json:"totalLinks"`
	OpenGoals      int            `json:"openGoals"`
	DoneGoals      int            `json:"doneGoals"`
	DigestCount    int            `json:"digestCount"`
	GitRepoCount   int            `json:"gitRepoCount"`
	Facets         SpaceFacets    `json:"facets"`
	RecentNotes    []NoteSummary  `json:"recentNotes"`
	Goals          []GoalItem     `json:"goals"`
	Digests        []NoteSummary  `json:"digests"`
	Repos          []RepoStatus   `json:"repos"`
	Assets         AssetInventory `json:"assets"`
	ScannedAt      string         `json:"scannedAt"`
}

// SaveNoteInput specifies creating or updating a note in the safe bucket.
type SaveNoteInput struct {
	Title          string
	Content        string
	Bucket         string
	FileName       string
	Tags           []string
	SourceURL      string
	LocalOnly      bool
	AllowLocalOnly bool
	Append         bool
}

type indexSnapshot struct {
	rootDir string
	builtAt time.Time
	notes   []NoteSummary
	byPath  map[string]NoteSummary
	goals   []GoalItem
	edges   []GraphEdge
	repos   []RepoStatus
	assets  AssetInventory
}

// Engine indexes and safely reads/writes a user's Markdown workspace directory.
type Engine struct {
	mu      sync.RWMutex
	rootDir string
	cache   *indexSnapshot
	sf      snapshotFlightGroup
}

// NewEngine creates a personal-space engine rooted at dir.
func NewEngine(dir string) *Engine {
	return &Engine{rootDir: filepath.Clean(dir)}
}

// SetRoot updates the backing workspace directory and clears cache.
func (e *Engine) SetRoot(dir string) {
	cleaned := filepath.Clean(strings.TrimSpace(dir))
	e.mu.Lock()
	if e.rootDir != cleaned {
		e.rootDir = cleaned
		e.cache = nil
	}
	e.mu.Unlock()
}

// Root returns the current configured directory.
func (e *Engine) Root() string {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.rootDir
}

// Invalidate drops the in-memory index cache so the next query rescans.
func (e *Engine) Invalidate() {
	e.mu.Lock()
	e.cache = nil
	e.mu.Unlock()
}

// EnsureDefaultInitialized creates a gentle starter structure if empty.
func (e *Engine) EnsureDefaultInitialized() error {
	root := e.Root()
	if strings.TrimSpace(root) == "" {
		return errors.New("workspace root is empty")
	}
	notesDir := filepath.Join(root, "notes")
	if err := os.MkdirAll(notesDir, 0o755); err != nil {
		return err
	}
	return nil
}

func (e *Engine) snapshot(force bool) (*indexSnapshot, error) {
	root := e.Root()
	if strings.TrimSpace(root) == "" {
		return nil, errors.New("workspace root is not configured")
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	e.mu.RLock()
	cached := e.cache
	e.mu.RUnlock()
	if !force && cached != nil && cached.rootDir == absRoot && time.Since(cached.builtAt) < indexCacheTTL {
		return cached, nil
	}

	sfKey := absRoot
	if force {
		sfKey = absRoot + "\x00force"
	}
	return e.sf.Do(sfKey, func() (*indexSnapshot, error) {
		if !force {
			e.mu.RLock()
			cur := e.cache
			e.mu.RUnlock()
			if cur != nil && cur.rootDir == absRoot && time.Since(cur.builtAt) < indexCacheTTL {
				return cur, nil
			}
		}
		snap, buildErr := buildIndexSnapshot(absRoot)
		if buildErr != nil {
			return nil, buildErr
		}
		e.mu.Lock()
		if curAbs, absErr := filepath.Abs(e.rootDir); absErr == nil && curAbs == absRoot {
			e.cache = snap
		}
		e.mu.Unlock()
		return snap, nil
	})
}

// Overview computes the live SpaceOverview adapted to experienceMode ("companion"|"creator"|"geek").
// When allowLocalOnly is false (AI/cloud callers), local_only notes, edges, goals, and assets are strictly excluded.
func (e *Engine) Overview(experienceMode string, force, allowLocalOnly bool) (SpaceOverview, error) {
	snap, err := e.snapshot(force)
	if err != nil {
		return SpaceOverview{}, err
	}
	mode := strings.ToLower(strings.TrimSpace(experienceMode))
	if mode != "creator" && mode != "geek" {
		mode = "companion"
	}

	var visibleNotes []NoteSummary
	var allowedPaths map[string]struct{}
	if allowLocalOnly {
		visibleNotes = snap.notes
	} else {
		visibleNotes = make([]NoteSummary, 0, len(snap.notes))
		allowedPaths = make(map[string]struct{}, len(snap.notes))
		for _, n := range snap.notes {
			if n.LocalOnly {
				continue
			}
			visibleNotes = append(visibleNotes, n)
			allowedPaths[n.Path] = struct{}{}
		}
	}

	totalLinks := len(snap.edges)
	if !allowLocalOnly {
		totalLinks = 0
		for _, edge := range snap.edges {
			if _, ok1 := allowedPaths[edge.Source]; !ok1 {
				continue
			}
			if _, ok2 := allowedPaths[edge.Target]; !ok2 {
				continue
			}
			totalLinks++
		}
	}

	var openGoals, doneGoals int
	var visibleGoals []GoalItem
	if allowLocalOnly {
		visibleGoals = snap.goals
	} else {
		visibleGoals = make([]GoalItem, 0, len(snap.goals))
		for _, g := range snap.goals {
			if n, ok := snap.byPath[g.NotePath]; ok && n.LocalOnly {
				continue
			}
			visibleGoals = append(visibleGoals, g)
		}
	}
	for _, g := range visibleGoals {
		if g.Done {
			doneGoals++
		} else {
			openGoals++
		}
	}

	var digests []NoteSummary
	for _, n := range visibleNotes {
		if n.Category == "digest" {
			digests = append(digests, n)
		}
	}
	recentLimit := 12
	if len(visibleNotes) < recentLimit {
		recentLimit = len(visibleNotes)
	}
	goalLimit := 30
	goalsOut := visibleGoals
	if len(goalsOut) > goalLimit {
		goalsOut = goalsOut[:goalLimit]
	}
	digestLimit := 20
	if len(digests) > digestLimit {
		digests = digests[:digestLimit]
	}

	assetsOut := AssetInventory{Configured: false, LocalOnly: true, Items: []map[string]any{}}
	showAssets := allowLocalOnly && (mode == "geek" || snap.assets.Configured)
	if showAssets {
		assetsOut = snap.assets
	}

	return SpaceOverview{
		RootDir:        snap.rootDir,
		ExperienceMode: mode,
		TotalNotes:     len(visibleNotes),
		TotalLinks:     totalLinks,
		OpenGoals:      openGoals,
		DoneGoals:      doneGoals,
		DigestCount:    len(digests),
		GitRepoCount:   len(snap.repos),
		Facets: SpaceFacets{
			Notes:   true,
			Graph:   len(visibleNotes) >= 3,
			Goals:   len(visibleGoals) > 0 || len(snap.repos) > 0 || mode != "companion",
			Digests: len(digests) > 0 || mode == "creator" || mode == "geek",
			Assets:  showAssets,
		},
		RecentNotes: nonNilNotes(visibleNotes[:recentLimit]),
		Goals:       nonNilGoals(goalsOut),
		Digests:     nonNilNotes(digests),
		Repos:       nonNilRepos(snap.repos),
		Assets:      assetsOut,
		ScannedAt:   snap.builtAt.Format(time.RFC3339),
	}, nil
}

// Graph returns nodes and edges for the knowledge star-map.
// When allowLocalOnly is false, local_only notes and their edges are filtered out.
func (e *Engine) Graph(allowLocalOnly bool, maxNodes int) (GraphPayload, error) {
	snap, err := e.snapshot(false)
	if err != nil {
		return GraphPayload{}, err
	}
	if maxNodes <= 0 || maxNodes > 600 {
		maxNodes = 260
	}
	allowed := make(map[string]NoteSummary)
	var ordered []NoteSummary
	for _, n := range snap.notes {
		if !allowLocalOnly && n.LocalOnly {
			continue
		}
		allowed[n.Path] = n
		ordered = append(ordered, n)
		if len(ordered) >= maxNodes {
			break
		}
	}
	deg := make(map[string]int, len(ordered))
	var edges []GraphEdge
	for _, edge := range snap.edges {
		if _, ok1 := allowed[edge.Source]; !ok1 {
			continue
		}
		if _, ok2 := allowed[edge.Target]; !ok2 {
			continue
		}
		edges = append(edges, edge)
		deg[edge.Source]++
		deg[edge.Target]++
	}
	nodes := make([]GraphNode, 0, len(ordered))
	for _, n := range ordered {
		nodes = append(nodes, GraphNode{
			ID:        n.Path,
			Title:     n.Title,
			Section:   n.Section,
			Category:  n.Category,
			Words:     n.Words,
			Degree:    deg[n.Path],
			LocalOnly: n.LocalOnly,
		})
	}
	return GraphPayload{
		Ready: len(nodes) >= 3,
		Nodes: nodes,
		Edges: nonNilEdges(edges),
	}, nil
}

func nonNilNotes(in []NoteSummary) []NoteSummary {
	if in == nil {
		return []NoteSummary{}
	}
	return append([]NoteSummary(nil), in...)
}

func nonNilGoals(in []GoalItem) []GoalItem {
	if in == nil {
		return []GoalItem{}
	}
	return append([]GoalItem(nil), in...)
}

func nonNilRepos(in []RepoStatus) []RepoStatus {
	if in == nil {
		return []RepoStatus{}
	}
	return append([]RepoStatus(nil), in...)
}

func nonNilEdges(in []GraphEdge) []GraphEdge {
	if in == nil {
		return []GraphEdge{}
	}
	return append([]GraphEdge(nil), in...)
}

// Search queries indexed notes. When allowLocalOnly is false (AI/cloud callers),
// notes marked privacy: local_only are strictly excluded.
func (e *Engine) Search(query, category string, allowLocalOnly bool, limit int) ([]NoteSummary, error) {
	snap, err := e.snapshot(false)
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 200 {
		limit = 30
	}
	q := strings.ToLower(strings.TrimSpace(query))
	cat := strings.ToLower(strings.TrimSpace(category))
	terms := strings.Fields(q)

	type scored struct {
		note  NoteSummary
		score int
	}
	var hits []scored
	for _, n := range snap.notes {
		if !allowLocalOnly && n.LocalOnly {
			continue
		}
		if cat != "" && cat != "all" && n.Category != cat {
			continue
		}
		if len(terms) == 0 {
			hits = append(hits, scored{note: n, score: 1})
			continue
		}
		hayTitle := strings.ToLower(n.Title)
		hayPath := strings.ToLower(n.Path)
		hayTags := strings.ToLower(strings.Join(n.Tags, " "))
		hayExcerpt := strings.ToLower(n.Excerpt)
		score := 0
		matchedAll := true
		for _, t := range terms {
			part := 0
			if strings.Contains(hayTitle, t) {
				part += 12
			}
			if strings.Contains(hayPath, t) {
				part += 6
			}
			if strings.Contains(hayTags, t) {
				part += 8
			}
			if strings.Contains(hayExcerpt, t) {
				part += 4
			}
			if part == 0 {
				matchedAll = false
				break
			}
			score += part
		}
		if matchedAll {
			hits = append(hits, scored{note: n, score: score})
		}
	}
	if len(terms) > 0 {
		sort.SliceStable(hits, func(i, j int) bool {
			if hits[i].score != hits[j].score {
				return hits[i].score > hits[j].score
			}
			return hits[i].note.ModifiedAt > hits[j].note.ModifiedAt
		})
	}
	if len(hits) > limit {
		hits = hits[:limit]
	}
	out := make([]NoteSummary, len(hits))
	for i, h := range hits {
		out[i] = h.note
	}
	return out, nil
}

// ReadNote safely reads a workspace Markdown note confined by os.OpenRoot.
// If allowLocalOnly is false and the note carries privacy: local_only / ai_access: deny frontmatter, access is refused.
func (e *Engine) ReadNote(relPath string, allowLocalOnly bool) (NoteDetail, error) {
	root := e.Root()
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return NoteDetail{}, err
	}
	_, cleanRel, err := SafeResolveReadPath(absRoot, relPath)
	if err != nil {
		return NoteDetail{}, err
	}
	if !strings.EqualFold(filepath.Ext(cleanRel), ".md") {
		return NoteDetail{}, errors.New("only markdown notes can be read")
	}
	rootFS, err := os.OpenRoot(absRoot)
	if err != nil {
		return NoteDetail{}, err
	}
	defer rootFS.Close()

	// Reject symlinks at any segment along cleanRel so symlinks cannot escape root
	// or redirect reads to sensitive internal files (e.g. .erdai-assets.json, .env).
	segments := strings.Split(cleanRel, "/")
	prefix := ""
	for _, seg := range segments {
		if prefix == "" {
			prefix = seg
		} else {
			prefix += "/" + seg
		}
		linfo, lerr := rootFS.Lstat(prefix)
		if lerr != nil {
			return NoteDetail{}, lerr
		}
		if linfo.Mode()&os.ModeSymlink != 0 {
			return NoteDetail{}, errors.New("symlink access is denied")
		}
	}

	f, err := rootFS.Open(cleanRel)
	if err != nil {
		return NoteDetail{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return NoteDetail{}, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxReadFileLen {
		return NoteDetail{}, errors.New("file is not a regular file or exceeds size limit")
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxReadFileLen+1))
	if err != nil {
		return NoteDetail{}, err
	}
	if len(raw) > maxReadFileLen {
		return NoteDetail{}, errors.New("file exceeds size limit")
	}
	text := string(raw)
	meta, body := parseFrontmatter(text)
	localOnly := HasLocalOnlyFrontmatter(meta)
	if !allowLocalOnly && localOnly {
		return NoteDetail{}, errors.New("note is marked local_only and blocked from AI context")
	}

	// Avoid triggering a full workspace rebuild on cold cache for a single note read.
	var summary NoteSummary
	e.mu.RLock()
	cached := e.cache
	e.mu.RUnlock()
	if cached != nil && cached.rootDir == absRoot && time.Since(cached.builtAt) < indexCacheTTL {
		if existing, ok := cached.byPath[cleanRel]; ok {
			summary = existing
		}
	}
	if summary.Path == "" {
		summary = summarizeMarkdownParsed(cleanRel, meta, body, info.ModTime())
	}
	return NoteDetail{
		NoteSummary: summary,
		Content:     text,
	}, nil
}

// ListGoals returns extracted Markdown todo items, filtering out local_only notes when allowLocalOnly is false.
func (e *Engine) ListGoals(allowLocalOnly bool, limit int) ([]GoalItem, error) {
	snap, err := e.snapshot(false)
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	var out []GoalItem
	for _, g := range snap.goals {
		if !allowLocalOnly {
			if n, ok := snap.byPath[g.NotePath]; ok && n.LocalOnly {
				continue
			}
		}
		out = append(out, g)
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

// SaveNote creates or appends a Markdown note in the sandboxed notes/ or inbox/ directory.
func (e *Engine) SaveNote(input SaveNoteInput) (NoteSummary, error) {
	root := e.Root()
	if strings.TrimSpace(root) == "" {
		return NoteSummary{}, errors.New("workspace root is not configured")
	}
	title := strings.TrimSpace(input.Title)
	content := strings.TrimSpace(input.Content)
	if title == "" && content == "" {
		return NoteSummary{}, errors.New("title or content is required")
	}
	if title == "" {
		firstLine := strings.SplitN(content, "\n", 2)[0]
		firstLine = strings.TrimLeft(strings.TrimSpace(firstLine), "#*>- ")
		if runes := []rune(firstLine); len(runes) > 36 {
			firstLine = string(runes[:36])
		}
		title = firstLine
		if title == "" {
			title = "随手笔记"
		}
	}

	bucket := strings.ToLower(strings.TrimSpace(input.Bucket))
	if bucket == "" {
		if info, err := os.Stat(filepath.Join(root, "inbox")); err == nil && info.IsDir() {
			bucket = "inbox"
		} else {
			bucket = "notes"
		}
	}
	fileName := strings.TrimSpace(input.FileName)
	if fileName == "" {
		fileName = time.Now().Format("2006-01-02") + "-" + title
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return NoteSummary{}, err
	}
	if err := os.MkdirAll(absRoot, 0o755); err != nil {
		return NoteSummary{}, err
	}
	_, cleanRel, err := SafeResolveWriteNotePath(absRoot, bucket, fileName)
	if err != nil {
		return NoteSummary{}, err
	}
	resolvedBucket := strings.Split(cleanRel, "/")[0]

	rootFS, err := os.OpenRoot(absRoot)
	if err != nil {
		return NoteSummary{}, err
	}
	defer rootFS.Close()

	if err := rootFS.Mkdir(resolvedBucket, 0o755); err != nil && !errors.Is(err, os.ErrExist) {
		return NoteSummary{}, err
	}
	bucketInfo, err := rootFS.Lstat(resolvedBucket)
	if err != nil {
		return NoteSummary{}, err
	}
	if bucketInfo.Mode()&os.ModeSymlink != 0 || !bucketInfo.IsDir() {
		return NoteSummary{}, errors.New("note bucket is not a regular directory")
	}
	if existingInfo, lErr := rootFS.Lstat(cleanRel); lErr == nil {
		if existingInfo.Mode()&os.ModeSymlink != 0 || !existingInfo.Mode().IsRegular() {
			return NoteSummary{}, errors.New("refusing to write through symlink or non-regular file")
		}
	} else if !errors.Is(lErr, os.ErrNotExist) {
		return NoteSummary{}, lErr
	}

	realRoot, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		return NoteSummary{}, err
	}
	realBucketDir, err := filepath.EvalSymlinks(filepath.Join(absRoot, resolvedBucket))
	if err != nil {
		return NoteSummary{}, err
	}
	relBucket, err := filepath.Rel(filepath.Clean(realRoot), filepath.Clean(realBucketDir))
	if err != nil || relBucket == "." || strings.HasPrefix(relBucket, "..") {
		return NoteSummary{}, errors.New("note bucket escapes workspace root")
	}
	targetFile := filepath.Join(realBucketDir, path.Base(cleanRel))

	var existingText string
	var hasExisting bool
	if f, openErr := rootFS.Open(cleanRel); openErr == nil {
		prevRaw, readErr := io.ReadAll(io.LimitReader(f, maxReadFileLen+1))
		_ = f.Close()
		if readErr != nil {
			return NoteSummary{}, readErr
		}
		if len(prevRaw) > maxReadFileLen {
			return NoteSummary{}, errors.New("existing note exceeds size limit")
		}
		existingText = string(prevRaw)
		hasExisting = len(prevRaw) > 0
		if !input.AllowLocalOnly {
			existingMeta, _ := parseFrontmatter(existingText)
			if HasLocalOnlyFrontmatter(existingMeta) {
				return NoteSummary{}, errors.New("cannot modify local_only note without local authorization")
			}
		}
	} else if !errors.Is(openErr, os.ErrNotExist) {
		return NoteSummary{}, openErr
	}

	if input.Append && hasExisting {
		updated := strings.TrimRight(existingText, "\n") + "\n\n" + content + "\n"
		if err := writeFileAtomicInDir(realBucketDir, targetFile, []byte(updated)); err != nil {
			return NoteSummary{}, err
		}
		e.Invalidate()
		return summarizeMarkdownFile(cleanRel, updated, time.Now()), nil
	}

	var doc strings.Builder
	doc.WriteString("---\n")
	doc.WriteString("title: " + sanitizeYAMLLine(title) + "\n")
	doc.WriteString("created_at: " + time.Now().Format(time.RFC3339) + "\n")
	if input.LocalOnly {
		doc.WriteString("privacy: local_only\n")
	}
	if src := strings.TrimSpace(input.SourceURL); src != "" {
		doc.WriteString("source_url: " + sanitizeYAMLLine(src) + "\n")
	}
	if len(input.Tags) > 0 {
		cleanTags := make([]string, 0, len(input.Tags))
		for _, t := range input.Tags {
			if clean := sanitizeYAMLLine(t); clean != "" {
				cleanTags = append(cleanTags, clean)
			}
		}
		if len(cleanTags) > 0 {
			doc.WriteString("tags: [" + strings.Join(cleanTags, ", ") + "]\n")
		}
	}
	doc.WriteString("---\n\n")
	doc.WriteString("# " + title + "\n\n")
	if content != "" {
		doc.WriteString(content + "\n")
	}
	finalText := doc.String()
	if err := writeFileAtomicInDir(realBucketDir, targetFile, []byte(finalText)); err != nil {
		return NoteSummary{}, err
	}
	e.Invalidate()
	return summarizeMarkdownFile(cleanRel, finalText, time.Now()), nil
}

func writeFileAtomicInDir(dir, targetPath string, data []byte) error {
	tmpFile, err := os.CreateTemp(dir, ".note-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmpFile.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmpFile.Chmod(0o600); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if _, err := tmpFile.Write(data); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if err := tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if err := tmpFile.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, targetPath); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func sanitizeYAMLLine(s string) string {
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	return strings.TrimSpace(s)
}

func buildIndexSnapshot(rootDir string) (*indexSnapshot, error) {
	absRoot, err := filepath.Abs(rootDir)
	if err != nil {
		return nil, err
	}
	if info, err := os.Stat(absRoot); err != nil {
		return nil, err
	} else if !info.IsDir() {
		return nil, errors.New("workspace root is not a directory")
	}

	rootFS, err := os.OpenRoot(absRoot)
	if err != nil {
		return nil, err
	}
	defer rootFS.Close()

	ignoreRules := LoadIgnoreRules(absRoot)
	var notes []NoteSummary
	goalsByPath := make(map[string][]GoalItem)
	var gitCandidates []string

	_ = filepath.WalkDir(absRoot, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		rel, relErr := filepath.Rel(absRoot, p)
		if relErr != nil {
			return nil
		}
		if rel == "." {
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		cleanRel := filepath.ToSlash(rel)

		if d.IsDir() {
			if strings.EqualFold(d.Name(), ".git") {
				parentRel := path.Dir(cleanRel)
				if parentRel == "" {
					parentRel = "."
				}
				gitCandidates = append(gitCandidates, parentRel)
				return filepath.SkipDir
			}
			if IsSensitiveRelPath(cleanRel) || MatchIgnoreRules(cleanRel, ignoreRules) {
				return filepath.SkipDir
			}
			return nil
		}
		if len(notes) >= maxScanFiles {
			return fs.SkipAll
		}
		if !strings.EqualFold(filepath.Ext(d.Name()), ".md") {
			return nil
		}
		if IsSensitiveRelPath(cleanRel) || MatchIgnoreRules(cleanRel, ignoreRules) {
			return nil
		}
		info, infoErr := d.Info()
		if infoErr != nil || !info.Mode().IsRegular() || info.Size() > maxReadFileLen {
			return nil
		}
		f, openErr := rootFS.Open(cleanRel)
		if openErr != nil {
			return nil
		}
		raw, readErr := io.ReadAll(io.LimitReader(f, maxReadFileLen+1))
		_ = f.Close()
		if readErr != nil || len(raw) > maxReadFileLen {
			return nil
		}
		text := string(raw)
		meta, body := parseFrontmatter(text)
		summary := summarizeMarkdownParsed(cleanRel, meta, body, info.ModTime())
		notes = append(notes, summary)

		if noteGoals := extractGoalsFromBody(cleanRel, summary.Title, body); len(noteGoals) > 0 {
			goalsByPath[cleanRel] = noteGoals
		}
		return nil
	})

	sort.Slice(notes, func(i, j int) bool {
		return notes[i].ModifiedAt > notes[j].ModifiedAt
	})

	var goals []GoalItem
	for _, n := range notes {
		if len(goals) >= 200 {
			break
		}
		for _, g := range goalsByPath[n.Path] {
			goals = append(goals, g)
			if len(goals) >= 200 {
				break
			}
		}
	}

	byPath := make(map[string]NoteSummary, len(notes))
	byStem := make(map[string]string, len(notes))
	for _, n := range notes {
		byPath[n.Path] = n
		stem := strings.ToLower(strings.TrimSuffix(path.Base(n.Path), path.Ext(n.Path)))
		if _, exists := byStem[stem]; !exists {
			byStem[stem] = n.Path
		}
	}

	edges := make([]GraphEdge, 0)
	edgeSeen := make(map[string]bool)
	backlinkMap := make(map[string][]string)

	for _, n := range notes {
		for _, targetRaw := range n.Links {
			target := resolveNoteLinkTarget(n.Path, targetRaw, byPath, byStem)
			if target == "" || target == n.Path {
				continue
			}
			key := n.Path + "->" + target
			if edgeSeen[key] {
				continue
			}
			edgeSeen[key] = true
			edges = append(edges, GraphEdge{Source: n.Path, Target: target})
			backlinkMap[target] = append(backlinkMap[target], n.Path)
		}
	}
	for i := range notes {
		if bl := backlinkMap[notes[i].Path]; len(bl) > 0 {
			notes[i].Backlinks = bl
		}
		byPath[notes[i].Path] = notes[i]
	}

	repos := inspectGitRepos(absRoot, gitCandidates)
	assets := loadOptionalLocalAssets(rootFS)

	return &indexSnapshot{
		rootDir: absRoot,
		builtAt: time.Now().UTC(),
		notes:   notes,
		byPath:  byPath,
		goals:   goals,
		edges:   edges,
		repos:   repos,
		assets:  assets,
	}, nil
}

func summarizeMarkdownFile(cleanRel, text string, modTime time.Time) NoteSummary {
	meta, body := parseFrontmatter(text)
	return summarizeMarkdownParsed(cleanRel, meta, body, modTime)
}

func summarizeMarkdownParsed(cleanRel string, meta map[string]string, body string, modTime time.Time) NoteSummary {
	section := "notes"
	if idx := strings.IndexByte(cleanRel, '/'); idx > 0 {
		section = cleanRel[:idx]
	}
	title := strings.TrimSpace(meta["title"])
	if title == "" {
		rem := body
		for rem != "" {
			line, next, hasNL := strings.Cut(rem, "\n")
			if m := headingPattern.FindStringSubmatch(line); len(m) == 2 {
				title = strings.TrimSpace(m[1])
				break
			}
			if !hasNL {
				break
			}
			rem = next
		}
	}
	if title == "" {
		title = strings.TrimSuffix(path.Base(cleanRel), path.Ext(cleanRel))
	}

	excerpt := buildExcerpt(body)
	tags := parseTags(meta["tags"])
	links := extractLinks(body)
	sourceURL := strings.TrimSpace(meta["source_url"])

	cat := "note"
	lowerSec := strings.ToLower(section)
	if sourceURL != "" || lowerSec == "sources" || lowerSec == "output" || strings.Contains(strings.ToLower(cleanRel), "情报") {
		cat = "digest"
	} else if lowerSec == "projects" || strings.Contains(body, "- [ ] ") {
		cat = "goal"
	}

	return NoteSummary{
		ID:         cleanRel,
		Path:       cleanRel,
		Title:      title,
		Section:    section,
		Category:   cat,
		Excerpt:    excerpt,
		Tags:       tags,
		Links:      links,
		Words:      len([]rune(strings.TrimSpace(body))),
		LocalOnly:  HasLocalOnlyFrontmatter(meta),
		ModifiedAt: modTime.UTC().Format(time.RFC3339),
		SourceURL:  sourceURL,
	}
}

func stripYAMLInlineComment(val string) string {
	var quote byte
	for i := 0; i < len(val); i++ {
		c := val[i]
		if quote != 0 {
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '\'' || c == '"' {
			quote = c
			continue
		}
		if c == '#' && (i == 0 || val[i-1] == ' ' || val[i-1] == '\t') {
			return strings.TrimSpace(val[:i])
		}
	}
	return strings.TrimSpace(val)
}

func parseFrontmatter(text string) (map[string]string, string) {
	meta := map[string]string{}
	normalized := strings.TrimPrefix(text, "\uFEFF")
	normalized = strings.ReplaceAll(normalized, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")

	firstLine, rest, ok := strings.Cut(normalized, "\n")
	if !ok || strings.TrimSpace(firstLine) != "---" {
		return meta, normalized
	}

	var headerLines []string
	foundEnd := false
	body := ""
	rem := rest
	for {
		line, after, hasNL := strings.Cut(rem, "\n")
		if strings.TrimSpace(line) == "---" {
			foundEnd = true
			if hasNL {
				body = after
			}
			break
		}
		headerLines = append(headerLines, line)
		if !hasNL {
			break
		}
		rem = after
	}
	if !foundEnd {
		return meta, normalized
	}

	for _, line := range headerLines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		colon := strings.IndexByte(line, ':')
		if colon <= 0 {
			continue
		}
		k := strings.ToLower(strings.TrimSpace(line[:colon]))
		rawVal := stripYAMLInlineComment(strings.TrimSpace(line[colon+1:]))
		v := strings.TrimSpace(strings.Trim(rawVal, `"'`))
		if k != "" && v != "" {
			meta[k] = v
		}
	}
	return meta, body
}

func parseTags(raw string) []string {
	cleaned := strings.Trim(strings.TrimSpace(raw), "[]")
	if cleaned == "" {
		return nil
	}
	var tags []string
	for _, part := range strings.Split(cleaned, ",") {
		t := strings.Trim(strings.TrimSpace(part), `"'`)
		if t != "" {
			tags = append(tags, t)
		}
	}
	return tags
}

func buildExcerpt(body string) string {
	var lines []string
	rem := body
	for rem != "" {
		line, next, hasNL := strings.Cut(rem, "\n")
		trimmed := strings.TrimSpace(line)
		if trimmed != "" && !strings.HasPrefix(trimmed, "#") && !strings.HasPrefix(trimmed, "```") && !strings.HasPrefix(trimmed, "---") {
			trimmed = strings.TrimLeft(trimmed, ">*- ")
			if trimmed != "" {
				lines = append(lines, trimmed)
			}
			if len(lines) >= 3 {
				break
			}
		}
		if !hasNL {
			break
		}
		rem = next
	}
	joined := multiSpacePattern.ReplaceAllString(strings.Join(lines, " "), " ")
	runes := []rune(strings.TrimSpace(joined))
	if len(runes) > 140 {
		return string(runes[:140]) + "…"
	}
	return string(runes)
}

func extractLinks(body string) []string {
	seen := map[string]bool{}
	var links []string
	for _, m := range wikiLinkPattern.FindAllStringSubmatch(body, -1) {
		target := strings.TrimSpace(m[1])
		if target != "" && !seen[target] {
			seen[target] = true
			links = append(links, target)
		}
	}
	for _, m := range mdLinkPattern.FindAllStringSubmatch(body, -1) {
		target := strings.TrimSpace(strings.SplitN(m[1], "#", 2)[0])
		if target != "" && !strings.HasPrefix(target, "http") && !seen[target] {
			seen[target] = true
			links = append(links, target)
		}
	}
	return links
}

func resolveNoteLinkTarget(sourcePath, raw string, byPath map[string]NoteSummary, byStem map[string]string) string {
	cleaned := strings.TrimSpace(strings.ReplaceAll(raw, "\\", "/"))
	if cleaned == "" {
		return ""
	}
	if !strings.HasSuffix(strings.ToLower(cleaned), ".md") {
		if _, ok := byPath[cleaned+".md"]; ok {
			return cleaned + ".md"
		}
	}
	if _, ok := byPath[cleaned]; ok {
		return cleaned
	}
	joined := path.Clean(path.Join(path.Dir(sourcePath), cleaned))
	if _, ok := byPath[joined]; ok {
		return joined
	}
	if !strings.HasSuffix(strings.ToLower(joined), ".md") {
		if _, ok := byPath[joined+".md"]; ok {
			return joined + ".md"
		}
	}
	stem := strings.ToLower(strings.TrimSuffix(path.Base(cleaned), path.Ext(cleaned)))
	return byStem[stem]
}

func extractGoalsFromBody(cleanRel, title, body string) []GoalItem {
	var out []GoalItem
	rem := body
	for rem != "" {
		line, next, hasNL := strings.Cut(rem, "\n")
		if m := taskItemPattern.FindStringSubmatch(line); len(m) == 3 {
			done := strings.EqualFold(m[1], "x")
			itemText := strings.TrimSpace(m[2])
			if itemText != "" {
				out = append(out, GoalItem{
					ID:       cleanRel + ":" + itemText,
					Text:     itemText,
					Done:     done,
					NotePath: cleanRel,
					Title:    title,
				})
				if len(out) >= 12 {
					break
				}
			}
		}
		if !hasNL {
			break
		}
		rem = next
	}
	return out
}

func inspectGitRepos(absRoot string, relDirs []string) []RepoStatus {
	if len(relDirs) == 0 {
		return nil
	}
	sort.Strings(relDirs)
	if len(relDirs) > 12 {
		relDirs = relDirs[:12]
	}
	var out []RepoStatus
	for _, rel := range relDirs {
		dir := absRoot
		name := filepath.Base(absRoot)
		if rel != "." {
			dir = filepath.Join(absRoot, filepath.FromSlash(rel))
			name = path.Base(rel)
		}
		branch := runGitBrief(dir, "branch", "--show-current")
		if branch == "" {
			branch = "HEAD"
		}
		commit := runGitBrief(dir, "rev-parse", "--short", "HEAD")
		porcelain := runGitBrief(dir, "status", "--porcelain")
		dirty := 0
		if porcelain != "" {
			for _, ln := range strings.Split(porcelain, "\n") {
				if strings.TrimSpace(ln) != "" {
					dirty++
				}
			}
		}
		out = append(out, RepoStatus{
			Name:       name,
			Path:       rel,
			Branch:     branch,
			Commit:     commit,
			DirtyCount: dirty,
			InProgress: dirty > 0,
		})
	}
	return out
}

func runGitBrief(dir string, args ...string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	raw, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

func loadOptionalLocalAssets(rootFS *os.Root) AssetInventory {
	inv := AssetInventory{
		Configured: false,
		LocalOnly:  true,
		Items:      []map[string]any{},
	}
	if rootFS == nil {
		return inv
	}
	if info, err := rootFS.Lstat(".erdai-assets.json"); err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return inv
	}
	f, err := rootFS.Open(".erdai-assets.json")
	if err != nil {
		return inv
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxReadFileLen))
	if err != nil {
		return inv
	}
	var items []map[string]any
	if err := json.Unmarshal(raw, &items); err != nil {
		return inv
	}
	inv.Configured = true
	inv.Items = items
	return inv
}
