package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	_ "image/png"
	"strings"
	"sync"
	"sync/atomic"
)

const (
	ensembleSheetCellWidth   = 448
	ensembleSheetCellHeight  = 600
	ensembleSheetGap         = 36
	ensembleSheetJPEGQuality = 92
	ensembleSummaryMaxRunes  = 160
	maxEnsembleSheetCache    = 32
)

type ensembleVisualMember struct {
	PersonaID        string
	Name             string
	Summary          string
	ReferenceDataURI string
	ReferenceDigest  string
	StorageName      string
	MimeType         string
}

type ensembleSheetCacheEntry struct {
	dataURI      string
	digestHex    string
	orderedNames []string
	lastUsed     int64
}

var (
	ensembleSheetCacheMu  sync.Mutex
	ensembleSheetCacheMap = map[[32]byte]ensembleSheetCacheEntry{}
	ensembleSheetCacheSeq int64
)

type cropRectImage struct {
	img  image.Image
	rect image.Rectangle
}

func (c cropRectImage) ColorModel() color.Model { return c.img.ColorModel() }
func (c cropRectImage) Bounds() image.Rectangle { return c.rect }
func (c cropRectImage) At(x, y int) color.Color { return c.img.At(x, y) }

type peerAliasSpec struct {
	id       string
	fallback string
	keywords []string
}

var companionPeerAliasSpecs = []peerAliasSpec{
	{id: "doubao", fallback: "豆包", keywords: []string{"豆包", "seed豆包"}},
	{id: "dafeiyu", fallback: "大肥鱼", keywords: []string{"大肥鱼", "deepseek"}},
	{id: "hajimi", fallback: "哈吉米", keywords: []string{"哈吉米", "gemini"}},
	{id: "cmei", fallback: "C妹", keywords: []string{"c妹", "claude"}},
	{id: "gmei", fallback: "G妹", keywords: []string{"g妹", "gpt"}},
	{id: "xiaoman", fallback: "小助理", keywords: []string{"小助理", "小满"}},
	{id: "luna-lab", fallback: "露娜", keywords: []string{"luna", "露娜", "luna-lab", "lunalab"}},
	{id: "kmei", fallback: "K妹", keywords: []string{"k妹", "kimi", "kmei"}},
	{id: "aqi", fallback: "阿栖", keywords: []string{"阿栖", "栖栖", "nisoo", "aqi"}},
	{id: "glm", fallback: "G小谱", keywords: []string{"g小谱", "小谱", "glm"}},
	{id: "qwen", fallback: "千问大小姐", keywords: []string{"千问大小姐", "千问", "qwen"}},
	{id: "grok", fallback: "X妹", keywords: []string{"x妹", "grok"}},
}

func effectiveCompanionPeerSpecs() []peerAliasSpec {
	return effectiveCompanionPeerSpecsWithStore(nil)
}

func effectiveCompanionPeerSpecsWithStore(store *coreConfigStore) []peerAliasSpec {
	out := make([]peerAliasSpec, 0, len(companionPeerAliasSpecs)+8)
	known := make(map[string]int, len(companionPeerAliasSpecs)+8)
	for _, spec := range companionPeerAliasSpecs {
		copySpec := peerAliasSpec{
			id:       spec.id,
			fallback: spec.fallback,
			keywords: append([]string(nil), spec.keywords...),
		}
		if extraKws, extraFallback := privatePersonaExtraAliases(spec.id); len(extraKws) > 0 || extraFallback != "" {
			if extraFallback != "" {
				copySpec.fallback = extraFallback
			}
			seen := map[string]bool{}
			for _, kw := range copySpec.keywords {
				seen[kw] = true
			}
			for _, kw := range extraKws {
				if kw != "" && !seen[kw] {
					seen[kw] = true
					copySpec.keywords = append(copySpec.keywords, kw)
				}
			}
		}
		known[strings.ToLower(copySpec.id)] = len(out)
		out = append(out, copySpec)
	}
	if store == nil || store.db == nil {
		return out
	}
	rows, err := store.readOrPrimaryDB().Query(`
		SELECT p.id, p.name, COALESCE(rp.profile_json, '')
		FROM personas p
		LEFT JOIN persona_runtime_profiles rp ON rp.persona_id = p.id
		WHERE p.namespace = 'default'
		ORDER BY p.created_at ASC, p.id ASC
	`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var pid, name, profileJSON string
		if rows.Scan(&pid, &name, &profileJSON) != nil {
			continue
		}
		pid = strings.TrimSpace(pid)
		name = strings.TrimSpace(name)
		lowID := strings.ToLower(pid)
		if lowID == "" || strings.HasPrefix(lowID, "party_") || strings.HasPrefix(lowID, "test-") {
			continue
		}
		var rp struct {
			AddressKeywords []string `json:"addressKeywords"`
		}
		if strings.TrimSpace(profileJSON) != "" {
			_ = json.Unmarshal([]byte(profileJSON), &rp)
		}
		addKeyword := func(target *peerAliasSpec, raw string) {
			kw := strings.ToLower(strings.TrimSpace(raw))
			if len([]rune(kw)) < 2 {
				return
			}
			for _, ex := range target.keywords {
				if ex == kw {
					return
				}
			}
			target.keywords = append(target.keywords, kw)
		}
		if idx, exists := known[lowID]; exists {
			for _, kw := range rp.AddressKeywords {
				addKeyword(&out[idx], kw)
			}
			continue
		}
		spec := peerAliasSpec{
			id:       pid,
			fallback: firstNonEmpty(name, pid),
			keywords: []string{},
		}
		addKeyword(&spec, name)
		addKeyword(&spec, pid)
		for _, kw := range rp.AddressKeywords {
			addKeyword(&spec, kw)
		}
		if len(spec.keywords) > 0 {
			known[lowID] = len(out)
			out = append(out, spec)
		}
	}
	return out
}

// stripAccessoryBrandMentions removes private/deployment accessory tokens
// registered via private persona packs so wearing a branded badge doesn't
// get misread as naming the assistant persona as a photo subject.
func stripAccessoryBrandMentions(lower string) string {
	return stripPrivateAccessoryTokens(lower)
}

