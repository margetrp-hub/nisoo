// Nisoo Core — Author: ohlao

package main

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"time"
)

const (
	maxCCv3PNGBytes         = 8 * 1024 * 1024
	maxCCv3JSONBytes        = 2 * 1024 * 1024
	maxCCv3WorldbookEntries = 200
)

var pngSignature = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}

type ccv3LoreEntry struct {
	ID             any      `json:"id,omitempty"`
	Keys           []string `json:"keys"`
	SecondaryKeys  []string `json:"secondary_keys,omitempty"`
	Content        string   `json:"content"`
	Comment        string   `json:"comment,omitempty"`
	Name           string   `json:"name,omitempty"`
	Enabled        *bool    `json:"enabled,omitempty"`
	Constant       bool     `json:"constant,omitempty"`
	Selective      bool     `json:"selective,omitempty"`
	SelectiveLogic any      `json:"selective_logic,omitempty"`
	InsertionOrder int      `json:"insertion_order,omitempty"`
	Priority       int      `json:"priority,omitempty"`
	Position       string   `json:"position,omitempty"`
	ScanDepth      *int     `json:"scan_depth,omitempty"`
	Extensions     map[string]any `json:"extensions,omitempty"`
}

type ccv3CharacterBook struct {
	Name              string          `json:"name,omitempty"`
	ScanDepth         int             `json:"scan_depth,omitempty"`
	TokenBudget       int             `json:"token_budget,omitempty"`
	RecursiveScanning bool            `json:"recursive_scanning,omitempty"`
	Entries           []ccv3LoreEntry `json:"entries"`
}

type ccv3CardData struct {
	Name                    string             `json:"name"`
	Description             string             `json:"description"`
	Personality             string             `json:"personality"`
	Scenario                string             `json:"scenario"`
	FirstMes                string             `json:"first_mes"`
	MesExample              string             `json:"mes_example"`
	CreatorNotes            string             `json:"creator_notes,omitempty"`
	SystemPrompt            string             `json:"system_prompt,omitempty"`
	PostHistoryInstructions string             `json:"post_history_instructions,omitempty"`
	AlternateGreetings      []string           `json:"alternate_greetings,omitempty"`
	Tags                    []string           `json:"tags,omitempty"`
	Creator                 string             `json:"creator,omitempty"`
	CharacterVersion        string             `json:"character_version,omitempty"`
	CharacterBook           *ccv3CharacterBook `json:"character_book,omitempty"`
	Extensions              map[string]any     `json:"extensions,omitempty"`
}

type ccv3CharacterCard struct {
	Spec        string       `json:"spec"`
	SpecVersion string       `json:"spec_version"`
	Data        ccv3CardData `json:"data"`
	// Legacy V2 mirrored fields for broad compatibility
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
	Personality string `json:"personality,omitempty"`
	Scenario    string `json:"scenario,omitempty"`
	FirstMes    string `json:"first_mes,omitempty"`
	MesExample  string `json:"mes_example,omitempty"`
}

type parsedPersonaCard struct {
	Spec              string                    `json:"spec"`
	SpecVersion       string                    `json:"specVersion"`
	Persona           nativePersona             `json:"persona"`
	Worldbook         []nativeWorldbookEntry    `json:"worldbook"`
	WorldbookCount    int                       `json:"worldbookCount"`
	WorkshopBlueprint *PersonaWorkshopBlueprint `json:"workshopBlueprint,omitempty"`
	Warnings          []string                  `json:"warnings,omitempty"`
}

func normalizeSelectiveLogic(raw any) string {
	switch v := raw.(type) {
	case string:
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "", "and_any", "0":
			return "and_any"
		case "not_all", "1":
			return "not_all"
		case "not_any", "2":
			return "not_any"
		case "and_all", "3":
			return "and_all"
		}
	case float64:
		switch int(v) {
		case 1:
			return "not_all"
		case 2:
			return "not_any"
		case 3:
			return "and_all"
		default:
			return "and_any"
		}
	case int:
		switch v {
		case 1:
			return "not_all"
		case 2:
			return "not_any"
		case 3:
			return "and_all"
		default:
			return "and_any"
		}
	}
	return "and_any"
}

