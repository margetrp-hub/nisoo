package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"log"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

type visualGenerationPlan struct {
	Version            int                  `json:"version"`
	OperationID        string               `json:"operationId"`
	MediaType          string               `json:"mediaType"`
	Attempt            int                  `json:"attempt"`
	PersonaID          string               `json:"personaId,omitempty"`
	AppearanceID       string               `json:"appearanceId,omitempty"`
	AppearanceRevision string               `json:"appearanceRevision,omitempty"`
	BindingRevision    string               `json:"bindingRevision,omitempty"`
	ReferenceDigest    string               `json:"referenceDigest,omitempty"`
	Reference          string               `json:"-"`
	EnsembleReferences []string             `json:"-"`
	Seed               uint64               `json:"seed"`
	UserPrompt         string               `json:"userPrompt"`
	Identity           string               `json:"identity,omitempty"`
	OutfitLength       string               `json:"outfitLength,omitempty"`
	StylePrompt        string               `json:"stylePrompt,omitempty"`
	Style              *visualStyleDefaults `json:"style,omitempty"`
	EnsembleMembers    []string             `json:"ensembleMembers,omitempty"`
	SubjectPersonaID   string               `json:"subjectPersonaId,omitempty"`
	SubjectName        string               `json:"subjectName,omitempty"`
	PhotographerName   string               `json:"photographerName,omitempty"`
	DailyMotifAnchor   string               `json:"dailyMotifAnchor,omitempty"`
	VideoMotionAnchor  string               `json:"videoMotionAnchor,omitempty"`
	MusePromptSlug     string               `json:"musePromptSlug,omitempty"`
	NSFWLevel          string               `json:"nsfwLevel,omitempty"`
	Variables          map[string]string    `json:"variables"`
	Prompt             string               `json:"prompt"`
	CreatedAt          string               `json:"createdAt"`
}

type visualEnsembleRefKey struct {
	StorageName string `json:"storageName"`
	MimeType    string `json:"mimeType"`
}

type visualAppearanceSnapshot struct {
	UserPrompt       string                 `json:"userPrompt"`
	PersonaID        string                 `json:"personaId,omitempty"`
	AppearanceID     string                 `json:"appearanceId"`
	Revision         string                 `json:"revision"`
	BindingRevision  string                 `json:"bindingRevision"`
	ReferenceDigest  string                 `json:"referenceDigest"`
	Reference        string                 `json:"reference"`
	EnsembleRefKeys  []visualEnsembleRefKey `json:"ensembleRefKeys,omitempty"`
	EnsembleRefs     []string               `json:"-"`
	Identity         string                 `json:"identity"`
	OutfitLength     string                 `json:"outfitLength"`
	StylePrompt      string                 `json:"stylePrompt,omitempty"`
	Style            *visualStyleDefaults   `json:"style,omitempty"`
	EnsembleMembers  []string               `json:"ensembleMembers,omitempty"`
	SubjectPersonaID string                 `json:"subjectPersonaId,omitempty"`
	SubjectName      string                 `json:"subjectName,omitempty"`
	PhotographerName string                 `json:"photographerName,omitempty"`
}

// Serialize only plan allocation per appearance library, never provider execution
// or slow LLM storyboard drafting. Concurrent requests for one library still see
// each other's newly allocated variation.
var (
	visualPlanStripes [32]sync.Mutex
	visualCosWordRe   = regexp.MustCompile(`(?i)\bcos\b`)

	visualClothingReplacer   = strings.NewReplacer("裙子", "", "鞋子", "", "穿搭", "")
	visualContinuityReplacer = strings.NewReplacer("同一件衣服", "", "同一套衣服", "", "同一套", "", "衣服不换", "", "不换衣服", "")
	visualStylizedReplacer   = strings.NewReplacer(
		"超高颜值成年中国真人美少女实拍摄影，绝无3D建模感或动漫感。", "",
		"绝无3D建模感或动漫感。", "",
		"绝无3D建模感或动漫感", "",
		"现实手机摄影、真实肤质和细小发丝。", "",
		"真实手机摄影、自然肤质和合理物理比例。", "",
		"真实手机摄影、自然环境光、真实皮肤纹理和合理物理比例。", "",
		"实时自拍完全自由变换日常真实生活场景。", "",
		"日常随情境自由切换真实生活场景。", "",
		"中国真人美少女", "美少女",
		"真人化造型", "标志造型",
		"真人摄影", "角色造型",
		"实拍摄影", "",
		"真实皮肤纹理", "",
		"自然肤质", "",
	)
)

func visualPlanStripeMutex(key string) *sync.Mutex {
	h := fnv.New32a()
	_, _ = h.Write([]byte(key))
	return &visualPlanStripes[h.Sum32()%uint32(len(visualPlanStripes))]
}

func (a *AgentRuntime) hydrateSnapshotEnsembleRefs(snapshot *visualAppearanceSnapshot) {
	if snapshot == nil || len(snapshot.EnsembleRefs) > 0 || len(snapshot.EnsembleRefKeys) == 0 || a == nil || a.configStore == nil {
		return
	}
	refs := make([]string, 0, len(snapshot.EnsembleRefKeys))
	for _, key := range snapshot.EnsembleRefKeys {
		if strings.TrimSpace(key.StorageName) == "" {
			continue
		}
		if uri, _, err := a.configStore.readReferenceDataURIWithDigest(key.StorageName, key.MimeType); err == nil && uri != "" {
			refs = append(refs, uri)
		}
	}
	if len(refs) > 0 {
		snapshot.EnsembleRefs = refs
	}
}

func visualOperationID(run runRecord, kind, prompt string) string {
	signature := run.ID + "\x00" + kind
	if strings.TrimSpace(run.ID) == "" {
		signature += "\x00" + strings.TrimSpace(prompt)
	}
	digest := sha256.Sum256([]byte(signature))
	return "visual-" + hex.EncodeToString(digest[:16])
}

func visualPlanName(libraryID string) string {
	digest := sha256.Sum256([]byte(libraryID))
	return "visual_plan:" + hex.EncodeToString(digest[:12])
}

func (a *AgentRuntime) readVisualRecord(ctx context.Context, id string, target any) (bool, error) {
	var ciphertext []byte
	err := a.db.QueryRowContext(ctx, "SELECT output_cipher FROM agent_task_steps WHERE id = ? AND status = 'succeeded'", id).Scan(&ciphertext)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	plain, err := a.decrypt(ciphertext)
	if err != nil {
		return false, err
	}
	return true, json.Unmarshal(plain, target)
}

func (a *AgentRuntime) writeVisualRecord(run runRecord, name string, attempt int, input, output any) error {
	id, err := a.beginTaskStep(run.ID, "", "tool", name, attempt, input)
	if err != nil {
		return err
	}
	return a.finishTaskStep(id, "succeeded", "", output)
}

func (a *AgentRuntime) resolveVisualAppearance(ctx context.Context, run runRecord, prompt, kind string) (visualAppearanceSnapshot, error) {
	var snapshot visualAppearanceSnapshot
	if a == nil || a.configStore == nil {
		return snapshot, nil
	}
	intentText := strings.TrimSpace(prompt)
	if a.db != nil && strings.TrimSpace(run.ID) != "" {
		if intent, found, intentErr := a.taskIntentForRun(ctx, run.ID); intentErr == nil && found {
			if canonical := strings.TrimSpace(intent.prompt()); canonical != "" {
				if intentText == "" {
					intentText = canonical
				} else if canonical != intentText {
					intentText = canonical + "\n" + intentText
				}
			}
		}
	}
	if kind == "image" && !personaVisualImageRequest(run, intentText) {
		if _, _, matched := detectSinglePeerPhotoTargetWithStore(a.configStore, strings.TrimSpace(run.PersonaID), intentText); !matched {
			return snapshot, nil
		}
	}
	resolvedID := strings.TrimSpace(run.PersonaID)
	if resolvedID == "" {
		config, err := a.configStore.runtimeConfig()
		if err != nil {
			return snapshot, err
		}
		if config.ActivePersonaID != nil {
			resolvedID = strings.TrimSpace(*config.ActivePersonaID)
		}
	}
	if resolvedID == "" {
		return snapshot, nil
	}
	appearancePersonaID := resolvedID
	if kind == "image" || (kind == "video" && personaVisualVideoRequest(run, intentText)) {
		if targetID, targetName, isSinglePeer := detectSinglePeerPhotoTargetWithStore(a.configStore, resolvedID, intentText); isSinglePeer {
			appearancePersonaID = targetID
			snapshot.SubjectPersonaID = targetID
			snapshot.SubjectName = targetName
		}
	}
	snapshot.PersonaID = appearancePersonaID
	profile, err := a.configStore.effectivePersonaRuntimeProfile(appearancePersonaID, run.AgentInstanceID)
	if err != nil {
		return snapshot, err
	}
	snapshot.StylePrompt = strings.TrimSpace(profile.VisualPromptOverride)
	snapshot.Style, err = normalizeVisualStyleDefaults(profile.VisualStyle)
	if err != nil {
		return snapshot, err
	}
	tx, err := a.configStore.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return snapshot, err
	}
	defer tx.Rollback()
	if snapshot.SubjectPersonaID != "" {
		var dbSelfName, dbSubjectName string
		if tx.QueryRowContext(ctx, `SELECT name FROM personas WHERE id = ? LIMIT 1`, resolvedID).Scan(&dbSelfName) == nil && strings.TrimSpace(dbSelfName) != "" {
			snapshot.PhotographerName = strings.TrimSpace(dbSelfName)
		} else {
			snapshot.PhotographerName = resolvedID
		}
		if tx.QueryRowContext(ctx, `SELECT name FROM personas WHERE id = ? LIMIT 1`, appearancePersonaID).Scan(&dbSubjectName) == nil && strings.TrimSpace(dbSubjectName) != "" {
			snapshot.SubjectName = strings.TrimSpace(dbSubjectName)
		}
	}
	var enabled bool
	err = tx.QueryRowContext(ctx, `SELECT l.id, l.updated_at, pal.updated_at, l.visual_description,
		l.outfit_length, l.enabled FROM persona_appearance_libraries pal
		JOIN appearance_libraries l ON l.id = pal.library_id WHERE pal.persona_id = ?`, appearancePersonaID).Scan(
		&snapshot.AppearanceID, &snapshot.Revision, &snapshot.BindingRevision, &snapshot.Identity,
		&snapshot.OutfitLength, &enabled)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !enabled) {
		return snapshot, errors.New("selected appearance library is unavailable; select an enabled library with an identity reference")
	}
	if err != nil {
		return snapshot, err
	}
	stylizedKind, _ := detectExplicitNonPhotorealStyle(intentText)
	preferStylized := stylizedKind != ""
	storageName, mimeType, category, notes, err := queryVisualReferenceForLibrary(ctx, tx, snapshot.AppearanceID, preferStylized)
	if errors.Is(err, sql.ErrNoRows) {
		return snapshot, errors.New("selected appearance library has no usable identity reference; generation was not submitted")
	}
	if err != nil {
		return snapshot, err
	}
	snapshot.Reference, snapshot.ReferenceDigest, err = a.configStore.readReferenceDataURIWithDigest(storageName, mimeType)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			log.Printf("visual_plan: appearance reference missing on disk (persona=%s library=%s storage=%s)", resolvedID, snapshot.AppearanceID, storageName)
		}
		return snapshot, fmt.Errorf("selected appearance reference could not be read: %w", err)
	}
	if snapshot.Reference == "" || snapshot.ReferenceDigest == "" {
		return snapshot, errors.New("selected appearance reference is invalid")
	}
	snapshot.Identity = normalizeBuiltinVisualIdentity(snapshot.Identity)
	if category == "identity" && strings.TrimSpace(notes) != "" {
		snapshot.Identity += "\n身份参考备注：" + strings.TrimSpace(notes)
	}
	if snapshot.SubjectPersonaID != "" {
		if anchor := ensembleMemberFacialAnchorWithStore(a.configStore, snapshot.SubjectPersonaID); anchor != "" {
			snapshot.Identity += "\n目标姐妹骨相神态锚点：" + anchor
		}
	}
	extraRows, extraErr := tx.QueryContext(ctx, `SELECT category, prompt_notes FROM appearance_library_references
		WHERE library_id = ? AND enabled = 1 AND media_type = 'image' AND category != 'identity' AND TRIM(prompt_notes) != ''
		ORDER BY sort_order, created_at LIMIT 3`, snapshot.AppearanceID)
	if extraErr == nil {
		var extras []string
		for extraRows.Next() {
			var extraCat, extraNote string
			if extraRows.Scan(&extraCat, &extraNote) == nil {
				if trimmedNote := strings.TrimSpace(extraNote); trimmedNote != "" {
					extras = append(extras, strings.TrimSpace(extraCat)+": "+trimmedNote)
				}
			}
		}
		_ = extraRows.Close()
		if len(extras) > 0 {
			snapshot.Identity += "\n形象一致性补充：" + truncateRunes(strings.Join(extras, "；"), 300)
		}
	}
	if (kind == "image" || (kind == "video" && personaVisualVideoRequest(run, intentText))) && snapshot.SubjectPersonaID == "" {
		peers := resolveEnsembleMembers(ctx, tx, a.configStore, resolvedID, intentText)
		if len(peers) > 0 {
			selfName := resolvedID
			var dbSelfName string
			if tx.QueryRowContext(ctx, `SELECT name FROM personas WHERE id = ? LIMIT 1`, resolvedID).Scan(&dbSelfName) == nil && strings.TrimSpace(dbSelfName) != "" {
				selfName = strings.TrimSpace(dbSelfName)
			}
			allMembers := make([]ensembleVisualMember, 0, len(peers)+1)
			allMembers = append(allMembers, ensembleVisualMember{
				PersonaID:        resolvedID,
				Name:             selfName,
				Summary:          trimEnsembleAppearanceSummary(snapshot.Identity),
				ReferenceDataURI: snapshot.Reference,
				ReferenceDigest:  snapshot.ReferenceDigest,
				StorageName:      storageName,
				MimeType:         mimeType,
			})
			allMembers = append(allMembers, peers...)
			if sheetURI, sheetDigest, orderedNames := composeEnsembleReferenceSheet(allMembers); sheetURI != "" && len(orderedNames) >= 2 {
				snapshot.Reference = sheetURI
				snapshot.ReferenceDigest = sheetDigest
				snapshot.EnsembleMembers = orderedNames
				refs := make([]string, 0, len(allMembers))
				refKeys := make([]visualEnsembleRefKey, 0, len(allMembers))
				for _, m := range allMembers {
					if uri := strings.TrimSpace(m.ReferenceDataURI); uri != "" {
						refs = append(refs, uri)
						if strings.TrimSpace(m.StorageName) != "" {
							refKeys = append(refKeys, visualEnsembleRefKey{
								StorageName: m.StorageName,
								MimeType:    m.MimeType,
							})
						}
					}
				}
				snapshot.EnsembleRefs = refs
				snapshot.EnsembleRefKeys = refKeys
			}
			if notes := formatEnsemblePeerNotesWithStore(a.configStore, allMembers, snapshot.EnsembleMembers); notes != "" {
				if len(snapshot.EnsembleMembers) >= 2 {
					// allMembers[0] already contains the initiator's trimmed appearance,
					// facial anchor and COS motif; replacing avoids duplicating a 2KB+ solo
					// description + extra reference notes before the 6-member roster.
					snapshot.Identity = notes
				} else {
					snapshot.Identity += "\n" + notes
				}
			}
		}
	}
	return snapshot, tx.Commit()
}

