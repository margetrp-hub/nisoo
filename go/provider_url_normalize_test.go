package main

import "testing"

func TestNormalizeProviderAPIBase(t *testing.T) {
	tests := []struct {
		name     string
		protocol string
		rawBase  string
		want     string
	}{
		{
			name:     "strips pasted chat completions suffix",
			protocol: "openai_chat_completion",
			rawBase:  "https://api.deepseek.com/v1/chat/completions/",
			want:     "https://api.deepseek.com/v1",
		},
		{
			name:     "strips pasted responses and preserves proxy prefix",
			protocol: "xai_responses",
			rawBase:  "https://relay.example.com/xai/v1/responses",
			want:     "https://relay.example.com/xai/v1",
		},
		{
			name:     "strips pasted images generations",
			protocol: "openai_compatible",
			rawBase:  "https://api.x.ai/v1/images/generations",
			want:     "https://api.x.ai/v1",
		},
		{
			name:     "appends v1 to bare public domain",
			protocol: "openai_chat_completion",
			rawBase:  "https://api.openai.com",
			want:     "https://api.openai.com/v1",
		},
		{
			name:     "appends v1beta to bare gemini domain",
			protocol: "google_gemini",
			rawBase:  "https://generativelanguage.googleapis.com/",
			want:     "https://generativelanguage.googleapis.com/v1beta",
		},
		{
			name:     "strips trailing models from gemini v1beta",
			protocol: "google_gemini",
			rawBase:  "https://generativelanguage.googleapis.com/v1beta/models",
			want:     "https://generativelanguage.googleapis.com/v1beta",
		},
		{
			name:     "preserves loopback empty path for httptest mock servers",
			protocol: "openai_chat_completion",
			rawBase:  "http://127.0.0.1:18080",
			want:     "http://127.0.0.1:18080",
		},
		{
			name:     "preserves custom reverse proxy path without adding v1",
			protocol: "openai_compatible",
			rawBase:  "https://proxy.example.com/grok",
			want:     "https://proxy.example.com/grok",
		},
		{
			name:     "preserves loopback subpaths like /gpt or /slow",
			protocol: "openai_chat_completion",
			rawBase:  "http://127.0.0.1:8080/slow/",
			want:     "http://127.0.0.1:8080/slow",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := normalizeProviderAPIBase(tc.protocol, tc.rawBase); got != tc.want {
				t.Fatalf("normalizeProviderAPIBase(%q, %q) = %q, want %q", tc.protocol, tc.rawBase, got, tc.want)
			}
		})
	}

	if got := normalizeQuickSetupAPIBase("ollama", "openai_chat_completion", "http://127.0.0.1:11434"); got != "http://127.0.0.1:11434/v1" {
		t.Fatalf("normalizeQuickSetupAPIBase ollama = %q, want http://127.0.0.1:11434/v1", got)
	}
	if got := providerEndpointURL("openai_chat_completion", "https://api.openai.com", "/models"); got != "https://api.openai.com/v1/models" {
		t.Fatalf("providerEndpointURL = %q", got)
	}
}
