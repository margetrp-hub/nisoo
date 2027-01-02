// Nisoo Core — Author: ohlao

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	providerProtocolComfyUI       = "comfyui_workflow"
	comfyUIWorkflowIntegrationKey = "comfyui_workflow_configs"
	maxComfyUIWorkflowBytes       = 512 * 1024
)

func isComfyUIProtocol(protocol string) bool {
	return strings.EqualFold(strings.TrimSpace(protocol), providerProtocolComfyUI)
}

func isComfyUITarget(provider, protocol string) bool {
	return isComfyUIProtocol(protocol) || strings.EqualFold(strings.TrimSpace(provider), "comfyui")
}

type comfyUIWorkflowConfig struct {
	ConnectionID          string `json:"connectionId,omitempty"`
	WorkflowJSON          string `json:"workflowJson"`
	PromptNodeID          string `json:"promptNodeId"`
	PromptInputName       string `json:"promptInputName"`
	NegativeNodeID        string `json:"negativeNodeId,omitempty"`
	NegativeInputName     string `json:"negativeInputName,omitempty"`
	DefaultNegativePrompt string `json:"defaultNegativePrompt,omitempty"`
	SeedNodeID            string `json:"seedNodeId,omitempty"`
	SeedInputName         string `json:"seedInputName,omitempty"`
	WidthNodeID           string `json:"widthNodeId,omitempty"`
	Width                 int    `json:"width,omitempty"`
	Height                int    `json:"height,omitempty"`
	PollIntervalMS        int    `json:"pollIntervalMs,omitempty"`
	MaxPollSeconds        int    `json:"maxPollSeconds,omitempty"`
	UpdatedAt             string `json:"updatedAt,omitempty"`
}

func defaultComfyUIWorkflowJSON() string {
	return `{
  "3": {
    "class_type": "KSampler",
    "inputs": {
      "cfg": 5.5,
      "denoise": 1,
      "latent_image": ["5", 0],
      "model": ["4", 0],
      "negative": ["7", 0],
      "positive": ["6", 0],
      "sampler_name": "euler",
      "scheduler": "normal",
      "seed": 1,
      "steps": 20
    }
  },
  "4": {
    "class_type": "CheckpointLoaderSimple",
    "inputs": {
      "ckpt_name": "sd_xl_base_1.0.safetensors"
    }
  },
  "5": {
    "class_type": "EmptyLatentImage",
    "inputs": {
      "batch_size": 1,
      "height": 1152,
      "width": 896
    }
  },
  "6": {
    "class_type": "CLIPTextEncode",
    "inputs": {
      "clip": ["4", 1],
      "text": ""
    }
  },
  "7": {
    "class_type": "CLIPTextEncode",
    "inputs": {
      "clip": ["4", 1],
      "text": "blurry, deformed hands, watermark, text"
    }
  },
  "8": {
    "class_type": "VAEDecode",
    "inputs": {
      "samples": ["3", 0],
      "vae": ["4", 2]
    }
  },
  "9": {
    "class_type": "SaveImage",
    "inputs": {
      "filename_prefix": "nisoo_comfy",
      "images": ["8", 0]
    }
  }
}`
}

func defaultComfyUIWorkflowConfig() comfyUIWorkflowConfig {
	return comfyUIWorkflowConfig{
		WorkflowJSON:          defaultComfyUIWorkflowJSON(),
		PromptNodeID:          "6",
		PromptInputName:       "text",
		NegativeNodeID:        "7",
		NegativeInputName:     "text",
		DefaultNegativePrompt: "blurry, deformed hands, watermark, text",
		SeedNodeID:            "3",
		SeedInputName:         "seed",
		WidthNodeID:           "5",
		Width:                 896,
		Height:                1152,
		PollIntervalMS:        800,
		MaxPollSeconds:        120,
	}
}

