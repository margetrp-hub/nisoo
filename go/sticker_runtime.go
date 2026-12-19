// Nisoo Core — Author: ohlao

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/draw"
	_ "image/jpeg"
	"image/png"
	"io"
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

const (
	maxStickerBytes          = 5 * 1024 * 1024
	defaultStickerCooldown   = 45 * time.Second
	defaultStickerRecentSpan = 30 * time.Minute
	defaultStickerMaxDim     = 180
	minStickerMaxDim         = 96
	maxStickerMaxDim         = 320
	maxStickerCacheEntries   = 256
	maxStickerCacheBytes     = 16 << 20
)

type stickerResizeCacheEntry struct {
	data     []byte
	lastUsed int64
}

var (
	stickerResizeCacheMu    sync.Mutex
	stickerResizeCacheMap   = map[string]stickerResizeCacheEntry{}
	stickerResizeCacheBytes int
	stickerResizeCacheSeq   int64
)

func stickerResizeCacheGet(key string) ([]byte, bool) {
	stickerResizeCacheMu.Lock()
	defer stickerResizeCacheMu.Unlock()
	if ent, ok := stickerResizeCacheMap[key]; ok && len(ent.data) > 0 {
		stickerResizeCacheSeq++
		ent.lastUsed = stickerResizeCacheSeq
		stickerResizeCacheMap[key] = ent
		return ent.data, true
	}
	return nil, false
}

func stickerResizeCachePut(key string, data []byte) {
	if len(data) == 0 || len(data) > maxStickerCacheBytes/4 {
		return
	}
	stickerResizeCacheMu.Lock()
	defer stickerResizeCacheMu.Unlock()
	if prev, ok := stickerResizeCacheMap[key]; ok {
		stickerResizeCacheBytes -= len(prev.data)
		delete(stickerResizeCacheMap, key)
	}
	for len(stickerResizeCacheMap) >= maxStickerCacheEntries || (stickerResizeCacheBytes+len(data) > maxStickerCacheBytes && len(stickerResizeCacheMap) > 0) {
		var oldestKey string
		var oldestSeq int64
		first := true
		for k, v := range stickerResizeCacheMap {
			if first || v.lastUsed < oldestSeq {
				oldestKey = k
				oldestSeq = v.lastUsed
				first = false
			}
		}
		stickerResizeCacheBytes -= len(stickerResizeCacheMap[oldestKey].data)
		delete(stickerResizeCacheMap, oldestKey)
	}
	stickerResizeCacheSeq++
	stickerResizeCacheMap[key] = stickerResizeCacheEntry{data: data, lastUsed: stickerResizeCacheSeq}
	stickerResizeCacheBytes += len(data)
}

func invalidateStickerResizeCache(storageName string) {
	clean := filepath.Base(strings.TrimSpace(storageName))
	if clean == "" || clean == "." {
		return
	}
	stickerResizeCacheMu.Lock()
	defer stickerResizeCacheMu.Unlock()
	for k, v := range stickerResizeCacheMap {
		if strings.Contains(k, clean) {
			stickerResizeCacheBytes -= len(v.data)
			delete(stickerResizeCacheMap, k)
		}
	}
}

type recentStickerUse struct {
	ID string
	At time.Time
}

type personaStickerRecord struct {
	ID          string   `json:"id"`
	PersonaID   string   `json:"personaId"`
	Emotion     string   `json:"emotion"`
	Label       string   `json:"label"`
	Tags        []string `json:"tags"`
	StorageName string   `json:"storageName"`
	ContentURL  string   `json:"contentUrl"`
	MimeType    string   `json:"mimeType"`
	Source      string   `json:"source"`
	UsageCount  int      `json:"usageCount"`
	Enabled     bool     `json:"enabled"`
	CreatedAt   string   `json:"createdAt"`
}

func companionMediaContentURL(storageName string) string {
	clean := filepath.Base(strings.TrimSpace(storageName))
	if clean == "" || clean == "." || clean == ".." {
		return ""
	}
	return "/api/v1/companion/media/" + url.PathEscape(clean)
}

func scopedMediaKey(run runRecord, personaID, fallback string) string {
	conv := strings.TrimSpace(runtimeScopeFromRun(run).memoryConversationRef())
	if conv == "" {
		conv = strings.TrimSpace(run.ConversationRef)
	}
	if conv == "" {
		conv = strings.TrimSpace(fallback)
	}
	pid := strings.ToLower(strings.TrimSpace(personaID))
	if pid == "" {
		return conv
	}
	return conv + "|" + pid
}

