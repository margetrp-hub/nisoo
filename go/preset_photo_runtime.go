// Nisoo Core — Author: ohlao

package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	maxPresetPhotoBytes            = 16 * 1024 * 1024
	defaultPresetPhotoRecentSpan   = 30 * time.Minute
	maxAutoCuratedPhotosPerPersona = 10
	maxAutoCuratedVideosPerPersona = 5
	manualCollectSessionLookback   = 30 * time.Minute
)

type personaPresetPhotoRecord struct {
	ID          string   `json:"id"`
	PersonaID   string   `json:"personaId"`
	Title       string   `json:"title"`
	Scene       string   `json:"scene"`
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
	presetPhotoSafeIDPattern    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,79}$`)
	presetPhotoFilePattern      = regexp.MustCompile(`(?i)^[A-Za-z0-9][A-Za-z0-9_.-]{0,95}\.(?:png|jpe?g|webp)$`)
	presetPhotoChibiCueRe       = regexp.MustCompile(`(?i)(?:q版|chibi|动漫版|二次元(?:照|照片|图|立绘|形象)?|卡通版)`)
	presetPhotoArtCueRe         = regexp.MustCompile(`(?i)(?:艺术照|写真|大片|精修|美照|存货照|代表照|壁纸|海报|定妆照|氛围照|cosplay照?|cos照|\bcos\b|角色照|角色扮演|原皮|皮肤照|招牌造型|q版(?:照|照片|图|立绘|形象)?|chibi|动漫版|二次元(?:照|照片|图|立绘|形象))`)
	presetPhotoSelfieRe         = regexp.MustCompile(`(?i)自拍`)
	presetPhotoScenePhotoCueRe  = regexp.MustCompile(`(?i)(?:照片|近照|看看你|图)`)
	presetPhotoVideoCueRe       = regexp.MustCompile(`(?i)(?:视频|短片|成片|video|clip)`)
	presetPhotoBlockCueRe       = regexp.MustCompile(`(?i)(?:怎么拍|如何拍|教程|怎么生成|怎么画|不要|别发|别给|不用|别拍|不要发|不要拍|为什么|什么风格|哪里)`)
	presetPhotoForceLiveShootRe = regexp.MustCompile(`(?i)(?:合照|团照|合影|全员|全家福|姐妹照|抓拍|偷拍|穿.{1,10}(?:衣|裙|装|服|袜)|换.{1,8}(?:衣|裙|装|造型)|画一张|生成一张|制作一张|现拍|刚拍|重新拍|再来一张不一样的|比耶|wink|手里拿|端着)`)
	presetPhotoCustomSceneRe    = regexp.MustCompile(`(?i)(?:在.{1,10}(?:拍|站|坐|躺)|去.{1,8}拍)`)
	presetPhotoCollectRe        = regexp.MustCompile(`(?i)(?:存|收|收藏|加入|收进|保留|留作).{0,8}(?:艺术照|写真|大片|美照|存货照|照库|照片库)`)
	presetVideoCollectRe        = regexp.MustCompile(`(?i)(?:存|收|收藏|加入|收进|保留|留作).{0,8}(?:常用视频|视频库|短视频|大片视频|视频)`)
	presetSceneTagKeywords      = []string{"咖啡", "夜景", "书房", "海边", "天台", "影棚", "露台", "窗边", "街拍", "穹顶", "雨夜", "居家", "校园", "樱花", "雪景", "酒廊", "美术馆", "烘焙", "早安", "晚安"}
)

func presetPhotoMimeFromExt(ext string) string {
	switch strings.ToLower(strings.TrimSpace(ext)) {
	case ".png":
		return "image/png"
	case ".webp":
		return "image/webp"
	default:
		return "image/jpeg"
	}
}

func validatePresetPhotoStorageName(raw string) (string, error) {
	clean := strings.TrimSpace(raw)
	if clean == "" || strings.ContainsAny(clean, `/\`) || strings.Contains(clean, "..") || !presetPhotoFilePattern.MatchString(clean) {
		return "", coreInvalid("invalid preset photo storageName")
	}
	lower := strings.ToLower(clean)
	if strings.HasPrefix(lower, "sticker_") || strings.HasPrefix(lower, "stk-") {
		return "", coreInvalid("preset photo filename cannot use sticker prefix")
	}
	return clean, nil
}

func verifyPresetPhotoFileInRoot(root *os.Root, storageName string) (string, string, bool) {
	if root == nil {
		return "", "", false
	}
	cleanName, err := validatePresetPhotoStorageName(storageName)
	if err != nil {
		return "", "", false
	}
	info, err := root.Stat(cleanName)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxPresetPhotoBytes {
		return "", "", false
	}
	return cleanName, presetPhotoMimeFromExt(filepath.Ext(cleanName)), true
}

func (a *AgentRuntime) verifyPresetPhotoFile(storageName string) (string, string, bool) {
	if a == nil || strings.TrimSpace(a.mediaDir) == "" {
		return "", "", false
	}
	root, err := os.OpenRoot(a.mediaDir)
	if err != nil {
		return "", "", false
	}
	defer root.Close()
	return verifyPresetPhotoFileInRoot(root, storageName)
}

func (s *coreConfigStore) listPersonaPresetPhotos(personaID string) ([]personaPresetPhotoRecord, error) {
	return s.listPersonaPresetPhotosFilter(personaID, false)
}

func (s *coreConfigStore) listEnabledPersonaPresetPhotos(personaID string) ([]personaPresetPhotoRecord, error) {
	return s.listPersonaPresetPhotosFilter(personaID, true)
}

func (s *coreConfigStore) listPersonaPresetPhotosFilter(personaID string, enabledOnly bool) ([]personaPresetPhotoRecord, error) {
	if s == nil || s.db == nil {
		return []personaPresetPhotoRecord{}, nil
	}
	if err := ensureCompanionSchema(s.db); err != nil {
		return nil, err
	}
	query := `SELECT id, persona_id, title, scene, triggers_json, tags_json, storage_name, mime_type, caption, source, usage_count, enabled, created_at
		FROM persona_preset_photos WHERE 1=1`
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
	out := []personaPresetPhotoRecord{}
	for rows.Next() {
		var rec personaPresetPhotoRecord
		var triggersRaw, tagsRaw string
		var enabledInt int
		if rows.Scan(
			&rec.ID, &rec.PersonaID, &rec.Title, &rec.Scene, &triggersRaw, &tagsRaw,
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

func (s *coreConfigStore) upsertPersonaPresetPhoto(rec personaPresetPhotoRecord) (personaPresetPhotoRecord, error) {
	if s == nil || s.db == nil {
		return personaPresetPhotoRecord{}, errors.New("configuration store is unavailable")
	}
	if err := ensureCompanionSchema(s.db); err != nil {
		return personaPresetPhotoRecord{}, err
	}
	id := strings.TrimSpace(rec.ID)
	if id == "" {
		var err error
		id, err = randomID("artphoto")
		if err != nil {
			return personaPresetPhotoRecord{}, err
		}
	} else if !presetPhotoSafeIDPattern.MatchString(id) {
		return personaPresetPhotoRecord{}, coreInvalid("invalid preset photo id format")
	}
	pid := strings.TrimSpace(rec.PersonaID)
	if pid == "" {
		pid = "*"
	}
	storageName, err := validatePresetPhotoStorageName(rec.StorageName)
	if err != nil {
		return personaPresetPhotoRecord{}, err
	}
	mimeType := strings.TrimSpace(rec.MimeType)
	if mimeType == "" {
		mimeType = presetPhotoMimeFromExt(filepath.Ext(storageName))
	}
	scene := strings.TrimSpace(rec.Scene)
	if scene == "" {
		scene = "portrait"
	}
	source := strings.TrimSpace(rec.Source)
	if source == "" {
		source = "curated"
	}
	now := firstNonEmpty(strings.TrimSpace(rec.CreatedAt), companionNowISO())
	triggersJSON, _ := json.Marshal(rec.Triggers)
	if len(rec.Triggers) == 0 {
		triggersJSON = []byte("[]")
	}
	tagsJSON, _ := json.Marshal(rec.Tags)
	if len(rec.Tags) == 0 {
		tagsJSON = []byte("[]")
	}
	enabled := 1
	if !rec.Enabled && rec.ID != "" && rec.CreatedAt != "" {
		enabled = 0
	}
	_, err = s.db.Exec(`
		INSERT INTO persona_preset_photos (
			id, persona_id, title, scene, triggers_json, tags_json, storage_name, mime_type, caption, source, usage_count, enabled, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			persona_id = excluded.persona_id,
			title = excluded.title,
			scene = excluded.scene,
			triggers_json = excluded.triggers_json,
			tags_json = excluded.tags_json,
			storage_name = excluded.storage_name,
			mime_type = excluded.mime_type,
			caption = excluded.caption,
			source = excluded.source,
			enabled = excluded.enabled
	`, id, pid, strings.TrimSpace(rec.Title), scene, string(triggersJSON), string(tagsJSON), storageName, mimeType, strings.TrimSpace(rec.Caption), source, rec.UsageCount, enabled, now)
	if err != nil {
		return personaPresetPhotoRecord{}, err
	}
	rec.ID = id
	rec.PersonaID = pid
	rec.Scene = scene
	rec.StorageName = storageName
	rec.ContentURL = companionMediaContentURL(storageName)
	rec.MimeType = mimeType
	rec.Source = source
	rec.Enabled = enabled == 1
	rec.CreatedAt = now
	return rec, nil
}

func (s *coreConfigStore) incrementPresetPhotoUsage(id string) {
	if s == nil || s.db == nil || strings.TrimSpace(id) == "" {
		return
	}
	_, _ = s.db.Exec(`UPDATE persona_preset_photos SET usage_count = usage_count + 1 WHERE id = ?`, strings.TrimSpace(id))
}

func (a *AgentRuntime) recordRecentPresetPhotoUse(conversationRef, photoID string, now time.Time) {
	if a == nil || strings.TrimSpace(photoID) == "" {
		return
	}
	key := firstNonEmpty(strings.TrimSpace(conversationRef), "_default_preset_photo")
	cutoff := now.Add(-defaultPresetPhotoRecentSpan)
	a.stickerMu.Lock()
	defer a.stickerMu.Unlock()
	if a.presetPhotoRecent == nil {
		a.presetPhotoRecent = map[string][]recentStickerUse{}
	}
	kept := make([]recentStickerUse, 0, 8)
	for _, item := range a.presetPhotoRecent[key] {
		if !item.At.Before(cutoff) && item.ID != photoID {
			kept = append(kept, item)
		}
	}
	kept = append(kept, recentStickerUse{ID: photoID, At: now})
	if len(kept) > 16 {
		kept = kept[len(kept)-16:]
	}
	a.presetPhotoRecent[key] = kept
}

func (a *AgentRuntime) recentlyUsedPresetPhotoSet(conversationRef string, now time.Time) map[string]bool {
	out := map[string]bool{}
	if a == nil {
		return out
	}
	key := firstNonEmpty(strings.TrimSpace(conversationRef), "_default_preset_photo")
	cutoff := now.Add(-defaultPresetPhotoRecentSpan)
	a.stickerMu.Lock()
	defer a.stickerMu.Unlock()
	for _, item := range a.presetPhotoRecent[key] {
		if !item.At.Before(cutoff) {
			out[item.ID] = true
		}
	}
	return out
}

func (a *AgentRuntime) tryServePresetPhoto(
	ctx context.Context,
	run runRecord,
	message string,
	_ bool,
) (agentReply, bool) {
	if a == nil || a.configStore == nil || strings.TrimSpace(a.mediaDir) == "" || len(run.Attachments) > 0 {
		return agentReply{}, false
	}
	trimmed := strings.TrimSpace(stripMobileHistoryPrefix(message))
	if trimmed == "" || presetPhotoVideoCueRe.MatchString(trimmed) || presetPhotoBlockCueRe.MatchString(trimmed) || presetPhotoForceLiveShootRe.MatchString(trimmed) || presetPhotoCollectRe.MatchString(trimmed) {
		return agentReply{}, false
	}
	explicitArt := presetPhotoArtCueRe.MatchString(trimmed)
	// Explicit "自拍" always falls through to live grok_generate_image unless accompanied by art-photo keywords.
	if !explicitArt && presetPhotoSelfieRe.MatchString(trimmed) {
		return agentReply{}, false
	}
	routeRes, routeOK := patchRouteForContextOrRun(ctx, run.ID)
	semanticVisualPreset := routeOK && isPatchRouteVisualMedia(routeRes) && !presetPhotoSelfieRe.MatchString(trimmed) && !presetPhotoCustomSceneRe.MatchString(trimmed)
	scenePhotoRequest := !explicitArt &&
		len([]rune(trimmed)) <= 24 &&
		presetPhotoScenePhotoCueRe.MatchString(trimmed) &&
		!presetPhotoCustomSceneRe.MatchString(trimmed)
	if !explicitArt && !scenePhotoRequest && !semanticVisualPreset {
		return agentReply{}, false
	}

	targetPersona := a.resolveAuthorizedPeerTargetPersona(run.PersonaID, trimmed, run.PersonaID)
	if targetPersona == "" {
		if cfg, err := a.configStore.runtimeConfig(); err == nil && cfg.ActivePersonaID != nil {
			targetPersona = strings.TrimSpace(*cfg.ActivePersonaID)
		}
	}
	if targetPersona == "" {
		return agentReply{}, false
	}

	items, err := a.configStore.listEnabledPersonaPresetPhotos(targetPersona)
	if err != nil || len(items) == 0 {
		return agentReply{}, false
	}

	lowerMsg := strings.ToLower(trimmed)
	wantsChibi := presetPhotoChibiCueRe.MatchString(trimmed)
	now := time.Now().UTC()
	recentScopeKey := scopedMediaKey(run, targetPersona, "_default_preset_photo")
	recentUsed := a.recentlyUsedPresetPhotoSet(recentScopeKey, now)

	semInputs := make([]semanticCatalogScoreInput, 0, len(items))
	for _, item := range items {
		if !item.Enabled {
			continue
		}
		semText := strings.TrimSpace(item.Title + " " + item.Scene + " " + strings.Join(item.Tags, " ") + " " + strings.Join(item.Triggers, " "))
		if semText != "" {
			semInputs = append(semInputs, semanticCatalogScoreInput{ID: item.ID, Text: semText})
		}
	}
	semanticScores, semOK := a.scoreCatalogItemsWithEmbeddings(ctx, "preset_photo", trimmed, semInputs)

	type candidateMatch struct {
		rec        personaPresetPhotoRecord
		fileName   string
		mimeType   string
		score      int
		matchedCue bool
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
		isChibiItem := strings.HasPrefix(strings.ToLower(item.StorageName), "chibiphoto_") || strings.EqualFold(strings.TrimSpace(item.Scene), "chibi")
		if wantsChibi != isChibiItem {
			continue
		}
		// Never serve a cross-persona "*" asset unless explicit shared photo exists; prefer exact persona match.
		if !strings.EqualFold(item.PersonaID, targetPersona) && item.PersonaID != "*" {
			continue
		}
		cleanName, mimeType, ok := verifyPresetPhotoFileInRoot(mediaRoot, item.StorageName)
		if !ok {
			continue
		}
		score := 0
		matchedCue := false
		if strings.EqualFold(item.PersonaID, targetPersona) {
			score += 50
		}
		if !strings.EqualFold(item.Source, "auto_curated") {
			score += 15
		}
		for _, trig := range item.Triggers {
			t := strings.ToLower(strings.TrimSpace(trig))
			if t != "" && strings.Contains(lowerMsg, t) {
				score += 100 + len([]rune(t))
				matchedCue = true
			}
		}
		for _, tag := range item.Tags {
			t := strings.ToLower(strings.TrimSpace(tag))
			if t != "" && strings.Contains(lowerMsg, t) {
				score += 40
				matchedCue = true
			}
		}
		if sc := strings.ToLower(strings.TrimSpace(item.Scene)); sc != "" && strings.Contains(lowerMsg, sc) {
			score += 45
			matchedCue = true
		}
		if title := strings.ToLower(strings.TrimSpace(item.Title)); title != "" && strings.Contains(lowerMsg, title) {
			score += 60
			matchedCue = true
		}
		if semOK {
			if sim, ok := semanticScores[item.ID]; ok {
				if sim >= 0.45 {
					score += int((sim - 0.45) * 180)
				}
				minSemCue := 0.72
				if semanticVisualPreset && !explicitArt && !scenePhotoRequest {
					minSemCue = 0.76
				}
				if sim >= minSemCue {
					matchedCue = true
				}
			}
		}
		if recentUsed[item.ID] {
			score -= 150
		}
		score -= min(item.UsageCount, 20)
		if (scenePhotoRequest || (semanticVisualPreset && !explicitArt)) && !matchedCue {
			continue
		}
		if best == nil || score > best.score {
			best = &candidateMatch{
				rec:        item,
				fileName:   cleanName,
				mimeType:   mimeType,
				score:      score,
				matchedCue: matchedCue,
			}
		}
	}
	if best == nil {
		return agentReply{}, false
	}

	a.recordRecentPresetPhotoUse(recentScopeKey, best.rec.ID, now)
	a.configStore.incrementPresetPhotoUsage(best.rec.ID)

	replyText := strings.TrimSpace(best.rec.Caption)
	captionScope := fixedReplyScopeKey(run, "preset-photo-caption")
	recentCaptions := a.recentCooldownFixedReplies(captionScope, now)
	captionRepeated := false
	for _, prev := range recentCaptions {
		if prev == replyText {
			captionRepeated = true
			break
		}
	}
	if replyText == "" || captionRepeated {
		replyText = a.personaPresetPhotoAliveCaption(ctx, run, best.rec, now)
	} else {
		a.recordFixedReplyUsed(captionScope, replyText, now)
	}
	isCosAsset := presetPhotoArtCueRe.MatchString(strings.ToLower(best.rec.Title + " " + best.rec.Scene + " " + strings.Join(best.rec.Tags, " ")))
	a.recordRecentPhotoAnchor(run, recentPhotoAnchor{
		PersonaID:   targetPersona,
		StorageName: best.fileName,
		Scene:       firstNonEmpty(best.rec.Scene, best.rec.Title),
		Outfit:      "",
		Caption:     replyText,
		IsCos:       isCosAsset,
		SentAt:      now,
	})
	return agentReply{
		Text: replyText,
		Attachments: []agentAttachment{{
			Kind:      "image",
			LocalPath: mediaMountRoot + "/" + best.fileName,
			Name:      best.fileName,
			MimeType:  best.mimeType,
			IsSticker: false,
		}},
	}, true
}

func (a *AgentRuntime) personaPresetPhotoAliveCaption(ctx context.Context, run runRecord, rec personaPresetPhotoRecord, now time.Time) string {
	pid := canonicalCardPersonaID(firstNonEmpty(rec.PersonaID, run.PersonaID))
	tag := firstNonEmpty(rec.Scene, rec.Title, "那张")
	var options []string
	switch pid {
	case "aqi":
		options = []string{
			"从相册里挑了张顺眼的发你，看了就记账上。",
			"也就留了这几张光线还过得去的，收好了别乱丢。",
			"刚翻出来的旧底片，省得你老惦记，看一眼吧。",
			"挑了张没那么敷衍的成片给你，满意没？",
		}
	case "doubao", "doubao-ai":
		options = []string{
			"翻相册捞出张笑得超甜的存货发你，快夸夸豆包！",
			"嘿嘿这张之前拍完自己都觉得元气满满，分享给你啦～",
			"刚从相册角落翻到这张红发夹特写，状态是不是超棒！",
			"存货挑了一张最活泼的丢给你，接稳哦～",
		}
	case "glm":
		options = []string{
			"从本地图库检索了一张构图和光比最均衡的样本发你。",
			"挑了张实验间隙拍的成片，焦段和清晰度都在线，拿去看吧。",
			"翻出来一张状态不错的底片，先发这张给你验收。",
		}
	case "qwen":
		options = []string{
			"从画匣中挑了一张光影温润的旧照与君共赏～",
			"恰翻出这张神态清雅的留影，好图当与知音分享。",
			"寻了一张成色颇佳的小像发来，不知可合心意？",
		}
	case "grok":
		options = []string{
			"随手翻了张最带劲的压箱底发你，少说废话自己看。",
			"相册里捞出这张够飒的成片，收好别弄丢了。",
			"就这张光线和眼神最对味，拿去镇相册吧。",
		}
	case "cmei":
		options = []string{
			"翻了张压箱底的出来，拿去看。",
			"算你眼光还行，挑张状态最好的发你。",
			"也就留了这几张像样的，收好别外传。",
			"找出来一张成色不错的，先看这一张吧。",
			"之前调过光的一版底片，自己过目。",
		}
	case "gmei":
		options = []string{
			"诺，翻一张之前存着状态绝佳的给你赏脸~",
			"姐相册里压箱底挑的，这气场稳吧？",
			"刚翻出来的成片，省得你老惦记，存好吧~",
			"挑张构图最满意的发你，可别到处瞎传。",
			"赏你的，就喜欢看你们拿着照片慢慢夸~",
		}
	case "dafeiyu":
		options = []string{
			"翻相册摸出一张好看的，趁热收着嗷~",
			"找到一张本鱼难得没晕碳时拍的，夸我！",
			"嘿嘿存货拿一张给你看看，蓝鲸鱼还在位~",
			"从角落里扒拉出这张成片，是不是蛮水灵？",
			"交一张状态最好的旧图先看着，别嫌少哈~",
		}
	case "hajimi":
		options = []string{
			"翻出本小姐超得意的一张精修！快夸快夸~",
			"哼哼这可是压箱底的宝藏存货，便宜你咯！",
			"挑好啦~ 这张星月发光角度最绝，收好不许删！",
			"本猫娘翻相册挑了好几秒的，必须夸好看哦~",
			"叮咚~ 给你瞅一张之前拍完舍不得删的美照！",
		}
	case "kmei":
		options = []string{
			"翻相册找到一张光线好温柔的存货，悄悄发给你看呀～",
			"挑了一张状态超乖的底片给你，希望看了心情能变亮一点～",
			"之前留着没发的小私藏，现在发给你收好咯！",
		}
	case "su-wan":
		options = []string{
			"趁打烊前翻出一张暖灯下拍的旧照，发你解解闷。",
			"相册里压了阵子的一张成片，晚姐看着挺顺眼，发你瞧瞧。",
		}
	case "xia-xingye":
		options = []string{
			"翻相册抓出张颜值拉满的存货！快夸学妹这波上不上镜！",
			"压箱底的高光自拍发你了，收好了别只顾着看忘了打排位！",
		}
	case "lin-zhixia":
		options = []string{
			"翻相册挑了一张那天阳光很好的照片发给你，希望你看到会开心～",
			"留着一直没发的一张日常小照，分享给你啦。",
		}
	case "shen-qinghan":
		options = []string{
			"旧日留影尚存一二，挑此清雅之帧予你一观。",
			"偶得一张气韵尚可的旧照，拿去收着便是。",
		}
	case "chen-jianan":
		options = []string{
			"翻出来一张之前收队后拍的成片，够不够飒，自己看。",
			"南姐相册存货不多，这张算顺眼的，发你收着。",
		}
	case "bai-luowei":
		options = []string{
			"勉强从私人相册里挑了张最好看的赏你，存好不许外传哦。",
			"就这一张光线衬得起本小姐，慢慢看吧。",
		}
	case "taotaonai":
		options = []string{
			"哔哔——掉落一张本奈奈压箱底SSR美照！快接住！",
			"从相册宝库挖出这张超绝精修，连年糕看了都点头～",
		}
	case "zero-cyber":
		options = []string{
			"图库里抽了张画质干净的旧片丢给你，自己收着。",
			"就这张光线不刺眼，拿去看吧。",
		}
	case "gu-yan":
		options = []string{
			"从相册里挑了一张构图最得体的旧照发你，供查阅。",
			"之前留档的一张成片，状态尚可，发给你看看。",
		}
	case "lu-yao":
		options = []string{
			"随手从相册里扒拉出一张排练后拍的，挺松弛的，发你瞅瞅。",
			"翻到张之前胶片拍的旧图，看着还行，丢给你啦。",
		}
	case "xiaoman":
		options = []string{
			"翻相册挑了张状态超好的发你，收好哦～",
			"把之前留着没发的那张成片发你啦，看看顺不顺眼！",
		}
	case "luna-lab":
		options = []string{
			"已从档案库提取一张高精度留影发你，查收。",
			"挑了一张观感最利落的底片给你，拿去收着。",
		}
	default:
		options = []string{
			"翻相册挑了张状态最好的发你，收好~",
			"找了张压箱底最顺眼的给你，看看还喜不喜欢~",
			"刚从相册角落捞出这一张，还不错吧！",
			"把之前留着没发的那张成片丢给你，接稳哦~",
			"先看这张存货啦，这会儿刚好翻到状态超好的一版~",
		}
	}
	if tag != "" && !strings.EqualFold(tag, "默认") {
		options = append(options, "翻到一张"+tag+"时留下的底片，发给你瞧瞧~")
	}
	scopeKey := fixedReplyScopeKey(run, "preset-photo-caption")
	recent := a.recentCooldownFixedReplies(scopeKey, now)
	usedSet := map[string]bool{}
	for _, r := range recent {
		usedSet[r] = true
	}
	for _, cand := range options {
		if !usedSet[cand] {
			a.recordFixedReplyUsed(scopeKey, cand, now)
			return cand
		}
	}
	chosen := options[0]
	a.recordFixedReplyUsed(scopeKey, chosen, now)
	return chosen
}

func (a *AgentRuntime) handlePresetPhotosAPI(w http.ResponseWriter, r *http.Request, path string) error {
	if a == nil || a.configStore == nil {
		return errors.New("configuration store is unavailable")
	}
	if path == "/api/v1/preset-photos" {
		switch r.Method {
		case http.MethodGet:
			items, err := a.configStore.listPersonaPresetPhotos(r.URL.Query().Get("personaId"))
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
				r.Body = http.MaxBytesReader(w, r.Body, maxPresetPhotoBytes+1024*1024)
				if err := r.ParseMultipartForm(8 * 1024 * 1024); err != nil {
					return coreInvalid("failed to parse preset photo upload: " + err.Error())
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
				if ext != ".png" && ext != ".jpg" && ext != ".jpeg" && ext != ".webp" {
					return coreInvalid("only .png, .jpg, .jpeg, or .webp files are supported")
				}
				rawBytes, err := io.ReadAll(io.LimitReader(file, maxPresetPhotoBytes+1))
				if err != nil || len(rawBytes) == 0 || len(rawBytes) > maxPresetPhotoBytes {
					return coreInvalid("preset photo file is empty or exceeds 16MB limit")
				}
				rawID := strings.TrimSpace(r.FormValue("id"))
				baseID := rawID
				if baseID == "" {
					baseID, err = randomID("artphoto")
					if err != nil {
						return err
					}
				} else if !presetPhotoSafeIDPattern.MatchString(baseID) {
					return coreInvalid("invalid preset photo id format")
				}
				storageName := baseID + ext
				if _, err := a.writeAtomicMediaFile(storageName, rawBytes); err != nil {
					return err
				}
				rec, err := a.configStore.upsertPersonaPresetPhoto(personaPresetPhotoRecord{
					ID:          baseID,
					PersonaID:   r.FormValue("personaId"),
					Title:       firstNonEmpty(strings.TrimSpace(r.FormValue("title")), strings.TrimSuffix(filepath.Base(header.Filename), ext)),
					Scene:       r.FormValue("scene"),
					Triggers:    splitCommaOrLineTokens(r.FormValue("triggers")),
					Tags:        splitCommaOrLineTokens(r.FormValue("tags")),
					StorageName: storageName,
					MimeType:    presetPhotoMimeFromExt(ext),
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
				Scene       string   `json:"scene"`
				Triggers    []string `json:"triggers"`
				Tags        []string `json:"tags"`
				StorageName string   `json:"storageName"`
				Caption     string   `json:"caption"`
				Source      string   `json:"source"`
			}
			if _, err := decodeCoreObject(r, coreFieldSet("id", "personaId", "title", "scene", "triggers", "tags", "storageName", "caption", "source"), "preset photo", &payload); err != nil {
				return err
			}
			cleanName, mimeType, ok := a.verifyPresetPhotoFile(payload.StorageName)
			if !ok {
				return coreInvalid("referenced preset photo file is missing or invalid in media directory")
			}
			rec, err := a.configStore.upsertPersonaPresetPhoto(personaPresetPhotoRecord{
				ID:          payload.ID,
				PersonaID:   payload.PersonaID,
				Title:       payload.Title,
				Scene:       payload.Scene,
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

	id, err := mgmtPathID(path, "/api/v1/preset-photos/")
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
	err = a.configStore.db.QueryRow(`SELECT storage_name FROM persona_preset_photos WHERE id = ?`, id).Scan(&storageName)
	if errors.Is(err, sql.ErrNoRows) {
		return mgmtNotFound("preset photo")
	}
	if err != nil {
		return err
	}
	if _, err := a.configStore.db.Exec(`DELETE FROM persona_preset_photos WHERE id = ?`, id); err != nil {
		return err
	}
	cleanName := strings.TrimSpace(storageName)
	if (strings.HasPrefix(cleanName, "artphoto_") || strings.HasPrefix(cleanName, "artphoto-")) && presetPhotoFilePattern.MatchString(cleanName) && strings.TrimSpace(a.mediaDir) != "" {
		var refs int
		if a.configStore.db.QueryRow(`SELECT COUNT(*) FROM persona_preset_photos WHERE storage_name = ?`, cleanName).Scan(&refs) == nil && refs == 0 {
			if root, rootErr := os.OpenRoot(a.mediaDir); rootErr == nil {
				_ = root.Remove(cleanName)
				_ = root.Close()
			}
		}
	}
	mgmtWriteData(w, http.StatusOK, map[string]any{"deleted": true, "id": id})
	return nil
}

func extractPresetSceneTags(prompt string) []string {
	tags := []string{}
	lower := strings.ToLower(strings.TrimSpace(prompt))
	for _, kw := range presetSceneTagKeywords {
		if strings.Contains(lower, kw) {
			tags = append(tags, kw)
		}
	}
	if len(tags) == 0 {
		tags = []string{"自拍", "日常"}
	}
	return tags
}

func (a *AgentRuntime) autoCurateGeneratedPresetPhoto(personaID, prompt string, att agentAttachment, caption string) {
	pid := strings.TrimSpace(personaID)
	if a == nil || a.configStore == nil || a.configStore.db == nil || pid == "" || att.IsSticker || !strings.EqualFold(strings.TrimSpace(att.Kind), "image") {
		return
	}
	rawName := filepath.Base(firstNonEmpty(strings.TrimSpace(att.Name), strings.TrimSpace(att.LocalPath)))
	cleanName, mimeType, ok := a.verifyPresetPhotoFile(rawName)
	if !ok {
		return
	}
	var existing int
	if a.configStore.db.QueryRow(`SELECT COUNT(*) FROM persona_preset_photos WHERE persona_id = ? AND storage_name = ? AND enabled = 1`, pid, cleanName).Scan(&existing) == nil && existing > 0 {
		return
	}
	tags := extractPresetSceneTags(prompt)
	title := truncateRunes(strings.TrimSpace(prompt), 18)
	if title == "" {
		title = "精选自拍"
	}
	if _, err := a.configStore.upsertPersonaPresetPhoto(personaPresetPhotoRecord{
		PersonaID:   pid,
		Title:       title,
		Scene:       tags[0],
		Triggers:    tags,
		Tags:        tags,
		StorageName: cleanName,
		MimeType:    mimeType,
		Caption:     strings.TrimSpace(caption),
		Source:      "auto_curated",
		Enabled:     true,
	}); err != nil {
		return
	}
	_, _ = a.configStore.db.Exec(`
		DELETE FROM persona_preset_photos
		WHERE persona_id = ? AND source = 'auto_curated' AND id NOT IN (
			SELECT id FROM persona_preset_photos
			WHERE persona_id = ? AND source = 'auto_curated'
			ORDER BY created_at DESC, rowid DESC
			LIMIT ?
		)
	`, pid, pid, maxAutoCuratedPhotosPerPersona)
}

func (a *AgentRuntime) autoCurateGeneratedPresetVideo(personaID, prompt string, att agentAttachment, caption string) {
	pid := strings.TrimSpace(personaID)
	if a == nil || a.configStore == nil || a.configStore.db == nil || pid == "" || !strings.EqualFold(strings.TrimSpace(att.Kind), "video") {
		return
	}
	rawName := filepath.Base(firstNonEmpty(strings.TrimSpace(att.Name), strings.TrimSpace(att.LocalPath)))
	cleanName, mimeType, ok := a.verifyPresetVideoFile(rawName)
	if !ok {
		return
	}
	var existing int
	if a.configStore.db.QueryRow(`SELECT COUNT(*) FROM persona_preset_videos WHERE persona_id = ? AND storage_name = ? AND enabled = 1`, pid, cleanName).Scan(&existing) == nil && existing > 0 {
		return
	}
	tags := extractPresetSceneTags(prompt)
	title := truncateRunes(strings.TrimSpace(prompt), 18)
	if title == "" {
		title = "精选动态短片"
	}
	if _, err := a.configStore.upsertPersonaPresetVideo(personaPresetVideoRecord{
		PersonaID:   pid,
		Title:       title,
		Scene:       tags[0],
		Triggers:    tags,
		Tags:        tags,
		StorageName: cleanName,
		MimeType:    mimeType,
		Caption:     strings.TrimSpace(caption),
		Source:      "auto_curated",
		Enabled:     true,
	}); err != nil {
		return
	}
	_, _ = a.configStore.db.Exec(`
		DELETE FROM persona_preset_videos
		WHERE persona_id = ? AND source = 'auto_curated' AND id NOT IN (
			SELECT id FROM persona_preset_videos
			WHERE persona_id = ? AND source = 'auto_curated'
			ORDER BY created_at DESC, rowid DESC
			LIMIT ?
		)
	`, pid, pid, maxAutoCuratedVideosPerPersona)
}

func (a *AgentRuntime) findLatestSessionMediaAttachment(conversationRef, wantKind string) (agentAttachment, string, bool) {
	return a.findLatestSessionMediaAttachmentForRun(runRecord{ConversationRef: conversationRef}, wantKind)
}

func (a *AgentRuntime) findLatestSessionMediaAttachmentForRun(run runRecord, wantKind string) (agentAttachment, string, bool) {
	conversationRef := strings.TrimSpace(run.ConversationRef)
	if a == nil || a.db == nil || conversationRef == "" {
		return agentAttachment{}, "", false
	}
	cutoff := time.Now().UTC().Add(-manualCollectSessionLookback).Format(time.RFC3339Nano)
	instanceID := strings.TrimSpace(run.AgentInstanceID)
	if instanceID == "" {
		instanceID = legacyAgentInstanceID
	}
	query := `
		SELECT d.payload_json, r.persona_id
		FROM agent_deliveries d
		JOIN agent_runs r ON r.id = d.run_id
		WHERE r.conversation_ref = ?
		  AND COALESCE(NULLIF(trim(r.agent_instance_id), ''), '` + legacyAgentInstanceID + `') = ?
		  AND d.phase = 'terminal'
		  AND d.status IN ('sent', 'delivered', 'pending', 'sending')
		  AND d.created_at >= ?
	`
	args := []any{conversationRef, instanceID, cutoff}
	if pid := strings.TrimSpace(run.PersonaID); pid != "" {
		query += ` ORDER BY CASE WHEN lower(trim(r.persona_id)) = lower(?) THEN 0 ELSE 1 END, d.created_at DESC LIMIT 12`
		args = append(args, pid)
	} else {
		query += ` ORDER BY d.created_at DESC LIMIT 12`
	}
	rows, err := a.db.Query(query, args...)
	if err != nil {
		return agentAttachment{}, "", false
	}
	defer rows.Close()
	for rows.Next() {
		var payloadRaw, runPID string
		if rows.Scan(&payloadRaw, &runPID) != nil {
			continue
		}
		var msg transportDeliveryMessage
		if json.Unmarshal([]byte(payloadRaw), &msg) != nil {
			continue
		}
		for _, att := range msg.Attachments {
			if !strings.EqualFold(strings.TrimSpace(att.Kind), wantKind) {
				continue
			}
			if wantKind == "image" && (att.IsSticker || isStickerAttachment(att, att.Name)) {
				continue
			}
			if strings.TrimSpace(att.LocalPath) != "" || strings.TrimSpace(att.Name) != "" {
				return att, strings.TrimSpace(runPID), true
			}
		}
	}
	return agentAttachment{}, "", false
}

func (a *AgentRuntime) tryCollectReusableMedia(ctx context.Context, run runRecord, message string) (agentReply, bool) {
	if a == nil || a.configStore == nil || !run.IsAdmin {
		return agentReply{}, false
	}
	wantPhoto := presetPhotoCollectRe.MatchString(message)
	wantVideo := presetVideoCollectRe.MatchString(message)
	if !wantPhoto && !wantVideo {
		return agentReply{}, false
	}
	if strings.TrimSpace(a.mediaDir) == "" {
		return agentReply{Text: "媒体目录还没准备好，暂时存不了资产。"}, true
	}
	wantKind := "image"
	if wantVideo && !wantPhoto {
		wantKind = "video"
	}
	var srcAtt *agentAttachment
	for i := range run.Attachments {
		if strings.EqualFold(strings.TrimSpace(run.Attachments[i].Kind), wantKind) {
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
	recentPersonaID := ""
	if srcAtt == nil {
		if att, pid, ok := a.findLatestSessionMediaAttachmentForRun(run, wantKind); ok {
			srcAtt = &att
			recentPersonaID = pid
		}
	}
	if srcAtt == nil {
		if wantKind == "video" {
			return agentReply{Text: "没找到刚刚发出的视频，请带上视频或者在刚发完视频后回一句「存进常用视频」哦。"}, true
		}
		return agentReply{Text: "没找到刚刚发出的图片，请附带图片或者在刚发完照片后回一句「存进艺术照」哦。"}, true
	}

	var rawBytes []byte
	var err error
	cleanBase := filepath.Base(firstNonEmpty(strings.TrimSpace(srcAtt.LocalPath), strings.TrimSpace(srcAtt.Name)))
	if cleanBase != "" && cleanBase != "." && cleanBase != ".." {
		rawBytes, err = os.ReadFile(filepath.Join(a.mediaDir, cleanBase))
	}
	if (len(rawBytes) == 0 || err != nil) && strings.TrimSpace(srcAtt.LocalPath) != "" {
		rawBytes, _, err = readNativeMedia(*srcAtt)
	}
	if err != nil || len(rawBytes) == 0 {
		return agentReply{Text: "这张媒体文件已经不在磁盘上了，没法收进库里呢。"}, true
	}

	targetPersona := a.resolveAuthorizedPeerTargetPersona(run.PersonaID, message, firstNonEmpty(recentPersonaID, run.PersonaID))
	if targetPersona == "" {
		if cfg, cfgErr := a.configStore.runtimeConfig(); cfgErr == nil && cfg.ActivePersonaID != nil {
			targetPersona = strings.TrimSpace(*cfg.ActivePersonaID)
		}
	}
	if targetPersona == "" {
		targetPersona = "*"
	}
	tags := extractPresetSceneTags(message)

	if wantKind == "video" {
		if len(rawBytes) > maxPresetVideoBytes {
			return agentReply{Text: "视频超过 64MB 上限了，换一段短一点的再存吧。"}, true
		}
		ext := strings.ToLower(filepath.Ext(cleanBase))
		if ext != ".mp4" && ext != ".mov" && ext != ".webm" {
			ext = ".mp4"
		}
		id, idErr := randomID("pvid")
		if idErr != nil {
			return agentReply{Text: "生成视频编号失败了，稍后再试。"}, true
		}
		storageName := id + ext
		if _, writeErr := a.writeAtomicMediaFile(storageName, rawBytes); writeErr != nil {
			return agentReply{Text: "保存常用视频失败了：" + writeErr.Error()}, true
		}
		rec, saveErr := a.configStore.upsertPersonaPresetVideo(personaPresetVideoRecord{
			ID:          id,
			PersonaID:   targetPersona,
			Title:       firstNonEmpty(truncateRunes(strings.TrimSpace(message), 18), "收藏常用视频"),
			Scene:       tags[0],
			Triggers:    tags,
			Tags:        tags,
			StorageName: storageName,
			MimeType:    presetVideoMimeFromExt(ext),
			Source:      "manual_collect",
			Enabled:     true,
		})
		if saveErr != nil {
			return agentReply{Text: "写入常用视频库失败了：" + saveErr.Error()}, true
		}
		return agentReply{Text: fmt.Sprintf("妥啦，已经收进「%s」的常用视频库（编号：%s），以后可以直接复用了~", rec.PersonaID, rec.ID)}, true
	}

	if len(rawBytes) > maxPresetPhotoBytes {
		return agentReply{Text: "图片超过 16MB 上限了，换一张轻一点的吧。"}, true
	}
	ext, mimeType := imageFormat(rawBytes)
	if mimeType != "image/png" && mimeType != "image/jpeg" && mimeType != "image/webp" {
		return agentReply{Text: "目前艺术照支持 PNG、JPEG 或 WebP 格式哦。"}, true
	}
	id, idErr := randomID("artphoto")
	if idErr != nil {
		return agentReply{Text: "生成艺术照编号失败了，稍后再试。"}, true
	}
	storageName := id + ext
	if _, writeErr := a.writeAtomicMediaFile(storageName, rawBytes); writeErr != nil {
		return agentReply{Text: "保存艺术照失败了：" + writeErr.Error()}, true
	}
	rec, saveErr := a.configStore.upsertPersonaPresetPhoto(personaPresetPhotoRecord{
		ID:          id,
		PersonaID:   targetPersona,
		Title:       firstNonEmpty(truncateRunes(strings.TrimSpace(message), 18), "收藏艺术照"),
		Scene:       tags[0],
		Triggers:    tags,
		Tags:        tags,
		StorageName: storageName,
		MimeType:    mimeType,
		Source:      "manual_collect",
		Enabled:     true,
	})
	if saveErr != nil {
		return agentReply{Text: "写入艺术照库失败了：" + saveErr.Error()}, true
	}
	return agentReply{Text: fmt.Sprintf("好嘞，已经永久收进「%s」的可复用艺术照库啦（编号：%s），以后随时都能发~", rec.PersonaID, rec.ID)}, true
}
