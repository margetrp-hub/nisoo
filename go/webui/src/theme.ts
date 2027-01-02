import {
  ALL_PALETTES,
  DEFAULT_DESIGNS,
  ALL_FONTS,
  DEFAULT_FONTS,
  applyAppearanceToRoot,
  resolveThemePack,
  withThemeTransition,
  type AppearanceBundleOption,
  type UiThemeOptions,
} from '@ai-design-system/react';
import {
  applyDesktopShellPreferences,
  resolveDesktopHostBackground,
  type DesktopLayoutMode,
  type DesktopMotionMode,
} from '@ai-design-system/tokens/desktop-shell';
import { useEffect, useState } from 'react';
import { syncDesktopWindowAppearance } from './lib/desktopBridge';

export type UiThemeId = 'muse' | 'ohlao' | 'standard' | 'midnight' | 'warm';

export type UiTheme = {
  id: UiThemeId;
  label: string;
  description: string;
  colorScheme: 'light' | 'dark';
};

export type UiGlassVariant = 'clear' | 'regular' | 'tinted';

export interface UiAppearanceState {
  mode: 'light' | 'dark';
  design: string;
  palette: string;
  font: string;
  fontSize: number;
  density: UiDensityId;
  desktopLayout: DesktopLayoutMode;
  motionMode: DesktopMotionMode;
  pack?: string;
  material?: 'solid' | 'frosted' | 'glass' | 'liquid';
  glassVariant?: UiGlassVariant;
  transparency?: number;
  decoration?: string;
}

export type { DesktopLayoutMode, DesktopMotionMode };

export const UI_THEMES: readonly UiTheme[] = [
  {
    id: 'muse',
    label: '纯白极简',
    description: '高留白纯白伴侣工作台',
    colorScheme: 'light',
  },
  {
    id: 'ohlao',
    label: '深石板暗色',
    description: '沉稳高对比炭黑石板工作台',
    colorScheme: 'dark',
  },
  {
    id: 'midnight',
    label: '纯粹暗夜',
    description: '静谧高对比护眼暗色',
    colorScheme: 'dark',
  },
  {
    id: 'standard',
    label: '明净日常',
    description: '清晰克制的浅色控制台',
    colorScheme: 'light',
  },
  {
    id: 'warm',
    label: '暖纸浅色',
    description: '温和纸感日常浅色界面',
    colorScheme: 'light',
  },
] as const;

export function resolveDesignSystemTheme(
  id: UiThemeId,
  appearance?: UiAppearanceState,
): UiThemeOptions {
  if (appearance) {
    return {
      skin: appearance.mode === 'dark' ? 'console' : appearance.palette === 'vermilion' ? 'warm' : 'workspace',
      mode: appearance.mode,
      design: appearance.design as UiThemeOptions['design'],
      palette: appearance.palette as UiThemeOptions['palette'],
      density: appearance.density,
      font: appearance.font as UiThemeOptions['font'],
      material: appearance.material ?? (appearance.design === 'ios' ? 'liquid' : appearance.design === 'glass' ? 'glass' : 'solid'),
      glassVariant: normalizeGlassVariant(appearance.glassVariant),
      transparency: normalizeTransparency(appearance.transparency),
      decoration: appearance.decoration as UiThemeOptions['decoration'],
    };
  }
  switch (id) {
    case 'muse':
      return { skin: 'console', mode: 'dark', design: 'glass', palette: 'black-gold', material: 'glass', glassVariant: 'regular' };
    case 'midnight':
      return { skin: 'console', mode: 'dark', design: 'geist', palette: 'neutral-black', material: 'solid' };
    case 'standard':
      return { skin: 'workspace', mode: 'light', design: 'astryx', palette: 'cobalt', material: 'solid' };
    case 'warm':
      return { skin: 'warm', mode: 'light', design: 'atelier', palette: 'black-gold', material: 'solid' };
    case 'ohlao':
    default:
      return {
        skin: 'console',
        mode: 'dark',
        design: 'glass',
        palette: 'cobalt',
        material: 'glass',
        glassVariant: 'regular',
      };
  }
}

