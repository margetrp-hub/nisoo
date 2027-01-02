import {
  Bot,
  ChevronLeft,
  ChevronRight,
  FileText,
  KanbanSquare,
  MessageCircle,
  Plus,
  Search,
  Settings,
  Users,
} from 'lucide-react';
import { memo } from 'react';
import type { MuseWorkspaceTab } from './types';
import { PartnerAvatar } from '../PartnerAvatar';

export type RailSeatItem = {
  id: string;
  name: string;
  entityKind: 'role' | 'agent' | 'bot';
  avatarUrl?: string;
  shortLabel: string;
  tone?: string;
  active?: boolean;
  running?: boolean;
  threadCount?: number;
};

export type NisooDarkRailProps = {
  workspaceTab: MuseWorkspaceTab;
  sessionsOpen: boolean;
  boardOpen: boolean;
  pendingCount: number;
  runningCount: number;
  desktopMode?: boolean;
  pinnedSeats?: RailSeatItem[];
  onSelectChat: () => void;
  onSelectSpace: () => void;
  onSelectPartners?: () => void;
  onSelectAgents?: () => void;
  onSelectGoals: () => void;
  onSelectRailSeat?: (seat: RailSeatItem) => void;
  onQuickAddSeat?: () => void;
  onOpenSearch: () => void;
  onToggleSessions: () => void;
  onOpenSettings: () => void;
};

/**
 * Far-left 48px high-contrast obsidian icon rail:
 * top brand mark + vertically centered core nav (search, chat, project, partner, agent, board)
 * + hairline divider + pinned live Role/BOT/Agent seats + bottom sidebar toggle & settings.
 */
