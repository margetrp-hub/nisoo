package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

var beijingLocation = time.FixedZone("CST", 8*3600)

func beijingNow() time.Time {
	return time.Now().In(beijingLocation)
}

func beijingToday() string {
	return beijingNow().Format("2006-01-02")
}

type unifiedSearchPolicy struct {
	Enabled                 bool              `json:"enabled"`
	APIBase                 string            `json:"apiBase"`
	CredentialRef           string            `json:"credentialRef"`
	SearchConnectionID      string            `json:"searchConnectionId"`
	SearchConnectionIDs     []string          `json:"searchConnectionIds"`
	SearchConnectionModels  map[string]string `json:"searchConnectionModels"`
	SearchSummaryEndpointID string            `json:"searchSummaryEndpointId"`
	SearchModel             string            `json:"searchModel"`
	SearchSummaryMaxChars   int               `json:"searchSummaryMaxChars"`
	SearchMaxSources        *int              `json:"searchMaxSources"`
	SearchIncludeLinks      *bool             `json:"searchIncludeSourceLinks"`
}

type unifiedSearchPolicyOverride struct {
	Enabled                 *bool             `json:"enabled"`
	APIBase                 *string           `json:"apiBase"`
	CredentialRef           *string           `json:"credentialRef"`
	SearchConnectionID      *string           `json:"searchConnectionId"`
	SearchConnectionIDs     []string          `json:"searchConnectionIds"`
	SearchConnectionModels  map[string]string `json:"searchConnectionModels"`
	SearchSummaryEndpointID *string           `json:"searchSummaryEndpointId"`
	SearchModel             *string           `json:"searchModel"`
	SearchSummaryMaxChars   *int              `json:"searchSummaryMaxChars"`
	SearchMaxSources        *int              `json:"searchMaxSources"`
	SearchIncludeLinks      *bool             `json:"searchIncludeSourceLinks"`
}

type unifiedMediaPolicy struct {
	Enabled             bool     `json:"enabled"`
	APIBase             string   `json:"apiBase"`
	CredentialRef       string   `json:"credentialRef"`
	MediaConnectionIDs  []string `json:"mediaConnectionIds"`
	ImageModel          string   `json:"imageModel"`
	ImageEditModel      string   `json:"imageEditModel"`
	VideoModel          string   `json:"videoModel"`
	VideoTimeoutSeconds int      `json:"videoTimeoutSeconds"`
}

type unifiedMediaPolicyOverride struct {
	Enabled             *bool    `json:"enabled"`
	APIBase             *string  `json:"apiBase"`
	CredentialRef       *string  `json:"credentialRef"`
	MediaConnectionIDs  []string `json:"mediaConnectionIds"`
	ImageModel          *string  `json:"imageModel"`
	ImageEditModel      *string  `json:"imageEditModel"`
	VideoModel          *string  `json:"videoModel"`
	VideoTimeoutSeconds *int     `json:"videoTimeoutSeconds"`
}

type voicePolicyOverride struct {
	TTSEnabled                *bool    `json:"ttsEnabled"`
	Enabled                   *bool    `json:"enabled"`
	TTSEngine                 *string  `json:"ttsEngine"`
	Engine                    *string  `json:"engine"`
	TTSModel                  *string  `json:"ttsModel"`
	Model                     *string  `json:"model"`
	TTSAPIBase                *string  `json:"ttsApiBase"`
	APIBase                   *string  `json:"apiBase"`
	TTSCredentialRef          *string  `json:"ttsCredentialRef"`
	CredentialRef             *string  `json:"credentialRef"`
	TTSVoiceID                *string  `json:"ttsVoiceId"`
	VoiceID                   *string  `json:"voiceId"`
	TTSLanguage               *string  `json:"ttsLanguage"`
	Language                  *string  `json:"language"`
	TTSPersonaIDs             []string `json:"ttsPersonaIds"`
	PersonaIDs                []string `json:"personaIds"`
	TTSAlways                 *bool    `json:"ttsAlways"`
	Always                    *bool    `json:"always"`
	TTSTriggerKeywords        []string `json:"ttsTriggerKeywords"`
	TriggerKeywords           []string `json:"triggerKeywords"`
	TTSMaxChars               *int     `json:"ttsMaxChars"`
	MaxChars                  *int     `json:"maxChars"`
	TTSTimeoutSeconds         *int     `json:"ttsTimeoutSeconds"`
	TimeoutSeconds            *int     `json:"timeoutSeconds"`
	TTSGroupCasualEnabled     *bool    `json:"ttsGroupCasualEnabled"`
	TTSGroupCasualProbability *float64 `json:"ttsGroupCasualProbability"`
	TTSGroupCooldownSeconds   *int     `json:"ttsGroupCooldownSeconds"`
}

