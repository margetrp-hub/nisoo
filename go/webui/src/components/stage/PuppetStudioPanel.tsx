import {
  UiAlert,
  UiBadge,
  UiButton,
  UiCopyButton,
  useToast,
} from '@ai-design-system/react';
import {
  CheckCircle2,
  ChevronDown,
  Crosshair,
  Download,
  Eye,
  FolderOpen,
  ImagePlus,
  Layers,
  MessageCircle,
  Mic,
  MicOff,
  RotateCcw,
  ScanEye,
  SlidersHorizontal,
  Sparkles,
  Trash2,
  Wand2,
} from 'lucide-react';
import {
  memo,
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ChangeEvent,
} from 'react';
import {
  decomposePuppetPortrait,
  deletePuppetPack,
  fetchAvatarPack,
  fetchOfficialPretunedRegistry,
  fetchPuppetPrompts,
  getOfficialPretunedPuppetList,
  resolveOfficialPretunedPuppet,
  subscribeOfficialPretunedRegistry,
  uploadPuppetPack,
  type AvatarPackInfo,
  type OfficialPretunedPuppetEntry,
  type PuppetPromptPartSpec,
} from './avatarPackApi';
import { NISOO_FEATURES } from '../../config/nisooConfig';
import {
  createDefaultPortraitManifest,
  DEFAULT_PUPPET_POSE,
  inferPartSpecFromFilename,
  normalizePuppetManifest,
  PUPPET_EXPRESSION_PRESETS,
  resolvePuppetAssetUrl,
  type PuppetExpressionId,
  type PuppetManifestV1,
  type PuppetPartSpec,
  type PuppetPoseParams,
  type RestPoseDiffReport,
} from './puppetEngine';
import { PuppetStageCanvas, type PuppetStageCanvasHandle } from './PuppetStageCanvas';
import '../../styles/puppet-studio.css';

type OfficialPortraitGroup = '模型天团' | '经典原创';
type PortraitGroupFilter = 'all' | 'flagship' | 'classic';
type PortraitStyleVariant = '2d' | '3d' | 'realistic';

const PORTRAIT_STYLE_TABS: ReadonlyArray<{ id: PortraitStyleVariant; label: string }> =
  NISOO_FEATURES.experimental3DStage
    ? [
        { id: '2d', label: '二次元' },
        { id: '3d', label: '3D 形象' },
        { id: 'realistic', label: '真人写实' },
      ]
    : [
        { id: '2d', label: '二次元' },
        { id: 'realistic', label: '真人写实' },
      ];

type OfficialPortraitEntry = {
  id: string;
  label: string;
  emblem: string;
  group: OfficialPortraitGroup;
  url: string;
};

const OFFICIAL_PORTRAITS: ReadonlyArray<OfficialPortraitEntry> = [
  // 模型天团 (9)
  { id: 'doubao', label: 'SEED豆包', emblem: '红围巾 · 萌芽种子', group: '模型天团', url: '/avatars/ensemble/doubao.webp' },
  { id: 'glm', label: 'G小谱', emblem: '电光蓝 Z-棱镜立方', group: '模型天团', url: '/avatars/ensemble/glm.webp' },
  { id: 'qwen', label: '千问大小姐', emblem: '紫蓝六瓣星结玉佩', group: '模型天团', url: '/avatars/ensemble/qwen.webp' },
  { id: 'grok', label: 'X妹', emblem: '斜切日食环 Ø · X扣', group: '模型天团', url: '/avatars/ensemble/grok.webp' },
  { id: 'cmei', label: 'C妹', emblem: '暖陶金 12 芒星', group: '模型天团', url: '/avatars/ensemble/cmei.webp' },
  { id: 'gmei', label: 'G妹', emblem: '白玉龙角 · 翡翠旋结', group: '模型天团', url: '/avatars/ensemble/gmei.webp' },
  { id: 'hajimi', label: '哈吉米', emblem: '异色瞳猫耳 · ✦', group: '模型天团', url: '/avatars/ensemble/hajimi.webp' },
  { id: 'kmei', label: 'K妹', emblem: '银色弯月星轨', group: '模型天团', url: '/avatars/ensemble/kmei.webp' },
  { id: 'dafeiyu', label: '大肥鱼', emblem: '蓝白女仆 · 小蓝鲸', group: '模型天团', url: '/avatars/ensemble/dafeiyu.webp' },
  // 经典原创 (10)
  { id: 'su-wan', label: '苏晚', emblem: '暖黄灯笼 · 梅花木簪', group: '经典原创', url: '/avatars/archetypes/su-wan.webp' },
  { id: 'xia-xingye', label: '夏星野', emblem: '白粉耳机 · 准星徽', group: '经典原创', url: '/avatars/archetypes/xia-xingye.webp' },
  { id: 'lin-zhixia', label: '林知夏', emblem: '琥珀梨涡 · 茉莉花签', group: '经典原创', url: '/avatars/archetypes/lin-zhixia.webp' },
  { id: 'shen-qinghan', label: '沈清寒', emblem: '霜雪玉冠 · 青云剑穗', group: '经典原创', url: '/avatars/archetypes/shen-qinghan.webp' },
  { id: 'chen-jianan', label: '陈迦南', emblem: '卡其风衣 · 银盾警徽', group: '经典原创', url: '/avatars/archetypes/chen-jianan.webp' },
  { id: 'bai-luowei', label: '白洛薇', emblem: '香槟丝缎 · 黑玫瑰珍珠', group: '经典原创', url: '/avatars/archetypes/bai-luowei.webp' },
  { id: 'taotaonai', label: '桃桃奈', emblem: '樱粉双马尾 · 草莓星夹', group: '经典原创', url: '/avatars/archetypes/taotaonai.webp' },
  { id: 'zero-cyber', label: '零', emblem: '暗金义眼 · 赛博蛇杖', group: '经典原创', url: '/avatars/archetypes/zero-cyber.webp' },
  { id: 'gu-yan', label: '顾言', emblem: '细金丝镜 · 律政天平', group: '经典原创', url: '/avatars/archetypes/gu-yan.webp' },
  { id: 'lu-yao', label: '陆遥', emblem: '灰褐狼尾 · 贝斯拨片', group: '经典原创', url: '/avatars/archetypes/lu-yao.webp' },
];

const PORTRAIT_GROUP_TABS: ReadonlyArray<{ id: PortraitGroupFilter; label: string; count: number }> = [
  { id: 'all', label: '全部', count: OFFICIAL_PORTRAITS.length },
  {
    id: 'flagship',
    label: '模型天团',
    count: OFFICIAL_PORTRAITS.filter((item) => item.group !== '经典原创').length,
  },
  {
    id: 'classic',
    label: '经典原创',
    count: OFFICIAL_PORTRAITS.filter((item) => item.group === '经典原创').length,
  },
];