export const NisooDarkRail = memo(function NisooDarkRail({
  workspaceTab,
  sessionsOpen,
  pendingCount,
  runningCount,
  desktopMode = false,
  pinnedSeats = [],
  onSelectChat,
  onSelectSpace,
  onSelectPartners,
  onSelectAgents,
  onSelectGoals,
  onSelectRailSeat,
  onQuickAddSeat,
  onOpenSearch,
  onToggleSessions,
  onOpenSettings,
}: NisooDarkRailProps) {
  return (
    <nav
      className={`nisoo-dark-rail${desktopMode ? ' is-desktop-drag' : ''}`}
      aria-label="主功能导航轨"
    >
      <button
        type="button"
        className="nisoo-dark-rail-brand"
        onClick={onSelectChat}
        title="Nisoo · 返回对话"
        aria-label="Nisoo 首页"
      >
        <span>n</span>
      </button>

      <div className="nisoo-dark-rail-center">
        <div className="nisoo-dark-rail-group">
          <button
            type="button"
            className="nisoo-dark-rail-btn"
            onClick={onOpenSearch}
            title="快捷命令 (Ctrl+K)"
            aria-label="快捷命令"
          >
            <Search size={17} strokeWidth={1.85} />
          </button>

          <button
            type="button"
            className={`nisoo-dark-rail-btn${workspaceTab === 'chat' ? ' is-active' : ''}`}
            onClick={onSelectChat}
            title="对话"
            aria-label="对话"
            aria-current={workspaceTab === 'chat' ? 'page' : undefined}
          >
            <MessageCircle size={17} strokeWidth={1.85} />
            {runningCount > 0 ? <span className="nisoo-dark-rail-dot" aria-hidden="true" /> : null}
          </button>

          <button
            type="button"
            className={`nisoo-dark-rail-btn${workspaceTab === 'space' ? ' is-active' : ''}`}
            onClick={onSelectSpace}
            title="项目"
            aria-label="项目"
            aria-current={workspaceTab === 'space' ? 'page' : undefined}
          >
            <FileText size={17} strokeWidth={1.85} />
          </button>

          {onSelectPartners ? (
            <button
              type="button"
              className={`nisoo-dark-rail-btn${workspaceTab === 'partners' || workspaceTab === 'homestead' ? ' is-active' : ''}`}
              onClick={onSelectPartners}
              title="伙伴"
              aria-label="伙伴"
              aria-current={workspaceTab === 'partners' ? 'page' : undefined}
            >
              <Users size={17} strokeWidth={1.85} />
            </button>
          ) : null}

          {onSelectAgents ? (
            <button
              type="button"
              className={`nisoo-dark-rail-btn${workspaceTab === 'agents' ? ' is-active' : ''}`}
              onClick={onSelectAgents}
              title="代理 · 并行会话 · 权限"
              aria-label="代理"
              aria-current={workspaceTab === 'agents' ? 'page' : undefined}
            >
              <Bot size={17} strokeWidth={1.85} />
            </button>
          ) : null}

          <button
            type="button"
            className={`nisoo-dark-rail-btn${workspaceTab === 'goals' ? ' is-active' : ''}`}
            onClick={onSelectGoals}
            title="看板"
            aria-label="看板"
            aria-current={workspaceTab === 'goals' ? 'page' : undefined}
          >
            <KanbanSquare size={17} strokeWidth={1.85} />
            {pendingCount > 0 ? (
              <span className="nisoo-dark-rail-badge tabular-nums" aria-label={`${pendingCount} 项待确认`}>
                {pendingCount > 99 ? '99+' : pendingCount}
              </span>
            ) : null}
          </button>
        </div>

        {(pinnedSeats.length > 0 || onQuickAddSeat) ? (
          <>
            <span className="nisoo-dark-rail-sep" aria-hidden="true" />
            <div className="nisoo-dark-rail-seats" aria-label="常用席位">
              {pinnedSeats.slice(0, 5).map((seat) => {
                const kindLabel = seat.entityKind === 'agent' ? 'Agent' : seat.entityKind === 'bot' ? 'BOT' : '角色';
                const tip = seat.threadCount && seat.threadCount > 0
                  ? `${seat.name}（${kindLabel} · ${seat.threadCount} 个会话）`
                  : `${seat.name}（${kindLabel}）`;
                return (
                  <button
                    key={seat.id}
                    type="button"
                    className={`nisoo-rail-seat-btn is-${seat.entityKind}${seat.tone ? ` is-tone-${seat.tone}` : ''}${seat.active ? ' is-active' : ''}`}
                    onClick={() => onSelectRailSeat?.(seat)}
                    title={tip}
                    aria-label={tip}
                  >
                    <PartnerAvatar
                      id={seat.id}
                      name={seat.name}
                      platform={seat.entityKind === 'role' ? 'local' : (seat.tone || seat.entityKind)}
                      account={seat.id}
                      avatarDataUri={seat.avatarUrl}
                      presence={seat.running ? 'working' : 'online'}
                      size={30}
                    />
                    {!seat.running && seat.entityKind !== 'role' && (seat.threadCount || 0) > 0 ? (
                      <em className="nisoo-rail-seat-count tabular-nums">{seat.threadCount! > 9 ? '9+' : seat.threadCount}</em>
                    ) : null}
                  </button>
                );
              })}
              {onQuickAddSeat ? (
                <button
                  type="button"
                  className="nisoo-rail-seat-add"
                  onClick={onQuickAddSeat}
                  title="接入 BOT / Agent"
                  aria-label="接入 BOT 或 Agent"
                >
                  <Plus size={14} strokeWidth={2} />
                </button>
              ) : null}
            </div>
          </>
        ) : null}
      </div>

      <div className="nisoo-dark-rail-bottom">
        {workspaceTab === 'chat' ? (
          <button
            type="button"
            className="nisoo-dark-rail-btn is-subtle"
            onClick={onToggleSessions}
            title={sessionsOpen ? '收起会话栏 (Ctrl+B)' : '展开会话栏 (Ctrl+B)'}
            aria-label={sessionsOpen ? '收起会话栏' : '展开会话栏'}
            aria-pressed={sessionsOpen}
          >
            {sessionsOpen ? <ChevronLeft size={16} strokeWidth={1.9} /> : <ChevronRight size={16} strokeWidth={1.9} />}
          </button>
        ) : null}

        <button
          type="button"
          className="nisoo-dark-rail-btn is-subtle"
          onClick={onOpenSettings}
          title="设置 (Ctrl+,)"
          aria-label="设置"
        >
          <Settings size={16.5} strokeWidth={1.85} />
        </button>
      </div>
    </nav>
  );
});