func (a *AgentRuntime) loadMergedPolicy(
	ctx context.Context,
	legacyID, primaryID string,
	legacyTarget any,
	applyPrimary func(raw json.RawMessage) error,
) error {
	if a == nil || a.configStore == nil {
		return errors.New("integration config store is unavailable")
	}
	legacyErr := a.integrationConfig(ctx, legacyID, legacyTarget)
	rawPrimary, primaryErr := a.configStore.integrationRaw(primaryID)
	if primaryErr == nil && len(rawPrimary) > 0 {
		if err := applyPrimary(rawPrimary); err != nil && legacyErr != nil {
			return err
		}
		return nil
	}
	return legacyErr
}

// loadSearchPolicy merges legacy grok_policy search settings with neutral search_policy overrides.
func (a *AgentRuntime) loadSearchPolicy(ctx context.Context) (unifiedSearchPolicy, error) {
	var policy unifiedSearchPolicy
	err := a.loadMergedPolicy(ctx, "grok_policy", "search_policy", &policy, func(raw json.RawMessage) error {
		var override unifiedSearchPolicyOverride
		if err := json.Unmarshal(raw, &override); err != nil {
			return err
		}
		if override.Enabled != nil {
			policy.Enabled = *override.Enabled
		}
		if override.APIBase != nil && strings.TrimSpace(*override.APIBase) != "" {
			policy.APIBase = strings.TrimSpace(*override.APIBase)
		}
		if override.CredentialRef != nil && strings.TrimSpace(*override.CredentialRef) != "" {
			policy.CredentialRef = strings.TrimSpace(*override.CredentialRef)
		}
		if override.SearchConnectionID != nil {
			policy.SearchConnectionID = strings.TrimSpace(*override.SearchConnectionID)
		}
		if override.SearchConnectionIDs != nil {
			policy.SearchConnectionIDs = override.SearchConnectionIDs
		}
		if len(override.SearchConnectionModels) > 0 {
			if policy.SearchConnectionModels == nil {
				policy.SearchConnectionModels = map[string]string{}
			}
			for k, v := range override.SearchConnectionModels {
				policy.SearchConnectionModels[k] = v
			}
		}
		if override.SearchSummaryEndpointID != nil {
			policy.SearchSummaryEndpointID = strings.TrimSpace(*override.SearchSummaryEndpointID)
		}
		if override.SearchModel != nil && strings.TrimSpace(*override.SearchModel) != "" {
			policy.SearchModel = strings.TrimSpace(*override.SearchModel)
		}
		if override.SearchSummaryMaxChars != nil && *override.SearchSummaryMaxChars > 0 {
			policy.SearchSummaryMaxChars = *override.SearchSummaryMaxChars
		}
		if override.SearchMaxSources != nil {
			policy.SearchMaxSources = override.SearchMaxSources
		}
		if override.SearchIncludeLinks != nil {
			policy.SearchIncludeLinks = override.SearchIncludeLinks
		}
		return nil
	})
	return policy, err
}

// loadMediaPolicy merges legacy grok_policy media fields with neutral media_policy overrides.
func (a *AgentRuntime) loadMediaPolicy(ctx context.Context) (unifiedMediaPolicy, error) {
	var policy unifiedMediaPolicy
	err := a.loadMergedPolicy(ctx, "grok_policy", "media_policy", &policy, func(raw json.RawMessage) error {
		var override unifiedMediaPolicyOverride
		if err := json.Unmarshal(raw, &override); err != nil {
			return err
		}
		if override.Enabled != nil {
			policy.Enabled = *override.Enabled
		}
		if override.APIBase != nil && strings.TrimSpace(*override.APIBase) != "" {
			policy.APIBase = strings.TrimSpace(*override.APIBase)
		}
		if override.CredentialRef != nil && strings.TrimSpace(*override.CredentialRef) != "" {
			policy.CredentialRef = strings.TrimSpace(*override.CredentialRef)
		}
		if override.MediaConnectionIDs != nil {
			policy.MediaConnectionIDs = override.MediaConnectionIDs
		}
		if override.ImageModel != nil && strings.TrimSpace(*override.ImageModel) != "" {
			policy.ImageModel = strings.TrimSpace(*override.ImageModel)
		}
		if override.ImageEditModel != nil && strings.TrimSpace(*override.ImageEditModel) != "" {
			policy.ImageEditModel = strings.TrimSpace(*override.ImageEditModel)
		}
		if override.VideoModel != nil && strings.TrimSpace(*override.VideoModel) != "" {
			policy.VideoModel = strings.TrimSpace(*override.VideoModel)
		}
		if override.VideoTimeoutSeconds != nil && *override.VideoTimeoutSeconds > 0 {
			policy.VideoTimeoutSeconds = *override.VideoTimeoutSeconds
		}
		return nil
	})
	return policy, err
}

