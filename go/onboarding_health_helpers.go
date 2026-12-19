package main

import (
	"os"
	"strings"
)

// hasBootstrapModelCredentials reports whether any model provider credential
// environment variable is explicitly set during initial database creation.
// Clean desktop/container first runs with zero keys stay free of placeholder
// endpoints so users never see false "8 upstream errors" before setup.
func hasBootstrapModelCredentials() bool {
	for _, key := range []string{
		"ERDAI_MODEL_API_KEY",
		"ERDAI_GROK_API_KEY",
		"ERDAI_IMAGE_API_KEY",
		"ERDAI_OPENAI_API_KEY",
		"ERDAI_DEEPSEEK_API_KEY",
		"ERDAI_GEMINI_API_KEY",
	} {
		if strings.TrimSpace(os.Getenv(key)) != "" {
			return true
		}
	}
	return false
}

func isLocalNoAuthAPIBase(apiBase string) bool {
	lower := strings.ToLower(strings.TrimSpace(apiBase))
	if lower == "" {
		return false
	}
	return strings.HasPrefix(lower, "http://127.0.0.1") ||
		strings.HasPrefix(lower, "http://localhost") ||
		strings.HasPrefix(lower, "http://[::1]") ||
		strings.HasPrefix(lower, "http://erdai-") ||
		strings.HasPrefix(lower, "http://nisoo-")
}

// endpointCredentialReady reports whether a model endpoint has a usable
// credential (or targets a local keyless runtime like Ollama/sidecar).
func (a *AgentRuntime) endpointCredentialReady(execKind, adapterRef, apiBase, credRef string) bool {
	trimmedRef := strings.TrimSpace(credRef)
	if trimmedRef != "" {
		if a != nil && strings.TrimSpace(a.resolveCredential(trimmedRef, "")) != "" {
			return true
		}
		if strings.TrimSpace(os.Getenv(trimmedRef)) != "" {
			return true
		}
		return false
	}
	if isLocalNoAuthAPIBase(apiBase) {
		return true
	}
	if a == nil {
		return false
	}
	adapter := strings.ToLower(strings.TrimSpace(adapterRef))
	switch {
	case strings.Contains(adapter, "grok"):
		return strings.TrimSpace(a.grokAPIKey) != ""
	case strings.Contains(adapter, "image"):
		return strings.TrimSpace(a.imageAPIKey) != "" || strings.TrimSpace(a.modelAPIKey) != ""
	default:
		if strings.EqualFold(strings.TrimSpace(execKind), "llm") || execKind == "" {
			return strings.TrimSpace(a.modelAPIKey) != ""
		}
		return strings.TrimSpace(a.modelAPIKey) != "" || strings.TrimSpace(a.grokAPIKey) != ""
	}
}

// hasConfiguredChatModelEndpoint returns true when at least one enabled chat
// model endpoint has a ready credential or points at a local keyless server
// (such as Ollama), so quick-setup onboarding completes accurately.
func (a *AgentRuntime) hasConfiguredChatModelEndpoint() bool {
	if a == nil || a.configStore == nil || a.configStore.db == nil {
		return false
	}
	rows, err := a.configStore.db.Query(`
		SELECT e.execution_kind, e.adapter_ref,
		       COALESCE(c.api_base, pc.api_base, ''),
		       COALESCE(c.credential_ref, pc.credential_ref, '')
		FROM model_endpoints e
		LEFT JOIN model_endpoint_connections mec ON mec.endpoint_id = e.id
		LEFT JOIN provider_connections c ON c.id = mec.connection_id AND c.enabled = 1
		LEFT JOIN provider_connections pc ON pc.provider = e.provider AND pc.enabled = 1
		WHERE e.enabled = 1 AND e.capabilities_json LIKE '%chat%'
	`)
	if err != nil {
		return false
	}
	defer rows.Close()
	for rows.Next() {
		var execKind, adapterRef, apiBase, credRef string
		if err := rows.Scan(&execKind, &adapterRef, &apiBase, &credRef); err == nil {
			if a.endpointCredentialReady(execKind, adapterRef, apiBase, credRef) {
				return true
			}
		}
	}
	return false
}