func mapCCv3Position(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "before_char", "0":
		return "before_char"
	case "after_char", "1":
		return "after_char"
	case "before_example", "2":
		return "before_example"
	case "after_example", "3":
		return "after_example"
	default:
		return "after_char"
	}
}

func sanitizeCardText(raw string, maxRunes int) string {
	var b strings.Builder
	b.Grow(len(raw))
	for _, r := range raw {
		if r == '\x00' || (r < 0x20 && r != '\n' && r != '\r' && r != '\t') {
			continue
		}
		b.WriteRune(r)
	}
	return truncateRunes(strings.TrimSpace(b.String()), maxRunes)
}

func extractCardJSONFromPNG(pngBytes []byte) (specHint string, rawJSON []byte, err error) {
	if len(pngBytes) < len(pngSignature)+12 || !bytes.Equal(pngBytes[:len(pngSignature)], pngSignature) {
		return "", nil, coreInvalid("invalid PNG signature")
	}
	if len(pngBytes) > maxCCv3PNGBytes {
		return "", nil, coreInvalid("PNG character card exceeds 8MB limit")
	}
	offset := len(pngSignature)
	var v3Raw, v2Raw []byte
	for offset+12 <= len(pngBytes) {
		chunkLenU64 := uint64(binary.BigEndian.Uint32(pngBytes[offset : offset+4]))
		if uint64(offset)+12+chunkLenU64 > uint64(len(pngBytes)) {
			return "", nil, coreInvalid("corrupted PNG chunk structure")
		}
		chunkLen := int(chunkLenU64)
		chunkType := string(pngBytes[offset+4 : offset+8])
		dataStart := offset + 8
		dataEnd := dataStart + chunkLen
		wantCRC := binary.BigEndian.Uint32(pngBytes[dataEnd : dataEnd+4])
		if crc32.ChecksumIEEE(pngBytes[offset+4:dataEnd]) != wantCRC {
			return "", nil, coreInvalid("corrupted PNG chunk CRC")
		}
		chunkData := pngBytes[dataStart:dataEnd]
		switch chunkType {
		case "tEXt":
			if nul := bytes.IndexByte(chunkData, 0); nul > 0 {
				kw := strings.ToLower(strings.TrimSpace(string(chunkData[:nul])))
				val := strings.TrimSpace(string(chunkData[nul+1:]))
				if kw == "ccv3" && v3Raw == nil {
					if decoded, decErr := decodeBase64Flexible(val); decErr == nil {
						v3Raw = decoded
					}
				} else if kw == "chara" && v2Raw == nil {
					if decoded, decErr := decodeBase64Flexible(val); decErr == nil {
						v2Raw = decoded
					}
				}
			}
		case "iTXt":
			if kw, textVal, ok := parsePNGITXtChunk(chunkData); ok {
				kw = strings.ToLower(strings.TrimSpace(kw))
				if kw == "ccv3" && v3Raw == nil {
					if decoded, decErr := decodeBase64Flexible(textVal); decErr == nil {
						v3Raw = decoded
					} else if json.Valid([]byte(textVal)) {
						v3Raw = []byte(textVal)
					}
				} else if kw == "chara" && v2Raw == nil {
					if decoded, decErr := decodeBase64Flexible(textVal); decErr == nil {
						v2Raw = decoded
					} else if json.Valid([]byte(textVal)) {
						v2Raw = []byte(textVal)
					}
				}
			}
		case "IEND":
			offset = len(pngBytes)
			continue
		}
		offset = dataEnd + 4
	}
	if len(v3Raw) > 0 {
		return "ccv3", v3Raw, nil
	}
	if len(v2Raw) > 0 {
		return "chara_v2", v2Raw, nil
	}
	return "", nil, coreInvalid("PNG does not contain ccv3 or chara character metadata")
}