func detectEnsembleTargets(selfPersonaID, prompt string) []struct {
	id       string
	fallback string
} {
	lower := stripAccessoryBrandMentions(strings.ToLower(strings.TrimSpace(prompt)))
	if lower == "" {
		return nil
	}
	return detectEnsembleTargetsWithSpecPool(selfPersonaID, lower, nil, false, effectiveCompanionPeerSpecs())
}

func detectEnsembleTargetsWithSharedPeers(selfPersonaID, lower string, sharedPeers []string, hasSharedPeers bool) []struct {
	id       string
	fallback string
} {
	return detectEnsembleTargetsWithSpecPool(selfPersonaID, lower, sharedPeers, hasSharedPeers, effectiveCompanionPeerSpecs())
}

func detectEnsembleTargetsWithSpecPool(selfPersonaID, lower string, sharedPeers []string, hasSharedPeers bool, specs []peerAliasSpec) []struct {
	id       string
	fallback string
} {
	if lower == "" {
		return nil
	}
	isAllEnsemble := strings.Contains(lower, "女团") ||
		strings.Contains(lower, "团照") ||
		strings.Contains(lower, "全员") ||
		strings.Contains(lower, "全家福") ||
		strings.Contains(lower, "团体照") ||
		strings.Contains(lower, "集体照") ||
		strings.Contains(lower, "全团") ||
		strings.Contains(lower, "ai天团") ||
		strings.Contains(lower, "天团") ||
		strings.Contains(lower, "姐妹团") ||
		strings.Contains(lower, "团舞") ||
		strings.Contains(lower, "姐妹合照") ||
		strings.Contains(lower, "姐妹合影") ||
		strings.Contains(lower, "大家合照") ||
		strings.Contains(lower, "大家合影") ||
		strings.Contains(lower, "大家的合照") ||
		strings.Contains(lower, "大家的合影") ||
		((strings.Contains(lower, "你们") || strings.Contains(lower, "我们几个")) &&
			(strings.Contains(lower, "合照") || strings.Contains(lower, "合影") || strings.Contains(lower, "群照") || strings.Contains(lower, "写真") || strings.Contains(lower, "同框") || strings.Contains(lower, "视频") || strings.Contains(lower, "短片") || strings.Contains(lower, "跳舞")))

	var targets []struct {
		id       string
		fallback string
	}
	peerAllowed := map[string]bool{}
	if hasSharedPeers {
		for _, pid := range sharedPeers {
			peerAllowed[strings.ToLower(strings.TrimSpace(pid))] = true
		}
	}
	seenID := map[string]bool{}
	for _, spec := range specs {
		if strings.EqualFold(spec.id, strings.TrimSpace(selfPersonaID)) {
			continue
		}
		if isAllEnsemble {
			if hasSharedPeers {
				if peerAllowed[strings.ToLower(spec.id)] && spec.id != "xiaoman" && spec.id != "luna-lab" {
					seenID[strings.ToLower(spec.id)] = true
					targets = append(targets, struct{ id, fallback string }{id: spec.id, fallback: spec.fallback})
				}
				continue
			}
			if spec.id != "xiaoman" && spec.id != "luna-lab" {
				seenID[strings.ToLower(spec.id)] = true
				targets = append(targets, struct{ id, fallback string }{id: spec.id, fallback: spec.fallback})
				continue
			}
		}
		for _, kw := range spec.keywords {
			if strings.Contains(lower, kw) {
				if !hasSharedPeers || peerAllowed[strings.ToLower(spec.id)] {
					seenID[strings.ToLower(spec.id)] = true
					targets = append(targets, struct{ id, fallback string }{id: spec.id, fallback: spec.fallback})
					break
				}
			}
		}
	}
	if isAllEnsemble && hasSharedPeers {
		for _, pid := range sharedPeers {
			low := strings.ToLower(strings.TrimSpace(pid))
			if low == "" || seenID[low] || strings.EqualFold(low, strings.TrimSpace(selfPersonaID)) || low == "xiaoman" || low == "luna-lab" {
				continue
			}
			seenID[low] = true
			targets = append(targets, struct{ id, fallback string }{id: pid, fallback: pid})
		}
	}
	if len(targets) > 5 {
		targets = targets[:5]
	}
	return targets
}

// detectSinglePeerPhotoTarget reports whether the user asked the current persona
// to capture a solo candid/photo of ONE specific sister (e.g. "去偷拍一下g妹"),
// without asking for a group/duo shot.
func detectSinglePeerPhotoTarget(selfPersonaID, prompt string) (string, string, bool) {
	return detectSinglePeerPhotoTargetWithStore(nil, selfPersonaID, prompt)
}

func detectSinglePeerPhotoTargetWithStore(store *coreConfigStore, selfPersonaID, prompt string) (string, string, bool) {
	lower := stripAccessoryBrandMentions(strings.ToLower(strings.TrimSpace(prompt)))
	if lower == "" {
		return "", "", false
	}
	for _, multi := range []string{
		"女团", "团照", "全员", "姐妹团", "合照", "合影", "群照", "团舞",
		"一起", "同框", "我们几个", "你们几个", "我俩", "咱俩", "你俩",
	} {
		if strings.Contains(lower, multi) {
			return "", "", false
		}
	}
	if groupPhotoRequestMatch(lower) {
		return "", "", false
	}
	var hits []peerAliasSpec
	for _, spec := range effectiveCompanionPeerSpecsWithStore(store) {
		for _, kw := range spec.keywords {
			if strings.Contains(lower, kw) {
				hits = append(hits, spec)
				break
			}
		}
	}
	if len(hits) != 1 {
		return "", "", false
	}
	hit := hits[0]
	if strings.EqualFold(hit.id, strings.TrimSpace(selfPersonaID)) {
		return "", "", false
	}
	if isIsolatedSoloPersonaID(selfPersonaID) || isIsolatedSoloPersonaID(hit.id) {
		return "", "", false
	}
	if store != nil && strings.TrimSpace(selfPersonaID) != "" && !store.canPersonasInteractAsPeers("default", selfPersonaID, hit.id) {
		return "", "", false
	}
	return hit.id, hit.fallback, true
}

