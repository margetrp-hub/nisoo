import test from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const srcDir = fileURLToPath(new URL('../src/', import.meta.url))
const readSrc = rel => fs.readFileSync(path.join(srcDir, rel), 'utf8')

test('ExecutionReceiptCards wires decision_card and crash reconcile without bypassing F14.2', () => {
  const code = readSrc('components/chat/ExecutionReceiptCards.tsx')
  assert.match(code, /'decision_card'/)
  assert.match(code, /\/api\/v1\/decisions\/answer/)
  assert.match(code, /\/api\/v1\/native-intents\/reconcile/)
  assert.match(code, /仅作业务方案选择，不自动放行后续高危命令或权限审批/)
  assert.match(code, /unknown_after_crash/)
})

test('CompanionTaskBanner enforces max 4 visible rows, F14.2 jump, and 3-tile completion ritual', () => {
  const code = readSrc('components/chat/CompanionTaskBanner.tsx')
  assert.match(code, /MAX_VISIBLE_ROWS\s*=\s*4/)
  assert.match(code, /查看原卡与证据/)
  assert.match(code, /收工归档/)
  assert.match(code, /已完成步骤/)
  assert.match(code, /参与助手/)
  assert.match(code, /待跟进事项/)
})

test('resolvePresenceState maps decision, active delegations, and batch completion states', () => {
  const code = readSrc('components/stage/avatarPackApi.ts')
  assert.match(code, /hasPendingDecision/)
  assert.match(code, /activeDelegationCount/)
  assert.match(code, /batchCompleted/)
})

test('Unified 4-zone Companion + Agent workspace, unified composer, and multiSessionStore are wired', () => {
  const darkRail = readSrc('components/chat/NisooDarkRail.tsx')
  const sidebar = readSrc('components/chat/NisooUnifiedSidebar.tsx')
  const floatingCard = readSrc('components/chat/FloatingCompanionCard.tsx')
  const rightBoard = readSrc('components/chat/NisooRightBoardPanel.tsx')
  const composer = readSrc('components/chat/AgentAiComposer.tsx')
  const store = readSrc('components/chat/multiSessionStore.ts')
  assert.match(darkRail, /nisoo-dark-rail/)
  assert.match(sidebar, /nisoo-u-session-col/)
  assert.doesNotMatch(sidebar, /多选拉群/)
  assert.match(sidebar, /is-side-branch/)
  assert.match(sidebar, /全部会话/)
  assert.match(sidebar, /旁聊/)
  assert.match(sidebar, /useMultiSessionStatuses/)
  assert.doesNotMatch(sidebar, /创意工坊/)
  assert.match(floatingCard, /nisoo-float-companion/)
  assert.match(floatingCard, /nisoo-float-call-box/)
  assert.match(floatingCard, /nisoo-float-anchor-btn/)
  assert.match(floatingCard, /通话/)
  assert.match(floatingCard, /家园/)
  assert.match(floatingCard, /沉浸/)
  assert.match(rightBoard, /nisoo-board-peek-strip/)
  assert.match(rightBoard, /nisoo-board-timeline/)
  assert.match(rightBoard, /待确认/)
  assert.match(rightBoard, /其他进度/)
  assert.match(composer, /nisoo-unified-composer/)
  assert.match(composer, /nisoo-uc-popover/)
  assert.match(composer, /nisoo-uc-mobile-params-btn/)
  assert.match(composer, /危险先批/)
  assert.match(composer, /聊天或派活都在这/)
  assert.match(composer, /自动派单（路由池）/)
  assert.match(composer, /配置官方账号 \/ 原生 Bot/)
  assert.doesNotMatch(composer, /WorkBuddy Code/)
  assert.match(store, /hydrateFromServer/)
  assert.match(store, /abortSession/)
})

test('useVoiceCall enforces 700ms echo guard, per-turn spare voice lock, parallel prefetch, and rAF smoothing', () => {
  const voice = readSrc('components/chat/useVoiceCall.ts')
  assert.match(voice, /ECHO_GUARD_MS\s*=\s*700/)
  assert.match(voice, /turnLockedSpareRef/)
  assert.match(voice, /prefetchedNext/)
  assert.match(voice, /requestAnimationFrame/)
  assert.match(voice, /smoothed\s*=\s*smoothed\s*\*\s*0\.7\s*\+\s*cur\s*\*\s*0\.3/)
})

test('ExpressionPackStudio and stages wire zero-flicker 10-expression crossfade stack and day/evening/night ambience', () => {
  const studio = readSrc('components/stage/ExpressionPackStudio.tsx')
  const gallery = readSrc('components/chat/PersonaGalleryModal.tsx')
  const msgList = [
    readSrc('components/chat/ChatMessageList.tsx'),
    readSrc('components/chat/VoiceCallStage.tsx'),
    readSrc('components/chat/ChatMessageItem.tsx'),
  ].join('\n')
  const stage = readSrc('components/stage/PresenceCharacterStage.tsx')
  assert.match(studio, /nisoo-expression-stack/)
  assert.match(studio, /\/api\/v1\/companion\/expressions\/upload/)
  assert.match(studio, /\/api\/v1\/companion\/expressions\/generate/)
  assert.match(gallery, /表情工坊/)
  assert.match(msgList, /nisoo-expression-stack/)
  assert.match(msgList, /备用声线/)
  assert.match(stage, /is-time-\$\{dayCycle\}/)
})

