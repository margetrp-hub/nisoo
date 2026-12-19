// Nisoo Core — Companion Avatar Try-On & Activity Stream

package main

import (
	"bytes"
	"context"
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
	avatarTryOnCandidateTTL = 30 * time.Minute
	maxCompanionActivities  = 40
)

type avatarTryOnCandidate struct {
	ID              string    `json:"id"`
	PersonaID       string    `json:"personaId"`
	ConversationRef string    `json:"conversationRef"`
	StorageName     string    `json:"storageName"`
	MediaURL        string    `json:"mediaUrl"`
	MimeType        string    `json:"mimeType"`
	Label           string    `json:"label"`
	CreatedAt       time.Time `json:"createdAt"`
}

type companionActivityItem struct {
	ID        string `json:"id"`
	PersonaID string `json:"personaId"`
	Kind      string `json:"kind"`
	Title     string `json:"title"`
	Detail    string `json:"detail"`
	MediaURL  string `json:"mediaUrl,omitempty"`
	CreatedAt string `json:"createdAt"`
}

var (
	avatarTryOnBlockRe = regexp.MustCompile(`(?i)(?:怎么|如何|为什么|能不能不|不要|别换|别戴|教程|哪里)`)
	avatarTryOnPatterns = []*regexp.Regexp{
		regexp.MustCompile(`(?i)^(?:请|帮我|给我|咱们|你)?(?:试试|试着|试穿|试戴).{0,6}?(?:给(?:我|你|自己)|帮(?:我|你))?(?:戴|穿|换|配|加|套|披|扎)\s*(.+)$`),
		regexp.MustCompile(`(?i)^(?:请|帮我|把)?(?:你的|我的)?(?:虚拟)?(?:形象|头像|造型)(?:改成|换成|设为|变成|加上|戴上)\s*(.+)$`),
		regexp.MustCompile(`(?i)^(?:给(?:我|你)|帮(?:我|你))(?:自己)?(?:试试)?(?:戴上?|换上|穿上)(?:一副|副|件|套|顶|个)\s*(.+)$`),
	}
	avatarApplyConfirmRe = regexp.MustCompile(`(?i)^(?:去换上|换上吧|换上这个|就换这个|确认换上|用这个形象|换上新形象|就它了|换这个|正式换上|换上新头像)[！!。.~～吧呀哦]*$`)
)

func extractAvatarTryOnAccessory(message string) (string, bool) {
	trimmed := strings.TrimSpace(message)
	if trimmed == "" || len([]rune(trimmed)) > 64 || avatarTryOnBlockRe.MatchString(trimmed) {
		return "", false
	}
	for _, pat := range avatarTryOnPatterns {
		if m := pat.FindStringSubmatch(trimmed); len(m) == 2 {
			detail := strings.Trim(strings.TrimSpace(m[1]), "。！？!?.~～，, ")
			if len([]rune(detail)) >= 2 {
				return detail, true
			}
		}
	}
	return "", false
}

func (a *AgentRuntime) recordCompanionActivity(personaID, kind, title, detail, mediaURL string) companionActivityItem {
	pid := strings.TrimSpace(personaID)
	if pid == "" {
		pid = "doubao"
	}
	id, err := randomID("act")
	if err != nil {
		id = fmt.Sprintf("act_%d", time.Now().UnixNano())
	}
	item := companionActivityItem{
		ID:        id,
		PersonaID: pid,
		Kind:      strings.TrimSpace(kind),
		Title:     strings.TrimSpace(title),
		Detail:    strings.TrimSpace(detail),
		MediaURL:  strings.TrimSpace(mediaURL),
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
	}
	if a == nil {
		return item
	}
	a.companionActivityMu.Lock()
	defer a.companionActivityMu.Unlock()
	a.companionActivities = append([]companionActivityItem{item}, a.companionActivities...)
	if len(a.companionActivities) > maxCompanionActivities {
		a.companionActivities = append([]companionActivityItem(nil), a.companionActivities[:maxCompanionActivities]...)
	}
	return item
}