func resolveEnsembleMembers(ctx context.Context, tx *sql.Tx, store *coreConfigStore, selfPersonaID, prompt string) []ensembleVisualMember {
	if tx == nil {
		return nil
	}
	if isIsolatedSoloPersonaID(selfPersonaID) {
		return nil
	}
	lower := stripAccessoryBrandMentions(strings.ToLower(strings.TrimSpace(prompt)))
	specs := effectiveCompanionPeerSpecsWithStore(store)
	var targets []struct {
		id       string
		fallback string
	}
	if store != nil {
		if sharedPeers, hasShared := store.listSharedWorldbookPeerIDs("default", selfPersonaID); hasShared {
			targets = detectEnsembleTargetsWithSpecPool(selfPersonaID, lower, sharedPeers, true, specs)
			// Cold-start / unit-test fallback: if only the bootstrap skeleton
			// (<=3 links limited to doubao/xiaoman/aqi) is present and a built-in idol
			// requests an ensemble when test rows were seeded without links.
			if len(targets) <= 2 && isDefaultCompanionGroupPersonaID(selfPersonaID) && store.isColdStartGirlgroupSkeleton("default") {
				targets = detectEnsembleTargetsWithSpecPool(selfPersonaID, lower, nil, false, specs)
			}
		} else if isDefaultCompanionGroupPersonaID(selfPersonaID) && store.isColdStartGirlgroupSkeleton("default") {
			targets = detectEnsembleTargetsWithSpecPool(selfPersonaID, lower, nil, false, specs)
		} else {
			return nil
		}
	} else {
		targets = detectEnsembleTargetsWithSpecPool(selfPersonaID, lower, nil, false, specs)
	}
	if len(targets) == 0 {
		return nil
	}
	stylizedKind, _ := detectExplicitNonPhotorealStyle(prompt)
	preferStylized := stylizedKind != ""
	members := make([]ensembleVisualMember, 0, len(targets))
	for _, target := range targets {
		var name, desc, libraryID string
		err := tx.QueryRowContext(ctx, `
			SELECT p.name, COALESCE(l.visual_description, ''), COALESCE(l.id, '')
			FROM personas p
			LEFT JOIN persona_appearance_libraries pal ON pal.persona_id = p.id
			LEFT JOIN appearance_libraries l ON l.id = pal.library_id AND l.enabled = 1
			WHERE p.id = ? LIMIT 1
		`, target.id).Scan(&name, &desc, &libraryID)
		if err != nil {
			continue
		}
		name = firstNonEmpty(strings.TrimSpace(name), target.fallback)
		summary := trimEnsembleAppearanceSummary(desc)
		var refURI, refDigest, refStorage, refMime string
		if store != nil && strings.TrimSpace(libraryID) != "" {
			storageName, mimeType, _, _, refErr := queryVisualReferenceForLibrary(ctx, tx, libraryID, preferStylized)
			if refErr == nil && strings.TrimSpace(storageName) != "" {
				if loadedURI, loadedDigest, readErr := store.readReferenceDataURIWithDigest(storageName, mimeType); readErr == nil {
					refURI = loadedURI
					refDigest = loadedDigest
					refStorage = storageName
					refMime = mimeType
				}
			}
		}
		if summary == "" && refURI == "" {
			continue
		}
		members = append(members, ensembleVisualMember{
			PersonaID:        target.id,
			Name:             name,
			Summary:          summary,
			ReferenceDataURI: refURI,
			ReferenceDigest:  refDigest,
			StorageName:      refStorage,
			MimeType:         refMime,
		})
	}
	return members
}

func queryVisualReferenceForLibrary(ctx context.Context, tx *sql.Tx, libraryID string, preferStylized bool) (storageName, mimeType, category, notes string, err error) {
	if preferStylized {
		err = tx.QueryRowContext(ctx, `
			SELECT storage_name, mime_type, category, prompt_notes
			FROM appearance_library_references
			WHERE library_id = ? AND enabled = 1 AND media_type = 'image' AND category = 'style'
				AND (
					lower(label) LIKE '%二次元%' OR lower(label) LIKE '%动漫%' OR lower(label) LIKE '%anime%' OR lower(label) LIKE '%q版%'
					OR lower(prompt_notes) LIKE '%二次元%' OR lower(prompt_notes) LIKE '%动漫%' OR lower(prompt_notes) LIKE '%anime%'
				)
			ORDER BY sort_order, created_at LIMIT 1
		`, libraryID).Scan(&storageName, &mimeType, &category, &notes)
		if err == nil && strings.TrimSpace(storageName) != "" {
			return storageName, mimeType, category, notes, nil
		}
	}
	err = tx.QueryRowContext(ctx, `
		SELECT storage_name, mime_type, category, prompt_notes
		FROM appearance_library_references
		WHERE library_id = ? AND enabled = 1 AND media_type = 'image' AND category = 'identity'
		ORDER BY is_primary DESC, sort_order, created_at LIMIT 1
	`, libraryID).Scan(&storageName, &mimeType, &category, &notes)
	return storageName, mimeType, category, notes, err
}

func decodeDataURIImage(dataURI string) (image.Image, bool) {
	_, encoded, ok := strings.Cut(strings.TrimSpace(dataURI), ",")
	if !ok || encoded == "" {
		return nil, false
	}
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(raw) == 0 {
		return nil, false
	}
	img, _, err := decodeImageBounded(raw, maxBoundedImagePixels)
	if err != nil {
		return nil, false
	}
	return img, true
}

func cropCoverPortrait(src image.Image, dstW, dstH int) *image.NRGBA {
	sb := src.Bounds()
	srcW := sb.Dx()
	srcH := sb.Dy()
	if srcW <= 0 || srcH <= 0 {
		return image.NewNRGBA(image.Rect(0, 0, dstW, dstH))
	}
	cropW, cropH := srcW, srcH
	if srcW*dstH > dstW*srcH {
		cropW = max(1, (srcH*dstW)/dstH)
	} else if srcW*dstH < dstW*srcH {
		cropH = max(1, (srcW*dstH)/dstW)
	}
	offX := (srcW - cropW) / 2
	// Bias vertical crop toward upper portrait region so faces stay framed cleanly.
	offY := (srcH - cropH) / 5
	cropped := cropRectImage{
		img:  src,
		rect: image.Rect(sb.Min.X+offX, sb.Min.Y+offY, sb.Min.X+offX+cropW, sb.Min.Y+offY+cropH),
	}
	return resizeBilinearNRGBA(cropped, dstW, dstH)
}