var (
	stickerCreateVerbRe  = regexp.MustCompile(`(?i)(画|生成|制作|创作|重画|设计).{0,14}表情包`)
	stickerRequestRe     = regexp.MustCompile(`(?i)(?:发|来|给|丢|甩|斗|整|回|看|要).{0,14}(?:表情包|贴图|梗图|表情)|斗图`)
	stickerCollectRe     = regexp.MustCompile(`(?i)(?:存|收|收藏|加入|收进|添加到).{0,8}表情包`)
	stickerCommonMemeRe  = regexp.MustCompile(`(?i)(?:热梗|梗图|沙雕|搞笑|公用|通用|吃瓜).{0,8}(?:表情包|贴图|表情)?|(?:表情包|贴图).{0,6}(?:热梗|沙雕|搞笑|公用|通用)`)
	stickerNonPureCueRe  = regexp.MustCompile(`(?i)(?:为什么|怎么|解释|帮我查|搜索|翻译|写一篇|分析|总结|代码|报错|天气|新闻|？|\?)`)
	stickerSafeIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,79}$`)
	stickerFilePattern   = regexp.MustCompile(`(?i)^[A-Za-z0-9][A-Za-z0-9_-]{0,79}\.(?:png|jpe?g|webp|gif)$`)
)

func explicitStickerRequest(message string) bool {
	trimmed := strings.TrimSpace(message)
	if trimmed == "" || stickerCreateVerbRe.MatchString(trimmed) || stickerCollectRe.MatchString(trimmed) {
		return false
	}
	return stickerRequestRe.MatchString(trimmed)
}

func normalizeStickerEmotion(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "lazy", "angry", "love", "shocked", "sad", "happy":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return "happy"
	}
}

var stickerEmotionRules = []struct {
	emotion  string
	keywords []string
}{
	{"lazy", []string{"干饭", "白米饭", "摸鱼", "好累", "好困", "不想动", "下班", "打哈欠", "躺平", "睡觉", "摆烂", "摸了", "懒得", "已老实", "求放过", "先躺为敬", "佛系", "困", "累", "饿", "吃饭", "歇会儿", "歇会", "算了", "懒", "发呆", "躺"}},
	{"angry", []string{"炸毛", "生气", "气死", "讨厌", "算力储备", "哈气", "滚", "闭嘴", "不理你", "坏蛋", "笨蛋", "哼", "胖", "顶回去", "看你装", "记仇", "无语", "黑线", "急了", "切", "才不是", "胡说", "少来", "嘴硬", "烦", "不干", "别闹", "过分", "气", "欠揍", "闭麦"}},
	{"love", []string{"贴贴", "摸摸头", "抱抱", "爱你", "喜欢你", "比心", "么么", "亲亲", "最喜欢", "撒娇", "可爱", "想你", "小红花", "感谢大佬", "大佬", "点赞", "好耶", "嘿嘿", "嘻嘻", "亲", "夸", "乖", "好看", "厉害", "真棒", "谢谢", "贴", "宠", "心动"}},
	{"shocked", []string{"风控", "离谱", "震惊", "我靠", "卧槽", "救命", "圆场", "尴尬", "不是吧", "啊这", "完蛋", "坏了", "危", "吃瓜", "离大谱", "尊嘟假嘟", "绷不住", "瞳孔地震", "哎呀", "哇", "啥", "居然", "竟然", "真的假的", "懵", "挠头", "歪了", "数错", "算错", "啊？", "诶", "不会吧"}},
	{"sad", []string{"难过", "委屈", "想哭", "受伤", "心碎", "呜呜", "安慰", "歇十分钟", "好烦", "崩溃", "emo", "失眠", "裂开", "谁懂", "救命啊", "心累", "唉", "扎心", "头疼", "脑仁疼", "没了", "寄", "完了", "呜"}},
	{"happy", []string{"哈哈", "笑死", "包在我身上", "没问题", "搞定", "过关", "兜底", "开心", "太好了", "不错", "行，我看看", "交给我", "冲", "笑不活", "还得是你", "666", "牛啊", "绝了", "哈哈哈", "嘿", "耶", "稳", "好呀", "妙", "安排", "妥", "爽", "乐"}},
}

func detectStickerEmotion(message, replyText string) string {
	combined := strings.ToLower(strings.TrimSpace(message + " " + replyText))
	if combined == "" {
		return ""
	}
	for _, rule := range stickerEmotionRules {
		for _, kw := range rule.keywords {
			if strings.Contains(combined, kw) {
				return rule.emotion
			}
		}
	}
	return ""
}

func deterministicStickerRoll(run runRecord) float64 {
	seed := strings.TrimSpace(run.EventID) + ":" + strings.TrimSpace(run.ID)
	sum := sha256.Sum256([]byte("erdai-sticker-v1:" + seed))
	val := binary.BigEndian.Uint64(sum[:8])
	return float64(val) / float64(^uint64(0))
}

func (a *AgentRuntime) canUseStickerCooldown(conversationRef string, now time.Time) bool {
	key := strings.TrimSpace(conversationRef)
	if key == "" {
		key = "_default_sticker"
	}
	a.stickerMu.Lock()
	defer a.stickerMu.Unlock()
	if last, ok := a.stickerLastAt[key]; ok && now.Sub(last) < defaultStickerCooldown {
		return false
	}
	return true
}

func (a *AgentRuntime) recordStickerCooldown(conversationRef string, now time.Time) {
	key := strings.TrimSpace(conversationRef)
	if key == "" {
		key = "_default_sticker"
	}
	a.stickerMu.Lock()
	defer a.stickerMu.Unlock()
	if a.stickerLastAt == nil {
		a.stickerLastAt = map[string]time.Time{}
	}
	if len(a.stickerLastAt) > 256 {
		cutoff := now.Add(-defaultStickerCooldown * 2)
		for k, ts := range a.stickerLastAt {
			if ts.Before(cutoff) {
				delete(a.stickerLastAt, k)
			}
		}
	}
	a.stickerLastAt[key] = now
}

func (a *AgentRuntime) allowStickerCooldown(conversationRef string, now time.Time) bool {
	key := strings.TrimSpace(conversationRef)
	if key == "" {
		key = "_default_sticker"
	}
	a.stickerMu.Lock()
	defer a.stickerMu.Unlock()
	if a.stickerLastAt == nil {
		a.stickerLastAt = map[string]time.Time{}
	}
	if last, ok := a.stickerLastAt[key]; ok && now.Sub(last) < defaultStickerCooldown {
		return false
	}
	if len(a.stickerLastAt) > 256 {
		cutoff := now.Add(-defaultStickerCooldown * 2)
		for k, ts := range a.stickerLastAt {
			if ts.Before(cutoff) {
				delete(a.stickerLastAt, k)
			}
		}
	}
	a.stickerLastAt[key] = now
	return true
}

func (a *AgentRuntime) recordRecentStickerUse(conversationRef, stickerID string, now time.Time) {
	if a == nil || strings.TrimSpace(stickerID) == "" {
		return
	}
	key := strings.TrimSpace(conversationRef)
	if key == "" {
		key = "_default_sticker"
	}
	cutoff := now.Add(-defaultStickerRecentSpan)
	a.stickerMu.Lock()
	defer a.stickerMu.Unlock()
	if a.stickerRecent == nil {
		a.stickerRecent = map[string][]recentStickerUse{}
	}
	if len(a.stickerRecent) > 256 {
		for k, items := range a.stickerRecent {
			active := items[:0]
			for _, it := range items {
				if !it.At.Before(cutoff) {
					active = append(active, it)
				}
			}
			if len(active) == 0 {
				delete(a.stickerRecent, k)
			} else {
				a.stickerRecent[k] = active
			}
		}
	}
	kept := make([]recentStickerUse, 0, 8)
	for _, item := range a.stickerRecent[key] {
		if !item.At.Before(cutoff) && item.ID != stickerID {
			kept = append(kept, item)
		}
	}
	kept = append(kept, recentStickerUse{ID: stickerID, At: now})
	if len(kept) > 16 {
		kept = kept[len(kept)-16:]
	}
	a.stickerRecent[key] = kept
}

func (a *AgentRuntime) recentlyUsedStickerSet(conversationRef string, now time.Time) map[string]bool {
	out := map[string]bool{}
	if a == nil {
		return out
	}
	key := strings.TrimSpace(conversationRef)
	if key == "" {
		key = "_default_sticker"
	}
	cutoff := now.Add(-defaultStickerRecentSpan)
	a.stickerMu.Lock()
	defer a.stickerMu.Unlock()
	for _, item := range a.stickerRecent[key] {
		if !item.At.Before(cutoff) {
			out[item.ID] = true
		}
	}
	return out
}

func (s *coreConfigStore) listPersonaStickers(personaID, emotion string) ([]personaStickerRecord, error) {
	if s == nil || s.db == nil {
		return []personaStickerRecord{}, nil
	}
	if err := ensureCompanionSchema(s.db); err != nil {
		return nil, err
	}
	query := `SELECT id, persona_id, emotion, label, tags_json, storage_name, mime_type, source, usage_count, enabled, created_at
		FROM persona_stickers WHERE 1=1`
	var args []any
	if pid := strings.TrimSpace(personaID); pid != "" {
		query += ` AND persona_id = ?`
		args = append(args, pid)
	}
	if em := strings.TrimSpace(emotion); em != "" {
		query += ` AND emotion = ?`
		args = append(args, normalizeStickerEmotion(em))
	}
	query += ` ORDER BY usage_count ASC, created_at DESC LIMIT 200`
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []personaStickerRecord{}
	for rows.Next() {
		var rec personaStickerRecord
		var tagsRaw string
		var enabledInt int
		if rows.Scan(&rec.ID, &rec.PersonaID, &rec.Emotion, &rec.Label, &tagsRaw, &rec.StorageName, &rec.MimeType, &rec.Source, &rec.UsageCount, &enabledInt, &rec.CreatedAt) == nil {
			rec.Tags = decodeJSONStringList(tagsRaw)
			rec.ContentURL = companionMediaContentURL(rec.StorageName)
			rec.Enabled = enabledInt == 1
			out = append(out, rec)
		}
	}
	return out, rows.Err()
}

func (s *coreConfigStore) upsertPersonaSticker(rec personaStickerRecord) (personaStickerRecord, error) {
	if s == nil || s.db == nil {
		return personaStickerRecord{}, errors.New("configuration store is unavailable")
	}
	if err := ensureCompanionSchema(s.db); err != nil {
		return personaStickerRecord{}, err
	}
	id := strings.TrimSpace(rec.ID)
	if id == "" {
		var err error
		id, err = randomID("stk")
		if err != nil {
			return personaStickerRecord{}, err
		}
	}
	pid := strings.TrimSpace(rec.PersonaID)
	if pid == "" {
		pid = "*"
	}
	emotion := normalizeStickerEmotion(rec.Emotion)
	storageName := filepath.Base(strings.TrimSpace(rec.StorageName))
	if storageName == "" || storageName == "." || storageName == "/" {
		return personaStickerRecord{}, errors.New("storageName is required")
	}
	mimeType := strings.TrimSpace(rec.MimeType)
	if mimeType == "" {
		mimeType = "image/png"
	}
	source := strings.TrimSpace(rec.Source)
	if source == "" {
		source = "curated"
	}
	now := firstNonEmpty(strings.TrimSpace(rec.CreatedAt), companionNowISO())
	tagsJSON, _ := json.Marshal(rec.Tags)
	if len(rec.Tags) == 0 {
		tagsJSON = []byte("[]")
	}
	enabled := 1
	if !rec.Enabled && rec.ID != "" && rec.CreatedAt != "" {
		enabled = 0
	}
	_, err := s.db.Exec(`
		INSERT INTO persona_stickers (id, persona_id, emotion, label, tags_json, storage_name, mime_type, source, usage_count, enabled, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			persona_id = excluded.persona_id,
			emotion = excluded.emotion,
			label = excluded.label,
			tags_json = excluded.tags_json,
			storage_name = excluded.storage_name,
			mime_type = excluded.mime_type,
			source = excluded.source,
			enabled = excluded.enabled
	`, id, pid, emotion, strings.TrimSpace(rec.Label), string(tagsJSON), storageName, mimeType, source, rec.UsageCount, enabled, now)
	if err != nil {
		return personaStickerRecord{}, err
	}
	rec.ID = id
	rec.PersonaID = pid
	rec.Emotion = emotion
	rec.StorageName = storageName
	rec.ContentURL = companionMediaContentURL(storageName)
	rec.MimeType = mimeType
	rec.Source = source
	rec.Enabled = enabled == 1
	rec.CreatedAt = now
	invalidateStickerResizeCache(storageName)
	return rec, nil
}

func (s *coreConfigStore) incrementStickerUsage(id string) {
	if s == nil || s.db == nil || strings.TrimSpace(id) == "" {
		return
	}
	_, _ = s.db.Exec(`UPDATE persona_stickers SET usage_count = usage_count + 1 WHERE id = ?`, strings.TrimSpace(id))
}

func (a *AgentRuntime) pickStickerAttachment(personaID, emotion string, preferCommon bool) (agentAttachment, string, bool) {
	return a.pickStickerAttachmentWithContext(personaID, emotion, "", "", "", preferCommon)
}

func (a *AgentRuntime) pickStickerAttachmentWithContext(
	personaID, emotion, conversationRef, message, replyText string,
	preferCommon bool,
) (agentAttachment, string, bool) {
	return a.pickStickerAttachmentSemantic(context.Background(), personaID, emotion, conversationRef, message, replyText, preferCommon, 0)
}

func (a *AgentRuntime) pickStickerAttachmentSemantic(
	ctx context.Context,
	personaID, emotion, conversationRef, message, replyText string,
	preferCommon bool,
	minSemanticOnlyScore float64,
) (agentAttachment, string, bool) {
	if a == nil || a.configStore == nil || a.configStore.db == nil || strings.TrimSpace(a.mediaDir) == "" {
		return agentAttachment{}, "", false
	}
	if err := ensureCompanionSchema(a.configStore.db); err != nil {
		return agentAttachment{}, "", false
	}
	pid := strings.TrimSpace(personaID)
	em := strings.TrimSpace(emotion)
	type tierQuery struct {
		where string
		args  []any
	}
	var tiers []tierQuery
	if preferCommon {
		if em != "" {
			tiers = append(tiers, tierQuery{`persona_id = '*' AND emotion = ?`, []any{em}})
		}
		tiers = append(tiers, tierQuery{`persona_id = '*'`, nil})
		if pid != "" && em != "" {
			tiers = append(tiers, tierQuery{`persona_id = ? AND emotion = ?`, []any{pid, em}})
		}
		if pid != "" {
			tiers = append(tiers, tierQuery{`persona_id = ?`, []any{pid}})
		}
	} else {
		if pid != "" && em != "" {
			tiers = append(tiers, tierQuery{`persona_id = ? AND emotion = ?`, []any{pid, em}})
		}
		if pid != "" {
			tiers = append(tiers, tierQuery{`persona_id = ?`, []any{pid}})
		}
		if !isIsolatedSoloPersonaID(pid) {
			if em != "" {
				tiers = append(tiers, tierQuery{`persona_id = '*' AND emotion = ?`, []any{em}})
			}
			tiers = append(tiers, tierQuery{`persona_id = '*'`, nil})
		}
	}

	recentScopeKey := strings.TrimSpace(conversationRef)
	nowUTC := time.Now().UTC()
	recentUsed := a.recentlyUsedStickerSet(recentScopeKey, nowUTC)
	if !strings.Contains(recentScopeKey, "|") && pid != "" {
		for k, v := range a.recentlyUsedStickerSet(scopedMediaKey(runRecord{ConversationRef: recentScopeKey}, pid, "_default_sticker"), nowUTC) {
			if v {
				recentUsed[k] = true
			}
		}
	}
	contextText := strings.ToLower(strings.TrimSpace(message + " " + replyText))
	type stickerRow struct {
		id         string
		cleanName  string
		mimeType   string
		label      string
		emotion    string
		tags       []string
		usageCount int
	}
	type stickerCandidate struct {
		id         string
		cleanName  string
		mimeType   string
		score      int
		usageCount int
	}

	db := a.configStore.readOrPrimaryDB()
	for _, tier := range tiers {
		rows, err := db.Query(`SELECT id, storage_name, mime_type, label, emotion, tags_json, usage_count FROM persona_stickers WHERE enabled = 1 AND `+tier.where+` ORDER BY usage_count ASC, created_at ASC LIMIT 24`, tier.args...)
		if err != nil {
			continue
		}
		var tierRows []stickerRow
		for rows.Next() {
			var id, storageName, mimeType, label, rowEmotion, tagsRaw string
			var usageCount int
			if rows.Scan(&id, &storageName, &mimeType, &label, &rowEmotion, &tagsRaw, &usageCount) != nil {
				continue
			}
			cleanName := filepath.Base(strings.TrimSpace(storageName))
			if cleanName == "" || cleanName == "." || cleanName == ".." {
				continue
			}
			fullPath := filepath.Join(a.mediaDir, cleanName)
			info, statErr := os.Stat(fullPath)
			if statErr != nil || !info.Mode().IsRegular() || info.Size() <= 0 {
				continue
			}
			mt := strings.TrimSpace(mimeType)
			if mt == "" {
				mt = "image/png"
			}
			tierRows = append(tierRows, stickerRow{
				id:         id,
				cleanName:  cleanName,
				mimeType:   mt,
				label:      label,
				emotion:    rowEmotion,
				tags:       decodeJSONStringList(tagsRaw),
				usageCount: usageCount,
			})
		}
		_ = rows.Close()
		if len(tierRows) == 0 {
			continue
		}

		var semanticScores map[string]float64
		semOK := false
		if ctx != nil && (contextText != "" || minSemanticOnlyScore > 0) {
			semInputs := make([]stickerSemanticInput, len(tierRows))
			for idx, row := range tierRows {
				semInputs[idx] = stickerSemanticInput{
					ID:      row.id,
					Label:   row.label,
					Emotion: row.emotion,
					Tags:    row.tags,
				}
			}
			queryForSem := strings.TrimSpace(replyText + " " + message)
			semanticScores, semOK = a.scoreStickerCandidatesWithEmbeddings(ctx, queryForSem, semInputs)
		}

		var best *stickerCandidate
		for _, row := range tierRows {
			if minSemanticOnlyScore > 0 {
				if !semOK || semanticScores[row.id] < minSemanticOnlyScore {
					continue
				}
			}
			score := 0
			if recentUsed[row.id] {
				score -= 120
			}
			if contextText != "" {
				if lbl := strings.ToLower(strings.TrimSpace(row.label)); lbl != "" && strings.Contains(contextText, lbl) {
					score += 35
				}
				for _, tag := range row.tags {
					t := strings.ToLower(strings.TrimSpace(tag))
					if t != "" && strings.Contains(contextText, t) {
						score += 40
					}
				}
			}
			if semOK {
				if sim, ok := semanticScores[row.id]; ok && sim >= 0.45 {
					score += int((sim - 0.45) * 180)
				}
			}
			score -= min(row.usageCount, 20)
			if best == nil || score > best.score {
				best = &stickerCandidate{
					id: row.id, cleanName: row.cleanName, mimeType: row.mimeType, score: score, usageCount: row.usageCount,
				}
			}
		}
		if best != nil {
			return agentAttachment{
				Kind:      "image",
				LocalPath: mediaMountRoot + "/" + best.cleanName,
				Name:      best.cleanName,
				MimeType:  best.mimeType,
				IsSticker: true,
			}, best.id, true
		}
	}
	return agentAttachment{}, "", false
}

func (a *AgentRuntime) stickerSemanticEnabled() bool {
	if a == nil || a.configStore == nil {
		return false
	}
	policy := a.configStore.retrievalPolicy()
	return policy.Enabled && policy.VectorAlgorithm == "remote_embedding" && strings.TrimSpace(policy.EmbeddingEndpoint) != ""
}

func (a *AgentRuntime) maybeAttachPersonaSticker(
	ctx context.Context,
	run runRecord,
	message string,
	reply agentReply,
) agentReply {
	if a == nil || a.configStore == nil || len(reply.Attachments) > 0 || strings.TrimSpace(a.mediaDir) == "" {
		return reply
	}
	if stickerCreateVerbRe.MatchString(message) || stickerCollectRe.MatchString(message) {
		return reply
	}
	forced := explicitStickerRequest(message)
	emotion := detectStickerEmotion(message, reply.Text)
	minSemanticOnlyScore := 0.0
	if !forced {
		trimmed := strings.TrimSpace(reply.Text)
		if strings.TrimSpace(reply.SwitchedPersonaID) != "" || strings.HasPrefix(trimmed, "已切换到「") {
			return reply
		}
		if trimmed == "" || strings.Contains(trimmed, "```") || strings.Contains(trimmed, "http://") || strings.Contains(trimmed, "https://") {
			return reply
		}
		for _, errPrefix := range []string{"刚才", "这一步", "没找到", "未配置", "当前机器人"} {
			if strings.HasPrefix(trimmed, errPrefix) {
				return reply
			}
		}
		runes := len([]rune(trimmed))
		if runes < 2 || runes > 120 {
			return reply
		}
		if emotion == "" {
			if !a.stickerSemanticEnabled() {
				return reply
			}
			minSemanticOnlyScore = 0.62
		}
		prob := 0.38
		if strings.EqualFold(strings.TrimSpace(run.ConversationKind), "group") {
			prob = 0.28
		}
		if deterministicStickerRoll(run) >= prob {
			return reply
		}
	}
	cooldownScope := scopedMediaKey(run, run.PersonaID, "_default_sticker")
	if !forced {
		if !a.canUseStickerCooldown(cooldownScope, time.Now().UTC()) {
			return reply
		}
	}

	out, ok := a.attachPickedStickerReplyWithContext(ctx, run, message, emotion, reply, minSemanticOnlyScore)
	if !ok {
		return reply
	}
	if !forced {
		a.recordStickerCooldown(cooldownScope, time.Now().UTC())
	}
	return out
}