func resolveEnsemblePeerAppearanceNotes(ctx context.Context, tx *sql.Tx, selfPersonaID, prompt string) string {
	peers := resolveEnsembleMembers(ctx, tx, nil, selfPersonaID, prompt)
	return formatEnsemblePeerNotesWithStore(nil, peers, nil)
}

func formatEnsemblePeerNotes(members []ensembleVisualMember, orderedNames []string) string {
	return formatEnsemblePeerNotesWithStore(nil, members, orderedNames)
}

func formatEnsemblePeerNotesWithStore(store *coreConfigStore, members []ensembleVisualMember, orderedNames []string) string {
	var lines []string
	compactMode := len(members) >= 4
	for idx, member := range members {
		anchor, cosAnchor, _ := personaAppearanceAnchorsResolved(store, member.PersonaID)
		summary := strings.TrimSpace(member.Summary)
		if compactMode && anchor != "" && cosAnchor != "" {
			summary = truncateRunes(summary, 52)
		}
		var detail string
		switch {
		case anchor != "" && summary != "":
			detail = summary + "（骨相神态：" + anchor + "）"
		case anchor != "":
			detail = anchor
		default:
			detail = summary
		}
		if cosAnchor != "" {
			if detail != "" {
				detail += "；"
			}
			detail += "专属COS标识：" + cosAnchor
		}
		if detail == "" {
			continue
		}
		lines = append(lines, fmt.Sprintf("- 【参考图%d】%s：%s", idx+1, member.Name, detail))
	}
	if len(lines) == 0 && len(orderedNames) < 2 {
		return ""
	}
	var out strings.Builder
	if layoutDesc := ensembleSheetLayoutDescription(orderedNames); layoutDesc != "" {
		out.WriteString(layoutDesc)
		out.WriteByte('\n')
	}
	if len(lines) > 0 {
		out.WriteString("同框全员外观与骨相区分要求（必须全员同框出镜，严格按【参考图1】至【参考图N】一一对应各人独立脸型骨相、眼型与神态，严禁多人共用同款网红甜妹脸换发色，严禁排成一字横排摆相同回眸角度）：\n")
		out.WriteString(strings.Join(lines, "\n"))
	}
	return strings.TrimSpace(out.String())
}

func trimEnsembleAppearanceSummary(desc string) string {
	clean := strings.TrimSpace(desc)
	if clean == "" {
		return ""
	}
	// Skip shared photography boilerplate prefix so distinctive hair/outfit cues stay inside ensembleSummaryMaxRunes.
	if idx := strings.Index(clean, "造型："); idx >= 0 {
		if prefix := strings.LastIndex(clean[:idx], "。"); prefix >= 0 && prefix+len("。") < len(clean) {
			clean = strings.TrimSpace(clean[prefix+len("。"):])
		}
	} else if idx := strings.Index(clean, "绝无3D建模感或动漫感。"); idx >= 0 {
		clean = strings.TrimSpace(clean[idx+len("绝无3D建模感或动漫感。"):])
	}
	return truncateRunes(clean, ensembleSummaryMaxRunes)
}

func (a *AgentRuntime) prepareVisualGeneration(ctx context.Context, run runRecord, prompt, kind string, attempt int) (visualGenerationPlan, error) {
	prompt = strings.TrimSpace(prompt)
	if prompt == "" || attempt < 0 || attempt > 1 {
		return visualGenerationPlan{}, errors.New("invalid visual generation request")
	}
	opID := visualOperationID(run, kind, prompt)
	persistent := a != nil && a.db != nil && run.ID != "" && a.taskGraphRunExists(run.ID)
	snapshotName := "visual_snapshot:" + opID
	snapshotInput := map[string]string{"operationId": opID}
	encoded, _ := json.Marshal(snapshotInput)
	snapshotID := taskStepID(run.ID, "tool", 0, snapshotName, string(encoded))
	var snapshot visualAppearanceSnapshot
	found := false
	var err error
	if persistent {
		found, err = a.readVisualRecord(ctx, snapshotID, &snapshot)
		if err != nil {
			return visualGenerationPlan{}, err
		}
		if found && snapshot.AppearanceID != "" && snapshot.Reference == "" {
			return visualGenerationPlan{}, errors.New("visual task metadata expired; start a new request instead of replaying the old generation")
		}
		if found {
			a.hydrateSnapshotEnsembleRefs(&snapshot)
		}
	}
	if !found {
		prompt, err = a.authoritativeVisualPrompt(ctx, run, prompt, kind)
		if err != nil {
			return visualGenerationPlan{}, err
		}
		snapshot, err = a.resolveVisualAppearance(ctx, run, prompt, kind)
		if err != nil {
			return visualGenerationPlan{}, err
		}
		snapshot.UserPrompt = prompt
		if persistent {
			if err = a.writeVisualRecord(run, snapshotName, 0, snapshotInput, snapshot); err != nil {
				return visualGenerationPlan{}, err
			}
		}
	}
	if snapshot.UserPrompt != "" {
		prompt = snapshot.UserPrompt
	}
	name := visualPlanName(snapshot.AppearanceID)
	input := map[string]any{"operationId": opID, "attempt": attempt}
	encoded, _ = json.Marshal(input)
	id := taskStepID(run.ID, "tool", attempt, name, string(encoded))

	stripeKey := snapshot.AppearanceID
	if stripeKey == "" {
		stripeKey = opID
	}
	stripeMu := visualPlanStripeMutex(stripeKey)
	stripeMu.Lock()

	var plan visualGenerationPlan
	if persistent {
		found, err = a.readVisualRecord(ctx, id, &plan)
		if err != nil {
			stripeMu.Unlock()
			return plan, err
		}
		if found {
			stripeMu.Unlock()
			plan.Reference = snapshot.Reference
			plan.EnsembleReferences = append([]string(nil), snapshot.EnsembleRefs...)
			return plan, a.validateVisualGeneration(ctx, run, plan)
		}
	}
	now := time.Now().UTC()
	nsfwLevel := ""
	if a != nil && a.configStore != nil {
		if boundaryPolicy, bErr := a.configStore.contentBoundaryPolicy(); bErr == nil {
			nsfwLevel = effectiveNSFWLevel(boundaryPolicy, run.Transport, run.ConversationKind, run.ConversationRef)
		}
	}
	museSlug, cleanMuseUserPrompt := parseExplicitMusePromptSlug(prompt)
	if museSlug != "" && cleanMuseUserPrompt != "" {
		prompt = cleanMuseUserPrompt
	}
	plan = visualGenerationPlan{Version: 1, OperationID: opID, MediaType: kind, Attempt: attempt,
		PersonaID: snapshot.PersonaID, AppearanceID: snapshot.AppearanceID, AppearanceRevision: snapshot.Revision, BindingRevision: snapshot.BindingRevision,
		ReferenceDigest: snapshot.ReferenceDigest, Reference: snapshot.Reference, EnsembleReferences: append([]string(nil), snapshot.EnsembleRefs...), Identity: snapshot.Identity,
		OutfitLength: snapshot.OutfitLength, UserPrompt: prompt, Seed: nextSelfieVariationSeed(prompt, snapshot.AppearanceID, now),
		StylePrompt: snapshot.StylePrompt, Style: snapshot.Style, EnsembleMembers: append([]string(nil), snapshot.EnsembleMembers...),
		SubjectPersonaID: snapshot.SubjectPersonaID, SubjectName: snapshot.SubjectName, PhotographerName: snapshot.PhotographerName,
		MusePromptSlug: museSlug, NSFWLevel: nsfwLevel, CreatedAt: now.Format(time.RFC3339Nano)}
	if a != nil && a.configStore != nil && snapshot.AppearanceID != "" {
		targetCosID := firstNonEmpty(strings.TrimSpace(snapshot.SubjectPersonaID), strings.TrimSpace(snapshot.PersonaID))
		_, plan.DailyMotifAnchor, plan.VideoMotionAnchor = personaAppearanceAnchorsResolved(a.configStore, targetCosID)
	}
	history := []visualGenerationPlan{}
	if persistent && snapshot.AppearanceID != "" {
		history, err = a.recentVisualPlans(ctx, name, 8, run)
		if err != nil {
			stripeMu.Unlock()
			return plan, err
		}
	}
	plan.Variables = map[string]string{}
	needStoryboard := false
	if snapshot.AppearanceID != "" {
		isEnsemble := len(snapshot.EnsembleMembers) >= 2
		if isEnsemble {
			plan.Variables = allocateEnsembleVisualVariables(prompt, plan.Seed, history)
		} else {
			plan.Variables = allocateStyledVisualVariables(prompt, now, plan.Seed, a.imageVisualDirectorPolicy(ctx), snapshot.OutfitLength, history, snapshot.Style)
		}
		hasCustomStyleScenes := snapshot.Style != nil && len(snapshot.Style.Scenes) > 0 && !isLegacyBuiltinStyleScenePool(snapshot.Style.Scenes)
		if a != nil && a.configStore != nil && !visualSceneSpecified(prompt) && !hasCustomStyleScenes {
			sceneTarget := firstNonEmpty(strings.TrimSpace(snapshot.SubjectPersonaID), strings.TrimSpace(snapshot.PersonaID))
			if picked, ok := a.configStore.pickIndependentVisualSceneAt(sceneTarget, isEnsemble, plan.Seed, history, now); ok {
				plan.Variables["scene"] = picked.ScenePrompt
				if picked.LightingHint != "" {
					plan.Variables["light"] = picked.LightingHint
				}
				if !isEnsemble {
					if picked.CameraHint != "" && plan.Style == nil && !visualLifestyleActionSpecified(prompt) {
						plan.Variables["camera"] = picked.CameraHint
					}
					if picked.ActionHint != "" && !visualLifestyleActionSpecified(prompt) {
						plan.Variables["action"] = picked.ActionHint
					}
					if picked.MoodHint != "" && !videoHasAny(normalizeVisualPrompt(prompt), "笑", "哭", "开心", "难过", "生气", "表情", "smile", "expression") {
						plan.Variables["mood"] = picked.MoodHint
					}
				}
			}
		}
		if isEnsemble && plan.MediaType == "image" && a != nil && !isTestRun {
			needStoryboard = true
		}
	}
	if persistent && len(plan.Variables) > 0 && visualLifestyleEnabled(prompt) {
		previous, continuityErr := a.continuingVisualPlan(ctx, run, plan, now)
		if continuityErr != nil {
			stripeMu.Unlock()
			return plan, continuityErr
		}
		applyVisualContinuity(&plan, previous)
		// A recent assistant text can establish a short-lived fictional scene
		// for the next bridged media request. Keep this read scoped to the
		// current conversation/persona and target member; failures leave the
		// existing randomized plan untouched.
		if a.memory != nil {
			scope := runtimeScopeFromRun(run)
			if events, contextErr := a.memory.RecentPersonaGroupEvents(ctx, scope.memoryConversationRef(), run.PersonaID, 24); contextErr == nil {
				if life, ok := recentAssistantLifeContext(events, run.PersonaID, scope.memorySenderRef(), run.ThreadKey, run.EventID, now); ok {
					applyDialogueLifeContext(&plan, life)
				}
			}
		}
		reconcileVisualCapture(prompt, plan.Variables)
	}
	if a != nil && len(plan.Variables) > 0 && len(plan.EnsembleMembers) < 2 {
		if anchor, hasAnchor := a.recentPhotoAnchorFor(run, now); hasAnchor && now.Sub(anchor.SentAt) <= 10*time.Minute {
			applyRecentPhotoFollowUpAnchor(&plan, prompt, anchor)
		}
	}
	if needStoryboard {
		// Release the stripe mutex before the remote storyboard LLM call (up to 4s).
		stripeMu.Unlock()
		if sb := a.draftEnsembleShotStoryboard(
			ctx, run, prompt, snapshot.EnsembleMembers,
			plan.Variables["scene"], plan.Variables["shotType"], plan.Variables["action"], history,
		); sb != "" {
			plan.Variables["storyboard"] = sb
		}
		plan.Prompt, err = compileVisualGenerationPrompt(plan, "")
		if err != nil {
			return plan, err
		}
		if err = a.validateVisualGeneration(ctx, run, plan); err != nil {
			return plan, err
		}
		if persistent {
			stripeMu.Lock()
			err = a.writeVisualRecord(run, name, attempt, input, plan)
			stripeMu.Unlock()
		}
		return plan, err
	}
	plan.Prompt, err = compileVisualGenerationPrompt(plan, "")
	if err != nil {
		stripeMu.Unlock()
		return plan, err
	}
	if err = a.validateVisualGeneration(ctx, run, plan); err != nil {
		stripeMu.Unlock()
		return plan, err
	}
	if persistent {
		err = a.writeVisualRecord(run, name, attempt, input, plan)
	}
	stripeMu.Unlock()
	return plan, err
}

