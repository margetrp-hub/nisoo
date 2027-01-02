import { UiTabs } from '@ai-design-system/react';
import {
  Bot,
  Check,
  CheckCircle2,
  ChevronRight,
  Clock,
  Copy,
  Cpu,
  Crown,
  Eye,
  EyeOff,
  Home,
  MessageCircle,
  Pencil,
  Plus,
  RefreshCw,
  RotateCcw,
  Sparkles,
  Terminal,
  UserMinus,
  UserPlus,
  Users,
  X,
  Zap,
} from 'lucide-react';
import { memo, useCallback, useEffect, useMemo, useState, type CSSProperties } from 'react';
import { apiRequest } from '../lib/api';
import {
  attachBot2ApiPlatform,
  defaultBot2ApiGatewayState,
  fetchBot2ApiConfig,
  mergeBot2ApiGatewayState,
  probeBot2ApiGateway,
  saveBot2ApiConfig,
} from '../lib/bot2apiClient';
import { PartnerAvatar, partnerPresenceState } from './PartnerAvatar';
import { NisooSelect, type NisooSelectOption } from './NisooSelect';

import {
  CLI_AGENT_META,
  MEMORY_OPTIONS,
  PERM_OPTIONS,
  SOURCE_LABELS,
  memoryLabel,
  permLabel,
  resolveEntityKind,
  sourceLabel,
  statusCopy,
  toolShortLabel,
  type Bot2ApiGatewayState,
  type Bot2ApiPlatformItem,
  type Bot2ApiProbeResult,
  type DetailTab,
  type MuseBotFormState,
  type NativeCliItem,
  type PartnerBringInCandidate,
  type PartnerCardView,
  type PartnerEngineOption,
  type PartnerSessionThread,
  type PartnerWorkItem,
  type PartnersHubViewProps,
  type PartnersInventory,
} from './partners/partnersTypes';
import { PartnerDetailAside } from './partners/PartnerDetailAside';

export type { PartnerCardView, PartnerWorkItem, PartnersHubViewProps, PartnersInventory };

