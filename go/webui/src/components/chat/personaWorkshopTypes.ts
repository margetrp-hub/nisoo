import type { Persona } from '../../lib/api';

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

export type WorkshopBlueprintGetResponse = {
  ok?: boolean;
  personaId?: string;
  inferred?: boolean;
  blueprint?: PersonaWorkshopBlueprint;
  compiled?: WorkshopCompiledPersona;
  conflicts?: WorkshopConflict[];
};

export type VoiceTTSPreviewResponse = {
  ok?: boolean;
  audioUrl?: string;
  fallback?: string;
  voicePresetId?: string;
  voice?: string;
  styleHint?: string;
};

export type PersonaWorkshopPanelProps = {
  active: boolean;
  editPersonaId?: string;
  importedBlueprint?: PersonaWorkshopBlueprint | null;
  onClearEditMode?: () => void;
  onActivated: (payload: PersonaWorkshopActivatedPayload) => Promise<void> | void;
  onCloseModal: () => void;
  onSwitchToSimpleForm: () => void;
};

export const WORKSHOP_TAG_QUICK_FILTERS: Array<{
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

export function readExtraString(item: WorkshopDimensionItem | undefined, key: string): string {
  if (!item?.extra) return '';
  const val = item.extra[key];
  return typeof val === 'string' ? val.trim() : '';
}

export function readExtraNumber(item: WorkshopDimensionItem | undefined, key: string): number | null {
  if (!item?.extra) return null;
  const val = item.extra[key];
  return typeof val === 'number' && Number.isFinite(val) ? val : null;
}

export function readExtraStringArray(item: WorkshopDimensionItem | undefined, key: string): string[] {
  if (!item?.extra) return [];
  const val = item.extra[key];
  if (!Array.isArray(val)) return [];
  return val.filter((entry): entry is string => typeof entry === 'string' && entry.trim().length > 0);
}

export function parseCatchphraseText(raw: string): string[] {
  return raw
    .split(/[\n,，、;；]+/)
    .map((s) => s.trim())
    .filter(Boolean)
    .slice(0, 8);
}

export function buildInitialBlueprint(catalog: WorkshopCatalogResponse): PersonaWorkshopBlueprint {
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

export function normalizeBlueprintPayload(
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

export function resolveAvatarColor(seed: string): string {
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