func (a *AgentRuntime) validateVisualGeneration(ctx context.Context, run runRecord, plan visualGenerationPlan) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if a != nil && a.db != nil {
		if err := a.ensureMediaTaskCurrent(ctx, run); err != nil {
			return err
		}
	}
	if plan.AppearanceID == "" {
		return nil
	}
	current, err := a.resolveVisualAppearance(ctx, run, plan.UserPrompt, plan.MediaType)
	if err != nil {
		return err
	}
	if current.AppearanceID != plan.AppearanceID || current.Revision != plan.AppearanceRevision ||
		current.BindingRevision != plan.BindingRevision || current.ReferenceDigest != plan.ReferenceDigest ||
		current.Identity != plan.Identity || current.OutfitLength != plan.OutfitLength {
		return fmt.Errorf("%w: appearance binding changed", errTaskSuperseded)
	}
	if current.StylePrompt != plan.StylePrompt || !sameVisualStyleDefaults(current.Style, plan.Style) {
		return fmt.Errorf("%w: visual style changed", errTaskSuperseded)
	}
	return nil
}

func sameVisualStyleDefaults(left, right *visualStyleDefaults) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	return slices.Equal(left.SelfieTypes, right.SelfieTypes) && slices.Equal(left.Outfits, right.Outfits) && slices.Equal(left.Scenes, right.Scenes)
}

func (a *AgentRuntime) recentVisualPlans(ctx context.Context, name string, limit int, scope ...runRecord) ([]visualGenerationPlan, error) {
	// Reserve variations for active requests as well as delivered ones, but do
	// not let another conversation/instance or a failed request displace them.
	query := `SELECT s.output_cipher FROM agent_task_steps s
		WHERE s.kind='tool' AND s.name=? AND s.status='succeeded'
		ORDER BY s.created_at DESC,s.rowid DESC LIMIT ?`
	args := []any{name, limit}
	if len(scope) > 0 {
		query = `SELECT s.output_cipher FROM agent_task_steps s
		JOIN agent_runs r ON r.id=s.run_id JOIN agent_runs c ON c.id=?
		WHERE s.kind='tool' AND s.name=? AND s.status='succeeded'
		AND r.persona_id=c.persona_id AND r.agent_instance_id=c.agent_instance_id
		AND r.transport=c.transport AND r.transport_instance=c.transport_instance
		AND r.memory_namespace=c.memory_namespace AND r.conversation_ref=c.conversation_ref
		AND r.sender_ref=c.sender_ref AND r.thread_key=c.thread_key
		AND r.state NOT IN ('failed','cancelled','error')
		ORDER BY s.created_at DESC,s.rowid DESC LIMIT ?`
		args = []any{scope[0].ID, name, limit}
	}
	rows, err := a.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []visualGenerationPlan{}
	for rows.Next() {
		var cipher []byte
		if err = rows.Scan(&cipher); err != nil {
			return nil, err
		}
		plain, decryptErr := a.decrypt(cipher)
		if decryptErr != nil {
			return nil, decryptErr
		}
		var plan visualGenerationPlan
		if err = json.Unmarshal(plain, &plan); err != nil {
			return nil, err
		}
		result = append(result, plan)
	}
	return result, rows.Err()
}

