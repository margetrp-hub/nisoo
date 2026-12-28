import { UiDropdownMenu, type UiMenuItem } from '@ai-design-system/react';
import { ArrowUpRight, Blocks, Check, MoreHorizontal, Package, Pencil, Play, Plus, Search, Trash2, Upload, UserRound, Volume2 } from 'lucide-react';
import { lazy, Suspense, useEffect, useRef, useState, type ChangeEvent, type FormEvent } from 'react';
import { Button, InfoDialog, Panel, PanelHeading } from '../../components/ui';

const NisooPackDialog = lazy(() => import('../../components/NisooPackDialog').then((m) => ({ default: m.NisooPackDialog })));
const PersonaWorkshopPanel = lazy(() => import('../../components/chat/PersonaWorkshopPanel').then((m) => ({ default: m.PersonaWorkshopPanel })));
const AppearanceModule = lazy(() => import('./AppearanceModule').then((m) => ({ default: m.AppearanceModule })));
const MediaModule = lazy(() => import('./MediaModule').then((m) => ({ default: m.MediaModule })));
import {
  apiRequest,
  collectionItems,
  fetchAuthenticatedAudioUrl,
  type AppearanceLibrary,
  type JsonMap,
  type ModuleData,
} from '../../lib/api';
import {
  asRecord,
  EmptyState,
  enabled,
  filterSuggestions,
  handleSearchEscape,
  itemId,
  MetricRail,
  ModuleShell,
  number,
  PersonaSelector,
  RecordRow,
  RowActions,
  SectionTabs,
  text,
  useSessionState,
  WorkspaceHeader,
  WorkspaceSplit,
  type RenderContext,
} from './shared';

const ROLE_TABS = new Set(['cards', 'appearance', 'voice']);

