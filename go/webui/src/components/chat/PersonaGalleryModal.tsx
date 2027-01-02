import { UiSkeleton, UiTabs, useToast } from '@ai-design-system/react';
import { UiCraftCard, UiRollingNumber } from '@ai-design-system/react/core';
import {
  ArrowRight,
  Blocks,
  Check,
  FileJson,
  LoaderCircle,
  MessageCircle,
  Plus,
  RefreshCw,
  SlidersHorizontal,
  Sparkles,
  Upload,
  Store,
  Search,
  Users,
  Wand2,
  X,
} from 'lucide-react';
import {
  lazy,
  memo,
  Suspense,
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
  type ChangeEvent,
  type CSSProperties,
  type DragEvent,
  type FormEvent,
} from 'react';
import { apiRequest, resolveMediaUrl, collectionItems, type Persona } from '../../lib/api';
import { isVideoMediaURL } from '../stage/avatarPackApi';
import { NISOO_FEATURES } from '../../config/nisooConfig';
import { useStageVisibilityPaused } from '../stage/ChibiStateStageMedia';
import type { PersonaWorkshopBlueprint } from './PersonaWorkshopPanel';

const NisooPackDialog = lazy(() =>
  import('../NisooPackDialog').then((m) => ({ default: m.NisooPackDialog })),
);
const PersonaWorkshopPanel = lazy(() =>
  import('./PersonaWorkshopPanel').then((m) => ({ default: m.PersonaWorkshopPanel })),
);
const PuppetStudioPanel = lazy(() =>
  import('../stage/PuppetStudioPanel').then((m) => ({ default: m.PuppetStudioPanel })),
);
const PersonaLookbookPanel = lazy(() =>
  import('./PersonaLookbookPanel').then((m) => ({ default: m.PersonaLookbookPanel })),
);
const ExpressionPackStudio = lazy(() =>
  import('../stage/ExpressionPackStudio').then((m) => ({ default: m.ExpressionPackStudio })),
);

export type WorkshopSection = 'puppet' | 'archetypes' | 'home' | 'wardrobe';
type GalleryTabId = WorkshopSection | 'lookbook' | 'expressions' | 'import' | 'custom';

type CategoryFilterId = '我的' | 'all' | '模型天团' | '御姐清冷' | '甜妹活力' | '温柔治愈' | '赛博古风';
export type AvatarVisualVariant = '2d' | '3d' | 'realistic';

const VISUAL_VARIANT_OPTIONS: ReadonlyArray<{
  id: AvatarVisualVariant;
  label: string;
  shortLabel: string;
}> = NISOO_FEATURES.experimental3DStage
  ? [
      { id: '2d', label: '二次元', shortLabel: '2D' },
      { id: '3d', label: '3D 形象', shortLabel: '3D' },
      { id: 'realistic', label: '真人写实', shortLabel: '真人' },
    ]
  : [
      { id: '2d', label: '二次元', shortLabel: '2D' },
      { id: 'realistic', label: '真人写实', shortLabel: '真人' },
    ];

export type PersonaArchetypeItem = {
  id: string;
  personaId?: string;
  name: string;
  avatarUrl?: string;
  avatarVariants?: Partial<Record<AvatarVisualVariant, string>>;
  emblem?: string;
  specialty?: string;
  accentColor?: string;
  tagline?: string;
  category?: string;
  tags?: string[];
  description?: string;
  personality?: string;
  scenario?: string;
  firstMessage?: string;
  voiceHint?: string;
  visualDescription?: string;
  installed?: boolean;
  studio?: { revision: string; active?: string; previous?: string; sampleCount: number; stateCount: number; preview: string };
};

type ArchetypeInstallResponse = {
  ok?: boolean;
  personaId?: string;
  persona?: Persona;
};

type ImportCardPersonaPreview = {
  id?: string;
  name: string;
  description?: string;
  personality?: string;
  creator?: string;
  avatarDataUri?: string;
};

type ImportCardPreviewResponse = {
  preview?: boolean;
  spec?: string;
  specVersion?: string;
  worldbookCount?: number;
  warnings?: string[];
  persona?: ImportCardPersonaPreview;
  workshopBlueprint?: PersonaWorkshopBlueprint;
};

type ImportCardConfirmResponse = {
  personaId?: string;
  persona?: Persona;
  worldbookCount?: number;
  spec?: string;
  warnings?: string[];
};

export type PersonaGalleryActivatedPayload = {
  personaId: string;
  persona?: Persona;
  isNew: boolean;
};

const MODEL_ENSEMBLE_IDS = new Set([
  'doubao',
  'qwen',
  'glm',
  'grok',
  'cmei',
  'gmei',
  'hajimi',
  'kmei',
  'dafeiyu',
]);

const CATEGORY_FILTERS: Array<{
  id: CategoryFilterId;
  label: string;
  keywords: string[];
}> = [
  { id: 'all', label: '全部', keywords: [] },
  { id: '我的', label: '已添加', keywords: [] },
  {
    id: '模型天团',
    label: '模型天团',
    keywords: ['模型天团', '豆包', '千问', 'g小谱', 'x妹', 'c妹', 'g妹', '哈吉米', 'k妹', '大肥鱼'],
  },
  {
    id: '御姐清冷',
    label: '御姐清冷',
    keywords: ['御姐', '清冷', '高冷', '毒舌', '腹黑', '律政', '老板娘', '督察', '女王', '成熟', '酷飒'],
  },
  {
    id: '甜妹活力',
    label: '甜妹活力',
    keywords: ['甜妹', '活力', '元气', '学妹', '主播', '电波', '造梗', '鬼马', '甜美', '可爱'],
  },
  {
    id: '温柔治愈',
    label: '温柔治愈',
    keywords: ['温柔', '治愈', '邻家', '学姐', '心理', '松弛', '音乐', '暖心', '倾听'],
  },
  {
    id: '赛博古风',
    label: '赛博古风',
    keywords: ['赛博', '古风', '古韵', '师尊', '谪仙', '夜之城', '义体', '未来', '仙侠'],
  },
];

const CUSTOM_QUICK_TEMPLATES = [
  {
    label: '深夜电台主播',
    name: '林栖',
    tagline: '深夜电台知心主播 · 专治失眠与胡思乱想',
    personality: '声音松弛温柔但很有主见，从不敷衍说教，总能敏锐接住情绪并给出一句恰到好处的共情或小建议。',
    speakingStyle: '短句口语化，带一点深夜电台的微醺松弛感，偶尔轻轻打趣。',
    visualDescription: '微卷黑发自然垂落，穿米白色宽松针织衫，暖黄台灯与耳机微光映在侧脸。',
  },
  {
    label: '嘴硬心软青梅',
    name: '江栀',
    tagline: '爱拌嘴的毒舌青梅 · 表面嫌弃其实最护短',
    personality: '平时最爱吐槽和拆台，嘴上永远不肯吃亏，但真遇到事比谁都护着你，细节记性好到离谱。',
    speakingStyle: '自然接地气的日常口语，爱用反问和短促吐槽，禁止端着和翻译腔。',
    visualDescription: '高马尾利落飒爽，卫衣配帆布包，眼神灵动带着一点狡黠笑意。',
  },
  {
    label: '冷峻技术搭档',
    name: '零曜',
    tagline: '冷静可靠的黑客搭档 · 逻辑锋利惜字如金',
    personality: '思考极快、不废话，遇到难题直接拆解核心，看似冷淡但关键时刻永远站在你身后兜底。',
    speakingStyle: '言简意赅、节奏利落，偶尔用带冷幽默的比喻，绝不长篇大论。',
    visualDescription: '银灰短发与冷调金属耳钉，黑色机能风高领外套，暗蓝屏幕冷光映出轮廓。',
  },
];

