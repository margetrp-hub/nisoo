package main

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
)

func (a *AgentRuntime) handleNativeManagement(w http.ResponseWriter, r *http.Request, path string) bool {
	if a.configStore == nil || !isNativeManagementPath(path) {
		return false
	}
	sensitiveRead := r.Method == http.MethodGet && (strings.HasPrefix(path, "/api/v1/points/") ||
		path == "/api/v1/tasks" || strings.HasPrefix(path, "/api/v1/tasks/") ||
		path == "/api/v1/jobs" || strings.HasPrefix(path, "/api/v1/jobs/") ||
		path == "/api/v1/durable-tasks" || strings.HasPrefix(path, "/api/v1/durable-tasks/") ||
		path == "/api/v1/chat/sessions" || strings.HasPrefix(path, "/api/v1/chat/sessions/") ||
		path == "/api/v1/memories" || strings.HasPrefix(path, "/api/v1/memories/") ||
		strings.HasPrefix(path, "/api/v1/relationship/memories") ||
		strings.HasPrefix(path, "/api/v1/relationship/core-blocks") ||
		strings.HasPrefix(path, "/api/v1/relationship/reflections") ||
		strings.HasPrefix(path, "/api/v1/group-slang") ||
		strings.HasPrefix(path, "/api/v1/workbench/") ||
		strings.HasPrefix(path, "/api/v1/companion/theater/") ||
		strings.HasPrefix(path, "/api/v1/companion/avatar-") ||
		path == "/api/v1/companion/puppet-prompts" ||
		path == "/api/v1/companion/state" || path == "/api/v1/companion/voice-mode" || path == "/api/v1/companion/activity" || path == "/api/v1/companion/partners" || strings.HasPrefix(path, "/api/v1/companion/partners/") || path == "/api/v1/companion/persona-archetypes" || path == "/api/v1/companion/persona-card-v4" || strings.HasPrefix(path, "/api/v1/companion/persona-feedback") || strings.HasPrefix(path, "/api/v1/companion/persona-workshop/") || strings.HasPrefix(path, "/api/v1/companion/media/") ||
		path == "/api/v1/companion/reminders" || strings.HasPrefix(path, "/api/v1/companion/reminders/") ||
		path == "/api/v1/companion/vault" || strings.HasPrefix(path, "/api/v1/companion/vault/") ||
		path == "/api/v1/companion/director-state" || path == "/api/v1/companion/visual/redraw" ||
		path == "/api/v1/companion/comfyui-workflows" ||
		path == "/api/v1/companion/lookbook" || strings.HasPrefix(path, "/api/v1/companion/lookbook/") ||
		path == "/api/v1/companion/events" || strings.HasPrefix(path, "/api/v1/companion/events/") ||
		path == proactiveBriefingPath || path == proactivePatrolPath ||
		path == "/api/v1/preset-photos" || strings.HasPrefix(path, "/api/v1/preset-photos/") ||
		path == "/api/v1/preset-videos" || strings.HasPrefix(path, "/api/v1/preset-videos/") ||
		path == "/api/v1/preset-songs" || strings.HasPrefix(path, "/api/v1/preset-songs/") ||
		path == "/api/v1/workspace/markdown" ||
		path == "/api/v1/flywheel/training-export" ||
		strings.HasPrefix(path, "/api/v1/pro-sync/") ||
		strings.HasPrefix(path, "/api/v1/nisoo-pack/") ||
		path == transcriptionRoutePath || path == synthesisRoutePath || path == memoryRoutePath || path == effectiveSlotsPath || path == usageBudgetPath || path == subscriptionsUsagePath || path == nativeAssistantsPath || path == systemCapabilitiesPath || path == executionReceiptsPath || strings.HasPrefix(path, executionReceiptItemPrefix) || path == codexTracesLatestPath || path == tokenPoolPath || path == assetsContinuityPath || path == assetsWikiMountsPath || path == companionPrimaryPath || path == toolboxGuardrailsPath || path == toolboxHistoryAuditPath || path == toolboxPresetsPath || path == adapterManifestsPath || path == workspaceProjectsPath || strings.HasPrefix(path, workspaceProjectsPath+"/") || path == "/api/v1/system/local-engines" || path == "/api/v1/system/nisoo-models/probe" || path == onboardingDiscoverPath || strings.HasPrefix(path, "/api/v1/mobile-relay/") ||
		path == "/api/v1/mcp/registry/search" ||
		strings.HasPrefix(path, "/api/v1/bot2api/") ||
		strings.HasPrefix(path, "/api/v1/brain-sync/") ||
		strings.HasPrefix(path, "/api/v1/brain-vault/") ||
		path == "/api/v1/observability/visual-history" ||
		path == partnersPath || path == partnersLedgerPath ||
		path == workspaceGoalsPath || strings.HasPrefix(path, workspaceGoalsPrefix) ||
		path == companionSideChatsPath || strings.HasPrefix(path, companionSideChatsPrefix) ||
		path == companionUIPreferencesPath ||
		path == notificationsPath || path == notificationsReadPath ||
		path == systemBackupsPath || strings.HasPrefix(path, systemBackupsPrefix) ||
		path == onboardingStatusPath || path == privacyStatusPath)
	if sensitiveRead && !tokenMatches(requestAdminToken(r), a.adminToken) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{
			"error": map[string]string{"code": "unauthorized", "message": "administrator service token required"},
		})
		return true
	}
	if isUnsafeMethod(r.Method) {
		adminOK := tokenMatches(requestAdminToken(r), a.adminToken)
		runtimeMutation := r.Method == http.MethodPost && path == "/api/v1/runtime/knowledge-candidates" ||
			r.Method == http.MethodPut && strings.HasPrefix(path, "/api/v1/model-health/")
		if !adminOK && (!runtimeMutation || !a.authorized(r)) {
			message := "administrator service token required"
			if runtimeMutation {
				message = "runtime service token required"
			}
			writeJSON(w, http.StatusUnauthorized, map[string]any{
				"error": map[string]string{"code": "unauthorized", "message": message},
			})
			return true
		}
	}

	err := a.configStore.dispatchNativeManagement(a, w, r, path)
	if err != nil {
		writeCoreAPIError(w, err)
	} else if isUnsafeMethod(r.Method) && !strings.HasPrefix(path, "/api/v1/brain-sync/") {
		a.NotifyBrainMutated()
	}
	return true
}