export type BubbleAccentId = 'sky' | 'blue' | 'violet' | 'pink' | 'peach' | 'mint' | 'sand' | 'ink';

export type BubbleAccentOption = {
  id: BubbleAccentId;
  label: string;
  swatch: string;
  lightBg: string;
  lightText: string;
  darkBg: string;
  darkText: string;
};

export const BUBBLE_ACCENTS: readonly BubbleAccentOption[] = [
  { id: 'sky', label: '冰蓝', swatch: '#b9d6ff', lightBg: '#d4e6ff', lightText: '#111827', darkBg: '#1d4ed8', darkText: '#ffffff' },
  { id: 'blue', label: '晴空', swatch: '#93c5fd', lightBg: '#bfdbfe', lightText: '#0f172a', darkBg: '#2563eb', darkText: '#ffffff' },
  { id: 'violet', label: '雾紫', swatch: '#d8b4fe', lightBg: '#ede9fe', lightText: '#1e1b4b', darkBg: '#6d28d9', darkText: '#ffffff' },
  { id: 'pink', label: '浅樱', swatch: '#f9a8d4', lightBg: '#fce7f3', lightText: '#500724', darkBg: '#be185d', darkText: '#ffffff' },
  { id: 'peach', label: '暖杏', swatch: '#fed7aa', lightBg: '#ffedd5', lightText: '#431407', darkBg: '#c2410c', darkText: '#ffffff' },
  { id: 'mint', label: '青柠', swatch: '#bbf7d0', lightBg: '#dcfce7', lightText: '#052e16', darkBg: '#15803d', darkText: '#ffffff' },
  { id: 'sand', label: '米陶', swatch: '#e7dfd5', lightBg: '#f1ebe4', lightText: '#292524', darkBg: '#57534e', darkText: '#fafaf9' },
  { id: 'ink', label: '极简黑', swatch: '#18181b', lightBg: '#18181b', lightText: '#ffffff', darkBg: '#38bdf8', darkText: '#081218' },
] as const;

export type UiFontId =
  | 'system'
  | 'geist'
  | 'manrope'
  | 'noto-sans'
  | 'noto-serif'
  | 'wenkai'
  | 'space-grotesk'
  | 'plex-mono'
  | 'editorial'
  | 'mono';
export type UiDensityId = 'comfortable' | 'compact';

export const UI_FONTS: ReadonlyArray<{ id: UiFontId; label: string; sample: string }> = [
  { id: 'system', label: '系统原生', sample: 'Aa' },
  { id: 'geist', label: '极简现代', sample: 'Gg' },
  { id: 'noto-serif', label: '雅致衬线', sample: '文' },
  { id: 'plex-mono', label: '极客等宽', sample: '01' },
];

export const UI_DENSITIES: ReadonlyArray<{ id: UiDensityId; label: string }> = [
  { id: 'comfortable', label: '舒适' },
  { id: 'compact', label: '紧凑' },
];

const APPEARANCE_STORAGE_KEY = 'nisoo:appearance:v1';
const APPEARANCE_DECK_UPGRADE_KEY = 'nisoo:appearance-deck-upgrade:v2';
const STORAGE_KEY = 'nisoo:ui-theme:v3';
const BUBBLE_STORAGE_KEY = 'nisoo:bubble-accent:v1';
const FONT_STORAGE_KEY = 'nisoo:ui-font:v1';
const DENSITY_STORAGE_KEY = 'nisoo:ui-density:v1';
const APPEARANCE_EVENT = 'nisoo:appearance-changed';
const THEME_EVENT = 'nisoo:theme-changed';
const BUBBLE_EVENT = 'nisoo:bubble-changed';
const FONT_EVENT = 'nisoo:font-changed';
const DENSITY_EVENT = 'nisoo:density-changed';
const DEFAULT_THEME: UiThemeId = 'muse';
const DEFAULT_BUBBLE: BubbleAccentId = 'sky';
const DEFAULT_FONT: UiFontId = 'system';
const DEFAULT_DENSITY: UiDensityId = 'comfortable';
const DEFAULT_FONT_SIZE = 16;
const DEFAULT_GLASS_VARIANT: UiGlassVariant = 'clear';
const DEFAULT_TRANSPARENCY = 86;