function matchesCategory(
  item: PersonaArchetypeItem,
  filterId: CategoryFilterId,
  existingIdSet?: ReadonlySet<string>,
): boolean {
  if (filterId === 'all') return true;
  const pid = (item.personaId || item.id || '').trim().toLowerCase();
  if (filterId === '我的') {
    return Boolean(item.installed) || Boolean(existingIdSet?.has(item.personaId || item.id));
  }
  if (filterId === '模型天团') {
    return MODEL_ENSEMBLE_IDS.has(pid);
  }
  const cat = (item.category || '').trim();
  if (cat === filterId) return true;
  const filterDef = CATEGORY_FILTERS.find((c) => c.id === filterId);
  if (!filterDef) return true;
  const haystack = [
    cat,
    item.name || '',
    item.emblem || '',
    item.specialty || '',
    item.tagline || '',
    item.description || '',
    ...(Array.isArray(item.tags) ? item.tags : []),
  ]
    .join(' ')
    .toLowerCase();
  return filterDef.keywords.some((kw) => haystack.includes(kw.toLowerCase()));
}

function resolveArchetypeVariant(
  item: PersonaArchetypeItem,
  desiredVariant: AvatarVisualVariant,
): {
  url: string;
  activeVariant: AvatarVisualVariant;
  availableVariants: AvatarVisualVariant[];
} {
  const variants = item.avatarVariants;
  const availableVariants: AvatarVisualVariant[] = [];
  if (variants) {
    for (const opt of VISUAL_VARIANT_OPTIONS) {
      if (variants[opt.id]) availableVariants.push(opt.id);
    }
  }
  if (variants && variants[desiredVariant]) {
    return {
      url: variants[desiredVariant]!,
      activeVariant: desiredVariant,
      availableVariants,
    };
  }
  if (variants && variants['2d']) {
    return {
      url: variants['2d']!,
      activeVariant: '2d',
      availableVariants,
    };
  }
  const fallbackUrl =
    item.avatarUrl ||
    (item.studio?.preview && !isVideoMediaURL(item.studio.preview) ? item.studio.preview : '');
  return {
    url: fallbackUrl,
    activeVariant: '2d',
    availableVariants,
  };
}

function resolveArchetypeGradient(id: string): string {
  const palettes = [
    '#be123c',
    '#2563eb',
    '#0284c7',
    '#059669',
    '#b45309',
    '#475569',
  ];
  let hash = 0;
  for (let i = 0; i < id.length; i += 1) {
    hash = (hash * 31 + id.charCodeAt(i)) >>> 0;
  }
  return palettes[hash % palettes.length];
}

function ArchetypePortrait({ id, name, avatarUrl }: { id: string; name: string; avatarUrl?: string }) {
  const [broken, setBroken] = useState(false);
  useEffect(() => {
    setBroken(false);
  }, [avatarUrl]);
  if (avatarUrl && !broken) {
    return (
      <img
        className="nisoo-archetype-avatar-img ui-media-thumb"
        src={resolveMediaUrl(avatarUrl)}
        alt={name}
        loading="lazy"
        onError={() => setBroken(true)}
      />
    );
  }
  return (
    <div className="nisoo-archetype-avatar ui-media-thumb" style={{ background: resolveArchetypeGradient(id) }} aria-hidden="true">
      {name.slice(0, 1)}
    </div>
  );
}

function MotionPreview({name, src}: {name: string; src: string}) {
  const btnRef = useRef<HTMLButtonElement>(null);
  const ref = useRef<HTMLVideoElement>(null);
  const [playing, setPlaying] = useState(false);
  const [failed, setFailed] = useState(false);
  const pausedByVisibility = useStageVisibilityPaused(btnRef);

  useEffect(() => {
    if (pausedByVisibility && ref.current && !ref.current.paused) {
      ref.current.pause();
    }
  }, [pausedByVisibility]);

  if (!isVideoMediaURL(src)) {
    return <ArchetypePortrait id={name} name={name} avatarUrl={src} />;
  }
  if (failed) return <span className="nisoo-archetype-avatar ui-media-thumb" style={{background: resolveArchetypeGradient(name)}}>{name.slice(0,1)}</span>;
  return <button ref={btnRef} className="studio-motion ui-media-thumb" type="button" aria-label={`${playing ? '暂停' : '预览'}${name}动作`} onClick={() => {
    const el = ref.current;
    if (el?.paused) void el.play().catch(() => setFailed(true));
    else el?.pause();
  }}>
    <video ref={ref} src={src} playsInline muted preload="metadata" onPlay={() => setPlaying(true)} onPause={() => setPlaying(false)} onError={() => setFailed(true)} />
    <span aria-hidden="true">{playing ? 'Ⅱ' : '▶'}</span>
  </button>;
}