function resolveOfficialPortraitUrl(item: OfficialPortraitEntry, style: PortraitStyleVariant): string {
  if (item.group !== '经典原创') {
    if (style === '3d') return `/avatars/ensemble-3d/${item.id}.webp`;
    if (style === 'realistic') return `/avatars/ensemble-real/${item.id}.webp`;
  }
  return item.url;
}

function detectPortraitStyleFromUrl(url: string): PortraitStyleVariant {
  const clean = (url || '').split('?')[0];
  if (clean.includes('/avatars/ensemble-3d/')) return '3d';
  if (clean.includes('/avatars/ensemble-real/')) return 'realistic';
  return '2d';
}

function findOfficialPortraitByUrl(url: string): OfficialPortraitEntry | undefined {
  const clean = (url || '').split('?')[0];
  return OFFICIAL_PORTRAITS.find(
    (item) =>
      clean.endsWith(item.url) ||
      (item.group !== '经典原创' &&
        (clean.endsWith(`/avatars/ensemble-3d/${item.id}.webp`) ||
          clean.endsWith(`/avatars/ensemble-real/${item.id}.webp`))),
  );
}

function loadHtmlImage(src: string): Promise<HTMLImageElement> {
  return new Promise((resolve, reject) => {
    const img = new Image();
    img.crossOrigin = 'anonymous';
    img.decoding = 'async';
    img.onload = () => resolve(img);
    img.onerror = () => reject(new Error(`加载图片失败: ${src}`));
    img.src = src;
  });
}

function extForImageMime(mime: string): string {
  const lower = (mime || '').toLowerCase();
  if (lower === 'image/webp') return '.webp';
  if (lower === 'image/jpeg' || lower === 'image/jpg') return '.jpg';
  return '.png';
}

function normalizeImageFileName(rawName: string, actualMime: string): string {
  const baseName = (rawName || 'image').split(/[\\/]/).pop() || 'image';
  const stem = baseName.replace(/\.[^.]+$/, '') || 'image';
  return `${stem}${extForImageMime(actualMime)}`;
}

async function imageToFile(img: HTMLImageElement, fileName: string, mime = 'image/webp'): Promise<File> {
  const maxDim = 1280;
  const scale = Math.min(1, maxDim / Math.max(img.naturalWidth || 1, img.naturalHeight || 1));
  const w = Math.max(1, Math.round((img.naturalWidth || 720) * scale));
  const h = Math.max(1, Math.round((img.naturalHeight || 1080) * scale));
  const canvas = document.createElement('canvas');
  canvas.width = w;
  canvas.height = h;
  const ctx = canvas.getContext('2d');
  if (!ctx) throw new Error('无法初始化导出画布');
  ctx.drawImage(img, 0, 0, w, h);
  const blob = await new Promise<Blob | null>((resolve) => canvas.toBlob(resolve, mime, 0.92));
  if (!blob) throw new Error('无法编码角色图像');
  const actualMime = blob.type || mime;
  const normalizedName = normalizeImageFileName(fileName, actualMime);
  return new File([blob], normalizedName, { type: actualMime });
}

function imageToDataUri(img: HTMLImageElement, maxDim = 1024): string {
  const scale = Math.min(1, maxDim / Math.max(img.naturalWidth || 1, img.naturalHeight || 1));
  const w = Math.max(1, Math.round((img.naturalWidth || 720) * scale));
  const h = Math.max(1, Math.round((img.naturalHeight || 1080) * scale));
  const canvas = document.createElement('canvas');
  canvas.width = w;
  canvas.height = h;
  const ctx = canvas.getContext('2d');
  if (!ctx) return '';
  ctx.drawImage(img, 0, 0, w, h);
  return canvas.toDataURL('image/png');
}

