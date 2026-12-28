package main

import (
	"context"
	"strings"
)

type usedMemorySummary struct {
	ID             string `json:"id"`
	Summary        string `json:"summary"`
	Kind           string `json:"kind"`
	PersonaID      string `json:"personaId"`
	ScopeKind      string `json:"scopeKind"`
	ScopeReference string `json:"scopeReference"`
	UpdatedAt      string `json:"updatedAt"`
}

// collectUsedMemorySummaries re-runs the user-memory recall for display
// ("她引用了这条记忆"). userMemoryRef must be the same reference the chat
// path writes/recalls under (runtimeScope.userMemoryRef, e.g. "mobile-owner"
// for web chat); a mismatched ref silently returns nothing.
func (a *AgentRuntime) collectUsedMemorySummaries(ctx context.Context, personaID, userMemoryRef, query string, limit int) []usedMemorySummary {
	out := []usedMemorySummary{}
	if a == nil || a.memory == nil || strings.TrimSpace(personaID) == "" || strings.TrimSpace(userMemoryRef) == "" || strings.TrimSpace(query) == "" {
		return out
	}
	if limit <= 0 || limit > 8 {
		limit = 5
	}
	scope := personaMemoryScope(strings.TrimSpace(personaID), "user", strings.TrimSpace(userMemoryRef))
	recalled, err := a.memory.SearchMemories(ctx, scope, query, limit)
	if err != nil {
		return out
	}
	for _, m := range recalled {
		out = append(out, usedMemorySummary{
			ID:             m.ID,
			Summary:        truncateRunes(strings.TrimSpace(m.UntrustedContent), 140),
			Kind:           m.Kind,
			PersonaID:      m.PersonaID,
			ScopeKind:      m.ScopeKind,
			ScopeReference: m.ScopeReference,
			UpdatedAt:      formatStoreTime(m.UpdatedAt),
		})
	}
	return out
}