func isPureStickerOnlyRequest(message string) bool {
	trimmed := strings.TrimSpace(strings.Trim(message, " \t\r\n。！!.~～"))
	if trimmed == "" || len([]rune(trimmed)) > 18 {
		return false
	}
	if !explicitStickerRequest(trimmed) {
		return false
	}
	if stickerCreateVerbRe.MatchString(trimmed) || stickerCollectRe.MatchString(trimmed) || stickerNonPureCueRe.MatchString(trimmed) {
		return false
	}
	return true
}

func (a *AgentRuntime) tryDirectPersonaStickerReply(
	_ context.Context,
	run runRecord,
	message string,
	allowNonPureFallback bool,
) (agentReply, bool) {
	if a == nil || a.configStore == nil || strings.TrimSpace(a.mediaDir) == "" {
		return agentReply{}, false
	}
	if allowNonPureFallback {
		if !explicitStickerRequest(message) || stickerCreateVerbRe.MatchString(message) || stickerCollectRe.MatchString(message) {
			return agentReply{}, false
		}
	} else {
		if len(run.Attachments) > 0 || !isPureStickerOnlyRequest(message) {
			return agentReply{}, false
		}
	}
	emotion := detectStickerEmotion(message, "")
	return a.attachPickedStickerReply(run, message, emotion, agentReply{})
}

