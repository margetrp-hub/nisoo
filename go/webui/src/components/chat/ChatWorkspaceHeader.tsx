import { KanbanSquare, Menu, Phone, UserPlus, X } from 'lucide-react';
import { memo } from 'react';
import { showDesktopWindowSystemMenu, toggleMaximiseDesktopWindow } from '../../lib/desktopBridge';
import { DesktopWindowControls } from '../DesktopWindowControls';
import type { WorkspaceTab } from './chatPageHelpers';

export type ChatWorkspaceHeaderProps = {
  desktopMode: boolean;
  hideWindowControls?: boolean;
  miniMode: boolean;
  isMobileViewport: boolean;
  sidebarOpen: boolean;
  setSidebarOpen: (updater: (open: boolean) => boolean) => void;
  workspaceTab: WorkspaceTab;
  activeProjectId?: string;
  activeProjectName?: string;
  activeCompanionName: string;
  activeSessionTitle: string;
  headerWorkspaceTitle: string;
  nativeAssistant: string;
  partyMode: boolean;
  partyPersonaIds: string[];
  personaId: string;
  defaultPersonaId?: string;
  composerSetupHint?: { onOpenSetup: () => void } | null;
  activeTurnMode: 'work' | 'chitchat';
  callMode: boolean;
  inspectorOpen: boolean;
  resolvedAvatarImageUrl?: string;
  totalPendingBoardCount: number;
  handleToggleMini: () => Promise<void>;
  handleChangeNativeAssistant: (nextAgent: string) => void;
  handlePromotePrimaryPersona: (targetId: string) => Promise<void>;
  handleToggleTurnMode: () => Promise<void>;
  toggleCallMode: () => Promise<void> | void;
  handleOpenInvitePartner: () => void;
  onOpenCompanionInspector: () => void;
  onOpenMobileSheet: () => void;
};