func normalizeComfyUIWorkflowConfig(cfg comfyUIWorkflowConfig) (comfyUIWorkflowConfig, error) {
	def := defaultComfyUIWorkflowConfig()
	if strings.TrimSpace(cfg.WorkflowJSON) == "" {
		cfg.WorkflowJSON = def.WorkflowJSON
	}
	if len(cfg.WorkflowJSON) > maxComfyUIWorkflowBytes {
		return cfg, coreInvalid("ComfyUI workflow JSON exceeds 512KB limit")
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(cfg.WorkflowJSON), &parsed); err != nil || len(parsed) == 0 {
		return cfg, coreInvalid("ComfyUI workflowJson must be a non-empty valid JSON object")
	}
	if strings.TrimSpace(cfg.PromptNodeID) == "" {
		cfg.PromptNodeID = def.PromptNodeID
	}
	if strings.TrimSpace(cfg.PromptInputName) == "" {
		cfg.PromptInputName = def.PromptInputName
	}
	if strings.TrimSpace(cfg.NegativeInputName) == "" && strings.TrimSpace(cfg.NegativeNodeID) != "" {
		cfg.NegativeInputName = "text"
	}
	if strings.TrimSpace(cfg.SeedInputName) == "" && strings.TrimSpace(cfg.SeedNodeID) != "" {
		cfg.SeedInputName = "seed"
	}
	if cfg.PollIntervalMS < 100 || cfg.PollIntervalMS > 5000 {
		cfg.PollIntervalMS = def.PollIntervalMS
	}
	if cfg.MaxPollSeconds < 10 || cfg.MaxPollSeconds > 600 {
		cfg.MaxPollSeconds = def.MaxPollSeconds
	}
	return cfg, nil
}

func (s *coreConfigStore) loadComfyUIWorkflowConfigs() map[string]comfyUIWorkflowConfig {
	out := map[string]comfyUIWorkflowConfig{}
	if s == nil || s.db == nil {
		return out
	}
	raw, err := s.integrationRaw(comfyUIWorkflowIntegrationKey)
	if err != nil || len(raw) == 0 {
		return out
	}
	_ = json.Unmarshal(raw, &out)
	return out
}

func (s *coreConfigStore) resolveComfyUIWorkflowConfig(connectionID string) comfyUIWorkflowConfig {
	all := s.loadComfyUIWorkflowConfigs()
	if cid := strings.TrimSpace(connectionID); cid != "" {
		if cfg, ok := all[cid]; ok && strings.TrimSpace(cfg.WorkflowJSON) != "" {
			if norm, err := normalizeComfyUIWorkflowConfig(cfg); err == nil {
				return norm
			}
		}
	}
	if cfg, ok := all["default"]; ok && strings.TrimSpace(cfg.WorkflowJSON) != "" {
		if norm, err := normalizeComfyUIWorkflowConfig(cfg); err == nil {
			return norm
		}
	}
	return defaultComfyUIWorkflowConfig()
}

func (s *coreConfigStore) saveComfyUIWorkflowConfig(connectionID string, cfg comfyUIWorkflowConfig) (comfyUIWorkflowConfig, error) {
	if s == nil || s.db == nil {
		return cfg, errors.New("configuration store is unavailable")
	}
	key := strings.TrimSpace(connectionID)
	if key == "" {
		key = "default"
	}
	norm, err := normalizeComfyUIWorkflowConfig(cfg)
	if err != nil {
		return cfg, err
	}
	norm.ConnectionID = key
	norm.UpdatedAt = companionNowISO()
	all := s.loadComfyUIWorkflowConfigs()
	all[key] = norm
	encoded, err := json.Marshal(all)
	if err != nil {
		return norm, err
	}
	_, err = s.db.Exec(`
		INSERT INTO integration_settings (id, config_json, updated_at)
		VALUES (?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			config_json = excluded.config_json,
			updated_at = excluded.updated_at
	`, comfyUIWorkflowIntegrationKey, string(encoded), norm.UpdatedAt)
	return norm, err
}

func randomComfyUISeed() int64 {
	var b [8]byte
	if _, err := rand.Read(b[:]); err == nil {
		v := int64(binary.LittleEndian.Uint64(b[:]) & 0x0000FFFFFFFFFFFF)
		if v > 0 {
			return v
		}
	}
	return time.Now().UnixNano() & 0x0000FFFFFFFFFFFF
}