func (a *AgentRuntime) attachPickedStickerReply(
	run runRecord,
	message string,
	emotion string,
	reply agentReply,
) (agentReply, bool) {
	return a.attachPickedStickerReplyWithContext(context.Background(), run, message, emotion, reply, 0)
}

func (a *AgentRuntime) attachPickedStickerReplyWithContext(
	ctx context.Context,
	run runRecord,
	message string,
	emotion string,
	reply agentReply,
	minSemanticOnlyScore float64,
) (agentReply, bool) {
	targetPersonaID := strings.TrimSpace(run.PersonaID)
	if targetPersonaID == "" && a.configStore != nil {
		if cfg, cfgErr := a.configStore.runtimeConfig(); cfgErr == nil && cfg.ActivePersonaID != nil {
			targetPersonaID = strings.TrimSpace(*cfg.ActivePersonaID)
		}
	}
	preferCommon := !isIsolatedSoloPersonaID(targetPersonaID) && stickerCommonMemeRe.MatchString(message) && !strings.Contains(message, "专属")
	scopeKey := scopedMediaKey(run, targetPersonaID, "_default_sticker")
	att, stickerID, ok := a.pickStickerAttachmentSemantic(ctx, targetPersonaID, emotion, scopeKey, message, reply.Text, preferCommon, minSemanticOnlyScore)
	if !ok {
		return agentReply{}, false
	}
	a.recordRecentStickerUse(scopeKey, stickerID, time.Now().UTC())
	a.incrementStickerUsageSafe(stickerID)
	reply.Attachments = append(reply.Attachments, att)
	return reply, true
}