func parsePNGITXtChunk(data []byte) (string, string, bool) {
	nul := bytes.IndexByte(data, 0)
	if nul <= 0 || nul+3 > len(data) {
		return "", "", false
	}
	keyword := string(data[:nul])
	compFlag := data[nul+1]
	rest := data[nul+3:]
	// skip language tag + translated keyword
	langEnd := bytes.IndexByte(rest, 0)
	if langEnd < 0 || langEnd+1 >= len(rest) {
		return "", "", false
	}
	rest = rest[langEnd+1:]
	transEnd := bytes.IndexByte(rest, 0)
	if transEnd < 0 || transEnd+1 > len(rest) {
		return "", "", false
	}
	payload := rest[transEnd+1:]
	if compFlag == 1 {
		zr, err := zlib.NewReader(bytes.NewReader(payload))
		if err != nil {
			return "", "", false
		}
		defer zr.Close()
		decompressed, err := io.ReadAll(io.LimitReader(zr, maxCCv3JSONBytes+1))
		if err != nil || len(decompressed) > maxCCv3JSONBytes {
			return "", "", false
		}
		payload = decompressed
	}
	return keyword, strings.TrimSpace(string(payload)), true
}

func decodeBase64Flexible(raw string) ([]byte, error) {
	cleaned := strings.TrimSpace(raw)
	if cleaned == "" {
		return nil, errors.New("empty base64")
	}
	if data, err := base64.StdEncoding.DecodeString(cleaned); err == nil {
		return data, nil
	}
	if data, err := base64.RawStdEncoding.DecodeString(cleaned); err == nil {
		return data, nil
	}
	return nil, errors.New("invalid base64 payload")
}

func embedCardJSONIntoPNG(basePNG []byte, ccv3JSON, charaJSON []byte) ([]byte, error) {
	if len(basePNG) == 0 {
		img := image.NewRGBA(image.Rect(0, 0, 64, 64))
		for y := 0; y < 64; y++ {
			for x := 0; x < 64; x++ {
				img.Set(x, y, color.RGBA{R: 18, G: 32, B: 68, A: 255})
			}
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			return nil, err
		}
		basePNG = buf.Bytes()
	}
	if len(basePNG) < len(pngSignature)+12 || !bytes.Equal(basePNG[:len(pngSignature)], pngSignature) {
		return nil, coreInvalid("invalid PNG cover image")
	}
	var out bytes.Buffer
	out.Write(pngSignature)

	offset := len(pngSignature)
	inserted := false
	for offset+12 <= len(basePNG) {
		chunkLenU64 := uint64(binary.BigEndian.Uint32(basePNG[offset : offset+4]))
		if uint64(offset)+12+chunkLenU64 > uint64(len(basePNG)) {
			return nil, coreInvalid("corrupted PNG structure")
		}
		chunkLen := int(chunkLenU64)
		chunkType := string(basePNG[offset+4 : offset+8])
		dataStart := offset + 8
		dataEnd := dataStart + chunkLen
		wantCRC := binary.BigEndian.Uint32(basePNG[dataEnd : dataEnd+4])
		if crc32.ChecksumIEEE(basePNG[offset+4:dataEnd]) != wantCRC {
			return nil, coreInvalid("corrupted PNG chunk CRC")
		}
		chunkData := basePNG[dataStart:dataEnd]
		if chunkType == "tEXt" || chunkType == "iTXt" || chunkType == "zTXt" {
			if nul := bytes.IndexByte(chunkData, 0); nul > 0 {
				kw := strings.ToLower(strings.TrimSpace(string(chunkData[:nul])))
				if kw == "ccv3" || kw == "chara" {
					offset = dataEnd + 4
					continue
				}
			}
		}
		if chunkType == "IEND" && !inserted {
			writePNGTextChunk(&out, "ccv3", base64.StdEncoding.EncodeToString(ccv3JSON))
			writePNGTextChunk(&out, "chara", base64.StdEncoding.EncodeToString(charaJSON))
			inserted = true
		}
		out.Write(basePNG[offset : dataEnd+4])
		offset = dataEnd + 4
		if chunkType == "IEND" {
			break
		}
	}
	if !inserted {
		return nil, coreInvalid("PNG missing IEND chunk")
	}
	return out.Bytes(), nil
}

func writePNGTextChunk(w *bytes.Buffer, keyword, value string) {
	payload := append([]byte(keyword), 0)
	payload = append(payload, []byte(value)...)
	var lenBuf [4]byte
	binary.BigEndian.PutUint32(lenBuf[:], uint32(len(payload)))
	w.Write(lenBuf[:])
	w.WriteString("tEXt")
	w.Write(payload)
	crc := crc32.NewIEEE()
	_, _ = crc.Write([]byte("tEXt"))
	_, _ = crc.Write(payload)
	var crcBuf [4]byte
	binary.BigEndian.PutUint32(crcBuf[:], crc.Sum32())
	w.Write(crcBuf[:])
}