export const ChatWorkspaceHeader = memo(function ChatWorkspaceHeader({
  desktopMode,
  hideWindowControls = false,
  miniMode,
  isMobileViewport,
  sidebarOpen,
  setSidebarOpen,
  workspaceTab,
  activeProjectId,
  activeProjectName,
  activeCompanionName,
  activeSessionTitle,
  headerWorkspaceTitle,
  nativeAssistant,
  partyMode,
  partyPersonaIds,
  personaId,
  defaultPersonaId,
  composerSetupHint,
  activeTurnMode,
  callMode,
  inspectorOpen,
  resolvedAvatarImageUrl,
  totalPendingBoardCount,
  handleToggleMini,
  handleChangeNativeAssistant,
  handlePromotePrimaryPersona,
  handleToggleTurnMode,
  toggleCallMode,
  handleOpenInvitePartner,
  onOpenCompanionInspector,
  onOpenMobileSheet,
}: ChatWorkspaceHeaderProps) {
  const setMobileSheetOpen = (open: boolean) => { if (open) onOpenMobileSheet(); };

  return (
          <header
            className={`nisoo-u-header${desktopMode ? ' is-desktop-drag' : ''}`}
            onDoubleClick={(e) => {
              if (!desktopMode) return;
              if ((e.target as HTMLElement)?.closest('button,select,input,a,nav,[role="button"]')) return;
              void toggleMaximiseDesktopWindow();
            }}
            onContextMenu={(e) => {
              if (!desktopMode) return;
              if ((e.target as HTMLElement)?.closest('button,select,input,a,nav,[role="button"]')) return;
              e.preventDefault();
              void showDesktopWindowSystemMenu();
            }}
          >
            <div className="nisoo-u-header-left">
              {!miniMode && isMobileViewport ? (
                <button
                  type="button"
                  className={`nisoo-mobile-nav-trigger${sidebarOpen ? ' is-open' : ''}`}
                  onClick={() => setSidebarOpen((open) => !open)}
                  aria-label={sidebarOpen ? '关闭导航与历史对话' : '导航与历史对话'}
                  aria-expanded={sidebarOpen}
                  aria-controls="nisoo-mobile-nav-dialog"
                >
                  {sidebarOpen ? <X size={18} /> : <Menu size={18} />}
                </button>
              ) : null}

              {miniMode ? (
                <button
                  type="button"
                  className="nisoo-pill-btn"
                  onClick={() => void handleToggleMini()}
                  title="还原完整窗口"
                >
                  <span>{activeCompanionName}</span>
                </button>
              ) : (
                <>
                  {workspaceTab === 'chat' ? (
                    <>
                      <span className="nisoo-u-header-crumb-badge" title={activeProjectId && activeProjectId !== 'default' ? `项目：${activeProjectName}` : `伙伴：${activeCompanionName}`}>
                        {activeProjectId && activeProjectId !== 'default'
                          ? activeProjectName
                          : activeCompanionName}
                      </span>
                      <span className="nisoo-u-header-crumb-sep" aria-hidden="true">/</span>
                    </>
                  ) : null}
                  <strong className="nisoo-u-header-title" title={activeSessionTitle}>
                    {activeSessionTitle}
                  </strong>
                  {workspaceTab === 'chat' ? (
                    <span className="nisoo-u-header-sub">
                      {nativeAssistant !== 'default'
                        ? `直连 · ${nativeAssistant === 'codex' ? 'Codex' : nativeAssistant === 'claude' ? 'Claude' : nativeAssistant === 'muse' ? 'Muse' : nativeAssistant}`
                        : partyMode
                          ? `多人协作 · ${partyPersonaIds.length} 位`
                          : personaId !== defaultPersonaId && personaId !== '__direct__'
                            ? '当前会话协作者'
                            : '对话'}
                    </span>
                  ) : null}
                  {workspaceTab === 'chat' && nativeAssistant !== 'default' ? (
                    <button
                      type="button"
                      className="nisoo-header-mode-pill"
                      onClick={() => handleChangeNativeAssistant('default')}
                      title="退出直连，回到主 BOT 统筹模式"
                    >
                      回到主 BOT
                    </button>
                  ) : workspaceTab === 'chat' && personaId !== defaultPersonaId && personaId !== '__direct__' && !partyMode ? (
                    <button
                      type="button"
                      className="nisoo-header-mode-pill"
                      onClick={() => void handlePromotePrimaryPersona(personaId)}
                      title="把当前副角色扶正为全局长期默认主陪伴"
                    >
                      设为默认主陪伴
                    </button>
                  ) : null}
                </>
              )}
            </div>

            <div className="nisoo-u-header-right">
              {!isMobileViewport && composerSetupHint ? (
                <button
                  type="button"
                  className="nisoo-header-setup-chip"
                  onClick={composerSetupHint.onOpenSetup}
                  title="配置模型 API Key 后即可实时对话"
                >
                  <i className="nisoo-dot is-amber" aria-hidden="true" />
                  <span>连接模型</span>
                </button>
              ) : null}

              {!isMobileViewport && workspaceTab === 'chat' && !miniMode ? (
                <div className="nisoo-header-nisoo-pills">
                  <div
                    className="nisoo-header-mode-segment"
                    role="group"
                    aria-label="切换干活或闲聊模式"
                    data-turn-mode={activeTurnMode}
                  >
                    <button
                      type="button"
                      className={`nisoo-header-seg-btn${activeTurnMode === 'work' ? ' is-active' : ''}`}
                      onClick={() => {
                        if (activeTurnMode !== 'work') void handleToggleTurnMode();
                      }}
                      title="干活模式（直给结论、工具与派活全开）"
                      aria-pressed={activeTurnMode === 'work'}
                    >
                      干活
                    </button>
                    <button
                      type="button"
                      className={`nisoo-header-seg-btn${activeTurnMode === 'chitchat' ? ' is-active' : ''}`}
                      onClick={() => {
                        if (activeTurnMode !== 'chitchat') void handleToggleTurnMode();
                      }}
                      title="闲聊模式（人设与陪伴优先）"
                      aria-pressed={activeTurnMode === 'chitchat'}
                    >
                      闲聊
                    </button>
                  </div>
                  <button
                    type="button"
                    className={`nisoo-header-action-pill${callMode ? ' is-active' : ''}`}
                    onClick={() => void toggleCallMode()}
                    title={callMode ? '挂断语音通话' : `与 ${activeCompanionName} 语音通话`}
                  >
                    <Phone size={13} strokeWidth={1.9} />
                    <span>{callMode ? '通话中' : '通话'}</span>
                  </button>
                  <button
                    type="button"
                    className="nisoo-header-action-pill"
                    onClick={handleOpenInvitePartner}
                    title="邀请已有伙伴加入当前对话"
                  >
                    <UserPlus size={13} strokeWidth={1.9} />
                    <span>邀请</span>
                  </button>
                </div>
              ) : null}

              {isMobileViewport && !miniMode ? (
                <div className="nisoo-mobile-header-ops">
                  {composerSetupHint ? (
                    <button
                      type="button"
                      className="nisoo-header-setup-chip is-compact"
                      onClick={composerSetupHint.onOpenSetup}
                      aria-label="连接模型"
                    >
                      <i className="nisoo-dot is-amber" aria-hidden="true" />
                      <span>连模型</span>
                    </button>
                  ) : null}
                  <button
                    type="button"
                    className="nisoo-mobile-board-btn"
                    onClick={() => setMobileSheetOpen(true)}
                    aria-label="打开看板与伙伴面板"
                  >
                    <KanbanSquare size={14} />
                    <span>看板</span>
                    {totalPendingBoardCount > 0 ? <em className="tabular-nums">{totalPendingBoardCount}</em> : null}
                  </button>
                </div>
              ) : null}

              {desktopMode && !hideWindowControls ? <DesktopWindowControls compact={miniMode} hideMaximise={miniMode} /> : null}
            </div>
          </header>
  );
});