func buildComfyUIPromptPayload(cfg comfyUIWorkflowConfig, positivePrompt, negativePrompt string, seed int64) ([]byte, error) {
	norm, err := normalizeComfyUIWorkflowConfig(cfg)
	if err != nil {
		return nil, err
	}
	var graph map[string]any
	if err := json.Unmarshal([]byte(norm.WorkflowJSON), &graph); err != nil {
		return nil, fmt.Errorf("invalid ComfyUI workflow JSON: %w", err)
	}
	setNodeInput := func(nodeID, inputName string, val any) bool {
		nodeID = strings.TrimSpace(nodeID)
		inputName = strings.TrimSpace(inputName)
		if nodeID == "" || inputName == "" {
			return false
		}
		nodeRaw, ok := graph[nodeID]
		if !ok {
			return false
		}
		nodeMap, ok := nodeRaw.(map[string]any)
		if !ok {
			return false
		}
		inputs, ok := nodeMap["inputs"].(map[string]any)
		if !ok {
			inputs = map[string]any{}
			nodeMap["inputs"] = inputs
		}
		inputs[inputName] = val
		return true
	}
	if !setNodeInput(norm.PromptNodeID, norm.PromptInputName, strings.TrimSpace(positivePrompt)) {
		return nil, fmt.Errorf("ComfyUI prompt node %q not found in workflow JSON", norm.PromptNodeID)
	}
	neg := strings.TrimSpace(negativePrompt)
	if neg == "" {
		neg = strings.TrimSpace(norm.DefaultNegativePrompt)
	}
	if neg != "" && strings.TrimSpace(norm.NegativeNodeID) != "" {
		setNodeInput(norm.NegativeNodeID, firstNonEmpty(norm.NegativeInputName, "text"), neg)
	}
	if strings.TrimSpace(norm.SeedNodeID) != "" {
		if seed <= 0 {
			seed = randomComfyUISeed()
		}
		setNodeInput(norm.SeedNodeID, firstNonEmpty(norm.SeedInputName, "seed"), seed)
	}
	if strings.TrimSpace(norm.WidthNodeID) != "" {
		if norm.Width >= 256 && norm.Width <= 2048 {
			setNodeInput(norm.WidthNodeID, "width", norm.Width)
		}
		if norm.Height >= 256 && norm.Height <= 2048 {
			setNodeInput(norm.WidthNodeID, "height", norm.Height)
		}
	}
	body := map[string]any{
		"prompt":    graph,
		"client_id": "nisoo-" + randomHexID(6),
	}
	return json.Marshal(body)
}