func decodePersonaCardBytes(rawBytes []byte, filename string) (parsedPersonaCard, error) {
	if len(rawBytes) == 0 {
		return parsedPersonaCard{}, coreInvalid("empty character card file")
	}
	var jsonBytes []byte
	var avatarURI string
	var specHint string

	if len(rawBytes) >= len(pngSignature) && bytes.Equal(rawBytes[:len(pngSignature)], pngSignature) {
		var err error
		specHint, jsonBytes, err = extractCardJSONFromPNG(rawBytes)
		if err != nil {
			return parsedPersonaCard{}, err
		}
		avatarURI = "data:image/png;base64," + base64.StdEncoding.EncodeToString(rawBytes)
	} else {
		if len(rawBytes) > maxCCv3JSONBytes {
			return parsedPersonaCard{}, coreInvalid("JSON character card exceeds 2MB limit")
		}
		jsonBytes = rawBytes
	}

	if len(jsonBytes) > maxCCv3JSONBytes {
		return parsedPersonaCard{}, coreInvalid("character card JSON payload exceeds 2MB limit")
	}

	var card ccv3CharacterCard
	if err := json.Unmarshal(jsonBytes, &card); err != nil {
		return parsedPersonaCard{}, coreInvalid("invalid character card JSON")
	}

	data := card.Data
	if strings.TrimSpace(data.Name) == "" {
		data.Name = card.Name
		data.Description = card.Description
		data.Personality = card.Personality
		data.Scenario = card.Scenario
		data.FirstMes = card.FirstMes
		data.MesExample = card.MesExample
	}
	name := sanitizeCardText(data.Name, 80)
	if name == "" {
		base := strings.TrimSuffix(filepath.Base(strings.TrimSpace(filename)), filepath.Ext(strings.TrimSpace(filename)))
		name = sanitizeCardText(base, 80)
	}
	if name == "" {
		return parsedPersonaCard{}, coreInvalid("character card missing name")
	}

	spec := strings.TrimSpace(card.Spec)
	if spec == "" {
		if specHint == "ccv3" {
			spec = "chara_card_v3"
		} else {
			spec = "chara_card_v2"
		}
	}
	specVersion := firstNonEmpty(strings.TrimSpace(card.SpecVersion), "3.0")

	altGreetings := make([]string, 0, len(data.AlternateGreetings))
	for _, g := range data.AlternateGreetings {
		if clean := sanitizeCardText(g, 2000); clean != "" {
			altGreetings = append(altGreetings, clean)
		}
		if len(altGreetings) >= 12 {
			break
		}
	}
	tags := normalizeStringSlice(data.Tags, 20, 40)

	persona := nativePersona{
		Namespace:               "default",
		Name:                    name,
		Description:             sanitizeCardText(data.Description, 4000),
		Personality:             sanitizeCardText(data.Personality, 2000),
		Scenario:                sanitizeCardText(data.Scenario, 2000),
		FirstMessage:            sanitizeCardText(data.FirstMes, 2000),
		SystemPrompt:            sanitizeCardText(data.SystemPrompt, 4000),
		PostHistoryInstructions: sanitizeCardText(data.PostHistoryInstructions, 2000),
		MessageExample:          sanitizeCardText(data.MesExample, 4000),
		AlternateGreetings:      altGreetings,
		Tags:                    tags,
		Creator:                 sanitizeCardText(data.Creator, 80),
		CharacterVersion:        firstNonEmpty(sanitizeCardText(data.CharacterVersion, 40), "1.0"),
		SourceFormat:            spec,
		SourceVersion:           specVersion,
		AvatarDataURI:           avatarURI,
	}

	var entries []nativeWorldbookEntry
	var warnings []string
	if data.CharacterBook != nil && len(data.CharacterBook.Entries) > 0 {
		defaultDepth := data.CharacterBook.ScanDepth
		if defaultDepth < 0 {
			defaultDepth = 0
		}
		if defaultDepth > 30 {
			defaultDepth = 30
		}
		for idx, item := range data.CharacterBook.Entries {
			if len(entries) >= maxCCv3WorldbookEntries {
				warnings = append(warnings, fmt.Sprintf("背景设定条目超过 %d 上限，已截断多余条目", maxCCv3WorldbookEntries))
				break
			}
			content := sanitizeCardText(item.Content, 8000)
			if content == "" {
				continue
			}
			enabled := true
			if item.Enabled != nil {
				enabled = *item.Enabled
			}
			depth := defaultDepth
			if item.ScanDepth != nil && *item.ScanDepth >= 0 && *item.ScanDepth <= 30 {
				depth = *item.ScanDepth
			}
			comment := firstNonEmpty(sanitizeCardText(item.Comment, 120), sanitizeCardText(item.Name, 120), fmt.Sprintf("lore-%d", idx+1))
			logic := normalizeSelectiveLogic(item.SelectiveLogic)
			entries = append(entries, nativeWorldbookEntry{
				Keys:           normalizeStringSlice(item.Keys, 32, 64),
				SecondaryKeys:  normalizeStringSlice(item.SecondaryKeys, 32, 64),
				Comment:        comment,
				Content:        content,
				Enabled:        enabled,
				Constant:       item.Constant,
				Selective:      item.Selective,
				SelectiveLogic: logic,
				Priority:       item.Priority,
				Position:       mapCCv3Position(item.Position),
				InsertionOrder: item.InsertionOrder,
				ScanDepth:      depth,
			})
		}
	}

	var parsedBP *PersonaWorkshopBlueprint
	if rawExt, ok := data.Extensions["erdai_workshop_blueprint"]; ok && rawExt != nil {
		if rawBytesExt, mErr := json.Marshal(rawExt); mErr == nil {
			var decodedBP PersonaWorkshopBlueprint
			if uErr := json.Unmarshal(rawBytesExt, &decodedBP); uErr == nil && strings.TrimSpace(decodedBP.Name) != "" {
				parsedBP = &decodedBP
			} else {
				warnings = append(warnings, "extensions.erdai_workshop_blueprint 解析失败，已忽略工坊配方")
			}
		}
	}

	return parsedPersonaCard{
		Spec:              spec,
		SpecVersion:       specVersion,
		Persona:           persona,
		Worldbook:         entries,
		WorldbookCount:    len(entries),
		WorkshopBlueprint: parsedBP,
		Warnings:          warnings,
	}, nil
}