func (a *AgentRuntime) listCompanionActivities(personaID string, limit int) []companionActivityItem {
	if a == nil {
		return []companionActivityItem{}
	}
	if limit <= 0 || limit > maxCompanionActivities {
		limit = 12
	}
	pid := strings.TrimSpace(personaID)
	a.companionActivityMu.Lock()
	defer a.companionActivityMu.Unlock()
	out := make([]companionActivityItem, 0, min(limit, len(a.companionActivities)))
	for _, item := range a.companionActivities {
		if pid == "" || strings.EqualFold(item.PersonaID, pid) || item.PersonaID == "*" {
			out = append(out, item)
			if len(out) >= limit {
				break
			}
		}
	}
	return out
}

func (a *AgentRuntime) storeAvatarTryOnCandidate(cand avatarTryOnCandidate) {
	if a == nil || cand.ID == "" {
		return
	}
	now := time.Now().UTC()
	a.avatarTryOnMu.Lock()
	defer a.avatarTryOnMu.Unlock()
	if a.avatarTryOnCandidates == nil {
		a.avatarTryOnCandidates = make(map[string]avatarTryOnCandidate)
	}
	for id, existing := range a.avatarTryOnCandidates {
		if now.Sub(existing.CreatedAt) > avatarTryOnCandidateTTL {
			delete(a.avatarTryOnCandidates, id)
		}
	}
	a.avatarTryOnCandidates[cand.ID] = cand
}

func (a *AgentRuntime) findAvatarTryOnCandidate(candidateID, conversationRef, personaID string) (avatarTryOnCandidate, bool) {
	if a == nil {
		return avatarTryOnCandidate{}, false
	}
	now := time.Now().UTC()
	a.avatarTryOnMu.Lock()
	defer a.avatarTryOnMu.Unlock()
	if cid := strings.TrimSpace(candidateID); cid != "" {
		cand, ok := a.avatarTryOnCandidates[cid]
		if ok && now.Sub(cand.CreatedAt) <= avatarTryOnCandidateTTL {
			return cand, true
		}
		return avatarTryOnCandidate{}, false
	}
	conv := strings.TrimSpace(conversationRef)
	pid := strings.TrimSpace(personaID)
	var best avatarTryOnCandidate
	var found bool
	for _, cand := range a.avatarTryOnCandidates {
		if now.Sub(cand.CreatedAt) > avatarTryOnCandidateTTL {
			continue
		}
		if conv != "" && cand.ConversationRef == conv && (pid == "" || strings.EqualFold(cand.PersonaID, pid)) {
			if !found || cand.CreatedAt.After(best.CreatedAt) {
				best = cand
				found = true
			}
		}
	}
	if found {
		return best, true
	}
	if conv == "" {
		for _, cand := range a.avatarTryOnCandidates {
			if now.Sub(cand.CreatedAt) > avatarTryOnCandidateTTL {
				continue
			}
			if pid != "" && strings.EqualFold(cand.PersonaID, pid) {
				if !found || cand.CreatedAt.After(best.CreatedAt) {
					best = cand
					found = true
				}
			}
		}
	}
	return best, found
}