export function RolesModule({ data, ctx }: { data: ModuleData; ctx: RenderContext }) {
  const people = collectionItems<JsonMap>(data.personas);
  const bindings = collectionItems<JsonMap>(data.personaBindings);
  const profiles = collectionItems<JsonMap>(data.personaProfiles);
  const traits = collectionItems<JsonMap>(data.traits);
  const samples = collectionItems<JsonMap>(data.samples);
  const worldbook = collectionItems<JsonMap>(data.worldbook);
  const sharedWorldbooks = collectionItems<JsonMap>(data.sharedWorldbooks);
  const readinessRoot = asRecord(data.personaReadiness);
  const readinessById = asRecord(readinessRoot.byId);
  const voiceCatalog = asRecord(data.voiceCatalog);
  const geminiVoices = collectionItems<{ id: string; name: string }>(voiceCatalog.geminiVoices);
  const fishVoices = collectionItems<{ id: string; name: string }>(voiceCatalog.fishVoices);
  const grokVoices = collectionItems<{ id: string; name: string }>(voiceCatalog.grokVoices);
  const appearanceLibraries = collectionItems<AppearanceLibrary>(data.appearanceLibraries);
  const appearanceAssignments = asRecord(data.appearanceAssignments);
  const styleState = asRecord(data.stylePresets);
  const stylePresets = collectionItems<JsonMap>(styleState.presets);
  const currentReplyStyle = text(styleState.currentReplyStyle, '');
  const currentReplyStyleDisplay = currentReplyStyle.replace(/\\r\\n|\\n|\\r/g, '\n');

  const [styleBusy, setStyleBusy] = useState(false);
  const [styleNotice, setStyleNotice] = useState('');
  const cardFileInputRef = useRef<HTMLInputElement | null>(null);
  const [cardPreview, setCardPreview] = useState<{
    file: File;
    spec: string;
    specVersion: string;
    worldbookCount: number;
    warnings?: string[];
    persona: { name: string; description?: string; personality?: string; creator?: string };
  } | null>(null);
  const [cardBusy, setCardBusy] = useState(false);
  const [cardNotice, setCardNotice] = useState('');
  const [cardFilter, setCardFilter] = useSessionState('nisoo:mod-roles-q', '');

  // Background (worldbook) filter state
  const [backgroundFilter, setBackgroundFilter] = useState<'all' | 'constant' | 'triggered'>('all');
  const [backgroundSearch, setBackgroundSearch] = useSessionState('nisoo:mod-wb-q', '');
  const [selectedBookId, setSelectedBookId] = useState('');
  const [worldbookBusy, setWorldbookBusy] = useState(false);

  // Workshop modal, Nisoo Pack modal & cross-engine voice editor modal
  const [workshopModal, setWorkshopModal] = useState<{ open: boolean; editPersonaId: string }>({ open: false, editPersonaId: '' });
  const [packDialogOpen, setPackDialogOpen] = useState(false);
  const [voiceModal, setVoiceModal] = useState<{
    personaId: string;
    name: string;
    engine: string;
    geminiVoice: string;
    fishVoice: string;
    grokVoice: string;
    stylePrompt: string;
  } | null>(null);
  const [voiceBusy, setVoiceBusy] = useState(false);
  const [voiceNotice, setVoiceNotice] = useState('');
  const voiceAudioRef = useRef<{ audio: HTMLAudioElement; revoke: () => void } | null>(null);

  const stopVoiceAudition = () => {
    const prev = voiceAudioRef.current;
    if (!prev) return;
    voiceAudioRef.current = null;
    try {
      prev.audio.pause();
    } catch {
      // ignore
    }
    prev.revoke();
  };

  useEffect(() => () => stopVoiceAudition(), []);

  const openPersonaVoiceModal = (personaId: string, name: string) => {
    const r = asRecord(readinessById[personaId]);
    setVoiceNotice('');
    setVoiceModal({
      personaId,
      name,
      engine: text(r.voiceEngine, 'fish'),
      geminiVoice: text(r.geminiVoice, geminiVoices[0]?.id || 'Autonoe'),
      fishVoice: text(r.fishVoice, fishVoices[0]?.id || ''),
      grokVoice: text(r.grokVoice, grokVoices[0]?.id || 'eve'),
      stylePrompt: text(r.stylePrompt, ''),
    });
  };

  const handleAuditionVoice = async (engine: 'gemini' | 'fish' | 'grok' | 'edge') => {
    if (!voiceModal || voiceBusy) return;
    const chosenVoice = engine === 'gemini'
      ? voiceModal.geminiVoice
      : engine === 'fish'
        ? voiceModal.fishVoice
        : engine === 'grok'
          ? voiceModal.grokVoice
          : 'zh-CN-XiaoxiaoNeural';
    const engineLabel = engine === 'gemini' ? 'Gemini' : engine === 'fish' ? 'Fish' : engine === 'grok' ? 'Grok' : 'Edge 免费声线';
    setVoiceBusy(true);
    setVoiceNotice(`正在合成 ${engineLabel} 试听语音…`);
    try {
      stopVoiceAudition();
      const res = await apiRequest<{ ok?: boolean; audioUrl?: string; message?: string }>('/api/v1/voice/tts', {
        method: 'POST',
        body: JSON.stringify({
          personaId: voiceModal.personaId,
          engine,
          voice: chosenVoice,
          stylePrompt: voiceModal.stylePrompt,
          text: `你好呀，我是${voiceModal.name}，现在正在测试${engineLabel}语音音色效果。`,
        }),
      });
      if (res?.ok && res.audioUrl) {
        const handle = await fetchAuthenticatedAudioUrl(res.audioUrl);
        const audio = new Audio(handle.url);
        const entry = { audio, revoke: handle.revoke };
        const cleanup = () => {
          if (voiceAudioRef.current === entry) voiceAudioRef.current = null;
          handle.revoke();
        };
        audio.onended = cleanup;
        audio.onerror = cleanup;
        voiceAudioRef.current = entry;
        await audio.play();
        setVoiceNotice(`已播放 ${engineLabel} 试听（${chosenVoice || '默认声线'}）`);
      } else {
        setVoiceNotice(res?.message || '暂未返回音频，无付费密钥时推荐点击「试听免费声线 (Edge)」。');
      }
    } catch (cause) {
      setVoiceNotice(cause instanceof Error ? cause.message : '试听请求失败');
    } finally {
      setVoiceBusy(false);
    }
  };

  const handleSavePersonaVoice = async (event: FormEvent) => {
    event.preventDefault();
    if (!voiceModal || voiceBusy) return;
    setVoiceBusy(true);
    setVoiceNotice('');
    const activeVoiceId = voiceModal.engine === 'gemini'
      ? voiceModal.geminiVoice
      : voiceModal.engine === 'fish'
        ? voiceModal.fishVoice
        : voiceModal.engine === 'grok'
          ? voiceModal.grokVoice
          : '';
    try {
      await apiRequest('/api/v1/voice/voices', {
        method: 'PUT',
        body: JSON.stringify({
          personaId: voiceModal.personaId,
          engine: voiceModal.engine,
          voiceId: activeVoiceId,
          geminiVoice: voiceModal.geminiVoice,
          fishVoice: voiceModal.fishVoice,
          grokVoice: voiceModal.grokVoice,
          stylePrompt: voiceModal.stylePrompt,
        }),
      });
      setVoiceModal(null);
      ctx.reload();
    } catch (cause) {
      setVoiceNotice(cause instanceof Error ? cause.message : '保存音色失败');
    } finally {
      setVoiceBusy(false);
    }
  };

  const active = ROLE_TABS.has(ctx.tab) ? ctx.tab : 'cards';
  const [advancedPanel, setAdvancedPanel] = useState<'none' | 'personality' | 'worldbook' | 'profiles'>(
    ctx.tab === 'personality' || ctx.tab === 'styles'
      ? 'personality'
      : ctx.tab === 'worldbook'
        ? 'worldbook'
        : ctx.tab === 'profiles' || ctx.tab === 'bindings'
          ? 'profiles'
          : 'none',
  );

  useEffect(() => {
    if (ctx.tab === 'personality' || ctx.tab === 'styles') setAdvancedPanel('personality');
    else if (ctx.tab === 'worldbook') setAdvancedPanel('worldbook');
    else if (ctx.tab === 'profiles' || ctx.tab === 'bindings') setAdvancedPanel('profiles');
  }, [ctx.tab]);

  const activePersona = people.find((persona) => text(persona.id) === ctx.activePersonaId);
  const activePersonaName = text(activePersona?.name, ctx.activePersonaId || '当前角色');
  const activeBook = sharedWorldbooks.find((book) => itemId(book) === selectedBookId) || sharedWorldbooks[0] || null;
  const activeBookId = activeBook ? itemId(activeBook) : '';
  const activeBookEntries = activeBook ? collectionItems<JsonMap>(activeBook.entries) : [];

  const togglePersonaSharedWorldbook = async (personaId: string, bookId: string, shouldLink: boolean) => {
    if (!personaId || !bookId || worldbookBusy) return;
    setWorldbookBusy(true);
    try {
      const currentIds = sharedWorldbooks
        .filter((book) => Array.isArray(book.personaIds) && (book.personaIds as string[]).includes(personaId))
        .map((book) => itemId(book));
      const nextIds = shouldLink
        ? Array.from(new Set([...currentIds, bookId]))
        : currentIds.filter((id) => id !== bookId);
      await apiRequest(`/api/v1/personas/${encodeURIComponent(personaId)}/worldbooks?namespace=default`, {
        method: 'PUT',
        body: JSON.stringify({ worldbookIds: nextIds }),
      });
      ctx.reload();
    } catch (cause) {
      ctx.notify?.(cause instanceof Error ? cause.message : '更新共享世界书关联失败', true);
    } finally {
      setWorldbookBusy(false);
    }
  };

  const assignAppearanceLibrary = async (personaId: string, libraryId: string) => {
    if (!personaId || !libraryId) return;
    await apiRequest(`/api/v1/personas/${encodeURIComponent(personaId)}/appearance-library?namespace=default`, {
      method: 'PUT',
      body: JSON.stringify({ libraryId }),
    });
    ctx.reload();
  };

  async function applyStylePreset(presetId: string, installAsSkill = false) {
    if (styleBusy) return;
    setStyleBusy(true);
    setStyleNotice('');
    try {
      await apiRequest('/api/v1/runtime/style-presets/apply', {
        method: 'POST',
        body: JSON.stringify({ presetId, installAsSkill }),
      });
      setStyleNotice(installAsSkill ? `已切换为「${presetId}」并同步生成可触发 SKILL.md。` : `已切换常驻说话风格为「${presetId}」。`);
      ctx.reload();
    } catch (cause) {
      setStyleNotice(cause instanceof Error ? cause.message : '说话风格应用失败');
    } finally {
      setStyleBusy(false);
    }
  }

  const handleImportCardSelect = async (event: ChangeEvent<HTMLInputElement>) => {
    const file = event.target.files?.[0];
    event.target.value = '';
    if (!file) return;
    setCardBusy(true);
    setCardNotice('');
    try {
      const form = new FormData();
      form.append('file', file);
      const preview = await apiRequest<{
        spec?: string;
        specVersion?: string;
        worldbookCount?: number;
        warnings?: string[];
        persona?: { name?: string; description?: string; personality?: string; creator?: string };
      }>('/api/v1/personas/import-card?preview=1&namespace=default', {
        method: 'POST',
        body: form,
      });
      setCardPreview({
        file,
        spec: preview?.spec || 'chara_card_v3',
        specVersion: preview?.specVersion || '3.0',
        worldbookCount: Number(preview?.worldbookCount || 0),
        warnings: Array.isArray(preview?.warnings) ? preview.warnings : [],
        persona: {
          name: preview?.persona?.name || file.name,
          description: preview?.persona?.description,
          personality: preview?.persona?.personality,
          creator: preview?.persona?.creator,
        },
      });
    } catch (cause) {
      setCardNotice(cause instanceof Error ? cause.message : '导入角色卡失败');
    } finally {
      setCardBusy(false);
    }
  };

  const confirmImportCard = async () => {
    if (!cardPreview || cardBusy) return;
    setCardBusy(true);
    setCardNotice('');
    try {
      const form = new FormData();
      form.append('file', cardPreview.file);
      const imported = await apiRequest<{ worldbookCount?: number }>('/api/v1/personas/import-card?namespace=default', {
        method: 'POST',
        body: form,
      });
      setCardNotice(`已导入「${cardPreview.persona.name}」及 ${imported?.worldbookCount || 0} 条背景设定。`);
      setCardPreview(null);
      ctx.reload();
    } catch (cause) {
      setCardNotice(cause instanceof Error ? cause.message : '导入角色卡失败');
    } finally {
      setCardBusy(false);
    }
  };

  const formatBackgroundPosition = (pos: string) => {
    switch (pos) {
      case 'before_char':
        return '角色设定前';
      case 'after_char':
        return '角色设定后';
      case 'before_example':
        return '示例对话前';
      case 'after_example':
        return '示例对话后';
      default:
        return pos || '角色设定后';
    }
  };

  const filteredWorldbook = worldbook.filter((entry) => {
    const isConstant = Boolean(entry.constant);
    if (backgroundFilter === 'constant' && !isConstant) return false;
    if (backgroundFilter === 'triggered' && isConstant) return false;
    if (backgroundSearch.trim()) {
      const q = backgroundSearch.trim().toLowerCase();
      const hay = `${text(entry.comment, '')} ${text(entry.keys, '')} ${text(entry.content, '')}`.toLowerCase();
      if (!hay.includes(q)) return false;
    }
    return true;
  });

  const cardFilterNorm = cardFilter.trim().toLowerCase();
  const filteredPeople = people.filter(
    (p) =>
      !cardFilterNorm ||
      `${text(p.name, '')} ${itemId(p)} ${text(p.description, '')} ${text(p.tags, '')}`.toLowerCase().includes(cardFilterNorm),
  );

  const readyFullCount = people.filter((p) => Number(asRecord(readinessById[itemId(p)]).readyScore ?? 0) >= 5).length;

  return (
    <ModuleShell accent="rose">
      <WorkspaceHeader
        title="角色"
        badge={
          <span className="ws-header-badge">
            当前值班：{activePersonaName}
          </span>
        }
        actions={
          <>
            <input
              ref={cardFileInputRef}
              type="file"
              accept=".png,.json,image/png,application/json"
              style={{ display: 'none' }}
              onChange={(e) => void handleImportCardSelect(e)}
            />
            <Button variant="ghost" icon={<ArrowUpRight size={14} />} onClick={() => ctx.onNavigate('assets', 'stickers')}>
              素材与生成
            </Button>
            <Button variant="secondary" icon={<Blocks size={15} />} onClick={() => setWorkshopModal({ open: true, editPersonaId: '' })}>
              6 维工坊
            </Button>
            <Button variant="secondary" icon={<Package size={15} />} onClick={() => setPackDialogOpen(true)}>
              Nisoo Pack
            </Button>
            <Button variant="secondary" icon={<Upload size={15} />} disabled={cardBusy} onClick={() => cardFileInputRef.current?.click()}>
              导入 CCv3
            </Button>
            <Button
              variant="primary"
              icon={<Plus size={15} />}
              onClick={() =>
                ctx.openEditor(
                  '新建角色卡',
                  { id: crypto.randomUUID(), namespace: 'default', name: '', description: '', personality: '', scenario: '', systemPrompt: '', enabled: true },
                  '/api/v1/personas',
                  'POST',
                )
              }
            >
              新建角色
            </Button>
          </>
        }
      />

      <MetricRail
        items={[
          { label: '已建角色卡', value: number(people.length), note: `全项闭环就绪 ${number(readyFullCount)} 位` },
          { label: '共享外观库', value: number(appearanceLibraries.length), note: '写实主图 + 二次元锚图' },
          { label: '特质 / 对话样本', value: `${number(traits.length)} / ${number(samples.length)}`, note: `${activePersonaName} 专属` },
          { label: '世界书 / 运行档案', value: `${number(sharedWorldbooks.length + worldbook.length)} / ${number(profiles.length)}`, note: '按需常驻与会话分流' },
        ]}
      />

      <SectionTabs
        label="角色模块"
        active={active}
        onChange={ctx.setTab}
        tabs={[
          { id: 'cards', label: '角色卡', count: people.length },
          { id: 'appearance', label: '外观', count: appearanceLibraries.length },
          { id: 'voice', label: '声音', count: people.length },
        ]}
      />

      {active === 'cards' ? (
        <Panel accent="rose">
          <PanelHeading title="全部角色卡" />
          {cardNotice ? <p className="module-inline-note" style={{ marginBottom: 10 }}>{cardNotice}</p> : null}
          {people.length > 6 ? (
            <label className="module-filter-bar">
              <Search size={14} aria-hidden="true" />
              <input
                type="search"
                value={cardFilter}
                onChange={(e) => setCardFilter(e.target.value)}
                onKeyDown={(e) => handleSearchEscape(e, () => setCardFilter(''))}
                placeholder={`筛选 ${people.length} 位角色（姓名 / ID / 简介 / 标签）…`}
                aria-label="筛选角色卡"
              />
            </label>
          ) : null}
          <div className="persona-modern-grid">
            {filteredPeople.map((persona) => {
              const pid = itemId(persona);
              const runtimeProfileRow = profiles.find((row) => text(row.personaId, '') === pid);
              const runtimeProfile = asRecord(runtimeProfileRow?.profile);
              return (
                <PersonaCard
                  key={pid}
                  persona={persona}
                  profile={runtimeProfile}
                  readiness={asRecord(readinessById[pid])}
                  active={pid === ctx.activePersonaId}
                  activeInstanceName={ctx.activeInstanceName}
                  appearanceLibraries={appearanceLibraries}
                  appearanceLibraryId={text(appearanceAssignments[pid], '')}
                  sharedWorldbooks={sharedWorldbooks}
                  worldbookBusy={worldbookBusy}
                  onToggleWorldbook={(bookId, checked) => void togglePersonaSharedWorldbook(pid, bookId, checked)}
                  onAppearanceChange={(libraryId) => void assignAppearanceLibrary(pid, libraryId)}
                  onOpenVisual={() => {
                    ctx.setPersonaId(pid);
                    ctx.setTab('appearance');
                  }}
                  onOpenWorkshop={() => setWorkshopModal({ open: true, editPersonaId: pid })}
                  onEditVoice={() => openPersonaVoiceModal(pid, text(persona.name, pid))}
                  onEditProfile={() =>
                    ctx.openEditor(
                      `编辑运行档案 · ${text(persona.name, pid)}`,
                      runtimeProfile,
                      `/api/v1/personas/runtime-profiles/${encodeURIComponent(pid)}`,
                      'PUT',
                    )
                  }
                  onEdit={() =>
                    ctx.openEditor(
                      `编辑角色卡 · ${text(persona.name)}`,
                      persona,
                      `/api/v1/personas/${encodeURIComponent(pid)}?namespace=default`,
                    )
                  }
                  onExport={() => {
                    window.open(`/api/v1/personas/${encodeURIComponent(pid)}/export-card?format=png&namespace=default`, '_blank');
                  }}
                  onActivate={async () => {
                    try {
                      const targetName = text(persona.name, pid);
                      if (ctx.activeInstanceId) {
                        await apiRequest(`/api/v1/agent-instances/${encodeURIComponent(ctx.activeInstanceId)}`, {
                          method: 'PUT',
                          body: JSON.stringify({ personaId: pid }),
                        });
                        if (ctx.refreshRoot) {
                          await ctx.refreshRoot();
                        } else {
                          ctx.setPersonaId(pid);
                          ctx.reload();
                        }
                        ctx.notify?.(`已将「${ctx.activeInstanceName || ctx.activeInstanceId}」当前角色切换为「${targetName}」。`);
                      } else {
                        await apiRequest('/api/v1/runtime/config', {
                          method: 'PUT',
                          body: JSON.stringify({ activePersonaId: pid }),
                        });
                        if (ctx.refreshRoot) {
                          await ctx.refreshRoot();
                        } else {
                          ctx.setPersonaId(pid);
                          ctx.reload();
                        }
                        ctx.notify?.(`已将默认角色切换为「${targetName}」。`);
                      }
                    } catch (cause) {
                      ctx.notify?.(cause instanceof Error ? cause.message : '切换角色失败', true);
                    }
                  }}
                  onDelete={() =>
                    ctx.remove(`/api/v1/personas/${encodeURIComponent(pid)}?namespace=default`, '确定删除这个角色卡？')
                  }
                />
              );
            })}
          </div>
          {!filteredPeople.length ? (
            <EmptyState
              illustration={people.length ? 'search' : 'empty'}
              text={people.length ? `未匹配到“${cardFilter}”相关角色` : '暂无角色卡'}
              suggestions={filterSuggestions(
                cardFilter,
                people,
                (p) => `${text(p.name, '')} ${itemId(p)} ${text(p.description, '')} ${text(p.tags, '')}`,
                (p) => text(p.name, itemId(p)),
                (label) => setCardFilter(label),
              )}
              onClear={cardFilter ? () => setCardFilter('') : undefined}
            />
          ) : null}

          <InfoDialog
            open={Boolean(cardPreview)}
            onOpenChange={(open) => {
              if (!open) setCardPreview(null);
            }}
            title="预览并导入 CCv3 角色卡"
            description={cardPreview ? `格式 ${cardPreview.spec} (${cardPreview.specVersion}) · 内嵌背景设定 ${cardPreview.worldbookCount} 条` : ''}
          >
            {cardPreview ? (
              <div style={{ display: 'grid', gap: 10 }}>
                <div><strong>角色名：</strong>{cardPreview.persona.name}</div>
                {cardPreview.persona.creator ? <div><strong>作者：</strong>{cardPreview.persona.creator}</div> : null}
                <div><strong>简介：</strong>{cardPreview.persona.description || '无'}</div>
                <div><strong>性格：</strong>{cardPreview.persona.personality || '无'}</div>
                {cardPreview.warnings?.length ? (
                  <p className="module-inline-note">{cardPreview.warnings.join('；')}</p>
                ) : null}
                <div style={{ display: 'flex', justifyContent: 'flex-end', gap: 8, marginTop: 8 }}>
                  <Button variant="ghost" onClick={() => setCardPreview(null)}>取消</Button>
                  <Button variant="primary" disabled={cardBusy} onClick={() => void confirmImportCard()}>确认导入</Button>
                </div>
              </div>
            ) : null}
          </InfoDialog>

          <InfoDialog
            open={workshopModal.open}
            onOpenChange={(open) => {
              if (!open) setWorkshopModal({ open: false, editPersonaId: '' });
            }}
            title={workshopModal.editPersonaId ? `6 维积木工坊 · ${workshopModal.editPersonaId}` : '6 维积木工坊定制新角色'}
            className="dialog-wide"
          >
            <div style={{ width: '100%' }}>
              {workshopModal.open ? (
                <Suspense fallback={null}>
                  <PersonaWorkshopPanel
                    active={workshopModal.open}
                    editPersonaId={workshopModal.editPersonaId}
                    onCloseModal={() => setWorkshopModal({ open: false, editPersonaId: '' })}
                    onActivated={async () => {
                      setWorkshopModal({ open: false, editPersonaId: '' });
                      await ctx.refreshRoot?.();
                      await ctx.reload();
                    }}
                    onSwitchToSimpleForm={() => {
                      setWorkshopModal({ open: false, editPersonaId: '' });
                      ctx.openEditor(
                        '新建角色卡',
                        { id: crypto.randomUUID(), namespace: 'default', name: '', description: '', personality: '', scenario: '', systemPrompt: '', enabled: true },
                        '/api/v1/personas',
                        'POST',
                      );
                    }}
                  />
                </Suspense>
              ) : null}
            </div>
          </InfoDialog>

          <InfoDialog
            open={Boolean(voiceModal)}
            onOpenChange={(open) => {
              if (!open) {
                stopVoiceAudition();
                setVoiceModal(null);
              }
            }}
            title={voiceModal ? `角色音色与试听 · ${voiceModal.name}` : '角色音色配置'}
            className="dialog-md"
          >
            {voiceModal ? (
              <form className="ws-vertical-form" onSubmit={(e) => void handleSavePersonaVoice(e)}>
                <div className="ws-voice-modal-grid">
                  <label>
                    <span>主用语音引擎</span>
                    <select value={voiceModal.engine} onChange={(e) => setVoiceModal({ ...voiceModal, engine: e.target.value })}>
                      <option value="fish">Fish Audio S3-Pro（首选）</option>
                      <option value="gemini">Gemini 3.8 Flash TTS</option>
                      <option value="grok">Grok Voice</option>
                      <option value="edge">Edge 免费合成</option>
                      <option value="auto">智能优先 (Fish → Gemini → Grok → Edge)</option>
                      <option value="openai">独立 OpenAI TTS</option>
                      <option value="browser">浏览器本地朗读</option>
                    </select>
                  </label>
                  <label>
                    <span>Gemini 3.8 女声（备选 & 导演气口通道）</span>
                    <select value={voiceModal.geminiVoice} onChange={(e) => setVoiceModal({ ...voiceModal, geminiVoice: e.target.value })}>
                      {geminiVoices.map((v) => <option key={v.id} value={v.id}>{v.name || v.id}</option>)}
                    </select>
                  </label>
                  <label>
                    <span>Fish 参考音色预设</span>
                    <select
                      value={fishVoices.some((v) => v.id === voiceModal.fishVoice) ? voiceModal.fishVoice : ''}
                      onChange={(e) => {
                        if (e.target.value) setVoiceModal({ ...voiceModal, fishVoice: e.target.value });
                      }}
                    >
                      <option value="">-- 选择预设或右侧手动填入 ID --</option>
                      {fishVoices.map((v) => <option key={v.id} value={v.id}>{v.name || v.id}</option>)}
                    </select>
                  </label>
                  <label>
                    <span>Fish 32 位 Reference ID</span>
                    <input
                      type="text"
                      value={voiceModal.fishVoice}
                      onChange={(e) => setVoiceModal({ ...voiceModal, fishVoice: e.target.value })}
                      placeholder="填写 32 位 Fish Audio reference_id"
                    />
                  </label>
                  <label className="is-full">
                    <span>Grok 兜底音色</span>
                    <select value={voiceModal.grokVoice} onChange={(e) => setVoiceModal({ ...voiceModal, grokVoice: e.target.value })}>
                      {grokVoices.map((v) => <option key={v.id} value={v.id}>{v.name || v.id}</option>)}
                    </select>
                  </label>
                  <label className="is-full">
                    <span>Gemini 口吻与情绪导演提示词（stylePrompt）</span>
                    <textarea
                      rows={3}
                      value={voiceModal.stylePrompt}
                      onChange={(e) => setVoiceModal({ ...voiceModal, stylePrompt: e.target.value })}
                      placeholder="例如：22岁元气邻家甜妹微信语音口吻，带自然笑意与呼吸感…"
                    />
                  </label>
                </div>
                {voiceNotice ? <p className="module-inline-note" style={{ margin: 0 }}>{voiceNotice}</p> : null}
                <div className="ws-voice-modal-footer">
                  <div style={{ display: 'flex', gap: 8, flexWrap: 'wrap' }}>
                    <Button type="button" variant="secondary" icon={<Play size={14} />} disabled={voiceBusy} onClick={() => void handleAuditionVoice('edge')}>试听 Edge (免费)</Button>
                    <Button type="button" variant="secondary" icon={<Play size={14} />} disabled={voiceBusy} onClick={() => void handleAuditionVoice('fish')}>试听 Fish</Button>
                    <Button type="button" variant="secondary" icon={<Play size={14} />} disabled={voiceBusy} onClick={() => void handleAuditionVoice('gemini')}>试听 Gemini</Button>
                  </div>
                  <div style={{ display: 'flex', gap: 8 }}>
                    <Button type="button" variant="ghost" onClick={() => setVoiceModal(null)}>取消</Button>
                    <Button type="submit" variant="primary" disabled={voiceBusy}>{voiceBusy ? '保存中…' : '保存音色'}</Button>
                  </div>
                </div>
              </form>
            ) : null}
          </InfoDialog>
        </Panel>
      ) : null}

      {active === 'cards' ? (
        <Panel accent="cyan">
          <PanelHeading
            title="角色详情与进阶配置"
            action={
              <div className="row-actions">
                <Button
                  variant={advancedPanel === 'personality' ? 'primary' : 'secondary'}
                  onClick={() => setAdvancedPanel((cur) => (cur === 'personality' ? 'none' : 'personality'))}
                >
                  性格与样本（{traits.length + samples.length}）
                </Button>
                <Button
                  variant={advancedPanel === 'worldbook' ? 'primary' : 'secondary'}
                  onClick={() => setAdvancedPanel((cur) => (cur === 'worldbook' ? 'none' : 'worldbook'))}
                >
                  世界书与背景（{sharedWorldbooks.length + worldbook.length}）
                </Button>
                <Button
                  variant={advancedPanel === 'profiles' ? 'primary' : 'secondary'}
                  onClick={() => setAdvancedPanel((cur) => (cur === 'profiles' ? 'none' : 'profiles'))}
                >
                  绑定与运行档案（{bindings.length + profiles.length}）
                </Button>
              </div>
            }
          />
          {advancedPanel === 'none' ? (
            <p className="module-inline-note">
              点击上方任一进阶区即可展开对应编辑面板；日常切换角色、改人设、配外观与试听音色可直接在卡片或顶部页签完成。
            </p>
          ) : null}
        </Panel>
      ) : null}

      {active === 'cards' && advancedPanel === 'personality' ? (
        <>
          <div className="ws-toolbar">
            <PersonaSelector data={data} ctx={ctx} />
            {currentReplyStyle ? <span className="ws-tag is-accent">当前风格底色已生效</span> : null}
          </div>

          <WorkspaceSplit
            ratio="wide"
            primary={
              <>
                <Panel accent="rose">
                  <PanelHeading
                    title={`${activePersonaName} · 场景对话样本`}
                    action={
                      <Button
                        variant="primary"
                        icon={<Plus size={15} />}
                        onClick={() =>
                          ctx.openEditor(
                            '新增场景对话样本',
                            { id: crypto.randomUUID(), sceneTags: [], relationshipStage: '', emotion: '', context: '', candidateReplies: [], forbiddenExpressions: [], source: '', weight: 1, enabled: true },
                            `/api/v1/personas/${encodeURIComponent(ctx.activePersonaId)}/samples?namespace=default`,
                            'POST',
                          )
                        }
                      >
                        新增样本
                      </Button>
                    }
                  />
                  <div className="module-record-list">
                    {samples.map((sample) => (
                      <RecordRow
                        key={itemId(sample)}
                        item={sample}
                        title={text(sample.sceneTags, itemId(sample))}
                        icon="message"
                        detail={text(sample.context, '无场景上下文')}
                        meta={[`关系 ${text(sample.relationshipStage, '不限')}`, `情绪 ${text(sample.emotion, '不限')}`, `权重 ${text(sample.weight, '1')}`]}
                        actions={
                          <>
                            <Button
                              variant="ghost"
                              icon={<Pencil size={14} />}
                              onClick={() =>
                                ctx.openEditor(
                                  '编辑人格样本',
                                  sample,
                                  `/api/v1/personas/${encodeURIComponent(ctx.activePersonaId)}/samples/${encodeURIComponent(itemId(sample))}?namespace=default`,
                                )
                              }
                            >
                              编辑
                            </Button>
                            <Button
                              variant="ghost"
                              onClick={() =>
                                ctx.toggle(
                                  `/api/v1/personas/${encodeURIComponent(ctx.activePersonaId)}/samples/${encodeURIComponent(itemId(sample))}?namespace=default`,
                                  enabled(sample.enabled),
                                )
                              }
                            >
                              {enabled(sample.enabled) ? '停用' : '启用'}
                            </Button>
                          </>
                        }
                      />
                    ))}
                  </div>
                  {!samples.length ? <EmptyState text="暂无场景对话样本。" /> : null}
                </Panel>

                <Panel accent="cyan">
                  <PanelHeading
                    title={`${activePersonaName} · 人格特质图谱`}
                    action={
                      <Button
                        variant="secondary"
                        icon={<Plus size={15} />}
                        onClick={() =>
                          ctx.openEditor(
                            '新增人格特质',
                            { id: crypto.randomUUID(), name: '', description: '', triggers: ['*'], supports: [], conflicts: [], source: '', weight: 1, enabled: true },
                            `/api/v1/personas/${encodeURIComponent(ctx.activePersonaId)}/traits?namespace=default`,
                            'POST',
                          )
                        }
                      >
                        新增特质
                      </Button>
                    }
                  />
                  <div className="module-record-list">
                    {traits.map((trait) => (
                      <RecordRow
                        key={itemId(trait)}
                        item={trait}
                        title={text(trait.name, itemId(trait))}
                        icon="sparkles"
                        detail={text(trait.description, '无行为描述')}
                        meta={[`触发 ${text(trait.triggers, '无')}`, `权重 ${text(trait.weight, '1')}`, `支持 ${text(trait.supports, '无')}`]}
                        actions={
                          <>
                            <Button
                              variant="ghost"
                              icon={<Pencil size={14} />}
                              onClick={() =>
                                ctx.openEditor(
                                  '编辑人格特质',
                                  trait,
                                  `/api/v1/personas/${encodeURIComponent(ctx.activePersonaId)}/traits/${encodeURIComponent(itemId(trait))}?namespace=default`,
                                )
                              }
                            >
                              编辑
                            </Button>
                            <Button
                              variant="ghost"
                              onClick={() =>
                                ctx.toggle(
                                  `/api/v1/personas/${encodeURIComponent(ctx.activePersonaId)}/traits/${encodeURIComponent(itemId(trait))}?namespace=default`,
                                  enabled(trait.enabled),
                                )
                              }
                            >
                              {enabled(trait.enabled) ? '停用' : '启用'}
                            </Button>
                          </>
                        }
                      />
                    ))}
                  </div>
                  {!traits.length ? <EmptyState text="暂无人格特质。" /> : null}
                </Panel>
              </>
            }
            aside={
              <Panel accent="amber">
                <PanelHeading
                  title="全局常驻说话风格"
                  action={
                    <Button
                      variant="secondary"
                      icon={<Pencil size={14} />}
                      onClick={() => ctx.openEditor('自定义常驻说话风格', { customPrompt: currentReplyStyle }, '/api/v1/runtime/style-presets/apply', 'POST')}
                    >
                      自定义
                    </Button>
                  }
                />
                {styleNotice ? <p className="module-inline-note">{styleNotice}</p> : null}
                {currentReplyStyle ? (
                  <div className="module-style-current">
                    <span className="module-style-current-label">当前生效</span>
                    <p className="module-inline-note module-style-current-value">{currentReplyStyleDisplay}</p>
                  </div>
                ) : null}
                <div className="module-record-list">
                  {stylePresets.map((preset) => (
                    <RecordRow
                      key={itemId(preset)}
                      item={preset}
                      title={`${text(preset.name, itemId(preset))}${preset.active ? '（生效中）' : ''}`}
                      icon="sparkles"
                      detail={`${text(preset.tagline, '')}${text(preset.exampleReply) ? ' ｜ ' + text(preset.exampleReply) : ''}`}
                      meta={[`适用 ${text(preset.bestFor, '通用')}`]}
                      actions={
                        <>
                          <Button variant={preset.active ? 'secondary' : 'primary'} disabled={styleBusy} onClick={() => void applyStylePreset(itemId(preset), false)}>
                            {preset.active ? '已激活' : '启用'}
                          </Button>
                          <Button variant="ghost" disabled={styleBusy} onClick={() => void applyStylePreset(itemId(preset), true)}>
                            导出技能
                          </Button>
                        </>
                      }
                    />
                  ))}
                  {!stylePresets.length ? <EmptyState text="暂无内置说话风格预设。" /> : null}
                </div>
              </Panel>
            }
          />
        </>
      ) : null}

      {active === 'cards' && advancedPanel === 'worldbook' ? (
        <>
          <WorkspaceSplit
            ratio="balanced"
            primary={
              <Panel accent="cyan">
                <PanelHeading
                  title="共享世界书书架"
                  action={
                    <Button
                      variant="primary"
                      icon={<Plus size={15} />}
                      onClick={() =>
                        ctx.openEditor(
                          '新建共享世界书',
                          { id: crypto.randomUUID(), name: '', description: '', enabled: true, priority: 80, personaIds: [] },
                          '/api/v1/worldbooks?namespace=default',
                          'POST',
                        )
                      }
                    >
                      新建世界书
                    </Button>
                  }
                />
                <div className="module-record-list">
                  {sharedWorldbooks.map((book) => {
                    const bid = itemId(book);
                    const linkedPIDs = Array.isArray(book.personaIds) ? (book.personaIds as string[]) : [];
                    const isSelected = bid === activeBookId;
                    return (
                      <div key={bid} className={`ws-worldbook-item${isSelected ? ' is-selected' : ''}`}>
                        <RecordRow
                          item={book}
                          title={`${text(book.name, bid)}（${linkedPIDs.length} 角色 · ${number(Number(book.entryCount || 0))} 词条）`}
                          icon="book"
                          detail={text(book.description, '无描述')}
                          meta={[`优先级 ${text(book.priority, '50')}`]}
                          actions={
                            <>
                              <Button variant={isSelected ? 'primary' : 'secondary'} onClick={() => setSelectedBookId(bid)}>
                                {isSelected ? '正在编辑' : '查看词条'}
                              </Button>
                              <Button
                                variant="ghost"
                                icon={<Pencil size={14} />}
                                onClick={() => ctx.openEditor(`编辑世界书 · ${text(book.name)}`, book, `/api/v1/worldbooks/${encodeURIComponent(bid)}?namespace=default`)}
                              >
                                编辑
                              </Button>
                              <Button
                                variant="ghost"
                                onClick={() => ctx.toggle(`/api/v1/worldbooks/${encodeURIComponent(bid)}?namespace=default`, enabled(book.enabled))}
                              >
                                {enabled(book.enabled) ? '停用' : '启用'}
                              </Button>
                              <Button
                                variant="ghost"
                                icon={<Trash2 size={14} />}
                                aria-label={`删除世界书 ${text(book.name, bid)}`}
                                onClick={() => ctx.remove(`/api/v1/worldbooks/${encodeURIComponent(bid)}?namespace=default`, '确定删除整本共享世界书及其词条？')}
                              />
                            </>
                          }
                        />
                        <div className="ws-scene-scope-bar">
                          <span>关联角色：</span>
                          {people.map((p) => {
                            const pid = itemId(p);
                            const checked = linkedPIDs.includes(pid);
                            return (
                              <label key={pid} className={`ws-scope-chip${checked ? ' is-active' : ''}`}>
                                <input
                                  type="checkbox"
                                  checked={checked}
                                  disabled={worldbookBusy}
                                  onChange={(e) => void togglePersonaSharedWorldbook(pid, bid, e.target.checked)}
                                />
                                <span>{text(p.name, pid)}</span>
                              </label>
                            );
                          })}
                        </div>
                      </div>
                    );
                  })}
                </div>
                {!sharedWorldbooks.length ? <EmptyState text="暂无共享世界书。" /> : null}
              </Panel>
            }
            aside={
              <Panel accent="cyan">
                <PanelHeading
                  title={activeBook ? `《${text(activeBook.name, activeBookId)}》词条` : '世界书词条'}
                  action={
                    activeBook ? (
                      <Button
                        variant="primary"
                        icon={<Plus size={15} />}
                        onClick={() =>
                          ctx.openEditor(
                            '新增共享世界书词条',
                            { id: crypto.randomUUID(), comment: '', keys: [], secondaryKeys: [], content: '', priority: 90, insertionOrder: 0, tokenBudget: null, enabled: true, constant: true, selective: false, position: 'after_char' },
                            `/api/v1/worldbooks/${encodeURIComponent(activeBookId)}/entries?namespace=default`,
                            'POST',
                          )
                        }
                      >
                        新增词条
                      </Button>
                    ) : null
                  }
                />
                {activeBook ? (
                  <>
                    <div className="module-record-list">
                      {activeBookEntries.map((entry) => (
                        <RecordRow
                          key={itemId(entry)}
                          item={entry}
                          title={text(entry.comment, itemId(entry))}
                          icon="book"
                          detail={text(entry.content, '无内容')}
                          meta={[
                            entry.constant ? '常驻注入' : `关键词 ${text(entry.keys, '无')}`,
                            `位置 ${formatBackgroundPosition(text(entry.position, 'after_char'))}`,
                            `优先级 ${text(entry.priority, '90')}`,
                          ]}
                          actions={
                            <>
                              <Button
                                variant="ghost"
                                icon={<Pencil size={14} />}
                                onClick={() =>
                                  ctx.openEditor(
                                    '编辑共享词条',
                                    entry,
                                    `/api/v1/worldbooks/${encodeURIComponent(activeBookId)}/entries/${encodeURIComponent(itemId(entry))}?namespace=default`,
                                  )
                                }
                              >
                                编辑
                              </Button>
                              <Button
                                variant="ghost"
                                onClick={() =>
                                  ctx.toggle(
                                    `/api/v1/worldbooks/${encodeURIComponent(activeBookId)}/entries/${encodeURIComponent(itemId(entry))}?namespace=default`,
                                    enabled(entry.enabled),
                                  )
                                }
                              >
                                {enabled(entry.enabled) ? '停用' : '启用'}
                              </Button>
                              <Button
                                variant="ghost"
                                icon={<Trash2 size={14} />}
                                aria-label="删除共享词条"
                                onClick={() =>
                                  ctx.remove(
                                    `/api/v1/worldbooks/${encodeURIComponent(activeBookId)}/entries/${encodeURIComponent(itemId(entry))}?namespace=default`,
                                    '确定删除这条共享词条？',
                                  )
                                }
                              />
                            </>
                          }
                        />
                      ))}
                    </div>
                    {!activeBookEntries.length ? <EmptyState text="这本世界书下暂无词条，点右上角添加。" /> : null}
                  </>
                ) : (
                  <EmptyState text="请在左侧选择或新建一本共享世界书。" />
                )}
              </Panel>
            }
          />

          <Panel accent="rose">
            <PanelHeading
              title={`${activePersonaName} · 角色专属独立背景`}
              action={
                <div className="ws-toolbar-group">
                  <PersonaSelector data={data} ctx={ctx} />
                  <Button
                    variant="primary"
                    icon={<Plus size={15} />}
                    onClick={() =>
                      ctx.openEditor(
                        '新增专属背景设定',
                        { id: crypto.randomUUID(), comment: '', keys: [], secondaryKeys: [], content: '', priority: 0, insertionOrder: 0, tokenBudget: null, enabled: true, constant: false, selective: true, position: 'before_char' },
                        `/api/v1/personas/${encodeURIComponent(ctx.activePersonaId)}/worldbook?namespace=default`,
                        'POST',
                      )
                    }
                  >
                    新增专属背景
                  </Button>
                </div>
              }
            />
            <div className="sticker-filter-bar">
              <select value={backgroundFilter} onChange={(e) => setBackgroundFilter(e.target.value as 'all' | 'constant' | 'triggered')} aria-label="筛选背景类型">
                <option value="all">全部背景条目（{worldbook.length}）</option>
                <option value="constant">常驻核心背景（{worldbook.filter((entry) => Boolean(entry.constant)).length}）</option>
                <option value="triggered">关键词触发背景（{worldbook.filter((entry) => !entry.constant).length}）</option>
              </select>
              <label className="module-filter-bar" style={{ marginBottom: 0, flex: 1 }}>
                <Search size={14} aria-hidden="true" />
                <input
                  type="search"
                  value={backgroundSearch}
                  onChange={(e) => setBackgroundSearch(e.target.value)}
                  onKeyDown={(e) => handleSearchEscape(e, () => setBackgroundSearch(''))}
                  placeholder="按标题 / 触发词 / 内容过滤背景…"
                  aria-label="过滤背景设定"
                />
              </label>
            </div>
            <div className="module-record-list">
              {filteredWorldbook.map((entry) => (
                <RecordRow
                  key={itemId(entry)}
                  item={entry}
                  title={text(entry.comment, itemId(entry))}
                  icon="book"
                  detail={text(entry.content, '无内容')}
                  meta={[
                    entry.constant ? '常驻注入' : `关键词 ${text(entry.keys, '无')}`,
                    `位置 ${formatBackgroundPosition(text(entry.position, 'before_char'))}`,
                    `优先级 ${text(entry.priority, '0')}`,
                  ]}
                  actions={
                    <>
                      <Button
                        variant="ghost"
                        icon={<Pencil size={14} />}
                        onClick={() =>
                          ctx.openEditor(
                            '编辑背景设定',
                            entry,
                            `/api/v1/personas/${encodeURIComponent(ctx.activePersonaId)}/worldbook/${encodeURIComponent(itemId(entry))}?namespace=default`,
                          )
                        }
                      >
                        编辑
                      </Button>
                      <Button
                        variant="ghost"
                        onClick={() =>
                          ctx.toggle(
                            `/api/v1/personas/${encodeURIComponent(ctx.activePersonaId)}/worldbook/${encodeURIComponent(itemId(entry))}?namespace=default`,
                            enabled(entry.enabled),
                          )
                        }
                      >
                        {enabled(entry.enabled) ? '停用' : '启用'}
                      </Button>
                      <Button
                        variant="ghost"
                        icon={<Trash2 size={14} />}
                        aria-label="删除背景设定"
                        onClick={() =>
                          ctx.remove(
                            `/api/v1/personas/${encodeURIComponent(ctx.activePersonaId)}/worldbook/${encodeURIComponent(itemId(entry))}?namespace=default`,
                            '确定删除这条背景设定？',
                          )
                        }
                      />
                    </>
                  }
                />
              ))}
            </div>
            {!filteredWorldbook.length ? (
              <EmptyState
                illustration={worldbook.length ? 'search' : 'empty'}
                text={worldbook.length ? '当前筛选条件下没有匹配条目' : '暂无专属背景设定条目'}
                suggestions={filterSuggestions(
                  backgroundSearch,
                  worldbook,
                  (entry) => `${text(entry.comment, '')} ${text(entry.keys, '')} ${text(entry.content, '')}`,
                  (entry) => text(entry.comment, itemId(entry)),
                  (label) => {
                    setBackgroundFilter('all');
                    setBackgroundSearch(label);
                  },
                )}
                onClear={
                  backgroundSearch || backgroundFilter !== 'all'
                    ? () => {
                        setBackgroundFilter('all');
                        setBackgroundSearch('');
                      }
                    : undefined
                }
              />
            ) : null}
          </Panel>
        </>
      ) : null}

      {active === 'cards' && advancedPanel === 'profiles' ? (
        <WorkspaceSplit
          ratio="balanced"
          primary={
            <Panel accent="cyan">
              <PanelHeading title="角色运行档案" />
              <div className="module-record-list">
                {profiles.map((row) => {
                  const pid = text(row.personaId, '');
                  const profile = asRecord(row.profile);
                  return (
                    <RecordRow
                      key={pid || text(row.name)}
                      item={{ ...row, enabled: profile.proactiveEnabled !== false }}
                      title={`${text(row.name, pid)} (${pid})`}
                      icon="user"
                      detail={`聊天模型：${text(profile.chatEndpointId, '沿用默认')} · 任务模型：${text(profile.taskEndpointId, '沿用默认')} · 参与模式：${text(profile.participationMode, '沿用默认')}`}
                      meta={[
                        `搜索模式 ${text(profile.searchMode, '沿用默认')}`,
                        `长度上限 ${text(profile.maxReplyChars, '全局')}`,
                        text(row.updatedAt, '未自定义'),
                      ]}
                      actions={
                        pid ? (
                          <Button
                            variant="ghost"
                            icon={<Pencil size={14} />}
                            onClick={() =>
                              ctx.openEditor(
                                `编辑运行档案 · ${text(row.name, pid)}`,
                                profile,
                                `/api/v1/personas/runtime-profiles/${encodeURIComponent(pid)}`,
                                'PUT',
                              )
                            }
                          >
                            编辑档案
                          </Button>
                        ) : null
                      }
                    />
                  );
                })}
              </div>
              {!profiles.length ? <EmptyState text="暂无角色运行档案。" /> : null}
            </Panel>
          }
          aside={
            <Panel accent="cyan">
              <PanelHeading
                title="会话绑定规则"
                action={
                  <Button
                    variant="primary"
                    icon={<Plus size={15} />}
                    onClick={() =>
                      ctx.openEditor(
                        '新增角色绑定',
                        { id: crypto.randomUUID(), personaId: text(people[0]?.id, ''), transport: '*', transportInstance: '*', conversationRef: '*', priority: 100, enabled: true },
                        '/api/v1/persona-bindings',
                        'POST',
                      )
                    }
                  >
                    新增绑定
                  </Button>
                }
              />
              <div className="module-record-list">
                {bindings.map((binding) => (
                  <RecordRow
                    key={itemId(binding)}
                    item={binding}
                    title={`${text(binding.transport)} / ${text(binding.conversationRef)}`}
                    icon="link"
                    detail={`角色 ${text(people.find((item) => text(item.id) === text(binding.personaId))?.name, text(binding.personaId))}`}
                    meta={[`实例 ${text(binding.transportInstance, '*')}`, `优先级 ${text(binding.priority)}`, text(binding.updatedAt, '未更新')]}
                    actions={
                      <>
                        <Button
                          variant="ghost"
                          icon={<Pencil size={14} />}
                          onClick={() => ctx.openEditor('编辑角色绑定', binding, `/api/v1/persona-bindings/${encodeURIComponent(itemId(binding))}`)}
                        >
                          编辑
                        </Button>
                        <Button
                          variant="ghost"
                          onClick={() => ctx.toggle(`/api/v1/persona-bindings/${encodeURIComponent(itemId(binding))}`, enabled(binding.enabled))}
                        >
                          {enabled(binding.enabled) ? '停用' : '启用'}
                        </Button>
                        <Button
                          variant="ghost"
                          icon={<Trash2 size={14} />}
                          aria-label="删除角色绑定"
                          onClick={() => ctx.remove(`/api/v1/persona-bindings/${encodeURIComponent(itemId(binding))}`, '确定删除这个角色绑定？')}
                        />
                      </>
                    }
                  />
                ))}
              </div>
              {!bindings.length ? <EmptyState text="暂无会话绑定规则。" /> : null}
            </Panel>
          }
        />
      ) : null}

      {active === 'appearance' ? <Suspense fallback={null}><AppearanceModule data={data} ctx={ctx} embedded /></Suspense> : null}
      {active === 'voice' ? <Suspense fallback={null}><MediaModule data={data} ctx={ctx} embeddedSection="voice" /></Suspense> : null}

      {packDialogOpen ? (
        <Suspense fallback={null}>
          <NisooPackDialog
            open={packDialogOpen}
            onOpenChange={setPackDialogOpen}
            personas={people.map((p) => ({ id: itemId(p), name: text(p.name, itemId(p)) }))}
            defaultPersonaId={ctx.activePersonaId}
            onChanged={async () => {
              await ctx.refreshRoot?.();
              ctx.reload();
            }}
          />
        </Suspense>
      ) : null}
    </ModuleShell>
  );
}

