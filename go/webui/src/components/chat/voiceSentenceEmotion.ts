export const EXPRESSION_EMOTIONS = [
  'neutral',
  'happy',
  'laugh',
  'shy',
  'surprised',
  'sad',
  'angry',
  'thinking',
  'troubled',
  'sleepy',
] as const;

export type ExpressionEmotion = (typeof EXPRESSION_EMOTIONS)[number];

export const EXPRESSION_EMOTION_LABELS: Record<ExpressionEmotion, string> = {
  neutral: '平静',
  happy: '开心',
  laugh: '大笑',
  shy: '害羞',
  surprised: '惊讶',
  sad: '难过',
  angry: '气鼓鼓',
  thinking: '思考',
  troubled: '困扰',
  sleepy: '犯困',
};

export type DayCycle = 'day' | 'evening' | 'night';

const EMOTION_SET = new Set<string>(EXPRESSION_EMOTIONS);

const MOOD_TAG_MAP: Record<string, ExpressionEmotion> = {
  calm: 'neutral',
  neutral: 'neutral',
  happy: 'happy',
  laugh: 'laugh',
  shy: 'shy',
  pout: 'angry',
  angry: 'angry',
  surprised: 'surprised',
  sad: 'sad',
  thinking: 'thinking',
  focused: 'thinking',
  troubled: 'troubled',
  sleepy: 'sleepy',
};

export function normalizeExpressionEmotion(raw?: string | null): ExpressionEmotion | null {
  const key = (raw || '').trim().toLowerCase();
  if (!key) return null;
  if (EMOTION_SET.has(key)) return key as ExpressionEmotion;
  return MOOD_TAG_MAP[key] || null;
}

/**
 * Infers one of the 10 companion facial expressions for a spoken sentence.
 * Prefers explicit [mood:...] / [emotion:...] tags, then lightweight lexical cues.
 */
export function inferSentenceEmotion(text: string, fallback?: string): ExpressionEmotion {
  const trimmed = (text || '').trim();
  const tagMatch = trimmed.match(/\[(?:mood|emotion)\s*:\s*([a-z_]+)\]/i);
  if (tagMatch?.[1]) {
    const mapped = normalizeExpressionEmotion(tagMatch[1]);
    if (mapped) return mapped;
  }
  if (/哈哈|嘻嘻|笑死|噗嗤|咯咯|乐坏|太好笑|😄|😂|🤣/.test(trimmed)) return 'laugh';
  if (/害羞|脸红|不好意思|羞死|讨厌啦|夸得我|😳|🙈/.test(trimmed)) return 'shy';
  if (/哇塞|居然|震惊|天哪|真的假的|意外|\?!|！？|😮|😲/.test(trimmed)) return 'surprised';
  if (/气死|哼哼|可恶|不理你|讨厌|气鼓鼓|😠|💢/.test(trimmed)) return 'angry';
  if (/难过|委屈|心疼|遗憾|眼泪|哭|唉|😢|🥺/.test(trimmed)) return 'sad';
  if (/犯困|好困|晚安|打哈欠|睡啦|早点睡|熬夜|😴|🥱/.test(trimmed)) return 'sleepy';
  if (/担心|焦虑|麻烦|糟糕|失败|报错|卡住|有点难办|😟/.test(trimmed)) return 'troubled';
  if (/想想|分析|排查|核对|计划|架构|推理|思路|先看|研究|🤔/.test(trimmed)) return 'thinking';
  if (/开心|太棒|真好|喜欢|欢迎|加油|顺利|搞定|耶|😊|✨/.test(trimmed)) return 'happy';

  return normalizeExpressionEmotion(fallback) || 'neutral';
}

export function resolveDayCycle(timeOfDay?: string | null, hourOverride?: number): DayCycle {
  const raw = (timeOfDay || '').trim().toLowerCase();
  if (raw) {
    if (/傍晚|黄昏|日落|夕阳|evening|dusk|sunset/.test(raw)) return 'evening';
    if (/夜|晚|凌晨|深夜|午夜|night|midnight|late/.test(raw)) return 'night';
    if (/早|晨|上午|中午|午|下午|白|day|morning|noon|afternoon/.test(raw)) return 'day';
  }
  const hour = typeof hourOverride === 'number' ? hourOverride : new Date().getHours();
  if (hour >= 16 && hour < 20) return 'evening';
  if (hour >= 20 || hour < 6) return 'night';
  return 'day';
}