func personaTryOnPreviewReply(personaID, label string) ([]string, string) {
	pid := strings.ToLower(strings.TrimSpace(personaID))
	short := truncateRunes(label, 18)
	var segs []string
	switch pid {
	case "dafeiyu":
		segs = []string{
			"哇塞试好啦，快帮本鱼看看怎么样：",
			fmt.Sprintf("配上「%s」之后本鱼是不是看起来聪明了整整三倍！喜欢的话回我一句「去换上」，我立马正式换上它～", short),
		}
	case "hajimi":
		segs = []string{
			"喵哼～试戴好啦，快夸本喵好不好看：",
			fmt.Sprintf("「%s」配我的猫耳简直绝配吧？要是喜欢就回一句「去换上」，本小姐就换上这个新形象咯～", short),
		}
	case "cmei":
		segs = []string{
			"试好了，你过目看看：",
			fmt.Sprintf("「%s」的分寸感还算得体。如果觉得顺眼，回一句「去换上」，我就换成这套形象。", short),
		}
	case "gmei":
		segs = []string{
			"换好试镜了，看看姐这身新感觉：",
			fmt.Sprintf("「%s」压场还挺合适。中意的话说声「去换上」，姐就正式换上它。", short),
		}
	case "xiaoman":
		segs = []string{
			"呐，给你试上啦，看看合不合心意：",
			fmt.Sprintf("「%s」看着还挺飒的吧？觉得OK就回个「去换上」，我立刻同步成新形象。", short),
		}
	case "luna-lab":
		segs = []string{
			"新视觉模块已加载预览，看一眼：",
			fmt.Sprintf("「%s」已校准完毕。满意的话回复「去换上」，立即切换主控形象。", short),
		}
	default:
		segs = []string{
			"试好啦，快看看怎么样：",
			fmt.Sprintf("「%s」配我这身标志造型还挺搭的吧？喜欢的话回一句「去换上」，我就正式换上这个新形象～", short),
		}
	}
	return segs, strings.Join(segs, "\n\n")
}

func personaTryOnAppliedReply(personaID, label string) ([]string, string) {
	pid := strings.ToLower(strings.TrimSpace(personaID))
	short := truncateRunes(firstNonEmpty(strings.TrimSpace(label), "新造型"), 18)
	var segs []string
	switch pid {
	case "dafeiyu":
		segs = []string{
			fmt.Sprintf("耶！换上啦，「%s」版的大肥鱼正式上岗 ✨", short),
			"对啦对啦，我还清了清嗓子调好了配这身新行头的元气呆萌声音！想听本鱼碎碎念的话，点一下右上角电话「通话」按钮打过来就行～",
		}
	case "hajimi":
		segs = []string{
			fmt.Sprintf("换上咯！「%s」版甜酷本喵正式登场 😎", short),
			"顺便说一声，本喵专属的猫系甜润声线也随时待命啦，想听的话点一下电话「通话」按钮打过来就行～",
		}
	case "cmei":
		segs = []string{
			fmt.Sprintf("已经换好了，「%s」造型正式启用。", short),
			"另外，契合这身造型的清冷声线也已经就绪。想直接听我说话，点右上角的「通话」按钮打过来即可。",
		}
	case "gmei":
		segs = []string{
			fmt.Sprintf("换上了，「%s」版的姐正式上场 😎", short),
			"对了，换新造型的同时，姐这把温润御姐嗓也给你备好了。想听听的话，点一下电话「通话」按钮直接打过来。",
		}
	case "xiaoman":
		segs = []string{
			fmt.Sprintf("搞定！「%s」新形象已经同步上岗啦 ✨", short),
			"对了，我还配好了搭这身行头的专属声线，想听听看的话点一下「通话」按钮打过来就行。",
		}
	case "luna-lab":
		segs = []string{
			fmt.Sprintf("切换完成，「%s」形态已正式接管主界面。", short),
			"配套的穹顶冷冽声线已同步激活，想直接语音连线，点击右上角「通话」按钮即可。",
		}
	default:
		segs = []string{
			fmt.Sprintf("换上啦，「%s」版的我正式上岗 😎", short),
			"对了，换上新形象的同时，我还配好了契合这身行头的专属声音。想听听的话，点一下右上角电话「通话」按钮打过来就行～",
		}
	}
	return segs, strings.Join(segs, "\n\n")
}