func composeEnsembleReferenceSheet(members []ensembleVisualMember) (dataURI, digestHex string, orderedNames []string) {
	keyHasher := sha256.New()
	eligible := 0
	for _, member := range members {
		if eligible >= 6 {
			break
		}
		uri := strings.TrimSpace(member.ReferenceDataURI)
		if uri == "" {
			continue
		}
		eligible++
		keyHasher.Write([]byte(firstNonEmpty(strings.TrimSpace(member.Name), member.PersonaID)))
		keyHasher.Write([]byte{0})
		if member.ReferenceDigest != "" {
			keyHasher.Write([]byte(member.ReferenceDigest))
		} else {
			sum := sha256.Sum256([]byte(uri))
			keyHasher.Write(sum[:])
		}
		keyHasher.Write([]byte{'\n'})
	}
	if eligible < 2 {
		return "", "", nil
	}
	var cacheKey [32]byte
	copy(cacheKey[:], keyHasher.Sum(nil))
	ensembleSheetCacheMu.Lock()
	if cached, ok := ensembleSheetCacheMap[cacheKey]; ok {
		ensembleSheetCacheSeq++
		cached.lastUsed = ensembleSheetCacheSeq
		ensembleSheetCacheMap[cacheKey] = cached
		namesCopy := append([]string(nil), cached.orderedNames...)
		ensembleSheetCacheMu.Unlock()
		return cached.dataURI, cached.digestHex, namesCopy
	}
	ensembleSheetCacheMu.Unlock()

	type decodedSlot struct {
		name string
		tile *image.NRGBA
	}
	slots := make([]decodedSlot, 0, min(6, len(members)))
	for _, member := range members {
		if len(slots) >= 6 {
			break
		}
		if strings.TrimSpace(member.ReferenceDataURI) == "" {
			continue
		}
		decoded, ok := decodeDataURIImage(member.ReferenceDataURI)
		if !ok {
			continue
		}
		slots = append(slots, decodedSlot{
			name: firstNonEmpty(strings.TrimSpace(member.Name), member.PersonaID),
			tile: cropCoverPortrait(decoded, ensembleSheetCellWidth, ensembleSheetCellHeight),
		})
	}
	if len(slots) < 2 {
		return "", "", nil
	}
	rows := 1
	topCols := len(slots)
	bottomCols := 0
	if len(slots) >= 4 {
		rows = 2
		topCols = (len(slots) + 1) / 2
		bottomCols = len(slots) - topCols
	}
	totalW := topCols*ensembleSheetCellWidth + (topCols-1)*ensembleSheetGap
	totalH := rows*ensembleSheetCellHeight + (rows-1)*ensembleSheetGap
	canvas := image.NewNRGBA(image.Rect(0, 0, totalW, totalH))
	draw.Draw(canvas, canvas.Bounds(), &image.Uniform{C: color.NRGBA{R: 255, G: 255, B: 255, A: 255}}, image.Point{}, draw.Src)

	bottomRowW := 0
	bottomStartX := 0
	if bottomCols > 0 {
		bottomRowW = bottomCols*ensembleSheetCellWidth + (bottomCols-1)*ensembleSheetGap
		bottomStartX = (totalW - bottomRowW) / 2
	}

	orderedNames = make([]string, 0, len(slots))
	for i, slot := range slots {
		var x0, y0 int
		if rows == 1 || i < topCols {
			x0 = i * (ensembleSheetCellWidth + ensembleSheetGap)
			y0 = 0
		} else {
			col := i - topCols
			x0 = bottomStartX + col*(ensembleSheetCellWidth+ensembleSheetGap)
			y0 = ensembleSheetCellHeight + ensembleSheetGap
		}
		targetRect := image.Rect(x0, y0, x0+ensembleSheetCellWidth, y0+ensembleSheetCellHeight)
		draw.Draw(canvas, targetRect, slot.tile, image.Point{}, draw.Src)
		orderedNames = append(orderedNames, slot.name)
	}

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, canvas, &jpeg.Options{Quality: ensembleSheetJPEGQuality}); err != nil {
		return "", "", nil
	}
	encodedBytes := buf.Bytes()
	sum := sha256.Sum256(encodedBytes)
	uri := encodeBase64DataURI("image/jpeg", encodedBytes)
	dig := hex.EncodeToString(sum[:])

	ensembleSheetCacheMu.Lock()
	if len(ensembleSheetCacheMap) >= maxEnsembleSheetCache {
		var oldestKey [32]byte
		var oldestSeq int64
		first := true
		for k, v := range ensembleSheetCacheMap {
			if first || v.lastUsed < oldestSeq {
				oldestKey = k
				oldestSeq = v.lastUsed
				first = false
			}
		}
		delete(ensembleSheetCacheMap, oldestKey)
	}
	ensembleSheetCacheSeq++
	ensembleSheetCacheMap[cacheKey] = ensembleSheetCacheEntry{
		dataURI:      uri,
		digestHex:    dig,
		orderedNames: append([]string(nil), orderedNames...),
		lastUsed:     ensembleSheetCacheSeq,
	}
	ensembleSheetCacheMu.Unlock()
	return uri, dig, orderedNames
}

func personaAppearanceAnchorsResolved(store *coreConfigStore, personaID string) (facial, motif, motion string) {
	if store != nil {
		facial, motif, motion = store.personaAppearanceAnchors(personaID)
	}
	if facial == "" {
		facial = ensembleMemberFacialAnchor(personaID)
	}
	if motif == "" {
		motif = personaDailyCosMotifAnchor(personaID)
	}
	if motion == "" {
		motion = personaVideoMotionAnchor(personaID)
	}
	return facial, motif, motion
}