func (a *AgentRuntime) incrementStickerUsageSafe(id string) {
	if a == nil || a.configStore == nil {
		return
	}
	a.configStore.incrementStickerUsage(id)
}

func (a *AgentRuntime) resolveAuthorizedPeerTargetPersona(selfPersonaID, message, fallbackPersonaID string) string {
	trimmedMsg := strings.TrimSpace(message)
	lower := stripAccessoryBrandMentions(strings.ToLower(trimmedMsg))
	var store *coreConfigStore
	if a != nil {
		store = a.configStore
	}
	candidate := ""
	if pid := resolvePrivatePersonaAliasID(trimmedMsg); pid != "" {
		candidate = pid
	}
	if candidate == "" && lower != "" {
		for _, spec := range effectiveCompanionPeerSpecsWithStore(store) {
			for _, kw := range spec.keywords {
				if kw != "" && strings.Contains(lower, kw) {
					candidate = spec.id
					break
				}
			}
			if candidate != "" {
				break
			}
		}
	}
	if candidate != "" {
		selfTrimmed := strings.TrimSpace(selfPersonaID)
		if selfTrimmed == "" || canonicalPeerIDForIsolation(candidate) == canonicalPeerIDForIsolation(selfTrimmed) {
			return candidate
		}
		if store == nil || store.canPersonasInteractAsPeers("default", selfTrimmed, candidate) {
			return candidate
		}
	}
	return strings.TrimSpace(fallbackPersonaID)
}

