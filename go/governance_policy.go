package main

import (
	"context"
	"path/filepath"
	"runtime"
	"strings"

	"nisoo-core/internal/workbench"
)

// partnerGovernancePolicy is the single server-side enforcement structure for
// memory isolation and execution permissions across chat/tools, native-turn
// harnesses (Codex / DSH / ACP), and dispatch_work / bot2api (TECH-DEBT E6).
type partnerGovernancePolicy struct {
	PersonaID            string
	AgentID              string
	ProjectID            string
	ProjectRootDir       string
	MemoryScope          string // canonical: all | project | isolated
	PermissionLevel      string // canonical: readonly | approve | project_write | revoked
	ProjectAccessMode    string // canonical: "" | readonly | candidate_write | revoked
	HasExplicitGrant     bool
	Revoked              bool
	AllowGlobalMemory    bool
	AllowProjectMemory   bool
	AllowKnowledgeSearch bool
	ProjectKnowledgeOnly bool
	AllowWorkspaceWrite  bool
	RequiresApproval     bool
}

// normalizeGovernanceMemoryScope unifies legacy/external memory scope aliases
// into the single canonical vocabulary: all | project | isolated.
func normalizeGovernanceMemoryScope(raw, fallback string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "all", "full", "global":
		return "all"
	case "project", "project_only", "only_project":
		return "project"
	case "isolated", "none":
		return "isolated"
	default:
		if fallback != "" {
			return fallback
		}
		return "all"
	}
}

// normalizeGovernancePermissionLevel unifies the three legacy permission vocabularies:
//   - personas.permission_level:        readonly | approve | project_write
//   - adapter_manifests.permissionLevel: read_only | confirm_write | local_scoped
//   - project_client_grants.access_mode: readonly | candidate_write | revoked
func normalizeGovernancePermissionLevel(raw, fallback string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "revoked":
		return "revoked"
	case "readonly", "read_only":
		return "readonly"
	case "approve", "confirm_write":
		return "approve"
	case "project_write", "local_scoped", "candidate_write":
		return "project_write"
	default:
		if fallback != "" {
			return fallback
		}
		return "approve"
	}
}

func governancePermissionRank(level string) int {
	switch normalizeGovernancePermissionLevel(level, "approve") {
	case "revoked":
		return 0
	case "readonly":
		return 1
	case "approve":
		return 2
	case "project_write":
		return 3
	default:
		return 2
	}
}

// intersectGovernancePermission returns the more restrictive of two canonical levels.
func intersectGovernancePermission(a, b string) string {
	na := normalizeGovernancePermissionLevel(a, "approve")
	nb := normalizeGovernancePermissionLevel(b, "approve")
	if governancePermissionRank(na) <= governancePermissionRank(nb) {
		return na
	}
	return nb
}

