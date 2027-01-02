import type { ChatMessage } from './types';

export type ChatTurn = {
  /** 轮次序号（0 起），一轮 = 一条用户消息及其后的回复 */
  index: number;
  /** 该轮起始消息 id（用户消息） */
  messageId: string;
  /** 悬停摘要：用户原话的单行截断 */
  summary: string;
};

export const TURN_DOTS_MAX_VISIBLE = 24;

function summarizeTurnText(text: string): string {
  const singleLine = (text || '')
    .replace(/[#>*_`~[\]()]/g, ' ')
    .replace(/\s+/g, ' ')
    .trim();
  if (!singleLine) return '（图片 / 附件）';
  return singleLine.length > 36 ? `${singleLine.slice(0, 36)}…` : singleLine;
}

/** 从消息流切分轮次：每条用户消息开启一轮；首条用户消息之前的助手消息归入第 1 轮之前，不单独成点。 */
export function buildChatTurns(messages: ChatMessage[]): ChatTurn[] {
  const turns: ChatTurn[] = [];
  for (const msg of messages) {
    if (msg.role !== 'user') continue;
    turns.push({ index: turns.length, messageId: msg.id, summary: summarizeTurnText(msg.text) });
  }
  return turns;
}

/**
 * 长对话聚合：最多渲染 maxVisible 个点，以当前轮为中心开窗，
 * 窗口外用省略指示代替，避免一列点爆屏。返回 [start, end) 切片范围。
 */
export function turnDotsWindow(
  total: number,
  activeIndex: number,
  maxVisible: number = TURN_DOTS_MAX_VISIBLE,
): { start: number; end: number } {
  if (total <= maxVisible) return { start: 0, end: total };
  const half = Math.floor(maxVisible / 2);
  const start = Math.max(0, Math.min(activeIndex - half, total - maxVisible));
  return { start, end: start + maxVisible };
}