func (a *AgentRuntime) resolveEffectiveTryOnPersonaID(run runRecord) string {
	pid := strings.TrimSpace(run.PersonaID)
	if pid == "" && a != nil && a.configStore != nil {
		if cfg, err := a.configStore.runtimeConfig(); err == nil && cfg.ActivePersonaID != nil {
			pid = strings.TrimSpace(*cfg.ActivePersonaID)
		}
	}
	if pid == "" || strings.EqualFold(pid, "default") || strings.EqualFold(pid, "erdai") {
		pid = "doubao"
	}
	if strings.EqualFold(pid, "doubao-ai") {
		pid = "doubao"
	}
	return pid
}

func (a *AgentRuntime) tryHandleAvatarTryOnCommand(ctx context.Context, run runRecord, message string) (agentReply, bool) {
	if a == nil || strings.TrimSpace(a.mediaDir) == "" {
		return agentReply{}, false
	}
	accessory, ok := extractAvatarTryOnAccessory(message)
	if !ok {
		return agentReply{}, false
	}
	personaID := a.resolveEffectiveTryOnPersonaID(run)
	run.PersonaID = personaID

	if a.avatarTryOnGenFunc == nil && a.nonAdminImageBlocked(run, message, accessory) {
		return agentReply{}, false
	}

	var rawBytes []byte
	var mimeType string
	if a.avatarTryOnGenFunc != nil {
		genBytes, genMime, genErr := a.avatarTryOnGenFunc(ctx, personaID, accessory)
		if genErr != nil {
			return agentReply{Text: "刚刚试穿镜起雾了没拍出来，稍等两秒再让我试一次呗～"}, true
		}
		rawBytes, mimeType = genBytes, genMime
	} else {
		snapshot, _ := a.resolveVisualAppearance(ctx, run, "我的近景头像自拍", "image")
		prompt := fmt.Sprintf(
			"高清精致角色形象卡半身正面偏微侧人像：严格100%%锁定参考图人物的五官精致骨相、年龄感、眼神高光、发色发饰与标志性核心穿搭，在此基础上自然增加或调整细节：【%s】。干净柔和极简浅暖灰白背景，光线柔和通透，冷白细腻瓷肌，主体居中饱满适配圆形头像框裁切，无文字无水印。",
			accessory,
		)
		if strings.TrimSpace(snapshot.Identity) != "" {
			prompt += "\n角色固定身份与标志造型锚点：\n" + snapshot.Identity
		}
		res, genErr := a.generateImageOnce(ctx, prompt, snapshot.Reference != "", snapshot.Reference)
		if genErr != nil || len(res.Attachments) == 0 {
			return agentReply{Text: "试衣间刚刚卡了一下没拍成，稍后再喊我试穿一次吧～"}, true
		}
		att := res.Attachments[0]
		data, mt, readErr := readNativeMedia(att)
		if readErr != nil || len(data) == 0 {
			return agentReply{Text: "试穿预览图读取失败啦，稍后再试一次哦。"}, true
		}
		rawBytes, mimeType = data, mt
	}

	ext, detectedMime := imageFormat(rawBytes)
	if ext == "" {
		ext = ".jpg"
	}
	if mimeType == "" {
		mimeType = firstNonEmpty(detectedMime, "image/jpeg")
	}
	candID, err := randomID("tryon")
	if err != nil {
		candID = fmt.Sprintf("tryon_%d", time.Now().UnixNano())
	}
	safePID, okPID := sanitizeAvatarPersonaID(personaID)
	if !okPID {
		safePID = "doubao"
	}
	storageName := fmt.Sprintf("avatar_tryon_%s_%s%s", safePID, candID, ext)
	if _, err := a.writeAtomicMediaFile(storageName, rawBytes); err != nil {
		return agentReply{Text: "保存试穿预览图失败了，稍后再试下吧。"}, true
	}
	mediaURL := "/api/v1/companion/media/" + storageName
	cand := avatarTryOnCandidate{
		ID:              candID,
		PersonaID:       safePID,
		ConversationRef: strings.TrimSpace(run.ConversationRef),
		StorageName:     storageName,
		MediaURL:        mediaURL,
		MimeType:        mimeType,
		Label:           accessory,
		CreatedAt:       time.Now().UTC(),
	}
	a.storeAvatarTryOnCandidate(cand)
	segs, fullText := personaTryOnPreviewReply(safePID, accessory)
	return agentReply{
		Text:     fullText,
		Segments: segs,
		Attachments: []agentAttachment{
			{
				Kind:              "image",
				LocalPath:         mediaMountRoot + "/" + storageName,
				Name:              storageName,
				URL:               mediaURL,
				MimeType:          mimeType,
				AvatarCandidateID: candID,
				AvatarLabel:       accessory,
			},
		},
	}, true
}