// resolvePartnerGovernancePolicy computes the effective server-side governance
// policy by intersecting persona settings, adapter manifest limits, and
// project_client_grants. Fails closed on DB errors or revoked grants.
func (a *AgentRuntime) resolvePartnerGovernancePolicy(
	ctx context.Context,
	sessionID, personaID, agentID, projectID string,
) (partnerGovernancePolicy, error) {
	pid := strings.TrimSpace(personaID)
	aid := strings.ToLower(strings.TrimSpace(agentID))
	projID := strings.TrimSpace(projectID)

	// Inherit personaId / projectId from session metadata when caller omitted them.
	if sid := strings.TrimSpace(sessionID); sid != "" && a != nil && a.configStore != nil {
		if meta, err := a.configStore.getCompanionSessionMeta(sid); err == nil {
			if pid == "" {
				pid = strings.TrimSpace(meta.PersonaID)
			}
			if projID == "" {
				projID = strings.TrimSpace(meta.ProjectID)
			}
		}
	}

	policy := partnerGovernancePolicy{
		PersonaID:       pid,
		AgentID:         aid,
		ProjectID:       projID,
		MemoryScope:     "all",
		PermissionLevel: "approve",
	}

	// 1. Persona governance settings (canonical memory_scope + permission_level).
	if pid != "" && a != nil && a.configStore != nil {
		if p, found, err := a.configStore.persona("default", pid); err == nil && found {
			policy.MemoryScope = normalizeGovernanceMemoryScope(p.MemoryScope, "all")
			policy.PermissionLevel = normalizeGovernancePermissionLevel(p.PermissionLevel, "approve")
		}
	} else if aid != "" && a != nil && a.configStore != nil {
		// Look up matching agent persona if any (e.g. preferred_engine == agentID).
		if page, err := a.configStore.listPersonas("default", 200, 0); err == nil {
			for _, p := range page.Items {
				if strings.EqualFold(strings.TrimSpace(p.PreferredEngine), aid) || strings.EqualFold(strings.TrimSpace(p.ID), aid) {
					policy.PersonaID = p.ID
					policy.MemoryScope = normalizeGovernanceMemoryScope(p.MemoryScope, "all")
					policy.PermissionLevel = normalizeGovernancePermissionLevel(p.PermissionLevel, "approve")
					break
				}
			}
		}
	}

	// 2. Adapter manifest upper bound (e.g. read_only manifest cannot be escalated).
	if aid != "" && a != nil {
		if manifest, ok := a.lookupAdapterManifest(ctx, aid); ok && strings.TrimSpace(manifest.PermissionLevel) != "" {
			manifestPerm := normalizeGovernancePermissionLevel(manifest.PermissionLevel, "approve")
			policy.PermissionLevel = intersectGovernancePermission(policy.PermissionLevel, manifestPerm)
		}
	}

	// 3. Workspace project grant & root directory resolution.
	if projID != "" && a != nil {
		if aid != "" {
			grants, gErr := a.listProjectGrants(ctx, projID)
			if gErr != nil {
				return policy, gErr
			}
			for _, g := range grants {
				if strings.EqualFold(strings.TrimSpace(g.ClientID), aid) {
					mode := strings.ToLower(strings.TrimSpace(g.AccessMode))
					policy.ProjectAccessMode = mode
					switch mode {
					case "revoked":
						policy.Revoked = true
					case "candidate_write":
						policy.HasExplicitGrant = true
					case "readonly":
						policy.HasExplicitGrant = true
					}
				}
			}
		}
		if proj, ok, pErr := a.getWorkspaceProject(ctx, projID); pErr != nil {
			return policy, pErr
		} else if ok {
			if rootPath := strings.TrimSpace(proj.RootPath); rootPath != "" {
				if validRoot, vErr := workbench.ValidateExternalWorkspaceDir(rootPath); vErr == nil {
					policy.ProjectRootDir = validRoot
				}
			}
		}
	}

	if policy.Revoked || policy.PermissionLevel == "revoked" {
		policy.Revoked = true
		policy.PermissionLevel = "revoked"
		policy.AllowGlobalMemory = false
		policy.AllowProjectMemory = false
		policy.AllowKnowledgeSearch = false
		policy.ProjectKnowledgeOnly = false
		policy.AllowWorkspaceWrite = false
		policy.RequiresApproval = true
		return policy, nil
	}

	// 4. Derive effective memory & knowledge retrieval permissions.
	switch policy.MemoryScope {
	case "isolated":
		policy.AllowGlobalMemory = false
		policy.AllowProjectMemory = false
		policy.AllowKnowledgeSearch = false
		policy.ProjectKnowledgeOnly = false
	case "project":
		policy.AllowGlobalMemory = false
		policy.AllowProjectMemory = projID != ""
		policy.AllowKnowledgeSearch = projID != ""
		policy.ProjectKnowledgeOnly = true
	default: // "all"
		policy.AllowGlobalMemory = true
		policy.AllowProjectMemory = projID != ""
		policy.AllowKnowledgeSearch = true
		policy.ProjectKnowledgeOnly = false
	}

	// External CLI/ACP harness requires explicit project grant to read project rules/assets.
	if aid != "" && projID != "" && !policy.HasExplicitGrant {
		policy.AllowProjectMemory = false
	}

	// 5. Derive workspace write capability and approval requirement.
	if aid != "" {
		// External harness write requires explicit candidate_write grant AND non-readonly policy.
		policy.AllowWorkspaceWrite = policy.ProjectAccessMode == "candidate_write" &&
			policy.PermissionLevel != "readonly"
	} else {
		policy.AllowWorkspaceWrite = policy.PermissionLevel == "project_write" && policy.ProjectRootDir != ""
	}
	policy.RequiresApproval = policy.PermissionLevel == "approve"
	return policy, nil
}

// filterKnowledgeNamespacesForPolicy enforces memoryScope ("all" | "project" | "isolated")
// on RAG knowledge retrieval so "project" never leaks global namespaces and "isolated"
// returns empty.
func filterKnowledgeNamespacesForPolicy(namespaces []string, gov partnerGovernancePolicy) []string {
	if !gov.AllowKnowledgeSearch || len(namespaces) == 0 {
		return nil
	}
	if !gov.ProjectKnowledgeOnly {
		return namespaces
	}
	pid := strings.TrimSpace(gov.ProjectID)
	if pid == "" {
		return nil
	}
	filtered := make([]string, 0, len(namespaces))
	wantPrefix := "project:" + strings.ToLower(pid)
	wantExact := strings.ToLower(pid)
	for _, ns := range namespaces {
		n := strings.ToLower(strings.TrimSpace(ns))
		if n == wantExact || n == wantPrefix || strings.HasPrefix(n, wantPrefix+":") {
			filtered = append(filtered, ns)
		}
	}
	return filtered
}

// isPathWithinProjectRoot checks that targetPath lies strictly within projectRoot
// (preventing directory traversal outside a project_write partner's assigned project).
func isPathWithinProjectRoot(targetPath, projectRoot string) bool {
	t := strings.TrimSpace(targetPath)
	r := strings.TrimSpace(projectRoot)
	if t == "" || r == "" {
		return false
	}
	absTarget, err1 := filepath.Abs(t)
	absRoot, err2 := filepath.Abs(r)
	if err1 != nil || err2 != nil {
		return false
	}
	absTarget = filepath.Clean(absTarget)
	absRoot = filepath.Clean(absRoot)
	if runtime.GOOS == "windows" {
		if !strings.EqualFold(filepath.VolumeName(absTarget), filepath.VolumeName(absRoot)) {
			return false
		}
		absTarget = strings.ToLower(absTarget)
		absRoot = strings.ToLower(absRoot)
	}
	rel, err := filepath.Rel(absRoot, absTarget)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
