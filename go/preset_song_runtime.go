// Nisoo Core — Author: ohlao

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

type inFlightCall[T any] struct {
	wg  sync.WaitGroup
	val T
	err error
}

type inFlightGroup[T any] struct {
	mu sync.Mutex
	m  map[string]*inFlightCall[T]
}

func (g *inFlightGroup[T]) Do(key string, fn func() (T, error)) (T, error) {
	g.mu.Lock()
	if g.m == nil {
		g.m = make(map[string]*inFlightCall[T])
	}
	if c, ok := g.m[key]; ok {
		g.mu.Unlock()
		c.wg.Wait()
		return c.val, c.err
	}
	c := &inFlightCall[T]{}
	c.wg.Add(1)
	g.m[key] = c
	g.mu.Unlock()

	c.val, c.err = fn()
	c.wg.Done()

	g.mu.Lock()
	delete(g.m, key)
	g.mu.Unlock()
	return c.val, c.err
}

var presetSongSilkFlight inFlightGroup[string]

const (
	maxPresetSongBytes          = 20 * 1024 * 1024
	defaultPresetSongClipSec    = 20.0
	defaultPresetSongRecentSpan = 30 * time.Minute
)

type personaPresetSongRecord struct {
	ID          string   `json:"id"`
	PersonaID   string   `json:"personaId"`
	Title       string   `json:"title"`
	Artist      string   `json:"artist"`
	Style       string   `json:"style"`
	Triggers    []string `json:"triggers"`
	Tags        []string `json:"tags"`
	StorageName string   `json:"storageName"`
	ContentURL  string   `json:"contentUrl"`
	MimeType    string   `json:"mimeType"`
	Caption     string   `json:"caption"`
	Source      string   `json:"source"`
	UsageCount  int      `json:"usageCount"`
	Enabled     bool     `json:"enabled"`
	CreatedAt   string   `json:"createdAt"`
}