func isNativeManagementPath(path string) bool {
	for _, exact := range []string{
		"/api/v1/overview", "/api/v1/observability", "/api/v1/audit",
		"/api/v1/observability/visual-history", "/api/v1/observability/trends",
		"/api/v1/installation/status", "/api/v1/update/check", "/api/v1/update/status", "/api/v1/update/request",
		"/api/v1/credentials",
		"/api/v1/system/service-tokens",
		systemBackupsPath, systemBackupsRestorePath,
		workspaceGoalsPath,
		notificationsPath, notificationsReadPath,
		companionSideChatsPath, companionUIPreferencesPath, companionPartialMessagePath,
		"/api/v1/system/local-engines", "/api/v1/system/nisoo-models/probe", onboardingDiscoverPath, nativeAssistantsPath, systemCapabilitiesPath,
		memoryRoutePath, effectiveSlotsPath, usageBudgetPath, subscriptionsUsagePath,
		tokenPoolPath, tokenPoolOrderPath, tokenPoolSlotsPath, tokenPoolCleanupDisabledPath,
		executionReceiptsPath, codexTracesLatestPath, approvalsDecidePath, decisionsAskPath, decisionsAnswerPath,
		assetsContinuityPath, assetsWikiMountsPath, assetsOrganizePath, assetsImportHistoryPath, projectsKickstartPath, companionPrimaryPath,
		toolboxGuardrailsPath, toolboxHistoryAuditPath, toolboxDistillRulesPath, toolboxAdoptRulePath, toolboxPresetsPath,
		nativeIntentsPath, nativeIntentsReconcilePath,
		swarmDelegationsPath, swarmBudgetExtendPath, workItemsPath, sixClockObservabilityPath,
		partnersPath, partnersDispatchPath, partnersBatchPath, partnersDecidePath, partnersLedgerPath,
		memoryImportPath, onboardingStatusPath, onboardingChoosePath, privacyStatusPath,
		adapterManifestsPath, adapterManifestsValidatePath, chatNativeTurnPath,
		workspaceProjectsPath,
		"/api/v1/config/layers",
		"/api/v1/pro-sync/status", "/api/v1/pro-sync/export", "/api/v1/pro-sync/validate", "/api/v1/pro-sync/import",
		"/api/v1/nisoo-pack/history", "/api/v1/nisoo-pack/export", "/api/v1/nisoo-pack/validate", "/api/v1/nisoo-pack/import", "/api/v1/nisoo-pack/rollback",
		"/api/v1/flywheel/training-export",
		"/api/v1/integrations", "/api/v1/model-endpoints", "/api/v1/model-health",
		"/api/v1/agent-policy-templates", "/api/v1/agent-instances", "/api/v1/agent-instance-routes", "/api/v1/agent-instance-capabilities",
		"/api/v1/provider-connections", "/api/v1/runs", "/api/v1/usage/stats",
		"/api/v1/provider-drivers",
		"/api/v1/routing/control", "/api/v1/routing/lanes", "/api/v1/routing/simulate",
		"/api/v1/tools", "/api/v1/skills", "/api/v1/skills/import",
		"/api/v1/platforms", "/api/v1/platforms/catalog", "/api/v1/platforms/runtime-status",
		"/api/v1/capabilities", "/api/v1/knowledge/bases", "/api/v1/knowledge/documents",
		"/api/v1/memories", "/api/v1/relationships", "/api/v1/memory/dream",
		"/api/v1/workspace/markdown", "/api/v1/workspace/markdown/sync",
		"/api/v1/runtime/style-presets", "/api/v1/runtime/style-presets/apply",
		"/api/v1/reply-styles/custom", "/api/v1/reply-styles/extract",
		"/api/v1/chat/sessions", "/api/v1/chat/sessions/search",
		"/api/v1/relationship/memories", "/api/v1/relationship/memories/graph",
		"/api/v1/relationship/core-blocks", "/api/v1/relationship/reflections", "/api/v1/relationship/reflections/run",
		"/api/v1/reader/extract",
		transcriptionRoutePath, synthesisRoutePath, "/api/v1/voice/tts", "/api/v1/voice/stt", "/api/v1/voice/voices",
		"/api/v1/stickers", "/api/v1/preset-videos", "/api/v1/preset-photos", "/api/v1/preset-songs", "/api/v1/group-slang",
		"/api/v1/companion/state", "/api/v1/companion/voice-mode", "/api/v1/companion/activity", "/api/v1/companion/partners", "/api/v1/companion/partners/policy", "/api/v1/companion/partners/invite", "/api/v1/companion/partners/bring-in", "/api/v1/companion/partners/connect-bot", "/api/v1/companion/persona-archetypes", "/api/v1/companion/persona-archetypes/install", "/api/v1/companion/persona-card-v4", "/api/v1/companion/persona-feedback", "/api/v1/companion/persona-feedback/export", "/api/v1/companion/persona-workshop/catalog", "/api/v1/companion/persona-workshop/preview", "/api/v1/companion/persona-workshop/create", "/api/v1/companion/export", "/api/v1/companion/import",
		"/api/v1/companion/avatar-pack",
		"/api/v1/companion/expressions", "/api/v1/companion/expressions/generate", "/api/v1/companion/expressions/upload",
		"/api/v1/companion/puppet-prompts",
		"/api/v1/companion/events", "/api/v1/companion/events/publish",
		"/api/v1/companion/reminders",
		"/api/v1/companion/theater/policy", "/api/v1/companion/theater/trigger",
		"/api/v1/companion/proactive/care", proactiveBriefingPath, proactivePatrolPath,
		"/api/v1/companion/homestead", "/api/v1/companion/homestead/checkin", "/api/v1/companion/homestead/interact", "/api/v1/companion/homestead/room", "/api/v1/companion/homestead/placements",
		"/api/v1/companion/workshop/character", "/api/v1/companion/workshop/items", "/api/v1/companion/workshop/claim", "/api/v1/companion/workshop/publish",
		"/api/v1/companion/vault", "/api/v1/companion/weather",
		"/api/v1/companion/director-state", "/api/v1/companion/visual/redraw",
		"/api/v1/companion/comfyui-workflows", "/api/v1/companion/lookbook",
		"/api/v1/mobile/chat", "/api/v1/mobile/chat/stream",
		mobileRelayStatusPath, mobileRelayEnablePath, mobileRelayDisablePath, mobileRelayRegeneratePath,
		"/api/v1/quick-setup", "/api/v1/quick-setup/test",
		"/api/v1/knowledge/search-preview", "/api/v1/runtime/directives",
		"/api/v1/runtime/knowledge-candidates",
		"/api/v1/mcp/servers", "/api/v1/mcp/presets", "/api/v1/mcp/presets/install", "/api/v1/mcp/registry/search",
		"/api/v1/tasks",
		"/api/v1/jobs",
		"/api/v1/durable-tasks",
		"/api/v1/maintenance/media-gc",
	} {
		if path == exact {
			return true
		}
	}
	for _, prefix := range []string{
		"/api/v1/points/",
		"/api/v1/integrations/", "/api/v1/model-endpoints/", "/api/v1/model-health/",
		"/api/v1/credentials/",
		"/api/v1/system/service-tokens/",
		systemBackupsPrefix,
		workspaceGoalsPrefix,
		companionSideChatsPrefix,
		"/api/v1/agent-policy-templates/", "/api/v1/agent-instances/", "/api/v1/agent-instance-routes/", "/api/v1/agent-instance-capabilities/",
		"/api/v1/provider-connections/", "/api/v1/runs/",
		"/api/v1/tools/", "/api/v1/skills/", "/api/v1/platforms/",
		"/api/v1/knowledge/bases/",
		"/api/v1/knowledge/documents/", "/api/v1/runtime/directives/",
		"/api/v1/memories/", "/api/v1/relationships/",
		"/api/v1/chat/sessions/", "/api/v1/reply-styles/custom/",
		"/api/v1/relationship/memories/", "/api/v1/relationship/core-blocks/", "/api/v1/relationship/reflections/",
		"/api/v1/companion/partners/", "/api/v1/companion/media/", "/api/v1/companion/reminders/", "/api/v1/companion/vault/", "/api/v1/companion/lookbook/",
		"/api/v1/companion/persona-workshop/blueprint/", "/api/v1/companion/persona-workshop/export/",
		"/api/v1/companion/avatar-pack/", "/api/v1/companion/avatar-files/",
		companionExpressionsFilePrefix,
		"/api/v1/stickers/", "/api/v1/preset-videos/", "/api/v1/preset-photos/", "/api/v1/preset-songs/", "/api/v1/group-slang/",
		"/api/v1/native-bots/",
		"/api/v1/bot2api/",
		"/api/v1/brain-sync/",
		"/api/v1/brain-vault/",
		"/api/v1/workbench/",
		"/api/v1/runtime/knowledge-candidates/", "/api/v1/mcp/servers/",
		"/api/v1/tasks/",
		"/api/v1/jobs/",
		"/api/v1/durable-tasks/",
		mobileRelayDevicesPrefix,
		executionReceiptItemPrefix,
		tokenPoolItemsPrefix,
		tokenPoolPoolsPrefix,
		tokenPoolProvidersPrefix,
		assetsWikiMountsPrefix,
		workspaceProjectsPath + "/",
	} {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	return false
}

func (s *coreConfigStore) dispatchNativeManagement(a *AgentRuntime, w http.ResponseWriter, r *http.Request, path string) error {
	switch {
	case strings.HasPrefix(path, "/api/v1/points/"):
		return a.handlePointsManagement(w, r, path)
	case path == "/api/v1/installation/status":
		return a.handleManagementInstallation(w, r)
	case path == "/api/v1/update/check":
		return a.handleManagementUpdateCheck(w, r)
	case path == "/api/v1/update/status":
		return a.handleManagementUpdateStatus(w, r)
	case path == "/api/v1/update/request":
		return a.handleManagementUpdateRequest(w, r)
	case path == "/api/v1/credentials" || strings.HasPrefix(path, "/api/v1/credentials/"):
		return a.handleManagedCredentials(w, r, path)
	case path == "/api/v1/system/service-tokens" || strings.HasPrefix(path, "/api/v1/system/service-tokens/"):
		return a.handleSystemServiceTokens(w, r, path)
	case path == workspaceGoalsPath || strings.HasPrefix(path, workspaceGoalsPrefix):
		return a.handleWorkspaceGoals(w, r, path)
	case path == companionSideChatsPath || strings.HasPrefix(path, companionSideChatsPrefix):
		return a.handleCompanionSideChats(w, r, path)
	case path == companionUIPreferencesPath:
		return a.handleCompanionUIPreferences(w, r)
	case path == companionPartialMessagePath:
		return a.handleCompanionPartialMessage(w, r)
	case path == notificationsPath || path == notificationsReadPath:
		return a.handleNotifications(w, r, path)
	case path == systemBackupsPath || path == systemBackupsRestorePath || strings.HasPrefix(path, systemBackupsPrefix):
		return a.handleSystemBackups(w, r, path)
	case path == transcriptionRoutePath:
		return a.handleVoiceRoute(w, r, "stt")
	case path == synthesisRoutePath:
		return a.handleVoiceRoute(w, r, "tts")
	case path == nativeAssistantsPath:
		return a.handleNativeAssistants(w, r)
	case path == systemCapabilitiesPath:
		return a.handleSystemCapabilities(w, r)
	case path == memoryRoutePath:
		return a.handleSlotModelRoute(w, r, "memory")
	case path == effectiveSlotsPath:
		return a.handleEffectiveModelSlots(w, r)
	case path == usageBudgetPath:
		return a.handleUsageBudget(w, r)
	case path == executionReceiptsPath:
		return a.handleExecutionReceipts(w, r)
	case strings.HasPrefix(path, executionReceiptItemPrefix):
		return a.handleExecutionReceiptSubroute(w, r, path)
	case path == codexTracesLatestPath:
		return a.handleCodexTracesLatest(w, r)
	case path == tokenPoolPath || path == tokenPoolOrderPath || path == tokenPoolSlotsPath || path == tokenPoolCleanupDisabledPath || strings.HasPrefix(path, tokenPoolItemsPrefix) || strings.HasPrefix(path, tokenPoolPoolsPrefix) || strings.HasPrefix(path, tokenPoolProvidersPrefix):
		return a.handleTokenPool(w, r, path)
	case path == assetsContinuityPath || path == assetsWikiMountsPath || strings.HasPrefix(path, assetsWikiMountsPrefix) || path == assetsOrganizePath || path == assetsImportHistoryPath || path == projectsKickstartPath || path == companionPrimaryPath:
		return a.handlePersonalAssetsAndWiki(w, r, path)
	case path == toolboxGuardrailsPath || path == toolboxHistoryAuditPath || path == toolboxDistillRulesPath || path == toolboxAdoptRulePath || path == toolboxPresetsPath:
		return a.handleToolboxRoutes(w, r, path)
	case path == approvalsDecidePath:
		return a.handleApprovalsDecide(w, r)
	case path == decisionsAskPath:
		return a.handleDecisionsAsk(w, r)
	case path == decisionsAnswerPath:
		return a.handleDecisionsAnswer(w, r)
	case path == nativeIntentsPath:
		return a.handleNativeIntents(w, r)
	case path == nativeIntentsReconcilePath:
		return a.handleNativeIntentsReconcile(w, r)
	case path == swarmDelegationsPath:
		return a.handleSwarmDelegations(w, r)
	case path == swarmBudgetExtendPath:
		return a.handleSwarmBudgetExtend(w, r)
	case path == workItemsPath:
		return a.handleWorkItems(w, r)
	case path == subscriptionsUsagePath:
		return a.handleSubscriptionsUsage(w, r)
	case path == partnersPath:
		return a.handlePartners(w, r)
	case path == partnersDispatchPath:
		return a.handlePartnerDispatch(w, r)
	case path == partnersBatchPath:
		return a.handlePartnerDispatchBatch(w, r)
	case path == partnersDecidePath:
		return a.handlePartnerDecide(w, r)
	case path == partnersLedgerPath:
		return a.handlePartnerLedger(w, r)
	case path == memoryImportPath:
		return a.handleMemoryImport(w, r)
	case path == onboardingStatusPath:
		return a.handleOnboardingStatus(w, r)
	case path == onboardingChoosePath:
		return a.handleOnboardingChoose(w, r)
	case path == privacyStatusPath:
		return a.handlePrivacyStatus(w, r)
	case path == sixClockObservabilityPath:
		return a.handleSixClockObservability(w, r)
	case strings.HasPrefix(path, "/api/v1/native-bots/"):
		return a.handleNativeBotRoutes(w, r, path)
	case strings.HasPrefix(path, "/api/v1/bot2api/"):
		return a.handleBot2APIRoutes(w, r, path)
	case strings.HasPrefix(path, "/api/v1/brain-sync/"):
		return a.handleBrainSyncRoutes(w, r, path)
	case strings.HasPrefix(path, "/api/v1/brain-vault/"):
		return a.handleBrainVaultRoutes(w, r, path)
	case path == adapterManifestsPath || path == adapterManifestsValidatePath:
		return a.handleAdapterManifests(w, r, path)
	case path == chatNativeTurnPath:
		return a.handleChatNativeTurn(w, r)
	case path == workspaceProjectsPath || strings.HasPrefix(path, workspaceProjectsPath+"/"):
		return a.handleWorkspaceProjects(w, r, path)
	case path == "/api/v1/system/local-engines":
		return a.handleSystemLocalEngines(w, r)
	case path == "/api/v1/system/nisoo-models/probe":
		return a.handleSystemNisooModelsProbe(w, r)
	case path == onboardingDiscoverPath:
		return a.handleSystemOnboardingDiscover(w, r)
	case path == mobileRelayStatusPath || path == mobileRelayEnablePath || path == mobileRelayDisablePath || path == mobileRelayRegeneratePath || strings.HasPrefix(path, mobileRelayDevicesPrefix):
		return a.handleMobileRelayManagement(w, r, path)
	case path == "/api/v1/overview":
		return a.handleManagementOverview(w, r)
	case path == "/api/v1/observability":
		return a.handleManagementObservability(w, r)
	case path == "/api/v1/observability/visual-history":
		return a.handleVisualHistory(w, r)
	case path == "/api/v1/observability/trends":
		return a.handleObservabilityTrends(w, r)
	case path == "/api/v1/config/layers":
		return s.handleConfigLayers(w, r)
	case strings.HasPrefix(path, "/api/v1/pro-sync/"):
		return a.handleProSync(w, r, path)
	case strings.HasPrefix(path, "/api/v1/nisoo-pack/"):
		return a.handleNisooPack(w, r, path)
	case path == "/api/v1/audit":
		return s.handleManagementAudit(w, r)
	case path == "/api/v1/integrations" || strings.HasPrefix(path, "/api/v1/integrations/"):
		return a.handleRuntimeManagementIntegrations(w, r, path)
	case path == "/api/v1/model-endpoints" || strings.HasPrefix(path, "/api/v1/model-endpoints/"):
		return s.handleManagementModels(w, r, path)
	case path == "/api/v1/model-health" || strings.HasPrefix(path, "/api/v1/model-health/"):
		return s.handleManagementHealth(w, r, path)
	case path == "/api/v1/provider-connections" || strings.HasPrefix(path, "/api/v1/provider-connections/"):
		if strings.HasSuffix(path, "/test") {
			return a.handleProviderConnectionTest(w, r, path)
		}
		if strings.Contains(path, "/credentials") {
			return a.handleProviderConnectionCredentials(w, r, path)
		}
		if strings.HasSuffix(path, "/pricing-sync") {
			return a.handleProviderPricingSync(w, r, path)
		}
		return s.handleProviderConnections(w, r, path)
	case path == "/api/v1/agent-policy-templates" || strings.HasPrefix(path, "/api/v1/agent-policy-templates/") ||
		path == "/api/v1/agent-instances" || strings.HasPrefix(path, "/api/v1/agent-instances/") ||
		path == "/api/v1/agent-instance-routes" || strings.HasPrefix(path, "/api/v1/agent-instance-routes/"):
		return s.handleAgentInstanceRequest(w, r, path)
	case path == "/api/v1/agent-instance-capabilities" || strings.HasPrefix(path, "/api/v1/agent-instance-capabilities/"):
		return s.handleAgentInstanceCapabilities(w, r, path)
	case path == "/api/v1/provider-drivers":
		return s.handleProviderDrivers(w, r, path)
	case strings.HasPrefix(path, "/api/v1/runs/") && strings.HasSuffix(path, "/cancel"):
		id, err := mgmtPathID(strings.TrimSuffix(path, "/cancel"), "/api/v1/runs/")
		if err != nil || path != "/api/v1/runs/"+id+"/cancel" || r.URL.Path != path {
			return mgmtNotFound("route")
		}
		if r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		if !tokenMatches(requestAdminToken(r), a.adminToken) {
			return &coreAPIError{status: http.StatusUnauthorized, code: "unauthorized", message: "administrator service token required"}
		}
		a.cancelRun(w, id)
		return nil
	case path == "/api/v1/runs" || strings.HasPrefix(path, "/api/v1/runs/"):
		return a.handleRunTimeline(w, r, path)
	case path == "/api/v1/usage/stats":
		return s.handleUsageStats(w, r)
	case path == "/api/v1/routing/control" || path == "/api/v1/routing/lanes" || path == "/api/v1/routing/simulate":
		return s.handleManagementRouting(w, r, path)
	case path == "/api/v1/tools" || strings.HasPrefix(path, "/api/v1/tools/"):
		return s.handleManagementTools(w, r, path)
	case path == "/api/v1/skills/import":
		return a.handleImportSkillFromURL(w, r)
	case path == "/api/v1/skills" || strings.HasPrefix(path, "/api/v1/skills/"):
		return s.handleManagementSkills(w, r, path)
	case path == "/api/v1/platforms/runtime-status":
		if r.Method != http.MethodGet {
			return mgmtMethodNotAllowed()
		}
		mgmtWriteData(w, http.StatusOK, a.platformMgr().Health())
		return nil
	case path == "/api/v1/platforms/catalog" || path == "/api/v1/platforms" || strings.HasPrefix(path, "/api/v1/platforms/"):
		return s.handleManagementPlatforms(w, r, path)
	case path == "/api/v1/capabilities":
		return s.handleManagementCapabilities(w, r)
	case path == "/api/v1/knowledge/bases" || strings.HasPrefix(path, "/api/v1/knowledge/bases/"):
		return s.handleKnowledgeBases(w, r, path)
	case path == "/api/v1/memories" || strings.HasPrefix(path, "/api/v1/memories/"):
		return a.handleManagementMemories(w, r, path)
	case path == "/api/v1/memory/dream":
		return a.handleMemoryDream(w, r)
	case path == "/api/v1/workspace/markdown" || path == "/api/v1/workspace/markdown/sync":
		return a.handleWorkspaceMarkdown(w, r, path)
	case path == "/api/v1/runtime/style-presets" || path == "/api/v1/runtime/style-presets/apply":
		return a.handleManagementStylePresets(w, r, path)
	case path == companionExpressionsPath || path == companionExpressionsGeneratePath ||
		path == companionExpressionsUploadPath || strings.HasPrefix(path, companionExpressionsFilePrefix):
		return a.handleCompanionExpressions(w, r, path)
	case path == "/api/v1/companion/events":
		return a.handleCompanionEventsSSE(w, r)
	case path == "/api/v1/companion/events/publish":
		return a.handleCompanionEventPublish(w, r)
	case path == "/api/v1/companion/reminders" || strings.HasPrefix(path, "/api/v1/companion/reminders/"):
		return a.handleCompanionManagement(w, r, path)
	case path == proactiveBriefingPath:
		return a.handleProactiveBriefing(w, r)
	case path == proactivePatrolPath:
		return a.handleProactivePatrol(w, r)
	case path == "/api/v1/companion/theater/policy" || path == "/api/v1/companion/theater/trigger" || path == "/api/v1/companion/proactive/care":
		return a.handleCompanionTheaterAPI(w, r, path)
	case path == "/api/v1/companion/state" || path == "/api/v1/companion/voice-mode" || path == "/api/v1/companion/activity" ||
		path == "/api/v1/companion/homestead" || path == "/api/v1/companion/homestead/checkin" ||
		path == "/api/v1/companion/homestead/interact" || path == "/api/v1/companion/homestead/room" ||
		path == "/api/v1/companion/homestead/placements" ||
		path == "/api/v1/companion/workshop/character" || path == "/api/v1/companion/workshop/items" || path == "/api/v1/companion/workshop/claim" ||
		path == "/api/v1/companion/workshop/publish" ||
		path == "/api/v1/companion/vault" || strings.HasPrefix(path, "/api/v1/companion/vault/") ||
		path == "/api/v1/companion/director-state" || path == "/api/v1/companion/visual/redraw" ||
		path == "/api/v1/companion/comfyui-workflows" ||
		path == "/api/v1/companion/lookbook" || strings.HasPrefix(path, "/api/v1/companion/lookbook/") ||
		path == "/api/v1/companion/weather" ||
		path == "/api/v1/companion/partners" || strings.HasPrefix(path, "/api/v1/companion/partners/") ||
		path == "/api/v1/companion/persona-archetypes" || path == "/api/v1/companion/persona-archetypes/install" ||
		path == "/api/v1/companion/persona-card-v4" ||
		path == "/api/v1/companion/persona-feedback" || path == "/api/v1/companion/persona-feedback/export" ||
		path == "/api/v1/companion/persona-workshop/catalog" || path == "/api/v1/companion/persona-workshop/preview" || path == "/api/v1/companion/persona-workshop/create" ||
		strings.HasPrefix(path, "/api/v1/companion/persona-workshop/blueprint/") ||
		strings.HasPrefix(path, "/api/v1/companion/persona-workshop/export/") ||
		path == "/api/v1/companion/export" || path == "/api/v1/companion/import" ||
		path == "/api/v1/companion/avatar-pack" ||
		path == "/api/v1/companion/puppet-prompts" ||
		strings.HasPrefix(path, "/api/v1/companion/avatar-pack/") ||
		strings.HasPrefix(path, "/api/v1/companion/avatar-files/") ||
		strings.HasPrefix(path, "/api/v1/companion/media/") ||
		path == "/api/v1/chat/sessions" || strings.HasPrefix(path, "/api/v1/chat/sessions/") ||
		path == "/api/v1/reply-styles/custom" || strings.HasPrefix(path, "/api/v1/reply-styles/custom/") ||
		path == "/api/v1/reply-styles/extract" ||
		path == "/api/v1/relationship/memories" || strings.HasPrefix(path, "/api/v1/relationship/memories/") ||
		path == "/api/v1/relationship/core-blocks" || strings.HasPrefix(path, "/api/v1/relationship/core-blocks/") ||
		path == "/api/v1/relationship/reflections" || strings.HasPrefix(path, "/api/v1/relationship/reflections/") ||
		path == "/api/v1/voice/tts" || path == "/api/v1/voice/stt" || path == "/api/v1/voice/voices":
		return a.handleCompanionManagement(w, r, path)
	case path == "/api/v1/flywheel/training-export":
		return a.handleFlywheelTrainingExport(w, r)
	case path == "/api/v1/mobile/chat":
		return a.handleMobileChatAPI(w, r)
	case path == "/api/v1/mobile/chat/stream":
		return a.handleMobileChatStreamAPI(w, r)
	case path == "/api/v1/quick-setup":
		return a.handleQuickSetupAPI(w, r)
	case path == "/api/v1/quick-setup/test":
		return a.handleQuickSetupTestAPI(w, r)
	case path == "/api/v1/relationships" || strings.HasPrefix(path, "/api/v1/relationships/"):
		return a.handleManagementRelationships(w, r, path)
	case path == "/api/v1/reader/extract":
		return a.handleWebReaderExtractAPI(w, r)
	case path == "/api/v1/knowledge/search-preview" || path == "/api/v1/knowledge/documents" || strings.HasPrefix(path, "/api/v1/knowledge/documents/"):
		return s.handleManagementKnowledge(w, r, path)
	case path == "/api/v1/runtime/directives" || strings.HasPrefix(path, "/api/v1/runtime/directives/"):
		return s.handleManagementDirectives(w, r, path)
	case path == "/api/v1/runtime/knowledge-candidates" || strings.HasPrefix(path, "/api/v1/runtime/knowledge-candidates/"):
		return s.handleManagementKnowledgeCandidates(w, r, path)
	case path == "/api/v1/mcp/presets" || path == "/api/v1/mcp/presets/install" || path == "/api/v1/mcp/registry/search":
		return a.handleManagementMCPEcosystem(w, r, path)
	case path == "/api/v1/mcp/servers" || strings.HasPrefix(path, "/api/v1/mcp/servers/"):
		return a.handleManagementMCP(w, r, path)
	case path == "/api/v1/tasks" || strings.HasPrefix(path, "/api/v1/tasks/"):
		return a.handleTaskGraphManagement(w, r, path)
	case path == "/api/v1/jobs" || strings.HasPrefix(path, "/api/v1/jobs/"):
		return a.handleDurableJobManagement(w, r, path)
	case path == "/api/v1/durable-tasks" || strings.HasPrefix(path, "/api/v1/durable-tasks/"):
		return a.handleDurableJobManagement(w, r, strings.Replace(path, "/api/v1/durable-tasks", "/api/v1/jobs", 1))
	case path == "/api/v1/maintenance/media-gc":
		return a.handleMediaGCManagement(w, r)
	case path == "/api/v1/stickers" || strings.HasPrefix(path, "/api/v1/stickers/"):
		return a.handleStickersAPI(w, r, path)
	case path == "/api/v1/preset-videos" || strings.HasPrefix(path, "/api/v1/preset-videos/"):
		return a.handlePresetVideosAPI(w, r, path)
	case path == "/api/v1/preset-photos" || strings.HasPrefix(path, "/api/v1/preset-photos/"):
		return a.handlePresetPhotosAPI(w, r, path)
	case path == "/api/v1/preset-songs" || strings.HasPrefix(path, "/api/v1/preset-songs/"):
		return a.handlePresetSongsAPI(w, r, path)
	case path == "/api/v1/group-slang" || strings.HasPrefix(path, "/api/v1/group-slang/"):
		return a.handleGroupSlangAPI(w, r, path)
	case strings.HasPrefix(path, "/api/v1/workbench/"):
		return a.handleWorkbenchAPI(w, r, path)
	default:
		return mgmtNotFound("route")
	}
}

func mgmtMethodNotAllowed() error {
	return &coreAPIError{
		status: http.StatusMethodNotAllowed, code: "method_not_allowed", message: "method not allowed",
	}
}

func mgmtNotFound(resource string) error {
	return &coreAPIError{
		status: http.StatusNotFound, code: "not_found", message: resource + " not found",
	}
}

func mgmtPathID(path, prefix string) (string, error) {
	if !strings.HasPrefix(path, prefix) {
		return "", mgmtNotFound("route")
	}
	return parseCorePathID(strings.TrimPrefix(path, prefix))
}

func mgmtWriteData(w http.ResponseWriter, status int, data any) {
	writeJSON(w, status, map[string]any{"data": data})
}

func mgmtConstraintError(err error, message string) error {
	if err == nil {
		return nil
	}
	if strings.Contains(strings.ToLower(err.Error()), "constraint") ||
		strings.Contains(strings.ToLower(err.Error()), "unique") {
		return coreInvalid(message)
	}
	return err
}

func mgmtDeleteResult(result interface{ RowsAffected() (int64, error) }, resource string) (bool, error) {
	changed, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	if changed == 0 {
		return false, mgmtNotFound(resource)
	}
	return true, nil
}

type mgmtFlightCall[T any] struct {
	done chan struct{}
	val  T
	err  error
}

// mgmtSingleflight deduplicates concurrent in-flight management probes by key
// while honoring each individual waiter's context cancellation.
type mgmtSingleflight[T any] struct {
	mu    sync.Mutex
	calls map[string]*mgmtFlightCall[T]
}

func (g *mgmtSingleflight[T]) Do(ctx context.Context, key string, fn func(context.Context) (T, error)) (T, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	g.mu.Lock()
	if g.calls == nil {
		g.calls = make(map[string]*mgmtFlightCall[T])
	}
	if existing, ok := g.calls[key]; ok {
		g.mu.Unlock()
		select {
		case <-existing.done:
			return existing.val, existing.err
		case <-ctx.Done():
			var zero T
			return zero, ctx.Err()
		}
	}
	call := &mgmtFlightCall[T]{done: make(chan struct{})}
	g.calls[key] = call
	g.mu.Unlock()

	go func() {
		defer func() {
			if r := recover(); r != nil {
				call.err = fmt.Errorf("singleflight panic: %v", r)
			}
			g.mu.Lock()
			delete(g.calls, key)
			g.mu.Unlock()
			close(call.done)
		}()
		call.val, call.err = fn(context.WithoutCancel(ctx))
	}()

	select {
	case <-call.done:
		return call.val, call.err
	case <-ctx.Done():
		var zero T
		return zero, ctx.Err()
	}
}
