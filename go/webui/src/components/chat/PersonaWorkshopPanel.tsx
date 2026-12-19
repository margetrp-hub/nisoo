import { createDelayedLoading, findZeroResultSuggestions } from '@ai-design-system/effects';
import { UiEmptyState, UiSkeleton, useToast } from '@ai-design-system/react';
import {
  AlertTriangle,
  Blocks,
  Check,
  ChevronDown,
  ChevronRight,
  ClipboardCopy,
  Code2,
  Download,
  FileJson,
  LoaderCircle,
  MessageSquareQuote,
  Play,
  RefreshCw,
  Save,
  Search,
  SlidersHorizontal,
  Square,
  Upload,
  Volume2,
  Wand2,
  X,
} from 'lucide-react';
import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type FormEvent,
} from 'react';
import { apiRequest, buildClientAuthHeaders, resolveApiUrl, type Persona } from '../../lib/api';
import { useVoiceAudition } from './useVoiceAudition';
import '../../styles/persona-workshop.css';

export type PersonaWorkshopBlueprint = {
  name: string;
  tagline: string;
  personalityPrimaryId: string;
  personalitySecondaryId?: string;
  speechStyleId: string;
  relationshipId: string;
  traitIds: string[];
  voicePresetId: string;
  visualPresetId: string;
  visualLoraId?: string;
  customTraitsNote?: string;
  customVisualNote?: string;
  customCatchphrases?: string[];
  sharedWorldbookIds?: string[];
};

export type WorkshopDimensionItem = {
  id: string;
  label: string;
  tagline?: string;
  description?: string;
  tags?: string[];
  promptFragment?: string;
  conflictsWith?: string[];
  triggers?: string[];
  supports?: string[];
  conflicts?: string[];
  extra?: Record<string, unknown>;
};

export type WorkshopSelectionMode =
  | 'single_plus_contrast'
  | 'single'
  | 'multi_1_3'
  | string;

export type WorkshopDimension = {
  key: string;
  title: string;
  subtitle?: string;
  selectionMode: WorkshopSelectionMode;
  items: WorkshopDimensionItem[];
};

export type WorkshopArchetypePreset = {
  archetypeId: string;
  name: string;
  tagline?: string;
  blueprint: PersonaWorkshopBlueprint;
};

export type WorkshopCatalogResponse = {
  version?: string;
  dimensions: WorkshopDimension[];
  presetsFromArchetypes?: WorkshopArchetypePreset[];
};

export type WorkshopConflict = {
  level: 'warn' | 'error' | string;
  blockA?: string;
  blockB?: string;
  reason: string;
};

export type WorkshopCompiledPersona = {
  name?: string;
  tagline?: string;
  tags?: string[];
  description?: string;
  personality?: string;
  scenario?: string;
  firstMessage?: string;
  systemPrompt?: string;
  postHistory?: string;
  expressionPrompt?: string;
  visualDescription?: string;
  visualOverride?: string;
  voiceHint?: string;
  voicePresetId?: string;
  loraManifestRef?: string;
  catchphrases?: string[];
  maxReplyChars?: number;
  maxReplySentences?: number;
  traitsCount?: number;
  samplesCount?: number;
  worldbooksCount?: number;
  structuredBlockPrompt?: string;
};

export type WorkshopPreviewResponse = {
  ok?: boolean;
  conflicts?: WorkshopConflict[];
  compiled?: WorkshopCompiledPersona;
  blueprint?: PersonaWorkshopBlueprint;
};

export type WorkshopCreateResponse = {
  ok?: boolean;
  personaId?: string;
  persona?: Persona;
  conflicts?: WorkshopConflict[];
  compiled?: WorkshopCompiledPersona;
  blueprint?: PersonaWorkshopBlueprint;
};

export type PersonaWorkshopActivatedPayload = {
  personaId: string;
  persona?: Persona;
  isNew: boolean;
};

type WorkshopBlueprintGetResponse = {
  ok?: boolean;
  personaId?: string;
  inferred?: boolean;
  blueprint?: PersonaWorkshopBlueprint;
  compiled?: WorkshopCompiledPersona;
  conflicts?: WorkshopConflict[];
};

type VoiceTTSPreviewResponse = {
  ok?: boolean;
  audioUrl?: string;
  fallback?: string;
  voicePresetId?: string;
  voice?: string;
  styleHint?: string;
};

type PersonaWorkshopPanelProps = {
  active: boolean;
  editPersonaId?: string;
  importedBlueprint?: PersonaWorkshopBlueprint | null;
  onClearEditMode?: () => void;
  onActivated: (payload: PersonaWorkshopActivatedPayload) => Promise<void> | void;
  onCloseModal: () => void;
  onSwitchToSimpleForm: () => void;
};

const WORKSHOP_TAG_QUICK_FILTERS: Array<{
  id: string;
  label: string;
  keywords: string[];
}> = [
  { id: 'all', label: '全部标签', keywords: [] },
  {
    id: 'queen',
    label: '高冷 / 御姐',
    keywords: ['高冷', '御姐', '女王', '清冷', '大姐姐', '年上', '高岭之花', '浓颜'],
  },
  {
    id: 'loli',
    label: '萝莉 / 甜妹',
    keywords: ['萝莉', '甜萌', '甜妹', '撒娇', '软萌', '双马尾', '粘人', '软糯'],
  },
  {
    id: 'tsun',
    label: '傲娇 / 奶凶',
    keywords: ['傲娇', '奶凶', '毒舌心软', '嘴硬', '冤家', '双标', '好胜'],
  },
  {
    id: 'dark',
    label: '腹黑 / 病娇 / 小恶魔',
    keywords: ['腹黑', '病娇', '小恶魔', '占有欲', '偏执', '天然黑', '吃醋', '独占'],
  },
  {
    id: 'gentle',
    label: '温柔 / 治愈',
    keywords: ['温柔', '治愈', '森系', '知性', '陪伴', '共情'],
  },
  {
    id: 'shy',
    label: '社恐 / 呆萌',
    keywords: ['社恐', '宅女', '呆萌', '慢热', '慵懒', '反差萌'],
  },
  {
    id: 'boy',
    label: '少年 / 男主',
    keywords: ['男', '少年', '忠犬', '直球', '清隽'],
  },
];

function readExtraString(item: WorkshopDimensionItem | undefined, key: string): string {
  if (!item?.extra) return '';
  const val = item.extra[key];
  return typeof val === 'string' ? val.trim() : '';
}

function readExtraNumber(item: WorkshopDimensionItem | undefined, key: string): number | null {
  if (!item?.extra) return null;
  const val = item.extra[key];
  return typeof val === 'number' && Number.isFinite(val) ? val : null;
}

function readExtraStringArray(item: WorkshopDimensionItem | undefined, key: string): string[] {
  if (!item?.extra) return [];
  const val = item.extra[key];
  if (!Array.isArray(val)) return [];
  return val.filter((entry): entry is string => typeof entry === 'string' && entry.trim().length > 0);
}

function parseCatchphraseText(raw: string): string[] {
  return raw
    .split(/[\n,，、;；]+/)
    .map((s) => s.trim())
    .filter(Boolean)
    .slice(0, 8);
}

function buildInitialBlueprint(catalog: WorkshopCatalogResponse): PersonaWorkshopBlueprint {
  const byKey = new Map<string, WorkshopDimension>();
  for (const dim of catalog.dimensions || []) {
    byKey.set(dim.key, dim);
  }
  const firstId = (key: string) => byKey.get(key)?.items?.[0]?.id || '';
  const traitItems = byKey.get('traits')?.items || [];
  const defaultTraits = traitItems.slice(0, Math.min(2, traitItems.length)).map((t) => t.id);
  const visualFirst = byKey.get('visualPreset')?.items?.[0];
  const defaultLoraId = readExtraString(visualFirst, 'loraId');

  return {
    name: '',
    tagline: '',
    personalityPrimaryId: firstId('personality'),
    personalitySecondaryId: '',
    speechStyleId: firstId('speechStyle'),
    relationshipId: firstId('relationship'),
    traitIds: defaultTraits,
    voicePresetId: firstId('voicePreset'),
    visualPresetId: firstId('visualPreset'),
    visualLoraId: defaultLoraId,
    customTraitsNote: '',
    customVisualNote: '',
    customCatchphrases: [],
  };
}