func targetPersonaForStickerCollect(message, fallbackPersonaID string) string {
	return (&AgentRuntime{}).resolveAuthorizedPeerTargetPersona("", message, firstNonEmpty(strings.TrimSpace(fallbackPersonaID), "*"))
}

func (a *AgentRuntime) tryCollectInboundSticker(ctx context.Context, run runRecord, message string) (agentReply, bool) {
	if a == nil || a.configStore == nil || !run.IsAdmin || !stickerCollectRe.MatchString(message) {
		return agentReply{}, false
	}
	if strings.TrimSpace(a.mediaDir) == "" {
		return agentReply{Text: "媒体目录还没准备好，暂时收不了表情包。"}, true
	}
	var srcAtt *agentAttachment
	for i := range run.Attachments {
		if strings.EqualFold(strings.TrimSpace(run.Attachments[i].Kind), "image") && strings.TrimSpace(run.Attachments[i].LocalPath) != "" {
			src := run.Attachments[i]
			srcAtt = &agentAttachment{
				Kind:      src.Kind,
				LocalPath: src.LocalPath,
				Name:      src.Name,
				MimeType:  src.MimeType,
			}
			break
		}
	}
	if srcAtt == nil {
		return agentReply{Text: "请带上一张图片再让我收进表情包库哦。"}, true
	}
	var rawBytes []byte
	var err error
	cleanBase := filepath.Base(strings.TrimSpace(srcAtt.LocalPath))
	if cleanBase != "" && cleanBase != "." && cleanBase != ".." && strings.HasPrefix(strings.TrimSpace(srcAtt.LocalPath), mediaMountRoot+"/") {
		if root, rErr := os.OpenRoot(a.mediaDir); rErr == nil {
			if f, oErr := root.Open(cleanBase); oErr == nil {
				rawBytes, err = io.ReadAll(io.LimitReader(f, maxStickerBytes+1))
				_ = f.Close()
			} else {
				err = oErr
			}
			_ = root.Close()
		}
	}
	if len(rawBytes) == 0 || err != nil {
		rawBytes, _, err = readNativeMedia(*srcAtt)
	}
	if err != nil || len(rawBytes) == 0 || len(rawBytes) > maxStickerBytes {
		return agentReply{Text: "这张图没读取成功或超过 5MB 上限，换一张轻一点的图吧。"}, true
	}
	ext, mimeType := imageFormat(rawBytes)
	if mimeType != "image/png" && mimeType != "image/jpeg" && mimeType != "image/webp" && mimeType != "image/gif" {
		return agentReply{Text: "目前只支持 PNG、JPEG、WebP 或 GIF 表情包。"}, true
	}
	id, err := randomID("sticker")
	if err != nil {
		return agentReply{Text: "生成表情包编号失败了，稍后再试。"}, true
	}
	storageName := id + ext
	if _, err := a.writeAtomicMediaFile(storageName, rawBytes); err != nil {
		return agentReply{Text: "保存表情包文件失败了：" + err.Error()}, true
	}
	targetPersona := a.resolveAuthorizedPeerTargetPersona(run.PersonaID, message, firstNonEmpty(strings.TrimSpace(run.PersonaID), "*"))
	emotion := detectStickerEmotion(message, "")
	if emotion == "" {
		emotion = "happy"
	}
	rec, err := a.configStore.upsertPersonaSticker(personaStickerRecord{
		ID:          id,
		PersonaID:   targetPersona,
		Emotion:     emotion,
		Label:       truncateRunes(strings.TrimSpace(message), 24),
		Tags:        []string{emotion, targetPersona},
		StorageName: storageName,
		MimeType:    mimeType,
		Source:      "inbound_collect",
		Enabled:     true,
	})
	if err != nil {
		return agentReply{Text: "写入表情包库失败了：" + err.Error()}, true
	}
	return agentReply{Text: fmt.Sprintf("好嘞，已经收进「%s」的表情包库啦（情绪：%s，编号：%s）。", rec.PersonaID, rec.Emotion, rec.ID)}, true
}