func (a *AgentRuntime) visualPlanTaskDetails(ctx context.Context, runID string) ([]visualGenerationPlan, error) {
	rows, err := a.db.QueryContext(ctx, `SELECT output_cipher FROM agent_task_steps
		WHERE run_id = ? AND kind = 'tool' AND name LIKE 'visual_plan:%' AND status = 'succeeded' ORDER BY created_at`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []visualGenerationPlan{}
	for rows.Next() {
		var cipher []byte
		if err = rows.Scan(&cipher); err != nil {
			return nil, err
		}
		plain, decryptErr := a.decrypt(cipher)
		if decryptErr != nil {
			return nil, decryptErr
		}
		var plan visualGenerationPlan
		if err = json.Unmarshal(plain, &plan); err != nil {
			return nil, err
		}
		result = append(result, plan)
	}
	return result, rows.Err()
}

func (a *AgentRuntime) ensureRunVisualAppearanceCurrent(ctx context.Context, runID string) error {
	if strings.TrimSpace(runID) == "" {
		return nil
	}
	plans, err := a.visualPlanTaskDetails(ctx, runID)
	if err != nil || len(plans) == 0 {
		return err
	}
	run := runRecord{ID: runID}
	if err = a.db.QueryRowContext(
		ctx,
		"SELECT persona_id,agent_instance_id,conversation_kind,is_mention_bot,is_wake,is_admin FROM agent_runs WHERE id=?",
		runID,
	).Scan(&run.PersonaID, &run.AgentInstanceID, &run.ConversationKind, &run.IsMentionBot, &run.IsWake, &run.IsAdmin); err != nil {
		return err
	}
	for _, plan := range plans {
		if err = a.validateVisualGeneration(ctx, run, plan); err != nil {
			return err
		}
	}
	return nil
}

func (a *AgentRuntime) pruneVisualGenerationMetadata(ctx context.Context, cutoff string) error {
	rows, err := a.db.QueryContext(ctx, `WITH ranked AS (
		SELECT id, ROW_NUMBER() OVER (PARTITION BY name ORDER BY created_at DESC) AS recent_rank
		FROM agent_task_steps WHERE kind='tool' AND name LIKE 'visual_plan:%' AND status='succeeded'
	) SELECT step.id, step.name, step.output_cipher, COALESCE(ranked.recent_rank,0)
		FROM agent_task_steps step JOIN agent_runs run ON run.id=step.run_id
		LEFT JOIN ranked ON ranked.id=step.id
		WHERE step.kind='tool' AND (step.name LIKE 'visual_plan:%' OR step.name LIKE 'visual_snapshot:%')
		AND step.updated_at < ? AND step.input_cipher IS NOT NULL
		AND run.state IN ('delivered','failed','cancelled')`, cutoff)
	if err != nil {
		return err
	}
	type update struct {
		id     string
		output []byte
	}
	updates := []update{}
	for rows.Next() {
		var id, name string
		var cipher []byte
		var rank int
		if err = rows.Scan(&id, &name, &cipher, &rank); err != nil {
			rows.Close()
			return err
		}
		if len(cipher) == 0 {
			continue
		}
		plain, decryptErr := a.decrypt(cipher)
		if decryptErr != nil {
			rows.Close()
			return decryptErr
		}
		if strings.HasPrefix(name, "visual_snapshot:") {
			var snapshot visualAppearanceSnapshot
			if err = json.Unmarshal(plain, &snapshot); err != nil {
				rows.Close()
				return err
			}
			snapshot.Reference, snapshot.Identity, snapshot.UserPrompt = "", "", ""
			snapshot.StylePrompt, snapshot.Style = "", nil
			snapshot.EnsembleRefKeys = nil
			plain, err = json.Marshal(snapshot)
		} else {
			var plan visualGenerationPlan
			if err = json.Unmarshal(plain, &plan); err != nil {
				rows.Close()
				return err
			}
			plan.UserPrompt, plan.Identity, plan.Prompt = "", "", ""
			plan.StylePrompt, plan.Style = "", nil
			if rank > 8 {
				plan.Variables = nil
			}
			plain, err = json.Marshal(plan)
		}
		if err != nil {
			rows.Close()
			return err
		}
		cipher, err = a.encrypt(plain)
		if err != nil {
			rows.Close()
			return err
		}
		updates = append(updates, update{id: id, output: cipher})
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return err
	}
	if err = rows.Close(); err != nil {
		return err
	}
	if len(updates) == 0 {
		return nil
	}
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	stmt, err := tx.PrepareContext(ctx, "UPDATE agent_task_steps SET input_cipher=NULL,output_cipher=? WHERE id=?")
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, item := range updates {
		if _, err = stmt.ExecContext(ctx, item.output, item.id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func visualChoice(seed *uint64, values []string) string {
	*seed += 0x9e3779b97f4a7c15
	z := *seed
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	z ^= z >> 31
	return values[int(z%uint64(len(values)))]
}

var visualPrimaryColors = []string{"红色", "蓝色", "绿色", "黄色", "白色", "黑色", "银灰色", "粉色", "紫色", "青色", "橙色"}

var visualColorToken = regexp.MustCompile(`(?i)银灰色|红色|蓝色|绿色|黄色|白色|黑色|粉色|紫色|青色|橙色|\b(?:purple|blue|green|yellow|white|black|pink|orange|red)\b`)

func visualConstraintClauses(prompt string) []string {
	var split strings.Builder
	previous := 0
	for _, boundary := range visualDirectiveBoundary.FindAllStringIndex(prompt, -1) {
		split.WriteString(prompt[previous:boundary[0]])
		if !visualNegationSuffix.MatchString(prompt[previous:boundary[0]]) {
			split.WriteByte('\n')
		}
		split.WriteString(prompt[boundary[0]:boundary[1]])
		previous = boundary[1]
	}
	split.WriteString(prompt[previous:])
	return strings.FieldsFunc(strings.ToLower(split.String()), func(r rune) bool { return strings.ContainsRune("，。；！？,.;!?\n", r) })
}

func visualClauseNegated(prefix string) bool {
	return videoHasAny(prefix, "不要", "不穿", "不用", "别用", "别拍", "不拍", "不是", "禁止", "避免", "不喜欢", "拒绝", "no ", "not ", "without ", "avoid ", "don't ")
}

func explicitVisualColor(prompt string) (string, map[string]bool) {
	forbidden := map[string]bool{}
	positive := ""
	aliases := map[string]string{"purple": "紫色", "blue": "蓝色", "green": "绿色", "yellow": "黄色", "white": "白色", "black": "黑色", "pink": "粉色", "orange": "橙色", "red": "红色"}
	for _, clause := range visualConstraintClauses(prompt) {
		for _, match := range visualColorToken.FindAllStringIndex(clause, -1) {
			color := clause[match[0]:match[1]]
			if alias := aliases[color]; alias != "" {
				color = alias
			}
			prefix := clause[:match[0]]
			if videoHasAny(prefix, "总是", "老是", "永远", "一直", "固定", "每次都", "always", "every time") {
				continue
			}
			if visualClauseNegated(prefix) {
				forbidden[color] = true
			} else {
				delete(forbidden, color)
				positive = color
			}
		}
	}
	if forbidden[positive] {
		positive = ""
	}
	return positive, forbidden
}

func visualCameraChoice(prompt string, seed *uint64, configured []string, history ...visualGenerationPlan) string {
	forbidden := map[string]bool{}
	explicit := ""
	inferred := ""
	for _, clause := range visualConstraintClauses(prompt) {
		clause = visualCaptureFramingText(clause)
		kind := explicitSelfieType(clause)
		if kind == "" {
			continue
		}
		// Clothing can suggest framing only when no actual camera request exists.
		withoutClothing := visualClothingReplacer.Replace(clause)
		if explicitSelfieType(withoutClothing) == "" {
			if visualClauseNegated(clause) && strings.Contains(clause, "穿搭") {
				forbidden["全身生活照"], forbidden["全身穿搭照"], forbidden["镜面穿搭自拍"] = true, true, true
			} else if !visualClauseNegated(clause) {
				inferred = kind
			}
			continue
		}
		kind = explicitSelfieType(withoutClothing)
		if visualClauseNegated(clause) {
			forbidden[kind] = true
			if kind == "全身穿搭照" {
				forbidden["全身生活照"] = true
				forbidden["全身穿搭照"] = true
				forbidden["镜面穿搭自拍"] = true
			}
		} else {
			explicit = kind
			delete(forbidden, kind)
		}
	}
	if explicit != "" && !forbidden[explicit] {
		return explicit
	}
	if inferred != "" && !forbidden[inferred] {
		return inferred
	}
	choices := []string{}
	for _, kind := range configured {
		if !forbidden[kind] {
			choices = append(choices, kind)
		}
	}
	if len(choices) == 0 {
		return "按用户机位要求，不增加冲突的默认构图"
	}
	if len(history) > 0 {
		previous := visualFramingKey(history[0].Variables["camera"])
		alternatives := []string{}
		for _, choice := range choices {
			if visualFramingKey(choice) != previous {
				alternatives = append(alternatives, choice)
			}
		}
		if len(alternatives) > 0 {
			choices = alternatives
		}
	}
	return visualChoice(seed, choices)
}

func visualFramingKey(camera string) string {
	switch {
	case strings.Contains(camera, "近景"), strings.Contains(camera, "特写"):
		return "close"
	case strings.Contains(camera, "半身"):
		return "half"
	case strings.Contains(camera, "全身"), strings.Contains(camera, "穿搭"):
		return "full"
	case strings.Contains(camera, "坐姿"):
		return "seated"
	default:
		return camera
	}
}

func visualSceneSpecified(prompt string) bool {
	markers := []string{"咖啡店", "书店", "街边", "街角", "室内", "户外", "公园", "海边", "家里", "卧室", "舞蹈室", "练习室", "舞台", "阳台", "窗边", "楼梯", "办公室", "工作室", "教室", "厨房", "浴室", "客厅", "书房", "露台", "河边", "沙滩", "森林", "山顶", "操场", "桌边", "书桌", "沙发", "玄关", "stadium", "beach", "bedroom", "indoors", "outdoors", "studio", "park", "desk", "sofa"}
	for _, clause := range visualConstraintClauses(prompt) {
		clause = visualRoleLocationClause(clause)
		if clause == "" || visualClauseNegated(clause) {
			continue
		}
		for _, marker := range markers {
			if strings.Contains(clause, marker) {
				return true
			}
		}
	}
	return false
}

func visualPlanOutfitSpecified(prompt string) bool {
	return videoHasAny(normalizeVisualPrompt(prompt), "裙", "裤", "衬衫", "上衣", "夹克", "外套", "连体", "针织", "吊带", "长款", "短款", "衣服", "换装", "换套", "换一套", "t恤", "dress", "jacket", "shirt", "pants", "skirt", "outfit")
}

func allocateVisualVariables(prompt string, now time.Time, seed uint64, policy imageVisualDirectorPolicy, outfitLength string, history []visualGenerationPlan) map[string]string {
	variables := map[string]string{}
	if !policy.Enabled {
		return variables
	}
	local := now.In(visualDirectorLocation(policy.Timezone))
	color, forbidden := explicitVisualColor(prompt)
	if color == "" {
		for _, previous := range history[:min(2, len(history))] {
			forbidden[previous.Variables["primaryColor"]] = true
		}
		choices := []string{}
		for _, candidate := range visualPrimaryColors {
			if !forbidden[candidate] {
				choices = append(choices, candidate)
			}
		}
		if len(choices) == 0 {
			variables["variationReason"] = "用户颜色限制优先，不添加默认颜色"
		} else {
			color = visualChoice(&seed, choices)
		}
	}
	variables["primaryColor"] = color
	types := normalizeSelfieTypes(policy.SelfieTypes)
	if len(types) == 0 {
		types = defaultSelfieTypes
	}
	lifestyle := visualLifestyleEnabled(prompt)
	photoType := visualCameraChoice(prompt, &seed, types, history...)
	variables["camera"] = photoType
	scenes := []string{
		"阳光鲜花店门口", "独立书店木架旁", "艺术美术馆光影走廊", "屋顶空中花园露台",
		"公园湖畔阳光草坪", "海滨木栈道观景台", "街角复古烘焙面包房", "江畔落日长廊",
		"城市霓虹步行街街角", "日系甜品店玻璃窗卡座", "复古黑胶唱片店", "文艺花艺绿植玻璃房",
		"夜间灯光璀璨江边步道", "烟火气灯笼文创夜集", "高层落地窗城市天际线", "法式拱廊树影老街",
	}
	outfits := []string{"针织上衣配半裙", "衬衫配连衣裙", "轻薄外套配裙装", "修身上衣配裤装", "无袖上衣配高腰裙", "连体裙装"}
	if outfitLength == "short" {
		outfits = []string{"短款针织上衣配高腰短裙", "短款衬衫配短裤", "膝上连衣裙", "轻薄短外套配短裙", "无袖上衣配短裙裤"}
	}
	if outfitLength == "long" {
		outfits = []string{"衬衫配长裤", "针织上衣配长裙", "合身长款连衣裙", "轻薄外套配长裤"}
	}
	sceneSpecified := visualSceneSpecified(prompt)
	outfitSpecified := visualPlanOutfitSpecified(prompt)
	scene, outfit := visualChoice(&seed, scenes), visualChoice(&seed, outfits)
	var life map[string]string
	if lifestyle {
		previousScene := ""
		previousAngle := ""
		if len(history) > 0 {
			previousScene = history[0].Variables["scene"]
			previousAngle = history[0].Variables["cameraAngle"]
		}
		life = visualLifestyleVariables(prompt, local, seed, outfitLength, previousScene)
		// Keep the independent phone placement from repeating immediately. This
		// is separate from captureMode: a friend shot and a selfie can still use
		// different, natural placements without turning every result into a pose.
		life["cameraAngle"] = visualLifestyleCameraAngle(prompt, &seed, previousAngle)
		scene, outfit = life["scene"], life["outfit"]
	}
	if !lifestyle && !sceneSpecified && !outfitSpecified && len(history) > 0 {
		previous := history[0].Variables
		if scene == previous["scene"] && outfit == previous["outfit"] {
			for _, candidate := range scenes {
				if candidate != scene {
					scene = candidate
					break
				}
			}
		}
	}
	if sceneSpecified {
		scene = "按用户明确场景；未指定的场景细节随机变化"
	}
	if outfitSpecified {
		outfit = "按用户明确款式和长度；未指定的材质与细节随机变化"
	}
	variables["scene"], variables["outfit"] = scene, outfit
	variables["makeup"] = visualChoice(&seed, []string{"清透蜜桃淡妆", "自然通勤淡妆", "柔粉水光淡妆", "精致外出淡妆"})
	variables["action"] = visualAction(photoType, seed)
	variables["headPose"] = pickEnsembleChoice(&seed, []string{
		"自然正视镜头，肩颈放松浅笑",
		"头部微微转向右前方并抬眸看向镜头",
		"轻侧身向左前方转半圈后舒展回眸",
		"自然正前方略高视角抬眼轻笑，眼神清澈",
		"微向右转身四分之三侧颜，目光自然望向镜头",
		"轻低头整理碎发或衣角时抬眼看过来",
	}, history, "headPose", 2)
	variables["mood"] = visualMood(seed / 17)
	if lifestyle {
		for _, key := range []string{"makeup", "action", "mood", "light", "activity", "cameraAngle"} {
			variables[key] = life[key]
		}
		if sceneSpecified {
			variables["action"] = "在用户指定地点自然停下手头的事看向手机，不添加冲突的场地或道具"
			variables["activity"] = "接续本次明确的角色活动；未说明时只安排一个与指定地点相符的日常小动作"
			variables["light"] = "按用户指定地点和时间使用现有环境光，不强加窗光、雨雪或棚灯"
		}
		if strings.Contains(photoType, "全身") || strings.Contains(photoType, "穿搭") || strings.Contains(photoType, "镜面") {
			variables["action"] = "按指定取景保留完整身体、穿搭或镜面关系，姿势随本次生活片段自然调整"
		}
		constraints := visualConstraintSubjects(prompt)
		if !sceneSpecified && visualSceneSpecified(constraints) {
			variables["scene"] = "在用户允许的普通日常环境随拍，不补充被禁止的地点"
			variables["action"] = "自然看向手机，不添加依赖特定场地的动作"
			variables["activity"] = "当前允许环境里的短暂休息，不补充被禁止的活动"
			variables["light"] = "当前允许环境的现有光线"
		}
		if !visualLifestyleActionSpecified(prompt) && visualLifestyleActionSpecified(constraints) {
			variables["action"] = "按用户明确动作及否定约束，不补充被禁止的动作"
			variables["activity"] = "保持自然停顿，不安排额外活动或道具"
			if !sceneSpecified {
				variables["scene"] = "与当前允许动作相符的普通日常环境"
			}
		}
	}
	if videoHasAny(normalizeVisualPrompt(prompt), "妆", "素颜", "makeup") {
		variables["makeup"] = "按用户明确妆容；未指定细节随机变化"
	}
	if visualLifestyleActionSpecified(prompt) {
		variables["action"] = "按用户明确动作；未指定细节随机变化"
		if lifestyle {
			variables["activity"] = "只延续本次明确的角色动作，不额外安排冲突的日常活动或道具"
		}
	}
	if videoHasAny(normalizeVisualPrompt(prompt), "笑", "哭", "开心", "难过", "生气", "表情", "smile", "expression") {
		variables["mood"] = "按用户明确神态；未指定细节随机变化"
	}
	if policy.UseTimeContext {
		variables["time"] = visualTimeBlock(local.Hour())
		variables["season"] = visualSeason(local.Month())
	}
	return variables
}

func userRequestsPlainNoCosAccessories(prompt string) bool {
	lower := strings.ToLower(strings.TrimSpace(prompt))
	if lower == "" {
		return false
	}
	return videoHasAny(lower,
		"摘掉饰品", "去掉饰品", "不要饰品", "摘掉发夹", "不要发夹", "去掉发夹",
		"去掉配饰", "不要配饰", "摘掉配饰", "不要徽章", "去掉徽章", "摘掉徽章",
		"去掉猫耳", "不要猫耳", "摘掉猫耳", "去掉围巾", "不要围巾", "摘掉围巾",
		"纯素颜无饰品", "无饰品", "不戴任何饰品",
	)
}

func userExplicitlyRequestsCosLook(prompt string) bool {
	lower := strings.ToLower(strings.TrimSpace(prompt))
	if lower == "" {
		return false
	}
	return videoHasAny(lower, "cosplay", "cos照", "原皮", "皮肤照", "招牌造型", "角色扮演") ||
		visualCosWordRe.MatchString(lower)
}

func isLegacyBuiltinStyleScenePool(scenes []string) bool {
	if len(scenes) < 4 {
		return false
	}
	legacy := map[string]bool{
		"有杯碟的咖啡店外摆":   true,
		"便利店门口的路边":    true,
		"河畔散步道":       true,
		"公园长椅旁":       true,
		"街边面包店门口":     true,
		"随手放着靠垫的家中沙发边": true,
		"有书本和水杯的书桌旁":  true,
		"摆着日常盆栽的阳台边":  true,
		"街边小店的双人餐桌旁":  true,
		"傍晚的普通社区街角":   true,
		"家中穿衣镜前":      true,
		"夜市小摊旁":       true,
	}
	hits := 0
	for _, item := range scenes {
		trimmed := strings.TrimSpace(item)
		if trimmed == "" {
			continue
		}
		if !legacy[trimmed] {
			return false
		}
		hits++
	}
	return hits >= 4
}

func compileVisualGenerationPrompt(plan visualGenerationPlan, correction string) (string, error) {
	promptLimit := maxImagePromptBytes
	if plan.MediaType == "video" {
		promptLimit = maxVideoPromptBytes
	}
	return compileVisualGenerationPromptForBudget(plan, correction, promptLimit)
}

func compileVisualGenerationPromptForBudget(plan visualGenerationPlan, correction string, promptLimit int) (string, error) {
	if promptLimit <= 0 {
		promptLimit = maxImagePromptBytes
		if plan.MediaType == "video" {
			promptLimit = maxVideoPromptBytes
		}
	}
	if plan.AppearanceID == "" && strings.TrimSpace(correction) == "" && strings.TrimSpace(plan.MusePromptSlug) == "" {
		if len(plan.UserPrompt) > promptLimit {
			return "", errors.New("explicit visual requirements exceed provider prompt limit; shorten the request")
		}
		return strings.TrimSpace(plan.UserPrompt), nil
	}
	mandatory := "用户本次明确要求（优先于所有默认变量）：\n" + strings.TrimSpace(plan.UserPrompt)
	stylizedKind, stylizedInstruction := detectExplicitNonPhotorealStyle(plan.UserPrompt)
	isStylized := stylizedKind != ""
	identityText := plan.Identity
	if isStylized {
		mandatory = stylizedInstruction + "\n" + mandatory
		identityText = sanitizePhotorealIdentityForStylized(identityText)
	}
	isEnsemble := len(plan.EnsembleMembers) >= 2
	if isEnsemble {
		if plan.MediaType == "video" {
			if isStylized {
				mandatory += fmt.Sprintf("\n多角色同框风格化动态视频方案：必须严格采用用户指定的非写实画风渲染全片；参考图像仅用于锁定这 %d 位角色（%s）各自的发色、发型、瞳色、气质与招牌饰品，在同一连贯场景中展现她们同框自然互动。\n%s",
					len(plan.EnsembleMembers), strings.Join(plan.EnsembleMembers, "、"), identityText)
			} else {
				mandatory += fmt.Sprintf("\n多角色同框动态视频方案：参考图像仅用于锁定这 %d 位角色（%s）各自的真实骨相年龄、眼型、发色与穿搭；请在同一连贯真实场景中展现她们同框自然互动，每人节奏舒展错落、五官清晰可辨。\n%s",
					len(plan.EnsembleMembers), strings.Join(plan.EnsembleMembers, "、"), identityText)
			}
		} else {
			shotTitle := strings.TrimSpace(plan.Variables["shotType"])
			storyboard := firstNonEmpty(strings.TrimSpace(plan.Variables["storyboard"]), strings.TrimSpace(plan.Variables["action"]))
			sceneDesc := strings.TrimSpace(plan.Variables["scene"])
			cameraDesc := strings.TrimSpace(plan.Variables["camera"])
			headSpreadDesc := strings.TrimSpace(plan.Variables["headSpread"])
			outfitDesc := strings.TrimSpace(plan.Variables["outfitVariation"])
			lightDesc := strings.TrimSpace(plan.Variables["light"])
			var directorBlock strings.Builder
			if isStylized {
				directorBlock.WriteString("\n【本次合影构图与画风分镜（最高优先级，必须按用户指定的非写实画风完整重绘全新合影）】")
			} else {
				directorBlock.WriteString("\n【本次合影构图与实拍分镜（最高优先级，请完全按此场景与站位重新拍摄全新合影）】")
			}
			if shotTitle != "" {
				if isStylized {
					directorBlock.WriteString("\n画面形式：" + shotTitle)
				} else {
					directorBlock.WriteString("\n拍摄形式：" + shotTitle)
				}
			}
			if sceneDesc != "" {
				directorBlock.WriteString("\n所处场景：" + sceneDesc)
			}
			if storyboard != "" {
				directorBlock.WriteString("\n画面互动与布局：" + storyboard)
			}
			if cameraDesc != "" {
				directorBlock.WriteString("\n镜头景别：" + cameraDesc)
			}
			if headSpreadDesc != "" {
				directorBlock.WriteString("\n视线与头部朝向变化：" + headSpreadDesc)
			}
			if outfitDesc != "" {
				directorBlock.WriteString("\n穿搭方向：" + outfitDesc)
			}
			if lightDesc != "" {
				directorBlock.WriteString("\n现场光线：" + lightDesc)
			}
			mandatory += directorBlock.String()
			if isStylized {
				mandatory += fmt.Sprintf("\n多角色同框风格化身份与特征锚定（必须完整画齐所列全部 %d 位成员：%s；所附参考图仅提供各自发色、发型、瞳色、气质年龄感与招牌饰品特征，严禁保留三次元真人照片材质，必须将全员统一重绘为同一非写实画风的完整单幅插画合影，无边框无拼贴）：\n%s",
					len(plan.EnsembleMembers), strings.Join(plan.EnsembleMembers, "、"), identityText)
			} else {
				mandatory += fmt.Sprintf("\n多角色同框身份与气质锚定（必须完整画齐所列全部 %d 位成员：%s；参考图像仅提供各自五官骨相、发色与招牌饰品特征，各自保持独特的脸型、年龄感、神态与独立手臂动作，融合成一张自然流畅的真实合影，无边框无拼贴）：\n%s",
					len(plan.EnsembleMembers), strings.Join(plan.EnsembleMembers, "、"), identityText)
			}
		}
	} else if plan.SubjectPersonaID != "" {
		photographer := firstNonEmpty(strings.TrimSpace(plan.PhotographerName), "同伴")
		subject := firstNonEmpty(strings.TrimSpace(plan.SubjectName), plan.SubjectPersonaID)
		if plan.MediaType == "video" {
			mandatory += fmt.Sprintf("\n跨角色日常抓拍单人视频（画面仅出现【%s】本人 1 人）：这是由【%s】用手机从旁随手/悄悄录制的【%s】日常单人短视频。所附参考图和下列身份只锁定【%s】本人的五官骨相、发色、年龄与神态，拍摄者不出镜。保持自然呼吸、眨眼与小幅生活动态，节奏连贯真实。\n固定拍摄对象身份（%s）：\n%s",
				subject, photographer, subject, subject, subject, identityText)
		} else if isStylized {
			mandatory += fmt.Sprintf("\n跨角色单人风格化插画（画面仅出现【%s】本人 1 人）：参考图仅用于保留【%s】本人的发色、发型、瞳色、气质与招牌饰品特征，必须彻底按用户指定的非写实画风重绘，不保留三次元真人照片质感。\n固定角色身份（%s）：\n%s",
				subject, subject, subject, identityText)
		} else {
			mandatory += fmt.Sprintf("\n跨角色日常抓拍单人照（画面仅出现【%s】本人 1 人）：这是由【%s】用手机从旁随手/悄悄抓拍的【%s】日常单人生活照。所附参考图和下列身份仅用于保持【%s】本人的五官骨相、发色、年龄与神态，拍摄者不出镜。请完全按本次场景和动作自然变换头部朝向、姿势与镜头视角，呈现实拍第三视角生活瞬间。\n固定拍摄对象身份（%s）：\n%s",
				subject, photographer, subject, subject, subject, identityText)
		}
	} else if plan.AppearanceID != "" {
		if isStylized {
			mandatory += "\n角色视觉锚点（参考图和外观库仅用于锁定角色发色、发型、瞳色、气质与招牌饰品特征，必须彻底转换为用户指定的非写实画风，严禁输出三次元真人照片质感）：\n" + identityText
		} else {
			mandatory += "\n身份锚点（按当前外观库和参考图锁定五官、发型发饰、年轻年龄感与体态；头部朝向、姿势、穿搭、光线与景别完全按本次变量和镜头角度自然展开）：\n" + identityText
		}
	}
	if !isEnsemble && plan.AppearanceID != "" {
		targetCosID := firstNonEmpty(strings.TrimSpace(plan.SubjectPersonaID), strings.TrimSpace(plan.PersonaID))
		if cosAnchor := firstNonEmpty(strings.TrimSpace(plan.DailyMotifAnchor), personaDailyCosMotifAnchor(targetCosID)); cosAnchor != "" && !userRequestsPlainNoCosAccessories(plan.UserPrompt) {
			if userExplicitlyRequestsCosLook(plan.UserPrompt) {
				mandatory += "\n角色招牌 COS 造型要求（优先于常规日常穿搭）：完整还原角色标志性 COS 服饰与核心视觉辨识元素：" + cosAnchor
			} else {
				mandatory += "\n日常造型细节指引：服装随本次生活场景自然换穿现代日常私服，发型与小巧招牌饰品保留本人辨识特征即可（参考：" + cosAnchor + "）。"
			}
		}
	}
	if plan.AppearanceID != "" && !isEnsemble && strings.TrimSpace(plan.StylePrompt) != "" {
		mandatory += "\n独立默认风格（仅用于本次未指定的拍法、穿搭、场景和姿态，不得改变当前外观库的脸、年龄或体态；用户本次要求及否定约束优先于默认风格）：\n" + strings.TrimSpace(plan.StylePrompt)
	}
	if strings.TrimSpace(correction) != "" {
		mandatory += "\n修正上次成片的问题，但不新增用户未要求的固定颜色或背景：\n" + strings.TrimSpace(correction)
	}
	if plan.MediaType == "image" {
		if ratio := imageAspectRatioForPrompt(plan.UserPrompt); ratio != "" {
			mandatory += "\n本次照片比例：" + ratio + "；外观库、默认风格和随机变量中的方向描述不得覆盖此比例。"
		} else if isEnsemble {
			aspect := firstNonEmpty(strings.TrimSpace(plan.Variables["aspectRatio"]), "16:9")
			if isStylized {
				mandatory += "\n本次画幅比例：" + aspect + " 宽幅合影插画构图，保留充足环境留白与全员舒展空间。"
			} else {
				mandatory += "\n本次照片比例：" + aspect + " 真实合影画幅，保留充足环境留白与全身/半身舒展空间。"
			}
		}
	}
	parts := []string{mandatory}
	if plan.OutfitLength != "" && !isEnsemble {
		parts = append(parts, "用户未指定长度时外观库默认服装长度="+plan.OutfitLength+"；明确长度要求优先。独立样式中的默认穿搭优先于库服长，本次明确要求最高。")
	}
	if plan.AppearanceID != "" && !isEnsemble && visualLifestyleEnabled(plan.UserPrompt) {
		parts = append(parts, visualLifestyleInstruction(plan.MediaType))
	}
	if len(plan.Variables) > 0 {
		variables := []string{}
		for _, key := range []string{"primaryColor", "outfit", "outfitVariation", "scene", "camera", "capture", "cameraAngle", "headPose", "headSpread", "activity", "makeup", "action", "mood", "light", "time", "season", "continuity", "variationReason"} {
			if value := plan.Variables[key]; value != "" {
				variables = append(variables, key+"="+value)
			}
		}
		variablePrompt := "只用于未指定项目的本次随机变量，任何冲突均按用户要求：" + strings.Join(variables, "；")
		hasStrictVar := plan.Variables["capture"] != "" ||
			(plan.Style != nil && (len(plan.Style.SelfieTypes) > 0 || len(plan.Style.Outfits) > 0 || len(plan.Style.Scenes) > 0))
		if hasStrictVar {
			mandatory += "\n" + variablePrompt
		} else if isEnsemble && plan.MediaType != "video" {
			if len(mandatory)+1+len(variablePrompt) <= promptLimit {
				mandatory += "\n" + variablePrompt
			} else {
				parts = append(parts, variablePrompt)
			}
		} else {
			parts = append(parts, variablePrompt)
		}
	}
	if isEnsemble && len(mandatory) > promptLimit && strings.TrimSpace(identityText) != "" {
		// Safety valve for large custom ensemble appearance rosters: compress each
		// member line proportionally so every member remains represented inside promptLimit.
		excess := len(mandatory) - promptLimit
		if compactID := compactEnsembleIdentityToBudget(identityText, max(600, len(identityText)-excess-120)); compactID != "" && compactID != identityText {
			mandatory = strings.Replace(mandatory, identityText, compactID, 1)
		}
	}
	if isStylized {
		parts = append(parts, "风格化高质量成图要求：全画面笔触、色彩与光影统一在用户指定的非写实艺术画风内，人物比例舒展自然、五官与招牌发饰清晰可辨，无水印无拼贴边框。")
	} else if isEnsemble {
		parts = append(parts, "真实自然生活摄影合影，明确成年，自然肤质、合理解剖与空间透视，人物神态与肢体姿态松弛舒展。")
	} else if plan.AppearanceID != "" {
		parts = append(parts, "高清人像摄影质感，明确成年，通透好气色自然肤质、立体五官与光泽发丝，合理解剖和物理透视；没有固定禁用色。")
	}
	if plan.MediaType == "video" {
		motionTarget := firstNonEmpty(strings.TrimSpace(plan.SubjectPersonaID), strings.TrimSpace(plan.PersonaID))
		if motionAnchor := firstNonEmpty(strings.TrimSpace(plan.VideoMotionAnchor), personaVideoMotionAnchor(motionTarget)); motionAnchor != "" && !isEnsemble {
			parts = append(parts, motionAnchor)
		}
		parts = append(parts, "视频物理防崩坏要求：单镜头连贯完成 1 到 2 个自然细微动作，手部手指比例正常不畸变、五官眼神锁定参考图不中途换脸，头发与衣褶跟随真实重力自然摆动，光线肤色全程稳定。")
	}
	if plan.NSFWLevel != "" {
		parts = append(parts, compileNSFWVisualInstruction(plan.NSFWLevel))
	}
	if slug := strings.TrimSpace(plan.MusePromptSlug); slug != "" {
		if item, ok := lookupMusePromptBySlug(slug); ok {
			tmpl := strings.TrimSpace(item.PromptZh)
			if tmpl == "" {
				tmpl = strings.TrimSpace(item.PromptEn)
			}
			if tmpl != "" {
				parts = append(parts, fmt.Sprintf("【套用 Muse 导演模板·%s（仅复用镜头语言、分镜节奏、光线与音频控制，严禁覆盖上方角色外观身份）】\n%s",
					firstNonEmpty(item.TitleZh, item.TitleEn, item.Slug), tmpl))
			}
		}
	}
	if len(mandatory) > promptLimit {
		return "", errors.New("explicit visual requirements, identity and configured style exceed provider prompt limit; shorten the request or style")
	}
	result := mandatory
	for _, part := range parts[1:] {
		available := promptLimit - len(result) - 1
		if available <= 0 {
			break
		}
		result += "\n" + utf8Prefix(part, available)
	}
	return result, nil
}

func (a *AgentRuntime) draftEnsembleShotStoryboard(
	ctx context.Context,
	run runRecord,
	userPrompt string,
	members []string,
	scene string,
	shotType string,
	fallbackAction string,
	history []visualGenerationPlan,
) string {
	if a == nil || a.configStore == nil || a.configStore.db == nil || a.client == nil || len(members) < 2 {
		return ""
	}
	targets := a.contextualMediaCaptionTargets(ctx)
	if len(targets) == 0 {
		return ""
	}
	recentTypes := make([]string, 0, min(3, len(history)))
	for i := 0; i < min(3, len(history)); i++ {
		if st := strings.TrimSpace(history[i].Variables["shotType"]); st != "" {
			recentTypes = append(recentTypes, st)
		}
	}
	system := "你是生活感人像摄影导演。根据用户要求、场景和拍摄形式，设计一段 80~120 字的纯正向实拍合影分镜，只描述真实动作、坐站层次、手部小动作与各人不同朝向的视线，不要写任何“禁止/严禁/不要”否定句，不要提镜头参数或图片格式，直接输出一段中文描述。"
	if kind, _ := detectExplicitNonPhotorealStyle(userPrompt); kind != "" {
		system = "你是二次元与艺术插画合影分镜导演。根据用户要求的非写实画风、场景和画面形式，设计一段 80~120 字的纯正向合影构图分镜，只描述角色站位层次、生动可爱的互动动作与各人不同朝向的视线，严格贴合用户要求的画风（不要提摄影实拍或相机参数），不要写否定句，直接输出一段中文描述。"
	}
	var userDesc strings.Builder
	userDesc.WriteString("出场姐妹：" + strings.Join(members, "、"))
	if strings.TrimSpace(scene) != "" {
		userDesc.WriteString("\n场景：" + strings.TrimSpace(scene))
	}
	if strings.TrimSpace(shotType) != "" {
		userDesc.WriteString("\n拍摄形式：" + strings.TrimSpace(shotType))
	}
	if strings.TrimSpace(fallbackAction) != "" {
		userDesc.WriteString("\n参考氛围：" + strings.TrimSpace(fallbackAction))
	}
	if len(recentTypes) > 0 {
		userDesc.WriteString("\n近期已拍过需换个新鲜感：" + strings.Join(recentTypes, "、"))
	}
	userDesc.WriteString("\n用户要求：" + truncateRunes(strings.TrimSpace(userPrompt), 180))
	payload := map[string]any{
		"messages": []map[string]any{
			{"role": "system", "content": system},
			{"role": "user", "content": userDesc.String()},
		},
		"max_tokens":  220,
		"temperature": 0.9,
		"stream":      false,
	}
	sbCtx, cancel := context.WithTimeout(withoutStreamEventSink(ctx), 4000*time.Millisecond)
	defer cancel()
	completion, _, err := a.chatCompletionWithTargets(sbCtx, payload, targets, 0, nil)
	if err != nil || len(completion.Choices) == 0 {
		return ""
	}
	out := strings.TrimSpace(plainChatReply(completion.Choices[0].Message.Content))
	out = strings.Trim(out, `"'“”`)
	if runeCount(out) < 20 || runeCount(out) > 220 {
		return ""
	}
	return out
}

func compactEnsembleIdentityToBudget(identity string, maxBytes int) string {
	identity = strings.TrimSpace(identity)
	if identity == "" || len(identity) <= maxBytes {
		return identity
	}
	rawLines := strings.Split(identity, "\n")
	var header []string
	var memberLines []string
	for _, ln := range rawLines {
		trimmed := strings.TrimSpace(ln)
		if trimmed == "" {
			continue
		}
		if strings.HasPrefix(trimmed, "- ") {
			memberLines = append(memberLines, trimmed)
		} else {
			header = append(header, trimmed)
		}
	}
	if len(memberLines) == 0 {
		return utf8Prefix(identity, maxBytes)
	}
	headerText := strings.Join(header, "\n")
	remain := maxBytes - len(headerText) - 1
	if remain < len(memberLines)*48 {
		headerText = utf8Prefix(headerText, max(120, maxBytes/4))
		remain = maxBytes - len(headerText) - 1
	}
	perMember := max(48, (remain-len(memberLines))/len(memberLines))
	var out strings.Builder
	if headerText != "" {
		out.WriteString(headerText)
	}
	for _, ln := range memberLines {
		if out.Len() > 0 {
			out.WriteByte('\n')
		}
		out.WriteString(utf8Prefix(ln, perMember))
	}
	return utf8Prefix(out.String(), maxBytes)
}

func normalizeBuiltinVisualIdentity(value string) string {
	// Normalize only known built-in anchors in the generated context. Never
	// rewrite custom appearance-library records or infer identity from role name.
	if value == canonicalDoubaoVisualDescription {
		return strings.Split(value, "以室内咖啡店生活照作为身份锚点")[0] + "保持同一张脸、五官比例、发型、发色、年龄感和体态；现实手机摄影、真实肤质和细小发丝。"
	}
	if value == canonicalXiaomanVisualDescription {
		return strings.Split(value, "她的视觉气质比豆包")[0] + "保持同一张脸、五官比例、发型、发色、年龄感和体态；真实手机摄影、自然肤质和合理物理比例。"
	}
	return strings.TrimSpace(value)
}

func detectExplicitNonPhotorealStyle(prompt string) (string, string) {
	for _, clause := range visualConstraintClauses(prompt) {
		check := func(markers []string) bool {
			for _, marker := range markers {
				if index := strings.Index(clause, marker); index >= 0 && !visualClauseNegated(clause[:index]) {
					return true
				}
			}
			return false
		}
		switch {
		case check([]string{"q版", "q 版", "萌版", "大头贴", "粘土", "黏土", "盲盒", "手办", "chibi", "sd版"}):
			return "chibi", "【最高优先级画风指令：Q版萌系插画/手办风（覆盖默认写实摄影）】必须彻底脱离三次元真人照片材质！所附参考图仅用于提取角色的发色、发型、瞳色与招牌饰品元素，将人物完整重绘为精致可爱的 Q 版二头身/三头身萌系插画（干净线条、明亮通透上色、灵动 Q 版大眼与俏皮神态），严禁输出真人照片或 COS 实拍。"
		case check([]string{"像素", "pixel art", "pixel"}):
			return "pixel", "【最高优先级画风指令：精致像素艺术风（覆盖默认写实摄影）】必须彻底脱离三次元真人照片材质！所附参考图仅用于提取发色、发型与招牌饰品特征，完整重绘为清晰细腻的复古像素风插画，严禁输出真人实拍照片。"
		case check([]string{"水彩", "油画", "国风插画", "古风插画", "水墨", "工笔", "绘本", "彩铅", "素描", "手绘", "watercolor", "oil painting"}):
			return "painting", "【最高优先级画风指令：艺术绘画插画风（覆盖默认写实摄影）】必须彻底脱离三次元真人照片材质！所附参考图仅用于保留角色的发色、发型、气质与招牌饰品，完整按照用户指定的绘画媒介与笔触重新绘制为艺术画作，严禁输出真实摄影照片。"
		case check([]string{"3d", "皮克斯", "迪士尼", "pixar", "disney", "cg渲染", "3d卡通", "3d动画"}):
			return "3d_cartoon", "【最高优先级画风指令：3D 动画电影渲染风（覆盖默认写实摄影）】必须彻底脱离三次元真人照片材质！所附参考图仅用于保留角色的发色、发型、瞳色与招牌饰品，完整重绘为精致 3D 动画电影角色渲染风格，严禁输出真实照片质感。"
		case check([]string{"二次元", "动漫", "日漫", "番剧", "漫画", "漫改", "卡通", "插画", "立绘", "赛璐璐", "厚涂", "2d", "anime", "manga", "cel shading", "illustration"}):
			return "anime", "【最高优先级画风指令：纯正 2D 日系二次元动漫插画风（覆盖默认写实摄影）】必须彻底脱离三次元真人照片与现实摄影质感！所附参考图及角色档案仅用于提取各角色的发色、发型、瞳色、年龄气质与招牌饰品（如发箍、发夹、龙角、耳饰等）；必须将全员完整重绘为高画质纯正 2D 日系二次元动画/游戏立绘插画（干净流畅的二次元描线、通透赛璐璐/日系厚涂光影、精致动漫瞳孔高光与灵动二次元表情），严禁保留真人皮肤毛孔、相机摄影质感或真人 COS 照片效果。"
		}
	}
	return "", ""
}

func sanitizePhotorealIdentityForStylized(identity string) string {
	if strings.TrimSpace(identity) == "" {
		return ""
	}
	return strings.TrimSpace(visualStylizedReplacer.Replace(identity))
}

func visualLifestyleEnabled(prompt string) bool {
	if kind, _ := detectExplicitNonPhotorealStyle(prompt); kind != "" {
		return false
	}
	for _, clause := range visualConstraintClauses(prompt) {
		for _, marker := range []string{"跳舞", "舞蹈", "舞台", "棚拍", "影棚", "写真", "商业大片", "时尚大片", "电影感", "电影风", "韩流", "韩风", "k-pop", "kpop", "dance", "dancing", "cinematic", "studio lighting", "stage performance"} {
			if index := strings.Index(clause, marker); index >= 0 && !visualClauseNegated(clause[:index]) {
				return false
			}
		}
	}
	return true
}

func visualLifestyleInstruction(kind string) string {
	common := "只补充用户未指定的部分，下面只是轻量方向，不要求每项同时出现；每次随机保留少数细节。明确风格、构图、动作和衣着要求优先。沿用已确认的角色虚构情境，不把聊天情境当作真实人类事实，不把用户说的‘我在办公室’当作角色所在地。"
	if kind == "video" {
		return common + "像真实相机记录同一次生活瞬间：同一场景、同一套衣服、单镜头，一个主要小动作配自然眨眼或呼吸，保留真实短暂停顿。按选定构图取景，不安排表演、转场、慢动作或换装；用户明确要求舞蹈时照办。自然肤质，脸清楚，不固定杯子或背景。"
	}
	return common + "像真实手机原生相机随手记录一个具体生活瞬间：先有拍摄缘由和手头小事（刚回家、等外卖、收拾桌面、出门前、散步停一下等），再决定表情和动作；允许桌面杂物、衣物褶皱、未整理的小角落或环境中的自然信息入镜。前置自拍、朋友随手拍、定时拍、镜面拍等视角轮换，不固定人物居中或正面站立；轻微构图偏移、自然裁切和局部光线不均可以保留。按选定构图取景，手机成像质感不等于人物举手机或照镜；全身照使用合理拍摄距离，头脚完整入镜。角度和姿势自然，脸仍清晰、自然肤质，不过度磨皮。衣物保留真实材质和自然褶皱，不固定背景、杯子或摆拍道具，不生成棚拍、海报、壁纸或商业宣传图。"
}

type visualLifestyleMoment struct {
	scene, place, markers, action, activity string
	outdoors                                bool
}

var visualLifestyleMoments = []visualLifestyleMoment{
	{"桌边短暂休息", "桌边", "桌边|书桌|办公桌|电脑|笔记本|托腮|办公室|desk|laptop", "手托着脸停一会儿，自然看向手机", "桌边休息的片刻", false},
	{"沙发边放松片刻", "沙发边", "沙发|客厅|sofa|living room", "靠着坐稳，放松肩膀后自然看向手机", "坐下来歇一会儿", false},
	{"厨房操作台旁", "厨房操作台旁", "厨房|备餐|做饭|kitchen", "暂时放下手边的餐具，抬眼看向手机", "简单备餐间隙", false},
	{"玄关出门前", "玄关", "玄关|门口|entrance", "停在原地轻轻整理头发", "出门前的短暂停留", false},
	{"阳台边短暂停留", "阳台边", "阳台|露台|balcony", "手臂自然放松，轻轻转头看向手机", "阳台边歇一会儿", true},
	{"楼下步道", "楼下步道", "楼下|散步|小区|公园|步道|park", "放慢脚步，自然看向手机", "楼下散步的片刻", true},
	{"窗边翻书", "窗边", "窗边|看书|阅读|书房|书店|window|reading", "手指停在书页边，抬眼看向手机", "翻书间隙", false},
	{"餐桌边收拾餐具", "餐桌边", "餐桌|饭后|吃饭|dining table", "放下手边的餐具，自然停顿一下", "饭后整理的片刻", false},
	{"床边整理小物", "床边", "床边|卧室|整理东西|收拾东西|bedroom|bed", "把手边的小物放好后停一下", "出门前整理东西的间隙", false},
	{"便利店门口等人", "便利店门口", "便利店|小超市|买饮料|convenience store|supermarket", "拿着刚买的小饮料，抬眼看向镜头", "买东西顺便停一下", false},
	{"电梯口等电梯", "电梯口", "电梯|楼道|电梯口|elevator|hallway", "按完按钮后站到一旁，自然看向镜头", "等电梯的片刻", false},
	{"窗边照料绿植", "窗边", "绿植|植物|浇水|花盆|plant|watering", "放下小水壶，回头看一眼镜头", "照料植物的间隙", false},
	{"花店玻璃门前", "花店门口", "花店|鲜花|花束|florist|flower shop", "轻嗅手里一束鲜花抬头看过来", "逛街挑鲜花的片刻", true},
	{"海滨木栈道散步", "海滨栈道", "海滨|海风栈道|木栈道|boardwalk", "迎着微风拢一下耳侧发丝回头笑看镜头", "吹海风散步时", true},
	{"江畔长廊落日下", "江畔长廊", "江边|江畔|河畔|河边|river|waterfront", "靠在白色栏杆旁，迎着晚风自然望向镜头", "江边吹风驻足片刻", true},
	{"艺术展厅光影墙前", "美术馆展厅", "美术馆|画廊|艺术展|展览|museum|gallery|exhibition", "站在艺术装置与纯色墙面前侧身回眸", "看展打卡时", false},
	{"城市商业街霓虹橱窗前", "霓虹街头", "商业街|步行街|逛街|橱窗|霓虹|street|shopping", "站在明亮缤纷的街景橱窗前自然回头", "夜间压马路逛街", true},
	{"天台露台夜景灯串下", "露台灯串下", "天台|夜景|灯串|rooftop|night view", "微倚露台栏杆在暖黄灯串光影中望向镜头", "天台吹晚风看夜景", true},
	{"日系甜品店窗边卡座", "甜品店", "甜品店|蛋糕店|奶茶店|bakery|dessert|cafe", "刚挑好桌上的精致甜点抬头微笑", "午后逛街歇脚吃甜品", false},
	{"文创夜集灯笼街角", "文创夜集", "夜市|集市|市集|夜集|market|night market", "穿梭在挂满暖黄灯笼的手作摊位间回眸", "逛周末文创市集", true},
	{"银杏林荫道树影下", "银杏林荫道", "林荫道|银杏|梧桐|树影|avenue|trees", "踩过阳光斑驳的林荫小路侧脸看过来", "街头悠闲散步", true},
	{"高层落地窗观景厅", "高空观景窗前", "落地窗|天际线|观景|skyline", "站在能眺望城市楼宇霓虹的高层大窗前", "夜景高空歇脚", false},
	{"法式复古烘焙屋门口", "烘焙坊门口", "面包店|烘焙|可颂|croissant", "拎着牛皮纸面包袋站在法式木门旁浅笑", "买完刚出炉面包时", true},
	{"公园湖畔长椅歇脚", "公园湖畔", "湖边|湖畔|长椅|lake|bench", "坐在湖边林荫木椅上微风拂发望向镜头", "周末湖边晒太阳", true},
	{"深夜安静温馨书屋", "深夜书屋", "书屋|书房|书店|夜读", "站在暖光书墙旁随意挑书时抬头一笑", "夜晚逛书店片刻", false},
}

// These are deliberately ordinary phone-camera placements rather than photo
// studio poses. A small amount of off-centre framing helps the result feel
// like a real message sent from a phone instead of a catalogue portrait.
var visualLifestyleCameraAngles = []string{
	"手机与眼睛大致同高，人物略偏画面一侧，保留一点周围环境",
	"手机略高于眼睛一点点的自然俯拍，保留桌面或地面边缘",
	"与视线齐平的柔和近距离平视视角，凸显精致小巧下颌线，严禁低机位仰拍显脸宽",
	"侧前方平视，身体不完全正对镜头，构图有轻微偏移",
	"从门框或桌角旁边随手拍入，保留一点自然前景遮挡",
}

func visualLifestyleCameraAngle(prompt string, seed *uint64, previous string) string {
	for _, clause := range visualConstraintClauses(prompt) {
		if videoHasAny(clause, "俯拍", "仰拍", "平视", "侧前", "侧面", "正面", "背后", "低机位", "高机位", "机位", "角度", "from above", "from below", "eye level") && !visualClauseNegated(clause) {
			return "按用户明确指定的机位、角度和构图执行，不追加默认机位"
		}
	}
	choices := make([]string, 0, len(visualLifestyleCameraAngles))
	for _, value := range visualLifestyleCameraAngles {
		if value != previous {
			choices = append(choices, value)
		}
	}
	if len(choices) == 0 {
		choices = append(choices, visualLifestyleCameraAngles...)
	}
	return visualChoice(seed, choices)
}

var visualLifestyleSubjects = regexp.MustCompile(`(?i)我们|我|你|\b(?:we|i|you)\b`)
var visualLifestyleEnglishAction = regexp.MustCompile(`(?i)\b(?:sit|sitting|stand|standing|lie|lying|walk|walking|run|running|dance|dancing|pose|read|reading)\b`)

func visualRoleLocationClause(clause string) string {
	clause = strings.ToLower(strings.TrimSpace(clause))
	positions := [][2]int{}
	userSubject := false
	for _, match := range visualLifestyleSubjects.FindAllStringIndex(clause, -1) {
		subject := clause[match[0]:match[1]]
		isRole := subject == "你" || subject == "you"
		prefix := strings.TrimSpace(clause[:match[0]])
		if !isRole && (strings.HasSuffix(prefix, "给") || strings.HasSuffix(prefix, "帮") || strings.HasSuffix(prefix, "为") || strings.HasSuffix(prefix, "让") || strings.HasSuffix(prefix, "告诉") || strings.HasSuffix(prefix, "替")) {
			continue
		}
		positions = append(positions, [2]int{match[0], match[1]})
		userSubject = userSubject || !isRole
	}
	if !userSubject {
		return clause
	}
	for index := len(positions) - 1; index >= 0; index-- {
		position := positions[index]
		subject := clause[position[0]:position[1]]
		if subject != "你" && subject != "you" {
			continue
		}
		end := len(clause)
		if index+1 < len(positions) {
			end = positions[index+1][0]
		}
		candidate := strings.TrimSpace(clause[position[0]:end])
		if strings.HasPrefix(candidate, "你的") || videoHasAny(candidate, "你在干嘛", "你在做什么", "你在哪", "你在忙什么", "what are you", "where are you") {
			continue
		}
		if candidate != subject {
			prefix := strings.TrimSpace(clause[:position[0]])
			if visualNegationSuffix.MatchString(prefix) || strings.HasSuffix(prefix, "不想看") || strings.HasSuffix(prefix, "不要看") || strings.HasSuffix(prefix, "别拍") {
				return "不要" + candidate
			}
			return candidate
		}
	}
	return ""
}

func visualUserLocationClause(clause string) bool {
	return strings.TrimSpace(clause) != "" && visualRoleLocationClause(clause) == ""
}

func visualLifestyleActionSpecified(prompt string) bool {
	for _, clause := range visualConstraintClauses(prompt) {
		clause = visualRoleLocationClause(clause)
		if clause == "" {
			continue
		}
		markers := []string{"坐着", "坐下", "坐在", "坐姿", "你坐", "坐一会", "站着", "站在", "站立", "站姿", "你站", "站一会", "躺着", "躺在", "躺下", "躺姿", "你躺", "躺一会", "走路", "走着", "走几步", "走两步", "你走", "你跑", "散步", "跑步", "跳舞", "舞蹈", "托腮", "趴着", "靠着", "倚着", "看书", "阅读", "回头", "转头", "转身", "抬头", "低头", "歪头", "挥手", "举手", "举起", "举杯", "拿着", "拿起", "拿杯", "端着", "手势", "备餐", "做饭", "吃饭", "喝水", "喝茶", "喝一口", "打字", "刷手机"}
		markers = append(markers, "坐稳", "站稳", "侧身", "整理衣摆", "整理衣服", "拿手机", "举手机", "手持手机", "看手机")
		markers = append(markers, visualLifestyleEnglishAction.FindAllString(clause, -1)...)
		for _, marker := range markers {
			if index := strings.Index(clause, marker); index >= 0 && !visualClauseNegated(clause[:index]) {
				return true
			}
		}
		if clause == "坐" || clause == "站" || clause == "躺" || clause == "走" || clause == "跑" {
			return true
		}
	}
	return false
}

func visualLifestyleVariables(prompt string, now time.Time, seed uint64, outfitLength string, previousScene string) map[string]string {
	selected := -1
	explicitScene := false
	explicitAction := visualLifestyleActionSpecified(prompt)
	for _, clause := range visualConstraintClauses(prompt) {
		clause = visualRoleLocationClause(clause)
		if clause == "" || visualClauseNegated(clause) {
			continue
		}
		clauseScene := -1
		for index, moment := range visualLifestyleMoments {
			if videoHasAny(clause, strings.Split(moment.markers, "|")...) {
				clauseScene = index
				break
			}
		}
		if clauseScene >= 0 || visualSceneSpecified(clause) {
			selected, explicitScene = clauseScene, true
		}
	}
	if !explicitScene && !explicitAction {
		choices := []int{0, 1, 3, 4, 5, 6, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 19, 21, 22, 23, 24}
		switch hour := now.Hour(); {
		case hour < 6 || hour >= 22:
			choices = []int{0, 1, 6, 8, 10, 16, 17, 18, 20, 22, 24}
		case hour < 9 || hour >= 17 && hour < 20:
			choices = []int{1, 2, 3, 4, 5, 7, 8, 9, 10, 11, 12, 13, 14, 15, 17, 18, 19, 20, 22, 23}
		}
		candidates := []string{}
		for _, index := range choices {
			if visualLifestyleMoments[index].scene != previousScene {
				candidates = append(candidates, visualLifestyleMoments[index].scene)
			}
		}
		chosen := visualChoice(&seed, candidates)
		for index, moment := range visualLifestyleMoments {
			if moment.scene == chosen {
				selected = index
				break
			}
		}
	}
	// Unlisted explicit places still get neutral actions, not an unrelated room.
	moment := visualLifestyleMoment{"用户明确指定的场景", "", "", "短暂停下手头的事，自然看向手机", "在指定环境中随手记录一刻", false}
	if selected >= 0 {
		moment = visualLifestyleMoments[selected]
	}
	if explicitAction {
		if !explicitScene {
			moment.scene = "与本次明确动作相符的环境，不额外指定地点"
		} else if selected >= 0 {
			moment.scene = moment.place
		}
		moment.action = "遵循本次明确动作与姿势，不追加其他动作"
		moment.activity = "接续本次明确动作，不新增另一项活动"
	}
	tops := []string{"棉质上衣", "柔软针织衫", "轻便衬衫"}
	if now.Month() >= time.June && now.Month() <= time.August {
		tops = []string{"轻薄棉质短袖", "透气短袖衬衫", "轻薄休闲上衣"}
	}
	top := visualChoice(&seed, tops)
	outfit := top + "配轻便下装，有自然穿着褶皱"
	switch outfitLength {
	case "short":
		outfit = "短款" + top + "配膝上短裙或短裤，有自然穿着褶皱"
	case "long":
		outfit = top + "配长裙或长裤，有自然穿着褶皱"
	}
	if moment.outdoors && (now.Month() == time.December || now.Month() <= time.February) {
		outfit += "，外搭保暖外套，不改变已指定的下装长度"
	}
	light := "已有室内环境光，脸部清楚，允许轻微明暗差"
	if now.Hour() >= 6 && now.Hour() < 19 {
		light = "现场自然环境光，脸部清楚，不过度补光"
	} else if moment.outdoors {
		light = "现场已有的照明，脸部清楚，不添加舞台灯效"
	}
	if explicitAction && !explicitScene {
		light = "实际场景已有环境光，脸部清楚，不假定室内或室外"
	}
	return map[string]string{
		"scene": moment.scene, "outfit": outfit, "action": moment.action, "activity": moment.activity,
		"mood": "灵动自然有神采的上镜神情", "makeup": "精致清透高级上镜妆造，冷白通透细腻好气色肤质，眼眸清澈明亮有高光", "light": light,
		"cameraAngle": visualLifestyleCameraAngle(prompt, &seed, ""),
	}
}

var visualConstraintNegations = regexp.MustCompile(`(?i)不要|不想|不用|别|不|禁止|避免|拒绝|\b(?:no|not|without|avoid|don't)\s+`)

// Identify constrained dimensions, including exclusions. This normalized text
// is never sent to a provider or treated as a positive user instruction.
func visualConstraintSubjects(prompt string) string {
	return visualConstraintNegations.ReplaceAllString(prompt, "")
}

func explicitVisualContinuity(prompt string) bool {
	for _, clause := range visualConstraintClauses(prompt) {
		for _, marker := range []string{"同一场景", "同一个场景", "同个场景", "同一地点", "同个地方", "同一个地方", "接着拍", "刚才那张", "同一套", "同一件衣服", "衣服不换", "不换衣服", "保持场景", "场景不换"} {
			if index := strings.Index(clause, marker); index >= 0 {
				prefix := strings.TrimSpace(clause[:index])
				if !visualClauseNegated(prefix) && !visualNegationSuffix.MatchString(prefix) {
					return true
				}
			}
		}
	}
	return false
}

func applyVisualContinuity(current *visualGenerationPlan, previous *visualGenerationPlan) {
	if previous == nil || !explicitVisualContinuity(current.UserPrompt) {
		return
	}
	prompt := strings.ToLower(current.UserPrompt)
	constraints := visualConstraintSubjects(prompt)
	keys := []string{}
	if !visualSceneSpecified(constraints) && !videoHasAny(prompt, "换场景", "换个场景", "换一个场景", "换地点", "换个地方", "change location", "different scene") {
		keys = append(keys, "scene", "light")
		if !visualLifestyleActionSpecified(constraints) && current.Variables["captureMode"] == "" {
			keys = append(keys, "activity", "action")
		}
	}
	outfitRequest := visualContinuityReplacer.Replace(prompt)
	if !visualPlanOutfitSpecified(outfitRequest) && !visualOutfitLengthSpecified(outfitRequest) && current.OutfitLength == previous.OutfitLength {
		keys = append(keys, "outfit")
		color, forbidden := explicitVisualColor(prompt)
		if color == "" && !forbidden[previous.Variables["primaryColor"]] {
			keys = append(keys, "primaryColor")
		}
	}
	for _, key := range keys {
		if value := previous.Variables[key]; value != "" {
			if key == "scene" && visualLifestyleActionSpecified(constraints) {
				for _, moment := range visualLifestyleMoments {
					if value == moment.scene {
						value = moment.place
						break
					}
				}
			}
			current.Variables[key] = value
			if key == "scene" {
				current.Variables["sourceScene"] = previous.Variables["sourceScene"]
			}
		}
	}
	if len(keys) > 0 {
		current.Variables["continuity"] = "沿用同会话近期已交付媒体的场景或衣着计划；当前明确变更优先，不声称画面已被逐像素核实"
	}
}

// Only delivered, QA-selected media in the persisted run's exact scope can
// establish continuity. A saved plan alone is not evidence of a produced image.
func (a *AgentRuntime) continuingVisualPlan(ctx context.Context, run runRecord, current visualGenerationPlan, now time.Time) (*visualGenerationPlan, error) {
	if !explicitVisualContinuity(current.UserPrompt) || current.AppearanceID == "" || current.ReferenceDigest == "" || a == nil || a.db == nil {
		return nil, nil
	}
	rows, err := a.db.QueryContext(ctx, `SELECT p.output_cipher,q.output_cipher,f.kind,f.local_path,d.payload_json
		FROM agent_runs c JOIN agent_runs r ON r.id<>c.id
		AND r.transport=c.transport AND r.transport_instance=c.transport_instance
		AND r.agent_instance_id=c.agent_instance_id AND r.memory_namespace=c.memory_namespace
		AND r.conversation_ref=c.conversation_ref AND r.sender_ref=c.sender_ref
		AND r.persona_id=c.persona_id AND r.thread_key=c.thread_key
		JOIN agent_deliveries d ON d.run_id=r.id AND d.status='delivered' AND d.phase='terminal'
		JOIN agent_task_steps p ON p.run_id=r.id AND p.kind='tool' AND p.name=? AND p.status='succeeded'
		JOIN agent_task_steps q ON q.run_id=r.id AND q.kind='tool' AND q.status='succeeded'
		JOIN agent_task_artifacts f ON f.run_id=r.id AND f.step_id=q.id AND f.kind IN ('image','video')
		WHERE c.id=? AND r.state='delivered' AND q.name='media_quality:'||f.kind
		AND julianday(d.updated_at) BETWEEN julianday(?) AND julianday(?)
		AND julianday(r.created_at)<=julianday(c.created_at)
		AND (?='' OR EXISTS (SELECT 1 FROM platform_sent_delivery_parts sent WHERE sent.delivery_id=d.id AND sent.message_id=?))
		ORDER BY julianday(d.updated_at) DESC,p.created_at DESC LIMIT 32`, visualPlanName(current.AppearanceID), run.ID,
		now.Add(-30*time.Minute).UTC().Format(time.RFC3339Nano), now.UTC().Format(time.RFC3339Nano), run.ReplyToMessageID, run.ReplyToMessageID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var planCipher, qaCipher []byte
		var kind, path, payload string
		if err = rows.Scan(&planCipher, &qaCipher, &kind, &path, &payload); err != nil {
			return nil, err
		}
		var plan visualGenerationPlan
		var qa mediaQualityReceipt
		var delivered transportDeliveryMessage
		if len(planCipher) == 0 || len(qaCipher) == 0 {
			continue
		}
		plain, decodeErr := a.decrypt(planCipher)
		if decodeErr != nil {
			return nil, decodeErr
		}
		if err = json.Unmarshal(plain, &plan); err != nil {
			return nil, err
		}
		plain, decodeErr = a.decrypt(qaCipher)
		if decodeErr != nil {
			return nil, decodeErr
		}
		if err = json.Unmarshal(plain, &qa); err != nil {
			return nil, err
		}
		if err = json.Unmarshal([]byte(payload), &delivered); err != nil {
			return nil, err
		}
		selected := qa.SelectedAttempt
		if plan.AppearanceID != current.AppearanceID || plan.AppearanceRevision != current.AppearanceRevision ||
			plan.BindingRevision != current.BindingRevision || plan.ReferenceDigest != current.ReferenceDigest ||
			plan.UserPrompt == "" || plan.Prompt == "" || plan.OperationID == "" || plan.OperationID != qa.OperationID ||
			plan.MediaType != kind || qa.MediaType != kind || selected != plan.Attempt || selected < 0 || selected >= len(qa.Attempts) || selected >= len(qa.Results) {
			continue
		}
		if qa.Attempts[selected].Attempt != selected || qa.Attempts[selected].GenerationStatus != "completed" {
			continue
		}
		concrete := true
		for _, key := range []string{"scene", "outfit", "camera"} {
			value := strings.TrimSpace(plan.Variables[key])
			if value == "" || containsAnyText(value, []string{"用户明确", "按用户", "expired"}) {
				concrete = false
			}
		}
		if !concrete || path == "" {
			continue
		}
		for _, generated := range qa.Results[selected].Attachments {
			for _, sent := range delivered.Attachments {
				if generated.Kind == kind && sent.Kind == kind && generated.LocalPath == path && sent.LocalPath == path {
					return &plan, nil
				}
			}
		}
	}
	return nil, rows.Err()
}

func isVisualFollowUpPoseRequest(prompt string) bool {
	lower := strings.ToLower(strings.TrimSpace(prompt))
	if lower == "" {
		return false
	}
	for _, kw := range []string{"换个姿势", "换个角度", "再来一张", "全身看看", "近一点", "侧面看看", "拉远一点", "再拍一张"} {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

func applyRecentPhotoFollowUpAnchor(plan *visualGenerationPlan, prompt string, anchor recentPhotoAnchor) {
	if plan == nil || plan.Variables == nil || !isVisualFollowUpPoseRequest(prompt) {
		return
	}
	constraints := visualConstraintSubjects(prompt)
	if !visualSceneSpecified(constraints) && strings.TrimSpace(anchor.Scene) != "" {
		plan.Variables["scene"] = strings.TrimSpace(anchor.Scene)
	}
	if !visualOutfitSpecified(constraints) && strings.TrimSpace(anchor.Outfit) != "" {
		plan.Variables["outfit"] = strings.TrimSpace(anchor.Outfit)
	}
}

// This is the canonical text anchor for Doubao's confirmed visual identity.
// Clothing, pose, and scene remain variable in the image/video directors.
const canonicalDoubaoVisualDescription = "明确成年的中国年轻女性，约二十二至二十五岁；清透自然的浅肤色，小巧柔和的鹅蛋脸，深棕色偏圆的杏眼，平直自然眉，小巧鼻梁，柔和粉色唇，五官精致但不网红模板化。深棕近黑的长直发，轻薄自然的侧分刘海，发丝贴近脸颊，发量自然，禁止扎发、马尾和大波浪；身形纤细匀称，气质安静、亲切、略带俏皮。以室内咖啡店生活照作为身份锚点：温暖室内光、奶油色内搭和薄开衫、侧脸看向镜头的自然状态只用于锁定脸部气质，不固定后续服装、动作或场景。保持同一张脸、五官比例、发型、发色、年龄感和体态；现实手机摄影、真实肤质和细小发丝。若用户未指定场景，不要默认公园草地或户外阳光。禁止运动装、紫色紧身上衣、固定爱心手势、固定同一套衣服、网红模板脸、幼态脸和换脸。"

// Xiaoman's clothing can vary by scene, but the default silhouette stays
// short, light, and adult without turning the prompt explicit.
const canonicalXiaomanVisualDescription = "明确成年的中国年轻女性，约二十二至二十五岁；黑色长卷发或自然大波浪、轻薄刘海，五官甜而明艳，眼神灵动并带一点从容的挑衅感；精致淡妆、自然肤质和真实发丝，身材丰满匀称、腰臀线条健康。她的视觉气质比豆包更热、更鲜活、更会展示穿搭：优先短款、轻薄、合身的成年女性时装，短款上衣、短裙、短裤、短款连衣裙、长靴和丝袜均可；裙摆或裤脚明确在膝盖以上，优先露出清晰腿部比例，避免过膝长裙、长款上衣、宽大遮挡和厚重叠穿。性感来自剪裁、姿态、材质和氛围，不靠裸露。保持同一张脸、五官比例、发型、发色、年龄感和体态；场景、机位、动作、妆容细节和穿搭随时间与话题变化，可用全身、半身、镜面、街拍、楼梯、咖啡店、运动场或夜景。使用真实手机摄影、自然环境光、真实皮肤纹理和合理物理比例。避免白T恤端杯子的通用写真、居家睡衣、企业宣传照、过度磨皮、幼态脸、固定网红模板、固定构图和固定背景。不得读取或复用豆包的头像、主参考图、视觉描述和构图习惯。"