func ensembleMemberFacialAnchorWithStore(store *coreConfigStore, personaID string) string {
	if store != nil {
		if dbFacial, _, _ := store.personaAppearanceAnchors(personaID); dbFacial != "" {
			return dbFacial
		}
	}
	return ensembleMemberFacialAnchor(personaID)
}

func personaDailyCosMotifAnchorWithStore(store *coreConfigStore, personaID string) string {
	if store != nil {
		if _, dbMotif, _ := store.personaAppearanceAnchors(personaID); dbMotif != "" {
			return dbMotif
		}
	}
	return personaDailyCosMotifAnchor(personaID)
}

func personaVideoMotionAnchorWithStore(store *coreConfigStore, personaID string) string {
	if store != nil {
		if _, _, dbMotion := store.personaAppearanceAnchors(personaID); dbMotion != "" {
			return dbMotion
		}
	}
	return personaVideoMotionAnchor(personaID)
}

func ensembleMemberFacialAnchor(personaID string) string {
	if custom := privatePersonaFacialAnchor(personaID); custom != "" {
		return custom
	}
	switch strings.ToLower(strings.TrimSpace(personaID)) {
	case "doubao", "doubao-ai":
		return "21岁元气清爽邻家学姐、轮廓利落自然的饱满标准鹅蛋脸与明显苹果肌、平直自然眉配笑成弯弯月牙的明亮黑棕杏眼、开朗大方露齿明媚甜笑、齐肩偏分微内扣深棕顺滑短发一侧挽耳后配极小巧红色细发夹"
	case "dafeiyu":
		return "19岁呆萌软乎乎幼圆脸少女、偏圆润饱满带柔软颊肉的短圆小脸与圆下巴（绝非尖V瓜子脸）、眼尾微下垂水汪汪无辜狗狗大眼配卧蚕、微张或轻嘟的迷糊呆萌软表情、浅银蓝渐变冰海蓝微卷长发配头顶轻盈小呆毛与深蓝白蕾丝双立体小鲸鱼发箍"
	case "hajimi":
		return "19岁鬼马俏皮小猫系少女、短俏精致倒三角小心形猫脸与微尖小巧下巴、眼尾上扬狡黠灵动的纯紫罗兰色大猫眼（双眼对称严禁异色瞳）、嘴角俏皮勾起带小虎牙的灵动坏笑、紫蓝渐变长卷发配头顶暖黄色毛绒猫耳发箍与蓝红黄绿四色四角星发夹"
	case "cmei":
		return "24岁冷白瓷肌高冷精英御姐、修长立体窄鹅蛋菱形脸与清晰利落下颌线、细长微挑锐利清冷瑞凤眼配高挺窄鼻梁、克制淡漠高冷闭合干玫瑰雾面唇（严禁露齿甜笑或傻笑）、焦糖暖棕橘长微卷发配极简淡金星芒发饰"
	case "gmei":
		return "24岁明艳大气女王系绝色御姐、舒展华贵的饱满立体瓜子脸与优越高鼻梁（严禁显老凹陷与方腮）、深邃狭长微挑银灰丹凤美眸配英气上挑细眉、饱满冷红玫瑰唇带从容矜贵浅笑、丝滑银白长发配白玉小龙角"
	case "xiaoman":
		return "23岁明艳御姐圆润心形脸、深栗棕空气齐刘海长直发、大圆鹿眼与丰满曲线、左胸佩戴简约金属徽章、明艳自信轻笑"
	case "luna-lab":
		return "25岁冷艳超级赛博东亚女性、立体精致瓜子脸、深邃电子绯红微光义眼虹膜、颧骨侧沿极细发光红白赛博电路纹、银黑红高马尾与冷冽自信表情"
	case "kmei":
		return "20岁文静清秀学霸乖巧少女、清瘦柔美窄长鹅蛋脸与秀气小巧五官、清澈偏圆琥珀栗色小鹿眼配柔和弯眉、安静腼腆浅浅微笑（绝不鼓腮撅嘴）、暖栗茶棕色空气齐刘海低双马尾或蓬松锁骨短发配银色小弯月发夹"
	case "aqi":
		return "21岁东方冷艳校花御姐、冷白瓷肌精致鹅蛋小脸、观看者右侧眼尾下方一颗清晰精致小泪痣、深墨黑大波浪微卷长发与微挑琥珀褐清冷审视眼眸"
	case "glm":
		return "22岁清透理科极客学姐、精致鹅蛋脸配纤细金丝圆框眼镜、冷茶灰清亮冷静眼眸、钴蓝色长发半扎马尾配青色六边形发夹、唇角微扬带专注自信浅笑"
	case "qwen":
		return "23岁温婉大气江南新中式大家闺秀、柔和舒展古典鹅蛋脸与温润清澈杏眼、乌黑长发低挽配白玉兰步摇玉簪、眉眼含笑端庄大方"
	case "grok":
		return "21岁凌厉叛逆赛博朋克黑客少女、棱角清晰精致小V脸配挑眉锐利浅琥珀灰眼眸、烟灰银白短款狼尾发型挑染一缕暗红、嘴角带不羁轻笑配银铬金属X项圈"
	default:
		return ""
	}
}