func (a *AgentRuntime) executeComfyUIImageGeneration(
	ctx context.Context,
	apiBase, apiKey, connectionID, prompt string,
) ([]byte, error) {
	base, err := secureServiceBase(apiBase)
	if err != nil {
		return nil, fmt.Errorf("ComfyUI apiBase rejected: %w", err)
	}
	base = strings.TrimRight(base, "/")
	var cfg comfyUIWorkflowConfig
	if a != nil && a.configStore != nil {
		cfg = a.configStore.resolveComfyUIWorkflowConfig(connectionID)
	} else {
		cfg = defaultComfyUIWorkflowConfig()
	}
	payloadBytes, err := buildComfyUIPromptPayload(cfg, prompt, "", 0)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/prompt", bytes.NewReader(payloadBytes))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if strings.TrimSpace(apiKey) != "" {
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(apiKey))
	}

	var submitResp struct {
		PromptID string `json:"prompt_id"`
		Error    any    `json:"error"`
	}
	if err := a.doProviderRequest(req, &submitResp, 2*1024*1024); err != nil {
		return nil, fmt.Errorf("ComfyUI /prompt failed: %w", err)
	}
	promptID := strings.TrimSpace(submitResp.PromptID)
	if promptID == "" {
		return nil, errors.New("ComfyUI /prompt returned empty prompt_id")
	}

	// Poll /history/{prompt_id} until an output image appears or context expires.
	pollEvery := time.Duration(cfg.PollIntervalMS) * time.Millisecond
	if pollEvery < 50*time.Millisecond {
		pollEvery = 200 * time.Millisecond
	}
	deadline := time.Now().Add(time.Duration(cfg.MaxPollSeconds) * time.Second)
	var outFile, outSubfolder, outType string
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		histReq, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/history/"+url.PathEscape(promptID), nil)
		if err != nil {
			return nil, err
		}
		histReq.Header.Set("Accept", "application/json")
		if strings.TrimSpace(apiKey) != "" {
			histReq.Header.Set("Authorization", "Bearer "+strings.TrimSpace(apiKey))
		}
		var hist map[string]struct {
			Outputs map[string]struct {
				Images []struct {
					Filename  string `json:"filename"`
					Subfolder string `json:"subfolder"`
					Type      string `json:"type"`
				} `json:"images"`
			} `json:"outputs"`
		}
		if err := a.doProviderRequest(histReq, &hist, 4*1024*1024); err == nil {
			if entry, ok := hist[promptID]; ok {
				for _, nodeOut := range entry.Outputs {
					for _, img := range nodeOut.Images {
						if strings.TrimSpace(img.Filename) != "" {
							outFile = strings.TrimSpace(img.Filename)
							outSubfolder = strings.TrimSpace(img.Subfolder)
							outType = firstNonEmpty(strings.TrimSpace(img.Type), "output")
							break
						}
					}
					if outFile != "" {
						break
					}
				}
			}
		}
		if outFile != "" {
			break
		}
		if time.Now().After(deadline) {
			return nil, errors.New("ComfyUI generation timed out waiting for /history output")
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(pollEvery):
		}
	}

	// Fetch generated image bytes from /view.
	q := url.Values{}
	q.Set("filename", outFile)
	if outSubfolder != "" {
		q.Set("subfolder", outSubfolder)
	}
	q.Set("type", outType)
	viewReq, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/view?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(apiKey) != "" {
		viewReq.Header.Set("Authorization", "Bearer "+strings.TrimSpace(apiKey))
	}
	httpClient := a.client
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	resp, err := httpClient.Do(viewReq)
	if err != nil {
		return nil, fmt.Errorf("ComfyUI /view failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("ComfyUI /view returned HTTP %d", resp.StatusCode)
	}
	imgBytes, err := io.ReadAll(io.LimitReader(resp.Body, maxImageBytes+1))
	if err != nil {
		return nil, err
	}
	if len(imgBytes) == 0 || len(imgBytes) > maxImageBytes {
		return nil, errors.New("ComfyUI returned invalid or oversized image")
	}
	if _, mime := imageFormat(imgBytes); mime == "" {
		return nil, errors.New("ComfyUI output is not a valid PNG/JPEG/WebP image")
	}
	return imgBytes, nil
}

// resolvePreferredImageChannel determines whether a prompt should prefer ComfyUI
// or standard API candidates based on the session's director state.
func resolvePreferredImageChannel(st companionDirectorState, prompt string) string {
	switch normalizeImageChannelMode(st.ImageChannel) {
	case imageChannelUnifiedComfyUI:
		return "comfyui"
	case imageChannelByScene:
		haystack := strings.ToLower(strings.TrimSpace(prompt + " " + st.Location + " " + st.CurrentOutfit))
		for kw, ch := range st.SceneChannelMap {
			if strings.TrimSpace(kw) != "" && strings.Contains(haystack, strings.ToLower(strings.TrimSpace(kw))) {
				if strings.EqualFold(strings.TrimSpace(ch), "comfyui") {
					return "comfyui"
				}
				return "api"
			}
		}
		return "api"
	default:
		return "api"
	}
}

func (a *AgentRuntime) handleComfyUIWorkflowsAPI(w http.ResponseWriter, r *http.Request) error {
	if a == nil || a.configStore == nil {
		return coreInvalid("runtime store is unavailable")
	}
	switch r.Method {
	case http.MethodGet:
		all := a.configStore.loadComfyUIWorkflowConfigs()
		mgmtWriteData(w, http.StatusOK, map[string]any{
			"configs":         all,
			"defaultTemplate": defaultComfyUIWorkflowConfig(),
		})
		return nil
	case http.MethodPut, http.MethodPost:
		var input comfyUIWorkflowConfig
		if err := decodeJSONBody(r, &input); err != nil {
			return coreInvalid("invalid ComfyUI workflow config JSON")
		}
		saved, err := a.configStore.saveComfyUIWorkflowConfig(input.ConnectionID, input)
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, saved)
		return nil
	default:
		return mgmtMethodNotAllowed()
	}
}