export const PuppetStudioPanel = memo(function PuppetStudioPanel({
  personaId,
  personaName,
  initialPortraitUrl,
  initialPortraitName,
  onApplied,
}: {
  personaId: string;
  personaName: string;
  initialPortraitUrl?: string;
  initialPortraitName?: string;
  onApplied?: (pack: AvatarPackInfo) => void;
}) {
  const toast = useToast();
  const toastRef = useRef(toast);
  toastRef.current = toast;
  const stageCanvasRef = useRef<PuppetStageCanvasHandle | null>(null);
  const portraitInputRef = useRef<HTMLInputElement | null>(null);
  const layersInputRef = useRef<HTMLInputElement | null>(null);
  const objectUrlsRef = useRef<string[]>([]);

  const [existingPack, setExistingPack] = useState<AvatarPackInfo | null>(null);
  const [manifest, setManifest] = useState<PuppetManifestV1>(() =>
    createDefaultPortraitManifest(`${personaName || '角色'} · 2.5D`),
  );
  const [masterImage, setMasterImage] = useState<HTMLImageElement | null>(null);
  const [masterFile, setMasterFile] = useState<File | null>(null);
  const [activePresetPortrait, setActivePresetPortrait] = useState<string>('');
  const [portraitStyle, setPortraitStyle] = useState<PortraitStyleVariant>(() =>
    initialPortraitUrl ? detectPortraitStyleFromUrl(initialPortraitUrl) : '2d',
  );
  const [portraitGroupFilter, setPortraitGroupFilter] = useState<PortraitGroupFilter>('all');
  const [partImages, setPartImages] = useState<Map<string, HTMLImageElement>>(() => new Map());
  const [partFiles, setPartFiles] = useState<Map<string, { file: File; relativePath: string }>>(() => new Map());

  const [pose, setPose] = useState<PuppetPoseParams>({ ...DEFAULT_PUPPET_POSE });
  const [activeExpr, setActiveExpr] = useState<PuppetExpressionId>('idle');
  const [simulateSpeech, setSimulateSpeech] = useState(false);
  const [mouseFollow, setMouseFollow] = useState(true);
  const [showPins, setShowPins] = useState(false);
  const [backend, setBackend] = useState<'webgl2' | 'canvas2d'>('webgl2');
  const [qaReport, setQaReport] = useState<RestPoseDiffReport | null>(null);

  const [micActive, setMicActive] = useState(false);
  const [micLevel, setMicLevel] = useState(0);
  const micCleanupRef = useRef<(() => void) | null>(null);

  const [decomposing, setDecomposing] = useState(false);
  const [decomposeNotice, setDecomposeNotice] = useState('');
  const [prompts, setPrompts] = useState<PuppetPromptPartSpec[]>([]);
  const [masterPromptTemplate, setMasterPromptTemplate] = useState('');
  const [promptsOpen, setPromptsOpen] = useState(false);
  const [creatorOpen, setCreatorOpen] = useState(false);
  const [activePretunedId, setActivePretunedId] = useState<string>('');
  const [officialPretunedList, setOfficialPretunedList] = useState<ReadonlyArray<OfficialPretunedPuppetEntry>>(() =>
    getOfficialPretunedPuppetList(),
  );

  useEffect(() => {
    const sync = () => setOfficialPretunedList(getOfficialPretunedPuppetList());
    const unsub = subscribeOfficialPretunedRegistry(sync);
    void fetchOfficialPretunedRegistry().then(sync);
    return unsub;
  }, []);

  const [saving, setSaving] = useState(false);
  const [pendingRemoveConfirm, setPendingRemoveConfirm] = useState(false);
  const [error, setError] = useState('');

  const registerObjectUrl = useCallback((file: Blob) => {
    const url = URL.createObjectURL(file);
    objectUrlsRef.current.push(url);
    return url;
  }, []);

  const stopMicLipSync = useCallback(() => {
    if (micCleanupRef.current) {
      micCleanupRef.current();
      micCleanupRef.current = null;
    }
    setMicActive(false);
    setMicLevel(0);
  }, []);

  useEffect(() => {
    return () => {
      stopMicLipSync();
      for (const u of objectUrlsRef.current) {
        URL.revokeObjectURL(u);
      }
      objectUrlsRef.current = [];
    };
  }, [stopMicLipSync]);

  const loadPortraitFromUrl = useCallback(
    async (url: string, label: string, presetKey = '') => {
      setError('');
      setQaReport(null);
      try {
        const img = await loadHtmlImage(url);
        setMasterImage(img);
        setMasterFile(null);
        setActivePresetPortrait(presetKey);
        setActivePretunedId('');
        setPartImages(new Map());
        setPartFiles(new Map());
        setManifest((prev) => ({
          ...createDefaultPortraitManifest(label, img.naturalWidth, img.naturalHeight),
          physics: prev.physics,
        }));
      } catch (err) {
        setError(err instanceof Error ? err.message : '加载立绘失败');
      }
    },
    [],
  );

  const loadOfficialPretunedPuppet = useCallback(
    async (entry: OfficialPretunedPuppetEntry, options?: { silent?: boolean; signal?: AbortSignal }) => {
      setError('');
      setDecomposeNotice('');
      setQaReport(null);
      try {
        const resp = await fetch(entry.manifestUrl, { cache: 'no-cache', signal: options?.signal });
        if (!resp.ok) throw new Error(`HTTP ${resp.status}`);
        const rawManifest = await resp.json();
        const norm = normalizePuppetManifest(rawManifest);
        const nextImgs = new Map<string, HTMLImageElement>();
        const nextFiles = new Map<string, { file: File; relativePath: string }>();
        let loadedMaster: HTMLImageElement | null = null;
        if (norm.master) {
          try {
            const masterResolved = resolvePuppetAssetUrl(norm.master, entry.manifestUrl);
            loadedMaster = await loadHtmlImage(masterResolved);
          } catch {
            // Optional master preview
          }
        }
        await Promise.all(
          norm.parts.map(async (part) => {
            try {
              const partResolved = resolvePuppetAssetUrl(part.src, entry.manifestUrl);
              const img = await loadHtmlImage(partResolved);
              nextImgs.set(part.id, img);
            } catch {
              // Skip missing layer
            }
          }),
        );
        if (options?.signal?.aborted) return false;
        if (nextImgs.size === 0) throw new Error('未加载到有效分层素材');
        if (loadedMaster) {
          setMasterImage(loadedMaster);
          setMasterFile(null);
        }
        setPartImages(nextImgs);
        setPartFiles(nextFiles);
        setManifest({ ...norm, rigMode: 'layered' });
        setActivePresetPortrait(`pretuned:${entry.id}`);
        setActivePretunedId(entry.id);
        if (!options?.silent) {
          toastRef.current.notify({
            tone: 'success',
            title: `已载入官方精调成品「${entry.label}」`,
            description: `${nextImgs.size} 层出厂已校准，无需调参，点击应用即可切换。`,
            duration: 2800,
          });
        }
        return true;
      } catch (err) {
        if (!options?.signal?.aborted) {
          setError(err instanceof Error ? err.message : `载入官方精调成品「${entry.label}」失败`);
        }
        return false;
      }
    },
    [],
  );

  // Load seeded portrait, current persona's custom puppet, official pre-tuned 2.5D bundle, or matching portrait
  useEffect(() => {
    const controller = new AbortController();
    let alive = true;
    setPendingRemoveConfirm(false);

    void fetchAvatarPack(personaId, controller.signal)
      .then(async (pack) => {
        if (!alive || controller.signal.aborted) return;
        setExistingPack(pack);
        if (initialPortraitUrl) {
          const matchedSeed = findOfficialPortraitByUrl(initialPortraitUrl);
          const detectedStyle = detectPortraitStyleFromUrl(initialPortraitUrl);
          setPortraitStyle(detectedStyle);
          await loadPortraitFromUrl(
            initialPortraitUrl,
            `${initialPortraitName || matchedSeed?.label || personaName || '角色'} · 2.5D`,
            matchedSeed ? `${detectedStyle}:${matchedSeed.id}` : '',
          );
          return;
        }
        if (pack.puppet?.manifestUrl) {
          try {
            const resp = await fetch(pack.puppet.manifestUrl, {
              credentials: 'include',
              signal: controller.signal,
            });
            if (!resp.ok) throw new Error('manifest unavailable');
            const parsed = normalizePuppetManifest(await resp.json());
            const masterUrl = parsed.master
              ? resolvePuppetAssetUrl(parsed.master, pack.puppet.manifestUrl)
              : pack.puppet.masterUrl || '';
            const loadedMaster = masterUrl ? await loadHtmlImage(masterUrl).catch(() => null) : null;
            const loadedParts = new Map<string, HTMLImageElement>();
            await Promise.all(
              parsed.parts.map(async (part) => {
                try {
                  const pUrl = resolvePuppetAssetUrl(part.src, pack.puppet!.manifestUrl);
                  const pImg = await loadHtmlImage(pUrl);
                  if (alive) loadedParts.set(part.id, pImg);
                } catch {
                  // Ignore missing optional part
                }
              }),
            );
            if (!alive || controller.signal.aborted) return;
            if (loadedMaster || loadedParts.size > 0) {
              setManifest(parsed);
              setMasterImage(loadedMaster);
              setPartImages(loadedParts);
              setMasterFile(null);
              setPartFiles(new Map());
              setActivePresetPortrait('');
              setActivePretunedId('');
              return;
            }
          } catch {
            // Fall through to official pre-tuned bundle or default portrait
          }
        }
        await fetchOfficialPretunedRegistry(controller.signal);
        if (!alive || controller.signal.aborted) return;
        const officialPretuned = resolveOfficialPretunedPuppet(personaId);
        if (officialPretuned) {
          const loaded = await loadOfficialPretunedPuppet(officialPretuned, {
            silent: true,
            signal: controller.signal,
          });
          if (loaded || !alive || controller.signal.aborted) return;
        }
        const matched = OFFICIAL_PORTRAITS.find((e) => e.id === personaId) || OFFICIAL_PORTRAITS[0];
        await loadPortraitFromUrl(matched.url, `${personaName || matched.label} · 2.5D`, `2d:${matched.id}`);
      })
      .catch(async () => {
        if (!alive || controller.signal.aborted) return;
        if (initialPortraitUrl) {
          const matchedSeed = findOfficialPortraitByUrl(initialPortraitUrl);
          const detectedStyle = detectPortraitStyleFromUrl(initialPortraitUrl);
          setPortraitStyle(detectedStyle);
          await loadPortraitFromUrl(
            initialPortraitUrl,
            `${initialPortraitName || matchedSeed?.label || personaName || '角色'} · 2.5D`,
            matchedSeed ? `${detectedStyle}:${matchedSeed.id}` : '',
          );
          return;
        }
        await fetchOfficialPretunedRegistry(controller.signal);
        if (!alive || controller.signal.aborted) return;
        const officialPretuned = resolveOfficialPretunedPuppet(personaId);
        if (officialPretuned) {
          const loaded = await loadOfficialPretunedPuppet(officialPretuned, {
            silent: true,
            signal: controller.signal,
          });
          if (loaded || !alive || controller.signal.aborted) return;
        }
        const matched = OFFICIAL_PORTRAITS.find((e) => e.id === personaId) || OFFICIAL_PORTRAITS[0];
        await loadPortraitFromUrl(matched.url, `${personaName || matched.label} · 2.5D`, `2d:${matched.id}`);
      });

    return () => {
      alive = false;
      controller.abort();
    };
  }, [personaId, personaName, initialPortraitUrl, initialPortraitName, loadOfficialPretunedPuppet, loadPortraitFromUrl]);

  const handleUploadSinglePortrait = async (ev: ChangeEvent<HTMLInputElement>) => {
    const file = ev.target.files?.[0];
    ev.target.value = '';
    if (!file) return;
    setError('');
    setQaReport(null);
    try {
      const objUrl = registerObjectUrl(file);
      const img = await loadHtmlImage(objUrl);
      const hasSupportedExt = /\.(png|webp|jpe?g)$/i.test(file.name);
      setMasterImage(img);
      setMasterFile(hasSupportedExt ? file : null);
      setActivePresetPortrait('');
      setActivePretunedId('');
      setPartImages(new Map());
      setPartFiles(new Map());
      const extMatch = file.name.toLowerCase().match(/\.(png|webp|jpe?g)$/);
      const ext = extMatch ? (extMatch[1] === 'jpeg' ? 'jpg' : extMatch[1]) : 'webp';
      setManifest({
        ...createDefaultPortraitManifest(`${personaName || '角色'} · 2.5D`, img.naturalWidth, img.naturalHeight),
        master: `master.${ext}`,
      });
      toast.notify({ tone: 'success', title: '已载入立绘并激活 2.5D 网格', duration: 2400 });
    } catch (err) {
      setError(err instanceof Error ? err.message : '读取立绘文件失败');
    }
  };

  const handleImportLayeredPack = async (ev: ChangeEvent<HTMLInputElement>) => {
    const fileList = ev.target.files;
    ev.target.value = '';
    if (!fileList || fileList.length === 0) return;
    setError('');
    setQaReport(null);
    try {
      const files = Array.from(fileList);
      const manifestFile = files.find((f) => f.name.toLowerCase().endsWith('.json'));
      const imageFiles = files.filter((f) => /\.(png|webp|jpe?g)$/i.test(f.name));

      let nextManifest: PuppetManifestV1 = manifestFile
        ? normalizePuppetManifest(JSON.parse(await manifestFile.text()))
        : createDefaultPortraitManifest(`${personaName || '角色'} · 分层动效`);

      const nextPartImages = new Map<string, HTMLImageElement>();
      const nextPartFiles = new Map<string, { file: File; relativePath: string }>();
      let loadedMasterImg: HTMLImageElement | null = masterImage;
      let loadedMasterFile: File | null = masterFile;
      const discoveredParts: PuppetPartSpec[] = [];
      const updatedSpecs = new Map<string, PuppetPartSpec>();

      for (const file of imageFiles) {
        const lower = file.name.toLowerCase();
        const objUrl = registerObjectUrl(file);
        const img = await loadHtmlImage(objUrl);
        if (lower.startsWith('master.')) {
          loadedMasterImg = img;
          loadedMasterFile = file;
          nextManifest = {
            ...nextManifest,
            master: file.name,
            width: img.naturalWidth,
            height: img.naturalHeight,
          };
          continue;
        }
        const relPath = `rig/${file.name}`;
        const existingSpec = nextManifest.parts.find(
          (p) =>
            p.src.toLowerCase().endsWith(`/${lower}`) ||
            p.src.toLowerCase() === lower ||
            p.id.toLowerCase() === lower.replace(/\.[^.]+$/, ''),
        );
        const spec = existingSpec ? { ...existingSpec, src: relPath } : inferPartSpecFromFilename(file.name, relPath);
        nextPartImages.set(spec.id, img);
        nextPartFiles.set(spec.id, { file, relativePath: relPath });
        if (existingSpec) {
          updatedSpecs.set(spec.id, spec);
        } else {
          discoveredParts.push(spec);
        }
      }

      const mergedParts = [
        ...nextManifest.parts
          .filter((p) => nextPartImages.has(p.id))
          .map((p) => updatedSpecs.get(p.id) ?? p),
        ...discoveredParts,
      ].sort((a, b) => a.z - b.z);

      if (mergedParts.length === 0 && !loadedMasterImg) {
        throw new Error('未识别到有效的 PNG/WebP 分层图或立绘文件。');
      }

      setMasterImage(loadedMasterImg);
      setMasterFile(loadedMasterFile);
      setPartImages(nextPartImages);
      setPartFiles(nextPartFiles);
      setActivePresetPortrait('');
      setActivePretunedId('');
      setManifest({
        ...nextManifest,
        rigMode: mergedParts.length > 0 ? 'layered' : 'portrait-mesh',
        parts: mergedParts,
      });
      toast.notify({
        tone: 'success',
        title: mergedParts.length > 0 ? `已载入 ${mergedParts.length} 层骨骼部件` : '已载入主立绘',
        duration: 2800,
      });
    } catch (err) {
      setError(err instanceof Error ? err.message : '导入分层包失败');
    }
  };

  const handleDecompose = async () => {
    if (!masterImage || decomposing) return;
    setDecomposing(true);
    setError('');
    setDecomposeNotice('');
    try {
      const dataUri = imageToDataUri(masterImage, 1024);
      const res = await decomposePuppetPortrait({
        personaId,
        imageDataUri: dataUri,
      });
      if (res.mode === 'layered' && res.generatedParts && Object.keys(res.generatedParts).length > 0) {
        const nextImgs = new Map<string, HTMLImageElement>();
        const nextFiles = new Map<string, { file: File; relativePath: string }>();
        const nextParts: PuppetPartSpec[] = [];
        for (const [partId, srcUrl] of Object.entries(res.generatedParts)) {
          try {
            const img = await loadHtmlImage(srcUrl);
            const file = await imageToFile(img, `${partId}.png`, 'image/png');
            const rel = `rig/${file.name}`;
            nextImgs.set(partId, img);
            nextFiles.set(partId, { file, relativePath: rel });
            nextParts.push(inferPartSpecFromFilename(file.name, rel));
          } catch {
            // Skip invalid generated part
          }
        }
        if (nextParts.length > 0) {
          setPartImages(nextImgs);
          setPartFiles(nextFiles);
          const calibrated = res.suggestedManifest ? normalizePuppetManifest(res.suggestedManifest) : null;
          setManifest((prev) => ({
            ...prev,
            ...(calibrated
              ? {
                  width: calibrated.width,
                  height: calibrated.height,
                  pivots: calibrated.pivots,
                  eyes: calibrated.eyes,
                  mouth: calibrated.mouth,
                }
              : {}),
            rigMode: 'layered',
            parts: nextParts.sort((a, b) => a.z - b.z),
          }));
          toast.notify({ tone: 'success', title: `AI 已拆出 ${nextParts.length} 层透明部件并自动校准锚点`, duration: 3200 });
          return;
        }
      }
      setDecomposeNotice(
        res.notice || '当前未配置透明图生图编辑模型，已保留 2.5D 网格实时动效；下方提供 Nano Banana 3 分层提示词可一键复制。',
      );
      if (Array.isArray(res.prompts) && res.prompts.length > 0) {
        setPrompts(res.prompts);
        setPromptsOpen(true);
      } else {
        const promptPack = await fetchPuppetPrompts().catch(() => null);
        if (promptPack?.parts?.length) {
          setPrompts(promptPack.parts);
          setMasterPromptTemplate(promptPack.masterPromptTemplate || '');
          setPromptsOpen(true);
        }
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : '自动拆件调用失败');
    } finally {
      setDecomposing(false);
    }
  };

  const handleLoadOfficialPretuned = async (entry: OfficialPretunedPuppetEntry) => {
    if (decomposing || saving) return;
    await loadOfficialPretunedPuppet(entry);
  };

  const handleLoadPromptsOnly = async () => {
    if (prompts.length > 0) {
      setPromptsOpen((v) => !v);
      return;
    }
    try {
      const promptPack = await fetchPuppetPrompts();
      setPrompts(Array.isArray(promptPack.parts) ? promptPack.parts : []);
      setMasterPromptTemplate(promptPack.masterPromptTemplate || '');
      setPromptsOpen(true);
    } catch (err) {
      setError(err instanceof Error ? err.message : '读取分层提示词失败');
    }
  };

  const toggleMicLipSync = async () => {
    if (micActive) {
      stopMicLipSync();
      return;
    }
    setError('');
    if (typeof navigator === 'undefined' || !navigator.mediaDevices?.getUserMedia) {
      setError('当前浏览器不支持麦克风权限。');
      return;
    }
    try {
      const stream = await navigator.mediaDevices.getUserMedia({ audio: true });
      const AudioCtx = window.AudioContext || (window as unknown as { webkitAudioContext: typeof AudioContext }).webkitAudioContext;
      const ctx = new AudioCtx();
      const source = ctx.createMediaStreamSource(stream);
      const analyser = ctx.createAnalyser();
      analyser.fftSize = 256;
      source.connect(analyser);
      const data = new Uint8Array(analyser.fftSize);
      let rafId = 0;
      let alive = true;

      const sample = () => {
        if (!alive) return;
        analyser.getByteTimeDomainData(data);
        let sumSq = 0;
        for (let i = 0; i < data.length; i += 1) {
          const norm = (data[i] - 128) / 128;
          sumSq += norm * norm;
        }
        const rms = Math.sqrt(sumSq / data.length);
        setMicLevel(Math.min(1, rms * 4.2));
        rafId = window.requestAnimationFrame(sample);
      };
      rafId = window.requestAnimationFrame(sample);

      micCleanupRef.current = () => {
        alive = false;
        window.cancelAnimationFrame(rafId);
        stream.getTracks().forEach((t) => t.stop());
        void ctx.close().catch(() => {});
      };
      setMicActive(true);
      setSimulateSpeech(false);
    } catch {
      setError('无法打开麦克风，请检查浏览器录音权限。');
    }
  };

  const applyExpressionPreset = (presetId: PuppetExpressionId) => {
    const found = PUPPET_EXPRESSION_PRESETS.find((p) => p.id === presetId);
    if (!found) return;
    setActiveExpr(presetId);
    setSimulateSpeech(Boolean(found.simulateSpeech));
    setPose((prev) => ({ ...prev, ...found.pose }));
  };

  const resetPose = () => {
    setActiveExpr('idle');
    setSimulateSpeech(false);
    stopMicLipSync();
    setPose({ ...DEFAULT_PUPPET_POSE });
  };

  const resetPins = () => {
    const defaults = createDefaultPortraitManifest(manifest.name, manifest.width, manifest.height);
    setManifest((prev) => ({
      ...prev,
      pivots: defaults.pivots,
      eyes: defaults.eyes,
      mouth: defaults.mouth,
    }));
  };

  const handleRunQaDiff = () => {
    const report = stageCanvasRef.current?.runRestPoseDiff() ?? null;
    if (!report) {
      setError('请先载入主立绘后再执行静帧质检。');
      return;
    }
    setQaReport(report);
  };

  const handleExportManifest = () => {
    const json = JSON.stringify(manifest, null, 2);
    const blob = new Blob([json], { type: 'application/json;charset=utf-8' });
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = `${personaId || 'nisoo'}.puppet.json`;
    a.click();
    window.setTimeout(() => URL.revokeObjectURL(url), 1500);
    toast.notify({ tone: 'success', title: '已导出 puppet.json', duration: 2400 });
  };

  const handleApplyToStage = async () => {
    if (saving) return;
    if (!masterImage && partImages.size === 0) {
      setError('请先上传或选择一张立绘。');
      return;
    }
    setSaving(true);
    setError('');
    try {
      let uploadMaster: File | null = masterFile;
      if (!uploadMaster && masterImage) {
        uploadMaster = await imageToFile(masterImage, 'master.webp', 'image/webp');
      }

      const uploadParts: Array<{ file: File; relativePath: string }> = [];
      const nextParts: PuppetPartSpec[] = [];
      for (const part of manifest.parts) {
        const existing = partFiles.get(part.id);
        if (existing) {
          uploadParts.push(existing);
          nextParts.push({ ...part, src: existing.relativePath });
        } else {
          const img = partImages.get(part.id);
          if (img) {
            const file = await imageToFile(img, `${part.id}.png`, 'image/png');
            const rel = `rig/${file.name}`;
            uploadParts.push({ file, relativePath: rel });
            nextParts.push({ ...part, src: rel });
          }
        }
      }

      const uploadMasterExt = uploadMaster?.name.match(/\.[^.]+$/)?.[0]?.toLowerCase() || '';
      const cleanManifest: PuppetManifestV1 = {
        ...manifest,
        rigMode: uploadParts.length > 0 ? 'layered' : 'portrait-mesh',
        master: uploadMaster && uploadMasterExt ? `master${uploadMasterExt}` : manifest.master,
        parts: nextParts,
      };

      const nextPack = await uploadPuppetPack({
        personaId,
        manifest: cleanManifest as unknown as Record<string, unknown>,
        masterFile: uploadMaster,
        partFiles: uploadParts,
      });
      setManifest(cleanManifest);
      setExistingPack(nextPack);
      onApplied?.(nextPack);
      toast.notify({
        tone: 'success',
        title: `已应用 2.5D 动效到「${personaName || personaId}」`,
        description: '聊天主舞台与桌宠已即时切换。',
        duration: 3200,
      });
    } catch (err) {
      setError(err instanceof Error ? err.message : '保存 2.5D 动效形象失败');
    } finally {
      setSaving(false);
    }
  };

  const handleRemovePuppet = async () => {
    setPendingRemoveConfirm(false);
    setSaving(true);
    setError('');
    try {
      const nextPack = await deletePuppetPack(personaId);
      setExistingPack(nextPack);
      onApplied?.(nextPack);
      toast.notify({ title: '已移除 2.5D 动效形象', duration: 2600 });
    } catch (err) {
      setError(err instanceof Error ? err.message : '移除动效形象失败');
    } finally {
      setSaving(false);
    }
  };

  const visibleOfficialPortraits = useMemo(() => {
    if (portraitStyle !== '2d') {
      return OFFICIAL_PORTRAITS.filter((item) => item.group !== '经典原创').map((item) => ({
        ...item,
        resolvedUrl: resolveOfficialPortraitUrl(item, portraitStyle),
      }));
    }
    const base =
      portraitGroupFilter === 'flagship'
        ? OFFICIAL_PORTRAITS.filter((item) => item.group !== '经典原创')
        : portraitGroupFilter === 'classic'
          ? OFFICIAL_PORTRAITS.filter((item) => item.group === '经典原创')
          : OFFICIAL_PORTRAITS;
    return base.map((item) => ({ ...item, resolvedUrl: item.url }));
  }, [portraitStyle, portraitGroupFilter]);

  const effectivePose = useMemo<Partial<PuppetPoseParams>>(
    () => ({
      ...pose,
      mouthOpen: micActive ? Math.max(pose.mouthOpen, micLevel) : pose.mouthOpen,
    }),
    [pose, micActive, micLevel],
  );

  const sliderDefs: ReadonlyArray<{
    key: keyof PuppetPoseParams;
    label: string;
    min: number;
    max: number;
    step: number;
  }> = [
    { key: 'yaw', label: '左右转头 Yaw', min: -1, max: 1, step: 0.02 },
    { key: 'pitch', label: '抬头低头 Pitch', min: -1, max: 1, step: 0.02 },
    { key: 'roll', label: '歪头 Roll', min: -1, max: 1, step: 0.02 },
    { key: 'gazeX', label: '视线左右 Gaze X', min: -1, max: 1, step: 0.02 },
    { key: 'blink', label: '闭眼 Blink', min: 0, max: 1, step: 0.02 },
    { key: 'mouthOpen', label: '张嘴 Mouth', min: 0, max: 1, step: 0.02 },
    { key: 'breathScale', label: '呼吸幅度', min: 0, max: 2, step: 0.05 },
    { key: 'physicsScale', label: '发丝物理', min: 0, max: 2, step: 0.05 },
  ];

  const personaPretunedDefault = useMemo(
    () => resolveOfficialPretunedPuppet(personaId),
    [personaId, officialPretunedList],
  );
  const isBuiltinPretunedActive = Boolean(
    personaPretunedDefault &&
      activePretunedId === personaPretunedDefault.id &&
      (!existingPack || existingPack.mode === 'builtin'),
  );
  const isLayeredRig = manifest.rigMode === 'layered' && partImages.size > 0;

  return (
    <div className="puppet-studio-root" role="region" aria-label="角色 2.5D 形象与动效">
      <input
        ref={portraitInputRef}
        type="file"
        accept="image/png,image/jpeg,image/webp"
        hidden
        onChange={(e) => void handleUploadSinglePortrait(e)}
      />
      <input
        ref={layersInputRef}
        type="file"
        accept=".json,image/png,image/jpeg,image/webp"
        multiple
        hidden
        onChange={(e) => void handleImportLayeredPack(e)}
      />

      {error ? <UiAlert tone="danger" title="操作提示" description={error} /> : null}
      {decomposeNotice ? <UiAlert tone="info" title="已保留 2.5D 网格动效" description={decomposeNotice} /> : null}

      {/* 1. 消费端双栏主视图：实时互动舞台 + 零滑块形象选择器 */}
      <div className="puppet-studio-grid">
        <section className="puppet-stage-card" aria-label="实时动效预览舞台">
          <div className="puppet-card-head">
            <strong>实时舞台 · {personaName || personaId}</strong>
            <div className="puppet-stage-meta">
              <UiBadge
                variant="compound"
                tone={activePretunedId ? 'success' : 'info'}
                mono
                prefix={activePretunedId ? '官方精调' : isLayeredRig ? '多层骨骼' : '2.5D 网格'}
              >
                {isLayeredRig ? `${partImages.size} 层` : '单图'}
              </UiBadge>
              <UiBadge variant="quiet" mono tone="neutral">
                {backend === 'webgl2' ? 'WebGL2' : 'Canvas2D'}
              </UiBadge>
            </div>
          </div>

          <div className="puppet-canvas-frame">
            <PuppetStageCanvas
              ref={stageCanvasRef}
              manifest={manifest}
              masterImage={masterImage}
              partImages={partImages}
              poseOverride={effectivePose}
              simulateSpeech={simulateSpeech}
              isSpeaking={simulateSpeech || micActive}
              speakingLevel={micActive ? micLevel : undefined}
              mouseFollow={mouseFollow && !showPins}
              showPins={showPins && creatorOpen}
              onUpdateManifest={setManifest}
              onBackendChange={setBackend}
              ariaLabel={`${personaName || '角色'} 实时 2.5D 动效预览`}
            />
          </div>

          <div className="puppet-stage-toolbar">
            <div className="puppet-stage-toggles">
              <button
                type="button"
                className={`puppet-preset-btn${mouseFollow ? ' is-active' : ''}`}
                aria-pressed={mouseFollow}
                onClick={() => setMouseFollow((v) => !v)}
              >
                <Eye size={13} /> 眼神跟随
              </button>
              <button
                type="button"
                className={`puppet-preset-btn${simulateSpeech ? ' is-active' : ''}`}
                aria-pressed={simulateSpeech}
                onClick={() => {
                  if (micActive) stopMicLipSync();
                  setSimulateSpeech((v) => !v);
                }}
              >
                <MessageCircle size={13} /> {simulateSpeech ? '停止试说' : '试试说话'}
              </button>
              <button
                type="button"
                className={`puppet-preset-btn${micActive ? ' is-active' : ''}`}
                aria-pressed={micActive}
                onClick={() => void toggleMicLipSync()}
              >
                {micActive ? <MicOff size={13} /> : <Mic size={13} />}
                <span>{micActive ? '停止麦克风' : '麦克风试声'}</span>
              </button>
            </div>
          </div>
        </section>

        <section className="puppet-inspector-card puppet-consumer-card" aria-label="角色形象选择">
          {/* 1A. 官方出厂精调成品（开箱即用，零调参） */}
          <div className="puppet-consumer-section">
            <div className="puppet-card-head">
              <strong>官方精调成品</strong>
              <UiBadge variant="dot" tone="success">
                开箱即用 · 免调参
              </UiBadge>
            </div>
            <div className="puppet-pretuned-list" role="group" aria-label="官方精调 2.5D 成品">
              {officialPretunedList.map((entry) => {
                const isSelected = activePretunedId === entry.id;
                const isDefaultActive =
                  personaPretunedDefault?.id === entry.id && (!existingPack || existingPack.mode === 'builtin');
                return (
                  <button
                    key={entry.id}
                    type="button"
                    className={`puppet-pretuned-card${isSelected ? ' is-active' : ''}`}
                    disabled={decomposing || saving}
                    onClick={() => void handleLoadOfficialPretuned(entry)}
                  >
                    <img src={entry.thumbUrl} alt="" className="puppet-pretuned-thumb" />
                    <span className="puppet-pretuned-copy">
                      <strong>
                        {entry.label}
                        <span className="puppet-pretuned-pill">{entry.badge}</span>
                      </strong>
                      <small>{entry.tagline}</small>
                    </span>
                    <span className="puppet-pretuned-status">
                      {isDefaultActive ? '已自动启用' : isSelected ? '预览中' : '选用'}
                    </span>
                  </button>
                );
              })}
            </div>
            {isBuiltinPretunedActive ? (
              <p className="puppet-consumer-note">
                当前角色已默认启用官方出厂精调 2.5D，聊天舞台与家园立牌开箱即用，无需手动调节任何参数。
              </p>
            ) : null}
          </div>

          {/* 1B. 上传自用立绘 */}
          <div className="puppet-consumer-section">
            <div className="puppet-card-head">
              <strong>上传自用立绘</strong>
              <span className="puppet-rail-hint">选图即激活 2.5D 动效</span>
            </div>
            <div className="puppet-source-actions">
              <UiButton size="sm" variant="primary" onClick={() => portraitInputRef.current?.click()}>
                <ImagePlus size={14} /> 上传本地图片
              </UiButton>
              <UiButton
                size="sm"
                variant="outline"
                disabled={!masterImage || decomposing}
                title="使用已配置的 Gemini Key 自动拆出透明分层并校准锚点"
                onClick={() => void handleDecompose()}
              >
                <Wand2 size={14} /> {decomposing ? 'Gemini 拆层中…' : 'Gemini 自动拆层'}
              </UiButton>
            </div>
          </div>

          {/* 1C. 官方立绘库 */}
          <div className="puppet-consumer-section">
            <div className="puppet-rail-head">
              <div className="puppet-rail-head-left">
                <span className="puppet-rail-label">官方立绘库</span>
                <div className="puppet-style-tabs" role="group" aria-label="切换官方立绘视觉形态">
                  {PORTRAIT_STYLE_TABS.map((styleTab) => (
                    <button
                      key={styleTab.id}
                      type="button"
                      className={`puppet-group-pill${portraitStyle === styleTab.id ? ' is-active' : ''}`}
                      aria-pressed={portraitStyle === styleTab.id}
                      onClick={() => setPortraitStyle(styleTab.id)}
                    >
                      {styleTab.label}
                    </button>
                  ))}
                </div>
              </div>
              {portraitStyle === '2d' ? (
                <div className="puppet-group-tabs" role="group" aria-label="按角色分组筛选官方立绘">
                  {PORTRAIT_GROUP_TABS.map((tab) => (
                    <button
                      key={tab.id}
                      type="button"
                      className={`puppet-group-pill${portraitGroupFilter === tab.id ? ' is-active' : ''}`}
                      aria-pressed={portraitGroupFilter === tab.id}
                      onClick={() => setPortraitGroupFilter(tab.id)}
                    >
                      <span>{tab.label}</span>
                      <span className="puppet-group-count" aria-hidden="true">
                        {tab.count}
                      </span>
                    </button>
                  ))}
                </div>
              ) : (
                <span className="puppet-rail-hint">核心 10 位</span>
              )}
            </div>

            <div className="puppet-ensemble-rail" aria-label="官方立绘">
              {visibleOfficialPortraits.map((item) => {
                const presetKey = `${portraitStyle}:${item.id}`;
                return (
                  <button
                    key={presetKey}
                    type="button"
                    className={`puppet-pick-chip${activePresetPortrait === presetKey ? ' is-active' : ''}`}
                    title={`${item.label} · ${item.group} · ${item.emblem}`}
                    onClick={() => void loadPortraitFromUrl(item.resolvedUrl, `${item.label} · 2.5D`, presetKey)}
                  >
                    <img src={item.resolvedUrl} alt="" className="puppet-pick-thumb" loading="lazy" />
                    <span className="puppet-pick-copy">
                      <strong>{item.label}</strong>
                      <small>{item.emblem}</small>
                    </span>
                  </button>
                );
              })}
            </div>
          </div>
        </section>
      </div>

      {/* 2. 创作者精调台（高级 · 默认折叠，不打扰普通用户） */}
      <section className={`puppet-creator-drawer${creatorOpen ? ' is-open' : ''}`} aria-label="创作者精调台">
        <button
          type="button"
          className="puppet-creator-summary"
          aria-expanded={creatorOpen}
          onClick={() => {
            setCreatorOpen((prev) => {
              const next = !prev;
              if (!next && showPins) setShowPins(false);
              return next;
            });
          }}
        >
          <span className="puppet-creator-summary-left">
            <SlidersHorizontal size={14} />
            <strong>创作者精调台（高级）</strong>
          </span>
          <span className="puppet-creator-summary-right">
            <span>导入分层包 · 姿态/景深/锚点校准 · 导出</span>
            <ChevronDown size={14} className="puppet-creator-chevron" aria-hidden="true" />
          </span>
        </button>

        {creatorOpen ? (
        <div className="puppet-creator-body">
          <div className="puppet-creator-toolbar">
            <div className="puppet-stage-toggles">
              <UiButton size="sm" variant="outline" onClick={() => layersInputRef.current?.click()}>
                <FolderOpen size={13} /> 导入分层包
              </UiButton>
              <button
                type="button"
                className={`puppet-preset-btn${showPins ? ' is-active' : ''}`}
                aria-pressed={showPins}
                onClick={() => setShowPins((v) => !v)}
              >
                <Crosshair size={13} /> 校准锚点
              </button>
              {showPins ? (
                <button type="button" className="puppet-preset-btn" onClick={resetPins}>
                  <RotateCcw size={12} /> 重置锚点
                </button>
              ) : null}
              <UiButton size="sm" variant="outline" disabled={!masterImage} onClick={handleRunQaDiff}>
                <ScanEye size={13} /> 静帧质检
              </UiButton>
              <button type="button" className="puppet-preset-btn" onClick={resetPose}>
                <RotateCcw size={12} /> 复位姿势
              </button>
            </div>
            <UiButton size="sm" variant="outline" disabled={saving} onClick={handleExportManifest}>
              <Download size={13} /> 导出 puppet.json
            </UiButton>
          </div>

          {qaReport ? (
            <div className="puppet-qa-strip" role="status">
              <span>
                静帧质检：平均偏差 <strong>{qaReport.meanDelta}</strong> · 峰值 <strong>{qaReport.maxDelta}</strong>
              </span>
              <UiBadge variant="dot" tone={qaReport.pass ? 'success' : 'warning'}>
                {qaReport.pass ? '对齐通过' : '建议微调锚点'}
              </UiBadge>
            </div>
          ) : null}

          <div className="puppet-preset-row" role="group" aria-label="表情预设">
            {PUPPET_EXPRESSION_PRESETS.map((preset) => (
              <button
                key={preset.id}
                type="button"
                className={`puppet-preset-btn${activeExpr === preset.id ? ' is-active' : ''}`}
                onClick={() => applyExpressionPreset(preset.id)}
              >
                <Sparkles size={12} />
                <span>{preset.label}</span>
              </button>
            ))}
          </div>

          <div className="puppet-sliders-grid">
            {sliderDefs.map((field) => {
              const rawVal = Number(pose[field.key] ?? 0);
              return (
                <label key={field.key} className="puppet-slider-field">
                  <span className="puppet-slider-label">
                    <span>{field.label}</span>
                    <strong>{rawVal.toFixed(2)}</strong>
                  </span>
                  <input
                    type="range"
                    min={field.min}
                    max={field.max}
                    step={field.step}
                    value={rawVal}
                    onChange={(ev) => {
                      const v = Number(ev.target.value);
                      setPose((prev) => ({ ...prev, [field.key]: v }));
                    }}
                  />
                </label>
              );
            })}
          </div>

          {manifest.parts.length > 0 ? (
            <div style={{ display: 'grid', gap: 6 }}>
              <div className="puppet-card-head">
                <strong style={{ display: 'inline-flex', alignItems: 'center', gap: 6 }}>
                  <Layers size={14} /> 分层部件 ({manifest.parts.length})
                </strong>
              </div>
              <div className="puppet-layers-list">
                {manifest.parts.map((part) => (
                  <div key={part.id} className="puppet-layer-row">
                    <label>
                      <input
                        type="checkbox"
                        checked={part.visible !== false}
                        onChange={(ev) => {
                          const checked = ev.target.checked;
                          setManifest((prev) => ({
                            ...prev,
                            parts: prev.parts.map((p) => (p.id === part.id ? { ...p, visible: checked } : p)),
                          }));
                        }}
                      />
                      <span>{part.label || part.id}</span>
                    </label>
                    <span className="puppet-layer-depth">
                      <span>景深</span>
                      <input
                        type="range"
                        min={-1}
                        max={1.5}
                        step={0.05}
                        value={part.depth}
                        aria-label={`${part.label || part.id} 景深`}
                        onChange={(ev) => {
                          const d = Number(ev.target.value);
                          setManifest((prev) => ({
                            ...prev,
                            parts: prev.parts.map((p) => (p.id === part.id ? { ...p, depth: d } : p)),
                          }));
                        }}
                      />
                    </span>
                  </div>
                ))}
              </div>
            </div>
          ) : null}

          <details
            className="puppet-prompt-kit"
            open={promptsOpen}
            onToggle={(ev) => {
              const openNow = (ev.currentTarget as HTMLDetailsElement).open;
              if (openNow && prompts.length === 0) {
                void handleLoadPromptsOnly();
              } else {
                setPromptsOpen(openNow);
              }
            }}
          >
            <summary>分层部件提示词（Nano Banana 3 / MIT vibe-puppet 规范）</summary>
            {masterPromptTemplate ? (
              <div className="puppet-prompt-row" style={{ marginTop: 8 }}>
                <div className="puppet-prompt-meta">
                  <strong>主立绘规范模板</strong>
                  <small>{masterPromptTemplate}</small>
                </div>
                <UiCopyButton text={masterPromptTemplate} label="复制" />
              </div>
            ) : null}
            <div className="puppet-prompt-list">
              {prompts.map((part) => (
                <div key={part.id} className="puppet-prompt-row">
                  <div className="puppet-prompt-meta">
                    <strong>{part.label} ({part.id})</strong>
                    <small>{part.prompt}</small>
                  </div>
                  <UiCopyButton text={part.prompt} label="复制" />
                </div>
              ))}
            </div>
          </details>
        </div>
        ) : null}
      </section>

      {pendingRemoveConfirm && existingPack?.puppet?.manifestUrl ? (
        <UiAlert tone="warning" title="确认移除自定义 2.5D 动效形象">
          <p style={{ margin: '0 0 8px' }}>
            {personaPretunedDefault
              ? '移除自定义包后将自动恢复该角色的官方精调 2.5D 默认形象。'
              : '移除后将回退到默认或动态形象。'}
          </p>
          <div style={{ display: 'flex', gap: 8 }}>
            <UiButton
              size="sm"
              variant="primary"
              disabled={saving}
              onClick={() => void handleRemovePuppet()}
            >
              确认移除
            </UiButton>
            <UiButton
              size="sm"
              variant="ghost"
              disabled={saving}
              onClick={() => setPendingRemoveConfirm(false)}
            >
              取消
            </UiButton>
          </div>
        </UiAlert>
      ) : null}

      {/* 3. 底部动作栏 */}
      <footer className="puppet-footer-bar">
        <div className="puppet-footer-actions">
          {existingPack?.puppet?.manifestUrl ? (
            <UiButton
              size="sm"
              variant="ghost"
              disabled={saving}
              onClick={() => setPendingRemoveConfirm(true)}
            >
              <Trash2 size={14} /> {personaPretunedDefault ? '恢复官方默认' : '移除自定义形象'}
            </UiButton>
          ) : null}
        </div>

        <UiButton
          variant="primary"
          disabled={saving || (!masterImage && partImages.size === 0)}
          onClick={() => void handleApplyToStage()}
        >
          <CheckCircle2 size={15} />{' '}
          {saving ? '应用中…' : isBuiltinPretunedActive ? '已默认启用 · 另存为自定义' : '应用到当前角色'}
        </UiButton>
      </footer>
    </div>
  );
});
