import type { SkinBackdropKind } from './components/stage/avatarPackApi';
import type { UiThemeId } from './theme';

export type SkinPreset = {
  id: string;
  name: string;
  subtitle: string;
  themeId: UiThemeId;
  accentColor: string;
  wallpaperOpacity: number;
  wallpaperBlur: number;
  swatchTop: string;
  swatchBottom: string;
  isDark: boolean;
};

export const SKIN_PRESETS: readonly SkinPreset[] = [
  {
    id: 'nisoo-pure',
    name: '极简纯白',
    subtitle: '高留白纯白画布',
    themeId: 'muse',
    accentColor: '#18181b',
    wallpaperOpacity: 0.22,
    wallpaperBlur: 8,
    swatchTop: '#ffffff',
    swatchBottom: '#e4e4e7',
    isDark: false,
  },
  {
    id: 'kinetic-nebula',
    name: '深空微光',
    subtitle: '深邃通透蓝黑玻璃',
    themeId: 'ohlao',
    accentColor: '#38bdf8',
    wallpaperOpacity: 0.34,
    wallpaperBlur: 6,
    swatchTop: '#081226',
    swatchBottom: '#1d4ed8',
    isDark: true,
  },
  {
    id: 'sakura-mist',
    name: '樱雾轻玻',
    subtitle: '暖杏纸感浅樱点缀',
    themeId: 'warm',
    accentColor: '#e11d48',
    wallpaperOpacity: 0.28,
    wallpaperBlur: 10,
    swatchTop: '#fdf2f4',
    swatchBottom: '#fbcfe8',
    isDark: false,
  },
  {
    id: 'obsidian-gold',
    name: '暗夜黑金',
    subtitle: '纯粹暗夜暖金微光',
    themeId: 'midnight',
    accentColor: '#f59e0b',
    wallpaperOpacity: 0.36,
    wallpaperBlur: 8,
    swatchTop: '#0b0b0f',
    swatchBottom: '#78350f',
    isDark: true,
  },
  {
    id: 'astryx-crystal',
    name: '明净冰蓝',
    subtitle: '清透日光克制钴蓝',
    themeId: 'standard',
    accentColor: '#2563eb',
    wallpaperOpacity: 0.24,
    wallpaperBlur: 6,
    swatchTop: '#f8fafc',
    swatchBottom: '#bfdbfe',
    isDark: false,
  },
  {
    id: 'emerald-pine',
    name: '森屿松烟',
    subtitle: '深邃墨绿沉静护眼',
    themeId: 'ohlao',
    accentColor: '#10b981',
    wallpaperOpacity: 0.34,
    wallpaperBlur: 6,
    swatchTop: '#061a17',
    swatchBottom: '#0f766e',
    isDark: true,
  },
  {
    id: 'warm-lamp-house',
    name: '暖灯小屋',
    subtitle: '招牌暖纸琥珀伴侣感',
    themeId: 'warm',
    accentColor: '#c86443',
    wallpaperOpacity: 0.26,
    wallpaperBlur: 8,
    swatchTop: '#fbf6ee',
    swatchBottom: '#e9c8a6',
    isDark: false,
  },
  {
    id: 'ceramic-slate',
    name: '瓷釉烟灰',
    subtitle: '低饱和冷炭精密质感',
    themeId: 'midnight',
    accentColor: '#94a3b8',
    wallpaperOpacity: 0.30,
    wallpaperBlur: 8,
    swatchTop: '#12151c',
    swatchBottom: '#334155',
    isDark: true,
  },
] as const;

export type ExportedSkinFile = {
  schema: 'nisoo-skin-v1';
  exportedAt: string;
  presetId?: string;
  themeId: UiThemeId;
  accentColor?: string;
  backdropKind?: SkinBackdropKind;
  wallpaperOpacity?: number;
  wallpaperBlur?: number;
  startupEnabled?: boolean;
  startupMuted?: boolean;
  startupMaxSec?: number;
};

export function buildExportSkinJSON(input: Omit<ExportedSkinFile, 'schema' | 'exportedAt'>): string {
  const payload: ExportedSkinFile = {
    schema: 'nisoo-skin-v1',
    exportedAt: new Date().toISOString(),
    ...input,
  };
  return JSON.stringify(payload, null, 2);
}

export function parseImportedSkinJSON(raw: string): ExportedSkinFile {
  const outer = JSON.parse(raw) as Record<string, unknown>;
  const inner =
    outer && typeof outer === 'object' && outer.nisooSkin && typeof outer.nisooSkin === 'object'
      ? (outer.nisooSkin as Record<string, unknown>)
      : outer;
  const schema = typeof inner?.schema === 'string' ? inner.schema : '';
  if (!inner || typeof inner !== 'object' || (schema !== 'nisoo-skin-v1' && schema !== 'nisoo-skin-v1')) {
    throw new Error('无效的皮肤文件格式（需要 Nisoo 皮肤包 JSON）');
  }
  const parsed = inner as Partial<ExportedSkinFile>;
  const allowedThemes: UiThemeId[] = ['muse', 'ohlao', 'midnight', 'standard', 'warm'];
  const themeId = allowedThemes.includes(parsed.themeId as UiThemeId)
    ? (parsed.themeId as UiThemeId)
    : 'muse';
  const allowedBackdrops: SkinBackdropKind[] = [
    '',
    'auto',
    'none',
    'fluid',
    'fluted-glass',
    'rays',
    'nebula',
    'particles',
    'grid',
  ];
  return {
    schema: 'nisoo-skin-v1',
    exportedAt: typeof parsed.exportedAt === 'string' ? parsed.exportedAt : new Date().toISOString(),
    presetId: typeof parsed.presetId === 'string' ? parsed.presetId : undefined,
    themeId,
    accentColor: typeof parsed.accentColor === 'string' ? parsed.accentColor : undefined,
    backdropKind: allowedBackdrops.includes(parsed.backdropKind as SkinBackdropKind)
      ? (parsed.backdropKind as SkinBackdropKind)
      : undefined,
    wallpaperOpacity:
      typeof parsed.wallpaperOpacity === 'number' && Number.isFinite(parsed.wallpaperOpacity)
        ? Math.max(0, Math.min(0.95, parsed.wallpaperOpacity))
        : 0.3,
    wallpaperBlur:
      typeof parsed.wallpaperBlur === 'number' && Number.isFinite(parsed.wallpaperBlur)
        ? Math.max(0, Math.min(28, Math.round(parsed.wallpaperBlur)))
        : 6,
    startupEnabled: typeof parsed.startupEnabled === 'boolean' ? parsed.startupEnabled : true,
    startupMuted: typeof parsed.startupMuted === 'boolean' ? parsed.startupMuted : true,
    startupMaxSec:
      typeof parsed.startupMaxSec === 'number' && Number.isFinite(parsed.startupMaxSec)
        ? Math.max(2, Math.min(12, Math.round(parsed.startupMaxSec)))
        : 5,
  };
}
