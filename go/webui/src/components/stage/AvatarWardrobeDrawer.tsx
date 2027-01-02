import {
  UiAlert,
  UiBadge,
  UiButton,
  UiColorSwatchPicker,
  UiSettingsSection,
  UiShortcutKey,
  UiTabs,
  useToast,
  type SwatchOption,
} from '@ai-design-system/react';
import {
  Box,
  Check,
  Download,
  ExternalLink,
  Film,
  FolderOpen,
  Image,
  Palette,
  Play,
  RefreshCw,
  RotateCcw,
  Send,
  Trash2,
  Upload,
} from 'lucide-react';
import { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState } from 'react';
const Live2DStageCanvas = lazy(() =>
  import('./Live2DStageCanvas').then((m) => ({ default: m.Live2DStageCanvas })),
);
const ThreeDStageCanvas = lazy(() =>
  import('./ThreeDStageCanvas').then((m) => ({ default: m.ThreeDStageCanvas })),
);
import { CLOUD_WORKSHOP_ORIGIN } from '../../config/nisooConfig';
import {
  SKIN_PRESETS,
  buildExportSkinJSON,
  parseImportedSkinJSON,
  type ExportedSkinFile,
  type SkinPreset,
} from '../../skin';
import { useUiTheme } from '../../theme';
import { pushUndoableToast } from '../ui';

const CLOUD_WORKSHOP_INDEX_URL = `${CLOUD_WORKSHOP_ORIGIN}/nisoo-index.json`;
const CLOUD_WORKSHOP_SUBMIT_URL = `${CLOUD_WORKSHOP_ORIGIN}/api/v1/submit`;

interface CloudWorkshopSkinItem {
  id: string;
  kind: string;
  name: string;
  author: string;
  mode: string;
  summary: string;
  swatches?: string[];
  downloads?: number;
  nisooSkin?: Partial<ExportedSkinFile>;
}
import {
  AVATAR_STATE_SLOTS,
  delete3DModel,
  deleteStateAsset,
  fetchAvatarPack,
  inferSlotFromFilename,
  isVideoMediaURL,
  saveAvatarSkin,
  setAvatarPackMode,
  upload3DModel,
  uploadLive2DFolder,
  uploadStateAsset,
  type AvatarPackInfo,
  type AvatarPackMode,
  type AvatarSkinConfig,
  type AvatarSlotCode,
  type SkinBackdropKind,
} from './avatarPackApi';
import { NISOO_FEATURES } from '../../config/nisooConfig';
import { useStageVisibilityPaused } from './ChibiStateStageMedia';

function WardrobePreviewVideo({
  src,
  active,
  className,
}: {
  src: string;
  active: boolean;
  className?: string;
}) {
  const videoRef = useRef<HTMLVideoElement | null>(null);
  const isPaused = useStageVisibilityPaused(videoRef, !active, active);

  useEffect(() => {
    const el = videoRef.current;
    if (!el) return;
    if (isPaused) {
      if (!el.paused) el.pause();
    } else if (el.paused) {
      void el.play().catch(() => {});
    }
  }, [isPaused, src]);

  return (
    <video
      ref={videoRef}
      src={src}
      autoPlay={!isPaused}
      preload={active ? 'auto' : 'metadata'}
      loop
      muted
      playsInline
      className={className}
    />
  );
}

const ACCENT_SWATCHES: readonly SwatchOption[] = [
  { id: '#18181b', label: '极简曜黑', hex: '#18181b' },
  { id: '#2563eb', label: '明净钴蓝', hex: '#2563eb' },
  { id: '#38bdf8', label: '冰蓝微光', hex: '#38bdf8' },
  { id: '#10b981', label: '森屿松绿', hex: '#10b981' },
  { id: '#e11d48', label: '浅樱绯红', hex: '#e11d48' },
  { id: '#f59e0b', label: '暖金琥珀', hex: '#f59e0b' },
  { id: '#0ea5e9', label: '晴空天青', hex: '#0ea5e9' },
  { id: '#475569', label: '石墨冷灰', hex: '#475569' },
];

const BACKDROP_CHOICES: ReadonlyArray<{ id: SkinBackdropKind; label: string }> = [
  { id: 'auto', label: '随主题自动' },
  { id: 'fluid', label: '流体光影' },
  { id: 'fluted-glass', label: '棱纹玻璃' },
  { id: 'rays', label: '深空射线' },
  { id: 'nebula', label: '星云流动' },
  { id: 'particles', label: '星尘粒子' },
  { id: 'none', label: '纯净关闭' },
];

type WardrobeTab = 'skin' | 'states' | 'startup' | 'engines';