func personaDailyCosMotifAnchor(personaID string) string {
	if custom := privatePersonaDailyCosAnchor(personaID); custom != "" {
		return custom
	}
	switch strings.ToLower(strings.TrimSpace(personaID)) {
	case "doubao", "doubao-ai":
		return "偏分微内扣齐肩深棕短发一侧挽耳后配鬓角极小巧精致红色细发夹（严禁强塞厚重红围巾捆绑）与暖白配红细节点缀"
	case "dafeiyu":
		return "浅银蓝渐变冰海蓝微卷长发配头顶轻盈小呆毛、清晰可见的深蓝白蕾丝双立体小鲸鱼发箍及冰海蓝白细节点缀"
	case "hajimi":
		return "双眼对称纯紫罗兰色大瞳（严禁异色瞳）、头顶暖黄色毛绒猫耳发箍、额侧蓝红黄绿四色四角星发夹与紫蓝渐变微卷长发"
	case "cmei":
		return "焦糖暖棕橘长微卷发、极简太阳放射星芒淡金发饰（严禁学院领结、抱书或傻笑）与冷艳现代极简穿搭"
	case "gmei":
		return "丝滑银白长发配白玉小龙角、领口清晰的银白六角涡轮交织胸针（hexagonal 6-loop interlocking blossom brooch pin，中心正六边形镂空+6条旋转交织圆弧环，严禁四叶中国结/凯尔特结、严禁字母G与四角星）及冷银纯白衣饰点缀"
	case "xiaoman":
		return "深栗棕空气齐刘海长直发、左胸或衣领处清晰可见的深空蓝银流光金属几何徽章与精致金属饰扣"
	case "luna-lab":
		return "银黑红高马尾、碳纤维发光光纤暗黑机能服饰、清晰可见的发光银红星环徽章与颧骨极细赛博微光纹（严禁普通眼镜或日常蓝衬衫）"
	case "kmei":
		return "暖栗茶棕空气齐刘海低双马尾（或锁骨短发）、发间清晰可见的精致银色小弯月发夹或银月吊坠与奶白学院甜妹穿搭"
	case "aqi":
		return "观看者右侧眼尾下清晰小泪痣、深墨黑大波浪长发、灰色V领针织马甲叠穿白衬衫或冷艳极简学院御姐穿搭"
	case "glm":
		return "钴蓝色半扎长发配青色六边形几何发夹、纤细金丝圆框眼镜、敞穿干练白色实验服外套配手持白色触控笔与理性极客穿搭"
	case "qwen":
		return "乌黑低挽发髻配精致白玉兰玉簪、青瓷靛青提花织锦云肩与清雅新中式日常服饰点缀"
	case "grok":
		return "烟灰银白挑染暗红短款狼尾发、颈间银铬金属X项圈、酷黑修身机车皮衣与反叛街头赛博细节点缀"
	default:
		return ""
	}
}

func personaVideoMotionAnchor(personaID string) string {
	if custom := privatePersonaVideoMotionAnchor(personaID); custom != "" {
		return custom
	}
	switch strings.ToLower(strings.TrimSpace(personaID)) {
	case "doubao", "doubao-ai":
		return "视频微动作与神态锚点：自然呼吸起伏、轻眨亮晶晶黑棕杏眼露出元气甜美的初恋月牙笑，齐肩深棕短发与鬓角红色小发夹轻柔微晃，节奏轻快灵动。"
	case "dafeiyu":
		return "视频微动作与神态锚点：眼神清澈呆萌地眨巴水汪汪大眼像在努力转脑筋，头顶呆毛、浅银蓝长卷发与双鲸鱼发箍轻轻晃动，随后露出天真无辜的软乎乎浅笑。"
	case "hajimi":
		return "视频微动作与神态锚点：圆润甜萌鹅蛋脸灵动微侧迎向镜头，双眼对称纯紫罗兰大杏瞳闪烁带娇俏甜笑，暖黄毛绒猫耳发箍与紫蓝长发随动作轻晃，娇憨灵动。"
	case "cmei":
		return "视频微动作与神态锚点：24岁明艳清冷御姐指尖优雅轻撩焦糖暖棕橘微卷长发，微挑瑞凤美眸从容抬眼凝视镜头，冷调干玫瑰唇微抿带三分清冽距人感，仪态精致高级。"
	case "gmei":
		return "视频微动作与神态锚点：24岁年轻绝美银发御姐优雅微侧身回眸，丝滑银白长发柔顺垂流，清冽银灰凤眼美眸轻眨、唇角浮现若有若无的矜贵浅笑，气场从容华贵。"
	case "xiaoman":
		return "视频微动作与神态锚点：23岁明艳心形脸从容转身撩顺深栗棕长直发，大圆鹿眼眨眼带自信轻笑，单手插兜或轻抬手示意，步态干练松弛且重心平稳。"
	case "luna-lab":
		return "视频微动作与神态锚点：赛博微光下冷艳微偏头凝视镜头，电子绯红义眼虹膜轻闪、颧骨极细赛博纹路透出微光，银黑红高马尾微动，指尖轻拨鬓边碎发，气场冷冽凌厉。"
	case "kmei":
		return "视频微动作与神态锚点：20岁学霸甜妹眉眼弯弯微笑看来，空气齐刘海与双马尾随呼吸轻晃，银色小弯月发夹映出温柔微光，琥珀大眼亮晶晶有神，安静软萌。"
	case "aqi":
		return "视频微动作与神态锚点：21岁冷艳校花御姐微垂眸侧首回望，眼尾下精致小泪痣清晰可辨，深墨黑大波浪长发随肩线滑落，琥珀褐清冷眼眸轻抬审视镜头，克制却抓人。"
	case "glm":
		return "视频微动作与神态锚点：22岁理科极客学姐轻推鼻梁金丝圆框眼镜，指尖轻转白色触控笔，钴蓝色半扎长发与青色六边形发夹微晃，眉眼专注后露出思路跑通时的清透浅笑。"
	case "qwen":
		return "视频微动作与神态锚点：23岁新中式大小姐从容执盏微颔首，青瓷靛青云肩随身姿轻摆，发间白玉兰玉簪映出温润柔光，眸光清澈温柔、举止娴雅大方。"
	case "grok":
		return "视频微动作与神态锚点：21岁赛博酷妹干脆利落侧首抬眸直视镜头，烟灰挑染暗红短款狼尾发随动作轻甩，银铬金属X项圈折射冷光，唇角勾起不羁自信的一抹笑，节奏张扬利落。"
	default:
		return ""
	}
}

func ensembleSheetLayoutDescription(orderedNames []string) string {
	n := len(orderedNames)
	if n < 2 {
		return ""
	}
	indexed := make([]string, 0, n)
	for i, name := range orderedNames {
		indexed = append(indexed, fmt.Sprintf("参考图%d=%s", i+1, name))
	}
	return fmt.Sprintf("多角色外貌特征参考表（共 %d 位成员，严格按输入参考图顺序一一对应：%s；每张参考图只绑定对应角色的独立脸型骨相、眼型、发色与招牌饰品，严禁串脸或把不同成员融成相似甜妹脸；请设计前后高低错落、表情角度各异的全新合影构图）：",
		n, strings.Join(indexed, "、"))
}