func (a *AgentRuntime) handleStickersAPI(w http.ResponseWriter, r *http.Request, path string) error {
	if a == nil || a.configStore == nil {
		return errors.New("configuration store is unavailable")
	}
	if path == "/api/v1/stickers" {
		switch r.Method {
		case http.MethodGet:
			items, err := a.configStore.listPersonaStickers(r.URL.Query().Get("personaId"), r.URL.Query().Get("emotion"))
			if err != nil {
				return err
			}
			mgmtWriteData(w, http.StatusOK, map[string]any{"items": items, "count": len(items)})
			return nil
		case http.MethodPost:
			var payload struct {
				ID          string   `json:"id"`
				PersonaID   string   `json:"personaId"`
				Emotion     string   `json:"emotion"`
				Label       string   `json:"label"`
				Tags        []string `json:"tags"`
				StorageName string   `json:"storageName"`
				DataURI     string   `json:"dataUri"`
				Source      string   `json:"source"`
			}
			if _, err := decodeCoreObject(r, coreFieldSet("id", "personaId", "emotion", "label", "tags", "storageName", "dataUri", "source"), "sticker", &payload); err != nil {
				return err
			}
			if strings.TrimSpace(a.mediaDir) == "" {
				return coreInvalid("media directory is not configured")
			}
			rawID := strings.TrimSpace(payload.ID)
			if rawID != "" && !stickerSafeIDPattern.MatchString(rawID) {
				return coreInvalid("invalid sticker id format")
			}
			rawStorageName := strings.TrimSpace(payload.StorageName)
			storageName := ""
			mimeType := "image/png"
			if strings.TrimSpace(payload.DataURI) != "" {
				header, encoded, ok := strings.Cut(strings.TrimSpace(payload.DataURI), ",")
				if !ok || !strings.HasPrefix(header, "data:image/") || !strings.HasSuffix(header, ";base64") {
					return coreInvalid("dataUri must be base64 encoded PNG/JPEG/WebP/GIF")
				}
				if len(encoded) > base64.StdEncoding.EncodedLen(maxStickerBytes) {
					return coreInvalid("sticker exceeds 5MB limit")
				}
				data, err := base64.StdEncoding.Strict().DecodeString(encoded)
				if err != nil || len(data) == 0 || len(data) > maxStickerBytes {
					return coreInvalid("invalid sticker image payload")
				}
				ext, detectedMime := imageFormat(data)
				if detectedMime != "image/png" && detectedMime != "image/jpeg" && detectedMime != "image/webp" && detectedMime != "image/gif" {
					return coreInvalid("unsupported sticker image format")
				}
				mimeType = detectedMime
				baseID := rawID
				if baseID == "" {
					baseID, err = randomID("sticker")
					if err != nil {
						return err
					}
				}
				diskBase := baseID
				storageName = diskBase + ext
				if _, err := a.writeAtomicMediaFile(storageName, data); err != nil {
					return err
				}
			} else {
				if rawStorageName == "" {
					return coreInvalid("storageName or dataUri is required")
				}
				if strings.ContainsAny(rawStorageName, `/\`) || strings.Contains(rawStorageName, "..") || !stickerFilePattern.MatchString(rawStorageName) {
					return coreInvalid("invalid sticker storageName")
				}
				storageName = rawStorageName
				root, rootErr := os.OpenRoot(a.mediaDir)
				if rootErr != nil {
					return coreInvalid("sticker media directory unavailable")
				}
				info, statErr := root.Stat(storageName)
				_ = root.Close()
				if statErr != nil || !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > maxStickerBytes {
					return coreInvalid("referenced sticker file is missing or invalid in media directory")
				}
				switch strings.ToLower(filepath.Ext(storageName)) {
				case ".jpg", ".jpeg":
					mimeType = "image/jpeg"
				case ".webp":
					mimeType = "image/webp"
				case ".gif":
					mimeType = "image/gif"
				}
			}
			rec, err := a.configStore.upsertPersonaSticker(personaStickerRecord{
				ID:          rawID,
				PersonaID:   payload.PersonaID,
				Emotion:     payload.Emotion,
				Label:       payload.Label,
				Tags:        payload.Tags,
				StorageName: storageName,
				MimeType:    mimeType,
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

	id, err := mgmtPathID(path, "/api/v1/stickers/")
	if err != nil {
		return err
	}
	if r.Method != http.MethodDelete {
		return mgmtMethodNotAllowed()
	}
	if err := ensureCompanionSchema(a.configStore.db); err != nil {
		return err
	}
	var storageName string
	err = a.configStore.db.QueryRow(`SELECT storage_name FROM persona_stickers WHERE id = ?`, id).Scan(&storageName)
	if errors.Is(err, sql.ErrNoRows) {
		return mgmtNotFound("sticker")
	}
	if err != nil {
		return err
	}
	if _, err := a.configStore.db.Exec(`DELETE FROM persona_stickers WHERE id = ?`, id); err != nil {
		return err
	}
	cleanName := strings.TrimSpace(storageName)
	if (strings.HasPrefix(cleanName, "sticker_") || strings.HasPrefix(cleanName, "stk-")) && stickerFilePattern.MatchString(cleanName) && strings.TrimSpace(a.mediaDir) != "" {
		if root, rootErr := os.OpenRoot(a.mediaDir); rootErr == nil {
			_ = root.Remove(cleanName)
			_ = root.Close()
		}
		invalidateStickerResizeCache(cleanName)
	}
	mgmtWriteData(w, http.StatusOK, map[string]any{"deleted": true, "id": id})
	return nil
}

func configuredStickerMaxDim() int {
	raw := strings.TrimSpace(os.Getenv("ERDAI_STICKER_MAX_DIM"))
	if raw == "" {
		return defaultStickerMaxDim
	}
	parsed, err := strconv.Atoi(raw)
	if err != nil || parsed < minStickerMaxDim || parsed > maxStickerMaxDim {
		return defaultStickerMaxDim
	}
	return parsed
}

func isStickerAttachment(att agentAttachment, fileName string) bool {
	if strings.ToLower(strings.TrimSpace(att.Kind)) != "image" {
		return false
	}
	if att.IsSticker {
		return true
	}
	base := strings.ToLower(filepath.Base(firstNonEmpty(fileName, att.Name, att.LocalPath)))
	return strings.HasPrefix(base, "sticker_") || strings.HasPrefix(base, "stk-")
}

func resizeAreaNRGBA(src image.Image, dstW, dstH int) *image.NRGBA {
	sb := src.Bounds()
	srcW := sb.Dx()
	srcH := sb.Dy()
	dst := image.NewNRGBA(image.Rect(0, 0, dstW, dstH))
	if srcW <= 0 || srcH <= 0 || dstW <= 0 || dstH <= 0 {
		return dst
	}
	nrgba, ok := src.(*image.NRGBA)
	if !ok {
		converted := image.NewNRGBA(image.Rect(0, 0, srcW, srcH))
		draw.Draw(converted, converted.Bounds(), src, sb.Min, draw.Src)
		nrgba = converted
		sb = nrgba.Bounds()
	}
	srcPix := nrgba.Pix
	srcStride := nrgba.Stride
	dstPix := dst.Pix
	dstStride := dst.Stride
	baseX := sb.Min.X - nrgba.Rect.Min.X
	baseY := sb.Min.Y - nrgba.Rect.Min.Y

	for dy := range dstH {
		sy0 := dy * srcH / dstH
		sy1 := (dy + 1) * srcH / dstH
		if sy1 <= sy0 {
			sy1 = min(srcH, sy0+1)
		}
		dstRow := dy * dstStride
		for dx := range dstW {
			sx0 := dx * srcW / dstW
			sx1 := (dx + 1) * srcW / dstW
			if sx1 <= sx0 {
				sx1 = min(srcW, sx0+1)
			}
			var sumR, sumG, sumB, sumA, count uint64
			for sy := sy0; sy < sy1; sy++ {
				rowOff := (baseY + sy) * srcStride
				for sx := sx0; sx < sx1; sx++ {
					off := rowOff + (baseX+sx)*4
					a := uint64(srcPix[off+3])
					sumR += uint64(srcPix[off]) * a
					sumG += uint64(srcPix[off+1]) * a
					sumB += uint64(srcPix[off+2]) * a
					sumA += a
					count++
				}
			}
			do := dstRow + dx*4
			if count == 0 || sumA == 0 {
				dstPix[do], dstPix[do+1], dstPix[do+2], dstPix[do+3] = 0, 0, 0, 0
				continue
			}
			avgA := uint8(min(255, (sumA+count/2)/count))
			dstPix[do] = uint8(min(255, (sumR+sumA/2)/sumA))
			dstPix[do+1] = uint8(min(255, (sumG+sumA/2)/sumA))
			dstPix[do+2] = uint8(min(255, (sumB+sumA/2)/sumA))
			dstPix[do+3] = avgA
		}
	}
	return dst
}

func isGIFImageBytes(data []byte, mimeType string) bool {
	if strings.EqualFold(strings.TrimSpace(mimeType), "image/gif") {
		return true
	}
	if len(data) >= 6 {
		hdr := string(data[:6])
		return hdr == "GIF87a" || hdr == "GIF89a"
	}
	return false
}

func normalizeStickerImageBytes(data []byte, mimeType string, maxDim int) ([]byte, bool) {
	if len(data) == 0 || isGIFImageBytes(data, mimeType) {
		return data, false
	}
	if maxDim <= 0 {
		maxDim = defaultStickerMaxDim
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return data, false
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > maxBoundedImagePixels {
		return data, false
	}
	if cfg.Width <= maxDim && cfg.Height <= maxDim {
		return data, false
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return data, false
	}
	bounds := src.Bounds()
	srcW := bounds.Dx()
	srcH := bounds.Dy()
	if srcW <= 0 || srcH <= 0 || (srcW <= maxDim && srcH <= maxDim) {
		return data, false
	}
	dstW, dstH := fitDimensions(srcW, srcH, maxDim)
	dst := resizeAreaNRGBA(src, dstW, dstH)
	var out bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.DefaultCompression}
	if err := enc.Encode(&out, dst); err != nil {
		return data, false
	}
	encoded := out.Bytes()
	if len(encoded) == 0 {
		return data, false
	}
	return encoded, true
}

func prepareOutboundStickerImage(att agentAttachment, fileName string, data []byte) ([]byte, bool) {
	if !isStickerAttachment(att, fileName) {
		return data, false
	}
	maxDim := configuredStickerMaxDim()
	cacheKey := fmt.Sprintf("%s|%d|%d", firstNonEmpty(att.LocalPath, fileName, att.Name), len(data), maxDim)
	if cached, ok := stickerResizeCacheGet(cacheKey); ok {
		return cached, true
	}
	resized, changed := normalizeStickerImageBytes(data, att.MimeType, maxDim)
	if !changed {
		return data, false
	}
	stickerResizeCachePut(cacheKey, resized)
	return resized, true
}