// loadVoicePolicy merges legacy grok_policy TTS settings with neutral voice_policy overrides.
func (a *AgentRuntime) loadVoicePolicy(ctx context.Context) (grokTTSPolicy, error) {
	var policy grokTTSPolicy
	err := a.loadMergedPolicy(ctx, "grok_policy", "voice_policy", &policy, func(raw json.RawMessage) error {
		var override voicePolicyOverride
		if err := json.Unmarshal(raw, &override); err != nil {
			return err
		}
		if override.TTSEnabled != nil {
			policy.Enabled = *override.TTSEnabled
		} else if override.Enabled != nil {
			policy.Enabled = *override.Enabled
		}
		if override.TTSEngine != nil {
			policy.Engine = strings.TrimSpace(*override.TTSEngine)
		} else if override.Engine != nil {
			policy.Engine = strings.TrimSpace(*override.Engine)
		}
		if override.TTSModel != nil {
			policy.Model = strings.TrimSpace(*override.TTSModel)
		} else if override.Model != nil {
			policy.Model = strings.TrimSpace(*override.Model)
		}
		if override.TTSAPIBase != nil {
			policy.APIBase = strings.TrimSpace(*override.TTSAPIBase)
		} else if override.APIBase != nil {
			policy.APIBase = strings.TrimSpace(*override.APIBase)
		}
		if override.TTSCredentialRef != nil {
			policy.CredentialRef = strings.TrimSpace(*override.TTSCredentialRef)
		} else if override.CredentialRef != nil {
			policy.CredentialRef = strings.TrimSpace(*override.CredentialRef)
		}
		if override.TTSVoiceID != nil {
			policy.VoiceID = strings.TrimSpace(*override.TTSVoiceID)
		} else if override.VoiceID != nil {
			policy.VoiceID = strings.TrimSpace(*override.VoiceID)
		}
		if override.TTSLanguage != nil {
			policy.Language = strings.TrimSpace(*override.TTSLanguage)
		} else if override.Language != nil {
			policy.Language = strings.TrimSpace(*override.Language)
		}
		if override.TTSPersonaIDs != nil {
			policy.PersonaIDs = override.TTSPersonaIDs
		} else if override.PersonaIDs != nil {
			policy.PersonaIDs = override.PersonaIDs
		}
		if override.TTSAlways != nil {
			policy.Always = *override.TTSAlways
		} else if override.Always != nil {
			policy.Always = *override.Always
		}
		if override.TTSTriggerKeywords != nil {
			policy.TriggerKeywords = override.TTSTriggerKeywords
		} else if override.TriggerKeywords != nil {
			policy.TriggerKeywords = override.TriggerKeywords
		}
		if override.TTSMaxChars != nil && *override.TTSMaxChars > 0 {
			policy.MaxChars = *override.TTSMaxChars
		} else if override.MaxChars != nil && *override.MaxChars > 0 {
			policy.MaxChars = *override.MaxChars
		}
		if override.TTSTimeoutSeconds != nil && *override.TTSTimeoutSeconds > 0 {
			policy.TimeoutSeconds = *override.TTSTimeoutSeconds
		} else if override.TimeoutSeconds != nil && *override.TimeoutSeconds > 0 {
			policy.TimeoutSeconds = *override.TimeoutSeconds
		}
		if override.TTSGroupCasualEnabled != nil {
			policy.GroupCasualEnabled = override.TTSGroupCasualEnabled
		}
		if override.TTSGroupCasualProbability != nil {
			policy.GroupCasualProbability = *override.TTSGroupCasualProbability
		}
		if override.TTSGroupCooldownSeconds != nil {
			policy.GroupCooldownSeconds = *override.TTSGroupCooldownSeconds
		}
		return nil
	})
	return policy, err
}