const VALID_DESIGN_SET = new Set<string>(DEFAULT_DESIGNS.map((d) => d.value));
const VALID_PALETTE_SET = new Set<string>(ALL_PALETTES.map((p) => p.value));
const VALID_FONT_SET = new Set<string>(ALL_FONTS.map((f) => f.value));

const DEFAULT_APPEARANCE: UiAppearanceState = {
  mode: 'dark',
  pack: 'frost-gold',
  design: 'glass',
  palette: 'black-gold',
  font: 'geist',
  fontSize: DEFAULT_FONT_SIZE,
  density: 'comfortable',
  desktopLayout: 'islands',
  motionMode: 'system',
  material: 'glass',
  glassVariant: 'regular',
  transparency: DEFAULT_TRANSPARENCY,
  decoration: 'none',
};

function normalizeDesktopLayout(raw: unknown): DesktopLayoutMode {
  if (raw === 'classic' || raw === 'inverted' || raw === 'islands') return raw;
  return 'islands';
}

function normalizeMotionMode(raw: unknown): DesktopMotionMode {
  if (raw === 'full' || raw === 'reduced' || raw === 'system') return raw;
  return 'system';
}

function normalizeThemeId(raw: string | null | undefined): UiThemeId {
  if (raw === 'muse' || raw === 'ohlao' || raw === 'midnight' || raw === 'warm' || raw === 'standard') {
    return raw;
  }
  return DEFAULT_THEME;
}

function normalizeBubbleAccentId(raw: string | null | undefined): BubbleAccentId {
  if (BUBBLE_ACCENTS.some((item) => item.id === raw)) {
    return raw as BubbleAccentId;
  }
  return DEFAULT_BUBBLE;
}

function normalizeFontId(raw: string | null | undefined): UiFontId {
  if (raw === 'editorial') return 'noto-serif';
  if (raw === 'mono') return 'plex-mono';
  if (raw && VALID_FONT_SET.has(raw)) return raw as UiFontId;
  return DEFAULT_FONT;
}

function normalizeDensityId(raw: string | null | undefined): UiDensityId {
  if (raw === 'comfortable' || raw === 'compact') {
    return raw;
  }
  return DEFAULT_DENSITY;
}

function normalizeDesign(raw: string | null | undefined): string {
  return raw && VALID_DESIGN_SET.has(raw) ? raw : DEFAULT_APPEARANCE.design;
}

function normalizePalette(raw: string | null | undefined): string {
  return raw && VALID_PALETTE_SET.has(raw) ? raw : DEFAULT_APPEARANCE.palette;
}

function normalizeFontSize(raw: unknown): number {
  const num = Number(raw);
  if (!Number.isFinite(num)) return DEFAULT_FONT_SIZE;
  return Math.max(14, Math.min(18, Math.round(num)));
}

function normalizeGlassVariant(raw: unknown): UiGlassVariant {
  if (raw === 'clear' || raw === 'regular' || raw === 'tinted') {
    return raw;
  }
  return DEFAULT_GLASS_VARIANT;
}

function normalizeTransparency(raw: unknown): number {
  if (raw === null || raw === undefined || raw === '') return DEFAULT_TRANSPARENCY;
  const num = Number(raw);
  if (!Number.isFinite(num)) return DEFAULT_TRANSPARENCY;
  return Math.max(0, Math.min(100, Math.round(num)));
}

function normalizePackId(raw: unknown): string | undefined {
  if (typeof raw !== 'string') return undefined;
  const trimmed = raw.trim();
  if (!trimmed) return undefined;
  return resolveThemePack(trimmed)?.id ?? trimmed;
}