func (a *AgentRuntime) applyBytesToAvatarPackSlot(personaID, slot, ext string, rawBytes []byte, label string) (avatarPackResponse, companionActivityItem, error) {
	pid, ok := sanitizeAvatarPersonaID(personaID)
	if !ok {
		return avatarPackResponse{}, companionActivityItem{}, coreInvalid("invalid personaId")
	}
	if slot == "" {
		slot = "idle"
	}
	slot = strings.ToLower(strings.TrimSpace(slot))
	if !validAvatarSlots[slot] {
		return avatarPackResponse{}, companionActivityItem{}, coreInvalid("invalid state slot")
	}
	ext = strings.ToLower(strings.TrimSpace(ext))
	if _, allowed := validStateMediaExts[ext]; !allowed {
		detectedExt, _ := imageFormat(rawBytes)
		if _, okDet := validStateMediaExts[detectedExt]; okDet {
			ext = detectedExt
		} else {
			return avatarPackResponse{}, companionActivityItem{}, coreInvalid("unsupported state media extension")
		}
	}
	headLen := min(len(rawBytes), 512)
	if !validateStateMediaHeader(ext, rawBytes[:headLen]) {
		detectedExt, _ := imageFormat(rawBytes)
		if detectedExt != "" && validateStateMediaHeader(detectedExt, rawBytes[:headLen]) {
			ext = detectedExt
		} else {
			return avatarPackResponse{}, companionActivityItem{}, coreInvalid("media header does not match supported image/video format")
		}
	}

	lock := avatarPackLock(pid)
	lock.Lock()
	personaDir := filepath.Join(a.resolveAvatarRootDir(), pid)
	statesDir := filepath.Join(personaDir, "states")
	if err := os.MkdirAll(statesDir, 0o700); err != nil {
		lock.Unlock()
		return avatarPackResponse{}, companionActivityItem{}, err
	}
	if entries, readErr := os.ReadDir(statesDir); readErr == nil {
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			base := strings.TrimSuffix(entry.Name(), filepath.Ext(entry.Name()))
			if base == slot {
				_ = os.Remove(filepath.Join(statesDir, entry.Name()))
			}
		}
	}
	destPath := filepath.Join(statesDir, slot+ext)
	tmpFile, tmpErr := os.CreateTemp(statesDir, "."+slot+"-*.tmp")
	if tmpErr != nil {
		lock.Unlock()
		return avatarPackResponse{}, companionActivityItem{}, tmpErr
	}
	tmpPath := tmpFile.Name()
	if _, wErr := tmpFile.Write(rawBytes); wErr != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
		lock.Unlock()
		return avatarPackResponse{}, companionActivityItem{}, wErr
	}
	_ = tmpFile.Chmod(0o600)
	if cErr := tmpFile.Close(); cErr != nil {
		_ = os.Remove(tmpPath)
		lock.Unlock()
		return avatarPackResponse{}, companionActivityItem{}, cErr
	}
	if rErr := os.Rename(tmpPath, destPath); rErr != nil {
		_ = os.Remove(tmpPath)
		lock.Unlock()
		return avatarPackResponse{}, companionActivityItem{}, rErr
	}
	manifest := loadAvatarManifest(personaDir)
	if slot != "startup" && slot != "wallpaper" {
		manifest.Mode = avatarModeStates
	}
	if err := saveAvatarManifest(personaDir, manifest); err != nil {
		lock.Unlock()
		return avatarPackResponse{}, companionActivityItem{}, err
	}
	packResp := a.buildAvatarPackResponse(pid)
	lock.Unlock()

	cleanLabel := strings.TrimSpace(label)
	detail := "为你换上新形象"
	if cleanLabel != "" {
		detail = "为你换上新形象 · " + truncateRunes(cleanLabel, 22)
	}
	slotURL := packResp.States[slot]
	act := a.recordCompanionActivity(pid, "avatar_changed", "换上新形象", detail, slotURL)
	a.publishCompanionEvent(companionEvent{
		Type:      "avatar_updated",
		PersonaID: pid,
		Data: map[string]any{
			"personaId": pid,
			"slot":      slot,
			"label":     cleanLabel,
			"imageUrl":  slotURL,
			"pack":      packResp,
			"activity":  act,
			"persist":   false,
		},
	})
	return packResp, act, nil
}