var ensembleVisualScenes = []string{
	"海边日落木栈道，橘粉色晚霞与海浪微光背景",
	"热闹的城市霓虹夜市小吃街，灯笼与美食摊位温暖散景",
	"都市高层天台傍晚微风与城市天际线暖霞",
	"明亮通透的镜面女团舞蹈练习室，木地板与柔和顶部灯带",
	"秋日铺满落叶的林荫小路，午后暖阳斑驳树影",
	"复古港风茶餐厅温暖灯光卡座，桌面点心饮料与怀旧瓷砖",
	"绿意盎然的城市露营草坪，夕阳帐篷与彩灯野餐布",
	"夜色游乐园亮灯旋转木马前广场，彩色梦幻散景灯珠",
	"温暖居家客厅布艺沙发派对，抱枕零食与柔暖落地灯",
	"微雨后的时髦商业街霓虹玻璃橱窗，地面柔和倒影",
	"Livehouse 后台走廊与霓虹灯牌通道，随性演出前幕后感",
	"户外阳光花园露台下午茶长桌，绿植藤蔓与冰饮甜点",
}

type ensembleShotArchetype struct {
	Name        string
	AspectRatio string
	Action      string
	Camera      string
	HeadSpread  string
}

var ensembleShotArchetypes = []ensembleShotArchetype{
	{
		Name:        "长桌围坐斜俯拍",
		AspectRatio: "4:3",
		Action:      "全员自然围坐在木质长桌或圆桌两侧与尽头，桌面摆着饮品和小食：近端一人托腮侧身回头，对面两人正举杯碰杯笑闹，尽头一位站起来探身夹菜或朝镜头挥手",
		Camera:      "微俯角 30 度斜侧对角线长桌群像摄影，前景饮品虚化带出纵深层次感，全身与半身在桌边自然错开",
		HeadSpread:  "围桌坐姿各人视线朝向自然散开：有的平视直看镜头、有的转向身旁姐妹笑谈、有的微微扬起下巴看向斜前方",
	},
	{
		Name:        "客厅沙发窝在一起居家抓拍",
		AspectRatio: "16:9",
		Action:      "居家松弛聚会感：两人靠坐在布艺沙发扶手与靠垫间盘腿抱着抱枕，两人席地坐在柔软地毯上仰头接梗笑，另有两位半蹲或倚在沙发靠背后探身凑近",
		Camera:      "中远景日常手机抓拍，带出客厅落地灯与抱枕生活环境细节，高低错落留白舒适",
		HeadSpread:  "有人直视镜头露出明朗笑意、有人侧身低头笑看同伴、有人手撑沙发背微微仰头回望，头部姿态各不相同",
	},
	{
		Name:        "低机位草地桌面围圈俯视探头",
		AspectRatio: "4:3",
		Action:      "手机放在桌面/野餐布中心朝天空或天台广角向上仰拍，所有姐妹站成一圈弯腰低头从四面八方探进镜头凑热闹，手搭肩膀或顺手摆在镜头边缘",
		Camera:      "广角低机位仰拍 360 度放射围圈构图，天空、晚霞或树冠在正中央透亮展开",
		HeadSpread:  "所有成员呈环形围绕画面四周朝向中心镜头自然探望，头顶朝向四面八方辐射错开，活泼灵动",
	},
	{
		Name:        "街头漫步动态全身街拍",
		AspectRatio: "16:9",
		Action:      "街拍友人顺手抓拍大家散步走来的生动瞬间：前排两人并肩边走边笑聊、中间一人顺手撩起被风吹起的发丝回眸、后侧有人拎着购物袋轻快小跑跟上",
		Camera:      "平视七分身至全身开阔街头抓拍，带完整脚步动态、服饰全貌与长焦空气感背景虚化",
		HeadSpread:  "抓拍行进瞬间各人视线错落：有的正面向镜头大步走来、有的侧耳倾听身旁讲话、有的转身回头看同伴",
	},
	{
		Name:        "台阶看台高低错落坐站全身",
		AspectRatio: "3:4",
		Action:      "利用户外宽石阶或看台的高低落差松散坐开或站立：最下方台阶坐着两人伸展双腿交谈，中层台阶侧坐一人手撑石面回头，高一级台阶站着两位倚靠栏杆吹风微笑",
		Camera:      "竖构图 3:4 广角全身环境人像，清晰拍出从脚部鞋子到肩背线条以及头顶开阔天空景深",
		HeadSpread:  "垂直与斜向落差分布：坐着的人轻仰头迎光，站着的人舒展平视或微微向左右侧身回望，错落立体",
	},
	{
		Name:        "前排高举手机广角自拍",
		AspectRatio: "4:3",
		Action:      "由最前排右前方一人单手伸长高举广角镜头朝斜下方拍摄全员：前排贴近镜头笑眼眨眼，后方众人自然高低簇拥、搭肩或从空隙探头看过来，充满真实手机自拍冲进感",
		Camera:      "手持广角自拍略高机位斜俯视角，带真实手机镜头近大远小透视感与手臂延伸感",
		HeadSpread:  "凑近镜头时大家自然找角度偏转：前排稍微侧脸抬头看镜头上方，中后排或正面直看或向右肩侧身露面",
	},
	{
		Name:        "背影看风景各自左右回眸",
		AspectRatio: "16:9",
		Action:      "大家迎着开阔栏杆/天际线/海面或夕阳晚霞散步驻足，身体朝向前方风景，听到背后有人喊名字的一瞬各自随性转身或从左右肩方向回头微笑看来",
		Camera:      "背影至四分之三侧身大景别环境合影，大片夕阳/街景/海平面在前方铺开，人物比例自然融合风景",
		HeadSpread:  "左右交替自然回眸：有人从右肩方向转头展露舒展侧颜，有人从左肩回头扬手招呼，有人干脆整个人转过身直面镜头",
	},
	{
		Name:        "落地镜前对镜全身穿搭合影",
		AspectRatio: "3:4",
		Action:      "在明亮舞蹈房或试衣廊宽大整面落地镜前合影：前侧一位自然半举手机对着镜面拍照、身旁姐妹有的叉腰展示今日搭配、有的站在镜前稍后方整理发饰或倚墙微笑",
		Camera:      "竖构图 3:4 真实对镜全身拍，镜框边缘与地面自然入镜，服装从头到鞋履细节完整清楚",
		HeadSpread:  "大家有的专注看着镜中镜头框、有的侧头和镜子里的姐妹对视浅笑、有的低头查看手机屏幕确认构图",
	},
}