function deriveLegacyThemeId(state: UiAppearanceState): UiThemeId {
  if (state.mode === 'dark') {
    if (
      state.design === 'glass' ||
      state.design === 'ios' ||
      state.design === 'obsidian' ||
      state.palette === 'cobalt' ||
      state.palette === 'black-gold' ||
      state.palette === 'obsidian'
    ) {
      return 'ohlao';
    }
    return 'midnight';
  }
  if (state.palette === 'vermilion' || state.palette === 'warm' || state.design === 'astryx') {
    return 'warm';
  }
  if (
    state.palette === 'cobalt' ||
    state.palette === 'glacier' ||
    state.palette === 'ios' ||
    state.palette === 'google' ||
    state.palette === 'liquid-glass'
  ) {
    return 'standard';
  }
  return 'muse';
}

function appearanceFromLegacyTheme(id: UiThemeId, base?: Partial<UiAppearanceState>): UiAppearanceState {
  const ds = resolveDesignSystemTheme(id);
  return {
    mode: ds.mode === 'dark' ? 'dark' : 'light',
    design: normalizeDesign(ds.design),
    palette: normalizePalette(ds.palette),
    font: normalizeFontId(base?.font ?? getSavedUiFontRaw()),
    fontSize: normalizeFontSize(base?.fontSize ?? DEFAULT_FONT_SIZE),
    density: normalizeDensityId(base?.density ?? getSavedUiDensityRaw()),
    desktopLayout: normalizeDesktopLayout(base?.desktopLayout),
    motionMode: normalizeMotionMode(base?.motionMode),
    material: ds.material ?? 'solid',
    glassVariant: normalizeGlassVariant(base?.glassVariant ?? ds.glassVariant),
    transparency: normalizeTransparency(base?.transparency ?? ds.transparency),
    decoration: base?.decoration ?? 'none',
    pack: undefined,
  };
}

function getSavedUiFontRaw(): UiFontId {
  try {
    if (typeof window !== 'undefined') {
      return normalizeFontId(window.localStorage.getItem(FONT_STORAGE_KEY));
    }
  } catch {
    // Ignore storage errors.
  }
  return DEFAULT_FONT;
}

function getSavedUiDensityRaw(): UiDensityId {
  try {
    if (typeof window !== 'undefined') {
      return normalizeDensityId(window.localStorage.getItem(DENSITY_STORAGE_KEY));
    }
  } catch {
    // Ignore storage errors.
  }
  return DEFAULT_DENSITY;
}

export function getSavedAppearance(): UiAppearanceState {
  try {
    if (typeof window !== 'undefined') {
      const raw = window.localStorage.getItem(APPEARANCE_STORAGE_KEY);
      if (raw) {
        const parsed = JSON.parse(raw) as Partial<UiAppearanceState>;
        const resolved: UiAppearanceState = {
          mode: parsed.mode === 'dark' ? 'dark' : 'light',
          design: normalizeDesign(parsed.design),
          palette: normalizePalette(parsed.palette),
          font: normalizeFontId(parsed.font),
          fontSize: normalizeFontSize(parsed.fontSize),
          density: normalizeDensityId(parsed.density),
          desktopLayout: normalizeDesktopLayout(parsed.desktopLayout),
          motionMode: normalizeMotionMode(parsed.motionMode),
          pack: normalizePackId(parsed.pack),
          material: parsed.material,
          glassVariant: normalizeGlassVariant(parsed.glassVariant),
          transparency: normalizeTransparency(parsed.transparency),
          decoration: typeof parsed.decoration === 'string' && parsed.decoration ? parsed.decoration : 'none',
        };
        if (
          !window.localStorage.getItem(APPEARANCE_DECK_UPGRADE_KEY) &&
          resolved.mode === 'light' &&
          ((resolved.design === 'geist' && resolved.palette === 'neutral-black') ||
            (resolved.design === 'astryx' && resolved.palette === 'vermilion'))
        ) {
          window.localStorage.setItem(APPEARANCE_DECK_UPGRADE_KEY, '1');
          return {
            ...resolved,
            mode: 'dark',
            pack: 'frost-gold',
            design: 'glass',
            palette: 'black-gold',
            material: 'glass',
            glassVariant: 'regular',
          };
        }
        return resolved;
      }
      const legacy = normalizeThemeId(window.localStorage.getItem(STORAGE_KEY));
      return appearanceFromLegacyTheme(legacy);
    }
  } catch {
    // Ignore storage errors.
  }
  return { ...DEFAULT_APPEARANCE };
}