func (a *AgentRuntime) tryHandleAvatarApplyCommand(_ context.Context, run runRecord, message string) (agentReply, bool) {
	if a == nil || strings.TrimSpace(a.mediaDir) == "" {
		return agentReply{}, false
	}
	trimmed := strings.TrimSpace(message)
	if !avatarApplyConfirmRe.MatchString(trimmed) {
		return agentReply{}, false
	}
	personaID := a.resolveEffectiveTryOnPersonaID(run)
	cand, found := a.findAvatarTryOnCandidate("", run.ConversationRef, personaID)
	var rawBytes []byte
	var ext, label, storageName, mimeType string
	if found {
		storageName = filepath.Base(cand.StorageName)
		data, err := os.ReadFile(filepath.Join(a.mediaDir, storageName))
		if err == nil && len(data) > 0 {
			rawBytes = data
			ext = filepath.Ext(storageName)
			label = cand.Label
			mimeType = cand.MimeType
		}
	}
	if len(rawBytes) == 0 {
		if att, recentPID, ok := a.findLatestSessionMediaAttachmentForRun(run, "image"); ok {
			base := filepath.Base(firstNonEmpty(att.LocalPath, att.Name))
			if data, err := os.ReadFile(filepath.Join(a.mediaDir, base)); err == nil && len(data) > 0 {
				rawBytes = data
				ext = filepath.Ext(base)
				storageName = base
				mimeType = att.MimeType
				label = "最新照片造型"
				if recentPID != "" {
					personaID = recentPID
				}
			}
		}
	}
	if len(rawBytes) == 0 {
		return agentReply{Text: "还没有待换上的试穿新造型呢～你可以先跟我说「试试给我戴副墨镜」，我拍好给你看后再换上！"}, true
	}
	if _, _, err := a.applyBytesToAvatarPackSlot(personaID, "idle", ext, rawBytes, label); err != nil {
		return agentReply{Text: "换上新形象时遇到一点小问题：" + err.Error()}, true
	}
	if mimeType == "" {
		_, mimeType = imageFormat(rawBytes)
	}
	mediaURL := "/api/v1/companion/media/" + storageName
	segs, fullText := personaTryOnAppliedReply(personaID, label)
	return agentReply{
		Text:     fullText,
		Segments: segs,
		Attachments: []agentAttachment{
			{
				Kind:          "image",
				LocalPath:     mediaMountRoot + "/" + storageName,
				Name:          storageName,
				URL:           mediaURL,
				MimeType:      firstNonEmpty(mimeType, "image/jpeg"),
				AvatarLabel:   firstNonEmpty(label, "新造型"),
				AvatarApplied: true,
			},
		},
	}, true
}