function normalizeBlueprintPayload(
  raw: unknown,
  catalog: WorkshopCatalogResponse | null,
): PersonaWorkshopBlueprint | null {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return null;
  const obj = raw as Record<string, unknown>;
  const candidate =
    obj.blueprint && typeof obj.blueprint === 'object' && !Array.isArray(obj.blueprint)
      ? (obj.blueprint as Record<string, unknown>)
      : obj;

  const str = (key: string) => {
    const val = candidate[key];
    return typeof val === 'string' ? val.trim() : '';
  };

  const strArr = (key: string) => {
    const val = candidate[key];
    if (!Array.isArray(val)) return [];
    return val
      .filter((item): item is string => typeof item === 'string')
      .map((s) => s.trim())
      .filter(Boolean);
  };

  const base = catalog ? buildInitialBlueprint(catalog) : null;
  const validIdsFor = (dimKey: string) => {
    const dim = catalog?.dimensions.find((d) => d.key === dimKey);
    return dim ? new Set(dim.items.map((item) => item.id)) : null;
  };
  const pickValid = (dimKey: string, val: string, fallback: string) => {
    if (!val) return fallback;
    const valid = validIdsFor(dimKey);
    if (!valid || valid.size === 0 || valid.has(val)) return val;
    return fallback;
  };

  const traitSet = validIdsFor('traits');
  const rawTraits = strArr('traitIds').filter((id) => !traitSet || traitSet.has(id));
  const nextTraits = (rawTraits.length > 0 ? rawTraits : base?.traitIds || []).slice(0, 3);

  const primary = pickValid('personality', str('personalityPrimaryId'), base?.personalityPrimaryId || '');
  const rawSecondary = str('personalitySecondaryId');
  const secondary =
    rawSecondary && rawSecondary !== primary
      ? pickValid('personality', rawSecondary, '')
      : '';

  const speech = pickValid('speechStyle', str('speechStyleId'), base?.speechStyleId || '');
  const rel = pickValid('relationship', str('relationshipId'), base?.relationshipId || '');
  const voice = pickValid('voicePreset', str('voicePresetId'), base?.voicePresetId || '');
  const visual = pickValid('visualPreset', str('visualPresetId'), base?.visualPresetId || '');

  if (!primary && !speech && !rel && !voice && !visual) {
    return null;
  }

  return {
    name: str('name'),
    tagline: str('tagline'),
    personalityPrimaryId: primary,
    personalitySecondaryId: secondary,
    speechStyleId: speech,
    relationshipId: rel,
    traitIds: nextTraits,
    voicePresetId: voice,
    visualPresetId: visual,
    visualLoraId: str('visualLoraId'),
    customTraitsNote: str('customTraitsNote'),
    customVisualNote: str('customVisualNote'),
    customCatchphrases: strArr('customCatchphrases').slice(0, 8),
    ...(Array.isArray(candidate.sharedWorldbookIds)
      ? { sharedWorldbookIds: strArr('sharedWorldbookIds') }
      : {}),
  };
}

function resolveAvatarColor(seed: string): string {
  const palettes = [
    '#be123c',
    '#2563eb',
    '#0284c7',
    '#059669',
    '#b45309',
  ];
  let hash = 0;
  for (let i = 0; i < seed.length; i += 1) {
    hash = (hash * 31 + seed.charCodeAt(i)) >>> 0;
  }
  return palettes[hash % palettes.length];
}

