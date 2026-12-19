package main

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	nisooPackFormatName    = "nisoo-pack"
	nisooPackFormatVersion = 1
	nisooPackLicenseNotice = "user-or-official-see-CONTENT_LICENSE.md"
	nisooPackMaxBytes      = 8 << 20
	nisooPackRollbackKeep  = 10
)

var nisooPackRollbackIDPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{6,96}$`)

type nisooPackSkill struct {
	ID                 string   `json:"id"`
	Name               string   `json:"name"`
	Description        string   `json:"description,omitempty"`
	Instructions       string   `json:"instructions"`
	Enabled            bool     `json:"enabled"`
	ActivationMode     string   `json:"activationMode,omitempty"`
	Triggers           []string `json:"triggers,omitempty"`
	AttachmentKinds    []string `json:"attachmentKinds,omitempty"`
	RequiredTools      []string `json:"requiredTools,omitempty"`
	RequiredMCPServers []string `json:"requiredMcpServers,omitempty"`
	AllowedAuthorities []string `json:"allowedAuthorities,omitempty"`
	PersonaIDs         []string `json:"personaIds,omitempty"`
	Priority           int      `json:"priority"`
	CreatedAt          string   `json:"createdAt,omitempty"`
	UpdatedAt          string   `json:"updatedAt,omitempty"`
}

type nisooPackDocument struct {
	Format              string                     `json:"format"`
	FormatVersion       int                        `json:"formatVersion"`
	ExportedAt          string                     `json:"exportedAt"`
	SourceVersion       string                     `json:"sourceVersion"`
	SchemaVersion       int                        `json:"schemaVersion"`
	ContentLicense      string                     `json:"contentLicense"`
	Personas            []nativePersona            `json:"personas"`
	RuntimeProfiles     []personaRuntimeProfile    `json:"runtimeProfiles,omitempty"`
	AppearanceLibraries []proSyncAppearanceLibrary `json:"appearanceLibraries,omitempty"`
	Voices              []personaVoiceRecord       `json:"voices,omitempty"`
	Traits              []nativePersonaTrait       `json:"traits,omitempty"`
	Samples             []nativePersonaSample      `json:"samples,omitempty"`
	Worldbook           []nativeWorldbookEntry     `json:"worldbook,omitempty"`
	SharedWorldbooks    []sharedWorldbookRecord    `json:"sharedWorldbooks,omitempty"`
	Skills              []nisooPackSkill           `json:"skills,omitempty"`
}

type nisooPackConflict struct {
	PersonaID    string `json:"personaId"`
	ExistingName string `json:"existingName"`
	IncomingName string `json:"incomingName"`
}

type nisooPackPersonaPreview struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Description    string `json:"description,omitempty"`
	Exists         bool   `json:"exists"`
	WorldbookCount int    `json:"worldbookCount"`
	TraitCount     int    `json:"traitCount"`
	SampleCount    int    `json:"sampleCount"`
	HasVoice       bool   `json:"hasVoice"`
}

type nisooPackValidationResult struct {
	Digest         string                    `json:"sha256"`
	Authors        []string                  `json:"authors"`
	Dependencies   []string                  `json:"dependencies"`
	OK             bool                      `json:"ok"`
	Valid          bool                      `json:"valid"`
	DetectedFormat string                    `json:"detectedFormat"`
	FormatVersion  int                       `json:"formatVersion"`
	ContentLicense string                    `json:"contentLicense,omitempty"`
	SecretFindings []string                  `json:"secretFindings"`
	Conflicts      []nisooPackConflict       `json:"conflicts"`
	Warnings       []string                  `json:"warnings"`
	Personas       []nisooPackPersonaPreview `json:"personas"`
	Summary        map[string]int            `json:"summary"`
}

type nisooPackImportRequest struct {
	PreviewDigest string          `json:"previewDigest,omitempty"`
	Pack          json.RawMessage `json:"pack,omitempty"`
	Strategy      string          `json:"strategy,omitempty"` // merge | overwrite | copy_as_new
	DryRun        bool            `json:"dryRun,omitempty"`
}

type nisooPackRollbackSnapshot struct {
	RollbackID         string            `json:"rollbackId"`
	CreatedAt          string            `json:"createdAt"`
	Strategy           string            `json:"strategy"`
	CreatedPersonaIDs  []string          `json:"createdPersonaIds"`
	AffectedPersonaIDs []string          `json:"affectedPersonaIds"`
	PreviousPack       nisooPackDocument `json:"previousPack"`
}

type nisooPackRollbackRequest struct {
	RollbackID string `json:"rollbackId"`
}

func (a *AgentRuntime) handleNisooPack(w http.ResponseWriter, r *http.Request, path string) error {
	switch path {
	case "/api/v1/nisoo-pack/history":
		if r.Method != http.MethodGet {
			return mgmtMethodNotAllowed()
		}
		if !isSchemaReady(a.configStore.db, "pack_journal_schema") {
			if _, err := a.configStore.db.Exec(packJournalSchema); err != nil {
				return err
			}
			markSchemaReady(a.configStore.db, "pack_journal_schema")
		}
		rows, err := a.configStore.db.QueryContext(r.Context(), `SELECT id,installed FROM nisoo_installations ORDER BY rowid DESC`)
		if err != nil {
			return err
		}
		defer rows.Close()
		items := []map[string]string{}
		for rows.Next() {
			var id, at string
			if err = rows.Scan(&id, &at); err != nil {
				return err
			}
			items = append(items, map[string]string{"id": id, "installed": at})
		}
		if err = rows.Err(); err != nil {
			return err
		}
		w.Header().Set("Cache-Control", "no-store")
		mgmtWriteData(w, 200, items)
		return nil
	case "/api/v1/nisoo-pack/export":
		if r.Method != http.MethodGet {
			return mgmtMethodNotAllowed()
		}
		personaIDs := parseNisooPackPersonaFilter(r)
		pack, err := a.exportNisooPack(personaIDs)
		if err != nil {
			return err
		}
		if r.URL.Query().Get("download") == "1" {
			fileName := "nisoo-pack-all.nisoo-pack.json"
			if len(personaIDs) == 1 {
				fileName = fmt.Sprintf("nisoo-pack-%s.nisoo-pack.json", sanitizeNisooPackSlug(personaIDs[0]))
			}
			w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, fileName))
		}
		mgmtWriteData(w, http.StatusOK, pack)
		return nil

	case "/api/v1/nisoo-pack/validate":
		if r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		raw, err := readLimitedNisooPackBody(r)
		if err != nil {
			return err
		}
		pack, detectedFormat, normWarnings, err := parseNisooPackOrCCv3(raw)
		if err != nil {
			return err
		}
		result := a.validateNisooPack(pack, detectedFormat, normWarnings)
		mgmtWriteData(w, http.StatusOK, result)
		return nil

	case "/api/v1/nisoo-pack/import":
		if r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		req, packRaw, err := decodeNisooPackImportRequest(r)
		if err != nil {
			return err
		}
		pack, detectedFormat, normWarnings, err := parseNisooPackOrCCv3(packRaw)
		if err != nil {
			return err
		}
		if req.PreviewDigest != "" && req.PreviewDigest != packDigest(pack) {
			return &coreAPIError{status: 409, code: "preview_changed", message: "内容与预览不一致，请重新选择角色包。"}
		}
		res, err := a.importNisooPack(pack, detectedFormat, normWarnings, req.Strategy, req.DryRun)
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, res)
		return nil

	case "/api/v1/nisoo-pack/rollback":
		if r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		raw, err := readLimitedNisooPackBody(r)
		if err != nil {
			return err
		}
		var req nisooPackRollbackRequest
		if err := json.Unmarshal(raw, &req); err != nil {
			return coreInvalid("invalid rollback request JSON")
		}
		res, err := a.rollbackNisooPack(req.RollbackID)
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, res)
		return nil

	default:
		return mgmtNotFound("route")
	}
}

func parseNisooPackPersonaFilter(r *http.Request) []string {
	seen := map[string]struct{}{}
	out := []string{}
	add := func(raw string) {
		for _, part := range strings.Split(raw, ",") {
			id := strings.TrimSpace(part)
			if id == "" || id == "*" || strings.EqualFold(id, "all") {
				continue
			}
			if _, ok := seen[id]; !ok {
				seen[id] = struct{}{}
				out = append(out, id)
			}
		}
	}
	for _, v := range r.URL.Query()["personaId"] {
		add(v)
	}
	for _, v := range r.URL.Query()["personaIds"] {
		add(v)
	}
	sort.Strings(out)
	return out
}

func readLimitedNisooPackBody(r *http.Request) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, nisooPackMaxBytes+1))
	if err != nil {
		return nil, coreInvalid("failed to read nisoo-pack payload")
	}
	if len(raw) == 0 {
		return nil, coreInvalid("empty nisoo-pack payload")
	}
	if len(raw) > nisooPackMaxBytes {
		return nil, coreInvalid("nisoo-pack payload exceeds 8 MiB limit")
	}
	return raw, nil
}

func decodeNisooPackImportRequest(r *http.Request) (nisooPackImportRequest, []byte, error) {
	raw, err := readLimitedNisooPackBody(r)
	if err != nil {
		return nisooPackImportRequest{}, nil, err
	}
	var req nisooPackImportRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nisooPackImportRequest{}, nil, coreInvalid("invalid nisoo-pack import JSON")
	}
	if len(strings.TrimSpace(string(req.Pack))) > 0 {
		return req, req.Pack, nil
	}
	return nisooPackImportRequest{Strategy: "merge"}, raw, nil
}

func unwrapNisooPackEnvelope(raw []byte) ([]byte, error) {
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(raw, &envelope); err != nil || envelope == nil {
		return nil, coreInvalid("invalid JSON payload")
	}
	if _, hasFormat := envelope["format"]; !hasFormat {
		if _, hasSpec := envelope["spec"]; !hasSpec {
			if inner, ok := envelope["data"]; ok && len(inner) > 0 {
				var innerObj map[string]json.RawMessage
				if json.Unmarshal(inner, &innerObj) == nil && innerObj != nil {
					if _, innerHasFormat := innerObj["format"]; innerHasFormat {
						return inner, nil
					}
					if _, innerHasPersonas := innerObj["personas"]; innerHasPersonas {
						return inner, nil
					}
				}
			}
		}
	}
	return raw, nil
}

func parseNisooPackOrCCv3(raw []byte) (nisooPackDocument, string, []string, error) {
	unwrapped, err := unwrapNisooPackEnvelope(raw)
	if err != nil {
		return nisooPackDocument{}, "", nil, err
	}
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(unwrapped, &probe); err != nil || probe == nil {
		return nisooPackDocument{}, "", nil, coreInvalid("invalid JSON document")
	}

	var rawFormat string
	if f, ok := probe["format"]; ok {
		_ = json.Unmarshal(f, &rawFormat)
	}
	var rawSpec string
	if s, ok := probe["spec"]; ok {
		_ = json.Unmarshal(s, &rawSpec)
	}

	// Detect SillyTavern CCv3 / CCv2 JSON card
	isCCv3 := strings.EqualFold(strings.TrimSpace(rawSpec), "chara_card_v3") ||
		strings.EqualFold(strings.TrimSpace(rawSpec), "chara_card_v2") ||
		(strings.TrimSpace(rawFormat) == "" && probe["personas"] == nil && (probe["data"] != nil || probe["name"] != nil))
	if isCCv3 {
		parsed, err := decodePersonaCardBytes(unwrapped, "imported-card.json")
		if err != nil {
			return nisooPackDocument{}, "", nil, err
		}
		pid := strings.TrimSpace(parsed.Persona.ID)
		if pid == "" {
			pid = sanitizeNisooPackSlug(parsed.Persona.Name)
		}
		if pid == "" {
			// A preview and import of the same unslugged card must agree.
			canonical, err := json.Marshal(parsed.Persona)
			if err != nil {
				return nisooPackDocument{}, "", nil, err
			}
			pid = fmt.Sprintf("persona-%.24x", sha256.Sum256(canonical))
		}
		parsed.Persona.ID = pid
		parsed.Persona.Namespace = firstNonEmpty(strings.TrimSpace(parsed.Persona.Namespace), "default")
		for i := range parsed.Worldbook {
			if strings.TrimSpace(parsed.Worldbook[i].ID) == "" {
				parsed.Worldbook[i].ID = fmt.Sprintf("%s-wb-%d", pid, i+1)
			}
			parsed.Worldbook[i].PersonaID = pid
		}
		doc := nisooPackDocument{
			Format:         nisooPackFormatName,
			FormatVersion:  nisooPackFormatVersion,
			SourceVersion:  parsed.SpecVersion,
			SchemaVersion:  nativeCoreSchemaVersion,
			ContentLicense: "imported-third-party-ccv3",
			Personas:       []nativePersona{parsed.Persona},
			Worldbook:      parsed.Worldbook,
		}
		detected := firstNonEmpty(strings.TrimSpace(parsed.Spec), "chara_card_v3")
		warnings := append([]string{}, parsed.Warnings...)
		warnings = append(warnings, fmt.Sprintf("已自动从 %s 格式转换为 Nisoo Pack v1 结构预览", detected))
		return doc, detected, warnings, nil
	}

	var doc nisooPackDocument
	if err := json.Unmarshal(unwrapped, &doc); err != nil {
		return nisooPackDocument{}, "", nil, coreInvalid("invalid nisoo-pack JSON: " + err.Error())
	}
	detected := strings.TrimSpace(doc.Format)
	if detected == "" {
		detected = "unknown"
	}
	return doc, detected, nil, nil
}

func (a *AgentRuntime) exportNisooPack(personaIDs []string) (nisooPackDocument, error) {
	if a == nil || a.configStore == nil {
		return nisooPackDocument{}, errors.New("configuration store is unavailable")
	}
	s := a.configStore
	if err := ensureCompanionSchema(s.db); err != nil {
		return nisooPackDocument{}, err
	}
	rdb := s.readOrPrimaryDB()
	filterSet := map[string]struct{}{}
	for _, id := range personaIDs {
		filterSet[id] = struct{}{}
	}
	matchesFilter := func(pid string) bool {
		if len(filterSet) == 0 {
			return true
		}
		_, ok := filterSet[pid]
		return ok
	}

	pack := nisooPackDocument{
		Format:         nisooPackFormatName,
		FormatVersion:  nisooPackFormatVersion,
		ExportedAt:     time.Now().UTC().Format(time.RFC3339Nano),
		SourceVersion:  erdaiRuntimeVersion,
		SchemaVersion:  nativeCoreSchemaVersion,
		ContentLicense: nisooPackLicenseNotice,
		Personas:       []nativePersona{},
	}

	selectedSet := map[string]struct{}{}
	pRows, err := rdb.Query("SELECT " + nativePersonaColumns + " FROM personas ORDER BY namespace, id")
	if err != nil {
		return nisooPackDocument{}, err
	}
	for pRows.Next() {
		p, scanErr := scanNativePersona(pRows)
		if scanErr != nil {
			continue
		}
		if !matchesFilter(p.ID) {
			continue
		}
		pack.Personas = append(pack.Personas, p)
		selectedSet[p.ID] = struct{}{}
	}
	_ = pRows.Close()

	if len(filterSet) > 0 && len(pack.Personas) == 0 {
		return nisooPackDocument{}, &coreAPIError{
			status:  http.StatusNotFound,
			code:    "not_found",
			message: "requested personaId not found for nisoo-pack export",
		}
	}

	// Runtime profiles
	if profRows, profErr := rdb.Query("SELECT persona_id, profile_json, updated_at FROM persona_runtime_profiles ORDER BY persona_id"); profErr == nil {
		for profRows.Next() {
			var pid, raw, updatedAt string
			if profRows.Scan(&pid, &raw, &updatedAt) != nil {
				continue
			}
			if _, ok := selectedSet[pid]; !ok {
				continue
			}
			var prof personaRuntimeProfile
			if json.Unmarshal([]byte(raw), &prof) == nil {
				prof.PersonaID = pid
				prof.UpdatedAt = updatedAt
				pack.RuntimeProfiles = append(pack.RuntimeProfiles, prof)
			}
		}
		_ = profRows.Close()
	}

	// Appearance libraries linked to exported personas (metadata & anchors only).
	// Pre-load links before iterating libraries so MaxOpenConns(1) never deadlocks on nested rows.
	alLinksByLib := make(map[string][]string)
	if palRows, palErr := rdb.Query("SELECT library_id, persona_id FROM persona_appearance_libraries ORDER BY library_id, persona_id"); palErr == nil {
		for palRows.Next() {
			var libID, pid string
			if palRows.Scan(&libID, &pid) == nil {
				if _, ok := selectedSet[pid]; ok {
					alLinksByLib[libID] = append(alLinksByLib[libID], pid)
				}
			}
		}
		_ = palRows.Close()
	}
	if alRows, alErr := rdb.Query(`SELECT id, namespace, name, description, visual_description, COALESCE(facial_anchor, ''), COALESCE(daily_motif_anchor, ''), COALESCE(video_motion_anchor, ''), COALESCE(outfit_length, 'auto'), COALESCE(source_persona_id, ''), enabled, created_at, updated_at FROM appearance_libraries ORDER BY namespace, id`); alErr == nil {
		for alRows.Next() {
			var lib proSyncAppearanceLibrary
			var enabledInt int
			if alRows.Scan(&lib.ID, &lib.Namespace, &lib.Name, &lib.Description, &lib.VisualDescription, &lib.FacialAnchor, &lib.DailyMotifAnchor, &lib.VideoMotionAnchor, &lib.OutfitLength, &lib.SourcePersonaID, &enabledInt, &lib.CreatedAt, &lib.UpdatedAt) != nil {
				continue
			}
			lib.Enabled = enabledInt == 1
			matchedPIDs := alLinksByLib[lib.ID]
			_, srcMatch := selectedSet[lib.SourcePersonaID]
			if len(matchedPIDs) > 0 || srcMatch {
				if matchedPIDs == nil {
					matchedPIDs = []string{}
				}
				lib.PersonaIDs = matchedPIDs
				if !srcMatch {
					lib.SourcePersonaID = ""
				}
				pack.AppearanceLibraries = append(pack.AppearanceLibraries, lib)
			}
		}
		_ = alRows.Close()
	}

	// Voices
	if voiceMap, vErr := s.listPersonaVoiceSettings(); vErr == nil {
		voicePIDs := make([]string, 0, len(selectedSet))
		for pid := range selectedSet {
			if _, ok := voiceMap[pid]; ok {
				voicePIDs = append(voicePIDs, pid)
			}
		}
		sort.Strings(voicePIDs)
		for _, pid := range voicePIDs {
			pack.Voices = append(pack.Voices, voiceMap[pid])
		}
	}

	// Traits
	if trRows, trErr := rdb.Query(`SELECT id, persona_id, name, description, triggers_json, supports_json, conflicts_json, source, weight, enabled, created_at, updated_at FROM persona_traits ORDER BY persona_id, weight DESC, id`); trErr == nil {
		for trRows.Next() {
			var tr nativePersonaTrait
			var trigRaw, supRaw, confRaw string
			var enabledInt int
			if trRows.Scan(&tr.ID, &tr.PersonaID, &tr.Name, &tr.Description, &trigRaw, &supRaw, &confRaw, &tr.Source, &tr.Weight, &enabledInt, &tr.CreatedAt, &tr.UpdatedAt) != nil {
				continue
			}
			if _, ok := selectedSet[tr.PersonaID]; !ok {
				continue
			}
			tr.Triggers = decodeJSONStringList(trigRaw)
			tr.Supports = decodeJSONStringList(supRaw)
			tr.Conflicts = decodeJSONStringList(confRaw)
			tr.Enabled = enabledInt == 1
			pack.Traits = append(pack.Traits, tr)
		}
		_ = trRows.Close()
	}

	// Samples
	if smRows, smErr := rdb.Query(`SELECT id, persona_id, scene_tags_json, relationship_stage, emotion, context, candidate_replies_json, forbidden_expressions_json, source, weight, enabled, created_at, updated_at FROM persona_samples ORDER BY persona_id, weight DESC, id`); smErr == nil {
		for smRows.Next() {
			var sm nativePersonaSample
			var tagsRaw, candRaw, forbRaw string
			var enabledInt int
			if smRows.Scan(&sm.ID, &sm.PersonaID, &tagsRaw, &sm.RelationshipStage, &sm.Emotion, &sm.Context, &candRaw, &forbRaw, &sm.Source, &sm.Weight, &enabledInt, &sm.CreatedAt, &sm.UpdatedAt) != nil {
				continue
			}
			if _, ok := selectedSet[sm.PersonaID]; !ok {
				continue
			}
			sm.SceneTags = decodeJSONStringList(tagsRaw)
			sm.CandidateReplies = decodeJSONStringList(candRaw)
			sm.ForbiddenExpressions = decodeJSONStringList(forbRaw)
			sm.Enabled = enabledInt == 1
			pack.Samples = append(pack.Samples, sm)
		}
		_ = smRows.Close()
	}

	// Per-persona worldbook entries
	if wbRows, wbErr := rdb.Query("SELECT " + nativeWorldbookColumns + " FROM worldbook_entries w ORDER BY w.persona_id, w.priority DESC, w.insertion_order, w.id"); wbErr == nil {
		for wbRows.Next() {
			wbItem, scanErr := scanNativeWorldbook(wbRows)
			if scanErr != nil {
				continue
			}
			if _, ok := selectedSet[wbItem.PersonaID]; !ok {
				continue
			}
			pack.Worldbook = append(pack.Worldbook, wbItem)
		}
		_ = wbRows.Close()
	}

	// Shared worldbooks explicitly linked to exported personas.
	// Pre-load links and entries before querying worldbooks so MaxOpenConns(1) never deadlocks.
	swbLinksByBook := make(map[string][]string)
	if linkRows, lErr := rdb.Query("SELECT worldbook_id, persona_id FROM persona_worldbook_links ORDER BY worldbook_id, persona_id"); lErr == nil {
		for linkRows.Next() {
			var wbID, pid string
			if linkRows.Scan(&wbID, &pid) == nil {
				if _, ok := selectedSet[pid]; ok {
					swbLinksByBook[wbID] = append(swbLinksByBook[wbID], pid)
				}
			}
		}
		_ = linkRows.Close()
	}
	swbEntriesByBook := make(map[string][]nativeWorldbookEntry)
	if len(swbLinksByBook) > 0 {
		if eRows, eErr := rdb.Query("SELECT " + sharedWorldbookEntryColumns + " FROM worldbook_book_entries e ORDER BY e.book_id, e.priority DESC, e.insertion_order, e.id"); eErr == nil {
			for eRows.Next() {
				entry, scanErr := scanNativeWorldbook(eRows)
				if scanErr != nil {
					continue
				}
				if len(swbLinksByBook[entry.PersonaID]) > 0 {
					swbEntriesByBook[entry.PersonaID] = append(swbEntriesByBook[entry.PersonaID], entry)
				}
			}
			_ = eRows.Close()
		}
	}
	if swbRows, swbErr := rdb.Query("SELECT id, namespace, name, description, enabled, priority, created_at, updated_at FROM worldbooks ORDER BY namespace, priority DESC, id"); swbErr == nil {
		for swbRows.Next() {
			var wb sharedWorldbookRecord
			var enabledInt int
			if swbRows.Scan(&wb.ID, &wb.Namespace, &wb.Name, &wb.Description, &enabledInt, &wb.Priority, &wb.CreatedAt, &wb.UpdatedAt) != nil {
				continue
			}
			wb.Enabled = enabledInt == 1
			linked := swbLinksByBook[wb.ID]
			if len(linked) == 0 {
				continue
			}
			wb.PersonaIDs = linked
			if entries := swbEntriesByBook[wb.ID]; len(entries) > 0 {
				wb.Entries = entries
				wb.EntryCount = len(entries)
			} else {
				wb.Entries = []nativeWorldbookEntry{}
			}
			pack.SharedWorldbooks = append(pack.SharedWorldbooks, wb)
		}
		_ = swbRows.Close()
	}

	// Skills explicitly scoped to exported personas
	if skRows, skErr := rdb.Query(`SELECT id, name, description, instructions, enabled, activation_mode, triggers_json, attachment_kinds_json, required_tools_json, required_mcp_servers_json, allowed_authorities_json, persona_ids_json, priority, created_at, updated_at FROM skills ORDER BY priority DESC, id`); skErr == nil {
		for skRows.Next() {
			var sk nisooPackSkill
			var enabledInt int
			var trigRaw, attRaw, toolRaw, mcpRaw, authRaw, pidsRaw string
			if skRows.Scan(&sk.ID, &sk.Name, &sk.Description, &sk.Instructions, &enabledInt, &sk.ActivationMode, &trigRaw, &attRaw, &toolRaw, &mcpRaw, &authRaw, &pidsRaw, &sk.Priority, &sk.CreatedAt, &sk.UpdatedAt) != nil {
				continue
			}
			scopedPIDs := decodeJSONStringList(pidsRaw)
			if len(scopedPIDs) == 0 {
				continue
			}
			matched := []string{}
			for _, pid := range scopedPIDs {
				if _, ok := selectedSet[pid]; ok {
					matched = append(matched, pid)
				}
			}
			if len(matched) == 0 {
				continue
			}
			sk.Enabled = enabledInt == 1
			sk.Triggers = decodeJSONStringList(trigRaw)
			sk.AttachmentKinds = decodeJSONStringList(attRaw)
			sk.RequiredTools = decodeJSONStringList(toolRaw)
			sk.RequiredMCPServers = decodeJSONStringList(mcpRaw)
			sk.AllowedAuthorities = decodeJSONStringList(authRaw)
			sk.PersonaIDs = matched
			pack.Skills = append(pack.Skills, sk)
		}
		_ = skRows.Close()
	}

	if findings := scanProSyncBundleSecrets(pack); len(findings) > 0 {
		return nisooPackDocument{}, &coreAPIError{
			status:  http.StatusUnprocessableEntity,
			code:    "secret_guard_blocked",
			message: fmt.Sprintf("nisoo-pack export aborted by Zero-Secret Guardrail at %s", strings.Join(findings, ", ")),
		}
	}
	return pack, nil
}

func (a *AgentRuntime) existingPersonaNamesMap() map[string]string {
	out := map[string]string{}
	if a == nil || a.configStore == nil {
		return out
	}
	rdb := a.configStore.readOrPrimaryDB()
	if rdb == nil {
		return out
	}
	rows, err := rdb.Query("SELECT id, name FROM personas")
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id, name string
		if rows.Scan(&id, &name) == nil && strings.TrimSpace(id) != "" {
			out[strings.TrimSpace(id)] = name
		}
	}
	return out
}

func packDigest(pack nisooPackDocument) string {
	raw, _ := json.Marshal(pack)
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}

func (a *AgentRuntime) validateNisooPack(pack nisooPackDocument, detectedFormat string, initialWarnings []string) nisooPackValidationResult {
	res := nisooPackValidationResult{
		OK:             true,
		Valid:          true,
		DetectedFormat: firstNonEmpty(strings.TrimSpace(detectedFormat), strings.TrimSpace(pack.Format), "unknown"),
		FormatVersion:  pack.FormatVersion,
		ContentLicense: strings.TrimSpace(pack.ContentLicense),
		SecretFindings: scanProSyncBundleSecrets(pack),
		Conflicts:      []nisooPackConflict{},
		Warnings:       append([]string{}, initialWarnings...),
		Personas:       []nisooPackPersonaPreview{},
		Summary:        map[string]int{},
	}

	res.Digest = packDigest(pack)
	dependencies := map[string]bool{}
	for _, sk := range pack.Skills {
		for _, v := range sk.RequiredTools {
			dependencies["工具 · "+v] = true
		}
		for _, v := range sk.RequiredMCPServers {
			dependencies["MCP · "+v] = true
		}
	}
	for k := range dependencies {
		res.Dependencies = append(res.Dependencies, k)
	}
	sort.Strings(res.Dependencies)
	for _, v := range pack.Personas {
		if strings.TrimSpace(v.Creator) != "" {
			res.Authors = append(res.Authors, v.Creator)
		}
	}
	if len(res.SecretFindings) > 0 {
		res.Valid = false
		res.Warnings = append(res.Warnings, "检测到疑似真实密钥或 Token，Zero-Secret 护栏已拦截导入")
	}
	if strings.TrimSpace(pack.Format) != nisooPackFormatName {
		res.Valid = false
		res.Warnings = append(res.Warnings, fmt.Sprintf("不支持的格式 %q（期望 %q 或 SillyTavern chara_card_v3）", pack.Format, nisooPackFormatName))
	}
	if pack.FormatVersion != nisooPackFormatVersion {
		res.Valid = false
		res.Warnings = append(res.Warnings, fmt.Sprintf("不支持的 formatVersion=%d（当前支持 v%d）", pack.FormatVersion, nisooPackFormatVersion))
	}
	if pack.SchemaVersion > nativeCoreSchemaVersion {
		res.Valid = false
		res.Warnings = append(res.Warnings, fmt.Sprintf("源包 schemaVersion=%d 高于当前内核 v%d，请先升级 Nisoo", pack.SchemaVersion, nativeCoreSchemaVersion))
	}
	if len(pack.Personas) == 0 {
		res.Valid = false
		res.Warnings = append(res.Warnings, "角色包中未包含任何有效角色卡")
	}

	existing := a.existingPersonaNamesMap()
	wbCount := map[string]int{}
	for _, wb := range pack.Worldbook {
		wbCount[strings.TrimSpace(wb.PersonaID)]++
	}
	trCount := map[string]int{}
	for _, tr := range pack.Traits {
		trCount[strings.TrimSpace(tr.PersonaID)]++
	}
	smCount := map[string]int{}
	for _, sm := range pack.Samples {
		smCount[strings.TrimSpace(sm.PersonaID)]++
	}
	voiceSet := map[string]bool{}
	for _, v := range pack.Voices {
		voiceSet[strings.TrimSpace(v.PersonaID)] = true
	}

	seenIDs := map[string]struct{}{}
	for _, p := range pack.Personas {
		pid := strings.TrimSpace(p.ID)
		name := strings.TrimSpace(p.Name)
		if pid == "" || name == "" {
			res.Valid = false
			res.Warnings = append(res.Warnings, "角色卡缺少必填 id 或 name 字段")
			continue
		}
		if _, dup := seenIDs[pid]; dup {
			res.Valid = false
			res.Warnings = append(res.Warnings, fmt.Sprintf("角色包中存在重复角色 ID：%s", pid))
			continue
		}
		seenIDs[pid] = struct{}{}
		existingName, exists := existing[pid]
		if exists {
			res.Conflicts = append(res.Conflicts, nisooPackConflict{
				PersonaID:    pid,
				ExistingName: existingName,
				IncomingName: name,
			})
		}
		res.Personas = append(res.Personas, nisooPackPersonaPreview{
			ID:             pid,
			Name:           name,
			Description:    truncateNisooPackPreview(p.Description, 120),
			Exists:         exists,
			WorldbookCount: wbCount[pid],
			TraitCount:     trCount[pid],
			SampleCount:    smCount[pid],
			HasVoice:       voiceSet[pid],
		})
	}

	res.Summary = map[string]int{
		"personas":            len(pack.Personas),
		"runtimeProfiles":     len(pack.RuntimeProfiles),
		"appearanceLibraries": len(pack.AppearanceLibraries),
		"voices":              len(pack.Voices),
		"traits":              len(pack.Traits),
		"samples":             len(pack.Samples),
		"worldbook":           len(pack.Worldbook),
		"sharedWorldbooks":    len(pack.SharedWorldbooks),
		"skills":              len(pack.Skills),
		"conflicts":           len(res.Conflicts),
	}
	return res
}

func normalizeNisooPackStrategy(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "merge":
		return "merge", nil
	case "overwrite":
		return "overwrite", nil
	case "copy_as_new", "copy":
		return "copy_as_new", nil
	default:
		return "", coreInvalid("unsupported import strategy (expected merge, overwrite, or copy_as_new)")
	}
}

func (a *AgentRuntime) importNisooPack(pack nisooPackDocument, detectedFormat string, initialWarnings []string, rawStrategy string, dryRun bool) (map[string]any, error) {
	if a == nil || a.configStore == nil {
		return nil, errors.New("configuration store is unavailable")
	}
	strategy, err := normalizeNisooPackStrategy(rawStrategy)
	if err != nil {
		return nil, err
	}
	validation := a.validateNisooPack(pack, detectedFormat, initialWarnings)
	if !validation.Valid {
		if len(validation.SecretFindings) > 0 {
			return nil, coreInvalid("Nisoo Pack 被 Zero-Secret 护栏拦截: " + strings.Join(validation.SecretFindings, ", "))
		}
		return nil, coreInvalid("Nisoo Pack 校验未通过: " + strings.Join(validation.Warnings, "; "))
	}
	if dryRun {
		return map[string]any{
			"ok":         true,
			"dryRun":     true,
			"strategy":   strategy,
			"validation": validation,
		}, nil
	}

	s := a.configStore
	if err := ensureCompanionSchema(s.db); err != nil {
		return nil, err
	}

	existing := a.existingPersonaNamesMap()
	workingPack := pack
	idMap := map[string]string{}
	createdPersonaIDs := []string{}
	affectedExistingIDs := []string{}
	skippedPersonaIDs := []string{}

	if strategy == "copy_as_new" {
		used := map[string]struct{}{}
		for id := range existing {
			used[id] = struct{}{}
		}
		for _, p := range workingPack.Personas {
			origID := strings.TrimSpace(p.ID)
			targetID := origID
			if _, exists := used[targetID]; exists {
				targetID = nextAvailableNisooPersonaID(origID, used)
			}
			used[targetID] = struct{}{}
			idMap[origID] = targetID
			createdPersonaIDs = append(createdPersonaIDs, targetID)
		}
		workingPack = remapNisooPackPersonaIDs(workingPack, idMap)
	} else {
		for _, p := range workingPack.Personas {
			pid := strings.TrimSpace(p.ID)
			idMap[pid] = pid
			if _, exists := existing[pid]; exists {
				affectedExistingIDs = append(affectedExistingIDs, pid)
				if strategy == "merge" {
					skippedPersonaIDs = append(skippedPersonaIDs, pid)
				}
			} else {
				createdPersonaIDs = append(createdPersonaIDs, pid)
			}
		}
	}

	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rollbackID, err := beginPackJournal(tx)
	if err != nil {
		return nil, err
	}
	for _, pid := range createdPersonaIDs {
		if personaExistsInTx(tx, pid) {
			return nil, packChanged()
		}
	}
	for _, pid := range affectedExistingIDs {
		if !personaExistsInTx(tx, pid) {
			return nil, packChanged()
		}
	}
	// Incoming skills are untrusted. Preserve installed skills and require manual activation.
	skills := make([]nisooPackSkill, 0, len(workingPack.Skills))
	for _, sk := range workingPack.Skills {
		var installed int
		if err = tx.QueryRow(`SELECT count(*) FROM skills WHERE id=? OR name=?`, strings.TrimSpace(sk.ID), strings.TrimSpace(sk.Name)).Scan(&installed); err != nil {
			return nil, err
		}
		if installed > 0 {
			continue
		}
		sk.Enabled = false
		skills = append(skills, sk)
	}
	workingPack.Skills = skills
	imported, err := applyNisooPackTx(tx, workingPack, strategy, existing)
	if err != nil {
		return nil, err
	}
	if rollbackID, err = finishPackJournal(tx, rollbackID); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}

	s.hydrateDynamicPersonaVoices()
	_ = s.mgmtAudit("nisoo_pack_import", "nisoo_pack", firstNonEmpty(rollbackID, strategy), []string{
		"strategy:" + strategy,
		fmt.Sprintf("personas:%d", imported["personas"]),
		fmt.Sprintf("worldbook:%d", imported["worldbook"]),
	})

	return map[string]any{
		"ok":                true,
		"dryRun":            false,
		"strategy":          strategy,
		"rollbackId":        rollbackID,
		"idMap":             idMap,
		"createdPersonaIds": createdPersonaIDs,
		"skippedPersonaIds": skippedPersonaIDs,
		"imported":          imported,
		"validation":        validation,
	}, nil
}

func applyNisooPackTx(tx *sql.Tx, pack nisooPackDocument, strategy string, existing map[string]string) (map[string]int, error) {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	counts := map[string]int{}
	skippedPersonas := map[string]bool{}
	knownPersonas := map[string]bool{}
	if pRows, pErr := tx.Query("SELECT id FROM personas"); pErr == nil {
		for pRows.Next() {
			var pid string
			if pRows.Scan(&pid) == nil && pid != "" {
				knownPersonas[pid] = true
			}
		}
		_ = pRows.Close()
	}

	for _, p := range pack.Personas {
		id := strings.TrimSpace(p.ID)
		name := strings.TrimSpace(p.Name)
		if id == "" || name == "" {
			continue
		}
		_, alreadyExists := existing[id]
		if strategy == "merge" && alreadyExists {
			skippedPersonas[id] = true
			continue
		}
		if strategy == "overwrite" && alreadyExists {
			if _, err := tx.Exec("DELETE FROM worldbook_entries WHERE persona_id = ?", id); err != nil {
				return nil, err
			}
			if _, err := tx.Exec("DELETE FROM persona_traits WHERE persona_id = ?", id); err != nil {
				return nil, err
			}
			if _, err := tx.Exec("DELETE FROM persona_samples WHERE persona_id = ?", id); err != nil {
				return nil, err
			}
		}
		ns := firstNonEmpty(strings.TrimSpace(p.Namespace), "default")
		altJSON, _ := json.Marshal(nonNilStrings(p.AlternateGreetings))
		tagsJSON, _ := json.Marshal(nonNilStrings(p.Tags))
		createdAt := firstNonEmpty(strings.TrimSpace(p.CreatedAt), now)
		if _, err := tx.Exec(`
			INSERT INTO personas (
				id, namespace, name, description, personality, scenario, first_message, system_prompt,
				post_history_instructions, message_example, alternate_greetings_json, tags_json, creator,
				character_version, source_format, source_version, avatar_data_uri, visual_description, created_at, updated_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET
				name = excluded.name,
				description = excluded.description,
				personality = excluded.personality,
				scenario = excluded.scenario,
				first_message = excluded.first_message,
				system_prompt = excluded.system_prompt,
				post_history_instructions = excluded.post_history_instructions,
				message_example = excluded.message_example,
				alternate_greetings_json = excluded.alternate_greetings_json,
				tags_json = excluded.tags_json,
				creator = excluded.creator,
				character_version = excluded.character_version,
				source_format = excluded.source_format,
				source_version = excluded.source_version,
				avatar_data_uri = excluded.avatar_data_uri,
				visual_description = excluded.visual_description,
				updated_at = excluded.updated_at
		`, id, ns, name, p.Description, p.Personality, p.Scenario, p.FirstMessage, p.SystemPrompt,
			p.PostHistoryInstructions, p.MessageExample, string(altJSON), string(tagsJSON), p.Creator,
			p.CharacterVersion, firstNonEmpty(strings.TrimSpace(p.SourceFormat), "nisoo-pack"), p.SourceVersion,
			p.AvatarDataURI, p.VisualDescription, createdAt, now); err != nil {
			return nil, err
		}
		knownPersonas[id] = true
		counts["personas"]++
	}

	// Runtime profiles
	for _, prof := range pack.RuntimeProfiles {
		pid := strings.TrimSpace(prof.PersonaID)
		if pid == "" || !knownPersonas[pid] {
			continue
		}
		if strategy == "merge" && skippedPersonas[pid] {
			var hasProfile int
			if tx.QueryRow("SELECT COUNT(*) FROM persona_runtime_profiles WHERE persona_id = ?", pid).Scan(&hasProfile) == nil && hasProfile > 0 {
				continue
			}
		}
		prof.UpdatedAt = now
		raw, _ := json.Marshal(prof)
		if _, err := tx.Exec(`
			INSERT INTO persona_runtime_profiles (persona_id, profile_json, updated_at)
			VALUES (?, ?, ?)
			ON CONFLICT(persona_id) DO UPDATE SET profile_json = excluded.profile_json, updated_at = excluded.updated_at
		`, pid, string(raw), now); err != nil {
			return nil, err
		}
		counts["runtimeProfiles"]++
	}

	// Appearance libraries & assignments
	for _, lib := range pack.AppearanceLibraries {
		id := strings.TrimSpace(lib.ID)
		name := strings.TrimSpace(lib.Name)
		if id == "" || name == "" {
			continue
		}
		ns := firstNonEmpty(strings.TrimSpace(lib.Namespace), "default")
		var existingID string
		if tx.QueryRow("SELECT id FROM appearance_libraries WHERE namespace = ? AND name = ?", ns, name).Scan(&existingID) == nil && existingID != "" {
			id = existingID
		}
		var srcPID any
		if sp := strings.TrimSpace(lib.SourcePersonaID); sp != "" && knownPersonas[sp] {
			srcPID = sp
		}
		outfit := strings.ToLower(strings.TrimSpace(lib.OutfitLength))
		if outfit != "auto" && outfit != "short" && outfit != "long" {
			outfit = "auto"
		}
		createdAt := firstNonEmpty(strings.TrimSpace(lib.CreatedAt), now)
		if strategy == "merge" {
			if _, err := tx.Exec(`
				INSERT OR IGNORE INTO appearance_libraries (
					id, namespace, name, description, visual_description, facial_anchor, daily_motif_anchor, video_motion_anchor,
					source_persona_id, enabled, created_at, updated_at, outfit_length
				) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			`, id, ns, name, lib.Description, lib.VisualDescription, lib.FacialAnchor, lib.DailyMotifAnchor, lib.VideoMotionAnchor,
				srcPID, boolInt(lib.Enabled), createdAt, now, outfit); err != nil {
				return nil, err
			}
		} else {
			if _, err := tx.Exec(`
				INSERT INTO appearance_libraries (
					id, namespace, name, description, visual_description, facial_anchor, daily_motif_anchor, video_motion_anchor,
					source_persona_id, enabled, created_at, updated_at, outfit_length
				) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
				ON CONFLICT(id) DO UPDATE SET
					description = excluded.description,
					visual_description = excluded.visual_description,
					facial_anchor = excluded.facial_anchor,
					daily_motif_anchor = excluded.daily_motif_anchor,
					video_motion_anchor = excluded.video_motion_anchor,
					source_persona_id = COALESCE(excluded.source_persona_id, appearance_libraries.source_persona_id),
					enabled = excluded.enabled,
					outfit_length = excluded.outfit_length,
					updated_at = excluded.updated_at
			`, id, ns, name, lib.Description, lib.VisualDescription, lib.FacialAnchor, lib.DailyMotifAnchor, lib.VideoMotionAnchor,
				srcPID, boolInt(lib.Enabled), createdAt, now, outfit); err != nil {
				return nil, err
			}
		}
		for _, pid := range lib.PersonaIDs {
			pid = strings.TrimSpace(pid)
			if pid == "" || !knownPersonas[pid] {
				continue
			}
			if strategy == "merge" && skippedPersonas[pid] {
				if _, err := tx.Exec(`
					INSERT OR IGNORE INTO persona_appearance_libraries (persona_id, library_id, updated_at)
					VALUES (?, ?, ?)
				`, pid, id, now); err != nil {
					return nil, err
				}
			} else {
				if _, err := tx.Exec(`
					INSERT INTO persona_appearance_libraries (persona_id, library_id, updated_at)
					VALUES (?, ?, ?)
					ON CONFLICT(persona_id) DO UPDATE SET library_id = excluded.library_id, updated_at = excluded.updated_at
				`, pid, id, now); err != nil {
					return nil, err
				}
			}
		}
		counts["appearanceLibraries"]++
	}

	// Voices
	for _, v := range pack.Voices {
		pid := strings.TrimSpace(v.PersonaID)
		if pid == "" || !knownPersonas[pid] {
			continue
		}
		engine := firstNonEmpty(strings.ToLower(strings.TrimSpace(v.Engine)), "edge")
		rate := firstNonEmpty(strings.TrimSpace(v.Rate), "+0%")
		pitch := firstNonEmpty(strings.TrimSpace(v.Pitch), "+0Hz")
		if strategy == "merge" && skippedPersonas[pid] {
			if _, err := tx.Exec(`
				INSERT OR IGNORE INTO companion_persona_voices (persona_id, engine, voice_id, gemini_voice, fish_voice, grok_voice, rate, pitch, style_prompt, updated_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			`, pid, engine, strings.TrimSpace(v.VoiceID), strings.TrimSpace(v.GeminiVoice), strings.TrimSpace(v.FishVoice), strings.TrimSpace(v.GrokVoice), rate, pitch, strings.TrimSpace(v.StylePrompt), now); err != nil {
				return nil, err
			}
		} else {
			if _, err := tx.Exec(`
				INSERT INTO companion_persona_voices (persona_id, engine, voice_id, gemini_voice, fish_voice, grok_voice, rate, pitch, style_prompt, updated_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
				ON CONFLICT(persona_id) DO UPDATE SET
					engine = excluded.engine,
					voice_id = excluded.voice_id,
					gemini_voice = excluded.gemini_voice,
					fish_voice = excluded.fish_voice,
					grok_voice = excluded.grok_voice,
					rate = excluded.rate,
					pitch = excluded.pitch,
					style_prompt = excluded.style_prompt,
					updated_at = excluded.updated_at
			`, pid, engine, strings.TrimSpace(v.VoiceID), strings.TrimSpace(v.GeminiVoice), strings.TrimSpace(v.FishVoice), strings.TrimSpace(v.GrokVoice), rate, pitch, strings.TrimSpace(v.StylePrompt), now); err != nil {
				return nil, err
			}
		}
		counts["voices"]++
	}

	// Traits
	for _, tr := range pack.Traits {
		id := strings.TrimSpace(tr.ID)
		pid := strings.TrimSpace(tr.PersonaID)
		if id == "" || pid == "" || strings.TrimSpace(tr.Name) == "" || !knownPersonas[pid] {
			continue
		}
		trigJSON, _ := json.Marshal(nonNilStrings(tr.Triggers))
		supJSON, _ := json.Marshal(nonNilStrings(tr.Supports))
		confJSON, _ := json.Marshal(nonNilStrings(tr.Conflicts))
		createdAt := firstNonEmpty(strings.TrimSpace(tr.CreatedAt), now)
		if strategy == "merge" {
			res, err := tx.Exec(`
				INSERT OR IGNORE INTO persona_traits (
					id, persona_id, name, description, triggers_json, supports_json, conflicts_json,
					source, weight, enabled, created_at, updated_at
				) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			`, id, pid, tr.Name, tr.Description, string(trigJSON), string(supJSON), string(confJSON),
				tr.Source, tr.Weight, boolInt(tr.Enabled), createdAt, now)
			if err != nil {
				return nil, err
			}
			if n, _ := res.RowsAffected(); n > 0 {
				counts["traits"]++
			}
		} else {
			if _, err := tx.Exec(`
				INSERT INTO persona_traits (
					id, persona_id, name, description, triggers_json, supports_json, conflicts_json,
					source, weight, enabled, created_at, updated_at
				) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
				ON CONFLICT(id) DO UPDATE SET
					persona_id = excluded.persona_id,
					name = excluded.name,
					description = excluded.description,
					triggers_json = excluded.triggers_json,
					supports_json = excluded.supports_json,
					conflicts_json = excluded.conflicts_json,
					source = excluded.source,
					weight = excluded.weight,
					enabled = excluded.enabled,
					updated_at = excluded.updated_at
			`, id, pid, tr.Name, tr.Description, string(trigJSON), string(supJSON), string(confJSON),
				tr.Source, tr.Weight, boolInt(tr.Enabled), createdAt, now); err != nil {
				return nil, err
			}
			counts["traits"]++
		}
	}

	// Samples
	for _, sm := range pack.Samples {
		id := strings.TrimSpace(sm.ID)
		pid := strings.TrimSpace(sm.PersonaID)
		if id == "" || pid == "" || !knownPersonas[pid] {
			continue
		}
		tagsJSON, _ := json.Marshal(nonNilStrings(sm.SceneTags))
		candJSON, _ := json.Marshal(nonNilStrings(sm.CandidateReplies))
		forbJSON, _ := json.Marshal(nonNilStrings(sm.ForbiddenExpressions))
		createdAt := firstNonEmpty(strings.TrimSpace(sm.CreatedAt), now)
		if strategy == "merge" {
			res, err := tx.Exec(`
				INSERT OR IGNORE INTO persona_samples (
					id, persona_id, scene_tags_json, relationship_stage, emotion, context,
					candidate_replies_json, forbidden_expressions_json, source, weight, enabled, created_at, updated_at
				) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			`, id, pid, string(tagsJSON), sm.RelationshipStage, sm.Emotion, sm.Context,
				string(candJSON), string(forbJSON), sm.Source, sm.Weight, boolInt(sm.Enabled), createdAt, now)
			if err != nil {
				return nil, err
			}
			if n, _ := res.RowsAffected(); n > 0 {
				counts["samples"]++
			}
		} else {
			if _, err := tx.Exec(`
				INSERT INTO persona_samples (
					id, persona_id, scene_tags_json, relationship_stage, emotion, context,
					candidate_replies_json, forbidden_expressions_json, source, weight, enabled, created_at, updated_at
				) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
				ON CONFLICT(id) DO UPDATE SET
					persona_id = excluded.persona_id,
					scene_tags_json = excluded.scene_tags_json,
					relationship_stage = excluded.relationship_stage,
					emotion = excluded.emotion,
					context = excluded.context,
					candidate_replies_json = excluded.candidate_replies_json,
					forbidden_expressions_json = excluded.forbidden_expressions_json,
					source = excluded.source,
					weight = excluded.weight,
					enabled = excluded.enabled,
					updated_at = excluded.updated_at
			`, id, pid, string(tagsJSON), sm.RelationshipStage, sm.Emotion, sm.Context,
				string(candJSON), string(forbJSON), sm.Source, sm.Weight, boolInt(sm.Enabled), createdAt, now); err != nil {
				return nil, err
			}
			counts["samples"]++
		}
	}

	// Per-persona worldbook entries
	for _, wb := range pack.Worldbook {
		id := strings.TrimSpace(wb.ID)
		pid := strings.TrimSpace(wb.PersonaID)
		if id == "" || pid == "" || strings.TrimSpace(wb.Content) == "" || !knownPersonas[pid] {
			continue
		}
		keysJSON, _ := json.Marshal(nonNilStrings(wb.Keys))
		secJSON, _ := json.Marshal(nonNilStrings(wb.SecondaryKeys))
		createdAt := firstNonEmpty(strings.TrimSpace(wb.CreatedAt), now)
		if strategy == "merge" {
			res, err := tx.Exec(`
				INSERT OR IGNORE INTO worldbook_entries (
					id, persona_id, keys_json, secondary_keys_json, comment, content, enabled, constant, selective,
					selective_logic, priority, position, insertion_order, scan_depth, token_budget, created_at, updated_at
				) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			`, id, pid, string(keysJSON), string(secJSON), wb.Comment, wb.Content, boolInt(wb.Enabled),
				boolInt(wb.Constant), boolInt(wb.Selective), normalizeSelectiveLogic(wb.SelectiveLogic),
				wb.Priority, firstNonEmpty(strings.TrimSpace(wb.Position), "before_char"), wb.InsertionOrder,
				wb.ScanDepth, wb.TokenBudget, createdAt, now)
			if err != nil {
				return nil, err
			}
			if n, _ := res.RowsAffected(); n > 0 {
				counts["worldbook"]++
			}
		} else {
			if _, err := tx.Exec(`
				INSERT INTO worldbook_entries (
					id, persona_id, keys_json, secondary_keys_json, comment, content, enabled, constant, selective,
					selective_logic, priority, position, insertion_order, scan_depth, token_budget, created_at, updated_at
				) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
				ON CONFLICT(id) DO UPDATE SET
					persona_id = excluded.persona_id,
					keys_json = excluded.keys_json,
					secondary_keys_json = excluded.secondary_keys_json,
					comment = excluded.comment,
					content = excluded.content,
					enabled = excluded.enabled,
					constant = excluded.constant,
					selective = excluded.selective,
					selective_logic = excluded.selective_logic,
					priority = excluded.priority,
					position = excluded.position,
					insertion_order = excluded.insertion_order,
					scan_depth = excluded.scan_depth,
					token_budget = excluded.token_budget,
					updated_at = excluded.updated_at
			`, id, pid, string(keysJSON), string(secJSON), wb.Comment, wb.Content, boolInt(wb.Enabled),
				boolInt(wb.Constant), boolInt(wb.Selective), normalizeSelectiveLogic(wb.SelectiveLogic),
				wb.Priority, firstNonEmpty(strings.TrimSpace(wb.Position), "before_char"), wb.InsertionOrder,
				wb.ScanDepth, wb.TokenBudget, createdAt, now); err != nil {
				return nil, err
			}
			counts["worldbook"]++
		}
	}

	// Shared worldbooks
	for _, wb := range pack.SharedWorldbooks {
		wbID := strings.TrimSpace(wb.ID)
		wbName := strings.TrimSpace(wb.Name)
		if wbID == "" || wbName == "" {
			continue
		}
		wbNS := firstNonEmpty(strings.TrimSpace(wb.Namespace), "default")
		createdAt := firstNonEmpty(strings.TrimSpace(wb.CreatedAt), now)
		if strategy == "merge" {
			if _, err := tx.Exec(`
				INSERT OR IGNORE INTO worldbooks (id, namespace, name, description, enabled, priority, created_at, updated_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?)
			`, wbID, wbNS, wbName, wb.Description, boolInt(wb.Enabled), wb.Priority, createdAt, now); err != nil {
				return nil, err
			}
		} else {
			if _, err := tx.Exec(`
				INSERT INTO worldbooks (id, namespace, name, description, enabled, priority, created_at, updated_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?)
				ON CONFLICT(id) DO UPDATE SET
					namespace = excluded.namespace,
					name = excluded.name,
					description = excluded.description,
					enabled = excluded.enabled,
					priority = excluded.priority,
					updated_at = excluded.updated_at
			`, wbID, wbNS, wbName, wb.Description, boolInt(wb.Enabled), wb.Priority, createdAt, now); err != nil {
				return nil, err
			}
		}
		for _, entry := range wb.Entries {
			eid := strings.TrimSpace(entry.ID)
			if eid == "" || strings.TrimSpace(entry.Content) == "" {
				continue
			}
			keysJSON, _ := json.Marshal(nonNilStrings(entry.Keys))
			secJSON, _ := json.Marshal(nonNilStrings(entry.SecondaryKeys))
			eCreated := firstNonEmpty(strings.TrimSpace(entry.CreatedAt), now)
			if strategy == "merge" {
				if _, err := tx.Exec(`
					INSERT OR IGNORE INTO worldbook_book_entries (
						id, book_id, keys_json, secondary_keys_json, comment, content, enabled, constant, selective,
						selective_logic, priority, position, insertion_order, scan_depth, token_budget, created_at, updated_at
					) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
				`, eid, wbID, string(keysJSON), string(secJSON), entry.Comment, entry.Content, boolInt(entry.Enabled),
					boolInt(entry.Constant), boolInt(entry.Selective), normalizeSelectiveLogic(entry.SelectiveLogic),
					entry.Priority, firstNonEmpty(strings.TrimSpace(entry.Position), "after_char"), entry.InsertionOrder,
					entry.ScanDepth, entry.TokenBudget, eCreated, now); err != nil {
					return nil, err
				}
			} else {
				if _, err := tx.Exec(`
					INSERT INTO worldbook_book_entries (
						id, book_id, keys_json, secondary_keys_json, comment, content, enabled, constant, selective,
						selective_logic, priority, position, insertion_order, scan_depth, token_budget, created_at, updated_at
					) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
					ON CONFLICT(id) DO UPDATE SET
						book_id = excluded.book_id,
						keys_json = excluded.keys_json,
						secondary_keys_json = excluded.secondary_keys_json,
						comment = excluded.comment,
						content = excluded.content,
						enabled = excluded.enabled,
						constant = excluded.constant,
						selective = excluded.selective,
						selective_logic = excluded.selective_logic,
						priority = excluded.priority,
						position = excluded.position,
						insertion_order = excluded.insertion_order,
						scan_depth = excluded.scan_depth,
						token_budget = excluded.token_budget,
						updated_at = excluded.updated_at
				`, eid, wbID, string(keysJSON), string(secJSON), entry.Comment, entry.Content, boolInt(entry.Enabled),
					boolInt(entry.Constant), boolInt(entry.Selective), normalizeSelectiveLogic(entry.SelectiveLogic),
					entry.Priority, firstNonEmpty(strings.TrimSpace(entry.Position), "after_char"), entry.InsertionOrder,
					entry.ScanDepth, entry.TokenBudget, eCreated, now); err != nil {
					return nil, err
				}
			}
		}
		for _, pid := range wb.PersonaIDs {
			pid = strings.TrimSpace(pid)
			if pid == "" || !knownPersonas[pid] {
				continue
			}
			if _, err := tx.Exec(`
				INSERT INTO persona_worldbook_links (persona_id, worldbook_id, updated_at)
				VALUES (?, ?, ?)
				ON CONFLICT(persona_id, worldbook_id) DO UPDATE SET updated_at = excluded.updated_at
			`, pid, wbID, now); err != nil {
				return nil, err
			}
		}
		counts["sharedWorldbooks"]++
	}

	// Persona-scoped skills
	for _, sk := range pack.Skills {
		id := strings.TrimSpace(sk.ID)
		name := strings.TrimSpace(sk.Name)
		if id == "" || name == "" || strings.TrimSpace(sk.Instructions) == "" {
			continue
		}
		var existingSkillID string
		if tx.QueryRow("SELECT id FROM skills WHERE name = ?", name).Scan(&existingSkillID) == nil && existingSkillID != "" {
			id = existingSkillID
		}
		mode := strings.ToLower(strings.TrimSpace(sk.ActivationMode))
		if mode != "any" && mode != "all" && mode != "always" {
			mode = "any"
		}
		auths := sk.AllowedAuthorities
		if len(auths) == 0 {
			auths = []string{"member", "admin"}
		}
		trigJSON, _ := json.Marshal(nonNilStrings(sk.Triggers))
		attJSON, _ := json.Marshal(nonNilStrings(sk.AttachmentKinds))
		toolJSON, _ := json.Marshal(nonNilStrings(sk.RequiredTools))
		mcpJSON, _ := json.Marshal(nonNilStrings(sk.RequiredMCPServers))
		authJSON, _ := json.Marshal(auths)
		pidsJSON, _ := json.Marshal(nonNilStrings(sk.PersonaIDs))
		createdAt := firstNonEmpty(strings.TrimSpace(sk.CreatedAt), now)
		if strategy == "merge" {
			res, err := tx.Exec(`
				INSERT OR IGNORE INTO skills (
					id, name, description, instructions, enabled, activation_mode, triggers_json, attachment_kinds_json,
					required_tools_json, required_mcp_servers_json, allowed_authorities_json, persona_ids_json, priority, created_at, updated_at
				) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			`, id, name, sk.Description, sk.Instructions, boolInt(sk.Enabled), mode, string(trigJSON), string(attJSON),
				string(toolJSON), string(mcpJSON), string(authJSON), string(pidsJSON), sk.Priority, createdAt, now)
			if err != nil {
				return nil, err
			}
			if n, _ := res.RowsAffected(); n > 0 {
				counts["skills"]++
			}
		} else {
			if _, err := tx.Exec(`
				INSERT INTO skills (
					id, name, description, instructions, enabled, activation_mode, triggers_json, attachment_kinds_json,
					required_tools_json, required_mcp_servers_json, allowed_authorities_json, persona_ids_json, priority, created_at, updated_at
				) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
				ON CONFLICT(id) DO UPDATE SET
					description = excluded.description,
					instructions = excluded.instructions,
					enabled = excluded.enabled,
					activation_mode = excluded.activation_mode,
					triggers_json = excluded.triggers_json,
					attachment_kinds_json = excluded.attachment_kinds_json,
					required_tools_json = excluded.required_tools_json,
					required_mcp_servers_json = excluded.required_mcp_servers_json,
					allowed_authorities_json = excluded.allowed_authorities_json,
					persona_ids_json = excluded.persona_ids_json,
					priority = excluded.priority,
					updated_at = excluded.updated_at
			`, id, name, sk.Description, sk.Instructions, boolInt(sk.Enabled), mode, string(trigJSON), string(attJSON),
				string(toolJSON), string(mcpJSON), string(authJSON), string(pidsJSON), sk.Priority, createdAt, now); err != nil {
				return nil, err
			}
			counts["skills"]++
		}
	}

	return counts, nil
}

func (a *AgentRuntime) rollbackNisooPack(rollbackID string) (map[string]any, error) {
	if a == nil || a.configStore == nil {
		return nil, errors.New("configuration store is unavailable")
	}
	id := strings.TrimSpace(rollbackID)
	if !nisooPackRollbackIDPattern.MatchString(id) {
		return nil, coreInvalid("invalid rollbackId format")
	}
	if strings.HasPrefix(id, "install_") {
		return a.undoInstallation(id)
	}
	snapPath := filepath.Join(a.nisooPackRollbackDir(), id+".json")
	raw, err := os.ReadFile(snapPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, &coreAPIError{status: http.StatusNotFound, code: "not_found", message: "rollback snapshot not found"}
		}
		return nil, err
	}
	var snap nisooPackRollbackSnapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return nil, coreInvalid("corrupt rollback snapshot")
	}

	s := a.configStore
	if err := ensureCompanionSchema(s.db); err != nil {
		return nil, err
	}

	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	removed := 0
	for _, pid := range snap.CreatedPersonaIDs {
		pid = strings.TrimSpace(pid)
		if pid == "" {
			continue
		}
		for _, stmt := range []string{
			"DELETE FROM worldbook_entries WHERE persona_id = ?",
			"DELETE FROM persona_traits WHERE persona_id = ?",
			"DELETE FROM persona_samples WHERE persona_id = ?",
			"DELETE FROM persona_runtime_profiles WHERE persona_id = ?",
			"DELETE FROM persona_appearance_libraries WHERE persona_id = ?",
			"DELETE FROM persona_worldbook_links WHERE persona_id = ?",
			"DELETE FROM companion_persona_voices WHERE persona_id = ?",
		} {
			if _, err := tx.Exec(stmt, pid); err != nil {
				return nil, err
			}
		}
		if res, err := tx.Exec("DELETE FROM personas WHERE id = ?", pid); err != nil {
			return nil, err
		} else if n, _ := res.RowsAffected(); n > 0 {
			removed++
		}
	}

	restored := map[string]int{}
	if len(snap.PreviousPack.Personas) > 0 {
		existingMap := map[string]string{}
		for _, p := range snap.PreviousPack.Personas {
			existingMap[strings.TrimSpace(p.ID)] = p.Name
		}
		restored, err = applyNisooPackTx(tx, snap.PreviousPack, "overwrite", existingMap)
		if err != nil {
			return nil, err
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}

	s.hydrateDynamicPersonaVoices()
	_ = s.mgmtAudit("nisoo_pack_rollback", "nisoo_pack", id, []string{
		fmt.Sprintf("removed:%d", removed),
		fmt.Sprintf("restored:%d", restored["personas"]),
	})

	return map[string]any{
		"ok":               true,
		"rollbackId":       id,
		"removedPersonas":  removed,
		"restored":         restored,
		"restoredFromTime": snap.CreatedAt,
	}, nil
}

func (a *AgentRuntime) nisooPackRollbackDir() string {
	if a != nil && a.configStore != nil {
		p := strings.TrimSpace(a.configStore.dbPath)
		if p != "" && p != ":memory:" && !strings.HasPrefix(strings.ToLower(p), "file::memory:") {
			return filepath.Join(filepath.Dir(p), "nisoo-pack-rollbacks")
		}
		if m := strings.TrimSpace(a.configStore.mediaDir); m != "" {
			return filepath.Join(m, "nisoo-pack-rollbacks")
		}
	}
	return filepath.Join(os.TempDir(), "nisoo-pack-rollbacks")
}

func personaExistsInTx(tx *sql.Tx, personaID string) bool {
	var count int
	return tx.QueryRow("SELECT COUNT(*) FROM personas WHERE id = ?", personaID).Scan(&count) == nil && count > 0
}

func nextAvailableNisooPersonaID(base string, used map[string]struct{}) string {
	clean := sanitizeNisooPackSlug(base)
	if clean == "" {
		clean = "persona"
	}
	for i := 1; i <= 999; i++ {
		candidate := fmt.Sprintf("%s-copy-%d", clean, i)
		if _, ok := used[candidate]; !ok {
			return candidate
		}
	}
	return fmt.Sprintf("%s-copy-%s", clean, randomNisooPackHex(4))
}

func remapNisooPackPersonaIDs(pack nisooPackDocument, idMap map[string]string) nisooPackDocument {
	remapID := func(old string) string {
		if mapped, ok := idMap[strings.TrimSpace(old)]; ok {
			return mapped
		}
		return strings.TrimSpace(old)
	}
	out := pack
	out.Personas = make([]nativePersona, len(pack.Personas))
	for i, p := range pack.Personas {
		np := p
		newID := remapID(p.ID)
		if newID != p.ID {
			np.ID = newID
			np.Name = p.Name + " (副本)"
		}
		out.Personas[i] = np
	}
	out.RuntimeProfiles = make([]personaRuntimeProfile, len(pack.RuntimeProfiles))
	for i, prof := range pack.RuntimeProfiles {
		np := prof
		np.PersonaID = remapID(prof.PersonaID)
		out.RuntimeProfiles[i] = np
	}
	out.AppearanceLibraries = make([]proSyncAppearanceLibrary, len(pack.AppearanceLibraries))
	for i, lib := range pack.AppearanceLibraries {
		nl := lib
		if nl.SourcePersonaID != "" {
			nl.SourcePersonaID = remapID(nl.SourcePersonaID)
		}
		if len(lib.PersonaIDs) > 0 {
			nl.PersonaIDs = make([]string, len(lib.PersonaIDs))
			for j, pid := range lib.PersonaIDs {
				nl.PersonaIDs[j] = remapID(pid)
			}
		}
		out.AppearanceLibraries[i] = nl
	}
	out.Voices = make([]personaVoiceRecord, len(pack.Voices))
	for i, v := range pack.Voices {
		nv := v
		nv.PersonaID = remapID(v.PersonaID)
		out.Voices[i] = nv
	}
	out.Traits = make([]nativePersonaTrait, len(pack.Traits))
	for i, tr := range pack.Traits {
		nt := tr
		newPID := remapID(tr.PersonaID)
		if newPID != tr.PersonaID {
			nt.ID = fmt.Sprintf("%s-%s", newPID, randomNisooPackHex(4))
		}
		nt.PersonaID = newPID
		out.Traits[i] = nt
	}
	out.Samples = make([]nativePersonaSample, len(pack.Samples))
	for i, sm := range pack.Samples {
		ns := sm
		newPID := remapID(sm.PersonaID)
		if newPID != sm.PersonaID {
			ns.ID = fmt.Sprintf("%s-%s", newPID, randomNisooPackHex(4))
		}
		ns.PersonaID = newPID
		out.Samples[i] = ns
	}
	out.Worldbook = make([]nativeWorldbookEntry, len(pack.Worldbook))
	for i, wb := range pack.Worldbook {
		nw := wb
		newPID := remapID(wb.PersonaID)
		if newPID != wb.PersonaID {
			nw.ID = fmt.Sprintf("%s-%s", newPID, randomNisooPackHex(4))
		}
		nw.PersonaID = newPID
		out.Worldbook[i] = nw
	}
	out.SharedWorldbooks = make([]sharedWorldbookRecord, len(pack.SharedWorldbooks))
	for i, swb := range pack.SharedWorldbooks {
		nsw := swb
		if len(swb.PersonaIDs) > 0 {
			nsw.PersonaIDs = make([]string, len(swb.PersonaIDs))
			for j, pid := range swb.PersonaIDs {
				nsw.PersonaIDs[j] = remapID(pid)
			}
		}
		out.SharedWorldbooks[i] = nsw
	}
	out.Skills = make([]nisooPackSkill, len(pack.Skills))
	for i, sk := range pack.Skills {
		nsk := sk
		if len(sk.PersonaIDs) > 0 {
			nsk.PersonaIDs = make([]string, len(sk.PersonaIDs))
			for j, pid := range sk.PersonaIDs {
				nsk.PersonaIDs[j] = remapID(pid)
			}
		}
		out.Skills[i] = nsk
	}
	return out
}

func sanitizeNisooPackSlug(raw string) string {
	raw = strings.ToLower(strings.TrimSpace(raw))
	var b strings.Builder
	lastDash := false
	for _, r := range raw {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			lastDash = false
		} else if r == '-' || r == '_' || r == ' ' {
			if b.Len() > 0 && !lastDash {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	return strings.Trim(b.String(), "-")
}

func randomNisooPackHex(nBytes int) string {
	buf := make([]byte, nBytes)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("%x", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf)
}

func truncateNisooPackPreview(raw string, maxRunes int) string {
	clean := strings.TrimSpace(raw)
	runes := []rune(clean)
	if len(runes) <= maxRunes {
		return clean
	}
	return string(runes[:maxRunes]) + "…"
}
