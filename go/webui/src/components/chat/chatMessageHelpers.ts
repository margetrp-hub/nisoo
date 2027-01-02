import type { ChatMessage } from './types';

export const DEFAULT_HERO_POSTER_URL = '/avatars/default-poster.jpg';

const BUBBLE_TIME_FMT = new Intl.DateTimeFormat('zh-CN', {
  hour: 'numeric',
  minute: '2-digit',
  hour12: false,
});

export type ChatCheckpointInfo = {
  id: string;
  messageId: string;
  workspaceRoot?: string;
  gitHead?: string;
  fileCount: number;
};

export function stripMoodTag(text: string): string {
  return text
    .replace(/\s*(?:\[(?:thought|inner|心声)\s*[:：]\s*[^\]]+?\]|【(?:心声|内心独白|悄悄想)\s*[:：]\s*[^】]+?】)\s*/gi, ' ')
    .replace(/\s*\[mood:(happy|shy|pout|surprised|sleepy|calm)\]\s*/gi, ' ')
    // Also strip incomplete/unclosed control tags while SSE streaming is still receiving tokens.
    .replace(/\s*(?:\[(?:thought|inner|心声|mood)\s*[:：]?[^\]]*|【(?:心声|内心独白|悄悄想)\s*[:：]?[^】]*)$/gi, '')
    .trim();
}

export function getTimeGreeting(personaName?: string): string {
  const hour = new Date().getHours();
  const name = personaName || '伙伴';
  if (hour < 6) return `夜深了，${name}在线`;
  if (hour < 11) return `早安，${name}已上线`;
  if (hour < 14) return `午安，${name}在手边`;
  if (hour < 19) return `下午好，${name}在手边`;
  return `晚上好，${name}在听`;
}

export function formatBubbleTime(ts: number): string {
  if (!ts) return '';
  const dt = new Date(ts);
  if (Number.isNaN(dt.getTime())) return '';
  return BUBBLE_TIME_FMT.format(dt);
}

export function shouldShowTimestamp(messages: ChatMessage[], idx: number): boolean {
  const cur = messages[idx];
  if (!cur?.createdAt) return false;
  if (idx === 0) return true;
  const prev = messages[idx - 1];
  if (!prev?.createdAt) return true;
  return cur.createdAt - prev.createdAt >= 5 * 60 * 1000;
}