export function applyAppearanceState(
  patch: Partial<UiAppearanceState>,
  skipTransition = false,
): UiAppearanceState {
  const prev = getSavedAppearance();
  const next: UiAppearanceState = {
    ...prev,
    ...patch,
    mode: patch.mode !== undefined ? (patch.mode === 'dark' ? 'dark' : 'light') : prev.mode,
    design: patch.design !== undefined ? normalizeDesign(patch.design) : prev.design,
    palette: patch.palette !== undefined ? normalizePalette(patch.palette) : prev.palette,
    font: patch.font !== undefined ? normalizeFontId(patch.font) : prev.font,
    fontSize: patch.fontSize !== undefined ? normalizeFontSize(patch.fontSize) : prev.fontSize,
    density: patch.density !== undefined ? normalizeDensityId(patch.density) : prev.density,
    desktopLayout:
      patch.desktopLayout !== undefined
        ? normalizeDesktopLayout(patch.desktopLayout)
        : normalizeDesktopLayout(prev.desktopLayout),
    motionMode:
      patch.motionMode !== undefined
        ? normalizeMotionMode(patch.motionMode)
        : normalizeMotionMode(prev.motionMode),
    pack: 'pack' in patch ? normalizePackId(patch.pack) : normalizePackId(prev.pack),
    glassVariant:
      patch.glassVariant !== undefined
        ? normalizeGlassVariant(patch.glassVariant)
        : normalizeGlassVariant(prev.glassVariant),
    transparency:
      patch.transparency !== undefined
        ? normalizeTransparency(patch.transparency)
        : normalizeTransparency(prev.transparency),
  };
  const derivedTheme = deriveLegacyThemeId(next);
  const desktopSurface = derivedTheme === 'warm' ? 'warm-paper' : 'cool-neutral';
  const hostBg = resolveDesktopHostBackground(next.mode, desktopSurface);
  const applyDom = () => {
    if (typeof document !== 'undefined') {
      const root = document.documentElement;
      root.classList.add('ui-theme');
      root.dataset.nisooTheme = derivedTheme;
      applyAppearanceToRoot(
        {
          mode: next.mode,
          design: next.design,
          palette: next.palette,
          density: next.density,
          font: next.font,
          fontSize: next.fontSize,
          material: next.material ?? (next.design === 'ios' ? 'liquid' : next.design === 'glass' ? 'glass' : 'solid'),
          glassVariant: next.glassVariant,
          transparency: next.transparency,
          decoration: next.decoration,
          pack: next.pack ?? null,
        },
        root,
        { themeColor: hostBg.hex },
      );
      applyDesktopShellPreferences({
        root,
        layout: next.desktopLayout,
        motion: next.motionMode,
        surface: desktopSurface,
      });
    }
    void syncDesktopWindowAppearance(hostBg.isDark, hostBg.r, hostBg.g, hostBg.b);
    applyBubbleAccent(getSavedBubbleAccent(), derivedTheme);
  };
  if (skipTransition || typeof document === 'undefined') {
    applyDom();
  } else {
    withThemeTransition(applyDom);
  }
  try {
    if (typeof window !== 'undefined') {
      window.localStorage.setItem(APPEARANCE_STORAGE_KEY, JSON.stringify(next));
      window.localStorage.setItem(STORAGE_KEY, derivedTheme);
      window.localStorage.setItem(FONT_STORAGE_KEY, next.font);
      window.localStorage.setItem(DENSITY_STORAGE_KEY, next.density);
      window.dispatchEvent(new CustomEvent(APPEARANCE_EVENT, { detail: next }));
      window.dispatchEvent(new CustomEvent(THEME_EVENT, { detail: derivedTheme }));
      window.dispatchEvent(new CustomEvent(FONT_EVENT, { detail: next.font }));
      window.dispatchEvent(new CustomEvent(DENSITY_EVENT, { detail: next.density }));
    }
  } catch {
    // Ignore storage errors.
  }
  return next;
}

export function getSavedUiFont(): UiFontId {
  return normalizeFontId(getSavedAppearance().font);
}