export function PersonaWorkshopPanel({
  active,
  editPersonaId = '',
  importedBlueprint = null,
  onClearEditMode,
  onActivated,
  onCloseModal,
  onSwitchToSimpleForm,
}: PersonaWorkshopPanelProps) {
  const toast = useToast();

  const [catalog, setCatalog] = useState<WorkshopCatalogResponse | null>(null);
  const [loadingCatalog, setLoadingCatalog] = useState(false);
  const [catalogError, setCatalogError] = useState('');

  const [blueprint, setBlueprint] = useState<PersonaWorkshopBlueprint>({
    name: '',
    tagline: '',
    personalityPrimaryId: '',
    personalitySecondaryId: '',
    speechStyleId: '',
    relationshipId: '',
    traitIds: [],
    voicePresetId: '',
    visualPresetId: '',
    visualLoraId: '',
    customTraitsNote: '',
    customVisualNote: '',
    customCatchphrases: [],
  });
  const [catchphrasesInput, setCatchphrasesInput] = useState('');
  const [selectedPresetId, setSelectedPresetId] = useState('');

  const [editLoading, setEditLoading] = useState(false);
  const [editError, setEditError] = useState('');
  const [editInferred, setEditInferred] = useState(false);
  const { auditioningId: auditioningVoiceId, stopAudition, toggleAudition } = useVoiceAudition();
  const [exportingFormat, setExportingFormat] = useState<'' | 'ccv3_png' | 'ccv3_json'>('');
  const [tagSearchQuery, setTagSearchQuery] = useState('');
  const [activeQuickTagId, setActiveQuickTagId] = useState('all');

  const [preview, setPreview] = useState<WorkshopPreviewResponse | null>(null);
  const [previewLoading, setPreviewLoading] = useState(false);
  const [previewError, setPreviewError] = useState('');

  const [creating, setCreating] = useState(false);
  const [createError, setCreateError] = useState('');
  const [sharedWorldbooks, setSharedWorldbooks] = useState<Array<{ id: string; name: string; description?: string }>>([]);

  const [showJsonPanel, setShowJsonPanel] = useState(false);
  const [jsonDraft, setJsonDraft] = useState('');
  const [jsonError, setJsonError] = useState('');
  const [promptExpanded, setPromptExpanded] = useState(false);

  const initializedRef = useRef(false);
  const previewSeqRef = useRef(0);
  const catalogRef = useRef(catalog);
  catalogRef.current = catalog;
  const catalogAbortRef = useRef<AbortController | null>(null);
  const lastAppliedImportRef = useRef<PersonaWorkshopBlueprint | null>(null);

  useEffect(() => {
    return () => {
      catalogAbortRef.current?.abort();
    };
  }, []);

  const loadCatalog = useCallback(async (forceRefresh = false) => {
    if (loadingCatalog) return;
    if (catalog && !forceRefresh) return;
    catalogAbortRef.current?.abort();
    const controller = new AbortController();
    catalogAbortRef.current = controller;
    setLoadingCatalog(true);
    setCatalogError('');
    try {
      const data = await apiRequest<WorkshopCatalogResponse>(
        '/api/v1/companion/persona-workshop/catalog',
        { credentials: 'include', signal: controller.signal },
      );
      if (controller.signal.aborted) return;
      setCatalog(data);
      if (!initializedRef.current) {
        const initBp = buildInitialBlueprint(data);
        setBlueprint(initBp);
        setCatchphrasesInput((initBp.customCatchphrases || []).join('，'));
        initializedRef.current = true;
      }
    } catch (err) {
      if (err instanceof Error && err.name === 'AbortError') return;
      setCatalogError(err instanceof Error ? err.message : '加载角色工坊积木目录失败');
    } finally {
      if (!controller.signal.aborted) setLoadingCatalog(false);
    }
  }, [catalog, loadingCatalog]);

  useEffect(() => {
    if (!active) return;
    if (catalog || catalogError || loadingCatalog) return;
    void loadCatalog(false);
  }, [active, catalog, catalogError, loadingCatalog, loadCatalog]);

  useEffect(() => {
    if (!active) {
      stopAudition();
      return;
    }
    const controller = new AbortController();
    apiRequest<{ items?: Array<{ id?: string; name?: string; description?: string }> }>(
      '/api/v1/worldbooks?namespace=default',
      { signal: controller.signal },
    )
      .then((res) => {
        if (controller.signal.aborted) return;
        const items = Array.isArray(res?.items) ? res.items : [];
        setSharedWorldbooks(items.filter((it) => Boolean(it?.id)).map((it) => ({
          id: String(it.id),
          name: String(it.name || it.id),
          description: it.description ? String(it.description) : '',
        })));
      })
      .catch(() => {});
    return () => controller.abort();
  }, [active, stopAudition]);

  // 热改模式：拉取指定角色 Blueprint 回填工坊（不依赖 catalog，避免重复拉取两次）
  useEffect(() => {
    const targetId = editPersonaId.trim();
    if (!active || !targetId) {
      setEditError('');
      setEditInferred(false);
      return;
    }
    const controller = new AbortController();
    setEditLoading(true);
    setEditError('');
    setCreateError('');
    apiRequest<WorkshopBlueprintGetResponse>(
      `/api/v1/companion/persona-workshop/blueprint/${encodeURIComponent(targetId)}`,
      { credentials: 'include', signal: controller.signal },
    )
      .then((res) => {
        if (controller.signal.aborted) return;
        const bp = res?.blueprint;
        if (bp) {
          const normalized = normalizeBlueprintPayload(bp, catalogRef.current) || bp;
          setBlueprint(normalized);
          setCatchphrasesInput((normalized.customCatchphrases || []).join('，'));
          setSelectedPresetId('');
          setEditInferred(Boolean(res?.inferred));
          initializedRef.current = true;
        }
      })
      .catch((err) => {
        if (controller.signal.aborted) return;
        setEditError(err instanceof Error ? err.message : '加载已有角色 Blueprint 失败');
      })
      .finally(() => {
        if (!controller.signal.aborted) setEditLoading(false);
      });
    return () => {
      controller.abort();
    };
  }, [active, editPersonaId]);

  // CCv3 导入卡片携带来的 6 维蓝图一键载入工坊
  useEffect(() => {
    if (!active || !importedBlueprint || editPersonaId.trim()) return;
    if (lastAppliedImportRef.current === importedBlueprint) return;
    lastAppliedImportRef.current = importedBlueprint;
    const normalized = normalizeBlueprintPayload(importedBlueprint, catalog) || importedBlueprint;
    setBlueprint(normalized);
    setCatchphrasesInput((normalized.customCatchphrases || []).join('，'));
    setSelectedPresetId('');
    setEditInferred(false);
    setCreateError('');
    initializedRef.current = true;
  }, [active, catalog, editPersonaId, importedBlueprint]);

  const blueprintReadyForPreview = Boolean(
    blueprint.personalityPrimaryId &&
      blueprint.speechStyleId &&
      blueprint.relationshipId &&
      blueprint.voicePresetId &&
      blueprint.visualPresetId,
  );

  // 选择变动时防抖调用预览接口
  useEffect(() => {
    if (!active || !blueprintReadyForPreview) return;

    const seq = ++previewSeqRef.current;
    const controller = new AbortController();
    const timer = window.setTimeout(async () => {
      setPreviewLoading(true);
      setPreviewError('');
      try {
        const res = await apiRequest<WorkshopPreviewResponse>(
          '/api/v1/companion/persona-workshop/preview',
          {
            method: 'POST',
            credentials: 'include',
            signal: controller.signal,
            body: JSON.stringify(blueprint),
          },
        );
        if (previewSeqRef.current === seq) {
          setPreview(res);
        }
      } catch (err) {
        if (err instanceof Error && err.name === 'AbortError') return;
        if (previewSeqRef.current === seq) {
          setPreviewError(err instanceof Error ? err.message : '实时预览失败');
        }
      } finally {
        if (previewSeqRef.current === seq) {
          setPreviewLoading(false);
        }
      }
    }, 260);

    return () => {
      window.clearTimeout(timer);
      controller.abort();
    };
  }, [active, blueprint, blueprintReadyForPreview]);

  const itemIndex = useMemo(() => {
    const map = new Map<string, WorkshopDimensionItem>();
    for (const dim of catalog?.dimensions || []) {
      for (const item of dim.items || []) {
        map.set(`${dim.key}:${item.id}`, item);
      }
    }
    return map;
  }, [catalog]);

  const selectedPrimaryPersonality = itemIndex.get(
    `personality:${blueprint.personalityPrimaryId}`,
  );
  const selectedSecondaryPersonality = blueprint.personalitySecondaryId
    ? itemIndex.get(`personality:${blueprint.personalitySecondaryId}`)
    : undefined;
  const selectedSpeechStyle = itemIndex.get(`speechStyle:${blueprint.speechStyleId}`);
  const selectedVisualPreset = itemIndex.get(`visualPreset:${blueprint.visualPresetId}`);
  const selectedVoicePreset = itemIndex.get(`voicePreset:${blueprint.voicePresetId}`);

  const applyPreset = (preset: WorkshopArchetypePreset) => {
    const normalized = normalizeBlueprintPayload(preset.blueprint, catalog);
    if (!normalized) return;
    setSelectedPresetId(preset.archetypeId);
    setBlueprint({
      ...normalized,
      name: normalized.name || preset.name,
      tagline: normalized.tagline || preset.tagline || '',
    });
    setCatchphrasesInput((normalized.customCatchphrases || []).join('，'));
    setCreateError('');
    toast.notify({
      tone: 'success',
      title: `已加载「${preset.name}」配方`,
      description: '你可以继续自由替换任一维度积木进行二次魔改。',
    });
  };

  const handleExportBlueprint = async () => {
    const formatted = JSON.stringify(blueprint, null, 2);
    setJsonDraft(formatted);
    setJsonError('');
    try {
      if (navigator.clipboard?.writeText) {
        await navigator.clipboard.writeText(formatted);
        toast.notify({
          tone: 'success',
          title: 'Blueprint JSON 已复制到剪贴板',
          description: '可直接分享给朋友或保存为配方备份。',
        });
        return;
      }
    } catch {
      // 剪贴板权限受限时展开文本框兜底
    }
    setShowJsonPanel(true);
    toast.notify({
      tone: 'info',
      title: '已生成 Blueprint JSON',
      description: '请在下方文本框手动全选复制。',
    });
  };

  const handleToggleJsonPanel = () => {
    if (!showJsonPanel) {
      setJsonDraft(JSON.stringify(blueprint, null, 2));
      setJsonError('');
    }
    setShowJsonPanel((prev) => !prev);
  };

  const handlePasteFromClipboard = async () => {
    setJsonError('');
    try {
      if (!navigator.clipboard?.readText) {
        setJsonError('当前浏览器环境不支持自动读取剪贴板，请直接粘贴 JSON 到下方输入框。');
        return;
      }
      const text = await navigator.clipboard.readText();
      if (!text.trim()) {
        setJsonError('剪贴板为空，请先复制 Blueprint JSON。');
        return;
      }
      setJsonDraft(text);
    } catch {
      setJsonError('读取剪贴板失败，请手动粘贴 JSON 到输入框中。');
    }
  };

  const handleImportJson = () => {
    setJsonError('');
    const rawText = jsonDraft.trim();
    if (!rawText) {
      setJsonError('请先粘贴 Blueprint JSON 内容。');
      return;
    }
    try {
      const parsed: unknown = JSON.parse(rawText);
      const normalized = normalizeBlueprintPayload(parsed, catalog);
      if (!normalized) {
        setJsonError('JSON 格式有效但缺少角色工坊积木字段（如 personalityPrimaryId / speechStyleId 等）。');
        return;
      }
      setBlueprint(normalized);
      setCatchphrasesInput((normalized.customCatchphrases || []).join('，'));
      setSelectedPresetId('');
      setShowJsonPanel(false);
      setCreateError('');
      toast.notify({
        tone: 'success',
        title: 'Blueprint 配方已导入',
        description: '6 维积木与预览已同步更新。',
      });
    } catch (err) {
      setJsonError(err instanceof Error ? `JSON 解析失败：${err.message}` : 'JSON 格式不正确');
    }
  };

  const toggleTrait = (traitId: string) => {
    setBlueprint((prev) => {
      const exists = prev.traitIds.includes(traitId);
      if (exists) {
        if (prev.traitIds.length <= 1) {
          toast.notify({
            tone: 'info',
            title: '至少保留 1 个情绪特质',
            description: '可先选择另一个特质再取消当前特质。',
          });
          return prev;
        }
        return { ...prev, traitIds: prev.traitIds.filter((id) => id !== traitId) };
      }
      if (prev.traitIds.length >= 3) {
        toast.notify({
          tone: 'info',
          title: '最多同时选择 3 个情绪特质',
          description: '请先取消一个已有特质后再添加。',
        });
        return prev;
      }
      return { ...prev, traitIds: [...prev.traitIds, traitId] };
    });
  };

  const conflicts = preview?.conflicts || [];
  const hasBlockingError = conflicts.some((c) => c.level === 'error');
  const compiled = preview?.compiled;

  const handleAuditionVoice = async (presetId: string, voiceLabel?: string) => {
    const cleanId = presetId.trim();
    if (!cleanId) return;
    const sampleText = `你好，我是${blueprint.name.trim() || '新搭档'}，正在试听${voiceLabel || '这段声线'}，今天想聊点什么？`;
    await toggleAudition(cleanId, {
      credentials: 'include',
      body: {
        text: sampleText,
        voicePresetId: cleanId,
      },
      fallbackSpeechText: sampleText,
      onPlaybackError: () => {
        toast.notify({
          tone: 'warning',
          title: '音频播放失败',
          description: '请检查浏览器音频权限或稍后重试。',
        });
      },
      onFallbackSpeech: (res: VoiceTTSPreviewResponse) => {
        toast.notify({
          tone: 'info',
          title: `已触发浏览器兜底试听（${res?.voice || voiceLabel || cleanId}）`,
          description: res?.styleHint || '当前环境未挂载云端音频存储，已使用系统语音预览。',
        });
      },
      onNoAudio: (res: VoiceTTSPreviewResponse) => {
        toast.notify({
          tone: 'info',
          title: `音色参数就绪：${res?.voice || cleanId}`,
          description: res?.styleHint || '当前浏览器不支持本地朗读，创建后将由云端 TTS 发声。',
        });
      },
      onRequestError: (err) => {
        toast.notify({
          tone: 'danger',
          title: '音色试听失败',
          description: err instanceof Error ? err.message : '无法请求音色试听接口',
        });
      },
    });
  };

  const handleExportCard = async (format: 'ccv3_png' | 'ccv3_json') => {
    const targetId = editPersonaId.trim();
    if (!targetId || exportingFormat) return;
    setExportingFormat(format);
    try {
      const res = await fetch(
        resolveApiUrl(`/api/v1/companion/persona-workshop/export/${encodeURIComponent(targetId)}?format=${format}`),
        { credentials: 'include', headers: buildClientAuthHeaders() },
      );
      if (!res.ok) {
        throw new Error(`导出失败（HTTP ${res.status}）`);
      }
      const blob = await res.blob();
      const disp = res.headers.get('content-disposition') || '';
      const matched = disp.match(/filename="?([^";\n]+)"?/i);
      const ext = format === 'ccv3_png' ? 'ccv3.png' : 'ccv3.json';
      const fileName = matched?.[1] || `${targetId}.${ext}`;
      const url = URL.createObjectURL(blob);
      const anchor = document.createElement('a');
      anchor.href = url;
      anchor.download = fileName;
      document.body.appendChild(anchor);
      anchor.click();
      anchor.remove();
      window.setTimeout(() => URL.revokeObjectURL(url), 1000);
      toast.notify({
        tone: 'success',
        title: `已导出 ${fileName}`,
        description: '完整保留 SillyTavern CCv3 字段与 6 维工坊还原蓝图。',
      });
    } catch (err) {
      toast.notify({
        tone: 'danger',
        title: '导出角色卡失败',
        description: err instanceof Error ? err.message : '未知错误',
      });
    } finally {
      setExportingFormat('');
    }
  };

  const handleCreatePersona = async (ev: FormEvent) => {
    ev.preventDefault();
    if (creating) return;
    const cleanName = blueprint.name.trim();
    if (!cleanName) {
      setCreateError('请先给角色起一个名字');
      return;
    }
    if (!blueprintReadyForPreview) {
      setCreateError('请先完成 6 维基础积木的选择');
      return;
    }
    if (hasBlockingError) {
      setCreateError('当前积木组合存在冲突（error 级），请根据右侧提示调整后重试');
      return;
    }

    setCreating(true);
    setCreateError('');
    const targetEditId = editPersonaId.trim();
    try {
      const payload: PersonaWorkshopBlueprint = {
        ...blueprint,
        name: cleanName,
        tagline: blueprint.tagline.trim(),
        visualLoraId: (blueprint.visualLoraId || '').trim(),
        customTraitsNote: (blueprint.customTraitsNote || '').trim(),
        customVisualNote: (blueprint.customVisualNote || '').trim(),
        customCatchphrases: blueprint.customCatchphrases || [],
        sharedWorldbookIds: blueprint.sharedWorldbookIds ?? [],
      };
      if (targetEditId) {
        const res = await apiRequest<WorkshopCreateResponse>(
          `/api/v1/companion/persona-workshop/blueprint/${encodeURIComponent(targetEditId)}`,
          {
            method: 'PUT',
            credentials: 'include',
            body: JSON.stringify(payload),
          },
        );
        toast.notify({
          tone: 'success',
          title: `已热更新「${cleanName}」`,
          description: '6 维人格积木、音色与视觉配置已即时生效，历史聊天记录与记忆已完整保留。',
        });
        await onActivated({
          personaId: targetEditId,
          persona: res?.persona,
          isNew: false,
        });
        onCloseModal();
        return;
      }

      const res = await apiRequest<WorkshopCreateResponse>(
        '/api/v1/companion/persona-workshop/create',
        {
          method: 'POST',
          credentials: 'include',
          body: JSON.stringify(payload),
        },
      );
      const nextId = res?.personaId || res?.persona?.id || '';
      if (!nextId) {
        throw new Error('角色生成成功但未返回 personaId，请刷新列表查看');
      }
      toast.notify({
        tone: 'success',
        title: `已拼装生成「${cleanName}」`,
        description: '6 维人格积木、音色预设与视觉底座均已就绪，正在切入对话。',
      });
      if (catalog) {
        const resetBp = buildInitialBlueprint(catalog);
        setBlueprint(resetBp);
        setCatchphrasesInput('');
        setSelectedPresetId('');
      } else {
        setBlueprint((prev) => ({ ...prev, name: '', tagline: '' }));
      }
      await onActivated({
        personaId: nextId,
        persona: res?.persona,
        isNew: true,
      });
      onCloseModal();
    } catch (err) {
      const msg = err instanceof Error ? err.message : targetEditId ? '热更新角色失败' : '生成角色失败';
      setCreateError(msg);
      toast.notify({
        tone: 'danger',
        title: targetEditId ? '角色热更新失败' : '角色工坊生成失败',
        description: msg,
      });
    } finally {
      setCreating(false);
    }
  };

  const isWorkshopItemSelected = useCallback(
    (dimKey: string, itemId: string) => {
      if (dimKey === 'personality') {
        return blueprint.personalityPrimaryId === itemId || blueprint.personalitySecondaryId === itemId;
      }
      if (dimKey === 'speechStyle') return blueprint.speechStyleId === itemId;
      if (dimKey === 'relationship') return blueprint.relationshipId === itemId;
      if (dimKey === 'traits') return blueprint.traitIds.includes(itemId);
      if (dimKey === 'voicePreset') return blueprint.voicePresetId === itemId;
      if (dimKey === 'visualPreset') return blueprint.visualPresetId === itemId;
      return false;
    },
    [
      blueprint.personalityPrimaryId,
      blueprint.personalitySecondaryId,
      blueprint.speechStyleId,
      blueprint.relationshipId,
      blueprint.traitIds,
      blueprint.voicePresetId,
      blueprint.visualPresetId,
    ],
  );

  const filterDimensionItems = useCallback(
    (dim: WorkshopDimension) => {
      const totalCount = dim.items?.length || 0;
      const query = tagSearchQuery.trim().toLowerCase();
      const quickFilter = WORKSHOP_TAG_QUICK_FILTERS.find((q) => q.id === activeQuickTagId);
      const quickKeywords = quickFilter && quickFilter.id !== 'all' ? quickFilter.keywords : [];
      const isFiltered = Boolean(query) || quickKeywords.length > 0;
      if (!isFiltered) {
        return {
          items: dim.items || [],
          isFiltered: false,
          matchedCount: totalCount,
          totalCount,
        };
      }
      let matchedCount = 0;
      const filtered = (dim.items || []).filter((item) => {
        const haystack = [
          item.label,
          item.tagline || '',
          item.description || '',
          ...(Array.isArray(item.tags) ? item.tags : []),
        ]
          .join(' ')
          .toLowerCase();
        const matchesQuery = !query || haystack.includes(query);
        const matchesQuick =
          quickKeywords.length === 0 ||
          quickKeywords.some((kw) => haystack.includes(kw.toLowerCase()));
        const isMatch = matchesQuery && matchesQuick;
        if (isMatch) matchedCount += 1;
        return isMatch || isWorkshopItemSelected(dim.key, item.id);
      });
      return { items: filtered, isFiltered: true, matchedCount, totalCount };
    },
    [activeQuickTagId, isWorkshopItemSelected, tagSearchQuery],
  );

  const renderDimensionBody = (
    dim: WorkshopDimension,
    visibleItems: WorkshopDimensionItem[],
    matchedCount: number,
  ) => {
    if (!dim.items || dim.items.length === 0) {
      return <div className="muse-workshop-dim-empty">该维度暂无可用积木</div>;
    }

    const noMatchBanner =
      matchedCount === 0 && (tagSearchQuery.trim() || activeQuickTagId !== 'all')
        ? (() => {
            const suggestions = tagSearchQuery.trim()
              ? findZeroResultSuggestions(tagSearchQuery, dim.items || [], {
                  limit: 3,
                  getText: (it) => [it.label, it.tagline || '', ...(it.tags || [])],
                })
              : [];
            return (
              <div className="muse-workshop-filter-empty-note">
                <span>未找到匹配积木，已保留当前选中项。</span>
                <div style={{ display: 'inline-flex', alignItems: 'center', gap: 6, flexWrap: 'wrap' }}>
                  {suggestions.map((s) => (
                    <button
                      key={s.id}
                      type="button"
                      className="muse-workshop-clear-link"
                      onClick={() => {
                        setTagSearchQuery(s.label);
                        setActiveQuickTagId('all');
                      }}
                    >
                      {s.label}
                    </button>
                  ))}
                  <button
                    type="button"
                    className="muse-workshop-clear-link"
                    onClick={() => {
                      setTagSearchQuery('');
                      setActiveQuickTagId('all');
                    }}
                  >
                    清空筛选
                  </button>
                </div>
              </div>
            );
          })()
        : null;

    // 维度 1：性格底色（主性格 + 可选反差副性格）
    if (dim.key === 'personality' || dim.selectionMode === 'single_plus_contrast') {
      const primaryConflicts = new Set(selectedPrimaryPersonality?.conflictsWith || []);
      return (
        <div className="muse-workshop-personality-wrap">
          {noMatchBanner}
          <div className="muse-workshop-sublabel">主性格底色（必选 1 项）</div>
          <div className="muse-workshop-block-grid">
            {visibleItems.map((item) => {
              const isPrimary = blueprint.personalityPrimaryId === item.id;
              return (
                <button
                  key={item.id}
                  type="button"
                  className={`muse-workshop-block${isPrimary ? ' is-selected' : ''}`}
                  onClick={() => {
                    setSelectedPresetId('');
                    setBlueprint((prev) => ({
                      ...prev,
                      personalityPrimaryId: item.id,
                      personalitySecondaryId:
                        prev.personalitySecondaryId === item.id
                          ? ''
                          : prev.personalitySecondaryId,
                    }));
                  }}
                >
                  <div className="muse-workshop-block-head">
                    <strong>{item.label}</strong>
                    {isPrimary ? (
                      <span className="muse-workshop-badge is-primary">
                        <Check size={11} />
                        <span>主</span>
                      </span>
                    ) : null}
                  </div>
                  {item.tagline ? <p>{item.tagline}</p> : null}
                </button>
              );
            })}
          </div>

          <div className="muse-workshop-sublabel">
            <span>反差副性格（可选，点击可取消）</span>
            {selectedSecondaryPersonality ? (
              <button
                type="button"
                className="muse-workshop-clear-link"
                onClick={() =>
                  setBlueprint((prev) => ({ ...prev, personalitySecondaryId: '' }))
                }
              >
                清除反差性格
              </button>
            ) : null}
          </div>
          <div className="muse-workshop-chip-pool">
            {visibleItems.map((item) => {
              const isPrimary = blueprint.personalityPrimaryId === item.id;
              const isSecondary = blueprint.personalitySecondaryId === item.id;
              const hasConflict =
                primaryConflicts.has(item.id) ||
                (item.conflictsWith || []).includes(blueprint.personalityPrimaryId);
              return (
                <button
                  key={`sec-${item.id}`}
                  type="button"
                  disabled={isPrimary}
                  title={
                    isPrimary
                      ? '已设为主性格'
                      : hasConflict
                        ? '与当前主性格存在冲突或强反差'
                        : item.tagline || item.label
                  }
                  className={`muse-workshop-contrast-chip${isSecondary ? ' is-selected' : ''}${hasConflict && !isPrimary ? ' has-conflict' : ''}`}
                  onClick={() => {
                    setSelectedPresetId('');
                    setBlueprint((prev) => ({
                      ...prev,
                      personalitySecondaryId:
                        prev.personalitySecondaryId === item.id ? '' : item.id,
                    }));
                  }}
                >
                  <span>{item.label}</span>
                  {hasConflict && !isPrimary ? (
                    <AlertTriangle size={11} className="muse-workshop-warn-ico" />
                  ) : null}
                </button>
              );
            })}
          </div>
        </div>
      );
    }

    // 维度 4：情绪特质（多选 1~3 个）
    if (dim.key === 'traits' || dim.selectionMode === 'multi_1_3') {
      return (
        <div className="muse-workshop-traits-wrap">
          {noMatchBanner}
          <div className="muse-workshop-block-grid">
            {visibleItems.map((item) => {
              const selected = blueprint.traitIds.includes(item.id);
              const limitReached = !selected && blueprint.traitIds.length >= 3;
              return (
                <button
                  key={item.id}
                  type="button"
                  className={`muse-workshop-block${selected ? ' is-selected' : ''}${limitReached ? ' is-muted' : ''}`}
                  onClick={() => {
                    setSelectedPresetId('');
                    toggleTrait(item.id);
                  }}
                >
                  <div className="muse-workshop-block-head">
                    <strong>{item.label}</strong>
                    {selected ? (
                      <span className="muse-workshop-badge is-primary">
                        <Check size={11} />
                      </span>
                    ) : null}
                  </div>
                  {item.tagline ? <p>{item.tagline}</p> : null}
                </button>
              );
            })}
          </div>

          <div className="muse-workshop-extra-grid">
            <label className="muse-custom-field">
              <span>补充特质 / 反差小习惯（可选）</span>
              <input
                type="text"
                value={blueprint.customTraitsNote || ''}
                onChange={(e) =>
                  setBlueprint((prev) => ({ ...prev, customTraitsNote: e.target.value }))
                }
                placeholder="例如：熬夜写代码时一定要喝冰美式、嘴硬心软"
                maxLength={120}
              />
            </label>
            <label className="muse-custom-field">
              <span>自定义口癖（可选，逗号或顿号分隔）</span>
              <input
                type="text"
                value={catchphrasesInput}
                onChange={(e) => {
                  const val = e.target.value;
                  setCatchphrasesInput(val);
                  setBlueprint((prev) => ({
                    ...prev,
                    customCatchphrases: parseCatchphraseText(val),
                  }));
                }}
                placeholder="例如：少来这套、行吧听你的"
                maxLength={100}
              />
            </label>
          </div>
        </div>
      );
    }

    // 其余单选维度：speechStyle / relationship / voicePreset / visualPreset
    const selectedId =
      dim.key === 'speechStyle'
        ? blueprint.speechStyleId
        : dim.key === 'relationship'
          ? blueprint.relationshipId
          : dim.key === 'voicePreset'
            ? blueprint.voicePresetId
            : dim.key === 'visualPreset'
              ? blueprint.visualPresetId
              : '';

    const handleSelectSingle = (item: WorkshopDimensionItem) => {
      setSelectedPresetId('');
      setBlueprint((prev) => {
        if (dim.key === 'speechStyle') return { ...prev, speechStyleId: item.id };
        if (dim.key === 'relationship') return { ...prev, relationshipId: item.id };
        if (dim.key === 'voicePreset') return { ...prev, voicePresetId: item.id };
        if (dim.key === 'visualPreset') {
          const nextLora = readExtraString(item, 'loraId');
          return {
            ...prev,
            visualPresetId: item.id,
            visualLoraId: nextLora || prev.visualLoraId || '',
          };
        }
        return prev;
      });
    };

    return (
      <div className="muse-workshop-single-wrap">
        {noMatchBanner}
        <div className="muse-workshop-block-grid">
          {visibleItems.map((item) => {
            const isSelected = selectedId === item.id;
            const loraId = readExtraString(item, 'loraId');
            const voiceHint = readExtraString(item, 'voiceHint');
            const maxChars = readExtraNumber(item, 'maxReplyChars');
            const subHint =
              item.tagline ||
              voiceHint ||
              (loraId ? `LoRA: ${loraId}` : '') ||
              (maxChars ? `单轮建议 <= ${maxChars} 字` : '');
            return (
              <button
                key={item.id}
                type="button"
                className={`muse-workshop-block${isSelected ? ' is-selected' : ''}`}
                onClick={() => handleSelectSingle(item)}
              >
                <div className="muse-workshop-block-head">
                  <strong>{item.label}</strong>
                  {isSelected ? (
                    <span className="muse-workshop-badge is-primary">
                      <Check size={11} />
                    </span>
                  ) : null}
                </div>
                {subHint ? <p>{subHint}</p> : null}
                {Array.isArray(item.tags) && item.tags.length > 0 ? (
                  <div className="muse-workshop-block-tags">
                    {item.tags.slice(0, 3).map((tag) => (
                      <span key={tag}>{tag}</span>
                    ))}
                  </div>
                ) : null}
              </button>
            );
          })}
        </div>

        {dim.key === 'voicePreset' && selectedVoicePreset ? (
          <div className="muse-workshop-voice-audition-bar">
            <div className="muse-workshop-voice-audition-info">
              <Volume2 size={14} />
              <span>当前声线：{selectedVoicePreset.label}</span>
              {selectedVoicePreset.tagline ? <small>{selectedVoicePreset.tagline}</small> : null}
            </div>
            <button
              type="button"
              className="muse-soft-pill-sm muse-workshop-voice-audition-btn"
              onClick={() =>
                void handleAuditionVoice(selectedVoicePreset.id, selectedVoicePreset.label)
              }
            >
              {auditioningVoiceId === selectedVoicePreset.id ? (
                <>
                  <Square size={12} />
                  <span>停止试听</span>
                </>
              ) : (
                <>
                  <Play size={12} />
                  <span>试听音色</span>
                </>
              )}
            </button>
          </div>
        ) : null}

        {dim.key === 'visualPreset' ? (
          <div className="muse-workshop-extra-grid">
            <label className="muse-custom-field">
              <span>视觉 LoRA ID（可选微调）</span>
              <input
                type="text"
                value={blueprint.visualLoraId || ''}
                onChange={(e) =>
                  setBlueprint((prev) => ({ ...prev, visualLoraId: e.target.value }))
                }
                placeholder={
                  readExtraString(selectedVisualPreset, 'loraId') ||
                  '默认随骨相底座自动匹配，可填自定义 LoRA ID'
                }
                maxLength={80}
              />
            </label>
            <label className="muse-custom-field">
              <span>补充穿搭 / 光影描述（可选）</span>
              <input
                type="text"
                value={blueprint.customVisualNote || ''}
                onChange={(e) =>
                  setBlueprint((prev) => ({ ...prev, customVisualNote: e.target.value }))
                }
                placeholder="例如：常穿米白针织开衫、银丝细框眼镜"
                maxLength={140}
              />
            </label>
          </div>
        ) : null}
      </div>
    );
  };

  const presets = catalog?.presetsFromArchetypes || [];
  const starterPresets = useMemo(
    () => presets.filter((p) => p.archetypeId.startsWith('starter-')),
    [presets],
  );
  const curatedPresets = useMemo(
    () => presets.filter((p) => !p.archetypeId.startsWith('starter-')),
    [presets],
  );
  const [showCatalogSkeleton, setShowCatalogSkeleton] = useState(false);
  useEffect(() => {
    const delayed = createDelayedLoading({ delayMs: 160, minDurationMs: 280, onChange: setShowCatalogSkeleton });
    delayed.setLoading(loadingCatalog && !catalog);
    return () => delayed.destroy();
  }, [loadingCatalog, catalog]);

  if (loadingCatalog && !catalog) {
    return (
      <div className="muse-gallery-pane" style={{ padding: 20 }}>
        {showCatalogSkeleton ? (
          <div style={{ display: 'grid', gap: 14 }}>
            <UiSkeleton lines={3} />
            <UiSkeleton lines={3} />
            <UiSkeleton lines={3} />
          </div>
        ) : null}
      </div>
    );
  }

  if (catalogError && !catalog) {
    return (
      <div className="muse-gallery-pane">
        <UiEmptyState illustration="offline" title="工坊目录暂未加载" description={catalogError}>
          <div className="muse-workshop-fallback-actions">
            <button
              type="button"
              className="muse-soft-pill-sm"
              onClick={() => void loadCatalog(true)}
            >
              <RefreshCw size={13} />
              <span>重试加载工坊</span>
            </button>
            <button
              type="button"
              className="muse-primary-pill-sm"
              onClick={onSwitchToSimpleForm}
            >
              <SlidersHorizontal size={13} />
              <span>切到极简文本填写</span>
            </button>
          </div>
        </UiEmptyState>
      </div>
    );
  }

  const isEditing = Boolean(editPersonaId.trim());
  const dimensions = catalog?.dimensions || [];
  const previewName = blueprint.name.trim() || compiled?.name || '未命名新搭档';
  const previewTagline =
    blueprint.tagline.trim() ||
    compiled?.tagline ||
    selectedPrimaryPersonality?.tagline ||
    '自由拼装 6 维积木，实时预览拟人效果';
  const previewCatchphrases =
    compiled?.catchphrases && compiled.catchphrases.length > 0
      ? compiled.catchphrases
      : blueprint.customCatchphrases ||
        readExtraStringArray(selectedSpeechStyle, 'catchphrases');
  const previewVoiceHint =
    compiled?.voiceHint ||
    readExtraString(selectedVoicePreset, 'voiceHint') ||
    selectedVoicePreset?.label ||
    '随音色积木自动匹配';
  const previewLoraRef =
    compiled?.loraManifestRef ||
    blueprint.visualLoraId?.trim() ||
    readExtraString(selectedVisualPreset, 'loraId') ||
    '未绑定特定 LoRA';

  return (
    <form
      className="muse-gallery-pane muse-workshop-root"
      onSubmit={(ev) => void handleCreatePersona(ev)}
    >
      {/* 顶部工具栏：精选配方魔改 + Blueprint JSON 导入/导出 + 极简表单切换 */}
      <div className="muse-workshop-toolbar">
        <div className="muse-workshop-preset-picker">
          <span className="muse-workshop-toolbar-label">
            <Wand2 size={13} />
            <span>配方魔改：</span>
          </span>
          <select
            aria-label="加载精选配方魔改"
            className="muse-workshop-select"
            value={selectedPresetId}
            onChange={(e) => {
              const target = presets.find((p) => p.archetypeId === e.target.value);
              if (target) applyPreset(target);
            }}
          >
            <option value="">选择预制套装 / 角色配方一键加载…</option>
            {starterPresets.length > 0 ? (
              <optgroup label="标准原创预制套装（跨题材 · 不限现有角色）">
                {starterPresets.map((preset) => (
                  <option key={preset.archetypeId} value={preset.archetypeId}>
                    {preset.name}
                    {preset.tagline ? ` · ${preset.tagline}` : ''}
                  </option>
                ))}
              </optgroup>
            ) : null}
            {curatedPresets.length > 0 ? (
              <optgroup label="精选角色配方">
                {curatedPresets.map((preset) => (
                  <option key={preset.archetypeId} value={preset.archetypeId}>
                    {preset.name}
                    {preset.tagline ? ` · ${preset.tagline}` : ''}
                  </option>
                ))}
              </optgroup>
            ) : null}
          </select>
        </div>

        <div className="muse-workshop-toolbar-actions">
          <button
            type="button"
            className="muse-soft-pill-sm"
            onClick={() => void handleExportBlueprint()}
            title="复制当前 Blueprint JSON 到剪贴板"
          >
            <ClipboardCopy size={12.5} />
            <span>导出 JSON</span>
          </button>
          <button
            type="button"
            className={`muse-soft-pill-sm${showJsonPanel ? ' is-active' : ''}`}
            onClick={handleToggleJsonPanel}
            title="粘贴或编辑 Blueprint JSON"
          >
            <FileJson size={12.5} />
            <span>导入 JSON</span>
          </button>
          <button
            type="button"
            className="muse-soft-pill-sm"
            onClick={onSwitchToSimpleForm}
            title="切换为传统 5 字段极简文本表单"
          >
            <SlidersHorizontal size={12.5} />
            <span>切换极简文本填写</span>
          </button>
        </div>
      </div>

      {isEditing ? (
        <div className="muse-workshop-edit-banner">
          <div className="muse-workshop-edit-banner-text">
            <strong>正在热改角色「{editPersonaId}」</strong>
            <span>
              {editLoading
                ? '正在加载历史 Blueprint…'
                : editInferred
                  ? '该角色由旧版创建，已智能反推 6 维初始积木；保存后将保留全部历史对话与关系记忆。'
                  : '保存热更新后即时生效，并完整保留该角色的历史对话记录与关系记忆。'}
            </span>
          </div>
          <button
            type="button"
            className="muse-soft-pill-sm"
            onClick={() => {
              onClearEditMode?.();
              setEditInferred(false);
              setEditError('');
              if (catalog) {
                const initBp = buildInitialBlueprint(catalog);
                setBlueprint(initBp);
                setCatchphrasesInput((initBp.customCatchphrases || []).join('，'));
                setSelectedPresetId('');
              }
            }}
          >
            退出热改 · 改为新建
          </button>
        </div>
      ) : null}

      {editError ? <div className="muse-settings-alert is-err">{editError}</div> : null}

      {/* 可折叠的 Blueprint JSON 导入/导出框 */}
      {showJsonPanel ? (
        <div className="muse-workshop-json-drawer">
          <div className="muse-workshop-json-head">
            <strong>Blueprint JSON 导入 / 编辑</strong>
            <div className="muse-inline-btn-pair">
              <button
                type="button"
                className="muse-soft-pill-sm"
                onClick={() => void handlePasteFromClipboard()}
              >
                <Upload size={12} />
                <span>读取剪贴板</span>
              </button>
              <button
                type="button"
                className="muse-primary-pill-sm"
                onClick={handleImportJson}
              >
                <Check size={12} />
                <span>应用配方</span>
              </button>
            </div>
          </div>
          {jsonError ? <div className="muse-settings-alert is-err">{jsonError}</div> : null}
          <textarea
            className="muse-workshop-json-textarea"
            rows={5}
            value={jsonDraft}
            onChange={(e) => setJsonDraft(e.target.value)}
            placeholder='粘贴 PersonaWorkshopBlueprint JSON，例如 {"name":"林栖","personalityPrimaryId":"..."}'
          />
        </div>
      ) : null}

      {createError ? <div className="muse-settings-alert is-err">{createError}</div> : null}

      <div className="muse-workshop-layout">
        {/* 左栏：身份输入 + 6 维积木拼装区 */}
        <div className="muse-workshop-builder">
          <section className="muse-workshop-dim-card">
            <div className="muse-workshop-dim-head">
              <div className="muse-workshop-dim-title-row">
                <span className="muse-workshop-dim-index">0</span>
                <div>
                  <h3>基础身份名片</h3>
                  <p>先定下名字与一句话记忆点，6 维积木会在右侧即时合成开场白与设定</p>
                </div>
              </div>
            </div>
            <div className="muse-custom-form-grid">
              <label className="muse-custom-field">
                <span>
                  角色名称 <em>*</em>
                </span>
                <input
                  type="text"
                  value={blueprint.name}
                  onChange={(e) => {
                    setCreateError('');
                    setBlueprint((prev) => ({ ...prev, name: e.target.value }));
                  }}
                  placeholder="例如：苏晚、夏星野、林栖"
                  maxLength={40}
                  required
                />
              </label>
              <label className="muse-custom-field">
                <span>一句话标语</span>
                <input
                  type="text"
                  value={blueprint.tagline}
                  onChange={(e) =>
                    setBlueprint((prev) => ({ ...prev, tagline: e.target.value }))
                  }
                  placeholder="例如：嘴硬心软的深夜代码搭子"
                  maxLength={80}
                />
              </label>
            </div>
          </section>

          <div className="muse-workshop-tag-filter-bar" role="region" aria-label="人物标准标签快筛">
            <div className="muse-workshop-tag-search-box">
              <Search size={13} />
              <input
                type="text"
                value={tagSearchQuery}
                onChange={(e) => setTagSearchQuery(e.target.value)}
                onKeyDown={(e) => {
                  if (!e.nativeEvent.isComposing && e.key === 'Escape' && (tagSearchQuery || activeQuickTagId !== 'all')) {
                    e.stopPropagation();
                    setTagSearchQuery('');
                    setActiveQuickTagId('all');
                  }
                }}
                placeholder="搜标准人物标签：御姐、萝莉、高冷、病娇、忠犬、小恶魔…"
                aria-label="搜索标准人物标签"
              />
              {tagSearchQuery || activeQuickTagId !== 'all' ? (
                <button
                  type="button"
                  className="muse-workshop-tag-clear-btn"
                  onClick={() => {
                    setTagSearchQuery('');
                    setActiveQuickTagId('all');
                  }}
                  title="清空标签筛选"
                >
                  <X size={12.5} />
                </button>
              ) : null}
            </div>
            <div className="muse-workshop-tag-pills">
              {WORKSHOP_TAG_QUICK_FILTERS.map((tagFilter) => (
                <button
                  key={tagFilter.id}
                  type="button"
                  className={`muse-gallery-filter-chip${activeQuickTagId === tagFilter.id ? ' is-active' : ''}`}
                  onClick={() => setActiveQuickTagId(tagFilter.id)}
                >
                  {tagFilter.label}
                </button>
              ))}
            </div>
          </div>

          {dimensions.map((dim, idx) => {
            const {
              items: visibleItems,
              isFiltered,
              matchedCount,
              totalCount,
            } = filterDimensionItems(dim);
            const countHint =
              dim.key === 'traits' || dim.selectionMode === 'multi_1_3'
                ? `已选 ${blueprint.traitIds.length} / 3`
                : dim.selectionMode === 'single_plus_contrast'
                  ? blueprint.personalitySecondaryId
                    ? '主 + 反差'
                    : '单选主性格'
                  : '必选 1 项';
            const displayPill =
              isFiltered && matchedCount < totalCount
                ? `匹配 ${matchedCount} / ${totalCount} · ${countHint}`
                : countHint;
            return (
              <section key={dim.key} className="muse-workshop-dim-card">
                <div className="muse-workshop-dim-head">
                  <div className="muse-workshop-dim-title-row">
                    <span className="muse-workshop-dim-index">{idx + 1}</span>
                    <div>
                      <h3>{dim.title}</h3>
                      {dim.subtitle ? <p>{dim.subtitle}</p> : null}
                    </div>
                  </div>
                  <span className="muse-workshop-dim-pill">{displayPill}</span>
                </div>
                {renderDimensionBody(dim, visibleItems, matchedCount)}
              </section>
            );
          })}
          {sharedWorldbooks.length > 0 ? (
            <section className="muse-workshop-dim-card">
              <div className="muse-workshop-dim-head">
                <div className="muse-workshop-dim-title-row">
                  <span className="muse-workshop-dim-index">+</span>
                  <div>
                    <h3>共享世界书联动（可选多选）</h3>
                    <p>勾选同一本世界书的角色共享世界观与合影互认；全不勾选则保持完全独立。</p>
                  </div>
                </div>
                <span className="muse-workshop-dim-pill">
                  {(blueprint.sharedWorldbookIds || []).length > 0
                    ? `已选 ${(blueprint.sharedWorldbookIds || []).length} 本`
                    : '独立世界观'}
                </span>
              </div>
              <div style={{ display: 'flex', flexWrap: 'wrap', gap: 8, marginTop: 8 }}>
                {sharedWorldbooks.map((book) => {
                  const selected = (blueprint.sharedWorldbookIds || []).includes(book.id);
                  return (
                    <label
                      key={book.id}
                      style={{
                        display: 'inline-flex',
                        alignItems: 'center',
                        gap: 6,
                        padding: '6px 12px',
                        borderRadius: 10,
                        border: `1px solid ${selected ? 'var(--cyan, #38bdf8)' : 'var(--line, rgba(255,255,255,0.14))'}`,
                        background: selected ? 'rgba(56, 189, 248, 0.14)' : 'transparent',
                        cursor: 'pointer',
                        fontSize: 13,
                      }}
                    >
                      <input
                        type="checkbox"
                        checked={selected}
                        onChange={(e) => {
                          const checked = e.target.checked;
                          setBlueprint((prev) => {
                            const cur = prev.sharedWorldbookIds || [];
                            const next = checked
                              ? Array.from(new Set([...cur, book.id]))
                              : cur.filter((id) => id !== book.id);
                            return { ...prev, sharedWorldbookIds: next };
                          });
                        }}
                      />
                      <span>{book.name}</span>
                    </label>
                  );
                })}
              </div>
            </section>
          ) : null}
        </div>

        {/* 右栏：实时拼装预览区 */}
        <aside className="muse-workshop-preview" aria-label="角色实时预览">
          <div className="muse-workshop-preview-card">
            <div className="muse-workshop-preview-head">
              <div
                className="muse-archetype-avatar"
                style={{ background: resolveAvatarColor(previewName) }}
                aria-hidden="true"
              >
                {previewName.slice(0, 1)}
              </div>
              <div className="muse-workshop-preview-title">
                <div className="muse-workshop-preview-name-row">
                  <h4>{previewName}</h4>
                  {previewLoading ? (
                    <span className="muse-workshop-syncing">
                      <LoaderCircle size={12} className="muse-spin" />
                      <span>合成中</span>
                    </span>
                  ) : (
                    <span className="muse-workshop-syncing is-ready">
                      <Blocks size={12} />
                      <span>实时预览</span>
                    </span>
                  )}
                </div>
                <p>{previewTagline}</p>
              </div>
            </div>

            {previewError ? (
              <div className="muse-settings-alert is-err">{previewError}</div>
            ) : null}

            {/* ① 冲突 / 反差警告 */}
            {conflicts.length > 0 ? (
              <div className="muse-workshop-conflicts">
                {conflicts.map((conflict, cIdx) => {
                  const isErr = conflict.level === 'error';
                  return (
                    <div
                      key={`${conflict.blockA || ''}-${conflict.blockB || ''}-${cIdx}`}
                      className={`muse-workshop-conflict-item${isErr ? ' is-error' : ' is-warn'}`}
                    >
                      <AlertTriangle size={14} />
                      <div>
                        <strong>
                          {isErr ? '阻断冲突' : '反差提示'}
                          {conflict.blockA || conflict.blockB
                            ? `（${[conflict.blockA, conflict.blockB].filter(Boolean).join(' × ')}）`
                            : ''}
                        </strong>
                        <p>{conflict.reason}</p>
                      </div>
                    </div>
                  );
                })}
              </div>
            ) : compiled ? (
              <div className="muse-workshop-ok-banner">
                <Check size={13} />
                <span>6 维积木契合度良好，无互斥冲突</span>
              </div>
            ) : null}

            {/* ② 首句开场白 */}
            <div className="muse-workshop-preview-section">
              <span className="muse-workshop-preview-label">
                <MessageSquareQuote size={12.5} />
                <span>首句开场白 (firstMessage)</span>
              </span>
              <blockquote className="muse-workshop-quote">
                {compiled?.firstMessage
                  ? `“${compiled.firstMessage}”`
                  : '选择积木后自动生成角色第一句打招呼台词…'}
              </blockquote>
            </div>

            {/* 口癖标签 */}
            {previewCatchphrases.length > 0 ? (
              <div className="muse-workshop-preview-section">
                <span className="muse-workshop-preview-label">口癖与句式锚点</span>
                <div className="muse-archetype-tags">
                  {previewCatchphrases.map((phrase) => (
                    <span key={phrase} className="muse-archetype-tag">
                      “{phrase}”
                    </span>
                  ))}
                </div>
              </div>
            ) : null}

            {/* 音色 & 视觉底座 / LoRA */}
            <div className="muse-workshop-meta-list">
              <div className="muse-workshop-meta-row">
                <span>
                  <Volume2 size={12.5} />
                  <span>音色声线</span>
                </span>
                <div className="muse-workshop-meta-voice-val">
                  <strong>{previewVoiceHint}</strong>
                  {blueprint.voicePresetId ? (
                    <button
                      type="button"
                      className="muse-soft-pill-sm muse-workshop-voice-audition-btn"
                      onClick={() =>
                        void handleAuditionVoice(
                          blueprint.voicePresetId,
                          selectedVoicePreset?.label || previewVoiceHint,
                        )
                      }
                    >
                      {auditioningVoiceId === blueprint.voicePresetId ? (
                        <>
                          <Square size={11} />
                          <span>停止</span>
                        </>
                      ) : (
                        <>
                          <Play size={11} />
                          <span>试听</span>
                        </>
                      )}
                    </button>
                  ) : null}
                </div>
              </div>
              <div className="muse-workshop-meta-row">
                <span>视觉底座</span>
                <strong>{selectedVisualPreset?.label || '未选择'}</strong>
              </div>
              <div className="muse-workshop-meta-row">
                <span>LoRA 锚点</span>
                <code>{previewLoraRef}</code>
              </div>
              {compiled?.visualDescription ? (
                <p className="muse-workshop-visual-desc">{compiled.visualDescription}</p>
              ) : null}
              {compiled ? (
                <div className="muse-workshop-stats-line">
                  <span>
                    回复限制：
                    {compiled.maxReplyChars ? `${compiled.maxReplyChars}字` : '默认'}
                    {compiled.maxReplySentences ? ` / ${compiled.maxReplySentences}句` : ''}
                  </span>
                  <span>
                    注入：特质 {compiled.traitsCount ?? blueprint.traitIds.length} · 样本{' '}
                    {compiled.samplesCount ?? '-'} · 世界书 {compiled.worldbooksCount ?? '-'}
                  </span>
                </div>
              ) : null}
            </div>

            {/* ③ 可折叠查看 <persona_blocks_v1> 结构化积木 Prompt */}
            <div className="muse-workshop-prompt-fold">
              <button
                type="button"
                className="muse-workshop-fold-toggle"
                aria-expanded={promptExpanded}
                onClick={() => setPromptExpanded((prev) => !prev)}
              >
                <span className="muse-workshop-fold-title">
                  <Code2 size={13} />
                  <span>查看 &lt;persona_blocks_v1&gt; 结构化积木 Prompt</span>
                </span>
                {promptExpanded ? <ChevronDown size={14} /> : <ChevronRight size={14} />}
              </button>
              {promptExpanded ? (
                <pre className="muse-workshop-prompt-code">
                  {compiled?.structuredBlockPrompt || '等待后端编译 <persona_blocks_v1>…'}
                </pre>
              ) : null}
            </div>

            {/* 底部主生成 / 热更新 & CCv3 导出按钮 */}
            <div className="muse-workshop-preview-footer">
              {isEditing ? (
                <div className="muse-workshop-export-row">
                  <button
                    type="button"
                    className="muse-soft-pill-sm"
                    disabled={Boolean(exportingFormat) || editLoading}
                    onClick={() => void handleExportCard('ccv3_png')}
                  >
                    {exportingFormat === 'ccv3_png' ? (
                      <LoaderCircle size={12.5} className="muse-spin" />
                    ) : (
                      <Download size={12.5} />
                    )}
                    <span>导出 CCv3 (.png)</span>
                  </button>
                  <button
                    type="button"
                    className="muse-soft-pill-sm"
                    disabled={Boolean(exportingFormat) || editLoading}
                    onClick={() => void handleExportCard('ccv3_json')}
                  >
                    {exportingFormat === 'ccv3_json' ? (
                      <LoaderCircle size={12.5} className="muse-spin" />
                    ) : (
                      <FileJson size={12.5} />
                    )}
                    <span>导出 CCv3 (.json)</span>
                  </button>
                </div>
              ) : null}
              <button
                type="submit"
                className="muse-primary-pill-sm muse-workshop-submit-btn"
                disabled={creating || editLoading || !blueprintReadyForPreview || hasBlockingError}
              >
                {creating ? (
                  <>
                    <LoaderCircle size={14} className="muse-spin" />
                    <span>{isEditing ? '正在热更新…' : '正在拼装角色…'}</span>
                  </>
                ) : isEditing ? (
                  <>
                    <Save size={14} />
                    <span>保存热更新（保留记忆）</span>
                  </>
                ) : (
                  <>
                    <Wand2 size={14} />
                    <span>拼装生成并开聊</span>
                  </>
                )}
              </button>
            </div>
          </div>
        </aside>
      </div>
    </form>
  );
}