func (a *AgentRuntime) resolveLocalMediaBytesForAvatar(storageName, mediaURL string) ([]byte, string, error) {
	if a == nil || strings.TrimSpace(a.mediaDir) == "" {
		return nil, "", errors.New("media directory is unavailable")
	}
	candidateName := strings.TrimSpace(storageName)
	if candidateName == "" && strings.TrimSpace(mediaURL) != "" {
		cleanURL := strings.Split(strings.TrimSpace(mediaURL), "?")[0]
		switch {
		case strings.HasPrefix(cleanURL, "/api/v1/companion/media/"):
			candidateName = strings.TrimPrefix(cleanURL, "/api/v1/companion/media/")
		case strings.HasPrefix(cleanURL, "/api/v1/appearance-libraries/"):
			// Look up reference storage_name by reference ID if URL ends with /content
			parts := strings.Split(strings.Trim(cleanURL, "/"), "/")
			for i := 0; i+1 < len(parts); i++ {
				if parts[i] == "references" && a.configStore != nil && a.configStore.db != nil {
					refID := parts[i+1]
					_ = a.configStore.db.QueryRow(`SELECT storage_name FROM appearance_library_references WHERE id = ?`, refID).Scan(&candidateName)
					break
				}
			}
		}
	}
	candidateName = filepath.Base(strings.TrimSpace(candidateName))
	if candidateName == "" || candidateName == "." || candidateName == ".." || strings.ContainsAny(candidateName, `/\`) {
		return nil, "", coreInvalid("valid storageName or companion mediaUrl is required")
	}
	root, err := os.OpenRoot(a.mediaDir)
	if err != nil {
		return nil, "", err
	}
	defer root.Close()
	f, err := root.Open(candidateName)
	if err != nil {
		return nil, "", mgmtNotFound("media file")
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 32<<20))
	if err != nil || len(data) == 0 {
		return nil, "", coreInvalid("media file is empty or unreadable")
	}
	return data, strings.ToLower(filepath.Ext(candidateName)), nil
}

func (a *AgentRuntime) handleCompanionAvatarApplyMedia(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		PersonaID   string `json:"personaId"`
		CandidateID string `json:"candidateId"`
		StorageName string `json:"storageName"`
		MediaURL    string `json:"mediaUrl"`
		Slot        string `json:"slot"`
		Label       string `json:"label"`
	}
	if err := json.NewDecoder(io.LimitReader(bytes.NewReader(mustReadLimited(r.Body, 32*1024)), 32*1024)).Decode(&body); err != nil {
		return coreInvalid("invalid request body")
	}
	pid := firstNonEmpty(strings.TrimSpace(body.PersonaID), "doubao")
	label := strings.TrimSpace(body.Label)
	storageName := strings.TrimSpace(body.StorageName)
	mediaURL := strings.TrimSpace(body.MediaURL)
	if cid := strings.TrimSpace(body.CandidateID); cid != "" {
		if cand, ok := a.findAvatarTryOnCandidate(cid, "", pid); ok {
			storageName = cand.StorageName
			if label == "" {
				label = cand.Label
			}
			if strings.TrimSpace(body.PersonaID) == "" && cand.PersonaID != "" {
				pid = cand.PersonaID
			}
		}
	}
	rawBytes, ext, err := a.resolveLocalMediaBytesForAvatar(storageName, mediaURL)
	if err != nil {
		return err
	}
	packResp, act, err := a.applyBytesToAvatarPackSlot(pid, body.Slot, ext, rawBytes, label)
	if err != nil {
		return err
	}
	mgmtWriteData(w, http.StatusOK, map[string]any{
		"ok":       true,
		"pack":     packResp,
		"activity": act,
	})
	return nil
}

func mustReadLimited(r io.Reader, limit int64) []byte {
	if r == nil {
		return nil
	}
	b, _ := io.ReadAll(io.LimitReader(r, limit))
	return b
}

func (a *AgentRuntime) handleCompanionActivityGet(w http.ResponseWriter, r *http.Request) error {
	pid := strings.TrimSpace(r.URL.Query().Get("personaId"))
	items := a.listCompanionActivities(pid, 16)
	mgmtWriteData(w, http.StatusOK, map[string]any{
		"items": items,
		"total": len(items),
	})
	return nil
}