export function applyUiFont(fontId: UiFontId): UiFontId {
  const next = applyAppearanceState({ font: normalizeFontId(fontId) }, true);
  return normalizeFontId(next.font);
}

export function getSavedUiDensity(): UiDensityId {
  return getSavedAppearance().density;
}

export function applyUiDensity(densityId: UiDensityId): UiDensityId {
  const next = applyAppearanceState({ density: normalizeDensityId(densityId) }, true);
  return next.density;
}

export function getSavedBubbleAccent(): BubbleAccentId {
  try {
    if (typeof window !== 'undefined') {
      return normalizeBubbleAccentId(window.localStorage.getItem(BUBBLE_STORAGE_KEY));
    }
  } catch {
    // Ignore storage errors.
  }
  return DEFAULT_BUBBLE;
}

export function applyBubbleAccent(accentId: BubbleAccentId, themeId?: UiThemeId): BubbleAccentId {
  const next = normalizeBubbleAccentId(accentId);
  const currentTheme = themeId || getSavedUiTheme();
  const themeMeta = UI_THEMES.find((t) => t.id === currentTheme) || UI_THEMES[0];
  const opt = BUBBLE_ACCENTS.find((b) => b.id === next) || BUBBLE_ACCENTS[0];
  if (typeof document !== 'undefined') {
    const isDark = themeMeta.colorScheme === 'dark';
    document.documentElement.style.setProperty('--nisoo-bubble-user', isDark ? opt.darkBg : opt.lightBg);
    document.documentElement.style.setProperty('--nisoo-bubble-user-text', isDark ? opt.darkText : opt.lightText);
  }
  try {
    if (typeof window !== 'undefined') {
      window.localStorage.setItem(BUBBLE_STORAGE_KEY, next);
      window.dispatchEvent(new CustomEvent(BUBBLE_EVENT, { detail: next }));
    }
  } catch {
    // Ignore storage errors.
  }
  return next;
}

export function getSavedUiTheme(): UiThemeId {
  try {
    if (typeof window !== 'undefined') {
      return normalizeThemeId(window.localStorage.getItem(STORAGE_KEY));
    }
  } catch {
    // Ignore storage read errors.
  }
  return DEFAULT_THEME;
}

export function applyUiTheme(themeId: UiThemeId, skipTransition = false): UiThemeId {
  const next = normalizeThemeId(themeId);
  const current = getSavedAppearance();
  const nextState = appearanceFromLegacyTheme(next, {
    font: current.font,
    fontSize: current.fontSize,
    density: current.density,
  });
  applyAppearanceState(nextState, skipTransition);
  return next;
}

export function applyAppearanceBundle(bundle: AppearanceBundleOption): UiAppearanceState {
  const saved = getSavedAppearance();
  const resolved = resolveThemePack(bundle.packId ?? bundle.id);
  const bundleTransparency = bundle.transparency ?? resolved?.transparency;
  return applyAppearanceState({
    mode: bundle.mode,
    design: bundle.design,
    palette: bundle.palette,
    material: bundle.material,
    glassVariant: normalizeGlassVariant(bundle.glassVariant ?? resolved?.glassVariant ?? saved.glassVariant),
    transparency:
      bundleTransparency !== undefined
        ? normalizeTransparency(bundleTransparency)
        : normalizeTransparency(saved.transparency),
    decoration: bundle.decoration ?? 'none',
    font: bundle.font ?? saved.font,
    pack: resolved?.id ?? bundle.packId ?? bundle.id,
  });
}

export function resetUiAppearance(): UiAppearanceState {
  return applyAppearanceState({
    ...DEFAULT_APPEARANCE,
    pack: undefined,
    glassVariant: DEFAULT_GLASS_VARIANT,
    transparency: DEFAULT_TRANSPARENCY,
  });
}

export function initializeUiTheme(): UiThemeId {
  const saved = getSavedAppearance();
  applyAppearanceState(saved, true);
  return deriveLegacyThemeId(saved);
}

