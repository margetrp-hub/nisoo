import { DEFAULT_BUNDLES } from '@ai-design-system/react';
import { memo, useEffect, useRef } from 'react';
import type { Persona } from '../../lib/api';
import { useStageVisibilityPaused } from '../stage/ChibiStateStageMedia';
import type { ChatMessage, MuseWorkspaceTab } from './types';

export function buildPersonaQuickPrompts(_personaName?: string): string[] {
  return [
    '记住我喜欢简短直接，重要决定先问我',
    '把这周零散想法理成一页行动清单',
    '巡检当前待办，涉及改动先停在审批看板',
  ];
}

export type WorkspaceTab = MuseWorkspaceTab;

export type ChatCommandEntry = {
  id: string;
  group: string;
  label: string;
  keywords: string;
  shortcut?: string[];
};

export function stripMoodTag(text: string): string {
  return text.replace(/\s*\[mood:(happy|shy|pout|surprised|sleepy|calm)\]\s*/gi, ' ').trim();
}

export function updateTailMessage(
  prev: ChatMessage[],
  id: string,
  updater: (msg: ChatMessage) => ChatMessage,
): ChatMessage[] {
  if (prev.length > 0 && prev[prev.length - 1].id === id) {
    const next = prev.slice();
    next[next.length - 1] = updater(next[next.length - 1]);
    return next;
  }
  return prev.map((m) => (m.id === id ? updater(m) : m));
}

export function copyTextFallback(text: string): boolean {
  try {
    const area = document.createElement('textarea');
    area.value = text;
    area.setAttribute('readonly', 'true');
    area.style.position = 'fixed';
    area.style.opacity = '0';
    document.body.appendChild(area);
    area.select();
    const ok = document.execCommand('copy');
    area.remove();
    return ok;
  } catch {
    return false;
  }
}

export const PausedLoopVideo = memo(function PausedLoopVideo({
  src,
  disabled = false,
  className,
}: {
  src: string;
  disabled?: boolean;
  className?: string;
}) {
  const videoRef = useRef<HTMLVideoElement | null>(null);
  const paused = useStageVisibilityPaused(videoRef, disabled);
  useEffect(() => {
    const el = videoRef.current;
    if (!el) return;
    if (paused) el.pause();
    else void el.play().catch(() => {});
  }, [paused, src]);
  return (
    <video
      ref={videoRef}
      src={src}
      className={className}
      autoPlay={!paused}
      loop
      muted
      playsInline
    />
  );
});

export function buildWorkspaceCommandEntries(opts: {
  autoTts: boolean;
  callMode: boolean;
  desktopMode: boolean;
  isDark: boolean;
  personaId: string;
  personas: readonly Persona[];
  sidebarOpen: boolean;
}): ChatCommandEntry[] {
  const { autoTts, callMode, desktopMode, isDark, personaId, personas, sidebarOpen } = opts;
  const list: ChatCommandEntry[] = [
    { id: 'new-session', group: '常用操作', label: '开启新对话', keywords: 'new chat session conversation 新建 对话 聊天 开新窗口', shortcut: ['Alt', 'N'] },
    { id: 'search-chat', group: '常用操作', label: '搜索当前对话消息', keywords: 'search find filter message 搜索 查找 筛选 消息', shortcut: ['/'] },
    { id: 'undo-last', group: '常用操作', label: '撤销上次操作', keywords: 'undo rollback revert 撤销 撤回 恢复', shortcut: ['Ctrl', 'Z'] },
    { id: 'retry-last', group: '常用操作', label: '重新生成上一条回复', keywords: 'retry regenerate redo 重说 重试 重新生成' },
    { id: 'export-md', group: '常用操作', label: '导出当前对话为 Markdown', keywords: 'export markdown md backup 导出 备份 记录' },
    { id: 'tab-chat', group: '工作区', label: '切到对话', keywords: 'chat dialogue conversation 对话 聊天 主舱' },
    { id: 'tab-space', group: '工作区', label: '打开项目', keywords: 'space docs rules materials knowledge 项目 资料 空间 资产 规则 记忆' },
    { id: 'tab-partners', group: '工作区', label: '打开伙伴', keywords: 'partners roles companion 伙伴 角色 家园 2.5D' },
    { id: 'tab-agents', group: '工作区', label: '打开代理', keywords: 'agents bots harness codex claude grok muse 代理 引擎 并行 会话' },
    { id: 'tab-goals', group: '工作区', label: '打开看板', keywords: 'goals kanban board factory tasks reminders 看板 总览 目标 待办 提醒' },
    { id: 'tab-homestead', group: '工作区', label: '打开家园', keywords: 'homestead home room 家园 房间 小屋 闲聊' },
    { id: 'toggle-sidebar', group: '工作区', label: sidebarOpen ? '收起历史对话面板' : '展开历史对话面板', keywords: 'sidebar drawer history 历史 对话 侧栏 面板' },
    { id: 'toggle-color-scheme', group: '外观风格', label: isDark ? '切换为浅色模式' : '切换为暗色模式', keywords: 'theme dark light mode color 明暗 浅色 暗色 深色 夜间 主题' },
    ...DEFAULT_BUNDLES.map((bundle) => ({
      id: `bundle:${bundle.id}`,
      group: '外观风格',
      label: `套用风格 · ${bundle.label}`,
      keywords: `style bundle theme preset ${bundle.id} ${bundle.label} ${bundle.description || ''} 风格 外观 主题 皮肤`,
    })),
    { id: 'persona-gallery', group: '功能', label: '打开 2.5D 外观', keywords: 'persona workshop gallery wardrobe skin live2d avatar 2.5d 角色 外观 形象 装扮 壁纸 工坊' },
    { id: 'memories', group: '功能', label: '打开记忆档案', keywords: 'memory diary relationship 记忆 日记 关系 档案' },
    { id: 'reminders', group: '功能', label: '管理定时提醒', keywords: 'reminder alarm schedule 定时 提醒 闹钟' },
    { id: 'vault', group: '功能', label: '打开密钥设置', keywords: 'vault secret key password 保险柜 密钥 凭据 隐私' },
    { id: 'connectors', group: '功能', label: '打开插件', keywords: 'mcp connector tools skill plugin channel bot qq feishu telegram discord 工具 连接器 扩展 插件 群聊 机器人' },
    { id: 'call', group: '功能', label: callMode ? '挂断语音通话' : '开启全双工语音通话', keywords: 'voice call phone talk 语音 通话 电话' },
    { id: 'toggle-autotts', group: '功能', label: autoTts ? '关闭自动语音朗读' : '开启自动语音朗读', keywords: 'tts speak audio voice 朗读 播报 语音' },
    ...personas
      .filter((p) => p.id !== personaId)
      .map((p) => ({
        id: `persona:${p.id}`,
        group: '角色切换',
        label: `切换角色 · ${p.name || p.id}`,
        keywords: `persona switch role character ${p.name || ''} ${p.id} 切换 角色 伙伴`,
      })),
  ];
  if (desktopMode) {
    list.push({
      id: 'pet',
      group: '功能',
      label: '收起为右下角桌面宠物',
      keywords: 'pet desktop mini 桌宠 桌面宠物',
    });
  }
  list.push({
    id: 'prefs',
    group: '功能',
    label: '打开设置',
    keywords: 'settings prefs preferences config admin console 设置 偏好 配置 模型 声音 路由 跨端',
    shortcut: ['Ctrl', ','],
  });
  return list;
}
