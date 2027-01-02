package main

import (
	"context"
	"errors"
	"net/http"
	"strings"
)

const providerProtocolMuseMedia = "muse_media"

func isMuseProtocol(protocol string) bool {
	return strings.EqualFold(strings.TrimSpace(protocol), providerProtocolMuseMedia)
}

func isMuseProvider(provider string) bool {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "muse", "muse2api", "museai", "museaigen", "meta-muse", "meta_muse":
		return true
	default:
		return false
	}
}

func isMuseModel(model string) bool {
	lower := strings.ToLower(strings.TrimSpace(model))
	if lower == "" {
		return false
	}
	return lower == "muse" ||
		strings.HasPrefix(lower, "muse-") ||
		strings.HasPrefix(lower, "muse_") ||
		strings.HasPrefix(lower, "muse/") ||
		strings.HasPrefix(lower, "meta/muse") ||
		strings.Contains(lower, "/muse-video") ||
		strings.Contains(lower, "/muse-image")
}

func isMuseVideoModel(model string) bool {
	lower := strings.ToLower(strings.TrimSpace(model))
	return isMuseModel(lower) && (strings.Contains(lower, "video") || lower == "muse")
}

func isGrokVideoModel(model string) bool {
	lower := strings.ToLower(strings.TrimSpace(model))
	return lower == "" || strings.Contains(lower, "grok")
}

func isMuseMediaTarget(provider, protocol, model string) bool {
	return isMuseProtocol(protocol) || isMuseProvider(provider) || isMuseModel(model)
}

func videoPromptByteLimitForModel(model string) int {
	if isMuseModel(model) {
		return maxMuseVideoPromptBytes
	}
	return maxVideoPromptBytes
}

func imagePromptByteLimitForModel(model string) int {
	if isMuseModel(model) {
		return maxMuseImagePromptBytes
	}
	return maxImagePromptBytes
}

func videoMaxDurationForModel(model string) int {
	if isMuseVideoModel(model) {
		return 30
	}
	return 10
}

func fitVideoProviderPromptForModel(prompt, model string) string {
	limit := videoPromptByteLimitForModel(model)
	if limit <= maxVideoPromptBytes {
		return fitVideoProviderPrompt(prompt)
	}
	return fitPromptToByteBudget(prompt, limit)
}

func fitImageProviderPromptForModel(prompt, model string) string {
	limit := imagePromptByteLimitForModel(model)
	if limit <= maxImagePromptBytes {
		return fitImageProviderPrompt(prompt)
	}
	return fitPromptToByteBudget(prompt, limit)
}

func buildMuseReferenceImages(reference string, ensembleRefs []string) []map[string]string {
	refs := make([]map[string]string, 0, max(1, len(ensembleRefs)))
	if len(ensembleRefs) >= 2 {
		for _, item := range ensembleRefs {
			if trimmed := strings.TrimSpace(item); trimmed != "" {
				refs = append(refs, map[string]string{"url": trimmed})
			}
		}
	}
	if len(refs) == 0 {
		if trimmed := strings.TrimSpace(reference); trimmed != "" {
			refs = append(refs, map[string]string{"url": trimmed})
		}
	}
	return refs
}

func museVideoCreateEndpoints(base string, isMuse bool) []string {
	if isMuse {
		return []string{base + "/videos", base + "/videos/generations"}
	}
	return []string{base + "/videos/generations"}
}

func isVideoRouteNotSupported(err error) bool {
	var statusErr *videoHTTPError
	if !errors.As(err, &statusErr) {
		return false
	}
	return statusErr.StatusCode == http.StatusNotFound || statusErr.StatusCode == http.StatusMethodNotAllowed
}

func isProviderRouteNotSupported(err error) bool {
	var statusErr *providerHTTPError
	if !errors.As(err, &statusErr) {
		return false
	}
	return statusErr.StatusCode == http.StatusNotFound || statusErr.StatusCode == http.StatusMethodNotAllowed
}

func (a *AgentRuntime) primaryVideoPromptBudget(ctx context.Context) int {
	if a == nil {
		return maxVideoPromptBytes
	}
	policy, err := a.loadMediaPolicy(ctx)
	if err != nil {
		return maxVideoPromptBytes
	}
	if candidates, cErr := a.mediaProviderCandidates(ctx, policy.MediaConnectionIDs, "video_generation"); cErr == nil && len(candidates) > 0 {
		best := maxVideoPromptBytes
		for _, cand := range candidates {
			if isMuseMediaTarget(cand.Connection.Provider, cand.Connection.Protocol, cand.Model) {
				if maxMuseVideoPromptBytes > best {
					best = maxMuseVideoPromptBytes
				}
			}
		}
		return best
	}
	return videoPromptByteLimitForModel(policy.VideoModel)
}

func (a *AgentRuntime) primaryImagePromptBudget(ctx context.Context, grok bool) int {
	if a == nil {
		return maxImagePromptBytes
	}
	if grok {
		policy, err := a.loadMediaPolicy(ctx)
		if err != nil {
			return maxImagePromptBytes
		}
		if candidates, cErr := a.mediaProviderCandidates(ctx, policy.MediaConnectionIDs, "image_generation"); cErr == nil && len(candidates) > 0 {
			best := maxImagePromptBytes
			for _, cand := range candidates {
				if isMuseMediaTarget(cand.Connection.Provider, cand.Connection.Protocol, cand.Model) {
					if maxMuseImagePromptBytes > best {
						best = maxMuseImagePromptBytes
					}
				}
			}
			return best
		}
		return imagePromptByteLimitForModel(firstNonEmpty(policy.ImageEditModel, policy.ImageModel))
	}
	return maxImagePromptBytes
}