test('OHLao Craft UI v1.31.0 Desktop Islands preset, 4-zone draggable collapsible shell, right peek board, UiChoicePoll & Win32 native chrome bridge are wired', () => {
  const mainTsx = readSrc('main.tsx')
  const themeTs = readSrc('theme.ts')
  const bridgeTs = readSrc('lib/desktopBridge.ts')
  const winControls = readSrc('components/DesktopWindowControls.tsx')
  const settings = [
    readSrc('components/NisooSettingsModal.tsx'),
    readSrc('components/settings/settingsCatalog.tsx'),
    readSrc('components/settings/SettingsAppearanceSection.tsx'),
    readSrc('components/settings/SettingsShortcutsSection.tsx'),
    readSrc('components/settings/SettingsStorageSection.tsx'),
  ].join('\n')
  const inspector = readSrc('components/chat/PersonaInspectorPanel.tsx')
  const receipts = readSrc('components/chat/ExecutionReceiptCards.tsx')
  const chatPage = [
    readSrc('pages/AssistantChatPage.tsx'),
    readSrc('components/chat/chatPageHelpers.tsx'),
    readSrc('components/chat/ChatWorkspaceHeader.tsx'),
    readSrc('components/chat/CommandPaletteDialog.tsx'),
  ].join('\n')
  const workCss = readSrc('styles/workbench-shell.css')
  const unifiedCss = readSrc('styles/nisoo-unified-v2.css')

  assert.match(mainTsx, /styles\/app-layers\.css/)
  assert.match(readSrc('styles/app-layers.css'), /@ai-design-system\/react\/desktop-shell\.css'\s+layer\(craft-ui\)/)
  assert.match(mainTsx, /installDesktopNativeGuards/)
  assert.match(themeTs, /applyDesktopShellPreferences/)
  assert.match(themeTs, /resolveDesktopHostBackground/)
  assert.match(themeTs, /syncDesktopWindowAppearance/)
  assert.match(bridgeTs, /setDesktopMaximizeButtonRect/)
  assert.match(bridgeTs, /showDesktopWindowSystemMenu/)
  assert.match(bridgeTs, /syncDesktopWindowAppearance/)
  assert.doesNotMatch(bridgeTs, /getWailsApp|WailsAppBinding/)
  assert.match(winControls, /setDesktopMaximizeButtonRect/)
  assert.match(settings, /工作台布局/)
  assert.match(settings, /界面动效/)
  assert.match(settings, /<UiTabs/)
  assert.match(inspector, /UiDirectionTabs/)
  assert.match(receipts, /UiChoicePoll/)
  assert.match(chatPage, /NisooDarkRail/)
  assert.match(chatPage, /FloatingCompanionCard/)
  assert.match(chatPage, /NisooRightBoardPanel/)
  assert.match(chatPage, /UiPaneResizer/)
  assert.match(chatPage, /UiFamilyDrawer/)
  assert.match(chatPage, /ui-desktop-command-list/)
  assert.match(chatPage, /showDesktopWindowSystemMenu/)
  assert.match(chatPage, /DEFAULT_COMPANION_NAME = 'Nisoo'/)
  assert.match(workCss, /data-ui-desktop-layout="classic"/)
  assert.match(workCss, /data-ui-desktop-layout="inverted"/)
  assert.match(workCss, /--ui-desk-shell/)
  assert.match(unifiedCss, /--nu-rail-bg:/)
  assert.match(unifiedCss, /\.nisoo-board-peek-strip/)
})

test('streamlined onboarding, single companion foreground, 3-state honest receipts, and E2E mobile relay contracts hold', () => {
  const onboarding = readSrc('components/FirstLaunchSetupPage.tsx')
  const receipts = readSrc('components/chat/ExecutionReceiptCards.tsx')
  const board = readSrc('components/chat/NisooRightBoardPanel.tsx')
  const relayPanel = readSrc('components/MobileRelayPairPanel.tsx')
  const relayClient = readSrc('lib/mobileRelayClient.ts')
  const chatPage = readSrc('pages/AssistantChatPage.tsx')

  // Streamlined single-focus onboarding without multi-persona clutter or hardcoded aqi
  assert.match(onboarding, /连接 Nisoo 的大脑/)
  assert.doesNotMatch(onboarding, /连接阿栖的大脑/)
  assert.match(onboarding, /\/api\/v1\/system\/onboarding-discover/)
  assert.match(onboarding, /guessPresetFromApiKey/)
  assert.match(onboarding, /接口地址 \(URL\)/)
  assert.match(onboarding, /'anthropic'/)
  assert.doesNotMatch(onboarding, /自带 20 位角色|体验角色和家园/)

  // Single companion foreground filter
  assert.match(chatPage, /foregroundPersonas/)
  assert.match(chatPage, /foregroundActive !== false/)

  // 3-state honest receipts aligned with board
  assert.match(receipts, /✓ 已核实/)
  assert.match(receipts, /\? 待核查/)
  assert.match(receipts, /! 失败/)
  assert.match(board, /最近回执/)
  assert.match(board, /resolveReceiptHonestyBadge/)

  // Mobile QR pairing & pure WebCrypto E2E client
  assert.match(relayPanel, /\/api\/v1\/mobile-relay\/status/)
  assert.match(relayPanel, /P-256 · AES-256-GCM/)
  assert.match(relayClient, /nisoo-relay-e2e\/v1/)
  assert.match(relayClient, /AES-GCM/)
})

test('one-BOT runtime contracts hold: Scheme-B worker dot rows, unified token pool, direct engine bar, and personal Wiki hub', () => {
  const receipts = readSrc('components/chat/ExecutionReceiptCards.tsx')
  const tokenPool = readSrc('components/UnifiedTokenPoolPanel.tsx')
  const wikiHub = readSrc('components/PersonalWikiAssetsPanel.tsx')
  const sidebar = readSrc('components/chat/NisooUnifiedSidebar.tsx')
  const chatPage = readSrc('pages/AssistantChatPage.tsx')

  // Scheme B: per-worker 1-line dot rows + thinking process inspection + single-step rerun
  assert.match(receipts, /nisoo-worker-row/)
  assert.match(receipts, /nisoo-status-circle/)
  assert.match(receipts, /思考过程/)
  assert.match(receipts, /\/trace/)
  assert.match(receipts, /\/rerun/)

  // Unified Token Pool (Magpie-style Routing Pools unified in 1 card + Multi-Model Providers)
  assert.match(tokenPool, /\/api\/v1\/token-pool\/pools\//)
  assert.match(tokenPool, /\/api\/v1\/token-pool\/providers\//)
  assert.match(tokenPool, /nisoo-rp-unified-card/)
  assert.match(tokenPool, /顺序兜底/)
  assert.match(tokenPool, /轮询分摊/)
  assert.match(tokenPool, /省钱优先/)

  // Clean session sidebar (no hardcoded direct-engine footer bar; conditional side-chat tab)
  assert.doesNotMatch(sidebar, /nisoo-u-direct-bar/)
  assert.match(sidebar, /hasSideChats/)
  assert.match(chatPage, /\/api\/v1\/companion\/primary-persona/)
  assert.match(chatPage, /handleStartDirectEngineSession/)

  // Personal Continuity & Local Wiki Hub
  assert.match(wikiHub, /\/api\/v1\/assets\/continuity-overview/)
  assert.match(wikiHub, /\/api\/v1\/assets\/wiki-mounts/)
  assert.match(wikiHub, /\/api\/v1\/assets\/organize/)
  assert.match(wikiHub, /\/api\/v1\/projects\/kickstart/)
  assert.match(wikiHub, /\/api\/v1\/assets\/import-history/)
})

test('draft-first empty sessions, project space tree, Tauri 2 bridge, PR #5 presence/turnDots, and inline generative UI widget contracts hold', () => {
  const sessionsHook = readSrc('components/chat/useCompanionSessions.ts')
  const sidebar = readSrc('components/chat/NisooUnifiedSidebar.tsx')
  const msgList = readSrc('components/chat/ChatMessageList.tsx')
  const md = readSrc('components/MarkdownText.tsx')
  const bridge = readSrc('lib/desktopBridge.ts')
  const chatPage = readSrc('pages/AssistantChatPage.tsx')

  // Draft-first empty sessions (clicking New never persists zombie empty rows)
  assert.match(sessionsHook, /startDraftSession/)
  assert.match(sessionsHook, /excludeEmpty/)
  assert.match(sidebar, /nonGhostSessions/)

  // Sidebar Project Space tree (docs + parallel sessions)
  assert.match(sidebar, /nisoo-u-projects-tree/)
  assert.match(sidebar, /\/docs/)
  assert.match(chatPage, /handleQuickCreateProject/)

  // Tauri 2 dual-shell bridge preserving Win32 Snap Layouts
  assert.match(bridge, /isTauriRuntime/)
  assert.match(bridge, /@tauri-apps\/api\/core/)
  assert.match(bridge, /setDesktopMaximizeButtonRect/)

  // PR #5 ChatPresenceDock + turnDots + Inline Generative UI Widget
  assert.match(chatPage, /ChatPresenceDock/)
  assert.match(msgList, /buildChatTurns/)
  assert.match(msgList, /nisoo-turn-dots/)
  assert.match(md, /InlineInteractiveWidget/)
  assert.match(md, /nisoo-widget-resize/)
})

test('Official pre-tuned 2.5D data-driven registry, parked 3D feature flag, zero-slider consumer picker, Homestead acrylic standee, and Nisoo Guardrails workflows hold', () => {
  const cfg = readSrc('config/nisooConfig.ts')
  const api = readSrc('components/stage/avatarPackApi.ts')
  const stage = readSrc('components/stage/PresenceCharacterStage.tsx')
  const studio = readSrc('components/stage/PuppetStudioPanel.tsx')
  const gallery = readSrc('components/chat/PersonaGalleryModal.tsx')
  const wardrobe = readSrc('components/stage/AvatarWardrobeDrawer.tsx')
  const resident = readSrc('components/homestead/roomResident.ts')
  const roomScene = readSrc('components/homestead/roomScene.ts')
  const stage3d = readSrc('components/stage/ThreeDStageCanvas.tsx')
  const toolbox = readSrc('components/NisooGuardrailsPanel.tsx')
  const materials = readSrc('components/MaterialsHubView.tsx')
  const rail = readSrc('components/chat/NisooDarkRail.tsx')
  const board = readSrc('components/chat/NisooRightBoardPanel.tsx')

  // Single data-driven 2.5D registry & parked 3D feature flag
  assert.match(cfg, /experimental3DStage:\s*false/)
  assert.match(cfg, /\/puppets\/registry\.json/)
  assert.match(api, /fetchOfficialPretunedRegistry/)
  assert.match(api, /resolveOfficialPretunedPuppet/)
  assert.match(stage, /subscribeOfficialPretunedRegistry/)
  assert.match(stage, /resolvedPuppetManifestUrl/)
  assert.match(stage, /NISOO_FEATURES\.experimental3DStage/)

  // Zero-slider consumer picker + simplified 4-tab workshop + 3D parked
  assert.match(studio, /官方精调成品/)
  assert.match(studio, /开箱即用 · 免调参/)
  assert.match(studio, /创作者精调台（高级）/)
  assert.match(studio, /Gemini 自动拆层/)
  assert.match(gallery, /2\.5D 形象/)
  assert.match(gallery, /更多工坊/)
  assert.match(wardrobe, /NISOO_FEATURES\.experimental3DStage/)

  // Homestead registry-driven 2.5D standee + PMREM lighting
  assert.match(resident, /resolveAcrylicStandeeSpec/)
  assert.match(resident, /createAcrylicStandeeResident/)
  assert.match(roomScene, /RoomEnvironment/)
  assert.match(roomScene, /PMREMGenerator/)
  assert.match(stage3d, /RoomEnvironment/)
  assert.match(stage3d, /PMREMGenerator/)

  // Nisoo Toolbox (Theo acceleration workflow + guardrails + board risk sorting)
  assert.match(toolbox, /\/api\/v1\/toolbox\/guardrails/)
  assert.match(toolbox, /\/api\/v1\/toolbox\/history-audit/)
  assert.match(toolbox, /\/api\/v1\/toolbox\/distill-rules/)
  assert.match(toolbox, /\/api\/v1\/toolbox\/rules\/adopt/)
  assert.match(toolbox, /\/api\/v1\/toolbox\/presets/)
  assert.match(toolbox, /独立复核挑错/)
  assert.doesNotMatch(toolbox, /复核手反驳者模式/)
  assert.doesNotMatch(readSrc('components/NisooSettingsModal.tsx'), /复核手反驳/)
  assert.match(toolbox, /无收益自动止损/)
  assert.doesNotMatch(materials, /NisooGuardrailsPanel/)
  assert.doesNotMatch(materials, /'toolbox'/)
  assert.doesNotMatch(materials, /资料与共享工作空间/)
  assert.doesNotMatch(rail, /aria-label="工具箱"/)
  assert.match(board, /scoreReceiptRisk/)

  // Per-turn Checkpoints & dual-mode Rewind (chat-only / chat+files) + Tauri Win32 chrome bridge
  const msgList = [
    readSrc('components/chat/ChatMessageList.tsx'),
    readSrc('components/chat/ChatMessageItem.tsx'),
    readSrc('components/chat/HarnessToolTimeline.tsx'),
  ].join('\n')
  const chatPage = readSrc('pages/AssistantChatPage.tsx')
  const bridge = readSrc('lib/desktopBridge.ts')
  assert.match(msgList, /onRewindToMessage/)
  assert.match(msgList, /只回退对话/)
  assert.match(msgList, /回退并还原文件/)
  assert.match(chatPage, /\/checkpoints/)
  assert.match(chatPage, /\/rewind/)
  assert.match(bridge, /set_maximize_button_rect/)
  assert.match(bridge, /show_window_system_menu/)
  assert.match(bridge, /sync_window_appearance/)
})

test('Full-app entry-point consolidation: Codex-style full-page grouped Settings, dedicated Accounts/Bots/Channels pages, clean header, 5-icon rail, and CONTEXT.md hold', () => {
  const tokenPool = readSrc('components/UnifiedTokenPoolPanel.tsx')
  const accounts = readSrc('components/OfficialAccountsPanel.tsx')
  const bots = readSrc('components/NativeBotsPanel.tsx')
  const channels = readSrc('components/ChatChannelsPanel.tsx')
  const connectors = readSrc('components/ConnectorsSection.tsx')
  const settings = [
    readSrc('components/NisooSettingsModal.tsx'),
    readSrc('components/settings/settingsCatalog.tsx'),
    readSrc('components/settings/SettingsAppearanceSection.tsx'),
    readSrc('components/settings/SettingsShortcutsSection.tsx'),
    readSrc('components/settings/SettingsStorageSection.tsx'),
  ].join('\n')
  const chatPage = [
    readSrc('pages/AssistantChatPage.tsx'),
    readSrc('components/chat/chatPageHelpers.tsx'),
    readSrc('components/chat/ChatWorkspaceHeader.tsx'),
    readSrc('components/chat/CommandPaletteDialog.tsx'),
  ].join('\n')
  const rail = readSrc('components/chat/NisooDarkRail.tsx')
  const board = readSrc('components/chat/NisooRightBoardPanel.tsx')
  const sidebar = readSrc('components/chat/NisooUnifiedSidebar.tsx')
  const inspector = readSrc('components/chat/PersonaInspectorPanel.tsx')
  const repoContextPath = path.resolve(srcDir, '../../../CONTEXT.md')

  // Full-page Codex/Antigravity grouped Settings (pure 2-char groups, single-noun 17 pages, zero "与" compound nav labels, full-width Appearance, borderless 高级设置)
  assert.match(settings, /is-fullpage/)
  assert.match(settings, /返回应用/)
  assert.match(settings, /搜索设置/)
  assert.match(settings, /group:\s*'应用'/)
  assert.match(settings, /group:\s*'模型'/)
  assert.match(settings, /group:\s*'集成'/)
  assert.match(settings, /group:\s*'数据'/)
  assert.match(settings, /label:\s*'路由池'/)
  assert.match(settings, /label:\s*'供应商'/)
  assert.match(settings, /label:\s*'官方账号'/)
  assert.match(settings, /label:\s*'原生 Bot'/)
  assert.match(settings, /label:\s*'用量'/)
  assert.match(settings, /label:\s*'记忆'/)
  assert.match(settings, /label:\s*'护栏'/)
  assert.match(settings, /label:\s*'通知渠道'/)
  assert.doesNotMatch(settings, /label:\s*'聊天渠道'/)
  assert.match(settings, /label:\s*'插件'/)
  assert.match(settings, /label:\s*'密钥'/)
  assert.match(settings, /label:\s*'跨端'/)
  assert.match(settings, /label:\s*'存储'/)
  assert.match(settings, /label:\s*'形象'/)
  assert.match(settings, /label:\s*'语音'/)
  assert.match(settings, /NisooGuardrailsPanel/)
  assert.match(settings, /nisoo-theme-grid/)
  assert.match(settings, /nisoo-settings-adv-link/)
  assert.match(settings, /选择 2\.5D 形象/)
  assert.doesNotMatch(settings, /<UiAppearancePicker/)
  assert.doesNotMatch(settings, /label:\s*'[^']*与[^']*'/)
  assert.doesNotMatch(settings, /在控制台完整管理/)
  assert.doesNotMatch(settings, /已配置模型端点/)
  assert.doesNotMatch(settings, /接入渠道\s*<\/button>/)
  assert.doesNotMatch(settings, /开发者控制台/)
  assert.doesNotMatch(settings, /onOpenAdmin/)

  // Dedicated first-class panels for Magpie Routing Pool, Official Accounts, Native Bots, and Chat Channels
  assert.match(tokenPool, /新增供应商/)
  assert.match(tokenPool, /\/api\/v1\/quick-setup\/test/)
  assert.match(tokenPool, /\/api\/v1\/quick-setup/)
  assert.match(tokenPool, /\/api\/v1\/token-pool\/items\//)
  assert.match(tokenPool, /\/api\/v1\/token-pool\/cleanup-disabled/)
  assert.match(tokenPool, /已停用 \/ 历史供应商/)

  assert.match(accounts, /\/api\/v1\/system\/native-assistants/)
  assert.match(accounts, /Magpie 本机订阅代理/)
  assert.match(accounts, /codex login/)

  assert.match(bots, /\/api\/v1\/native-bots\/muse/)
  assert.match(bots, /Meta Muse 原生连接/)

  assert.doesNotMatch(connectors, /NativeAssistants/)
  assert.match(channels, /\/api\/v1\/platforms/)
  assert.match(channels, /接入通知渠道/)
  assert.match(channels, /群聊机器人模式/)
  assert.match(channels, /仅通知与私信/)
  assert.match(channels, /QQ 官方/)
  assert.match(channels, /飞书长连接/)
  assert.match(channels, /Telegram/)
  assert.match(channels, /Discord/)

  // Floating 2.5D companion card: only 通话 permanently visible; 家园 / 沉浸 inside ⋯ menu
  const floatCard = readSrc('components/chat/FloatingCompanionCard.tsx')
  assert.match(floatCard, /nisoo-float-more-menu/)
  assert.match(floatCard, /aria-label="更多陪伴模式"/)

  // Top header clean: no duplicate theme picker / dark mode button
  assert.doesNotMatch(chatPage, /nisoo-header-theme-tools/)
  assert.doesNotMatch(chatPage, /<UiAppearancePicker/)

  // 6-icon centered dark rail (Search, Chat, Docs, Roles, BOT/Agent, Board) + pinned live seats + no synthetic pinned memory pseudo-session
  assert.doesNotMatch(rail, /aria-label="事务"/)
  assert.doesNotMatch(rail, /aria-label="工具箱"/)
  assert.match(rail, /aria-label="伙伴"/)
  assert.match(rail, /aria-label="代理"/)
  assert.match(rail, /aria-label="看板"/)
  assert.doesNotMatch(rail, /aria-label="[^"]*与[^"]*"/)
  assert.match(rail, /nisoo-dark-rail-center/)
  assert.match(rail, /nisoo-dark-rail-seats/)
  assert.match(board, /aria-label="全屏看板"/)
  assert.doesNotMatch(sidebar, /记忆与日记/)
  assert.match(sidebar, /grouped\.pinned\.length > 0/)
  assert.match(inspector, /2\.5D 外观/)
  assert.doesNotMatch(inspector, /外观与 2\.5D/)
  assert.doesNotMatch(inspector, /皮肤与动态形象工坊/)

  // Role vs BOT/Agent split, Homestead residency linkage (roles only), Rich Invite/Doc Cards, Split Markdown Editor, Save-to-Project, and Onboarding Step 2
  const partnersHub = [
    readSrc('components/PartnersHubView.tsx'),
    readSrc('components/partners/partnersTypes.ts'),
    readSrc('components/partners/PartnerDetailAside.tsx'),
  ].join('\n')
  const docPane = readSrc('components/chat/ProjectDocSidePanel.tsx')
  const receipts = readSrc('components/chat/ExecutionReceiptCards.tsx')
  const msgList = [
    readSrc('components/chat/ChatMessageList.tsx'),
    readSrc('components/chat/ChatMessageItem.tsx'),
    readSrc('components/chat/VoiceCallStage.tsx'),
    readSrc('components/chat/HarnessToolTimeline.tsx'),
  ].join('\n')
  const gallery = readSrc('components/chat/PersonaGalleryModal.tsx')
  const onboarding = readSrc('components/FirstLaunchSetupPage.tsx')
  const composer = readSrc('components/chat/AgentAiComposer.tsx')

  assert.match(partnersHub, /\/api\/v1\/companion\/partners/)
  assert.match(partnersHub, /\/bring-in/)
  assert.match(partnersHub, /\/governance/)
  assert.match(partnersHub, /主控自动邀请/)
  assert.match(partnersHub, /新建伙伴/)
  assert.match(partnersHub, /接入代理/)
  assert.match(partnersHub, /Agent · 执行代理/)
  assert.match(partnersHub, /BOT · 外部 Bot/)
  assert.match(partnersHub, /nisoo-partner-detail-tabs/)
  assert.match(partnersHub, /selectedIsRole/)
  assert.match(partnersHub, /记忆范围/)
  assert.match(partnersHub, /执行权限/)
  assert.match(partnersHub, /指派模型 \/ 外部代理/)
  assert.match(partnersHub, /已入住家园/)
  assert.match(partnersHub, /nisoo-partner-detail/)
  assert.match(partnersHub, /nisoo-partner-thread-list/)
  assert.match(partnersHub, /\+ 并行新活/)
  assert.match(partnersHub, /onOpenPartnerSession/)
  assert.match(composer, /opt\.kind === 'agent'/)
  assert.match(composer, /opt\.kind === 'bot'/)
  assert.match(sidebar, /nisoo-u-sess-avatars/)
  assert.match(sidebar, /nisoo-u-ephemeral-group/)
  assert.match(sidebar, /临时活/)
  assert.match(sidebar, /onPromoteEphemeralSession/)
  assert.match(msgList, /nisoo-handoff-bar/)
  assert.match(msgList, /hasSessionActivity/)
  assert.match(msgList, /showOnboardingStarters/)
  assert.doesNotMatch(msgList, /personaName \|\| '阿栖'/)
  assert.match(chatPage, /handoffSessionDeliverable/)
  assert.match(chatPage, /promoteEphemeralSession/)
  assert.match(chatPage, /handleCreateEphemeralSession/)
  assert.match(docPane, /nisoo-doc-pane/)
  assert.match(docPane, /docs\/rollback/)
  assert.match(receipts, /nisoo-rich-action-card/)
  assert.match(receipts, /nisoo-doc-preview-card/)
  assert.doesNotMatch(receipts, /workerRole = '调研手'/)
  assert.match(msgList, /onSaveToProjectDoc/)
  assert.match(msgList, /沉淀到项目/)
  assert.match(gallery, /2\.5D 外观/)
  assert.doesNotMatch(gallery, /外观与 2\.5D/)
  assert.doesNotMatch(gallery, /管理伙伴与邀请/)
  assert.doesNotMatch(readSrc('components/DesktopDevicePanel.tsx'), /nisoo-settings-advanced-toggle/)
  assert.match(chatPage, /homesteadResidents/)
  assert.match(chatPage, /PartnersHubView/)
  assert.match(chatPage, /ProjectDocSidePanel/)
  assert.match(onboarding, /第一位主控伙伴称呼/)
  assert.match(onboarding, /先跳过，直接开始/)

  // Canonical CONTEXT.md exists at repo root and points to BOUNDARIES.md / TECH-DEBT.md
  assert.equal(fs.existsSync(repoContextPath), true)
  const ctxText = fs.readFileSync(repoContextPath, 'utf8')
  assert.match(ctxText, /三大用户名词/)
  assert.match(ctxText, /BOUNDARIES\.md/)
  assert.match(ctxText, /TECH-DEBT\.md/)
  assert.match(ctxText, /desktop-tauri\//)
})

test('W8 anti-legacy guardrail: zero erdai/aqi/Wails/ERDAI_ residue in go/webui/src', () => {
  const forbidden = /erdai:|erdai_webui|erdaiTheme|data-erdai-theme|@keyframes\s+erdai|ERDAI_|阿栖|\bWails\b/
  const hits = []
  const walk = (dir) => {
    for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
      const full = path.join(dir, entry.name)
      if (entry.isDirectory()) {
        walk(full)
      } else if (/\.(ts|tsx|css)$/.test(entry.name)) {
        const content = fs.readFileSync(full, 'utf8')
        const m = content.match(forbidden)
        if (m) hits.push(`${path.relative(srcDir, full)}: ${m[0]}`)
      }
    }
  }
  walk(srcDir)
  assert.deepEqual(hits, [], `Unexpected legacy residue found in go/webui/src: ${hits.join(', ')}`)
})

test('W2/W6 modularization contracts: extracted chat/settings/partners sub-modules exist and are wired', () => {
  const requiredModules = [
    'components/chat/chatMessageHelpers.ts',
    'components/chat/VoiceCallStage.tsx',
    'components/chat/HarnessToolTimeline.tsx',
    'components/chat/ChatMessageItem.tsx',
    'components/chat/chatPageHelpers.tsx',
    'components/chat/ChatWorkspaceHeader.tsx',
    'components/chat/CommandPaletteDialog.tsx',
    'components/chat/personaWorkshopTypes.ts',
    'components/partners/partnersTypes.ts',
    'components/partners/PartnerDetailAside.tsx',
    'components/settings/settingsCatalog.tsx',
    'components/settings/SettingsAppearanceSection.tsx',
    'components/settings/SettingsShortcutsSection.tsx',
    'components/settings/SettingsStorageSection.tsx',
  ]
  for (const rel of requiredModules) {
    assert.equal(fs.existsSync(path.join(srcDir, rel)), true, `missing extracted module: ${rel}`)
  }
  assert.match(readSrc('styles/workspace-layers.css'), /director-lookbook\.css'\s+layer\(nisoo-components\)/)
})

test('Cross-platform Tauri 2 flagship polish contracts hold: zero-flash reveal, macOS chrome inset, focus/blur state, and voice media guard', () => {
  const mainTsx = readSrc('main.tsx')
  const bridge = readSrc('lib/desktopBridge.ts')
  const winControls = readSrc('components/DesktopWindowControls.tsx')
  const voiceStage = readSrc('components/chat/VoiceCallStage.tsx')
  const unifiedCss = readSrc('styles/nisoo-unified-v2.css')

  assert.match(mainTsx, /installDesktopPolishGuards/)
  assert.match(mainTsx, /markDesktopWindowReady/)
  assert.match(bridge, /markDesktopWindowReady/)
  assert.match(bridge, /mark_window_ready/)
  assert.match(bridge, /setDesktopMediaActive/)
  assert.match(bridge, /set_media_active/)
  assert.match(bridge, /isMacOSDesktop/)
  assert.match(bridge, /installDesktopPolishGuards/)
  assert.match(bridge, /nisoo:window-focus/)
  assert.match(winControls, /isMacOSDesktop/)
  assert.match(voiceStage, /setDesktopMediaActive/)
  assert.match(unifiedCss, /html\.is-macos-desktop\s+\.nisoo-dark-rail/)
  assert.match(unifiedCss, /html\.is-window-blurred/)
  assert.match(bridge, /resolveDesktopAssetUrl/)
  assert.match(readSrc('components/stage/avatarPackApi.ts'), /resolveDesktopAssetUrl/)
  assert.match(readSrc('components/settings/SettingsShortcutsSection.tsx'), /isMacOSDesktop/)
  assert.equal(fs.existsSync(path.join(srcDir, 'lib/bot2apiClient.ts')), true)
  assert.equal(fs.existsSync(path.join(srcDir, 'components/chat/useChatDesktopAndShortcuts.ts')), true)
  assert.match(readSrc('components/NativeBotsPanel.tsx'), /bot2apiClient/)
  assert.match(readSrc('components/PartnersHubView.tsx'), /bot2apiClient/)
})

test('Full-app UX & interaction polish contracts hold: Spotlight command modal, in-place invite dialog, 3+1 msg actions, right-pinned window controls, and clean token discipline', () => {
  const dialogsCss = readSrc('styles/nisoo-dialogs.css')
  const unifiedCss = readSrc('styles/nisoo-unified-v2.css')
  const msgItem = readSrc('components/chat/ChatMessageItem.tsx')
  const chatHeader = readSrc('components/chat/ChatWorkspaceHeader.tsx')
  const rightBoard = readSrc('components/chat/NisooRightBoardPanel.tsx')
  const cmdDialog = readSrc('components/chat/CommandPaletteDialog.tsx')
  const chatPage = readSrc('pages/AssistantChatPage.tsx')
  const brainSync = readSrc('components/BrainSyncPanel.tsx')

  assert.match(dialogsCss, /\.ui-dialog\.nisoo-cmd-dialog[\s\S]*top:\s*clamp\(/)
  assert.match(dialogsCss, /\.nisoo-invite-chat-dialog/)
  assert.match(unifiedCss, /\.nisoo-header-mode-segment/)
  assert.match(unifiedCss, /\.nisoo-msg-more-menu/)
  assert.match(msgItem, /nisoo-msg-more-menu/)
  assert.match(chatHeader, /hideWindowControls/)
  assert.match(chatHeader, /nisoo-header-mode-segment/)
  assert.match(rightBoard, /windowControls/)
  assert.match(cmdDialog, /isMacOSDesktop/)
  assert.match(chatPage, /nisoo-invite-chat-dialog/)
  assert.doesNotMatch(brainSync, /background:\s*['"]#ffffff['"]/i)
})

test('Durable persistence, rolling backup/restore, custom hotkeys, diagnostics, and secondary confirmations hold', () => {
  const sidebar = readSrc('components/chat/NisooUnifiedSidebar.tsx')
  const goals = readSrc('components/chat/NisooGoalsView.tsx')
  const sideChat = readSrc('components/chat/SideChatDrawer.tsx')
  const composerHost = readSrc('components/chat/ChatComposerHost.tsx')
  const storageSec = readSrc('components/settings/SettingsStorageSection.tsx')
  const shortcutsSec = readSrc('components/settings/SettingsShortcutsSection.tsx')
  const appearanceSec = readSrc('components/settings/SettingsAppearanceSection.tsx')
  const partnerAside = readSrc('components/partners/PartnerDetailAside.tsx')
  const settingsModal = readSrc('components/NisooSettingsModal.tsx')
  const mobileRelay = readSrc('components/MobileRelayPairPanel.tsx')
  const bridge = readSrc('lib/desktopBridge.ts')
  const msgItem = readSrc('components/chat/ChatMessageItem.tsx')
  const chatPage = readSrc('pages/AssistantChatPage.tsx')

  // Durable persistence & recovery
  assert.match(goals, /\/api\/v1\/goals/)
  assert.match(sideChat, /\/api\/v1\/companion\/side-chats/)
  assert.match(composerHost, /nisoo:chat-drafts-idx:v1/)
  assert.match(chatPage, /nisoo:active-session:v1/)
  assert.match(chatPage, /\/api\/v1\/companion\/partial-message/)
  assert.match(chatPage, /\/api\/v1\/companion\/ui-preferences/)
  assert.match(msgItem, /nisoo-interrupted-resume-bar/)
  assert.match(storageSec, /\/api\/v1\/system\/backups/)
  assert.match(storageSec, /exportDesktopDiagnostics/)
  assert.match(storageSec, /openDesktopLogsDir/)
  assert.match(shortcutsSec, /setDesktopHotkeys/)
  assert.match(bridge, /set_desktop_hotkeys/)
  assert.match(bridge, /export_diagnostic_bundle/)

  // Secondary confirmation (UiPopconfirm) across all destructive/high-impact actions
  for (const [label, src] of [
    ['NisooUnifiedSidebar', sidebar],
    ['NisooGoalsView', goals],
    ['SideChatDrawer', sideChat],
    ['SettingsStorageSection', storageSec],
    ['SettingsShortcutsSection', shortcutsSec],
    ['SettingsAppearanceSection', appearanceSec],
    ['PartnerDetailAside', partnerAside],
    ['NisooSettingsModal', settingsModal],
    ['MobileRelayPairPanel', mobileRelay],
  ]) {
    assert.match(src, /UiPopconfirm/, `${label} must guard destructive actions with UiPopconfirm`)
  }
})