func encodePersonaCard(persona nativePersona, worldbook []nativeWorldbookEntry) (ccv3JSON []byte, charaJSON []byte, err error) {
	return encodePersonaCardWithBlueprint(persona, worldbook, nil)
}

func encodePersonaCardWithBlueprint(persona nativePersona, worldbook []nativeWorldbookEntry, bp *PersonaWorkshopBlueprint) (ccv3JSON []byte, charaJSON []byte, err error) {
	lore := make([]ccv3LoreEntry, 0, len(worldbook))
	for _, entry := range worldbook {
		enabled := entry.Enabled
		depth := entry.ScanDepth
		lore = append(lore, ccv3LoreEntry{
			ID:             entry.ID,
			Keys:           nonNilStrings(entry.Keys),
			SecondaryKeys:  nonNilStrings(entry.SecondaryKeys),
			Comment:        entry.Comment,
			Name:           entry.Comment,
			Content:        entry.Content,
			Enabled:        &enabled,
			Constant:       entry.Constant,
			Selective:      entry.Selective,
			SelectiveLogic: firstNonEmpty(entry.SelectiveLogic, "and_any"),
			Priority:       entry.Priority,
			Position:       firstNonEmpty(entry.Position, "after_char"),
			InsertionOrder: entry.InsertionOrder,
			ScanDepth:      &depth,
		})
	}
	var book *ccv3CharacterBook
	if len(lore) > 0 {
		book = &ccv3CharacterBook{
			Name:    persona.Name + " 背景设定",
			Entries: lore,
		}
	}
	var exts map[string]any
	if bp != nil {
		exts = map[string]any{
			"erdai_workshop_blueprint": bp,
		}
	}
	data := ccv3CardData{
		Name:                    persona.Name,
		Description:             persona.Description,
		Personality:             persona.Personality,
		Scenario:                persona.Scenario,
		FirstMes:                persona.FirstMessage,
		MesExample:              persona.MessageExample,
		SystemPrompt:            persona.SystemPrompt,
		PostHistoryInstructions: persona.PostHistoryInstructions,
		AlternateGreetings:      nonNilStrings(persona.AlternateGreetings),
		Tags:                    nonNilStrings(persona.Tags),
		Creator:                 persona.Creator,
		CharacterVersion:        firstNonEmpty(persona.CharacterVersion, "1.0"),
		CharacterBook:           book,
		Extensions:              exts,
	}
	v3 := ccv3CharacterCard{
		Spec:        "chara_card_v3",
		SpecVersion: "3.0",
		Data:        data,
		Name:        data.Name,
		Description: data.Description,
		Personality: data.Personality,
		Scenario:    data.Scenario,
		FirstMes:    data.FirstMes,
		MesExample:  data.MesExample,
	}
	v2 := ccv3CharacterCard{
		Spec:        "chara_card_v2",
		SpecVersion: "2.0",
		Data:        data,
		Name:        data.Name,
		Description: data.Description,
		Personality: data.Personality,
		Scenario:    data.Scenario,
		FirstMes:    data.FirstMes,
		MesExample:  data.MesExample,
	}
	ccv3JSON, err = json.MarshalIndent(v3, "", "  ")
	if err != nil {
		return nil, nil, err
	}
	charaJSON, err = json.Marshal(v2)
	if err != nil {
		return nil, nil, err
	}
	return ccv3JSON, charaJSON, nil
}