export const PartnersHubView = memo(function PartnersHubView({
  viewMode = 'roles',
  initialSelectedPartnerId = '',
  onConsumeSelectedPartner,
  activeSessionId = '',
  activePersonaId = '',
  openInviteInitially = false,
  onConsumeInitialInvite,
  onChatWithPartner,
  onOpenPartnerSession,
  onStartParallelSession,
  onOpenAppearance,
  onOpenHomestead,
  onOpenGoals,
  onOpenSettingsSection,
  onPartnersMutated,
}: PartnersHubViewProps) {
  const isAgentsView = viewMode === 'agents';
  const [inventory, setInventory] = useState<PartnersInventory | null>(null);
  const [loading, setLoading] = useState(true);
  const [busyId, setBusyId] = useState('');
  const [notice, setNotice] = useState('');
  const [error, setError] = useState('');

  // Invite drawer state: roles view creates local roles; agents view connects external BOTs / CLI Agents / existing capabilities
  const [inviteOpen, setInviteOpen] = useState(openInviteInitially);
  const [inviteMode, setInviteMode] = useState<'bring_in' | 'create'>(isAgentsView ? 'bring_in' : 'create');
  const [agentOnboardTab, setAgentOnboardTab] = useState<'bot' | 'agent' | 'bring_in'>('bot');
  const [botPreset, setBotPreset] = useState<'bot2api' | 'muse' | 'grok' | 'custom'>('bot2api');

  // bot2api unified multi-bot gateway state (shared via bot2apiClient.ts)
  const [b2aCfg, setB2aCfg] = useState<Bot2ApiGatewayState>(defaultBot2ApiGatewayState);
  const [b2aKeyInput, setB2aKeyInput] = useState('');
  const [showB2aKey, setShowB2aKey] = useState(false);
  const [b2aBusy, setB2aBusy] = useState(false);
  const [b2aProbe, setB2aProbe] = useState<Bot2ApiProbeResult | null>(null);

  // Meta Muse inline config state
  const [museCfg, setMuseCfg] = useState<MuseBotFormState>({
    enabled: false,
    mode: 'responses_api',
    apiBase: 'https://api.meta.ai/v1',
    model: 'nisoo-wonder-1.0',
    credentialRef: 'NISOO_MUSE_API_KEY',
    spaceWebhookUrl: '',
    revision: 0,
    credentialReady: false,
  });
  const [museKeyInput, setMuseKeyInput] = useState('');
  const [showMuseKey, setShowMuseKey] = useState(false);
  const [museBusy, setMuseBusy] = useState(false);

  // Grok Bot / Custom External Bot form state
  const [botName, setBotName] = useState('Grok Bot');
  const [botApiBase, setBotApiBase] = useState('https://api.x.ai/v1');
  const [botModel, setBotModel] = useState('grok-4');
  const [botApiKey, setBotApiKey] = useState('');
  const [showBotKey, setShowBotKey] = useState(false);
  const [botMemScope, setBotMemScope] = useState<'all' | 'project' | 'isolated'>('isolated');
  const [botPerm, setBotPerm] = useState<'readonly' | 'approve' | 'project_write'>('readonly');
  const [botTesting, setBotTesting] = useState(false);
  const [botSaving, setBotSaving] = useState(false);

  // Local CLI Agents scan state
  const [cliItems, setCliItems] = useState<NativeCliItem[]>([]);
  const [cliScanning, setCliScanning] = useState(false);
  const [copiedCmd, setCopiedCmd] = useState('');

  // Local role create form state
  const [inviteName, setInviteName] = useState('');
  const [inviteDesc, setInviteDesc] = useState('');
  const [inviteEngine, setInviteEngine] = useState('');
  const [inviteMemScope, setInviteMemScope] = useState<'all' | 'project' | 'isolated'>('project');
  const [invitePerm, setInvitePerm] = useState<'readonly' | 'approve' | 'project_write'>('approve');
  const [inviteScope, setInviteScope] = useState<'session' | 'promoted'>('session');
  const [inviting, setInviting] = useState(false);

  const [archivedOpen, setArchivedOpen] = useState(false);
  const [selectedId, setSelectedId] = useState<string>(initialSelectedPartnerId);
  const [detailTab, setDetailTab] = useState<DetailTab>('work');

  const applyBotPreset = useCallback((next: 'bot2api' | 'muse' | 'grok' | 'custom') => {
    setBotPreset(next);
    setError('');
    if (next === 'grok') {
      setBotName('Grok Bot');
      setBotApiBase('https://api.x.ai/v1');
      setBotModel('grok-4');
    } else if (next === 'custom') {
      setBotName('');
      setBotApiBase('https://');
      setBotModel('');
    }
  }, []);

  const openAgentOnboard = useCallback((tab: 'bot' | 'agent' | 'bring_in', preset?: 'bot2api' | 'muse' | 'grok' | 'custom') => {
    setInviteMode('bring_in');
    setAgentOnboardTab(tab);
    if (preset) applyBotPreset(preset);
    setInviteOpen(true);
    setError('');
  }, [applyBotPreset]);

  const loadBot2ApiConfig = useCallback(async (signal?: AbortSignal) => {
    try {
      const res = await fetchBot2ApiConfig(signal);
      if (signal?.aborted || !res) return;
      setB2aCfg((prev) => mergeBot2ApiGatewayState(prev, res));
    } catch {
      // keep defaults
    }
  }, []);

  const loadMuseConfig = useCallback(async (signal?: AbortSignal) => {
    try {
      const res = await apiRequest<Partial<MuseBotFormState>>('/api/v1/native-bots/muse', { signal });
      if (signal?.aborted || !res) return;
      setMuseCfg((prev) => ({
        enabled: Boolean(res.enabled),
        mode: res.mode === 'space_webhook' ? 'space_webhook' : 'responses_api',
        apiBase: res.apiBase || prev.apiBase,
        model: res.model || prev.model,
        credentialRef: res.credentialRef || prev.credentialRef,
        spaceWebhookUrl: res.spaceWebhookUrl || '',
        revision: Number(res.revision || 0),
        credentialReady: Boolean(res.credentialReady),
      }));
    } catch {
      // keep defaults
    }
  }, []);

  const loadCliAssistants = useCallback(async (forceScan = false, signal?: AbortSignal) => {
    setCliScanning(true);
    try {
      const res = await apiRequest<{ items?: NativeCliItem[] }>('/api/v1/system/native-assistants', {
        method: forceScan ? 'POST' : 'GET',
        signal,
      });
      if (signal?.aborted) return;
      const order = ['codex', 'claude', 'gemini', 'antigravity'];
      const map = new Map<string, NativeCliItem>();
      for (const item of res?.items || []) {
        if (order.includes(item.id)) map.set(item.id, item);
      }
      setCliItems(order.map((id) => map.get(id) || { id, protocol: 'cli', status: 'missing' }));
      if (forceScan) {
        await apiRequest('/api/v1/token-pool?refresh=1').catch(() => null);
      }
    } catch {
      if (!signal?.aborted) {
        setCliItems([
          { id: 'codex', protocol: 'cli', status: 'missing' },
          { id: 'claude', protocol: 'cli', status: 'missing' },
          { id: 'gemini', protocol: 'cli', status: 'missing' },
          { id: 'antigravity', protocol: 'cli', status: 'missing' },
        ]);
      }
    } finally {
      if (!signal?.aborted) setCliScanning(false);
    }
  }, []);

  useEffect(() => {
    if (!isAgentsView || !inviteOpen) return;
    const ctrl = new AbortController();
    if (agentOnboardTab === 'bot' && botPreset === 'bot2api') {
      void loadBot2ApiConfig(ctrl.signal);
    } else if (agentOnboardTab === 'bot' && botPreset === 'muse') {
      void loadMuseConfig(ctrl.signal);
    } else if (agentOnboardTab === 'agent') {
      void loadCliAssistants(false, ctrl.signal);
    }
    return () => ctrl.abort();
  }, [agentOnboardTab, botPreset, inviteOpen, isAgentsView, loadBot2ApiConfig, loadCliAssistants, loadMuseConfig]);

  useEffect(() => {
    setInviteMode(isAgentsView ? 'bring_in' : 'create');
    setInviteOpen(false);
    setDetailTab('work');
  }, [isAgentsView]);

  useEffect(() => {
    if (initialSelectedPartnerId) {
      setSelectedId(initialSelectedPartnerId);
      setDetailTab('work');
      onConsumeSelectedPartner?.();
    }
  }, [initialSelectedPartnerId, onConsumeSelectedPartner]);

  useEffect(() => {
    if (openInviteInitially) {
      setInviteOpen(true);
      setInviteMode(isAgentsView ? 'bring_in' : 'create');
      onConsumeInitialInvite?.();
    }
  }, [isAgentsView, openInviteInitially, onConsumeInitialInvite]);

  const loadInventory = useCallback(async (signal?: AbortSignal) => {
    try {
      const qs = activeSessionId ? `?sessionId=${encodeURIComponent(activeSessionId)}` : '';
      const data = await apiRequest<PartnersInventory>(`/api/v1/companion/partners${qs}`, { signal });
      if (signal?.aborted) return;
      setInventory(data);
    } catch (err) {
      if (!signal?.aborted) {
        setError(err instanceof Error ? err.message : '加载失败');
      }
    } finally {
      if (!signal?.aborted) setLoading(false);
    }
  }, [activeSessionId]);

  useEffect(() => {
    const ctrl = new AbortController();
    void loadInventory(ctrl.signal);
    return () => ctrl.abort();
  }, [loadInventory]);

  const allPartners = useMemo(() => {
    if (!inventory) return [] as PartnerCardView[];
    const list: PartnerCardView[] = [];
    if (inventory.primary) list.push(inventory.primary);
    list.push(...inventory.promoted, ...inventory.sessionPartners, ...inventory.archived);
    return list;
  }, [inventory]);

  const categorized = useMemo(() => {
    const primaryRole = inventory?.primary && resolveEntityKind(inventory.primary) === 'role' ? inventory.primary : null;
    const promotedRoles = (inventory?.promoted || []).filter((p) => resolveEntityKind(p) === 'role');
    const visitingRoles = (inventory?.sessionPartners || []).filter((p) => resolveEntityKind(p) === 'role');
    const archivedRoles = (inventory?.archived || []).filter((p) => resolveEntityKind(p) === 'role');

    const activeAll = [...(inventory?.promoted || []), ...(inventory?.sessionPartners || [])];
    const agents = activeAll.filter((p) => resolveEntityKind(p) === 'agent');
    const bots = activeAll.filter((p) => resolveEntityKind(p) === 'bot');
    const archivedTools = (inventory?.archived || []).filter((p) => resolveEntityKind(p) !== 'role');

    return { primaryRole, promotedRoles, visitingRoles, archivedRoles, agents, bots, archivedTools };
  }, [inventory]);

  const scopedItems = useMemo(() => {
    if (isAgentsView) {
      return [...categorized.agents, ...categorized.bots, ...categorized.archivedTools];
    }
    const list: PartnerCardView[] = [];
    if (categorized.primaryRole) list.push(categorized.primaryRole);
    list.push(...categorized.promotedRoles, ...categorized.visitingRoles, ...categorized.archivedRoles);
    return list;
  }, [categorized, isAgentsView]);

  const selectedPartner = useMemo(() => {
    const explicit = scopedItems.find((p) => p.id === selectedId);
    if (explicit) return explicit;
    if (!isAgentsView) {
      return scopedItems.find((p) => p.id === activePersonaId) || categorized.primaryRole || scopedItems[0] || null;
    }
    return categorized.agents[0] || categorized.bots[0] || scopedItems[0] || null;
  }, [activePersonaId, categorized.agents, categorized.bots, categorized.primaryRole, isAgentsView, scopedItems, selectedId]);

  const selectedEntityKind = selectedPartner ? resolveEntityKind(selectedPartner) : 'role';
  const selectedIsRole = selectedEntityKind === 'role';
  const effectiveDetailTab: DetailTab =
    !selectedIsRole && (detailTab === 'profile' || detailTab === 'actions') ? 'work' : detailTab;

  const flashNotice = (msg: string) => {
    setError('');
    setNotice(msg);
    window.setTimeout(() => setNotice((cur) => (cur === msg ? '' : cur)), 2800);
  };

  const handleToggleAutoInvite = async () => {
    if (!inventory) return;
    const next = !inventory.autoInviteEnabled;
    setInventory((cur) => (cur ? { ...cur, autoInviteEnabled: next } : cur));
    try {
      await apiRequest('/api/v1/companion/partners/policy', {
        method: 'PUT',
        body: JSON.stringify({ autoInviteEnabled: next }),
      });
      flashNotice(next ? '已开启自动邀请' : '已关闭自动邀请');
    } catch (err) {
      setInventory((cur) => (cur ? { ...cur, autoInviteEnabled: !next } : cur));
      setError(err instanceof Error ? err.message : '保存失败');
    }
  };

  const handleBringIn = async (cand: PartnerBringInCandidate) => {
    setBusyId(cand.key);
    setError('');
    try {
      const res = await apiRequest<{ partner?: { id: string; name: string }; message?: string }>(
        '/api/v1/companion/partners/bring-in',
        {
          method: 'POST',
          body: JSON.stringify({
            name: cand.name,
            sourceKind: cand.sourceKind,
            preferredEngine: cand.preferredEngine,
            memoryScope: cand.memoryScope,
            permissionLevel: cand.permissionLevel,
            resident: false,
          }),
        },
      );
      await loadInventory();
      if (res?.partner?.id) {
        setSelectedId(res.partner.id);
        setDetailTab('governance');
      }
      flashNotice(res?.message || `已带入「${cand.name}」`);
      onPartnersMutated?.();
    } catch (err) {
      setError(err instanceof Error ? err.message : '带入失败');
    } finally {
      setBusyId('');
    }
  };

  const handleSaveBot2Api = async (ev: React.FormEvent) => {
    ev.preventDefault();
    setB2aBusy(true);
    setError('');
    try {
      const updated = await saveBot2ApiConfig({
        baseUrl: b2aCfg.baseUrl,
        credentialRef: b2aCfg.credentialRef,
        apiKey: b2aKeyInput,
        enabled: true,
        syncMuseNativeBot: b2aCfg.syncMuseNativeBot,
      });
      setB2aCfg(updated);
      setB2aKeyInput('');
      flashNotice('已保存 bot2api 网关配置，点下方平台即可一键接入');
      onPartnersMutated?.();
    } catch (err) {
      setError(err instanceof Error ? err.message : '保存 bot2api 网关失败');
    } finally {
      setB2aBusy(false);
    }
  };

  const handleProbeBot2Api = async () => {
    setB2aBusy(true);
    setError('');
    try {
      const res = await probeBot2ApiGateway({
        baseUrl: b2aCfg.baseUrl,
        apiKey: b2aKeyInput,
        credentialRef: b2aCfg.credentialRef,
      });
      setB2aProbe(res);
      if (res.ok) {
        flashNotice(res.reason || 'bot2api 连通正常');
      } else {
        setError(res.reason || 'bot2api 探活失败');
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : 'bot2api 探活失败');
    } finally {
      setB2aBusy(false);
    }
  };

  const handleAttachBot2ApiPlatform = async (spec: Bot2ApiPlatformItem) => {
    setBusyId(`b2a:${spec.platform}`);
    setError('');
    try {
      if (!b2aCfg.enabled) {
        const saved = await saveBot2ApiConfig({
          baseUrl: b2aCfg.baseUrl,
          apiKey: b2aKeyInput,
          credentialRef: b2aCfg.credentialRef,
          enabled: true,
          syncMuseNativeBot: b2aCfg.syncMuseNativeBot,
        });
        setB2aCfg(saved);
        setB2aKeyInput('');
      }
      const res = await attachBot2ApiPlatform({
        platform: spec.platform,
        name: spec.name,
        model: spec.model,
        memoryScope: 'isolated',
        permissionLevel: 'readonly',
      });
      await Promise.all([loadInventory(), loadBot2ApiConfig()]);
      if (res?.partner?.id) {
        setSelectedId(res.partner.id);
        setDetailTab('governance');
      }
      flashNotice(res?.message || `已接入「${spec.name}」`);
      onPartnersMutated?.();
    } catch (err) {
      setError(err instanceof Error ? err.message : `接入 ${spec.name} 失败`);
    } finally {
      setBusyId('');
    }
  };

  const handleSaveAndConnectMuse = async (ev: React.FormEvent) => {
    ev.preventDefault();
    setMuseBusy(true);
    setError('');
    try {
      const payload: Record<string, unknown> = {
        mode: museCfg.mode,
        apiBase: museCfg.apiBase.trim(),
        model: museCfg.model.trim(),
        credentialRef: museCfg.credentialRef.trim() || 'NISOO_MUSE_API_KEY',
        spaceWebhookUrl: museCfg.spaceWebhookUrl.trim(),
        enabled: true,
        revision: museCfg.revision,
      };
      if (museKeyInput.trim()) {
        payload.apiKey = museKeyInput.trim();
      }
      const updated = await apiRequest<Partial<MuseBotFormState>>('/api/v1/native-bots/muse', {
        method: 'PUT',
        body: JSON.stringify(payload),
      });
      setMuseCfg((prev) => ({
        ...prev,
        enabled: Boolean(updated?.enabled ?? true),
        revision: Number(updated?.revision ?? prev.revision + 1),
        credentialReady: Boolean(updated?.credentialReady ?? prev.credentialReady),
      }));
      setMuseKeyInput('');
      const res = await apiRequest<{ partner?: { id: string; name: string }; message?: string }>(
        '/api/v1/companion/partners/bring-in',
        {
          method: 'POST',
          body: JSON.stringify({
            name: 'Meta Muse',
            sourceKind: 'native_bot',
            preferredEngine: 'harness:muse',
            memoryScope: 'isolated',
            permissionLevel: 'readonly',
            resident: false,
          }),
        },
      );
      await loadInventory();
      if (res?.partner?.id) {
        setSelectedId(res.partner.id);
        setDetailTab('governance');
      }
      setInviteOpen(false);
      flashNotice('已保存并接入「Meta Muse」原生 Bot');
      onPartnersMutated?.();
    } catch (err) {
      setError(err instanceof Error ? err.message : '保存 Meta Muse 连接失败');
    } finally {
      setMuseBusy(false);
    }
  };

  const handleProbeMuse = async () => {
    setMuseBusy(true);
    setError('');
    try {
      const res = await apiRequest<{ status?: string; reachable?: boolean; reason?: string }>(
        '/api/v1/native-bots/muse/probe',
        { method: 'POST' },
      );
      if (res.reachable || res.status === 'ready') {
        flashNotice(res.reason || 'Meta Muse 连接探活通过');
      } else {
        setError(res.reason || `探活未就绪：${res.status || 'unknown'}`);
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : '探活失败');
    } finally {
      setMuseBusy(false);
    }
  };

  const handleTestExternalBot = async () => {
    const cleanedBase = botApiBase.trim();
    const cleanedModel = botModel.trim();
    if (!cleanedBase || !cleanedModel) {
      setError('请先填写 API 地址与模型标识');
      return;
    }
    setBotTesting(true);
    setError('');
    try {
      const res = await apiRequest<{ ok?: boolean; message?: string; latencyMs?: number }>('/api/v1/quick-setup/test', {
        method: 'POST',
        body: JSON.stringify({
          providerPreset: botPreset === 'grok' ? 'xai' : 'custom',
          apiBase: cleanedBase,
          apiKey: botApiKey.trim(),
          model: cleanedModel,
        }),
      });
      if (res.ok) {
        flashNotice(res.message || `连通正常 · ${cleanedModel}（${res.latencyMs ?? 0}ms）`);
      } else {
        setError(res.message || '测通失败，请检查地址、模型与 Key');
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : '测通失败');
    } finally {
      setBotTesting(false);
    }
  };

  const handleConnectExternalBot = async (ev: React.FormEvent) => {
    ev.preventDefault();
    const cleanedName = botName.trim();
    const cleanedBase = botApiBase.trim();
    const cleanedModel = botModel.trim();
    if (!cleanedName || !cleanedBase || !cleanedModel) {
      setError('请完整填写 Bot 称呼、API 地址与模型标识');
      return;
    }
    setBotSaving(true);
    setError('');
    try {
      const res = await apiRequest<{ partner?: { id: string; name: string }; message?: string }>(
        '/api/v1/companion/partners/connect-bot',
        {
          method: 'POST',
          body: JSON.stringify({
            name: cleanedName,
            preset: botPreset === 'grok' ? 'grok' : 'custom',
            apiBase: cleanedBase,
            model: cleanedModel,
            apiKey: botApiKey.trim(),
            memoryScope: botMemScope,
            permissionLevel: botPerm,
          }),
        },
      );
      setBotApiKey('');
      setInviteOpen(false);
      await loadInventory();
      if (res?.partner?.id) {
        setSelectedId(res.partner.id);
        setDetailTab('governance');
      }
      flashNotice(res?.message || `已接入外部 BOT「${cleanedName}」`);
      onPartnersMutated?.();
    } catch (err) {
      setError(err instanceof Error ? err.message : '接入外部 BOT 失败');
    } finally {
      setBotSaving(false);
    }
  };

  const handleCopyCliCmd = (cmd: string) => {
    if (navigator.clipboard?.writeText) {
      void navigator.clipboard.writeText(cmd).then(() => {
        setCopiedCmd(cmd);
        window.setTimeout(() => setCopiedCmd((cur) => (cur === cmd ? '' : cur)), 1800);
      });
    }
  };

  const handleBringInCliAgent = async (cliId: string) => {
    const meta = CLI_AGENT_META[cliId] || { shortName: cliId };
    await handleBringIn({
      key: `harness:${cliId}`,
      name: meta.shortName,
      sourceKind: 'subscription',
      preferredEngine: `harness:${cliId}`,
      memoryScope: 'project',
      permissionLevel: 'approve',
      ready: true,
      alreadyAdded: false,
    });
  };

  const handleInviteSubmit = async (ev: React.FormEvent) => {
    ev.preventDefault();
    const name = inviteName.trim();
    if (!name) {
      setError('请填写称呼');
      return;
    }
    setInviting(true);
    setError('');
    try {
      const res = await apiRequest<{ partner: { id: string; name: string } }>(
        '/api/v1/companion/partners/invite',
        {
          method: 'POST',
          body: JSON.stringify({
            name,
            description: inviteDesc.trim(),
            scope: inviteScope,
            sessionId: inviteScope === 'session' ? activeSessionId : '',
            invitedBy: 'user',
            preferredEngine: inviteEngine,
            sourceKind: 'local',
            memoryScope: inviteMemScope,
            permissionLevel: invitePerm,
          }),
        },
      );
      setInviteName('');
      setInviteDesc('');
      setInviteEngine('');
      setInviteOpen(false);
      await loadInventory();
      if (res?.partner?.id) {
        setSelectedId(res.partner.id);
        setDetailTab('governance');
      }
      flashNotice(`已邀请「${name}」`);
      onPartnersMutated?.();
    } catch (err) {
      setError(err instanceof Error ? err.message : '邀请失败');
    } finally {
      setInviting(false);
    }
  };

  const handleUpdateGovernance = async (
    pid: string,
    patch: {
      memoryScope?: string;
      permissionLevel?: string;
      preferredEngine?: string;
      homesteadResident?: boolean;
    },
  ) => {
    setBusyId(pid);
    setError('');
    try {
      const res = await apiRequest<{ message?: string }>(
        `/api/v1/companion/partners/${encodeURIComponent(pid)}/governance`,
        {
          method: 'PUT',
          body: JSON.stringify(patch),
        },
      );
      await loadInventory();
      flashNotice(res?.message || '治理规则已更新');
      onPartnersMutated?.();
    } catch (err) {
      setError(err instanceof Error ? err.message : '更新失败');
    } finally {
      setBusyId('');
    }
  };

  const runPartnerAction = async (
    pid: string,
    action: 'promote' | 'archive' | 'restore' | 'set-primary',
    fallbackMsg: string,
  ) => {
    setBusyId(pid);
    setError('');
    try {
      const res = await apiRequest<{ message?: string }>(`/api/v1/companion/partners/${encodeURIComponent(pid)}/${action}`, {
        method: 'POST',
      });
      await loadInventory();
      flashNotice(res?.message || fallbackMsg);
      onPartnersMutated?.();
    } catch (err) {
      setError(err instanceof Error ? err.message : '操作失败');
    } finally {
      setBusyId('');
    }
  };

  const engineSelectOptions = useMemo<NisooSelectOption[]>(() => {
    const list = inventory?.availableEngines || [
      { value: '', label: '自动调度', group: 'auto', ready: true },
    ];
    const out: NisooSelectOption[] = [];
    for (const o of list.filter((x) => x.group === 'auto')) {
      out.push({ value: o.value, label: o.label });
    }
    for (const o of list.filter((x) => x.group === 'harness')) {
      out.push({ value: o.value, label: o.label, group: '外部代理' });
    }
    for (const o of list.filter((x) => x.group === 'pool')) {
      out.push({ value: o.value, label: o.label, group: '路由组' });
    }
    for (const o of list.filter((x) => x.group === 'model')) {
      out.push({ value: o.value, label: o.label, group: '指定模型' });
    }
    return out;
  }, [inventory?.availableEngines]);

  const renderPartnerRow = (p: PartnerCardView, idx: number) => {
    const active = selectedPartner?.id === p.id;
    const busy = busyId === p.id;
    const kind = resolveEntityKind(p);
    const isRole = kind === 'role';
    return (
      <div key={p.id}>
        {idx > 0 ? <span className="nisoo-settings-divider" /> : null}
        <div
          className={`nisoo-partner-row${active ? ' is-selected' : ''}`}
          style={{ '--stagger': Math.min(idx, 8) } as CSSProperties}
          role="button"
          tabIndex={0}
          onClick={() => setSelectedId(p.id)}
          onKeyDown={(e) => {
            if (e.key === 'Enter' || e.key === ' ') {
              e.preventDefault();
              setSelectedId(p.id);
            }
          }}
        >
          <div className="nisoo-partner-row-left">
            <PartnerAvatar
              id={p.id}
              name={isRole ? p.name : toolShortLabel(p)}
              platform={p.preferredEngine || p.sourceKind || kind}
              account={p.id}
              avatarDataUri={p.avatarDataUri || undefined}
              presence={partnerPresenceState(p)}
              size={42}
            />
            <div className="nisoo-partner-meta">
              <div className="nisoo-partner-name-line">
                <strong>{p.name}</strong>
                {isRole && p.isPrimary ? <span className="nisoo-pill-badge is-ok">主控</span> : null}
                {p.activeTaskCount > 0 ? (
                  <span className="nisoo-tp-tier is-warn tabular-nums">进行中 {p.activeTaskCount}</span>
                ) : null}
              </div>
              <div className="nisoo-partner-stats-line tabular-nums">
                {isRole ? (
                  <>
                    <span><Cpu size={11} style={{ verticalAlign: '-1.5px', marginRight: 3 }} aria-hidden="true" />{p.preferredEngineLabel || '自动调度'}</span>
                    {p.homesteadResident ? (
                      <>
                        <span>·</span>
                        <span>已入住家园</span>
                      </>
                    ) : null}
                  </>
                ) : (
                  <>
                    <span>{memoryLabel(p.memoryScope)}</span>
                    <span>·</span>
                    <span>{permLabel(p.permissionLevel)}</span>
                  </>
                )}
                {(p.threads?.length || p.sessionCount) > 0 ? (
                  <>
                    <span>·</span>
                    <span>{p.threads?.length || p.sessionCount} 个会话</span>
                  </>
                ) : null}
              </div>
            </div>
          </div>

          <div
            className="nisoo-partner-row-actions"
            onClick={(e) => e.stopPropagation()}
          >
            {isRole && p.lifecycleTier === 'session' ? (
              <button
                type="button"
                className="nisoo-soft-pill-sm"
                disabled={busy}
                onClick={() => void runPartnerAction(p.id, 'promote', `「${p.name}」已入住家园`)}
              >
                <Home size={12.5} /> 常驻
              </button>
            ) : null}
            {p.lifecycleTier === 'archived' ? (
              <button
                type="button"
                className="nisoo-soft-pill-sm"
                disabled={busy}
                onClick={() => void runPartnerAction(p.id, 'restore', `已恢复「${p.name}」`)}
              >
                <RotateCcw size={12.5} /> {isRole ? '请回' : '恢复'}
              </button>
            ) : isRole ? (
              <button
                type="button"
                className="nisoo-soft-pill-sm"
                disabled={busy}
                onClick={() => onChatWithPartner(p.id)}
              >
                <MessageCircle size={12.5} /> 对话
              </button>
            ) : (
              <button
                type="button"
                className="nisoo-soft-pill-sm"
                disabled={busy}
                onClick={() => (onStartParallelSession ? onStartParallelSession(p) : onChatWithPartner(p.id))}
              >
                <Plus size={12.5} /> 新活
              </button>
            )}
          </div>
        </div>
      </div>
    );
  };

  const residentCount = inventory?.homesteadResidents.length ?? 0;
  const bringInList = inventory?.bringInCandidates || [];
  const grokQuickCand = useMemo(
    () => bringInList.find((c) => !c.alreadyAdded && c.name.toLowerCase().includes('grok')) || null,
    [bringInList],
  );
  const existingEngineSet = useMemo(() => {
    const s = new Set<string>();
    for (const p of allPartners) {
      if (p.lifecycleTier !== 'archived' && p.preferredEngine) {
        s.add(p.preferredEngine.trim().toLowerCase());
      }
    }
    return s;
  }, [allPartners]);

  return (
    <div className="nisoo-partners-hub">
      <div className="nisoo-partners-main">
        <header className="nisoo-partners-head">
          <div>
            <h1>{isAgentsView ? '代理' : '伙伴'}</h1>
            <p>{isAgentsView ? '本机 Harness · 外部 Bot · 并行工作线程' : '长期懂你的伙伴 · 2.5D · 家园'}</p>
          </div>
          <div className="nisoo-partners-head-ops">
            {!isAgentsView ? (
              <div className="nisoo-partners-autoinvite">
                <span>自动邀请</span>
                <button
                  type="button"
                  role="switch"
                  aria-label="主控自动邀请"
                  aria-checked={Boolean(inventory?.autoInviteEnabled)}
                  className={`nisoo-tp-toggle${inventory?.autoInviteEnabled ? ' is-on' : ''}`}
                  onClick={() => void handleToggleAutoInvite()}
                >
                  <span />
                </button>
              </div>
            ) : null}
            <button
              type="button"
              className={inviteOpen ? 'nisoo-soft-pill-sm' : 'nisoo-primary-pill-sm'}
              aria-expanded={inviteOpen}
              onClick={() => {
                setInviteOpen((v) => !v);
                setInviteMode(isAgentsView ? 'bring_in' : 'create');
                setError('');
              }}
            >
              {inviteOpen ? '收起' : isAgentsView ? <><Plus size={13.5} /> 接入代理</> : <><UserPlus size={13.5} /> 新建伙伴</>}
            </button>
          </div>
        </header>

        {notice ? <div className="nisoo-settings-alert is-ok" role="status">{notice}</div> : null}
        {error ? <div className="nisoo-settings-alert is-err" role="alert">{error}</div> : null}

        {inviteOpen ? (
          <div className="nisoo-settings-card nisoo-partner-invite-form">
            {inviteMode === 'bring_in' ? (
              <div className="nisoo-onboard-body">
                <div className="nisoo-onboard-head">
                  <UiTabs
                    className="nisoo-onboard-tabs-bar"
                    variant="segment"
                    size="sm"
                    hidePanels
                    label="接入类型"
                    value={agentOnboardTab}
                    onValueChange={(next) => setAgentOnboardTab(next as 'bot' | 'agent' | 'bring_in')}
                    items={[
                      { value: 'bot', label: '外部 BOT' },
                      { value: 'agent', label: '执行 Agent' },
                      ...(bringInList.length > 0
                        ? [{ value: 'bring_in', label: '已接能力', badge: bringInList.length }]
                        : []),
                    ]}
                  />
                  <button type="button" className="nisoo-icon-circle-sm" aria-label="关闭" onClick={() => setInviteOpen(false)}>
                    <X size={13} />
                  </button>
                </div>

                {agentOnboardTab === 'bot' ? (
                  <>
                    <div className="nisoo-tp-preset-row" role="group" aria-label="选择外部 BOT 类型">
                      <button
                        type="button"
                        className={`nisoo-tp-preset-pill${botPreset === 'bot2api' ? ' is-active' : ''}`}
                        onClick={() => applyBotPreset('bot2api')}
                      >
                        bot2api 网关（10 平台）
                      </button>
                      <button
                        type="button"
                        className={`nisoo-tp-preset-pill${botPreset === 'muse' ? ' is-active' : ''}`}
                        onClick={() => applyBotPreset('muse')}
                      >
                        Meta Muse
                      </button>
                      <button
                        type="button"
                        className={`nisoo-tp-preset-pill${botPreset === 'grok' ? ' is-active' : ''}`}
                        onClick={() => applyBotPreset('grok')}
                      >
                        Grok Bot
                      </button>
                      <button
                        type="button"
                        className={`nisoo-tp-preset-pill${botPreset === 'custom' ? ' is-active' : ''}`}
                        onClick={() => applyBotPreset('custom')}
                      >
                        自定义外部 Bot
                      </button>
                    </div>

                    {botPreset === 'bot2api' ? (
                      <div className="nisoo-onboard-body">
                        <form className="nisoo-onboard-body" onSubmit={(ev) => void handleSaveBot2Api(ev)} aria-label="配置 bot2api 网关">
                          <div className="nisoo-tp-field-grid">
                            <label className="nisoo-tp-field">
                              <span>bot2api 网关地址</span>
                              <input
                                type="url"
                                value={b2aCfg.baseUrl}
                                onChange={(e) => setB2aCfg((c) => ({ ...c, baseUrl: e.target.value }))}
                                placeholder="http://127.0.0.1:18610 或 Tailscale 地址"
                                required
                              />
                            </label>
                            <label className="nisoo-tp-field">
                              <span>API Key（{b2aCfg.credentialReady ? '已托管，留空保持不变' : '填 sk-b2a-... 或主密钥'}）</span>
                              <div className="nisoo-tp-key-wrap">
                                <input
                                  type={showB2aKey ? 'text' : 'password'}
                                  autoComplete="new-password"
                                  value={b2aKeyInput}
                                  onChange={(e) => setB2aKeyInput(e.target.value)}
                                  placeholder={b2aCfg.credentialReady ? '已配置（留空保持不变）' : 'sk-b2a-...'}
                                />
                                <button
                                  type="button"
                                  className="nisoo-tp-key-eye"
                                  onClick={() => setShowB2aKey((v) => !v)}
                                  aria-label={showB2aKey ? '隐藏密钥' : '显示密钥'}
                                >
                                  {showB2aKey ? <EyeOff size={13} /> : <Eye size={13} />}
                                </button>
                              </div>
                            </label>
                          </div>
                          <div className="nisoo-partner-invite-foot">
                            <span className={`nisoo-pill-badge${(b2aProbe?.ok || (b2aCfg.enabled && b2aCfg.credentialReady)) ? ' is-ok' : ''}`}>
                              {b2aProbe?.ok
                                ? `已连通${b2aProbe.totalAccounts ? ` · ${b2aProbe.totalAccounts} 账号` : ''}`
                                : b2aCfg.enabled && b2aCfg.credentialReady
                                  ? '网关已启用'
                                  : '待配置'}
                            </span>
                            <div className="nisoo-tp-form-btns">
                              <button type="button" className="nisoo-soft-pill-sm" disabled={b2aBusy} onClick={() => void handleProbeBot2Api()}>
                                {b2aBusy ? '检测中…' : '测通并发现'}
                              </button>
                              <button type="submit" className="nisoo-primary-pill-sm" disabled={b2aBusy}>
                                {b2aBusy ? '保存中…' : '保存网关'}
                              </button>
                            </div>
                          </div>
                        </form>

                        {b2aCfg.platforms.length > 0 ? (
                          <div className="nisoo-b2a-grid" aria-label="bot2api 可接入平台">
                            {b2aCfg.platforms.map((spec, idx) => {
                              const liveCount = b2aProbe?.platformCounts?.[spec.platform];
                              return (
                                <div
                                  key={spec.platform}
                                  className="nisoo-b2a-item"
                                  style={{ '--stagger': Math.min(idx, 8) } as CSSProperties}
                                >
                                  <div className="nisoo-b2a-item-copy">
                                    <div className="nisoo-b2a-item-head">
                                      <strong>{spec.name}</strong>
                                      <span className="nisoo-pill-badge">{spec.model}</span>
                                      {typeof liveCount === 'number' && liveCount > 0 ? (
                                        <span className="nisoo-pill-badge is-ok">{liveCount} 账号</span>
                                      ) : null}
                                    </div>
                                    <small>{spec.summary}</small>
                                  </div>
                                  <button
                                    type="button"
                                    className={spec.alreadyAdded ? 'nisoo-soft-pill-sm' : 'nisoo-primary-pill-sm'}
                                    disabled={spec.alreadyAdded || busyId === `b2a:${spec.platform}`}
                                    onClick={() => void handleAttachBot2ApiPlatform(spec)}
                                  >
                                    {spec.alreadyAdded ? <><Check size={12} /> 已接入</> : <><Plus size={12} /> 接入</>}
                                  </button>
                                </div>
                              );
                            })}
                          </div>
                        ) : null}
                      </div>
                    ) : botPreset === 'muse' ? (
                      <form className="nisoo-onboard-body" onSubmit={(ev) => void handleSaveAndConnectMuse(ev)} aria-label="接入 Meta Muse 原生 Bot">
                        <div className="nisoo-tp-preset-row" role="group" aria-label="Muse 连接协议">
                          <button
                            type="button"
                            className={`nisoo-tp-preset-pill${museCfg.mode === 'responses_api' ? ' is-active' : ''}`}
                            onClick={() => setMuseCfg((m) => ({ ...m, mode: 'responses_api' }))}
                          >
                            Responses API（多轮直连）
                          </button>
                          <button
                            type="button"
                            className={`nisoo-tp-preset-pill${museCfg.mode === 'space_webhook' ? ' is-active' : ''}`}
                            onClick={() => setMuseCfg((m) => ({ ...m, mode: 'space_webhook' }))}
                          >
                            Space Webhook（异步回执）
                          </button>
                        </div>

                        <div className="nisoo-tp-field-grid">
                          {museCfg.mode === 'responses_api' ? (
                            <>
                              <label className="nisoo-tp-field">
                                <span>API 地址</span>
                                <input
                                  type="url"
                                  value={museCfg.apiBase}
                                  onChange={(e) => setMuseCfg((m) => ({ ...m, apiBase: e.target.value }))}
                                  placeholder="https://api.meta.ai/v1"
                                  required
                                />
                              </label>
                              <label className="nisoo-tp-field">
                                <span>Bot 模型标识</span>
                                <input
                                  type="text"
                                  value={museCfg.model}
                                  onChange={(e) => setMuseCfg((m) => ({ ...m, model: e.target.value }))}
                                  placeholder="nisoo-wonder-1.0"
                                  required
                                />
                              </label>
                            </>
                          ) : (
                            <label className="nisoo-tp-field is-full">
                              <span>Space Webhook 地址</span>
                              <input
                                type="url"
                                value={museCfg.spaceWebhookUrl}
                                onChange={(e) => setMuseCfg((m) => ({ ...m, spaceWebhookUrl: e.target.value }))}
                                placeholder="https://..."
                                required
                              />
                            </label>
                          )}

                          <label className="nisoo-tp-field is-full">
                            <span>Meta Muse API Key（安全写入本机保险柜；{museCfg.credentialReady ? '留空沿用已有密钥' : '首次必填'}）</span>
                            <div className="nisoo-tp-key-wrap">
                              <input
                                type={showMuseKey ? 'text' : 'password'}
                                autoComplete="new-password"
                                value={museKeyInput}
                                onChange={(e) => setMuseKeyInput(e.target.value)}
                                placeholder={museCfg.credentialReady ? '已配置（留空保持不变，输入新值可覆盖）' : '粘贴 Muse Bot 密钥…'}
                              />
                              <button
                                type="button"
                                className="nisoo-tp-key-eye"
                                onClick={() => setShowMuseKey((v) => !v)}
                                aria-label={showMuseKey ? '隐藏密钥' : '显示密钥'}
                              >
                                {showMuseKey ? <EyeOff size={13} /> : <Eye size={13} />}
                              </button>
                            </div>
                          </label>
                        </div>

                        <div className="nisoo-partner-invite-foot">
                          <span className={`nisoo-pill-badge${museCfg.credentialReady ? ' is-ok' : ''}`}>
                            {museCfg.credentialReady ? '凭据已就绪' : '待填入密钥'}
                          </span>
                          <div className="nisoo-tp-form-btns">
                            <button type="button" className="nisoo-soft-pill-sm" disabled={museBusy} onClick={() => void handleProbeMuse()}>
                              只读探活
                            </button>
                            <button type="submit" className="nisoo-primary-pill-sm" disabled={museBusy}>
                              {museBusy ? '接入中…' : <><Plus size={12.5} /> 保存并接入 Meta Muse</>}
                            </button>
                          </div>
                        </div>
                      </form>
                    ) : (
                      <form className="nisoo-onboard-body" onSubmit={(ev) => void handleConnectExternalBot(ev)} aria-label="接入外部兼容 Bot">
                        {botPreset === 'grok' && grokQuickCand ? (
                          <div className="nisoo-onboard-shortcut">
                            <div className="nisoo-onboard-shortcut-copy">
                              <strong>检测到已配置的 Grok 通道</strong>
                              <small>{grokQuickCand.detail || grokQuickCand.preferredEngine} · 可直接一键带入，或在下方独立配置专用 Grok Bot</small>
                            </div>
                            <button
                              type="button"
                              className="nisoo-primary-pill-sm"
                              disabled={busyId === grokQuickCand.key}
                              onClick={() => void handleBringIn(grokQuickCand)}
                            >
                              <Plus size={12} /> 一键直接带入
                            </button>
                          </div>
                        ) : null}

                        <div className="nisoo-tp-field-grid">
                          <label className="nisoo-tp-field">
                            <span>Bot 称呼</span>
                            <input
                              type="text"
                              value={botName}
                              onChange={(e) => setBotName(e.target.value)}
                              placeholder={botPreset === 'grok' ? 'Grok Bot' : '例如：外部调研 Bot'}
                              required
                            />
                          </label>
                          <label className="nisoo-tp-field">
                            <span>模型标识</span>
                            <input
                              type="text"
                              value={botModel}
                              onChange={(e) => setBotModel(e.target.value)}
                              placeholder={botPreset === 'grok' ? 'grok-4' : '例如：gpt-5.4 / grok-4'}
                              required
                            />
                          </label>
                          <label className="nisoo-tp-field is-full">
                            <span>API 地址（OpenAI / Responses 兼容）</span>
                            <input
                              type="url"
                              value={botApiBase}
                              onChange={(e) => setBotApiBase(e.target.value)}
                              placeholder="https://api.x.ai/v1"
                              required
                            />
                          </label>
                          <label className="nisoo-tp-field is-full">
                            <span>API Key（仅用于该 BOT 独立连接，不影响主对话路由池）</span>
                            <div className="nisoo-tp-key-wrap">
                              <input
                                type={showBotKey ? 'text' : 'password'}
                                autoComplete="new-password"
                                value={botApiKey}
                                onChange={(e) => setBotApiKey(e.target.value)}
                                placeholder={botPreset === 'grok' ? 'xai-... 或兼容中转 Key' : 'sk-...（本机 127.0.0.1 可留空）'}
                              />
                              <button
                                type="button"
                                className="nisoo-tp-key-eye"
                                onClick={() => setShowBotKey((v) => !v)}
                                aria-label={showBotKey ? '隐藏密钥' : '显示密钥'}
                              >
                                {showBotKey ? <EyeOff size={13} /> : <Eye size={13} />}
                              </button>
                            </div>
                          </label>
                          <div className="nisoo-tp-field">
                            <span>记忆范围</span>
                            <NisooSelect
                              ariaLabel="外部 Bot 记忆范围"
                              value={botMemScope}
                              onChange={(next) => setBotMemScope(next as 'all' | 'project' | 'isolated')}
                              options={MEMORY_OPTIONS.map((o) => ({ value: o.id, label: o.label }))}
                            />
                          </div>
                          <div className="nisoo-tp-field">
                            <span>执行权限</span>
                            <NisooSelect
                              ariaLabel="外部 Bot 执行权限"
                              value={botPerm}
                              onChange={(next) => setBotPerm(next as 'readonly' | 'approve' | 'project_write')}
                              options={PERM_OPTIONS.map((o) => ({ value: o.id, label: o.label }))}
                            />
                          </div>
                        </div>

                        <div className="nisoo-partner-invite-foot">
                          <span className="nisoo-bringin-sub">独立连接隔离治理 · 随时可在右侧调整权限</span>
                          <div className="nisoo-tp-form-btns">
                            <button
                              type="button"
                              className="nisoo-soft-pill-sm"
                              disabled={botTesting || botSaving}
                              onClick={() => void handleTestExternalBot()}
                            >
                              {botTesting ? '测通中…' : '测通'}
                            </button>
                            <button type="submit" className="nisoo-primary-pill-sm" disabled={botSaving}>
                              {botSaving ? '接入中…' : <><Plus size={12.5} /> 接入 {botPreset === 'grok' ? 'Grok Bot' : '外部 BOT'}</>}
                            </button>
                          </div>
                        </div>
                      </form>
                    )}
                  </>
                ) : agentOnboardTab === 'agent' ? (
                  <div className="nisoo-onboard-body">
                    <div className="nisoo-onboard-head">
                      <span className="nisoo-bringin-sub">自动复用本机已安装的官方订阅 CLI，独立隔离并行线程</span>
                      <button
                        type="button"
                        className="nisoo-soft-pill-sm"
                        disabled={cliScanning}
                        onClick={() => void loadCliAssistants(true)}
                      >
                        <RefreshCw size={12} className={cliScanning ? 'spin' : ''} /> {cliScanning ? '扫描中…' : '重新扫描'}
                      </button>
                    </div>
                    <div className="nisoo-cli-list">
                      {(cliItems.length > 0
                        ? cliItems
                        : [
                            { id: 'codex', protocol: 'cli', status: 'missing' },
                            { id: 'claude', protocol: 'cli', status: 'missing' },
                            { id: 'gemini', protocol: 'cli', status: 'missing' },
                            { id: 'antigravity', protocol: 'cli', status: 'missing' },
                          ]
                      ).map((cli) => {
                        const meta = CLI_AGENT_META[cli.id] || { label: cli.id, shortName: cli.id };
                        const ready = cli.status === 'initialized' || cli.status === 'detected' || cli.status === 'unverified';
                        const added = existingEngineSet.has(`harness:${cli.id}`);
                        const statusText =
                          cli.status === 'initialized'
                            ? '握手通过 · 已就绪'
                            : cli.status === 'detected'
                              ? '已检测到本机 CLI'
                              : cli.status === 'unverified'
                                ? '已安装 · 版本待确认'
                                : '未安装或未在 PATH';
                        return (
                          <div key={cli.id} className="nisoo-cli-row">
                            <div className="nisoo-cli-meta">
                              <span className={`nisoo-cli-dot${ready ? ' is-ok' : ''}`} aria-hidden="true" />
                              <div className="nisoo-cli-copy">
                                <strong>{meta.label}</strong>
                                <small>{statusText}{cli.version ? ` · ${cli.version}` : ''}</small>
                              </div>
                            </div>
                            {ready ? (
                              <button
                                type="button"
                                className={added ? 'nisoo-soft-pill-sm' : 'nisoo-primary-pill-sm'}
                                disabled={added || busyId === `harness:${cli.id}`}
                                onClick={() => void handleBringInCliAgent(cli.id)}
                              >
                                {added ? <><Check size={12} /> 已在列表</> : <><Plus size={12} /> 带入 Agent</>}
                              </button>
                            ) : meta.loginCmd ? (
                              <button
                                type="button"
                                className="nisoo-tp-cmd-btn"
                                onClick={() => handleCopyCliCmd(meta.loginCmd!)}
                                title={`复制终端登录命令：${meta.loginCmd}`}
                              >
                                {copiedCmd === meta.loginCmd ? <Check size={11} /> : <Copy size={11} />}
                                <code>{meta.loginCmd}</code>
                              </button>
                            ) : (
                              <span className="nisoo-pill-badge">未就绪</span>
                            )}
                          </div>
                        );
                      })}
                    </div>
                    {onOpenSettingsSection ? (
                      <div className="nisoo-cli-foot">
                        <span>需要接 Magpie 本地订阅代理或自定义 ACP 端口？</span>
                        <button
                          type="button"
                          className="nisoo-soft-pill-sm"
                          onClick={() => onOpenSettingsSection('accounts')}
                        >
                          前往官方账号设置 <ChevronRight size={12} />
                        </button>
                      </div>
                    ) : null}
                  </div>
                ) : (
                  <div className="nisoo-bringin-list">
                    {bringInList.map((cand) => (
                      <div key={cand.key} className="nisoo-bringin-row">
                        <div className="nisoo-bringin-copy">
                          <div className="nisoo-bringin-meta">
                            <strong>{cand.name}</strong>
                            <span className="nisoo-pill-badge">{sourceLabel(cand.sourceKind)}</span>
                            <span className="nisoo-pill-badge">{memoryLabel(cand.memoryScope)}</span>
                            <span className="nisoo-pill-badge">{permLabel(cand.permissionLevel)}</span>
                          </div>
                          {cand.detail ? <span className="nisoo-bringin-sub">{cand.detail}</span> : null}
                        </div>
                        <button
                          type="button"
                          className={cand.alreadyAdded ? 'nisoo-soft-pill-sm' : 'nisoo-primary-pill-sm'}
                          disabled={cand.alreadyAdded || busyId === cand.key}
                          onClick={() => void handleBringIn(cand)}
                        >
                          {cand.alreadyAdded ? <><Check size={12} /> 已在伙伴</> : <><Plus size={12} /> 带入伙伴</>}
                        </button>
                      </div>
                    ))}
                  </div>
                )}
              </div>
            ) : (
              <>
                <div className="nisoo-partner-invite-foot" style={{ paddingTop: 0 }}>
                  <strong style={{ fontSize: 13 }}>新建本地角色</strong>
                  <button type="button" className="nisoo-icon-circle-sm" aria-label="关闭" onClick={() => setInviteOpen(false)}>
                    <X size={13} />
                  </button>
                </div>
                <form style={{ display: 'flex', flexDirection: 'column', gap: 10 }} onSubmit={(e) => void handleInviteSubmit(e)}>
                  <div className="nisoo-tp-field-grid">
                    <label className="nisoo-tp-field">
                      <span>称呼</span>
                      <input
                        type="text"
                        value={inviteName}
                        onChange={(e) => setInviteName(e.target.value)}
                        placeholder="例如：哈吉米 / 论文搭子"
                        required
                        autoFocus
                      />
                    </label>
                    <div className="nisoo-tp-field">
                      <span>指派引擎</span>
                      <NisooSelect
                        ariaLabel="指派模型或外部代理"
                        value={inviteEngine}
                        onChange={setInviteEngine}
                        options={engineSelectOptions}
                      />
                    </div>
                    <div className="nisoo-tp-field">
                      <span>记忆范围</span>
                      <NisooSelect
                        ariaLabel="记忆范围"
                        value={inviteMemScope}
                        onChange={(next) => setInviteMemScope(next as 'all' | 'project' | 'isolated')}
                        options={MEMORY_OPTIONS.map((o) => ({ value: o.id, label: o.label }))}
                      />
                    </div>
                    <div className="nisoo-tp-field">
                      <span>执行权限</span>
                      <NisooSelect
                        ariaLabel="执行权限"
                        value={invitePerm}
                        onChange={(next) => setInvitePerm(next as 'readonly' | 'approve' | 'project_write')}
                        options={PERM_OPTIONS.map((o) => ({ value: o.id, label: o.label }))}
                      />
                    </div>
                    <label className="nisoo-tp-field is-full">
                      <span>定位（选填）</span>
                      <input
                        type="text"
                        value={inviteDesc}
                        onChange={(e) => setInviteDesc(e.target.value)}
                        placeholder="一句定位"
                      />
                    </label>
                  </div>
                  <div className="nisoo-partner-invite-foot">
                    <UiTabs
                      variant="segment"
                      size="sm"
                      hidePanels
                      label="入住方式"
                      value={inviteScope}
                      onValueChange={(next) => setInviteScope(next as 'session' | 'promoted')}
                      items={[
                        { value: 'session', label: '串门' },
                        { value: 'promoted', label: '常驻家园' },
                      ]}
                    />
                    <div className="nisoo-tp-form-btns">
                      <button type="submit" className="nisoo-primary-pill-sm" disabled={inviting}>
                        {inviting ? '加入中…' : <><Plus size={13} /> 加入</>}
                      </button>
                    </div>
                  </div>
                </form>
              </>
            )}
          </div>
        ) : null}

        {loading ? (
          <div className="nisoo-settings-card">
            <div className="nisoo-tp-empty">读取中…</div>
          </div>
        ) : isAgentsView ? (
          <div className="nisoo-settings-stack">
            {/* Agent 组：自有订阅代码/执行代理 */}
            <div className="nisoo-settings-group-label">Agent · 执行代理（{categorized.agents.length}）</div>
            <section className="nisoo-settings-card nisoo-partner-list-card" aria-label="执行 Agent 列表">
              {categorized.agents.length > 0 ? (
                categorized.agents.map((p, i) => renderPartnerRow(p, i))
              ) : (
                <div className="nisoo-empty-actions">
                  <span>暂无已接入的执行 Agent（Codex / Claude Code / Gemini CLI）</span>
                  <div className="nisoo-empty-btns">
                    <button type="button" className="nisoo-soft-pill-sm" onClick={() => openAgentOnboard('agent')}>
                      <Terminal size={12.5} /> 接入执行 Agent
                    </button>
                  </div>
                </div>
              )}
            </section>

            {/* BOT 组：外部独立 Bot */}
            <div className="nisoo-settings-group-label">BOT · 外部 Bot（{categorized.bots.length}）</div>
            <section className="nisoo-settings-card nisoo-partner-list-card" aria-label="外部 BOT 列表">
              {categorized.bots.length > 0 ? (
                categorized.bots.map((p, i) => renderPartnerRow(p, i))
              ) : (
                <div className="nisoo-empty-actions">
                  <span>暂无已接入的外部 BOT（支持 bot2api 10 平台 / Meta Muse / Grok Bot）</span>
                  <div className="nisoo-empty-btns">
                    <button type="button" className="nisoo-primary-pill-sm" onClick={() => openAgentOnboard('bot', 'bot2api')}>
                      <Plus size={12.5} /> 接入 bot2api
                    </button>
                    <button type="button" className="nisoo-soft-pill-sm" onClick={() => openAgentOnboard('bot', 'muse')}>
                      <Plus size={12.5} /> 接入 Meta Muse
                    </button>
                    <button type="button" className="nisoo-soft-pill-sm" onClick={() => openAgentOnboard('bot', 'grok')}>
                      <Plus size={12.5} /> 接入 Grok Bot
                    </button>
                  </div>
                </div>
              )}
            </section>

            {categorized.archivedTools.length > 0 ? (
              <div>
                <button
                  type="button"
                  className={`nisoo-settings-adv-link${archivedOpen ? ' is-open' : ''}`}
                  aria-expanded={archivedOpen}
                  onClick={() => setArchivedOpen((v) => !v)}
                >
                  <span>已停用（{categorized.archivedTools.length}）</span>
                  <ChevronRight size={14} className="nisoo-settings-adv-chevron" />
                </button>
                {archivedOpen ? (
                  <section className="nisoo-settings-card nisoo-partner-list-card nisoo-settings-adv-panel" aria-label="已停用代理">
                    {categorized.archivedTools.map((p, i) => renderPartnerRow(p, i))}
                  </section>
                ) : null}
              </div>
            ) : null}
          </div>
        ) : (
          <div className="nisoo-settings-stack">
            {/* 1. 主控角色 */}
            {categorized.primaryRole ? (
              <>
                <div className="nisoo-settings-group-label" style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                  <span>主控角色</span>
                  <button
                    type="button"
                    className="nisoo-homestead-entry-btn"
                    onClick={() => onOpenHomestead(categorized.primaryRole!.id)}
                  >
                    <Home size={12.5} />
                    <span>家园（已入住 {residentCount} 位）</span>
                    <ChevronRight size={13} />
                  </button>
                </div>
                <section className="nisoo-settings-card nisoo-partner-list-card" aria-label="当前默认主控角色">
                  {renderPartnerRow(categorized.primaryRole, 0)}
                </section>
              </>
            ) : (
              <>
                <div className="nisoo-settings-group-label">主控角色</div>
                <section className="nisoo-settings-card" aria-label="暂无主控角色">
                  <div className="nisoo-settings-card-row">
                    <div>
                      <strong>尚未加入主控角色</strong>
                      <small>导入本地角色或点右上角新建</small>
                    </div>
                    <button
                      type="button"
                      className="nisoo-primary-pill-sm"
                      onClick={() => {
                        setInviteMode('create');
                        setInviteOpen(true);
                      }}
                    >
                      <UserPlus size={13} /> 新建主控角色
                    </button>
                  </div>
                </section>
              </>
            )}

            {/* 2. 常驻角色 */}
            <div className="nisoo-settings-group-label">常驻 · 已入住家园（{categorized.promotedRoles.length}）</div>
            <section className="nisoo-settings-card nisoo-partner-list-card" aria-label="常驻角色列表">
              {categorized.promotedRoles.length > 0 ? (
                categorized.promotedRoles.map((p, i) => renderPartnerRow(p, i))
              ) : (
                <div className="nisoo-tp-empty">暂无其他常驻角色</div>
              )}
            </section>

            {/* 3. 串门角色 */}
            {categorized.visitingRoles.length > 0 ? (
              <>
                <div className="nisoo-settings-group-label">串门角色（{categorized.visitingRoles.length}）</div>
                <section className="nisoo-settings-card nisoo-partner-list-card" aria-label="串门角色列表">
                  {categorized.visitingRoles.map((p, i) => renderPartnerRow(p, i))}
                </section>
              </>
            ) : null}

            {/* 4. 已送走 */}
            {categorized.archivedRoles.length > 0 ? (
              <div>
                <button
                  type="button"
                  className={`nisoo-settings-adv-link${archivedOpen ? ' is-open' : ''}`}
                  aria-expanded={archivedOpen}
                  onClick={() => setArchivedOpen((v) => !v)}
                >
                  <span>已送走（{categorized.archivedRoles.length}）</span>
                  <ChevronRight size={14} className="nisoo-settings-adv-chevron" />
                </button>
                {archivedOpen ? (
                  <section className="nisoo-settings-card nisoo-partner-list-card nisoo-settings-adv-panel" aria-label="已送走角色">
                    {categorized.archivedRoles.map((p, i) => renderPartnerRow(p, i))}
                  </section>
                ) : null}
              </div>
            ) : null}
          </div>
        )}
      </div>

      {/* Right Detail Pane — tailored cleanly by entityKind (Role vs Agent/BOT) */}
      {selectedPartner ? (
        <PartnerDetailAside
          selectedPartner={selectedPartner}
          selectedEntityKind={selectedEntityKind}
          selectedIsRole={selectedIsRole}
          effectiveDetailTab={effectiveDetailTab}
          setDetailTab={setDetailTab}
          onClose={() => setSelectedId('')}
          busyId={busyId}
          activeSessionId={activeSessionId}
          engineSelectOptions={engineSelectOptions}
          handleUpdateGovernance={handleUpdateGovernance}
          runPartnerAction={runPartnerAction}
          onOpenAppearance={onOpenAppearance}
          onOpenHomestead={onOpenHomestead}
          onChatWithPartner={onChatWithPartner}
          onStartParallelSession={onStartParallelSession}
          onOpenPartnerSession={onOpenPartnerSession}
          onOpenGoals={onOpenGoals}
        />
      ) : null}
    </div>
  );
});