export const PersonaGalleryModal = memo(function PersonaGalleryModal({
  open,
  onOpenChange,
  activePersonaId,
  localPersonas, initialSection, wardrobe, home, onAssetsChanged,
  onPersonaActivated,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  activePersonaId: string;
  localPersonas: Persona[];
  initialSection: WorkshopSection;
  wardrobe: ReactNode;
  home: ReactNode;
  onAssetsChanged: (personaId: string) => void;
  onPersonaActivated: (payload: PersonaGalleryActivatedPayload) => Promise<void> | void;
}) {
  const toast = useToast();
  const dialogRef = useRef<HTMLDialogElement | null>(null);
  const fileInputRef = useRef<HTMLInputElement | null>(null);
  const onOpenChangeRef = useRef(onOpenChange);
  onOpenChangeRef.current = onOpenChange;
  const archetypesAbortRef = useRef<AbortController | null>(null);

  const [search, setSearch] = useState('');
  const [tab, setTab] = useState<GalleryTabId>('puppet');
  const [puppetSeed, setPuppetSeed] = useState<{ url: string; name: string } | null>(null);
  const [globalVariant, setGlobalVariant] = useState<AvatarVisualVariant>('2d');
  const [cardVariants, setCardVariants] = useState<Record<string, AvatarVisualVariant>>({});

  // Tab 1: 精选角色库
  const [archetypes, setArchetypes] = useState<PersonaArchetypeItem[]>([]);
  const [loadingArchetypes, setLoadingArchetypes] = useState(false);
  const [releaseNotice, setReleaseNotice] = useState('');
  const [archetypesError, setArchetypesError] = useState('');
  const [categoryFilter, setCategoryFilter] = useState<CategoryFilterId>('all');
  const [installingId, setInstallingId] = useState('');

  // Tab 2: 导入 SillyTavern 角色卡
  const [dragOver, setDragOver] = useState(false);
  const [cardBusy, setCardBusy] = useState(false);
  const [cardError, setCardError] = useState('');
  const [cardPreview, setCardPreview] = useState<{
    file: File;
    spec: string;
    specVersion: string;
    worldbookCount: number;
    warnings: string[];
    persona: ImportCardPersonaPreview;
    workshopBlueprint?: PersonaWorkshopBlueprint;
  } | null>(null);

  // Tab 3: 六维库 / 极简文本捏角色 + 热改目标
  const [customMode, setCustomMode] = useState<'workshop' | 'simple'>('workshop');
  const [editingPersonaId, setEditingPersonaId] = useState('');
  const [importedBlueprint, setImportedBlueprint] = useState<PersonaWorkshopBlueprint | null>(null);
  const [customName, setCustomName] = useState('');
  const [customTagline, setCustomTagline] = useState('');
  const [customPersonality, setCustomPersonality] = useState('');
  const [customSpeakingStyle, setCustomSpeakingStyle] = useState('');
  const [customVisualDesc, setCustomVisualDesc] = useState('');
  const [creatingCustom, setCreatingCustom] = useState(false);
  const [customError, setCustomError] = useState('');

  const existingPersonaIds = useMemo(() => localPersonas.map(p => p.id), [localPersonas]);
  const existingIdSet = useMemo(
    () => new Set((existingPersonaIds || []).filter(Boolean)),
    [existingPersonaIds],
  );

  const loadArchetypes = useCallback(async () => {
    archetypesAbortRef.current?.abort();
    const controller = new AbortController();
    archetypesAbortRef.current = controller;
    setLoadingArchetypes(true);
    setArchetypesError('');
    try {
      const res = await apiRequest<{ items?: PersonaArchetypeItem[]; unavailable?: number } | PersonaArchetypeItem[]>(
        '/api/v1/companion/persona-archetypes',
        { credentials: 'include', signal: controller.signal },
      );
      if (controller.signal.aborted) return;
      if (!Array.isArray(res) && res.unavailable) setArchetypesError(`${res.unavailable} 个扩展暂不可用，请检查内容或角色身份。`);
      setArchetypes(collectionItems<PersonaArchetypeItem>(res));
    } catch (err) {
      if (controller.signal.aborted) return;
      setArchetypesError(err instanceof Error ? err.message : '加载精选角色库失败，请稍后重试');
    } finally {
      if (!controller.signal.aborted) {
        setLoadingArchetypes(false);
      }
    }
  }, []);

  useEffect(
    () => () => {
      archetypesAbortRef.current?.abort();
    },
    [],
  );

  useEffect(() => {
    const dialog = dialogRef.current;
    if (!dialog) return;
    if (open) {
      if (!dialog.open) dialog.showModal();
    } else if (dialog.open) {
      dialog.close();
    }
  }, [open]);

  useEffect(() => {
    if (open) {
      setTab(initialSection === 'archetypes' ? 'puppet' : initialSection);
      setSearch('');
      setReleaseNotice('');
      setCategoryFilter('all');
      setCardError('');
      setCustomError('');

    } else {
      setEditingPersonaId('');
      setImportedBlueprint(null);
      setPuppetSeed(null);
      setGlobalVariant('2d');
      setCardVariants({});
    }
  }, [open, initialSection]);

  useEffect(() => {
    if (!open) return;
    const onOpenStudio = () => setTab('puppet');
    window.addEventListener('nisoo:open-puppet-studio', onOpenStudio);
    return () => window.removeEventListener('nisoo:open-puppet-studio', onOpenStudio);
  }, [open]);

  const activePersonaName = useMemo(() => {
    const found = localPersonas.find((p) => p.id === activePersonaId);
    return found?.name || activePersonaId || '伙伴';
  }, [activePersonaId, localPersonas]);

  useEffect(() => {
    if (open && tab === 'archetypes') {
      void loadArchetypes();
      return () => {
        archetypesAbortRef.current?.abort();
      };
    }
    return undefined;
  }, [open, tab, loadArchetypes]);

  useEffect(() => {
    const dialog = dialogRef.current;
    if (!dialog) return;
    const onClose = () => onOpenChangeRef.current(false);
    dialog.addEventListener('close', onClose);
    let outsideDown = false;
    const isOutside = (ev: PointerEvent) => {
      const box = dialog.firstElementChild;
      if (!box) return false;
      const r = box.getBoundingClientRect();
      return ev.clientX < r.left || ev.clientX > r.right || ev.clientY < r.top || ev.clientY > r.bottom;
    };
    const onDown = (ev: PointerEvent) => {
      outsideDown = isOutside(ev);
    };
    const onUp = (ev: PointerEvent) => {
      if (outsideDown && isOutside(ev) && dialog.open) dialog.close();
      outsideDown = false;
    };
    dialog.addEventListener('pointerdown', onDown);
    dialog.addEventListener('pointerup', onUp);
    return () => {
      dialog.removeEventListener('close', onClose);
      dialog.removeEventListener('pointerdown', onDown);
      dialog.removeEventListener('pointerup', onUp);
    };
  }, []);

  const allCatalogItems = useMemo(() => {
    const catalog = new Set(archetypes.map((item) => item.personaId || item.id));
    const personal: PersonaArchetypeItem[] = localPersonas
      .filter((p) => !catalog.has(p.id))
      .map((p) => ({ id: p.id, name: p.name || p.id, installed: true, tagline: '我的角色', category: '我的' }));
    return [...archetypes, ...personal];
  }, [archetypes, localPersonas]);

  const categoryCounts = useMemo(() => {
    const counts: Record<CategoryFilterId, number> = {
      all: allCatalogItems.length,
      '我的': 0,
      '模型天团': 0,
      '御姐清冷': 0,
      '甜妹活力': 0,
      '温柔治愈': 0,
      '赛博古风': 0,
    };
    for (const item of allCatalogItems) {
      if (matchesCategory(item, '我的', existingIdSet)) counts['我的'] += 1;
      if (matchesCategory(item, '模型天团', existingIdSet)) counts['模型天团'] += 1;
      if (matchesCategory(item, '御姐清冷', existingIdSet)) counts['御姐清冷'] += 1;
      if (matchesCategory(item, '甜妹活力', existingIdSet)) counts['甜妹活力'] += 1;
      if (matchesCategory(item, '温柔治愈', existingIdSet)) counts['温柔治愈'] += 1;
      if (matchesCategory(item, '赛博古风', existingIdSet)) counts['赛博古风'] += 1;
    }
    return counts;
  }, [allCatalogItems, existingIdSet]);

  const filteredArchetypes = useMemo(
    () => {
      const needle = search.trim().toLowerCase();
      return allCatalogItems.filter((item) => {
        if (!matchesCategory(item, categoryFilter, existingIdSet)) return false;
        if (!needle) return true;
        return [item.name, item.id, item.emblem, item.specialty, item.tagline, item.description, ...(item.tags || [])]
          .join(' ')
          .toLowerCase()
          .includes(needle);
      });
    },
    [allCatalogItems, existingIdSet, categoryFilter, search],
  );

  const changeRelease = async (item: PersonaArchetypeItem, action: 'install' | 'detach' | 'rollback') => {
    const pack = item.studio;
    if (!pack || installingId) return;
    setInstallingId(item.id);
    setReleaseNotice('');
    setArchetypesError('');
    try {
      const revision = action === 'install' ? pack.revision : action === 'rollback' ? pack.previous : '';
      await apiRequest('/api/v1/companion/workshop/character', {
        method: 'POST', body: JSON.stringify({ id: item.id, revision, active: pack.active || '', action }),
      });
      await loadArchetypes();
      onAssetsChanged(item.id);
      setReleaseNotice(`${item.name} · ${action === 'install' ? '扩展已安装' : action === 'rollback' ? '已恢复上一版' : '已移除扩展，保留角色和存档'}`);
    } catch (err) {
      setArchetypesError(err instanceof Error ? err.message : '更新角色失败');
    } finally {
      setInstallingId('');
    }
  };

  const handleInstallArchetype = async (item: PersonaArchetypeItem) => {
    const targetInstalledId = item.personaId || item.id;
    const isInstalled = Boolean(item.installed) || existingIdSet.has(targetInstalledId);

    if (item.studio && !isInstalled) return changeRelease(item, 'install');
    if (isInstalled) {
      await onPersonaActivated({
        personaId: targetInstalledId,
        isNew: false,
      });
      onOpenChange(false);
      return;
    }

    if (installingId) return;
    setInstallingId(item.id);
    setReleaseNotice('');
    setArchetypesError('');
    try {
      const res = await apiRequest<ArchetypeInstallResponse>(
        '/api/v1/companion/persona-archetypes/install',
        {
          method: 'POST',
          credentials: 'include',
          body: JSON.stringify({ archetypeId: item.id }),
        },
      );
      const nextId = res?.personaId || res?.persona?.id || item.id;
      setArchetypes((prev) =>
        prev.map((row) =>
          row.id === item.id ? { ...row, installed: true, personaId: nextId } : row,
        ),
      );
      toast.notify({
        tone: 'success',
        title: `已添加「${item.name}」`,
        description: '已为你打开对话。',
      });
      await onPersonaActivated({
        personaId: nextId,
        persona: res?.persona,
        isNew: true,
      });
      onOpenChange(false);
    } catch (err) {
      const msg = err instanceof Error ? err.message : '添加角色卡失败';
      setArchetypesError(msg);
      toast.notify({
        tone: 'danger',
        title: '添加角色卡失败',
        description: msg,
      });
    } finally {
      setInstallingId('');
    }
  };

  const previewCardFile = async (file: File) => {
    const lower = file.name.toLowerCase();
    if (!lower.endsWith('.png') && !lower.endsWith('.json')) {
      setCardError('仅支持 .png 或 .json 格式的 SillyTavern V2/V3 角色卡文件');
      return;
    }
    setCardBusy(true);
    setCardError('');
    try {
      const form = new FormData();
      form.append('file', file);
      const res = await apiRequest<ImportCardPreviewResponse>(
        '/api/v1/personas/import-card?preview=1&namespace=default',
        {
          method: 'POST',
          credentials: 'include',
          body: form,
        },
      );
      setCardPreview({
        file,
        spec: res?.spec || 'chara_card_v3',
        specVersion: res?.specVersion || '3.0',
        worldbookCount: Number(res?.worldbookCount || 0),
        warnings: Array.isArray(res?.warnings) ? res.warnings : [],
        persona: res?.persona || { name: file.name.replace(/\.[^.]+$/, '') },
        workshopBlueprint: res?.workshopBlueprint,
      });
    } catch (err) {
      setCardPreview(null);
      setCardError(err instanceof Error ? err.message : '角色卡解析失败，请检查文件格式');
    } finally {
      setCardBusy(false);
    }
  };

  const handleCardFileInput = (ev: ChangeEvent<HTMLInputElement>) => {
    const file = ev.target.files?.[0];
    ev.target.value = '';
    if (file) void previewCardFile(file);
  };

  const handleCardDrop = (ev: DragEvent<HTMLDivElement>) => {
    ev.preventDefault();
    setDragOver(false);
    const file = ev.dataTransfer.files?.[0];
    if (file) void previewCardFile(file);
  };

  const handleConfirmImportCard = async () => {
    if (!cardPreview || cardBusy) return;
    setCardBusy(true);
    setCardError('');
    try {
      const form = new FormData();
      form.append('file', cardPreview.file);
      const res = await apiRequest<ImportCardConfirmResponse>(
        '/api/v1/personas/import-card?namespace=default',
        {
          method: 'POST',
          credentials: 'include',
          body: form,
        },
      );
      const nextId = res?.persona?.id || res?.personaId || '';
      if (!nextId) {
        throw new Error('导入成功但未返回角色 ID，请刷新后在角色列表中切换');
      }
      const importedName = res?.persona?.name || cardPreview.persona.name;
      toast.notify({
        tone: 'success',
        title: `已导入「${importedName}」`,
        description: `共写入 ${res?.worldbookCount ?? cardPreview.worldbookCount} 条世界书设定，马上开始对话。`,
      });
      setCardPreview(null);
      await onPersonaActivated({
        personaId: nextId,
        persona: res?.persona,
        isNew: true,
      });
      onOpenChange(false);
    } catch (err) {
      const msg = err instanceof Error ? err.message : '导入角色卡失败';
      setCardError(msg);
      toast.notify({
        tone: 'danger',
        title: '导入角色卡失败',
        description: msg,
      });
    } finally {
      setCardBusy(false);
    }
  };

  const handleSubmitCustom = async (ev: FormEvent) => {
    ev.preventDefault();
    if (creatingCustom) return;
    const cleanName = customName.trim();
    if (!cleanName) {
      setCustomError('请先填写角色名称');
      return;
    }
    setCreatingCustom(true);
    setCustomError('');
    try {
      const res = await apiRequest<ArchetypeInstallResponse>(
        '/api/v1/companion/persona-archetypes/install',
        {
          method: 'POST',
          credentials: 'include',
          body: JSON.stringify({
            custom: {
              name: cleanName,
              tagline: customTagline.trim(),
              personality: customPersonality.trim(),
              speakingStyle: customSpeakingStyle.trim(),
              visualDescription: customVisualDesc.trim(),
            },
          }),
        },
      );
      const nextId = res?.personaId || res?.persona?.id || '';
      if (!nextId) {
        throw new Error('角色创建成功但未返回角色 ID');
      }
      toast.notify({
        tone: 'success',
        title: `已创建专属角色「${cleanName}」`,
        description: '已自动配置拟人红线、音色与形象底座，立即开聊。',
      });
      setCustomName('');
      setCustomTagline('');
      setCustomPersonality('');
      setCustomSpeakingStyle('');
      setCustomVisualDesc('');
      await onPersonaActivated({
        personaId: nextId,
        persona: res?.persona,
        isNew: true,
      });
      onOpenChange(false);
    } catch (err) {
      const msg = err instanceof Error ? err.message : '创建角色失败';
      setCustomError(msg);
      toast.notify({
        tone: 'danger',
        title: '创建专属角色失败',
        description: msg,
      });
    } finally {
      setCreatingCustom(false);
    }
  };

  const [moreTabsOpen, setMoreTabsOpen] = useState(false);
  const isSecondaryTab = tab === 'expressions' || tab === 'lookbook' || tab === 'import' || tab === 'custom';

  return (
    <dialog
      ref={dialogRef}
      className="nisoo-gallery-dialog"
      aria-label="创意工坊"
    >
      <div className={`nisoo-gallery-frame${tab === 'puppet' || (tab === 'custom' && customMode === 'workshop') ? ' is-workshop' : ''}`}>
        <header className="nisoo-gallery-head">
          <div className="nisoo-gallery-title-wrap">
            <span className="nisoo-gallery-title-badge" aria-hidden="true">
              <Store size={16} />
            </span>
            <div>
              <h2>2.5D 外观</h2>
              <p>
                {tab === 'home'
                  ? '选一件家具，带回家园摆放。'
                  : tab === 'wardrobe'
                    ? '为当前伙伴切换主题装扮与舞台氛围。'
                    : '选用官方出厂精调 2.5D 成品，或上传自用立绘。'}
              </p>
            </div>
          </div>
          <button
            type="button"
            className="nisoo-icon-circle-sm"
            onClick={() => onOpenChange(false)}
            aria-label="关闭外观工坊"
            autoFocus
          >
            <X size={16} />
          </button>
        </header>

        <div className="nisoo-gallery-tabs">
          <UiTabs
            className="nisoo-gallery-tabs-seg"
            variant="segment"
            size="sm"
            hidePanels
            label="外观与工坊分类"
            value={tab}
            onValueChange={(next) => {
              setTab(next as GalleryTabId);
              setMoreTabsOpen(false);
            }}
            items={[
              { value: 'puppet', label: '2.5D 形象' },
              { value: 'wardrobe', label: '装扮' },
              { value: 'home', label: '家居' },
            ]}
          />
          <button
            type="button"
            className={`nisoo-gallery-tab${moreTabsOpen || isSecondaryTab ? ' is-active' : ''}`}
            aria-expanded={moreTabsOpen || isSecondaryTab}
            onClick={() => setMoreTabsOpen((v) => !v)}
          >
            <SlidersHorizontal size={14} />
            <span>{moreTabsOpen || isSecondaryTab ? '收起进阶' : '更多工坊'}</span>
          </button>
        </div>

        {moreTabsOpen || isSecondaryTab ? (
          <div className="nisoo-gallery-tabs is-secondary">
            <UiTabs
              className="nisoo-gallery-tabs-seg"
              variant="segment"
              size="sm"
              hidePanels
              label="进阶创意工坊"
              value={tab}
              onValueChange={(next) => setTab(next as GalleryTabId)}
              items={[
                { value: 'expressions', label: '表情工坊' },
                { value: 'lookbook', label: '穿搭图鉴' },
                { value: 'import', label: '角色包' },
              ]}
            />
          </div>
        ) : null}

        <div className="nisoo-gallery-body" key={tab}>
          {open && tab === 'wardrobe' && <div role="tabpanel" aria-label="装扮">{wardrobe}</div>}
          {open && tab === 'lookbook' && (
            <div className="nisoo-gallery-pane" role="tabpanel" aria-label="穿搭图鉴">
              <Suspense fallback={<UiSkeleton lines={5} />}>
                <PersonaLookbookPanel
                  personaId={activePersonaId || 'aqi'}
                  personaName={activePersonaName}
                />
              </Suspense>
            </div>
          )}
          {open && tab === 'expressions' && (
            <div className="nisoo-gallery-pane" role="tabpanel" aria-label="表情工坊">
              <Suspense fallback={<UiSkeleton lines={5} />}>
                <ExpressionPackStudio
                  personaId={activePersonaId || 'aqi'}
                  personaName={activePersonaName}
                  onUpdated={() => onAssetsChanged(activePersonaId || 'aqi')}
                />
              </Suspense>
            </div>
          )}
          {open && tab === 'puppet' && (
            <div className="nisoo-gallery-pane" role="tabpanel" aria-label="动效工坊">
              <Suspense fallback={<UiSkeleton lines={5} />}>
                <PuppetStudioPanel
                  personaId={activePersonaId || 'aqi'}
                  personaName={activePersonaName}
                  initialPortraitUrl={puppetSeed?.url}
                  initialPortraitName={puppetSeed?.name}
                  onApplied={() => onAssetsChanged(activePersonaId || 'aqi')}
                />
              </Suspense>
            </div>
          )}
          {open && tab === 'home' && <div role="tabpanel" aria-label="家居">{home}</div>}
          {tab === 'archetypes' ? (
            <div className="nisoo-gallery-pane" role="tabpanel" aria-label="精选角色库">
              <label className="studio-search"><Search size={16}/><input type="search" aria-label="搜索角色" placeholder="搜索名字、性格或故事" value={search} onChange={e => setSearch(e.target.value)}/><small className="tabular-nums"><UiRollingNumber value={filteredArchetypes.length} /> 位</small></label>
              <div className="nisoo-gallery-filter-bar">
                <div className="nisoo-gallery-filters" role="group" aria-label="按风格筛选">
                  {CATEGORY_FILTERS.map((cat) => (
                    <button
                      key={cat.id}
                      type="button"
                      className={`nisoo-gallery-filter-chip${categoryFilter === cat.id ? ' is-active' : ''}`}
                      onClick={() => setCategoryFilter(cat.id)}
                    >
                      <span>{cat.label}</span>
                      {allCatalogItems.length > 0 ? (
                        <span className="nisoo-gallery-filter-count" aria-hidden="true">
                          {categoryCounts[cat.id]}
                        </span>
                      ) : null}
                    </button>
                  ))}
                </div>
                <div className="nisoo-gallery-toolbar-right">
                  <div className="nisoo-variant-switcher" role="group" aria-label="切换角色视觉形态">
                    {VISUAL_VARIANT_OPTIONS.map((opt) => (
                      <button
                        key={opt.id}
                        type="button"
                        className={`nisoo-variant-pill${globalVariant === opt.id ? ' is-active' : ''}`}
                        aria-pressed={globalVariant === opt.id}
                        onClick={() => {
                          setGlobalVariant(opt.id);
                          setCardVariants({});
                        }}
                      >
                        {opt.label}
                      </button>
                    ))}
                  </div>
                  {activePersonaId ? (
                    <button
                      type="button"
                      className="nisoo-soft-pill-sm"
                      onClick={() => {
                        setImportedBlueprint(null);
                        setEditingPersonaId(activePersonaId);
                        setCustomMode('workshop');
                        setTab('custom');
                      }}
                      title="对当前聊天角色进行 6 维积木热改并保留记忆"
                    >
                      <SlidersHorizontal size={12.5} />
                      <span>编辑当前角色</span>
                    </button>
                  ) : null}
                  <button
                    type="button"
                    className="nisoo-soft-pill-sm"
                    onClick={() => void loadArchetypes()}
                    disabled={loadingArchetypes}
                    title="刷新精选角色库"
                  >
                    <RefreshCw size={12.5} className={loadingArchetypes ? 'nisoo-spin' : ''} />
                    <span>刷新</span>
                  </button>
                </div>
              </div>

              {releaseNotice && <div className="studio-notice" role="status">{releaseNotice}</div>}
              {archetypesError ? (
                <div className="nisoo-settings-alert is-err">
                  {archetypesError}
                </div>
              ) : null}

              {loadingArchetypes && archetypes.length === 0 ? (
                <div className="nisoo-gallery-empty">
                  <LoaderCircle size={22} className="nisoo-spin" />
                  <span>正在加载精选拟人角色库…</span>
                </div>
              ) : filteredArchetypes.length === 0 ? (
                <div className="nisoo-gallery-empty">
                  <Users size={20} />
                  <span>没有匹配的角色</span><button type="button" className="nisoo-soft-pill-sm" onClick={() => { setSearch(''); setCategoryFilter('all'); }}>清除筛选</button>
                </div>
              ) : (
                <div className="nisoo-gallery-grid">
                  {filteredArchetypes.map((item, idx) => {
                    const targetId = item.personaId || item.id;
                    const installed = Boolean(item.installed) || existingIdSet.has(targetId);
                    const isCurrent = targetId === activePersonaId;
                    const isBusy = installingId === item.id;
                    const desiredVariant = cardVariants[item.id] ?? globalVariant;
                    const resolvedMedia = resolveArchetypeVariant(item, desiredVariant);
                    const puppetSourceUrl = resolvedMedia.url;
                    const useStudioMotion =
                      open &&
                      Boolean(item.studio) &&
                      resolvedMedia.activeVariant === '2d';
                    const cardStyle = {
                      '--stagger': Math.min(idx, 8),
                      ...(item.accentColor ? { '--card-accent': item.accentColor } : {}),
                    } as CSSProperties;
                    return (
                      <UiCraftCard
                        key={item.id}
                        surface="porcelain"
                        feel="fluid"
                        className={`nisoo-archetype-shell${installed ? ' is-installed' : ''}`}
                        innerClassName={`nisoo-archetype-card${installed ? ' is-installed' : ''}${puppetSourceUrl ? ' has-portrait' : ''}`}
                        style={cardStyle}
                      >
                        <div className="nisoo-archetype-card-top">
                          <div className="nisoo-archetype-portrait-col">
                            {useStudioMotion && item.studio ? (
                              <MotionPreview name={item.name} src={resolveMediaUrl(item.studio.preview)} />
                            ) : (
                              <ArchetypePortrait
                                id={item.id}
                                name={item.name}
                                avatarUrl={resolvedMedia.url || item.avatarUrl}
                              />
                            )}
                            {resolvedMedia.availableVariants.length > 1 ? (
                              <div
                                className="nisoo-archetype-variant-row"
                                role="group"
                                aria-label={`${item.name}形象形态`}
                              >
                                {VISUAL_VARIANT_OPTIONS.filter((opt) =>
                                  resolvedMedia.availableVariants.includes(opt.id),
                                ).map((opt) => (
                                  <button
                                    key={opt.id}
                                    type="button"
                                    className={`nisoo-archetype-variant-btn${resolvedMedia.activeVariant === opt.id ? ' is-active' : ''}`}
                                    aria-pressed={resolvedMedia.activeVariant === opt.id}
                                    onClick={() =>
                                      setCardVariants((prev) => ({
                                        ...prev,
                                        [item.id]: opt.id,
                                      }))
                                    }
                                    title={`切换「${item.name}」为${opt.label}`}
                                  >
                                    {opt.shortLabel}
                                  </button>
                                ))}
                              </div>
                            ) : null}
                          </div>
                          <div className="nisoo-archetype-head-meta">
                            <div className="nisoo-archetype-name-row">
                              <h3>{item.name}</h3>
                              {installed ? (
                                <span className="nisoo-archetype-status-badge">
                                  <Check size={11} />
                                  <span>{isCurrent ? '当前对话中' : '已安装'}</span>
                                </span>
                              ) : item.category ? (
                                <span className="nisoo-archetype-cat-badge">{item.category}</span>
                              ) : null}
                            </div>
                            {item.emblem || item.specialty ? (
                              <div className="nisoo-archetype-emblem-row">
                                {item.emblem ? (
                                  <span className="nisoo-archetype-emblem-pill" title={`角色标识：${item.emblem}`}>
                                    <Sparkles size={11} aria-hidden="true" />
                                    <span>{item.emblem}</span>
                                  </span>
                                ) : null}
                                {item.specialty ? (
                                  <span className="nisoo-archetype-specialty-pill">{item.specialty}</span>
                                ) : null}
                              </div>
                            ) : null}
                            {item.tagline ? (
                              <p className="nisoo-archetype-tagline">{item.studio ? item.tags?.slice(1, 4).join(' · ') || item.tagline : item.tagline}</p>
                            ) : null}
                          </div>
                        </div>

                        {!item.studio && item.description ? (
                          <p className="nisoo-archetype-desc">{item.description}</p>
                        ) : null}

                        {item.firstMessage ? (
                          <p className="nisoo-archetype-quote" title={item.firstMessage}>
                            “{item.firstMessage}”
                          </p>
                        ) : null}

                        {!item.studio && Array.isArray(item.tags) && item.tags.length > 0 ? (
                          <div className="nisoo-archetype-tags">
                            {item.tags.slice(0, 2).map((tag) => (
                              <span key={tag} className="nisoo-archetype-tag">
                                {tag}
                              </span>
                            ))}
                          </div>
                        ) : null}

                        {item.studio && <div className="studio-release">
                          <small>{item.studio.sampleCount} 条对白 · {item.studio.stateCount} 段动作</small>
                          {installed && item.studio.active !== item.studio.revision && <button type="button" disabled={!!installingId} onClick={() => void changeRelease(item, 'install')}>{item.studio.active ? '更新扩展' : '安装扩展'}</button>}
                          {item.studio.previous && <button type="button" disabled={!!installingId} onClick={() => void changeRelease(item, 'rollback')}>恢复上一版</button>}
                          {item.studio.active && <button type="button" disabled={!!installingId} title="保留角色、聊天和家园" onClick={() => void changeRelease(item, 'detach')}>移除扩展</button>}
                        </div>}
                        <div className="nisoo-archetype-footer">
                          {item.voiceHint ? (
                            <span className="nisoo-archetype-voice-hint" title={item.voiceHint}>
                              {item.voiceHint}
                            </span>
                          ) : (
                            <span className="nisoo-archetype-voice-hint">{item.studio ? item.studio.active ? '扩展已安装' : '支持动作预览' : item.category === '我的' ? '个人角色' : '内置角色'}</span>
                          )}
                          {installed ? (
                            <div className="nisoo-archetype-footer-actions">
                              {puppetSourceUrl ? (
                                <button
                                  type="button"
                                  className="nisoo-soft-pill-sm"
                                  disabled={Boolean(installingId)}
                                  onClick={() => {
                                    setPuppetSeed({ url: resolveMediaUrl(puppetSourceUrl), name: item.name });
                                    setTab('puppet');
                                  }}
                                  title={`在动效工坊试玩 ${item.name} 2.5D 立绘`}
                                >
                                  <Sparkles size={12.5} />
                                  <span>动效</span>
                                </button>
                              ) : null}
                              <button
                                type="button"
                                className="nisoo-soft-pill-sm"
                                disabled={Boolean(installingId)}
                                onClick={() => {
                                  setImportedBlueprint(null);
                                  setEditingPersonaId(targetId);
                                  setCustomMode('workshop');
                                  setTab('custom');
                                }}
                                title="在 6 维工坊中热改该角色并导出 CCv3"
                              >
                                <SlidersHorizontal size={12.5} />
                                <span>编辑</span>
                              </button>
                              <button
                                type="button"
                                className="nisoo-soft-pill-sm"
                                disabled={Boolean(installingId)}
                                onClick={() => void handleInstallArchetype(item)}
                              >
                                {isBusy ? (
                                  <>
                                    <LoaderCircle size={13} className="nisoo-spin" />
                                    <span>切换中…</span>
                                  </>
                                ) : (
                                  <>
                                    <MessageCircle size={13} />
                                    <span>去聊天</span>
                                  </>
                                )}
                              </button>
                            </div>
                          ) : (
                            <div className="nisoo-archetype-footer-actions">
                              {puppetSourceUrl ? (
                                <button
                                  type="button"
                                  className="nisoo-soft-pill-sm"
                                  disabled={Boolean(installingId)}
                                  onClick={() => {
                                    setPuppetSeed({ url: resolveMediaUrl(puppetSourceUrl), name: item.name });
                                    setTab('puppet');
                                  }}
                                  title={`在动效工坊试玩 ${item.name} 2.5D 立绘`}
                                >
                                  <Sparkles size={12.5} />
                                  <span>动效</span>
                                </button>
                              ) : null}
                              <button
                                type="button"
                                className="nisoo-primary-pill-sm"
                                disabled={Boolean(installingId)}
                                onClick={() => void handleInstallArchetype(item)}
                              >
                                {isBusy ? (
                                  <>
                                    <LoaderCircle size={13} className="nisoo-spin" />
                                    <span>添加中…</span>
                                  </>
                                ) : (
                                  <>
                                    <Plus size={13} />
                                    <span>{item.studio ? '安装角色' : '添加并开聊'}</span>
                                  </>
                                )}
                              </button>
                            </div>
                          )}
                        </div>
                      </UiCraftCard>
                    );
                  })}
                </div>
              )}
            </div>
          ) : null}

          {tab === 'import' ? (
            <div className="nisoo-gallery-pane" role="tabpanel" aria-label="角色导入与导出">
              <Suspense
                fallback={
                  <div className="nisoo-gallery-empty">
                    <LoaderCircle size={20} className="nisoo-spin" />
                    <span>正在加载角色包工具…</span>
                  </div>
                }
              >
                <NisooPackDialog embedded open={open} onOpenChange={onOpenChange} personas={localPersonas}
                  defaultPersonaId={activePersonaId} onChanged={() => onAssetsChanged(activePersonaId)} />
              </Suspense>
              <details className="workshop-card-compat" open={!!cardPreview || undefined}>
              <summary>导入 PNG、V2 卡或转入六维库编辑</summary>
              <input
                ref={fileInputRef}
                type="file"
                accept=".png,.json,application/json,image/png"
                hidden
                onChange={handleCardFileInput}
              />

              {cardError ? (
                <div className="nisoo-settings-alert is-err">{cardError}</div>
              ) : null}

              {!cardPreview ? (
                <div
                  className={`nisoo-card-dropzone${dragOver ? ' is-drag-over' : ''}`}
                  onDragOver={(ev) => {
                    ev.preventDefault();
                    setDragOver(true);
                  }}
                  onDragLeave={() => setDragOver(false)}
                  onDrop={handleCardDrop}
                  onClick={() => !cardBusy && fileInputRef.current?.click()}
                  role="button"
                  tabIndex={0}
                  onKeyDown={(ev) => {
                    if ((ev.key === 'Enter' || ev.key === ' ') && !cardBusy) {
                      ev.preventDefault();
                      fileInputRef.current?.click();
                    }
                  }}
                >
                  <div className="nisoo-card-dropzone-icon">
                    {cardBusy ? <LoaderCircle size={24} className="nisoo-spin" /> : <FileJson size={24} />}
                  </div>
                  <strong>
                    {cardBusy ? '正在解析角色卡结构与内嵌世界书…' : '拖拽或点击选择 SillyTavern 角色卡'}
                  </strong>
                  <p>
                    支持 <code>.png</code>（内嵌 chara / ccv3 数据块）与 <code>.json</code> V2/V3 角色卡，自动匹配语音与形象底座
                  </p>
                  <span className="nisoo-primary-pill-sm">
                    <Upload size={13} />
                    <span>选择角色卡文件</span>
                  </span>
                </div>
              ) : (
                <div className="nisoo-card-preview-box">
                  <div className="nisoo-card-preview-head">
                    {cardPreview.persona.avatarDataUri ? (
                      <img
                        src={cardPreview.persona.avatarDataUri}
                        alt={cardPreview.persona.name}
                        className="nisoo-card-preview-thumb ui-media-thumb"
                      />
                    ) : (
                      <div
                        className="nisoo-archetype-avatar is-lg ui-media-thumb"
                        style={{ background: resolveArchetypeGradient(cardPreview.persona.name) }}
                        aria-hidden="true"
                      >
                        {(cardPreview.persona.name || '卡').slice(0, 1)}
                      </div>
                    )}
                    <div className="nisoo-card-preview-meta">
                      <div className="nisoo-archetype-name-row">
                        <h3>{cardPreview.persona.name}</h3>
                        <span className="nisoo-archetype-cat-badge">
                          {cardPreview.spec} ({cardPreview.specVersion})
                        </span>
                      </div>
                      <p className="nisoo-card-preview-sub">
                        内嵌世界书 {cardPreview.worldbookCount} 条
                        {cardPreview.persona.creator ? ` · 作者：${cardPreview.persona.creator}` : ''}
                        {` · 文件：${cardPreview.file.name}`}
                      </p>
                    </div>
                  </div>

                  <div className="nisoo-card-preview-details">
                    <div>
                      <strong>角色简介</strong>
                      <p>{cardPreview.persona.description || '未提供简介（导入后可在右侧人设栏补充）'}</p>
                    </div>
                    {cardPreview.persona.personality ? (
                      <div>
                        <strong>性格摘要</strong>
                        <p>{cardPreview.persona.personality}</p>
                      </div>
                    ) : null}
                  </div>

                  {cardPreview.warnings.length > 0 ? (
                    <div className="nisoo-card-preview-warn">
                      提醒：{cardPreview.warnings.join('；')}
                    </div>
                  ) : null}

                  <div className="nisoo-card-preview-actions">
                    <button
                      type="button"
                      className="nisoo-soft-pill-sm"
                      disabled={cardBusy}
                      onClick={() => {
                        setCardPreview(null);
                        setCardError('');
                        fileInputRef.current?.click();
                      }}
                    >
                      重新选择文件
                    </button>
                    {cardPreview.workshopBlueprint ? (
                      <button
                        type="button"
                        className="nisoo-soft-pill-sm"
                        disabled={cardBusy}
                        onClick={() => {
                          setEditingPersonaId('');
                          setImportedBlueprint(cardPreview.workshopBlueprint || null);
                          setCustomMode('workshop');
                          setTab('custom');
                        }}
                      >
                        <Blocks size={13} />
                        <span>加载进 6 维工坊魔改</span>
                      </button>
                    ) : null}
                    <button
                      type="button"
                      className="nisoo-primary-pill-sm"
                      disabled={cardBusy}
                      onClick={() => void handleConfirmImportCard()}
                    >
                      {cardBusy ? (
                        <>
                          <LoaderCircle size={13} className="nisoo-spin" />
                          <span>导入中…</span>
                        </>
                      ) : (
                        <>
                          <span>确认导入并开聊</span>
                          <ArrowRight size={13} />
                        </>
                      )}
                    </button>
                  </div>
                </div>
              )}
              </details>
            </div>
          ) : null}

          {tab === 'custom' ? (
            customMode === 'workshop' ? (
              <Suspense
                fallback={
                  <div className="nisoo-gallery-empty">
                    <LoaderCircle size={20} className="nisoo-spin" />
                    <span>正在加载六维角色工坊…</span>
                  </div>
                }
              >
                <PersonaWorkshopPanel
                  active={open && tab === 'custom' && customMode === 'workshop'}
                  editPersonaId={editingPersonaId}
                  importedBlueprint={importedBlueprint}
                  onClearEditMode={() => {
                    setEditingPersonaId('');
                    setImportedBlueprint(null);
                  }}
                  onActivated={onPersonaActivated}
                  onCloseModal={() => onOpenChange(false)}
                  onSwitchToSimpleForm={() => setCustomMode('simple')}
                />
              </Suspense>
            ) : (
              <form className="nisoo-gallery-pane nisoo-custom-form" onSubmit={(ev) => void handleSubmitCustom(ev)}>
                <div className="nisoo-custom-template-row nisoo-workshop-simple-bar">
                  <div className="nisoo-workshop-simple-chips">
                    <span>灵感快填：</span>
                    {CUSTOM_QUICK_TEMPLATES.map((tpl) => (
                      <button
                        key={tpl.label}
                        type="button"
                        className="nisoo-gallery-filter-chip"
                        onClick={() => {
                          setCustomName(tpl.name);
                          setCustomTagline(tpl.tagline);
                          setCustomPersonality(tpl.personality);
                          setCustomSpeakingStyle(tpl.speakingStyle);
                          setCustomVisualDesc(tpl.visualDescription);
                          setCustomError('');
                        }}
                      >
                        {tpl.label}
                      </button>
                    ))}
                  </div>
                  <button
                    type="button"
                    className="nisoo-soft-pill-sm"
                    onClick={() => setCustomMode('workshop')}
                  >
                    <Blocks size={12.5} />
                    <span>切回六维库</span>
                  </button>
                </div>

              {customError ? (
                <div className="nisoo-settings-alert is-err">{customError}</div>
              ) : null}

              <div className="nisoo-custom-form-grid">
                <label className="nisoo-custom-field">
                  <span>
                    角色名 <em>*</em>
                  </span>
                  <input
                    type="text"
                    value={customName}
                    onChange={(e) => setCustomName(e.target.value)}
                    placeholder="例如：苏晚、夏星野、林栖"
                    maxLength={40}
                    required
                  />
                </label>

                <label className="nisoo-custom-field">
                  <span>一句话标语</span>
                  <input
                    type="text"
                    value={customTagline}
                    onChange={(e) => setCustomTagline(e.target.value)}
                    placeholder="例如：深夜居酒屋老板娘 · 温酒听你吐槽"
                    maxLength={80}
                  />
                </label>
              </div>

              <label className="nisoo-custom-field">
                <span>性格设定</span>
                <textarea
                  rows={3}
                  value={customPersonality}
                  onChange={(e) => setCustomPersonality(e.target.value)}
                  placeholder="描述 Ta 的性格底色、反差感、相处边界与对你的态度（如：嘴硬护短、敏锐共情、绝不说教）…"
                />
              </label>

              <label className="nisoo-custom-field">
                <span>说话口吻提示</span>
                <input
                  type="text"
                  value={customSpeakingStyle}
                  onChange={(e) => setCustomSpeakingStyle(e.target.value)}
                  placeholder="例如：短句日常口语、略带慵懒调侃、禁用说明书腔与客服腔"
                />
              </label>

              <label className="nisoo-custom-field">
                <span>外貌形象描述</span>
                <textarea
                  rows={2}
                  value={customVisualDesc}
                  onChange={(e) => setCustomVisualDesc(e.target.value)}
                  placeholder="描述发型、穿搭、神态或光影氛围（后续换装/生图会自动沿用这段外貌底座）…"
                />
              </label>

              <div className="nisoo-custom-form-footer">
                <span className="nisoo-custom-form-tip">
                  创建后自动注入去 AI 味拟人红线与匹配音色，无需额外配置即可开聊
                </span>
                <button
                  type="submit"
                  className="nisoo-primary-pill-sm"
                  disabled={creatingCustom}
                >
                  {creatingCustom ? (
                    <>
                      <LoaderCircle size={13} className="nisoo-spin" />
                      <span>创建中…</span>
                    </>
                  ) : (
                    <>
                      <Wand2 size={13} />
                      <span>创建角色并开聊</span>
                    </>
                  )}
                </button>
              </div>
            </form>
            )
          ) : null}
        </div>
      </div>
    </dialog>
  );
});