export function AvatarWardrobeDrawer({
  initialTab='skin',
  open,
  onOpenChange,
  personaId,
  personaName,
  onPreviewStartup,
}: {
  initialTab?: WardrobeTab;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  personaId: string;
  personaName: string;
  onPreviewStartup?: () => void;
}) {
  const { activeThemeId, setTheme } = useUiTheme();
  const toast = useToast();
  const [pack, setPack] = useState<AvatarPackInfo | null>(null);
  const [activeTab, setActiveTab] = useState<WardrobeTab>(initialTab);
  const [busyMsg, setBusyMsg] = useState('');
  const [error, setError] = useState('');
  const [cloudItems, setCloudItems] = useState<CloudWorkshopSkinItem[]>([]);
  const [cloudLoading, setCloudLoading] = useState(false);
  const [cloudError, setCloudError] = useState('');
  const [cloudFetchedOnce, setCloudFetchedOnce] = useState(false);
  const [hoveredSlot, setHoveredSlot] = useState<string>('');
  const [submitOpen, setSubmitOpen] = useState(false);
  const [submitName, setSubmitName] = useState('');
  const [submitAuthor, setSubmitAuthor] = useState('');
  const [submitSummary, setSubmitSummary] = useState('');
  const [submitting, setSubmitting] = useState(false);
  const [draftAccent, setDraftAccent] = useState('');
  const [draftOpacityPct, setDraftOpacityPct] = useState<number | null>(null);
  const [draftBlurPx, setDraftBlurPx] = useState<number | null>(null);
  const [draftStartupSec, setDraftStartupSec] = useState<number | null>(null);
  const [pendingLive2DConfirm, setPendingLive2DConfirm] = useState<{
    kind: 'core' | 'replace-model';
    items: Array<{ file: File; relativePath: string }>;
    message: string;
  } | null>(null);

  const mountedRef = useRef(true);
  const cloudAbortRef = useRef<AbortController | null>(null);
  const skinCommitTimerRef = useRef<number | null>(null);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      cloudAbortRef.current?.abort();
      if (skinCommitTimerRef.current !== null) {
        window.clearTimeout(skinCommitTimerRef.current);
      }
    };
  }, []);

  useEffect(() => {
    if (open) setActiveTab(initialTab);
  }, [initialTab, open]);

  const loadCloudWorkshop = useCallback(async () => {
    cloudAbortRef.current?.abort();
    const controller = new AbortController();
    cloudAbortRef.current = controller;
    setCloudLoading(true);
    setCloudError('');
    const timeoutId = window.setTimeout(() => controller.abort(), 12000);
    try {
      const res = await fetch(CLOUD_WORKSHOP_INDEX_URL, {
        headers: { Accept: 'application/json' },
        signal: controller.signal,
        credentials: 'omit',
        referrerPolicy: 'no-referrer',
      });
      if (!res.ok) throw new Error(`HTTP ${res.status}`);
      const data = (await res.json()) as { items?: CloudWorkshopSkinItem[] };
      if (!mountedRef.current || controller.signal.aborted) return;
      const skins = (Array.isArray(data.items) ? data.items : []).filter(
        (it) => it && (it.kind === 'nisoo-skin' || it.kind === 'nisoo-skin') && it.nisooSkin,
      );
      const unique = new Map<string, CloudWorkshopSkinItem>();
      for (const item of skins) {
        if (!item.id || typeof item.name !== 'string') continue;
        try {
          const nisooSkin = parseImportedSkinJSON(JSON.stringify(item));
          unique.set(item.id, { ...item, nisooSkin });
        } catch { /* An invalid submission must not hide the rest of the catalog. */ }
      }
      setCloudItems([...unique.values()]);
    } catch {
      if (mountedRef.current) {
        setCloudError('云端创意工坊暂不可达，仍可正常使用本地预设与皮肤包导入');
      }
    } finally {
      window.clearTimeout(timeoutId);
      if (mountedRef.current) {
        setCloudLoading(false);
        setCloudFetchedOnce(true);
      }
    }
  }, []);

  useEffect(() => {
    if (!open || activeTab !== 'skin') return;
    if (cloudFetchedOnce || cloudLoading) return;
    void loadCloudWorkshop();
  }, [open, activeTab, cloudFetchedOnce, cloudLoading, loadCloudWorkshop]);

  const folderInputRef = useRef<HTMLInputElement | null>(null);
  const setFolderInputEl = useCallback((el: HTMLInputElement | null) => {
    folderInputRef.current = el;
    if (el) {
      el.setAttribute('webkitdirectory', '');
      el.setAttribute('directory', '');
    }
  }, []);
  const coreInputRef = useRef<HTMLInputElement | null>(null);
  const model3dInputRef = useRef<HTMLInputElement | null>(null);
  const batchMediaInputRef = useRef<HTMLInputElement | null>(null);
  const importSkinInputRef = useRef<HTMLInputElement | null>(null);
  const [threeDPreviewFailed, setThreeDPreviewFailed] = useState(false);
  const [pending3DDeleteConfirm, setPending3DDeleteConfirm] = useState(false);

  useEffect(() => {
    if (!open) {
      setPendingLive2DConfirm(null);
      setPending3DDeleteConfirm(false);
      return;
    }
    const controller = new AbortController();
    setError('');
    setPendingLive2DConfirm(null);
    setPending3DDeleteConfirm(false);
    void fetchAvatarPack(personaId, controller.signal)
      .then((res) => {
        if (controller.signal.aborted || !mountedRef.current) return;
        setPack(res);
        setThreeDPreviewFailed(false);
      })
      .catch((err: unknown) => {
        if (!controller.signal.aborted && mountedRef.current) {
          setError(err instanceof Error ? err.message : '读取形象配置失败');
        }
      });
    return () => {
      controller.abort();
    };
  }, [open, personaId]);

  useEffect(() => {
    setDraftAccent('');
    setDraftOpacityPct(null);
    setDraftBlurPx(null);
    setDraftStartupSec(null);
  }, [pack?.skin]);

  const currentSkin: AvatarSkinConfig = {
    presetId: pack?.skin?.presetId || '',
    accentColor: pack?.skin?.accentColor || '',
    backdropKind: pack?.skin?.backdropKind || 'auto',
    wallpaperOpacity: pack?.skin?.wallpaperOpacity ?? 0.3,
    wallpaperBlur: pack?.skin?.wallpaperBlur ?? 6,
    startupEnabled: pack?.skin?.startupEnabled ?? true,
    startupMuted: pack?.skin?.startupMuted ?? true,
    startupMaxSec: pack?.skin?.startupMaxSec || 5,
  };

  const pushSuccess = (msg: string, action?: { label: string; onClick: () => void }) => {
    if (action) {
      pushUndoableToast(toast, {
        tone: 'success',
        title: '同步成功',
        description: msg,
        duration: 5500,
        undoLabel: action.label,
        onUndo: action.onClick,
      });
      return;
    }
    toast.notify({
      tone: 'success',
      title: '同步成功',
      description: msg,
      duration: 3200,
    });
  };

  const commitSkin = async (patch: Partial<AvatarSkinConfig>, msg?: string, action?: { label: string; onClick: () => void }, theme?: typeof activeThemeId) => {
    if (mountedRef.current) {
      setBusyMsg('正在保存皮肤设置…');
      setError('');
    }
    try {
      const nextSkin: AvatarSkinConfig = { ...currentSkin, ...patch };
      const res = await saveAvatarSkin(personaId, nextSkin);
      if (mountedRef.current) setPack(res);
      if (theme) setTheme(theme);
      if (msg) pushSuccess(msg, action);
    } catch (err) {
      if (mountedRef.current) setError(err instanceof Error ? err.message : '保存皮肤配置失败');
    } finally {
      if (mountedRef.current) setBusyMsg('');
    }
  };

  const scheduleSkinPatch = (patch: Partial<AvatarSkinConfig>, msg?: string) => {
    if (skinCommitTimerRef.current !== null) {
      window.clearTimeout(skinCommitTimerRef.current);
    }
    skinCommitTimerRef.current = window.setTimeout(() => {
      skinCommitTimerRef.current = null;
      void commitSkin(patch, msg);
    }, 280);
  };

  const restoreSkinSnapshot = (targetPersonaId: string, prevSkin: AvatarSkinConfig, prevTheme: typeof activeThemeId, message: string) => {
    void (async () => {
      try {
        const res = await saveAvatarSkin(targetPersonaId, prevSkin);
        if (mountedRef.current) setPack(res);
        setTheme(prevTheme);
        pushSuccess(message);
      } catch (err) {
        if (mountedRef.current) setError(err instanceof Error ? err.message : '撤销失败');
      }
    })();
  };

  const handleApplyPreset = async (preset: SkinPreset) => {
    const prevTheme = activeThemeId;
    const prevSkin: AvatarSkinConfig = { ...currentSkin };
    const targetPid = personaId;
    await commitSkin(
      {
        presetId: preset.id,
        accentColor: preset.accentColor,
        wallpaperOpacity: preset.wallpaperOpacity,
        wallpaperBlur: preset.wallpaperBlur,
      },
      `已切换皮肤为「${preset.name}」并同步主舱与控制中心。`,
      {
        label: '撤销',
        onClick: () => restoreSkinSnapshot(targetPid, prevSkin, prevTheme, '已撤销刚才的皮肤切换。'),
      }, preset.themeId,
    );
  };

  const handleModeSwitch = async (mode: AvatarPackMode, reset = false) => {
    const prevTheme = activeThemeId;
    const prevMode: AvatarPackMode = pack?.mode || mode;
    const prevSkin: AvatarSkinConfig = { ...currentSkin };
    setBusyMsg(reset ? '正在恢复默认形象与皮肤…' : '正在切换表现引擎…');
    setError('');
    try {
      const next = await setAvatarPackMode(personaId, mode, reset);
      setPack(next);
      if (reset) {
        setTheme('muse');
      }
      pushSuccess(
        reset ? '已重置为默认极简纯白皮肤与默认形象。' : '当前角色形象模式已切换并同步至桌宠。',
        reset
          ? {
              label: '撤销重置',
              onClick: () => {
                setTheme(prevTheme);
                void (async () => {
                  try {
                    const restoredMode = await setAvatarPackMode(personaId, prevMode, false);
                    setPack(restoredMode);
                    const restoredSkin = await saveAvatarSkin(personaId, prevSkin);
                    setPack(restoredSkin);
                    pushSuccess('已恢复重置前的主题与形象配置。');
                  } catch (restoreErr) {
                    setError(restoreErr instanceof Error ? restoreErr.message : '撤销重置失败');
                  }
                })();
              },
            }
          : undefined,
      );
    } catch (err) {
      setError(err instanceof Error ? err.message : '切换失败');
    } finally {
      setBusyMsg('');
    }
  };

  const handleStateFile = async (slot: AvatarSlotCode, file: File | undefined) => {
    if (!file) return;
    setBusyMsg(`正在上传 ${slot} 素材…`);
    setError('');
    try {
      const next = await uploadStateAsset(personaId, slot, file);
      setPack(next);
      pushSuccess(
        slot === 'wallpaper'
          ? '自定义壁纸已启用并应用到伴侣主舱背景。'
          : slot === 'startup'
            ? '启动开场动画已上传，可点击「立即预览」测试效果。'
            : `已上传并启用「${slot}」状态素材，主舞台与悬浮桌宠已同步。`,
      );
    } catch (err) {
      setError(err instanceof Error ? err.message : '上传素材失败');
    } finally {
      setBusyMsg('');
    }
  };

  const handleDeleteSlot = async (slot: AvatarSlotCode) => {
    setBusyMsg(`正在清除 ${slot} 素材…`);
    setError('');
    try {
      const next = await deleteStateAsset(personaId, slot);
      setPack(next);
      pushSuccess(`已清除「${slot}」自定义素材。`);
    } catch (err) {
      setError(err instanceof Error ? err.message : '清除素材失败');
    } finally {
      setBusyMsg('');
    }
  };

  const handle3DModelFile = async (file: File | undefined) => {
    if (!file) return;
    if (!/\.(glb|vrm)$/i.test(file.name)) {
      setError('仅支持 .glb 或 .vrm 格式的 3D 模型文件。');
      return;
    }
    setPending3DDeleteConfirm(false);
    setBusyMsg(`正在上传 3D 模型「${file.name}」…`);
    setError('');
    try {
      const next = await upload3DModel(personaId, file);
      setPack(next);
      setThreeDPreviewFailed(false);
      pushSuccess(`已上传并启用 3D 模型「${file.name}」，聊天舞台与桌宠已同步。`);
    } catch (err) {
      setError(err instanceof Error ? err.message : '上传 3D 模型失败');
    } finally {
      setBusyMsg('');
    }
  };

  const handleDelete3DModel = async () => {
    setPending3DDeleteConfirm(false);
    setBusyMsg('正在移除自定义 3D 模型…');
    setError('');
    try {
      const next = await delete3DModel(personaId);
      setPack(next);
      setThreeDPreviewFailed(false);
      pushSuccess('已移除自定义 3D 模型，已回归内置 3D 角色形象。');
    } catch (err) {
      setError(err instanceof Error ? err.message : '移除自定义 3D 模型失败');
    } finally {
      setBusyMsg('');
    }
  };

  const handleBatchStateFiles = async (files: FileList | null) => {
    if (!files || !files.length) return;
    setBusyMsg(`正在批量识别并上传 ${files.length} 个动态素材…`);
    setError('');
    try {
      let latestPack: AvatarPackInfo | null = null;
      const uploadedSlots: string[] = [];
      const skippedFiles: string[] = [];

      for (const file of Array.from(files)) {
        const matched = inferSlotFromFilename(file.name);
        if (!matched || matched === 'startup' || matched === 'wallpaper') {
          skippedFiles.push(file.name);
          continue;
        }
        latestPack = await uploadStateAsset(personaId, matched, file);
        uploadedSlots.push(`${matched} (${file.name})`);
      }

      if (latestPack) setPack(latestPack);
      if (!uploadedSlots.length) {
        setError(
          `未能从文件名识别出状态槽位（${skippedFiles.join('、')}）。请按待机/说话/倾听/思考/干活/开心/休眠命名。`,
        );
      } else {
        pushSuccess(
          `已自动归位 ${uploadedSlots.length} 项素材${
            skippedFiles.length ? `（跳过未识别：${skippedFiles.join('、')}）` : ''
          }`,
        );
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : '批量上传失败');
    } finally {
      setBusyMsg('');
    }
  };

  const commitLive2DUpload = async (
    items: Array<{ file: File; relativePath: string }>,
    coreOnly: boolean,
  ) => {
    setBusyMsg(`正在导入 ${items.length} 个 Live2D 文件…`);
    setError('');
    try {
      const next = await uploadLive2DFolder(
        personaId,
        coreOnly ? items : items.filter((i) => /\.(json|moc3|png|webp|jpe?g|wav|mp3|ogg)$/i.test(i.file.name)),
      );
      setPack(next);
      setPendingLive2DConfirm(null);
      pushSuccess(
        !next.live2d.modelJsonUrl
          ? '已导入核心，请选择模型文件夹。'
          : next.live2d.hasCubismCore
            ? 'Live2D 文件已导入。'
            : '模型已保存，请补充 Cubism Core。',
      );
    } catch (err) {
      setError(err instanceof Error ? err.message : '导入 Live2D 模型失败');
    } finally {
      setBusyMsg('');
    }
  };

  const handleLive2DFiles = async (fileList: FileList | null) => {
    if (!fileList || !fileList.length) return;
    setError('');
    setPendingLive2DConfirm(null);
    try {
      const items = Array.from(fileList).map((file) => ({
        file,
        relativePath: (file as File & { webkitRelativePath?: string }).webkitRelativePath || file.name,
      }));
      const coreOnly = items.length === 1 && !items[0].file.webkitRelativePath;
      if (coreOnly) {
        if (items[0].file.name !== 'live2dcubismcore.min.js') throw Error('请选择 live2dcubismcore.min.js');
        setPendingLive2DConfirm({
          kind: 'core',
          items,
          message: 'Cubism Core 将在本地运行，请确认该文件来自官方 SDK。',
        });
        return;
      }
      const models = items.filter((i) => i.relativePath.endsWith('.model3.json'));
      if (models.length !== 1) throw Error('请选择只含一份 .model3.json 的模型目录。');
      const model = models[0];
      const base = model.relativePath.slice(0, -model.file.name.length);
      const refs = JSON.parse(await model.file.text())?.FileReferences;
      const paths = new Set(items.filter((i) => i.file.size).map((i) => i.relativePath));
      if (
        !refs?.Moc?.endsWith('.moc3') ||
        !Array.isArray(refs.Textures) ||
        !refs.Textures.length ||
        ![refs.Moc, ...refs.Textures].every(
          (rel) => typeof rel === 'string' && paths.has(base + rel.replace(/^\.\//, '')),
        )
      ) {
        throw Error('模型缺少 .moc3 或纹理，请选择完整文件夹。');
      }
      if (pack?.live2d?.modelJsonUrl) {
        setPendingLive2DConfirm({
          kind: 'replace-model',
          items,
          message: `将替换「${personaName}」当前的 Live2D 模型资源（共 ${items.length} 个文件）。`,
        });
        return;
      }
      await commitLive2DUpload(items, false);
    } catch (err) {
      setError(err instanceof Error ? err.message : '导入 Live2D 模型失败');
    }
  };

  const handleExportSkin = () => {
    const json = buildExportSkinJSON({
      presetId: currentSkin.presetId || undefined,
      themeId: activeThemeId,
      accentColor: currentSkin.accentColor || undefined,
      backdropKind: currentSkin.backdropKind || undefined,
      wallpaperOpacity: currentSkin.wallpaperOpacity,
      wallpaperBlur: currentSkin.wallpaperBlur,
      startupEnabled: currentSkin.startupEnabled,
      startupMuted: currentSkin.startupMuted,
      startupMaxSec: currentSkin.startupMaxSec,
    });
    const blob = new Blob([json], { type: 'application/json;charset=utf-8' });
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = `${personaId || 'nisoo'}.nisoo-skin.json`;
    a.click();
    window.setTimeout(() => URL.revokeObjectURL(url), 1500);
    pushSuccess('已导出当前皮肤包配置（.nisoo-skin.json）。');
  };

  const handleApplyCloudSkin = async (item: CloudWorkshopSkinItem) => {
    try {
      const normalized = parseImportedSkinJSON(JSON.stringify(item));
      const prevTheme = activeThemeId;
      const prevSkin: AvatarSkinConfig = { ...currentSkin };
      const targetPid = personaId;
      await commitSkin(
        {
          presetId: normalized.presetId || item.id,
          accentColor: normalized.accentColor || '',
          backdropKind: normalized.backdropKind || 'auto',
          wallpaperOpacity: normalized.wallpaperOpacity,
          wallpaperBlur: normalized.wallpaperBlur,
          startupEnabled: normalized.startupEnabled,
          startupMuted: normalized.startupMuted,
          startupMaxSec: normalized.startupMaxSec,
        },
        `已从创意工坊应用皮肤「${item.name}」。`,
        {
          label: '撤销',
          onClick: () => restoreSkinSnapshot(targetPid, prevSkin, prevTheme, '已撤销云端皮肤切换。'),
        }, normalized.themeId,
      );
    } catch (err) {
      setError(err instanceof Error ? err.message : '应用云端皮肤失败');
    }
  };

  const handleSubmitCurrentSkin = async () => {
    const cleanName = submitName.trim();
    if (!cleanName) {
      setError('请先填写要投稿的皮肤名称');
      return;
    }
    setSubmitting(true);
    setError('');
    try {
      const isDarkMode = activeThemeId === 'midnight' || activeThemeId === 'ohlao';
      const payload = {
        app: 'nisoo',
        kind: 'nisoo-skin',
        name: cleanName,
        author: submitAuthor.trim() || 'Nisoo 创作者',
        mode: isDarkMode ? 'dark' : 'light',
        summary: submitSummary.trim() || '来自 Nisoo 客户端投稿的自定义皮肤方案',
        tags: ['Nisoo', isDarkMode ? '暗色' : '浅色'],
        nisooSkin: {
          schema: 'nisoo-skin-v1',
          presetId: currentSkin.presetId || undefined,
          themeId: activeThemeId,
          accentColor: currentSkin.accentColor || '#38bdf8',
          backdropKind: currentSkin.backdropKind || 'auto',
          wallpaperOpacity: currentSkin.wallpaperOpacity,
          wallpaperBlur: currentSkin.wallpaperBlur,
          startupEnabled: currentSkin.startupEnabled,
          startupMuted: currentSkin.startupMuted,
          startupMaxSec: currentSkin.startupMaxSec,
        },
      };
      const res = await fetch(CLOUD_WORKSHOP_SUBMIT_URL, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(payload),
      });
      const data = (await res.json().catch(() => ({}))) as { ok?: boolean; id?: string; message?: string; error?: string };
      if (!res.ok || !data.ok) {
        throw new Error(data.message || data.error || `HTTP ${res.status}`);
      }
      setSubmitOpen(false);
      setSubmitName('');
      setSubmitSummary('');
      pushSuccess(`投稿已提交至创意工坊审核队列（编号：${data.id || 'pending'}）。`);
    } catch (err) {
      setError(err instanceof Error ? err.message : '投稿提交失败');
    } finally {
      setSubmitting(false);
    }
  };

  const handleImportSkin = async (file: File | undefined) => {
    if (!file) return;
    try {
      const text = await file.text();
      const imported = parseImportedSkinJSON(text);
      await commitSkin(
        {
          presetId: imported.presetId || '',
          accentColor: imported.accentColor || '',
          backdropKind: imported.backdropKind || 'auto',
          wallpaperOpacity: imported.wallpaperOpacity,
          wallpaperBlur: imported.wallpaperBlur,
          startupEnabled: imported.startupEnabled,
          startupMuted: imported.startupMuted,
          startupMaxSec: imported.startupMaxSec,
        },
        `已成功导入皮肤包「${file.name}」。`, undefined, imported.themeId,
      );
    } catch (err) {
      setError(err instanceof Error ? err.message : '皮肤文件导入失败');
    }
  };

  const { communitySkins, cloudByPresetId } = useMemo(() => {
    const presetIds = new Set(SKIN_PRESETS.map((p) => p.id));
    const byPreset = new Map<string, CloudWorkshopSkinItem>();
    const community: CloudWorkshopSkinItem[] = [];
    for (const item of cloudItems) {
      const pid = item.nisooSkin?.presetId || '';
      if (pid && presetIds.has(pid) && item.id === `nisoo-${pid}`) {
        byPreset.set(pid, item);
      } else {
        community.push(item);
      }
    }
    return { communitySkins: community, cloudByPresetId: byPreset };
  }, [cloudItems]);
  const wallpaperUrl = pack?.states?.wallpaper;
  const startupUrl = pack?.states?.startup;
  const displayAccentColor = draftAccent || currentSkin.accentColor || '#38bdf8';
  const displayOpacityPct = draftOpacityPct ?? Math.round((currentSkin.wallpaperOpacity ?? 0.3) * 100);
  const displayBlurPx = draftBlurPx ?? (currentSkin.wallpaperBlur ?? 6);
  const displayStartupSec = draftStartupSec ?? (currentSkin.startupMaxSec || 5);

  return (
      <div className="nisoo-wardrobe-body" aria-label={`${personaName}的装扮`}>
        <div className="nisoo-wardrobe-status">
          <span>{personaName} · 当前形象</span>
          <div style={{ display: 'flex', gap: 6, flexWrap: 'wrap', alignItems: 'center' }}>
            <UiBadge variant="compound" tone="info" prefix="引擎">
              {pack?.mode === '3d'
                ? pack.model3d?.modelUrl
                  ? '3D 自定义模型'
                  : '3D 形象'
                : pack?.mode === 'puppet'
                  ? '2.5D 动效形象'
                  : pack?.mode === 'live2d'
                    ? pack.live2d?.hasCubismCore ? 'Live2D' : '等待 Cubism Core'
                    : pack?.mode === 'states'
                      ? '动态形象'
                      : '默认形象'}
            </UiBadge>
            {wallpaperUrl ? <UiBadge variant="dot" tone="accent">已设壁纸</UiBadge> : null}
            {startupUrl ? <UiBadge variant="dot" tone="success">自定义开机动画</UiBadge> : null}
          </div>
        </div>

        {error ? <UiAlert tone="danger" title="操作未完成" description={error} /> : null}

        <UiTabs
          label="形象与换肤分区"
          variant="segment"
          value={activeTab}
          onValueChange={(v) => setActiveTab(v as WardrobeTab)}
          items={[
            { value: 'skin', label: '皮肤' },
            { value: 'states', label: '动作' },
            { value: 'startup', label: '开场' },
            { value: 'engines', label: NISOO_FEATURES.experimental3DStage ? '3D / 2.5D / Live2D' : '2.5D 动效' },
          ]}
        />

        {activeTab === 'skin' ? (
          <>
            <UiSettingsSection title="主题画廊">
              <div className="nisoo-skin-preset-grid">
                {SKIN_PRESETS.map((preset) => {
                  const selected =
                    currentSkin.presetId === preset.id ||
                    (!currentSkin.presetId && activeThemeId === preset.themeId && (!currentSkin.accentColor || currentSkin.accentColor === preset.accentColor));
                  const cloud = cloudByPresetId.get(preset.id);
                  return (
                    <button
                      key={preset.id}
                      type="button"
                      className={`nisoo-skin-preset-card${selected ? ' is-selected' : ''}`}
                      disabled={Boolean(busyMsg)}
                      onClick={() => void (cloud ? handleApplyCloudSkin(cloud) : handleApplyPreset(preset))}
                    >
                      <span
                        className="nisoo-skin-swatch"
                        style={{
                          background: preset.swatchTop,
                          borderColor: preset.accentColor,
                        }}
                      >
                        <i style={{ background: preset.accentColor }} />
                      </span>
                      <span className="nisoo-skin-copy">
                        <strong>
                          {preset.name}
                          {selected ? <Check size={13} /> : null}
                        </strong>
                        <small>{preset.subtitle}</small>
                      </span>
                    </button>
                  );
                })}
              </div>

              <div className="nisoo-accent-swatches">
                <UiColorSwatchPicker
                  label="点缀主色色板"
                  swatches={ACCENT_SWATCHES}
                  value={ACCENT_SWATCHES.some((s) => s.id === currentSkin.accentColor) ? currentSkin.accentColor : undefined}
                  onValueChange={(hex) => void commitSkin({ accentColor: hex, presetId: '' }, '已应用点缀主色')}
                />
              </div>

              <div className="nisoo-backdrop-panel">
                <span className="nisoo-backdrop-title">动态氛围着色器</span>
                <div className="nisoo-backdrop-grid">
                  {BACKDROP_CHOICES.map((opt) => {
                    const selected = (currentSkin.backdropKind || 'auto') === opt.id;
                    return (
                      <button
                        key={opt.id || 'auto'}
                        type="button"
                        disabled={Boolean(busyMsg)}
                        className={`nisoo-backdrop-chip${selected ? ' is-active' : ''}`}
                        onClick={() => void commitSkin({ backdropKind: opt.id }, `已切换氛围着色器为「${opt.label}」`)}
                      >
                        {opt.label}
                      </button>
                    );
                  })}
                </div>
              </div>

              <div className="nisoo-skin-toolbar">
                <label className="nisoo-skin-color-picker">
                  <Palette size={14} />
                  <span>自定义色值</span>
                  <input
                    type="color"
                    value={displayAccentColor}
                    onChange={(e) => {
                      const val = e.target.value;
                      setDraftAccent(val);
                      scheduleSkinPatch({ accentColor: val, presetId: '' }, '已更新自定义点缀色');
                    }}
                  />
                </label>

                <input
                  ref={importSkinInputRef}
                  type="file"
                  accept=".json"
                  hidden
                  onChange={(e) => {
                    void handleImportSkin(e.target.files?.[0]);
                    e.target.value = '';
                  }}
                />
                <div style={{ display: 'flex', gap: 6, flexWrap: 'wrap' }}>
                  <UiButton
                    size="sm"
                    variant="outline"
                    disabled={Boolean(busyMsg)}
                    onClick={() => importSkinInputRef.current?.click()}
                  >
                    <Upload size={13} /> 导入皮肤包
                  </UiButton>
                  <UiButton size="sm" variant="outline" disabled={Boolean(busyMsg)} onClick={handleExportSkin}>
                    <Download size={13} /> 导出皮肤
                  </UiButton>
                  <UiButton
                    size="sm"
                    variant="outline"
                    disabled={Boolean(busyMsg)}
                    onClick={() => setSubmitOpen((v) => !v)}
                  >
                    <Send size={13} /> 投稿到工坊
                  </UiButton>
                </div>
              </div>

              {submitOpen ? (
                <div className="nisoo-workshop-submit-box">
                  <div className="nisoo-workshop-submit-head">
                    <strong>投稿当前配色方案至 Nisoo 工坊</strong>
                    <span>审核通过后全网 Nisoo 用户均可一键应用</span>
                  </div>
                  <div className="nisoo-workshop-submit-fields">
                    <input
                      type="text"
                      maxLength={48}
                      placeholder="皮肤名称（例如：雾岚青灰）"
                      value={submitName}
                      onChange={(e) => setSubmitName(e.target.value)}
                    />
                    <input
                      type="text"
                      maxLength={36}
                      placeholder="作者署名（选填）"
                      value={submitAuthor}
                      onChange={(e) => setSubmitAuthor(e.target.value)}
                    />
                  </div>
                  <input
                    type="text"
                    maxLength={160}
                    placeholder="一句话简介（选填）"
                    value={submitSummary}
                    onChange={(e) => setSubmitSummary(e.target.value)}
                  />
                  <div className="nisoo-workshop-submit-acts">
                    <UiButton size="sm" variant="outline" onClick={() => setSubmitOpen(false)}>
                      取消
                    </UiButton>
                    <UiButton
                      size="sm"
                      disabled={submitting}
                      onClick={() => void handleSubmitCurrentSkin()}
                    >
                      {submitting ? '正在提交…' : '提交审核'}
                    </UiButton>
                  </div>
                </div>
              ) : null}
            </UiSettingsSection>

            <UiSettingsSection title="社区皮肤">
              <div className="nisoo-workshop-bar">
                <span className="nisoo-workshop-hint">
                  {cloudLoading
                    ? '正在同步云端工坊…'
                    : cloudError
                      ? cloudError
                      : `已同步 ${cloudItems.length} 款，${cloudItems.length - communitySkins.length} 款已合并到上方画廊`}
                </span>
                <div style={{ display: 'flex', gap: 6 }}>
                  <UiButton
                    size="sm"
                    variant="outline"
                    disabled={cloudLoading}
                    onClick={() => void loadCloudWorkshop()}
                  >
                    <RefreshCw size={12} /> 刷新
                  </UiButton>
                  <a
                    className="nisoo-workshop-ext-link"
                    href={CLOUD_WORKSHOP_ORIGIN}
                    target="_blank"
                    rel="noopener noreferrer"
                  >
                    <ExternalLink size={12} /> 逛网页工坊
                  </a>
                </div>
              </div>
              {communitySkins.length > 0 ? (
                <div className="nisoo-skin-preset-grid">
                  {communitySkins.map((item) => {
                    const sw = item.swatches && item.swatches.length >= 3 ? item.swatches : ['#F8FAFC', '#E2E8F0', '#2563EB'];
                    const selected =
                      currentSkin.presetId === (item.nisooSkin?.presetId || item.id) &&
                      (!item.nisooSkin?.accentColor || currentSkin.accentColor === item.nisooSkin.accentColor);
                    return (
                      <button
                        key={item.id}
                        type="button"
                        className={`nisoo-skin-preset-card${selected ? ' is-selected' : ''}`}
                        disabled={Boolean(busyMsg)}
                        onClick={() => void handleApplyCloudSkin(item)}
                      >
                        <span
                          className="nisoo-skin-swatch"
                          style={{ background: sw[0], borderColor: sw[2] }}
                        >
                          <i style={{ background: sw[2] }} />
                        </span>
                        <span className="nisoo-skin-copy">
                          <strong>
                            {item.name.replace(/\s*·\s*Nisoo\s*皮肤$/i, '')}
                            {selected ? <Check size={13} /> : null}
                          </strong>
                          <small>{item.author}</small>
                        </span>
                      </button>
                    );
                  })}
                </div>
              ) : null}
            </UiSettingsSection>

            <UiSettingsSection
              title="动态视频 / 静态壁纸"
              description="支持 MP4 / WebM / 图片。"
            >
              <div className="nisoo-wallpaper-box">
                <label className="nisoo-wallpaper-drop">
                  <input
                    type="file"
                    accept=".png,.webp,.jpg,.jpeg,.gif,.apng,.webm,.mp4,.mov"
                    hidden
                    disabled={Boolean(busyMsg)}
                    onChange={(e) => {
                      void handleStateFile('wallpaper', e.target.files?.[0]);
                      e.target.value = '';
                    }}
                  />
                  {wallpaperUrl ? (
                    isVideoMediaURL(wallpaperUrl) ? (
                      <WardrobePreviewVideo src={wallpaperUrl} active={open && activeTab === 'skin'} className="nisoo-wallpaper-preview" />
                    ) : (
                      <img src={wallpaperUrl} alt="当前自定义壁纸" className="nisoo-wallpaper-preview" />
                    )
                  ) : (
                    <div className="nisoo-wallpaper-placeholder">
                      <Image size={20} />
                      <span>点击选择 MP4 / WebM 动态视频或图片设为壁纸</span>
                    </div>
                  )}
                </label>

                <div className="nisoo-wallpaper-controls">
                  <label className="nisoo-range-row">
                    <span>壁纸可见度：{displayOpacityPct}%</span>
                    <input
                      type="range"
                      min={5}
                      max={85}
                      step={5}
                      value={displayOpacityPct}
                      onChange={(e) => {
                        const pct = Number(e.target.value);
                        setDraftOpacityPct(pct);
                        scheduleSkinPatch({ wallpaperOpacity: pct / 100 });
                      }}
                    />
                  </label>
                  <label className="nisoo-range-row">
                    <span>毛玻璃柔和度：{displayBlurPx}px</span>
                    <input
                      type="range"
                      min={0}
                      max={24}
                      step={2}
                      value={displayBlurPx}
                      onChange={(e) => {
                        const blur = Number(e.target.value);
                        setDraftBlurPx(blur);
                        scheduleSkinPatch({ wallpaperBlur: blur });
                      }}
                    />
                  </label>
                  {wallpaperUrl ? (
                    <UiButton
                      size="sm"
                      variant="ghost"
                      disabled={Boolean(busyMsg)}
                      onClick={() => void handleDeleteSlot('wallpaper')}
                    >
                      <Trash2 size={13} /> 清除自定义壁纸
                    </UiButton>
                  ) : null}
                </div>
              </div>
            </UiSettingsSection>
          </>
        ) : null}

        {activeTab === 'states' ? (
          <UiSettingsSection title="动态形象素材包">
            <input
              ref={batchMediaInputRef}
              type="file"
              multiple
              accept=".png,.webp,.jpg,.jpeg,.gif,.apng,.webm,.mp4,.mov"
              hidden
              onChange={(e) => {
                void handleBatchStateFiles(e.target.files);
                e.target.value = '';
              }}
            />
            <div
              className="nisoo-batch-dropzone"
              onDragOver={(e) => e.preventDefault()}
              onDrop={(e) => {
                e.preventDefault();
                void handleBatchStateFiles(e.dataTransfer?.files || null);
              }}
              onClick={() => batchMediaInputRef.current?.click()}
            >
              <Film size={18} />
              <div>
                <strong>批量导入多段状态视频或动图</strong>
                <small>文件名含待机/说话/倾听/思考/干活/开心/休眠等词自动归位</small>
              </div>
            </div>

            <div className="nisoo-slot-grid">
              {AVATAR_STATE_SLOTS.map((item) => {
                const url = pack?.states?.[item.slot];
                return (
                  <div
                    key={item.slot}
                    className={`nisoo-slot-card${url ? ' is-filled' : ''}`}
                    onMouseEnter={() => setHoveredSlot(item.slot)}
                    onMouseLeave={() => setHoveredSlot((cur) => (cur === item.slot ? '' : cur))}
                    onFocus={() => setHoveredSlot(item.slot)}
                  >
                    <label
                      className="nisoo-slot-pick"
                      onDragOver={(e) => e.preventDefault()}
                      onDrop={(e) => {
                        e.preventDefault();
                        const file = e.dataTransfer?.files?.[0];
                        void handleStateFile(item.slot, file);
                      }}
                    >
                      <input
                        type="file"
                        accept=".png,.webp,.jpg,.jpeg,.gif,.apng,.webm,.mp4,.mov"
                        hidden
                        disabled={Boolean(busyMsg)}
                        onChange={(e) => {
                          void handleStateFile(item.slot, e.target.files?.[0]);
                          e.target.value = '';
                        }}
                      />
                      <div className="nisoo-slot-thumb">
                        {url ? (
                          isVideoMediaURL(url) ? (
                            <WardrobePreviewVideo src={url} active={open && activeTab === 'states' && hoveredSlot === item.slot} />
                          ) : (
                            <img src={url} alt={item.label} />
                          )
                        ) : (
                          <Upload size={16} />
                        )}
                      </div>
                      <div className="nisoo-slot-meta">
                        <strong>
                          {item.label}
                          {item.recommended ? <em>推荐</em> : null}
                        </strong>
                        <small>{url ? '点击或拖入替换' : item.hint}</small>
                      </div>
                    </label>
                    {url ? (
                      <button
                        type="button"
                        className="nisoo-slot-clear"
                        title={`移除 ${item.slot}`}
                        disabled={Boolean(busyMsg)}
                        onClick={() => void handleDeleteSlot(item.slot)}
                      >
                        <Trash2 size={13} />
                      </button>
                    ) : null}
                  </div>
                );
              })}
            </div>
            <div className="nisoo-wardrobe-actions">
              <UiButton
                variant="primary"
                disabled={Boolean(busyMsg) || !Object.keys(pack?.states || {}).length}
                onClick={() => void handleModeSwitch('states', false)}
              >
                启用动态形象素材包
              </UiButton>
            </div>
          </UiSettingsSection>
        ) : null}

        {activeTab === 'startup' ? (
          <UiSettingsSection title="桌面启动开场动画">
            <div className="nisoo-startup-settings-card">
              <label className="nisoo-switch-row">
                <span style={{ display: 'inline-flex', alignItems: 'center', gap: 6 }}>
                  开启启动动画
                  <UiShortcutKey keys={['Esc']} />
                </span>
                <input
                  type="checkbox"
                  checked={currentSkin.startupEnabled ?? true}
                  disabled={Boolean(busyMsg)}
                  onChange={(e) =>
                    void commitSkin({ startupEnabled: e.target.checked }, e.target.checked ? '已启用启动动画' : '已关闭启动动画')
                  }
                />
              </label>

              <label className="nisoo-switch-row">
                <span>开场视频默认静音（勾选更不打扰）</span>
                <input
                  type="checkbox"
                  checked={currentSkin.startupMuted ?? true}
                  disabled={Boolean(busyMsg)}
                  onChange={(e) => void commitSkin({ startupMuted: e.target.checked })}
                />
              </label>

              <label className="nisoo-range-row">
                <span>最长展示时长：{displayStartupSec} 秒</span>
                <input
                  type="range"
                  min={2}
                  max={12}
                  step={1}
                  value={displayStartupSec}
                  onChange={(e) => {
                    const sec = Number(e.target.value);
                    setDraftStartupSec(sec);
                    scheduleSkinPatch({ startupMaxSec: sec });
                  }}
                />
              </label>
            </div>

            <label className="nisoo-wallpaper-drop" style={{ marginTop: 12 }}>
              <input
                type="file"
                accept=".png,.webp,.jpg,.jpeg,.gif,.apng,.webm,.mp4,.mov"
                hidden
                disabled={Boolean(busyMsg)}
                onChange={(e) => {
                  void handleStateFile('startup', e.target.files?.[0]);
                  e.target.value = '';
                }}
              />
              {startupUrl ? (
                isVideoMediaURL(startupUrl) ? (
                  <WardrobePreviewVideo src={startupUrl} active={open && activeTab === 'startup'} className="nisoo-wallpaper-preview" />
                ) : (
                  <img src={startupUrl} alt="开场动画素材" className="nisoo-wallpaper-preview" />
                )
              ) : (
                <div className="nisoo-wallpaper-placeholder">
                  <Film size={20} />
                  <span>点击上传 2–6 秒角色登场视频 / 动图（留空则使用内置「星枢唤醒」流光开场）</span>
                </div>
              )}
            </label>

            <div className="nisoo-wardrobe-actions" style={{ marginTop: 12 }}>
              {onPreviewStartup ? (
                <UiButton
                  variant="primary"
                  disabled={Boolean(busyMsg)}
                  onClick={() => {
                    onOpenChange(false);
                    onPreviewStartup();
                  }}
                >
                  <Play size={14} /> 立即预览启动动画
                </UiButton>
              ) : null}
              {startupUrl ? (
                <UiButton
                  variant="outline"
                  disabled={Boolean(busyMsg)}
                  onClick={() => void handleDeleteSlot('startup')}
                >
                  <Trash2 size={14} /> 恢复内置开场动画
                </UiButton>
              ) : null}
            </div>
          </UiSettingsSection>
        ) : null}

        {activeTab === 'engines' ? (
          <>
            {NISOO_FEATURES.experimental3DStage ? (
            <UiSettingsSection
              title={`3D 形象 · ${personaName}`}
              description="内置 22 角色专属 Three.js 3D 交互形象，支持拖拽旋转、视线跟随与上传 .glb / .vrm 模型。"
            >
              <input
                ref={model3dInputRef}
                type="file"
                accept=".glb,.vrm"
                hidden
                onChange={(e) => {
                  void handle3DModelFile(e.target.files?.[0]);
                  e.target.value = '';
                }}
              />
              {!threeDPreviewFailed ? (
                <div className="studio-live-preview" aria-label="3D 形象实时预览">
                  <Suspense fallback={null}>
                    <ThreeDStageCanvas
                      personaId={personaId}
                      personaName={personaName}
                      modelUrl={pack?.model3d?.modelUrl}
                      format={pack?.model3d?.format}
                      compact
                      paused={!open || activeTab !== 'engines'}
                      presenceState="idle"
                      speakingLevel={0}
                      isSpeaking={false}
                      onError={setThreeDPreviewFailed}
                    />
                  </Suspense>
                </div>
              ) : null}
              <div className="nisoo-l2d-card">
                <div>
                  <strong>3D 引擎状态</strong>
                  <span>
                    {pack?.model3d?.modelUrl
                      ? `${pack.model3d.fileName || '自定义模型'} · ${(pack.model3d.format || 'glb').toUpperCase()}${pack.model3d.fileSize ? ` (${(pack.model3d.fileSize / 1024 / 1024).toFixed(1)} MB)` : ''}`
                      : '内置 22 角色 Three.js 3D 形象已就绪'}
                  </span>
                </div>
              </div>
              <div className="nisoo-wardrobe-actions">
                <UiButton
                  variant={pack?.mode === '3d' ? 'secondary' : 'primary'}
                  disabled={Boolean(busyMsg) || pack?.mode === '3d'}
                  onClick={() => void handleModeSwitch('3d', false)}
                >
                  <Box size={14} /> {pack?.mode === '3d' ? '3D 形象使用中' : '启用 3D 形象'}
                </UiButton>
                <UiButton
                  variant="outline"
                  disabled={Boolean(busyMsg)}
                  onClick={() => model3dInputRef.current?.click()}
                >
                  <Upload size={14} /> 上传 .glb / .vrm 模型
                </UiButton>
                {pack?.model3d?.modelUrl ? (
                  <UiButton
                    variant="ghost"
                    disabled={Boolean(busyMsg)}
                    onClick={() => setPending3DDeleteConfirm(true)}
                  >
                    <Trash2 size={14} /> 移除自定义模型
                  </UiButton>
                ) : null}
              </div>
              {pending3DDeleteConfirm && pack?.model3d?.modelUrl ? (
                <UiAlert tone="warning" title="确认移除自定义 3D 模型">
                  <p style={{ margin: '0 0 8px' }}>移除后将立即回归内置 22 角色 3D 形象。</p>
                  <div style={{ display: 'flex', gap: 8 }}>
                    <UiButton
                      size="sm"
                      variant="primary"
                      disabled={Boolean(busyMsg)}
                      onClick={() => void handleDelete3DModel()}
                    >
                      确认移除
                    </UiButton>
                    <UiButton
                      size="sm"
                      variant="ghost"
                      disabled={Boolean(busyMsg)}
                      onClick={() => setPending3DDeleteConfirm(false)}
                    >
                      取消
                    </UiButton>
                  </div>
                </UiAlert>
              ) : null}
            </UiSettingsSection>
            ) : null}

            <UiSettingsSection title={`2.5D 动效工坊 · ${personaName}`}>
              <div className="nisoo-l2d-card">
                <div>
                  <strong>2.5D 动效状态</strong>
                  <span>
                    {pack?.puppet?.manifestUrl
                      ? pack.puppet.hasLayeredParts
                        ? `多层骨骼已就绪（${pack.puppet.partCount} 层）`
                        : '单图 2.5D 网格已就绪'
                      : '未配置'}
                  </span>
                </div>
              </div>
              <div className="nisoo-wardrobe-actions">
                <UiButton
                  variant="primary"
                  disabled={Boolean(busyMsg)}
                  onClick={() => {
                    window.dispatchEvent(new CustomEvent('nisoo:open-puppet-studio'));
                  }}
                >
                  打开动效工坊
                </UiButton>
                {pack?.puppet?.manifestUrl && pack.mode !== 'puppet' ? (
                  <UiButton
                    variant="secondary"
                    disabled={Boolean(busyMsg)}
                    onClick={() => void handleModeSwitch('puppet', false)}
                  >
                    启用 2.5D 动效
                  </UiButton>
                ) : null}
              </div>
            </UiSettingsSection>

            <UiSettingsSection
              title={`Live2D · ${personaName}`}
              description="需含 .model3.json、.moc3 与纹理，核心单独导入。"
            >
              <input
                ref={setFolderInputEl}
                type="file"
                multiple
                hidden
                onChange={(e) => {
                  void handleLive2DFiles(e.target.files);
                  e.target.value = '';
                }}
              />
              <input
                ref={coreInputRef}
                type="file"
                accept=".js"
                hidden
                onChange={(e) => {
                  void handleLive2DFiles(e.target.files);
                  e.target.value = '';
                }}
              />
              {pack?.live2d?.modelJsonUrl && pack.live2d.hasCubismCore && (
                <div className="studio-live-preview" aria-label="Live2D 预览">
                  <Suspense fallback={null}>
                    <Live2DStageCanvas
                      {...pack.live2d}
                      compact
                      paused={!open || activeTab !== 'engines'}
                      presenceState="idle"
                      speakingLevel={0}
                      isSpeaking={false}
                    />
                  </Suspense>
                </div>
              )}
              <div className="nisoo-l2d-card">
                <div>
                  <strong>模型</strong>
                  <span>{pack?.live2d?.modelJsonUrl ? `已就绪（共 ${pack.live2d.fileCount} 个资源）` : '未导入'}</span>
                </div>
                <div>
                  <strong>Cubism Core</strong>
                  <span>{pack?.live2d?.hasCubismCore ? '已就绪' : '未导入'}</span>
                </div>
              </div>
              {pendingLive2DConfirm ? (
                <UiAlert
                  tone="warning"
                  title={pendingLive2DConfirm.kind === 'core' ? '确认导入 Cubism Core' : '确认替换 Live2D 模型'}
                >
                  <p style={{ margin: '0 0 8px' }}>{pendingLive2DConfirm.message}</p>
                  <div style={{ display: 'flex', gap: 8 }}>
                    <UiButton
                      size="sm"
                      variant="primary"
                      disabled={Boolean(busyMsg)}
                      onClick={() =>
                        void commitLive2DUpload(
                          pendingLive2DConfirm.items,
                          pendingLive2DConfirm.kind === 'core',
                        )
                      }
                    >
                      {pendingLive2DConfirm.kind === 'core' ? '确认导入' : '确认替换'}
                    </UiButton>
                    <UiButton
                      size="sm"
                      variant="ghost"
                      disabled={Boolean(busyMsg)}
                      onClick={() => setPendingLive2DConfirm(null)}
                    >
                      取消
                    </UiButton>
                  </div>
                </UiAlert>
              ) : null}
              <div className="nisoo-wardrobe-actions">
                <UiButton
                  variant="primary"
                  disabled={Boolean(busyMsg)}
                  onClick={() => folderInputRef.current?.click()}
                >
                  <FolderOpen size={14} /> 选择 Live2D 文件夹
                </UiButton>
                {!pack?.live2d?.hasCubismCore ? (
                  <UiButton
                    variant="outline"
                    disabled={Boolean(busyMsg)}
                    onClick={() => coreInputRef.current?.click()}
                  >
                    <Upload size={14} /> 补充 Cubism Core
                  </UiButton>
                ) : null}
                {pack?.live2d?.modelJsonUrl && pack.live2d.hasCubismCore && pack.mode!=='live2d' ? (
                  <UiButton
                    variant="secondary"
                    disabled={Boolean(busyMsg)}
                    onClick={() => void handleModeSwitch('live2d', false)}
                  >
                    启用 Live2D
                  </UiButton>
                ) : null}
              </div>
              {pack?.live2d?.hasCubismCore ? (
                <details style={{ marginTop: 8 }}>
                  <summary style={{ cursor: 'pointer', fontSize: 12, opacity: 0.78 }}>高级：替换 Cubism Core</summary>
                  <div style={{ marginTop: 8 }}>
                    <UiButton
                      size="sm"
                      variant="outline"
                      disabled={Boolean(busyMsg)}
                      onClick={() => coreInputRef.current?.click()}
                    >
                      <Upload size={13} /> 替换 live2dcubismcore.min.js
                    </UiButton>
                  </div>
                </details>
              ) : null}
            </UiSettingsSection>

            <UiSettingsSection title="默认形象">
              <div className="nisoo-wardrobe-actions">
                <UiButton
                  variant={pack?.mode === 'builtin' ? 'secondary' : 'primary'}
                  disabled={Boolean(busyMsg)}
                  onClick={() => void handleModeSwitch('builtin', false)}
                >
                  <RotateCcw size={14} /> {pack?.mode === 'builtin' ? '使用中' : '切回默认'}
                </UiButton>
                <UiButton
                  variant="outline"
                  disabled={Boolean(busyMsg)}
                  onClick={() => void handleModeSwitch('builtin', true)}
                >
                  <RotateCcw size={14} /> 重置自定义形象
                </UiButton>
              </div>
            </UiSettingsSection>
          </>
        ) : null}

        {busyMsg ? <p className="nisoo-wardrobe-busy">{busyMsg}</p> : null}
      </div>
  );
}