func (s *coreConfigStore) importParsedPersonaCard(parsed parsedPersonaCard, namespace string) (nativePersona, int, error) {
	if s == nil || s.db == nil {
		return nativePersona{}, 0, errors.New("configuration store is unavailable")
	}
	if err := ensureCompanionSchema(s.db); err != nil {
		return nativePersona{}, 0, err
	}
	ns, err := normalizeCoreNamespace(namespace)
	if err != nil {
		return nativePersona{}, 0, err
	}
	pid, err := randomID("ccv3")
	if err != nil {
		return nativePersona{}, 0, err
	}
	payload := corePersonaPayload{
		ID:                      &pid,
		Namespace:               &ns,
		Name:                    &parsed.Persona.Name,
		Description:             &parsed.Persona.Description,
		Personality:             &parsed.Persona.Personality,
		Scenario:                &parsed.Persona.Scenario,
		FirstMessage:            &parsed.Persona.FirstMessage,
		SystemPrompt:            &parsed.Persona.SystemPrompt,
		PostHistoryInstructions: &parsed.Persona.PostHistoryInstructions,
		MessageExample:          &parsed.Persona.MessageExample,
		AlternateGreetings:      &parsed.Persona.AlternateGreetings,
		Tags:                    &parsed.Persona.Tags,
		Creator:                 &parsed.Persona.Creator,
		CharacterVersion:        &parsed.Persona.CharacterVersion,
		SourceFormat:            &parsed.Persona.SourceFormat,
		SourceVersion:           &parsed.Persona.SourceVersion,
	}
	if parsed.Persona.AvatarDataURI != "" {
		payload.AvatarDataURI = &parsed.Persona.AvatarDataURI
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	personaVal, err := personaPayloadValues(payload, nativePersona{
		ID: pid, Namespace: ns, CharacterVersion: "1.0", SourceFormat: "native", SourceVersion: "1.0",
		AlternateGreetings: []string{}, Tags: []string{}, CreatedAt: now, UpdatedAt: now,
	})
	if err != nil {
		return nativePersona{}, 0, err
	}
	altJSON, _ := json.Marshal(nonNilStrings(personaVal.AlternateGreetings))
	tagsJSON, _ := json.Marshal(nonNilStrings(personaVal.Tags))

	validatedLore := make([]nativeWorldbookEntry, 0, len(parsed.Worldbook))
	for _, entry := range parsed.Worldbook {
		eCopy := entry
		wbID, idErr := randomID("wb")
		if idErr != nil {
			continue
		}
		wbPayload := coreWorldbookPayload{
			ID:             &wbID,
			Keys:           &eCopy.Keys,
			SecondaryKeys:  &eCopy.SecondaryKeys,
			Comment:        &eCopy.Comment,
			Content:        &eCopy.Content,
			Enabled:        &eCopy.Enabled,
			Constant:       &eCopy.Constant,
			Selective:      &eCopy.Selective,
			SelectiveLogic: &eCopy.SelectiveLogic,
			Priority:       &eCopy.Priority,
			Position:       &eCopy.Position,
			InsertionOrder: &eCopy.InsertionOrder,
			ScanDepth:      &eCopy.ScanDepth,
		}
		wbVal, wbErr := worldbookPayloadValues(wbPayload, map[string]json.RawMessage{}, nativeWorldbookEntry{
			ID: wbID, PersonaID: pid, Keys: []string{}, SecondaryKeys: []string{},
			Enabled: true, SelectiveLogic: "and_any", Position: "after_char",
			CreatedAt: now, UpdatedAt: now,
		})
		if wbErr == nil {
			validatedLore = append(validatedLore, wbVal)
		}
	}

	tx, err := s.db.Begin()
	if err != nil {
		return nativePersona{}, 0, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.Exec(`
		INSERT INTO personas (
			id, namespace, name, description, personality, scenario, first_message,
			system_prompt, post_history_instructions, message_example, alternate_greetings_json,
			tags_json, creator, character_version, source_format, source_version, avatar_data_uri, visual_description,
			created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, personaVal.ID, personaVal.Namespace, personaVal.Name, personaVal.Description, personaVal.Personality, personaVal.Scenario,
		personaVal.FirstMessage, personaVal.SystemPrompt, personaVal.PostHistoryInstructions, personaVal.MessageExample,
		string(altJSON), string(tagsJSON), personaVal.Creator, personaVal.CharacterVersion, personaVal.SourceFormat,
		personaVal.SourceVersion, personaVal.AvatarDataURI, personaVal.VisualDescription, personaVal.CreatedAt, personaVal.UpdatedAt); err != nil {
		return nativePersona{}, 0, err
	}
	importedLore := 0
	if len(validatedLore) > 0 {
		stmt, prepErr := tx.Prepare(`
			INSERT INTO worldbook_entries (
				id, persona_id, keys_json, secondary_keys_json, comment, content, enabled, constant,
				selective, selective_logic, priority, position, insertion_order, scan_depth, token_budget, created_at, updated_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`)
		if prepErr != nil {
			return nativePersona{}, 0, prepErr
		}
		for _, wbVal := range validatedLore {
			keysJSON, _ := json.Marshal(nonNilStrings(wbVal.Keys))
			secJSON, _ := json.Marshal(nonNilStrings(wbVal.SecondaryKeys))
			if _, execErr := stmt.Exec(
				wbVal.ID, wbVal.PersonaID, string(keysJSON), string(secJSON), wbVal.Comment, wbVal.Content,
				boolInt(wbVal.Enabled), boolInt(wbVal.Constant), boolInt(wbVal.Selective), normalizeSelectiveLogic(wbVal.SelectiveLogic),
				wbVal.Priority, wbVal.Position, wbVal.InsertionOrder, wbVal.ScanDepth, wbVal.TokenBudget, wbVal.CreatedAt, wbVal.UpdatedAt,
			); execErr != nil {
				_ = stmt.Close()
				return nativePersona{}, 0, execErr
			}
			importedLore++
		}
		_ = stmt.Close()
	}
	if err = tx.Commit(); err != nil {
		return nativePersona{}, 0, err
	}

	created, _, err := s.persona(ns, pid)
	if err != nil {
		return nativePersona{}, 0, err
	}
	if ensureErr := s.ensurePersonaAppearanceLibrary(ns, created.ID, created.Name, created.VisualDescription); ensureErr != nil {
		return nativePersona{}, 0, ensureErr
	}
	if err := s.ensurePersonaReadyForCompanion(created, companionReadyOptions{}); err != nil {
		return nativePersona{}, 0, err
	}
	if ns == "default" {
		_ = s.ensureAvatarBackedPrimaryReference(ns, created.ID, created.Name, created.AvatarDataURI)
	}
	if parsed.WorkshopBlueprint != nil {
		_ = s.savePersonaWorkshopBlueprintMeta(created.ID, *parsed.WorkshopBlueprint)
	}
	return created, importedLore, nil
}

func (s *coreConfigStore) handleImportPersonaCard(w http.ResponseWriter, r *http.Request) error {
	if r.Method != http.MethodPost {
		return &coreAPIError{status: http.StatusMethodNotAllowed, code: "method_not_allowed", message: "method not allowed"}
	}
	previewRaw := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("preview")))
	previewOnly := previewRaw == "1" || previewRaw == "true"
	namespace := strings.TrimSpace(r.URL.Query().Get("namespace"))

	r.Body = http.MaxBytesReader(w, r.Body, maxCCv3PNGBytes+64*1024)
	contentType := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
	var fileBytes []byte
	var filename string
	if strings.HasPrefix(contentType, "multipart/form-data") {
		if err := r.ParseMultipartForm(maxCCv3PNGBytes + 64*1024); err != nil {
			return coreInvalid("failed to parse multipart card upload")
		}
		if r.MultipartForm != nil {
			defer r.MultipartForm.RemoveAll()
		}
		file, header, err := r.FormFile("file")
		if err != nil {
			return coreInvalid("multipart field 'file' is required")
		}
		defer file.Close()
		if header != nil {
			filename = header.Filename
		}
		data, err := io.ReadAll(io.LimitReader(file, maxCCv3PNGBytes+1))
		if err != nil {
			return coreInvalid("failed to read uploaded file")
		}
		fileBytes = data
	} else {
		data, err := io.ReadAll(io.LimitReader(r.Body, maxCCv3PNGBytes+1))
		if err != nil {
			return coreInvalid("failed to read request body")
		}
		fileBytes = data
	}

	parsed, err := decodePersonaCardBytes(fileBytes, filename)
	if err != nil {
		return err
	}
	if previewOnly {
		writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
			"preview":           true,
			"spec":              parsed.Spec,
			"specVersion":       parsed.SpecVersion,
			"persona":           parsed.Persona,
			"worldbookCount":    parsed.WorldbookCount,
			"workshopBlueprint": parsed.WorkshopBlueprint,
			"warnings":          parsed.Warnings,
		}})
		return nil
	}
	created, loreCount, err := s.importParsedPersonaCard(parsed, namespace)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, map[string]any{"data": map[string]any{
		"persona":           created,
		"worldbookCount":    loreCount,
		"spec":              parsed.Spec,
		"workshopBlueprint": parsed.WorkshopBlueprint,
		"warnings":          parsed.Warnings,
	}})
	return nil
}

func (s *coreConfigStore) handleExportPersonaCard(w http.ResponseWriter, r *http.Request, personaID, namespace string) error {
	if r.Method != http.MethodGet {
		return &coreAPIError{status: http.StatusMethodNotAllowed, code: "method_not_allowed", message: "method not allowed"}
	}
	persona, found, err := s.persona(namespace, personaID)
	if err != nil {
		return err
	}
	if !found {
		return &coreAPIError{status: http.StatusNotFound, code: "not_found", message: "persona not found"}
	}
	wbPage, err := s.listWorldbook(namespace, personaID, 200, 0)
	if err != nil {
		return err
	}
	var bpPtr *PersonaWorkshopBlueprint
	if loadedBP, ok := s.loadPersonaWorkshopBlueprintMeta(personaID); ok {
		bpPtr = &loadedBP
	}
	ccv3JSON, charaJSON, err := encodePersonaCardWithBlueprint(persona, wbPage.Items, bpPtr)
	if err != nil {
		return err
	}
	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	safeName := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			return r
		}
		return '_'
	}, persona.ID)
	if safeName == "" {
		safeName = "persona"
	}

	if format == "png" {
		var basePNG []byte
		if strings.HasPrefix(persona.AvatarDataURI, "data:image/png;base64,") {
			if decoded, decErr := base64.StdEncoding.DecodeString(strings.TrimPrefix(persona.AvatarDataURI, "data:image/png;base64,")); decErr == nil {
				basePNG = decoded
			}
		}
		pngBytes, err := embedCardJSONIntoPNG(basePNG, ccv3JSON, charaJSON)
		if err != nil {
			return err
		}
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s-ccv3.png"`, safeName))
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Export-Timestamp", time.Now().UTC().Format(time.RFC3339))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(pngBytes)
		return nil
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s-ccv3.json"`, safeName))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(ccv3JSON)
	return nil
}