export function useUiTheme() {
  const [appearance, setAppearance] = useState<UiAppearanceState>(() => getSavedAppearance());
  const [bubbleAccentId, setBubbleAccentId] = useState<BubbleAccentId>(() => getSavedBubbleAccent());

  useEffect(() => {
    const syncAppearance = (event: Event) => {
      const detail = (event as CustomEvent<UiAppearanceState>).detail;
      setAppearance(detail ?? getSavedAppearance());
    };
    const syncStorage = () => {
      setAppearance(getSavedAppearance());
      setBubbleAccentId(getSavedBubbleAccent());
    };
    const syncBubble = (event: Event) => {
      const detail = (event as CustomEvent<BubbleAccentId>).detail;
      setBubbleAccentId(normalizeBubbleAccentId(detail || getSavedBubbleAccent()));
    };
    window.addEventListener(APPEARANCE_EVENT, syncAppearance);
    window.addEventListener(THEME_EVENT, syncStorage);
    window.addEventListener('storage', syncStorage);
    window.addEventListener(BUBBLE_EVENT, syncBubble);
    return () => {
      window.removeEventListener(APPEARANCE_EVENT, syncAppearance);
      window.removeEventListener(THEME_EVENT, syncStorage);
      window.removeEventListener('storage', syncStorage);
      window.removeEventListener(BUBBLE_EVENT, syncBubble);
    };
  }, []);

  const activeThemeId = deriveLegacyThemeId(appearance);
  const activeTheme = UI_THEMES.find((t) => t.id === activeThemeId) || UI_THEMES[0];
  const isDark = appearance.mode === 'dark';
  const fontId = normalizeFontId(appearance.font);
  const densityId = appearance.density;
  const designSystemTheme = resolveDesignSystemTheme(activeThemeId, appearance);

  return {
    appearance,
    designSystemTheme,
    activeThemeId,
    activeTheme,
    isDark,
    mode: appearance.mode,
    design: appearance.design,
    palette: appearance.palette,
    pack: appearance.pack,
    glassVariant: normalizeGlassVariant(appearance.glassVariant),
    transparency: normalizeTransparency(appearance.transparency),
    fontSize: appearance.fontSize,
    themes: UI_THEMES,
    setTheme: (id: UiThemeId) => applyUiTheme(id),
    setMode: (mode: 'light' | 'dark') => applyAppearanceState({ mode, pack: undefined }),
    setDesign: (design: string) => applyAppearanceState({ design, pack: undefined }),
    setPalette: (palette: string) => applyAppearanceState({ palette, pack: undefined }),
    setGlassVariant: (glassVariant: UiGlassVariant) =>
      applyAppearanceState({ glassVariant: normalizeGlassVariant(glassVariant) }, true),
    setTransparency: (transparency: number) =>
      applyAppearanceState({ transparency: normalizeTransparency(transparency) }, true),
    setFontSize: (fontSize: number) => applyAppearanceState({ fontSize }, true),
    setDecoration: (decoration: string) => applyAppearanceState({ decoration }, true),
    applyBundle: (bundle: AppearanceBundleOption) => applyAppearanceBundle(bundle),
    resetAppearance: () => resetUiAppearance(),
    toggleColorScheme: () => applyAppearanceState({ mode: isDark ? 'light' : 'dark', pack: undefined }),
    bubbleAccentId,
    bubbleAccents: BUBBLE_ACCENTS,
    setBubbleAccent: (id: BubbleAccentId) => applyBubbleAccent(id, activeThemeId),
    fontId,
    fonts: UI_FONTS,
    setFont: (id: string) => applyAppearanceState({ font: normalizeFontId(id) }, true),
    densityId,
    densities: UI_DENSITIES,
    setDensity: (id: UiDensityId) => applyAppearanceState({ density: normalizeDensityId(id) }, true),
    desktopLayout: normalizeDesktopLayout(appearance.desktopLayout),
    setDesktopLayout: (layout: DesktopLayoutMode) =>
      applyAppearanceState({ desktopLayout: normalizeDesktopLayout(layout) }, true),
    motionMode: normalizeMotionMode(appearance.motionMode),
    setMotionMode: (motionMode: DesktopMotionMode) =>
      applyAppearanceState({ motionMode: normalizeMotionMode(motionMode) }, true),
  };
}