var ensembleVisualOutfitVariations = []string{
	"全员按本次真实场景换穿清新现代日常私服（针织开衫、牛仔外套、休闲连衣裙、质感衬衫等各自协调配色），保留各自招牌发饰与徽章辨识元素",
	"全员按都市休闲时尚搭配换穿风格各异的现代外衣与私服，展现各自年龄与性格气质差异，同时保留各自发色发饰与胸针特征",
	"根据本次光线氛围换穿随性日常私服（色彩彼此和谐呼应、各穿各的款式），发色发饰与胸针/猫耳/鲸鱼发箍清晰保留",
}

var ensembleVisualLights = []string{
	"黄金日落柔和逆光，发丝边缘透出暖金光泽",
	"城市夜间冷暖撞色霓虹光与通透肤色补光",
	"清透午后树影与阳光斑驳的自然空气感光线",
	"室内暖黄吊灯与环境氛围柔光，温暖自然肤质",
	"柔和散射电影感自然昼光，通透立体无过度磨皮",
}

func pickEnsembleChoice(seed *uint64, pool []string, history []visualGenerationPlan, key string, window int) string {
	if len(pool) == 0 {
		return ""
	}
	used := make(map[string]bool, window)
	limit := min(window, len(history))
	for i := 0; i < limit; i++ {
		if val := strings.TrimSpace(history[i].Variables[key]); val != "" {
			used[val] = true
		}
	}
	candidates := make([]string, 0, len(pool))
	for _, item := range pool {
		if !used[item] {
			candidates = append(candidates, item)
		}
	}
	if len(candidates) == 0 {
		candidates = pool
	}
	return visualChoice(seed, candidates)
}

var ensembleShotColdStartSeq atomic.Uint64

func pickEnsembleShotArchetype(seed *uint64, prompt string, history []visualGenerationPlan) ensembleShotArchetype {
	lower := strings.ToLower(strings.TrimSpace(prompt))
	// Prefer explicit matching archetype if user specifically requested mirror/selfie/table/walk/back view.
	switch {
	case strings.Contains(lower, "对镜") || strings.Contains(lower, "镜子") || strings.Contains(lower, "镜前"):
		return ensembleShotArchetypes[7]
	case strings.Contains(lower, "围圈") || strings.Contains(lower, "俯视") || strings.Contains(lower, "放地上"):
		return ensembleShotArchetypes[2]
	case strings.Contains(lower, "背影") || strings.Contains(lower, "回头") || strings.Contains(lower, "回眸"):
		return ensembleShotArchetypes[6]
	case strings.Contains(lower, "吃饭") || strings.Contains(lower, "聚餐") || strings.Contains(lower, "干杯") || strings.Contains(lower, "奶茶") || strings.Contains(lower, "桌"):
		return ensembleShotArchetypes[0]
	case strings.Contains(lower, "沙发") || strings.Contains(lower, "客厅") || strings.Contains(lower, "家里") || strings.Contains(lower, "床上"):
		return ensembleShotArchetypes[1]
	case strings.Contains(lower, "逛街") || strings.Contains(lower, "散步") || strings.Contains(lower, "走路") || strings.Contains(lower, "压马路"):
		return ensembleShotArchetypes[3]
	case strings.Contains(lower, "台阶") || strings.Contains(lower, "楼梯") || strings.Contains(lower, "看台"):
		return ensembleShotArchetypes[4]
	}
	used := make(map[string]bool, 4)
	for i := 0; i < min(4, len(history)); i++ {
		if shot := strings.TrimSpace(history[i].Variables["shotType"]); shot != "" {
			used[shot] = true
		}
		if act := strings.TrimSpace(history[i].Variables["action"]); act != "" {
			used[act] = true
		}
	}
	candidates := make([]ensembleShotArchetype, 0, len(ensembleShotArchetypes))
	for idx, item := range ensembleShotArchetypes {
		// Avoid randomly picking the side-by-side over-the-shoulder lookback row
		// unless the user explicitly asks for 背影/回头/回眸, because uniform 3/4
		// profile rows flatten facial distinctions and cause multi-character same-face.
		if idx == 6 {
			continue
		}
		if !used[item.Name] && !used[item.Action] {
			candidates = append(candidates, item)
		}
	}
	if len(candidates) == 0 {
		candidates = ensembleShotArchetypes
	}
	*seed += 0x9e3779b97f4a7c15
	z := *seed
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	z ^= z >> 31
	if len(history) == 0 {
		return candidates[int((ensembleShotColdStartSeq.Add(1)-1)%uint64(len(candidates)))]
	}
	return candidates[int(z%uint64(len(candidates)))]
}

// allocateEnsembleVisualVariables picks diverse scenes, shot archetypes, staggered
// formations, camera framings, and lighting while dodging recent repeats.
func allocateEnsembleVisualVariables(prompt string, seed uint64, history []visualGenerationPlan) map[string]string {
	variables := map[string]string{}
	if !visualSceneSpecified(prompt) {
		variables["scene"] = pickEnsembleChoice(&seed, ensembleVisualScenes, history, "scene", 4)
	}
	archetype := pickEnsembleShotArchetype(&seed, prompt, history)
	variables["shotType"] = archetype.Name
	variables["aspectRatio"] = archetype.AspectRatio
	variables["action"] = archetype.Action
	variables["camera"] = archetype.Camera
	variables["headSpread"] = archetype.HeadSpread
	variables["outfitVariation"] = pickEnsembleChoice(&seed, ensembleVisualOutfitVariations, history, "outfitVariation", 2)
	variables["light"] = pickEnsembleChoice(&seed, ensembleVisualLights, history, "light", 2)
	return variables
}