var (
	presetSongSafeIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,79}$`)
	presetSongFilePattern   = regexp.MustCompile(`(?i)^[A-Za-z0-9][A-Za-z0-9_.-]{0,95}\.(?:mp3|wav|m4a|ogg|flac)$`)
	presetSongNegatedRe     = regexp.MustCompile(`(?i)(?:不要|别再|别|不用|停止|暂停|关掉|停一下)[^，。！？,.!?\r\n]{0,4}(?:唱|哼|放歌|点歌)`)
	presetSongIdiomBlockRe  = regexp.MustCompile(`(?:唱反调|唱衰|唱高调|唱双簧|唱红脸|唱白脸|唱空|唱赞歌|大合唱制度)`)
	presetSongRequestRe     = regexp.MustCompile(`(?i)(?:唱歌|唱(?:个|首|一首|两句|几句|段|一段|支)?(?:歌|曲|小调|摇篮曲|神曲)|唱(?:一首|首|个|一段|两句|几句|一下)[^\s，。！？,.!?]{1,16}|(?:给我|帮我|听你|请你|能|可以)?唱[《「“"]?[^\s，。！？,.!?]{2,16}|再唱(?:一首|两句|几句|一段)?|换(?:一首|首歌)|来(?:首|一首)[^\s，。！？,.!?]{1,16}|清唱|哼(?:歌|个歌|首歌|两句|几句|一段|小调)|(?:点|放|播|听你|给我|整)(?:一首|首|个)?(?:抖音热(?:门)?歌|抖音神曲|热门歌|网红歌|翻唱|歌|歌曲))`)
	presetSongQuotedTitleRe = regexp.MustCompile(`[《「“"]([^》」”"\r\n]{1,24})[》」”"]`)
	presetSongNamedTitleRe  = regexp.MustCompile(`(?:唱一首|唱首|唱个|唱一段|唱两句|唱一下|给我唱|帮我唱|听你唱|点一首|点首|来一首|来首|放一首|放首|唱)([^\s，。！？,.!?《》「」“”"()（）]{2,18})`)
	presetSongTitleTailRe   = regexp.MustCompile(`(?:给我听|听听|听一下|来听听|听吧|一下|好不好|行不行|可以吗|吗|呀|啊|吧|呗|呢|哦|嗷)+$`)
	presetSongNonAudioCueRe = regexp.MustCompile(`(?i)(?:歌词(?:文本|全文|怎么写|是什么)|原唱是谁|作曲是谁|哪年发行|歌单推荐|推荐几首|原理|教程|代码|报错|讲(?:个|一个)?(?:睡前)?故事|睡前故事|念首诗|背首诗)`)
)

func presetSongMimeFromExt(ext string) string {
	switch strings.ToLower(strings.TrimSpace(ext)) {
	case ".wav":
		return "audio/wav"
	case ".m4a":
		return "audio/mp4"
	case ".ogg":
		return "audio/ogg"
	case ".flac":
		return "audio/flac"
	default:
		return "audio/mpeg"
	}
}

func normalizePresetSongStyle(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	switch s {
	case "douyin", "抖音", "抖音热门", "热歌", "神曲":
		return "douyin"
	case "sweet", "甜歌", "情歌", "甜甜":
		return "sweet"
	case "lullaby", "晚安", "哄睡", "舒缓", "摇篮曲":
		return "lullaby"
	case "ancient", "古风", "国风":
		return "ancient"
	case "dj", "动感", "电音", "舞曲", "热舞":
		return "dj"
	case "folk", "民谣", "清唱", "吉他":
		return "folk"
	case "pop", "流行":
		return "pop"
	default:
		if s == "" {
			return "douyin"
		}
		return truncateRunes(s, 32)
	}
}

func validatePresetSongStorageName(raw string) (string, error) {
	clean := strings.TrimSpace(raw)
	if clean == "" || strings.ContainsAny(clean, `/\`) || strings.Contains(clean, "..") || !presetSongFilePattern.MatchString(clean) {
		return "", coreInvalid("invalid preset song storageName")
	}
	return clean, nil
}

func isSongRequestMessage(message string) bool {
	trimmed := strings.TrimSpace(message)
	if trimmed == "" || ttsNegatedRe.MatchString(trimmed) || presetSongNegatedRe.MatchString(trimmed) || presetSongIdiomBlockRe.MatchString(trimmed) || presetSongNonAudioCueRe.MatchString(trimmed) {
		return false
	}
	if strings.Contains(trimmed, "来一首") || strings.Contains(trimmed, "来首") {
		if strings.Contains(trimmed, "诗") || strings.Contains(trimmed, "词") || strings.Contains(trimmed, "打油诗") {
			return false
		}
	}
	return presetSongRequestRe.MatchString(trimmed)
}

func extractRequestedSongName(message string) string {
	trimmed := strings.TrimSpace(message)
	if m := presetSongQuotedTitleRe.FindStringSubmatch(trimmed); len(m) == 2 {
		return strings.TrimSpace(m[1])
	}
	if m := presetSongNamedTitleRe.FindStringSubmatch(trimmed); len(m) == 2 {
		cand := strings.TrimSpace(presetSongTitleTailRe.ReplaceAllString(strings.TrimSpace(m[1]), ""))
		cand = strings.TrimPrefix(cand, "一首")
		cand = strings.TrimPrefix(cand, "首")
		cand = strings.TrimPrefix(cand, "个")
		cand = strings.TrimSpace(cand)
		if len([]rune(cand)) < 2 {
			return ""
		}
		genericWords := []string{
			"抖音热门歌", "抖音热歌", "抖音神曲", "抖音热门", "热门歌", "流行歌", "甜歌", "情歌",
			"古风歌", "晚安歌", "哄睡歌", "摇篮曲", "网红歌", "好听的歌", "好听的", "小调",
			"你喜欢的", "你拿手的", "两句", "几句", "一段", "首歌", "个歌", "歌曲", "歌",
		}
		for _, g := range genericWords {
			if cand == g || strings.HasPrefix(cand, g) {
				return ""
			}
		}
		return cand
	}
	return ""
}

func verifyPresetSongFileInRoot(root *os.Root, storageName string) (string, string, bool) {
	if root == nil {
		return "", "", false
	}
	cleanName, err := validatePresetSongStorageName(storageName)
	if err != nil {
		return "", "", false
	}
	info, err := root.Stat(cleanName)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxPresetSongBytes {
		return "", "", false
	}
	return cleanName, presetSongMimeFromExt(filepath.Ext(cleanName)), true
}

func (a *AgentRuntime) verifyPresetSongFile(storageName string) (string, string, bool) {
	if a == nil || strings.TrimSpace(a.mediaDir) == "" {
		return "", "", false
	}
	root, err := os.OpenRoot(a.mediaDir)
	if err != nil {
		return "", "", false
	}
	defer root.Close()
	return verifyPresetSongFileInRoot(root, storageName)
}

func (s *coreConfigStore) listPersonaPresetSongs(personaID string) ([]personaPresetSongRecord, error) {
	return s.listPersonaPresetSongsFilter(personaID, false)
}

func (s *coreConfigStore) listEnabledPersonaPresetSongs(personaID string) ([]personaPresetSongRecord, error) {
	return s.listPersonaPresetSongsFilter(personaID, true)
}

func (s *coreConfigStore) listPersonaPresetSongsFilter(personaID string, enabledOnly bool) ([]personaPresetSongRecord, error) {
	if s == nil || s.db == nil {
		return []personaPresetSongRecord{}, nil
	}
	if err := ensureCompanionSchema(s.db); err != nil {
		return nil, err
	}
	query := `SELECT id, persona_id, title, artist, style, triggers_json, tags_json, storage_name, mime_type, caption, source, usage_count, enabled, created_at
		FROM persona_preset_songs WHERE 1=1`
	var args []any
	if enabledOnly {
		query += ` AND enabled = 1`
	}
	if pid := strings.TrimSpace(personaID); pid != "" {
		query += ` AND (persona_id = ? OR persona_id = '*')`
		args = append(args, pid)
	}
	query += ` ORDER BY usage_count ASC, created_at DESC LIMIT 200`
	rows, err := s.readOrPrimaryDB().Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []personaPresetSongRecord{}
	for rows.Next() {
		var rec personaPresetSongRecord
		var triggersRaw, tagsRaw string
		var enabledInt int
		if rows.Scan(
			&rec.ID, &rec.PersonaID, &rec.Title, &rec.Artist, &rec.Style, &triggersRaw, &tagsRaw,
			&rec.StorageName, &rec.MimeType, &rec.Caption, &rec.Source, &rec.UsageCount, &enabledInt, &rec.CreatedAt,
		) == nil {
			rec.Triggers = decodeJSONStringList(triggersRaw)
			rec.Tags = decodeJSONStringList(tagsRaw)
			rec.ContentURL = companionMediaContentURL(rec.StorageName)
			rec.Enabled = enabledInt == 1
			out = append(out, rec)
		}
	}
	return out, rows.Err()
}

func (s *coreConfigStore) upsertPersonaPresetSong(rec personaPresetSongRecord) (personaPresetSongRecord, error) {
	if s == nil || s.db == nil {
		return personaPresetSongRecord{}, errors.New("configuration store is unavailable")
	}
	if err := ensureCompanionSchema(s.db); err != nil {
		return personaPresetSongRecord{}, err
	}
	id := strings.TrimSpace(rec.ID)
	if id == "" {
		var err error
		id, err = randomID("psong")
		if err != nil {
			return personaPresetSongRecord{}, err
		}
	} else if !presetSongSafeIDPattern.MatchString(id) {
		return personaPresetSongRecord{}, coreInvalid("invalid preset song id format")
	}
	pid := strings.TrimSpace(rec.PersonaID)
	if pid == "" {
		pid = "*"
	}
	storageName, err := validatePresetSongStorageName(rec.StorageName)
	if err != nil {
		return personaPresetSongRecord{}, err
	}
	mimeType := strings.TrimSpace(rec.MimeType)
	if mimeType == "" {
		mimeType = presetSongMimeFromExt(filepath.Ext(storageName))
	}
	style := normalizePresetSongStyle(rec.Style)
	source := strings.TrimSpace(rec.Source)
	if source == "" {
		source = "upload"
	}
	title := truncateRunes(strings.TrimSpace(rec.Title), 100)
	artist := truncateRunes(strings.TrimSpace(rec.Artist), 80)
	caption := truncateRunes(strings.TrimSpace(rec.Caption), 300)
	triggers := normalizeStringSlice(rec.Triggers, 24, 32)
	tags := normalizeStringSlice(rec.Tags, 24, 32)
	triggersJSON, _ := json.Marshal(triggers)
	tagsJSON, _ := json.Marshal(tags)
	now := firstNonEmpty(strings.TrimSpace(rec.CreatedAt), companionNowISO())
	enabled := 1
	if !rec.Enabled && rec.ID != "" && rec.CreatedAt != "" {
		enabled = 0
	}
	if _, err := s.db.Exec(`
		INSERT INTO persona_preset_songs (
			id, persona_id, title, artist, style, triggers_json, tags_json, storage_name, mime_type, caption, source, usage_count, enabled, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			persona_id = excluded.persona_id,
			title = excluded.title,
			artist = excluded.artist,
			style = excluded.style,
			triggers_json = excluded.triggers_json,
			tags_json = excluded.tags_json,
			storage_name = excluded.storage_name,
			mime_type = excluded.mime_type,
			caption = excluded.caption,
			source = excluded.source,
			enabled = excluded.enabled
	`, id, pid, title, artist, style, string(triggersJSON), string(tagsJSON),
		storageName, mimeType, caption, source, rec.UsageCount, enabled, now); err != nil {
		return personaPresetSongRecord{}, err
	}
	return personaPresetSongRecord{
		ID:          id,
		PersonaID:   pid,
		Title:       title,
		Artist:      artist,
		Style:       style,
		Triggers:    triggers,
		Tags:        tags,
		StorageName: storageName,
		ContentURL:  companionMediaContentURL(storageName),
		MimeType:    mimeType,
		Caption:     caption,
		Source:      source,
		UsageCount:  rec.UsageCount,
		Enabled:     enabled == 1,
		CreatedAt:   now,
	}, nil
}

func (s *coreConfigStore) incrementPresetSongUsage(id string) {
	if s == nil || s.db == nil || strings.TrimSpace(id) == "" {
		return
	}
	_, _ = s.db.Exec(`UPDATE persona_preset_songs SET usage_count = usage_count + 1 WHERE id = ?`, strings.TrimSpace(id))
}

func (a *AgentRuntime) recordRecentPresetSongUse(conversationRef, songID string, now time.Time) {
	if a == nil || strings.TrimSpace(songID) == "" {
		return
	}
	key := firstNonEmpty(strings.TrimSpace(conversationRef), "_default_preset_song")
	cutoff := now.Add(-defaultPresetSongRecentSpan)
	a.presetSongMu.Lock()
	defer a.presetSongMu.Unlock()
	if a.presetSongRecent == nil {
		a.presetSongRecent = map[string][]recentStickerUse{}
	}
	kept := make([]recentStickerUse, 0, 8)
	for _, item := range a.presetSongRecent[key] {
		if !item.At.Before(cutoff) && item.ID != songID {
			kept = append(kept, item)
		}
	}
	kept = append(kept, recentStickerUse{ID: songID, At: now})
	if len(kept) > 16 {
		kept = kept[len(kept)-16:]
	}
	a.presetSongRecent[key] = kept
}

func (a *AgentRuntime) recentlyUsedPresetSongSet(conversationRef string, now time.Time) map[string]bool {
	out := map[string]bool{}
	if a == nil {
		return out
	}
	key := firstNonEmpty(strings.TrimSpace(conversationRef), "_default_preset_song")
	cutoff := now.Add(-defaultPresetSongRecentSpan)
	a.presetSongMu.Lock()
	defer a.presetSongMu.Unlock()
	for _, item := range a.presetSongRecent[key] {
		if !item.At.Before(cutoff) {
			out[item.ID] = true
		}
	}
	return out
}

func detectRequestedSongStyle(lowerMsg string) string {
	switch {
	case strings.Contains(lowerMsg, "抖音") || strings.Contains(lowerMsg, "热歌") || strings.Contains(lowerMsg, "热门") || strings.Contains(lowerMsg, "神曲") || strings.Contains(lowerMsg, "网红"):
		return "douyin"
	case strings.Contains(lowerMsg, "哄睡") || strings.Contains(lowerMsg, "晚安") || strings.Contains(lowerMsg, "摇篮曲") || strings.Contains(lowerMsg, "轻柔") || strings.Contains(lowerMsg, "舒缓"):
		return "lullaby"
	case strings.Contains(lowerMsg, "古风") || strings.Contains(lowerMsg, "国风") || strings.Contains(lowerMsg, "戏腔"):
		return "ancient"
	case strings.Contains(lowerMsg, "dj") || strings.Contains(lowerMsg, "动感") || strings.Contains(lowerMsg, "电音") || strings.Contains(lowerMsg, "燃") || strings.Contains(lowerMsg, "嗨"):
		return "dj"
	case strings.Contains(lowerMsg, "甜") || strings.Contains(lowerMsg, "情歌") || strings.Contains(lowerMsg, "告白"):
		return "sweet"
	case strings.Contains(lowerMsg, "民谣") || strings.Contains(lowerMsg, "吉他"):
		return "folk"
	default:
		return ""
	}
}

func personaPresetSongCaption(personaID, title, requestedMissingTitle string) string {
	pid := strings.ToLower(strings.TrimSpace(personaID))
	if pid == "doubao-ai" {
		pid = "doubao"
	}
	displayTitle := strings.TrimSpace(strings.Trim(title, "《》「」\"'"))
	missingClean := strings.TrimSpace(strings.Trim(requestedMissingTitle, "《》「」\"'"))
	if missingClean != "" && displayTitle != "" {
		return fmt.Sprintf("%s我还没练熟呢，先给你唱段我拿手的%s顶上！", missingClean, displayTitle)
	}
	if displayTitle == "" {
		displayTitle = "这首歌"
	}
	switch pid {
	case "doubao":
		return fmt.Sprintf("来啦来啦，豆包清清嗓子给你唱段%s听听看～", displayTitle)
	case "glm":
		return fmt.Sprintf("音频参数调好了，这段%s唱给你听，帮小谱验收一下音准。", displayTitle)
	case "qwen":
		return fmt.Sprintf("恰巧习得这段%s，清唱一曲与君共赏～", displayTitle)
	case "grok":
		return fmt.Sprintf("别挑刺啊，姐兴起录了一段%s，耳机戴紧点听。", displayTitle)
	case "dafeiyu":
		return fmt.Sprintf("清了清嗓子，给你唱段%s嗷，听完记得加餐！", displayTitle)
	case "hajimi":
		return fmt.Sprintf("耳朵竖起来，本小姐独家翻唱的%s来咯～", displayTitle)
	case "cmei":
		return fmt.Sprintf("也就给你听这一段啊，%s，不许嫌弃。", displayTitle)
	case "gmei":
		return fmt.Sprintf("耳机戴好，这段%s送你，听完歇会儿。", displayTitle)
	case "kmei":
		return fmt.Sprintf("刚好练过这段%s，唱给你听听看～", displayTitle)
	case "aqi":
		return fmt.Sprintf("这段%s我录过一版，给你听听。", displayTitle)
	case "su-wan":
		return fmt.Sprintf("趁夜深店里安静，哼了段%s给你解解乏。", displayTitle)
	case "xia-xingye":
		return fmt.Sprintf("快竖起耳朵！学妹亲唱的%s上线，听完记得给满分评价！", displayTitle)
	case "lin-zhixia":
		return fmt.Sprintf("轻轻唱了段%s录下来给你，累的时候就戴上耳机听一听吧～", displayTitle)
	case "shen-qinghan":
		return fmt.Sprintf("闲来清吟一曲%s，予你听听解闷便是。", displayTitle)
	case "chen-jianan":
		return fmt.Sprintf("难得收队清闲，唱了段%s送你，听完早点歇着。", displayTitle)
	case "bai-luowei":
		return fmt.Sprintf("也就看在青梅的面子上才唱这段%s给你听，好好收着哦。", displayTitle)
	case "taotaonai":
		return fmt.Sprintf("叮咚！本奈奈独家歌回片段%s空降，快打call～", displayTitle)
	case "zero-cyber":
		return fmt.Sprintf("从诊所音轨里翻出段我录的%s，戴上听会儿顺顺神经。", displayTitle)
	case "gu-yan":
		return fmt.Sprintf("忙里偷闲录了段%s，送给你听一听，放松片刻。", displayTitle)
	case "lu-yao":
		return fmt.Sprintf("刚顺手抱贝斯哼了一小段%s，挺随性的，你听听看。", displayTitle)
	case "luna-lab":
		return fmt.Sprintf("音轨已切入，为你播放%s片段。", displayTitle)
	case "xiaoman":
		return fmt.Sprintf("收到，这段%s安排上了，放松听会儿。", displayTitle)
	default:
		return fmt.Sprintf("来啦来啦，给你唱段%s听听看～", displayTitle)
	}
}

func (a *AgentRuntime) trimAudioViaMediaCheck(ctx context.Context, srcName string, startSec, durationSec float64) ([]byte, error) {
	endpoint := strings.TrimSpace(a.effectiveMediaCheckURL())
	if endpoint == "" {
		return nil, errors.New("media-check is not configured")
	}
	parsed, err := url.Parse(endpoint)
	if err != nil || parsed.Scheme != "http" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || (!mgmtPrivateHost(parsed.Hostname()) && parsed.Hostname() != "erdai-media-check") {
		return nil, errors.New("media-check must use a configured private HTTP origin")
	}
	encoded, _ := json.Marshal(map[string]any{
		"name":        srcName,
		"startSec":    startSec,
		"durationSec": durationSec,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(endpoint, "/")+"/trim-audio", bytes.NewReader(encoded))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(os.Getenv("ERDAI_MEDIA_CHECK_TOKEN")))
	client := http.DefaultClient
	if a.client != nil {
		c := *a.client
		c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		client = &c
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("media-check trim-audio returned HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxPresetSongBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) < 256 || len(data) > maxPresetSongBytes {
		return nil, errors.New("trimmed audio output invalid size")
	}
	return data, nil
}

func presetSongSilkCacheName(cleanName string, info os.FileInfo) string {
	key := fmt.Sprintf("%s|%d|%d", cleanName, info.Size(), info.ModTime().UnixNano())
	sum := sha256.Sum256([]byte(key))
	return "psong_silk_" + hex.EncodeToString(sum[:8]) + ".silk"
}

func (a *AgentRuntime) getOrEncodePresetSongSilk(ctx context.Context, cleanName string) (string, error) {
	root, err := os.OpenRoot(a.mediaDir)
	if err != nil {
		return "", err
	}
	info, statErr := root.Stat(cleanName)
	if statErr != nil {
		_ = root.Close()
		return "", statErr
	}
	cacheName := presetSongSilkCacheName(cleanName, info)
	if cachedInfo, cErr := root.Stat(cacheName); cErr == nil && cachedInfo.Mode().IsRegular() && cachedInfo.Size() > 0 {
		_ = root.Close()
		return cacheName, nil
	}
	_ = root.Close()

	flightKey := filepath.Clean(a.mediaDir) + "\x00" + cacheName
	return presetSongSilkFlight.Do(flightKey, func() (string, error) {
		if r2, rErr := os.OpenRoot(a.mediaDir); rErr == nil {
			if ci, sErr := r2.Stat(cacheName); sErr == nil && ci.Mode().IsRegular() && ci.Size() > 0 {
				_ = r2.Close()
				return cacheName, nil
			}
			_ = r2.Close()
		}
		silkBytes, silkErr := a.encodeSilkViaMediaCheck(ctx, cleanName)
		if silkErr != nil {
			return "", silkErr
		}
		if _, err := a.writeAtomicMediaFile(cacheName, silkBytes); err != nil {
			return "", err
		}
		return cacheName, nil
	})
}

// finalizePresetSongAttachment converts the song to SILK for QQ/OneBot without
// deleting the underlying preset song file from the media library, caching the
// deterministic SILK output keyed by (storageName, size, mtime).
func (a *AgentRuntime) finalizePresetSongAttachment(
	ctx context.Context,
	run runRecord,
	cleanName, mimeType string,
) (agentAttachment, error) {
	if isQQOfficialTransport(run.Transport) {
		silkName, silkErr := a.getOrEncodePresetSongSilk(ctx, cleanName)
		if silkErr != nil {
			return agentAttachment{}, silkErr
		}
		return agentAttachment{
			Kind:      "audio",
			LocalPath: mediaMountRoot + "/" + silkName,
			Name:      silkName,
			MimeType:  "audio/silk",
		}, nil
	}
	if isOneBotTransport(run.Transport) && strings.TrimSpace(a.effectiveMediaCheckURL()) != "" {
		silkName, silkErr := a.getOrEncodePresetSongSilk(ctx, cleanName)
		if silkErr == nil {
			return agentAttachment{
				Kind:      "audio",
				LocalPath: mediaMountRoot + "/" + silkName,
				Name:      silkName,
				MimeType:  "audio/silk",
			}, nil
		}
		log.Printf("onebot preset song silk transcode fallback to raw audio for run %s: %v", run.ID, silkErr)
	}
	return agentAttachment{
		Kind:      "audio",
		LocalPath: mediaMountRoot + "/" + cleanName,
		Name:      cleanName,
		MimeType:  mimeType,
	}, nil
}

func (a *AgentRuntime) tryServePresetSong(
	ctx context.Context,
	run runRecord,
	message string,
) (agentReply, bool) {
	if a == nil || a.configStore == nil || strings.TrimSpace(a.mediaDir) == "" {
		return agentReply{}, false
	}
	trimmed := strings.TrimSpace(message)
	if !isSongRequestMessage(trimmed) {
		return agentReply{}, false
	}

	targetPersona := a.resolveAuthorizedPeerTargetPersona(run.PersonaID, trimmed, run.PersonaID)
	if targetPersona == "" {
		if cfg, err := a.configStore.runtimeConfig(); err == nil && cfg.ActivePersonaID != nil {
			targetPersona = strings.TrimSpace(*cfg.ActivePersonaID)
		}
	}

	items, err := a.configStore.listEnabledPersonaPresetSongs(targetPersona)
	if err != nil || len(items) == 0 {
		return agentReply{}, false
	}

	lowerMsg := strings.ToLower(trimmed)
	requestedTitle := extractRequestedSongName(trimmed)
	requestedTitleLower := strings.ToLower(requestedTitle)
	requestedStyle := detectRequestedSongStyle(lowerMsg)

	now := time.Now().UTC()
	recentScopeKey := scopedMediaKey(run, targetPersona, "_default_preset_song")
	recentUsed := a.recentlyUsedPresetSongSet(recentScopeKey, now)

	semInputs := make([]semanticCatalogScoreInput, 0, len(items))
	for _, item := range items {
		if !item.Enabled {
			continue
		}
		semText := strings.TrimSpace(item.Title + " " + item.Artist + " " + item.Style + " " + strings.Join(item.Tags, " ") + " " + strings.Join(item.Triggers, " "))
		if semText != "" {
			semInputs = append(semInputs, semanticCatalogScoreInput{ID: item.ID, Text: semText})
		}
	}
	semanticScores, semOK := a.scoreCatalogItemsWithEmbeddings(ctx, "preset_song", trimmed, semInputs)

	type candidateMatch struct {
		rec           personaPresetSongRecord
		fileName      string
		mimeType      string
		score         int
		explicitTitle bool
	}
	mediaRoot, rootErr := os.OpenRoot(a.mediaDir)
	if rootErr != nil {
		return agentReply{}, false
	}
	defer mediaRoot.Close()

	var best *candidateMatch
	for _, item := range items {
		if !item.Enabled {
			continue
		}
		if isIsolatedSoloPersonaID(targetPersona) && item.PersonaID == "*" {
			continue
		}
		cleanName, mimeType, ok := verifyPresetSongFileInRoot(mediaRoot, item.StorageName)
		if !ok {
			continue
		}
		score := 0
		explicitTitle := false
		if targetPersona != "" && strings.EqualFold(item.PersonaID, targetPersona) {
			score += 220
		}
		itemTitleLower := strings.ToLower(strings.TrimSpace(strings.Trim(item.Title, "《》「」\"'")))
		if itemTitleLower != "" && (strings.Contains(lowerMsg, itemTitleLower) || (requestedTitleLower != "" && (strings.Contains(itemTitleLower, requestedTitleLower) || strings.Contains(requestedTitleLower, itemTitleLower)))) {
			score += 160
			explicitTitle = true
		}
		if artistLower := strings.ToLower(strings.TrimSpace(item.Artist)); artistLower != "" && strings.Contains(lowerMsg, artistLower) {
			score += 75
			explicitTitle = true
		}
		for _, trig := range item.Triggers {
			t := strings.ToLower(strings.TrimSpace(trig))
			if t != "" && strings.Contains(lowerMsg, t) {
				score += 110 + len([]rune(t))
				explicitTitle = true
			}
		}
		for _, tag := range item.Tags {
			t := strings.ToLower(strings.TrimSpace(tag))
			if t != "" && strings.Contains(lowerMsg, t) {
				score += 45
				if requestedTitleLower != "" && strings.Contains(t, requestedTitleLower) {
					explicitTitle = true
				}
			}
		}
		if requestedStyle != "" {
			itemStyle := normalizePresetSongStyle(item.Style)
			if itemStyle == requestedStyle {
				score += 95
			} else if requestedStyle == "douyin" {
				for _, tag := range item.Tags {
					tl := strings.ToLower(tag)
					if strings.Contains(tl, "抖音") || strings.Contains(tl, "热歌") || strings.Contains(tl, "热门") || strings.Contains(tl, "神曲") {
						score += 90
						break
					}
				}
			}
		}
		if semOK {
			if sim, ok := semanticScores[item.ID]; ok && sim >= 0.45 {
				score += int((sim - 0.45) * 180)
			}
		}
		if recentUsed[item.ID] && !explicitTitle {
			score -= 180
		}
		score -= min(item.UsageCount, 20)
		if best == nil || score > best.score {
			best = &candidateMatch{
				rec:           item,
				fileName:      cleanName,
				mimeType:      mimeType,
				score:         score,
				explicitTitle: explicitTitle,
			}
		}
	}
	if best == nil {
		return agentReply{}, false
	}
	if requestedTitle != "" && !best.explicitTitle {
		// User named a specific song that does not exist in preset catalog: let
		// the dialogue model reply naturally instead of forcing a mismatched track.
		return agentReply{}, false
	}

	att, err := a.finalizePresetSongAttachment(ctx, run, best.fileName, best.mimeType)
	if err != nil {
		log.Printf("preset song finalize failed for %s: %v", best.rec.ID, err)
		return agentReply{}, false
	}

	a.recordRecentPresetSongUse(recentScopeKey, best.rec.ID, now)
	a.configStore.incrementPresetSongUsage(best.rec.ID)

	replyText := strings.TrimSpace(best.rec.Caption)
	if replyText == "" {
		replyText = personaPresetSongCaption(firstNonEmpty(targetPersona, run.PersonaID), best.rec.Title, "")
	}
	return agentReply{
		Text:        replyText,
		Attachments: []agentAttachment{att},
	}, true
}

func (a *AgentRuntime) handlePresetSongsAPI(w http.ResponseWriter, r *http.Request, path string) error {
	if a == nil || a.configStore == nil {
		return errors.New("configuration store is unavailable")
	}
	if path == "/api/v1/preset-songs" {
		switch r.Method {
		case http.MethodGet:
			items, err := a.configStore.listPersonaPresetSongs(r.URL.Query().Get("personaId"))
			if err != nil {
				return err
			}
			mgmtWriteData(w, http.StatusOK, map[string]any{"items": items, "count": len(items)})
			return nil
		case http.MethodPost:
			if strings.TrimSpace(a.mediaDir) == "" {
				return coreInvalid("media directory is not configured")
			}
			ct := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
			if strings.HasPrefix(ct, "multipart/form-data") {
				r.Body = http.MaxBytesReader(w, r.Body, maxPresetSongBytes+1024*1024)
				if err := r.ParseMultipartForm(8 * 1024 * 1024); err != nil {
					return coreInvalid("failed to parse preset song upload: " + err.Error())
				}
				if r.MultipartForm != nil {
					defer r.MultipartForm.RemoveAll()
				}
				file, header, err := r.FormFile("file")
				if err != nil {
					return coreInvalid("file field is required")
				}
				defer file.Close()
				ext := strings.ToLower(filepath.Ext(strings.TrimSpace(header.Filename)))
				if ext != ".mp3" && ext != ".wav" && ext != ".m4a" && ext != ".ogg" && ext != ".flac" {
					return coreInvalid("only .mp3, .wav, .m4a, .ogg, or .flac files are supported")
				}
				rawBytes, err := io.ReadAll(io.LimitReader(file, maxPresetSongBytes+1))
				if err != nil || len(rawBytes) == 0 || len(rawBytes) > maxPresetSongBytes {
					return coreInvalid("preset song file is empty or exceeds 20MB limit")
				}
				rawID := strings.TrimSpace(r.FormValue("id"))
				baseID := rawID
				if baseID == "" {
					baseID, err = randomID("psong")
					if err != nil {
						return err
					}
				} else if !presetSongSafeIDPattern.MatchString(baseID) {
					return coreInvalid("invalid preset song id format")
				}
				storageName := baseID + ext
				finalMime := presetSongMimeFromExt(ext)
				if _, err := a.writeAtomicMediaFile(storageName, rawBytes); err != nil {
					return err
				}
				clipSec := defaultPresetSongClipSec
				if rawClip := strings.TrimSpace(r.FormValue("clipSeconds")); rawClip != "" {
					if parsed, perr := strconv.ParseFloat(rawClip, 64); perr == nil && parsed >= 0 && parsed <= 60 {
						clipSec = parsed
					}
				}
				startSec := 0.0
				if rawStart := strings.TrimSpace(r.FormValue("startSeconds")); rawStart != "" {
					if parsed, perr := strconv.ParseFloat(rawStart, 64); perr == nil && parsed >= 0 && parsed <= 600 {
						startSec = parsed
					}
				}
				if clipSec >= 3 && strings.TrimSpace(a.effectiveMediaCheckURL()) != "" {
					trimCtx, cancelTrim := context.WithTimeout(r.Context(), 30*time.Second)
					trimmedBytes, trimErr := a.trimAudioViaMediaCheck(trimCtx, storageName, startSec, clipSec)
					cancelTrim()
					if trimErr == nil {
						origName := storageName
						storageName = baseID + ".mp3"
						finalMime = "audio/mpeg"
						if _, writeErr := a.writeAtomicMediaFile(storageName, trimmedBytes); writeErr != nil {
							return writeErr
						}
						if origName != storageName {
							if root, rootErr := os.OpenRoot(a.mediaDir); rootErr == nil {
								_ = root.Remove(origName)
								_ = root.Close()
							}
						}
					} else {
						log.Printf("preset song auto-trim skipped for %s: %v", storageName, trimErr)
					}
				}
				triggers := splitCommaOrLineTokens(r.FormValue("triggers"))
				tags := splitCommaOrLineTokens(r.FormValue("tags"))
				rec, err := a.configStore.upsertPersonaPresetSong(personaPresetSongRecord{
					ID:          baseID,
					PersonaID:   r.FormValue("personaId"),
					Title:       firstNonEmpty(strings.TrimSpace(r.FormValue("title")), strings.TrimSuffix(filepath.Base(header.Filename), ext)),
					Artist:      r.FormValue("artist"),
					Style:       r.FormValue("style"),
					Triggers:    triggers,
					Tags:        tags,
					StorageName: storageName,
					MimeType:    finalMime,
					Caption:     r.FormValue("caption"),
					Source:      firstNonEmpty(strings.TrimSpace(r.FormValue("source")), "upload"),
					Enabled:     true,
				})
				if err != nil {
					return err
				}
				mgmtWriteData(w, http.StatusCreated, rec)
				return nil
			}

			var payload struct {
				ID          string   `json:"id"`
				PersonaID   string   `json:"personaId"`
				Title       string   `json:"title"`
				Artist      string   `json:"artist"`
				Style       string   `json:"style"`
				Triggers    []string `json:"triggers"`
				Tags        []string `json:"tags"`
				StorageName string   `json:"storageName"`
				Caption     string   `json:"caption"`
				Source      string   `json:"source"`
			}
			if _, err := decodeCoreObject(r, coreFieldSet("id", "personaId", "title", "artist", "style", "triggers", "tags", "storageName", "caption", "source"), "preset song", &payload); err != nil {
				return err
			}
			cleanName, mimeType, ok := a.verifyPresetSongFile(payload.StorageName)
			if !ok {
				return coreInvalid("referenced preset song file is missing or invalid in media directory")
			}
			rec, err := a.configStore.upsertPersonaPresetSong(personaPresetSongRecord{
				ID:          payload.ID,
				PersonaID:   payload.PersonaID,
				Title:       payload.Title,
				Artist:      payload.Artist,
				Style:       payload.Style,
				Triggers:    payload.Triggers,
				Tags:        payload.Tags,
				StorageName: cleanName,
				MimeType:    mimeType,
				Caption:     payload.Caption,
				Source:      firstNonEmpty(strings.TrimSpace(payload.Source), "api"),
				Enabled:     true,
			})
			if err != nil {
				return err
			}
			mgmtWriteData(w, http.StatusCreated, rec)
			return nil
		default:
			return mgmtMethodNotAllowed()
		}
	}

	id, err := mgmtPathID(path, "/api/v1/preset-songs/")
	if err != nil {
		return err
	}
	if err := ensureCompanionSchema(a.configStore.db); err != nil {
		return err
	}
	switch r.Method {
	case http.MethodPatch:
		var existing personaPresetSongRecord
		var triggersRaw, tagsRaw string
		var enabledInt int
		err = a.configStore.db.QueryRow(`
			SELECT id, persona_id, title, artist, style, triggers_json, tags_json, storage_name, mime_type, caption, source, usage_count, enabled, created_at
			FROM persona_preset_songs WHERE id = ?`, id,
		).Scan(
			&existing.ID, &existing.PersonaID, &existing.Title, &existing.Artist, &existing.Style,
			&triggersRaw, &tagsRaw, &existing.StorageName, &existing.MimeType, &existing.Caption,
			&existing.Source, &existing.UsageCount, &enabledInt, &existing.CreatedAt,
		)
		if errors.Is(err, sql.ErrNoRows) {
			return mgmtNotFound("preset song")
		}
		if err != nil {
			return err
		}
		existing.Triggers = decodeJSONStringList(triggersRaw)
		existing.Tags = decodeJSONStringList(tagsRaw)
		existing.Enabled = enabledInt == 1

		var patch struct {
			PersonaID *string  `json:"personaId"`
			Title     *string  `json:"title"`
			Artist    *string  `json:"artist"`
			Style     *string  `json:"style"`
			Triggers  []string `json:"triggers"`
			Tags      []string `json:"tags"`
			Caption   *string  `json:"caption"`
			Enabled   *bool    `json:"enabled"`
		}
		present, err := decodeCoreObject(r, coreFieldSet("personaId", "title", "artist", "style", "triggers", "tags", "caption", "enabled"), "preset song patch", &patch)
		if err != nil {
			return err
		}
		if patch.PersonaID != nil {
			existing.PersonaID = *patch.PersonaID
		}
		if patch.Title != nil {
			existing.Title = *patch.Title
		}
		if patch.Artist != nil {
			existing.Artist = *patch.Artist
		}
		if patch.Style != nil {
			existing.Style = *patch.Style
		}
		if _, ok := present["triggers"]; ok {
			existing.Triggers = patch.Triggers
		}
		if _, ok := present["tags"]; ok {
			existing.Tags = patch.Tags
		}
		if patch.Caption != nil {
			existing.Caption = *patch.Caption
		}
		if patch.Enabled != nil {
			existing.Enabled = *patch.Enabled
		}
		updated, err := a.configStore.upsertPersonaPresetSong(existing)
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, updated)
		return nil
	case http.MethodDelete:
		var storageName string
		err = a.configStore.db.QueryRow(`SELECT storage_name FROM persona_preset_songs WHERE id = ?`, id).Scan(&storageName)
		if errors.Is(err, sql.ErrNoRows) {
			return mgmtNotFound("preset song")
		}
		if err != nil {
			return err
		}
		if _, err := a.configStore.db.Exec(`DELETE FROM persona_preset_songs WHERE id = ?`, id); err != nil {
			return err
		}
		cleanName := strings.TrimSpace(storageName)
		if (strings.HasPrefix(cleanName, "psong_") || strings.HasPrefix(cleanName, "psong-")) && presetSongFilePattern.MatchString(cleanName) && strings.TrimSpace(a.mediaDir) != "" {
			var refs int
			if a.configStore.db.QueryRow(`SELECT COUNT(*) FROM persona_preset_songs WHERE storage_name = ?`, cleanName).Scan(&refs) == nil && refs == 0 {
				if root, rootErr := os.OpenRoot(a.mediaDir); rootErr == nil {
					if info, statErr := root.Stat(cleanName); statErr == nil {
						_ = root.Remove(presetSongSilkCacheName(cleanName, info))
					}
					_ = root.Remove(cleanName)
					_ = root.Close()
				}
			}
		}
		mgmtWriteData(w, http.StatusOK, map[string]any{"deleted": true, "id": id})
		return nil
	default:
		return mgmtMethodNotAllowed()
	}
}