export function PersonaCard({
  persona,
  profile,
  readiness,
  active,
  activeInstanceName,
  appearanceLibraries,
  appearanceLibraryId,
  sharedWorldbooks = [],
  worldbookBusy = false,
  onToggleWorldbook,
  onAppearanceChange,
  onOpenVisual,
  onOpenWorkshop,
  onEditVoice,
  onEditProfile,
  onEdit,
  onExport,
  onActivate,
  onDelete,
}: {
  persona: JsonMap;
  profile?: JsonMap;
  readiness?: JsonMap;
  active: boolean;
  activeInstanceName?: string;
  appearanceLibraries: AppearanceLibrary[];
  appearanceLibraryId: string;
  sharedWorldbooks?: JsonMap[];
  worldbookBusy?: boolean;
  onToggleWorldbook?: (bookId: string, checked: boolean) => void;
  onAppearanceChange: (libraryId: string) => void;
  onOpenVisual?: () => void;
  onOpenWorkshop?: () => void;
  onEditVoice?: () => void;
  onEditProfile?: () => void;
  onEdit: () => void;
  onExport?: () => void;
  onActivate: () => void;
  onDelete: () => void;
}) {
  const pid = itemId(persona);
  const appearance = appearanceLibraries.find((library) => library.id === appearanceLibraryId);
  const avatar = text(appearance?.previewUrl, text(persona.avatarDataUri, ''));
  const chatEndpoint = text(profile?.chatEndpointId, '');
  const gemVoice = text(readiness?.geminiVoice, '');
  const fishVoice = text(readiness?.fishVoice, '');
  const readyScore = Number(readiness?.readyScore ?? 0);
  const maxScore = Number(readiness?.maxScore ?? 5);
  const missingHints = Array.isArray(readiness?.missingHints) ? (readiness?.missingHints as string[]) : [];
  const hasPrimaryRef = readiness?.hasPrimaryReference === true;
  const stickerCount = Number(readiness?.stickerCount ?? 0);
  const avatarStateCount = Number(readiness?.avatarStateCount ?? 0);
  const presetVideoCount = Number(readiness?.presetVideoCount ?? 0);
  const presetSongCount = Number(readiness?.presetSongCount ?? 0);
  const voiceBadge = gemVoice
    ? `声线: ${gemVoice}${fishVoice ? ' + Fish' : ''}`
    : text(profile?.ttsEngine, '')
      ? `语音: ${text(profile?.ttsEngine, '')}`
      : '语音: 角色预设';
  const refCount = appearance?.referenceCount ?? 0;
  const linkedBooks = sharedWorldbooks.filter(
    (book) => Array.isArray(book.personaIds) && (book.personaIds as string[]).includes(pid),
  );
  return (
    <article className={`persona-modern-card ${active ? 'is-active' : ''}`}>
      <div className="persona-modern-top">
        <span>{pid}</span>
        <div style={{ display: 'flex', gap: 6, alignItems: 'center' }}>
          {maxScore > 0 && readiness && Object.keys(readiness).length > 0 ? (
            <span
              className="module-pill"
              style={{
                background: readyScore >= 5 ? 'color-mix(in srgb, var(--ui-success, var(--green)) 16%, transparent)' : readyScore >= 4 ? 'color-mix(in srgb, var(--ui-info, var(--cyan)) 14%, transparent)' : 'color-mix(in srgb, var(--ui-warning, var(--amber)) 18%, transparent)',
                color: readyScore >= 5 ? 'var(--ui-success-ink, var(--green))' : readyScore >= 4 ? 'var(--ui-info-ink, var(--cyan))' : 'var(--ui-warning-ink, var(--amber))',
              }}
              title={missingHints.length ? `待完善：${missingHints.join('；')}` : '全项闭环就绪'}
            >
              就绪 {readyScore}/{maxScore}
            </span>
          ) : null}
          {active ? (
            <span className="module-pill">{activeInstanceName ? `值班中 · ${activeInstanceName}` : '当前角色'}</span>
          ) : (
            <span className="module-readonly">候选待命</span>
          )}
        </div>
      </div>
      <div className="persona-modern-identity">
        {avatar ? <img src={avatar} alt="" /> : <span className="persona-modern-avatar"><UserRound size={22} /></span>}
        <div>
          <h3>{text(persona.name, pid)}</h3>
          <p>{text(persona.description, '还没有角色简介')}</p>
        </div>
      </div>
      <div className="persona-badge-row">
        <span className="persona-badge">{chatEndpoint ? `模型: ${chatEndpoint}` : '模型: 沿用默认'}</span>
        <span className="persona-badge">{voiceBadge}</span>
        <span className="persona-badge">{refCount > 0 ? `参考图 ${refCount} 张${hasPrimaryRef ? ' (主图✓)' : ''}` : '暂无参考图'}</span>
        <span className="persona-badge">{linkedBooks.length > 0 ? `世界书 ${linkedBooks.length} 本` : '独立世界观'}</span>
        {readiness && Object.keys(readiness).length > 0 ? (
          <>
            <span className="persona-badge">{stickerCount > 0 ? `表情包 ${stickerCount} 张` : '0 表情包'}</span>
            {avatarStateCount > 0 ? <span className="persona-badge">{`动效 ${avatarStateCount} 态`}</span> : null}
            {presetVideoCount > 0 ? <span className="persona-badge">{`片库 ${presetVideoCount} 条`}</span> : null}
            {presetSongCount > 0 ? <span className="persona-badge">{`歌单 ${presetSongCount} 首`}</span> : null}
          </>
        ) : null}
      </div>
      {missingHints.length > 0 ? (
        <div className="ws-card-hint">
          <span>待完善：{missingHints.slice(0, 2).join(' · ')}</span>
          {!hasPrimaryRef && onOpenVisual ? (
            <button type="button" onClick={onOpenVisual} className="ws-inline-link">
              去外观库补主图
            </button>
          ) : null}
        </div>
      ) : null}
      <div className="persona-modern-meta">
        {text(persona.tags, '无标签')} · {text(persona.personality, '未填性格摘要')}
      </div>
      <label className="persona-appearance-select">
        <span>外观库</span>
        <select value={appearanceLibraryId} onChange={(event) => onAppearanceChange(event.target.value)}>
          {appearanceLibraries.map((library) => (
            <option key={library.id} value={library.id}>
              {library.name || library.id}
            </option>
          ))}
        </select>
      </label>
      {sharedWorldbooks.length && onToggleWorldbook ? (
        <div className="ws-scene-scope-bar">
          <span>世界书：</span>
          {sharedWorldbooks.map((book) => {
            const bid = itemId(book);
            const checked = Array.isArray(book.personaIds) && (book.personaIds as string[]).includes(pid);
            return (
              <label key={bid} className={`ws-scope-chip${checked ? ' is-active' : ''}`}>
                <input type="checkbox" checked={checked} disabled={worldbookBusy} onChange={(e) => onToggleWorldbook(bid, e.target.checked)} />
                <span>{text(book.name, bid)}</span>
              </label>
            );
          })}
        </div>
      ) : null}
      <div className="persona-card-footer">
        <div className="persona-card-footer-primary">
          <Button variant="ghost" icon={<Pencil size={14} />} onClick={onEdit} aria-label="编辑角色" title="编辑人设卡">人设</Button>
          {onEditVoice ? <Button variant="ghost" icon={<Volume2 size={14} />} onClick={onEditVoice} title="配置与试听 Gemini / Fish 音色">音色</Button> : null}
          {onOpenVisual ? <Button variant="ghost" onClick={onOpenVisual} title="切换至外观与场景参考库">外观</Button> : null}
        </div>
        <div className="persona-card-footer-secondary">
          {active ? null : (
            <Button variant="secondary" icon={<Check size={14} />} onClick={onActivate} title={activeInstanceName ? `将「${activeInstanceName}」当前值班角色切换为此角色` : '设为当前角色'}>
              设为当前
            </Button>
          )}
          <UiDropdownMenu
            label="更多角色操作"
            items={[
              ...(onOpenWorkshop ? [{ id: 'workshop', label: '6 维工坊热改' }] : []),
              ...(onEditProfile ? [{ id: 'profile', label: '编辑运行档案' }] : []),
              ...(onExport ? [{ id: 'export', label: '导出 CCv3 PNG 卡' }] : []),
              { id: 'delete', label: '删除角色', danger: true },
            ] as UiMenuItem[]}
            onSelect={(actionId) => {
              if (actionId === 'workshop') onOpenWorkshop?.();
              else if (actionId === 'profile') onEditProfile?.();
              else if (actionId === 'export') onExport?.();
              else if (actionId === 'delete') onDelete();
            }}
            trigger={
              <Button variant="ghost" icon={<MoreHorizontal size={15} />} aria-label={`更多操作 · ${text(persona.name, pid)}`} title="更多操作（工坊 / 档案 / 导出 / 删除）" />
            }
          />
        </div>
      </div>
    </article>
  );
}
