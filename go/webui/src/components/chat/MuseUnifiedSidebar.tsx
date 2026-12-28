import { createRovingTabindex, trackDualSpringIndicator } from '@ai-design-system/effects';
import { UiEmptyState, UiShortcutKey } from '@ai-design-system/react';
import {
  Bell,
  BookOpen,
  Check,
  ChevronDown,
  ChevronRight,
  Clock3,
  Cpu,
  FolderOpen,
  MessageCircle,
  MessageSquare,
  PanelLeftClose,
  PawPrint,
  Pencil,
  Pin,
  Play,
  Plus,
  Search,
  Settings,
  Sparkles,
  Square,
  Trash2,
  Users,
  X,
} from 'lucide-react';
import { memo, useEffect, useMemo, useRef, useState } from 'react';
import { type Persona } from '../../lib/api';
import type { WorkspaceProject } from '../MaterialsHubView';
import { NisooBrandMark } from '../NisooBrandMark';
import type { MuseWorkspaceTab } from './MuseIconRail';
import type { CompanionSession } from './types';
import { useVoiceAudition } from './useVoiceAudition';

function formatCompactAge(raw?: string): string {
  if (!raw) return '';
  const ts = Date.parse(raw);
  if (!Number.isFinite(ts)) return '';
  const diffSec = Math.max(0, Math.floor((Date.now() - ts) / 1000));
  if (diffSec < 60) return '刚刚';
  if (diffSec < 3600) return `${Math.floor(diffSec / 60)}m`;
  if (diffSec < 86400) return `${Math.floor(diffSec / 3600)}h`;
  return `${Math.floor(diffSec / 86400)}d`;
}

export const MuseUnifiedSidebar = memo(function MuseUnifiedSidebar({
  workspaceTab,
  searchOpen,
  pendingApprovalCount = 0,
  desktopMode = false,
  sending = false,
  isSpeaking = false,
  sessions,
  activeSessionId,
  sessionQuery,
  projects,
  activeProjectId,
  personas,
  activePersonaId,
  activePersonaName,
  activePersonaAvatarUrl,
  nativeAssistant,
  includeProjectRules,
  onCollapse,
  onSelectChat,
  onSelectGoals,
  onSelectSpace,
  onSelectPartners,
  onToggleSearch,
  onCreateNewSession,
  onQueryChange,
  onOpenSession,
  onTogglePin,
  onRenameSession,
  onDeleteSession,
  onSelectProject,
  onFocusProjectPrompt,
  onSwitchPersona,
  onOpenRoleGallery,
  onChangeNativeAssistant,
  onToggleIncludeProjectRules,
  onOpenToolsSettings,
  onTogglePetMode,
  onOpenSettings,
}: {
  workspaceTab: MuseWorkspaceTab;
  searchOpen: boolean;
  pendingApprovalCount?: number;
  desktopMode?: boolean;
  sending?: boolean;
  isSpeaking?: boolean;
  sessions: CompanionSession[];
  activeSessionId: string;
  sessionQuery: string;
  projects: WorkspaceProject[];
  activeProjectId: string;
  personas: Persona[];
  activePersonaId: string;
  activePersonaName: string;
  activePersonaAvatarUrl?: string;
  nativeAssistant: string;
  includeProjectRules: boolean;
  onCollapse: () => void;
  onSelectChat: () => void;
  onSelectGoals: () => void;
  onSelectSpace: () => void;
  onSelectPartners?: () => void;
  onToggleSearch: () => void;
  onCreateNewSession: () => Promise<string | void> | void;
  onQueryChange: (q: string) => void;
  onOpenSession: (id: string) => Promise<void> | void;
  onTogglePin: (sess: CompanionSession) => Promise<void> | void;
  onRenameSession?: (id: string, title: string) => Promise<boolean | void> | void;
  onDeleteSession: (id: string) => Promise<void> | void;
  onSelectProject: (projectId: string) => void;
  onFocusProjectPrompt: () => void;
  onSwitchPersona: (personaId: string) => Promise<void> | void;
  onOpenRoleGallery: () => void;
  onChangeNativeAssistant: (agent: string) => void;
  onToggleIncludeProjectRules: (next: boolean) => void;
  onOpenToolsSettings: () => void;
  onTogglePetMode?: () => void;
  onOpenSettings: () => void;
}) {
  const [projectTreeOpen, setProjectTreeOpen] = useState(true);
  const [historySearchOpen, setHistorySearchOpen] = useState(false);
  const [editingId, setEditingId] = useState('');
  const [avatarMenuOpen, setAvatarMenuOpen] = useState(false);
  const avatarMenuRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    if (!avatarMenuOpen) return undefined;
    const onPointerDown = (ev: PointerEvent) => {
      if (!avatarMenuRef.current?.contains(ev.target as Node)) setAvatarMenuOpen(false);
    };
    const onKeyDown = (ev: KeyboardEvent) => {
      if (ev.key === 'Escape') setAvatarMenuOpen(false);
    };
    document.addEventListener('pointerdown', onPointerDown);
    document.addEventListener('keydown', onKeyDown);
    return () => {
      document.removeEventListener('pointerdown', onPointerDown);
      document.removeEventListener('keydown', onKeyDown);
    };
  }, [avatarMenuOpen]);
  const [editingTitle, setEditingTitle] = useState('');
  const navRef = useRef<HTMLElement | null>(null);
  const { auditioningId, toggleAudition } = useVoiceAudition();

  useEffect(() => {
    const navEl = navRef.current;
    if (!navEl) return;
    const stopSpring = trackDualSpringIndicator(navEl, { selector: '[aria-current="page"]' });
    const roving = createRovingTabindex(navEl, { itemSelector: 'button', orientation: 'vertical' });
    return () => {
      stopSpring();
      roving.destroy();
    };
  }, [workspaceTab]);

  const activeProject = useMemo(
    () => projects.find((p) => p.id === activeProjectId) || projects[0],
    [activeProjectId, projects],
  );

  const featuredPersonas = useMemo(() => {
    const list = [...personas];
    list.sort((a, b) => {
      if (a.id === activePersonaId) return -1;
      if (b.id === activePersonaId) return 1;
      return 0;
    });
    return list.slice(0, 3);
  }, [activePersonaId, personas]);

  const commitRename = async (sessId: string) => {
    const trimmed = editingTitle.trim();
    setEditingId('');
    if (trimmed && onRenameSession) {
      await onRenameSession(sessId, trimmed);
    }
  };

  const handleAuditionVoice = async (p: Persona) => {
    await toggleAudition(p.id, {
      body: {
        personaId: p.id,
        engine: 'edge',
        voice: 'zh-CN-XiaoxiaoNeural',
        text: `你好呀，我是${p.name || '阿栖'}，随时准备开始今天的协作。`,
      },
    });
  };

  return (
    <aside className="muse-unified-sidebar assistant-session-sidebar" aria-label="主功能导航">
      {/* 1. 顶部品牌与快捷工具（参考 Quire / Voxwell） */}
      <header className={`nisoo-sb-head${desktopMode ? ' is-desktop-drag' : ''}`}>
        <div className="nisoo-sb-brand">
          <NisooBrandMark size={24} title="Nisoo" />
          <strong className="nisoo-sb-wordmark">Nisoo</strong>
        </div>
        <div className="nisoo-sb-head-actions">
          <button
            type="button"
            className={`nisoo-sb-icon-btn${searchOpen ? ' is-active' : ''}`}
            onClick={onToggleSearch}
            title="在当前对话中搜索 (Ctrl+Shift+F)"
            aria-label="搜索消息"
            aria-pressed={searchOpen}
          >
            <span className="nisoo-ic nisoo-ic-search"><Search size={15} strokeWidth={1.85} /></span>
          </button>
          <button
            type="button"
            className="nisoo-sb-icon-btn is-framed"
            onClick={onCollapse}
            title="收起侧栏为极简图标轨"
            aria-label="收起侧栏"
          >
            <PanelLeftClose size={15} strokeWidth={1.85} />
          </button>
        </div>
      </header>

      {/* 2. 高对比主操作 CTA（浅色炭黑 / 深色暖白） */}
      <div className="nisoo-sb-cta-wrap">
        <button
          type="button"
          className="nisoo-sb-primary-cta"
          onClick={() => void onCreateNewSession()}
          disabled={sending}
          aria-label="开启新对话"
          title="开启新对话 (Alt+N)"
        >
          <span className="nisoo-sb-cta-left">
            <Plus size={15} strokeWidth={2.2} aria-hidden="true" />
            <span>新对话</span>
          </span>
          <UiShortcutKey keys={['Alt', 'N']} />
        </button>
      </div>

      {/* 3. IA 定版分区导航：上区「她的世界」对话+资料，下区「事的世界」事务。
          搜索置顶在头部全局用；伙伴/工坊收左下头像菜单，设置留直达。 */}
      <nav ref={navRef} className="nisoo-sb-nav" aria-label="工作区主导航">
        <div className="nisoo-nav-zone-label" aria-hidden="true">她的世界</div>
        <button
          type="button"
          className={`nisoo-sb-nav-row${workspaceTab === 'chat' ? ' is-active' : ''}`}
          onClick={onSelectChat}
          aria-label="对话"
          aria-current={workspaceTab === 'chat' ? 'page' : undefined}
        >
          <span className="nisoo-ic nisoo-ic-chat"><MessageCircle size={16} strokeWidth={1.8} aria-hidden="true" /></span>
          <span className="nisoo-sb-nav-label">对话</span>
          <span className="nisoo-sb-nav-count tabular-nums" aria-hidden="true">{sessions.length}</span>
        </button>

        <button
          type="button"
          className={`nisoo-sb-nav-row${workspaceTab === 'space' ? ' is-active' : ''}`}
          onClick={onSelectSpace}
          aria-label="资料"
          aria-current={workspaceTab === 'space' ? 'page' : undefined}
        >
          <span className="nisoo-ic nisoo-ic-folder"><FolderOpen size={16} strokeWidth={1.8} aria-hidden="true" /></span>
          <span className="nisoo-sb-nav-label">资料</span>
          <span className="nisoo-sb-nav-count tabular-nums" aria-hidden="true">{projects.length || 1}</span>
        </button>

        <div className="nisoo-nav-zone-label" aria-hidden="true">事的世界</div>
        <button
          type="button"
          className={`nisoo-sb-nav-row${workspaceTab === 'goals' ? ' is-active' : ''}`}
          onClick={onSelectGoals}
          aria-label="事务"
          aria-current={workspaceTab === 'goals' ? 'page' : undefined}
        >
          <span className="nisoo-ic nisoo-ic-bell"><Bell size={16} strokeWidth={1.8} aria-hidden="true" /></span>
          <span className="nisoo-sb-nav-label">事务</span>
          {pendingApprovalCount > 0 ? (
            <span className="nisoo-sb-nav-pill is-warn tabular-nums" aria-hidden="true">
              {pendingApprovalCount > 99 ? '99+' : pendingApprovalCount}
            </span>
          ) : (
            <span className="nisoo-sb-nav-count tabular-nums" aria-hidden="true">0</span>
          )}
        </button>
      </nav>

      {/* 可滚动中部工作区上下文 */}
      <div className="nisoo-sb-scroll">
        {/* 4. 当前项目树（参考 Quire OPEN NOTEBOOK L 型连接线） */}
        <section className="nisoo-sb-section" aria-label="当前项目">
          <div className="nisoo-sb-section-head">
            <span>当前项目</span>
            {projects.length > 1 ? (
              <select
                className="nisoo-sb-mini-select"
                aria-label="切换侧栏项目"
                value={activeProject?.id || activeProjectId}
                onChange={(e) => onSelectProject(e.target.value)}
              >
                {projects.map((p) => (
                  <option key={p.id} value={p.id}>{p.name}</option>
                ))}
              </select>
            ) : null}
          </div>

          <button
            type="button"
            className="nisoo-sb-folder-trigger"
            onClick={() => setProjectTreeOpen((v) => !v)}
            aria-expanded={projectTreeOpen}
          >
            <FolderOpen size={15} strokeWidth={1.8} aria-hidden="true" />
            <span className="nisoo-sb-folder-name">{activeProject?.name || '默认工作区'}</span>
            {projectTreeOpen ? <ChevronDown size={14} aria-hidden="true" /> : <ChevronRight size={14} aria-hidden="true" />}
          </button>

          {projectTreeOpen ? (
            <div className="nisoo-sb-tree">
              <button type="button" className="nisoo-sb-tree-item" onClick={onSelectSpace}>
                <BookOpen size={14} strokeWidth={1.75} aria-hidden="true" />
                <span>项目规则</span>
                <small className="tabular-nums">v{activeProject?.rulesRevision || 1}</small>
              </button>
              <button type="button" className="nisoo-sb-tree-item" onClick={onFocusProjectPrompt}>
                <Sparkles size={14} strokeWidth={1.75} aria-hidden="true" />
                <span>向此项目提问</span>
                <small>Alt J</small>
              </button>
            </div>
          ) : null}
        </section>

        {/* 5. 角色与声线速听（参考 Voxwell VOICE LIBRARY） */}
        {featuredPersonas.length > 0 ? (
          <section className="nisoo-sb-section" aria-label="角色与声线">
            <div className="nisoo-sb-section-head">
              <span>角色与声线</span>
            </div>
            <div className="nisoo-sb-voice-list">
              {featuredPersonas.map((p) => {
                const isCurrent = p.id === activePersonaId;
                const isPreviewing = auditioningId === p.id;
                const initial = Array.from((p.name || p.id || '栖').trim())[0] || '栖';
                return (
                  <div key={p.id} className={`nisoo-sb-voice-row${isCurrent ? ' is-active' : ''}`}>
                    <button
                      type="button"
                      className="nisoo-sb-voice-main"
                      onClick={() => void onSwitchPersona(p.id)}
                      title={`切换为 ${p.name || p.id}`}
                    >
                      <span className="nisoo-sb-avatar-sm">
                        {p.avatarDataUri ? <img src={p.avatarDataUri} alt="" /> : <span>{initial}</span>}
                      </span>
                      <span className="nisoo-sb-voice-meta">
                        <strong>{p.name || p.id}</strong>
                        <small>{isCurrent ? (isSpeaking ? '正在语音回复' : '当前陪伴') : '轻点切聊'}</small>
                      </span>
                    </button>
                    <button
                      type="button"
                      className={`nisoo-sb-play-btn${isPreviewing ? ' is-playing' : ''}`}
                      onClick={() => void handleAuditionVoice(p)}
                      title={isPreviewing ? '停止试听' : `免费试听 ${p.name || p.id} 声线`}
                      aria-label={isPreviewing ? `停止试听 ${p.name || p.id}` : `试听 ${p.name || p.id} 声线`}
                    >
                      {isPreviewing ? <Square size={10} fill="currentColor" /> : <Play size={10} fill="currentColor" />}
                    </button>
                  </div>
                );
              })}
            </div>
          </section>
        ) : null}

        {/* 6. 最近对话列表（参考 Quire RESEARCH HISTORY，兼容 E2E 删重命名） */}
        <section className="nisoo-sb-section nisoo-sb-history-section" aria-label="最近对话">
          <div className="nisoo-sb-section-head">
            <span>最近对话</span>
            <button
              type="button"
              className={`nisoo-sb-micro-btn${historySearchOpen || sessionQuery ? ' is-active' : ''}`}
              onClick={() => setHistorySearchOpen((v) => !v)}
              title="按标题筛选历史对话"
              aria-label="筛选历史对话"
            >
              {historySearchOpen || sessionQuery ? <Search size={12} /> : <Clock3 size={12} />}
            </button>
          </div>

          {historySearchOpen || sessionQuery ? (
            <label className="nisoo-sb-inline-search">
              <Search size={12} aria-hidden="true" />
              <input
                type="search"
                value={sessionQuery}
                onChange={(e) => onQueryChange(e.target.value)}
                onKeyDown={(e) => {
                  if (!e.nativeEvent.isComposing && e.key === 'Escape' && sessionQuery) {
                    e.stopPropagation();
                    onQueryChange('');
                  }
                }}
                placeholder="筛选历史对话…"
                aria-label="搜索历史对话"
              />
              {sessionQuery ? (
                <button type="button" onClick={() => onQueryChange('')} aria-label="清空历史搜索">
                  <X size={11} />
                </button>
              ) : null}
            </label>
          ) : null}

          <div className="nisoo-sb-history-list">
            {sessions.slice(0, 14).map((sess) => {
              const isEditing = editingId === sess.id;
              const age = formatCompactAge(sess.updatedAt);
              return (
                <div
                  key={sess.id}
                  className={`assistant-session-item nisoo-sb-session-row${sess.id === activeSessionId ? ' is-active' : ''}`}
                >
                  {isEditing ? (
                    <form
                      className="session-item-rename"
                      onSubmit={(e) => {
                        e.preventDefault();
                        void commitRename(sess.id);
                      }}
                    >
                      <input
                        type="text"
                        value={editingTitle}
                        autoFocus
                        maxLength={60}
                        aria-label="编辑对话标题"
                        onChange={(e) => setEditingTitle(e.target.value)}
                        onBlur={() => void commitRename(sess.id)}
                        onKeyDown={(e) => {
                          if (!e.nativeEvent.isComposing && e.key === 'Escape') {
                            e.preventDefault();
                            setEditingId('');
                          }
                        }}
                      />
                      <button type="submit" title="保存标题" aria-label="保存标题"><Check size={12} /></button>
                      <button type="button" onMouseDown={(e) => e.preventDefault()} onClick={() => setEditingId('')} title="取消" aria-label="取消重命名"><X size={12} /></button>
                    </form>
                  ) : (
                    <>
                      <button
                        type="button"
                        className="nisoo-sb-session-main"
                        onClick={() => void onOpenSession(sess.id)}
                        onDoubleClick={() => {
                          if (!onRenameSession) return;
                          setEditingId(sess.id);
                          setEditingTitle(sess.title || '新对话');
                        }}
                      >
                        <MessageSquare size={13} strokeWidth={1.75} className="nisoo-sb-session-ic" aria-hidden="true" />
                        <span className="nisoo-sb-session-title">
                          {sess.pinned ? <Pin size={10} aria-hidden="true" /> : null}
                          <span>{sess.title || '新对话'}</span>
                        </span>
                        {age ? <time className="nisoo-sb-session-age tabular-nums">{age}</time> : null}
                      </button>
                      <div className="session-item-ops nisoo-sb-session-ops">
                        {onRenameSession ? (
                          <button
                            type="button"
                            onClick={() => {
                              setEditingId(sess.id);
                              setEditingTitle(sess.title || '新对话');
                            }}
                            title="重命名对话"
                            aria-label="重命名对话"
                          >
                            <Pencil size={11} />
                          </button>
                        ) : null}
                        <button
                          type="button"
                          onClick={() => void onTogglePin(sess)}
                          title={sess.pinned ? '取消置顶' : '置顶'}
                          aria-label={sess.pinned ? '取消置顶' : '置顶'}
                        >
                          <Pin size={11} />
                        </button>
                        <button
                          type="button"
                          onClick={() => void onDeleteSession(sess.id)}
                          title="删除对话（可 ⌘Z 撤销）"
                          aria-label="删除对话"
                        >
                          <Trash2 size={11} />
                        </button>
                      </div>
                    </>
                  )}
                </div>
              );
            })}
            {!sessions.length ? (
              sessionQuery ? (
                <UiEmptyState illustration="search" title={`未找到「${sessionQuery}」`} description="试试其他关键词或清空筛选。">
                  <button type="button" className="muse-soft-pill-sm" onClick={() => onQueryChange('')}>
                    清空筛选
                  </button>
                </UiEmptyState>
              ) : (
                <p className="nisoo-sb-empty-hint">暂无历史记录</p>
              )
            ) : null}
          </div>
        </section>
      </div>

      {/* 7. 底部固定助手与来源悬浮卡（参考 Quire 底部卡片） */}
      <div className="nisoo-sb-dock">
        <div className="nisoo-sb-engine-card">
          <div className="nisoo-sb-engine-row">
            <label className="nisoo-sb-engine-picker">
              <Cpu size={14} strokeWidth={1.85} aria-hidden="true" />
              <select
                aria-label="侧栏默认执行助手"
                value={nativeAssistant}
                onChange={(e) => onChangeNativeAssistant(e.target.value)}
              >
                <option value="default">Nisoo 默认</option>
                <option value="codex">Codex 原生</option>
                <option value="dsh">DSH 原生</option>
                <option value="claude">Claude ACP</option>
                <option value="gemini">Gemini ACP</option>
              </select>
            </label>

            <label className="nisoo-sb-switch-label" title="自动携带当前项目规则与已确认成果">
              <span>带规则</span>
              <input
                type="checkbox"
                role="switch"
                className="nisoo-pill-switch"
                checked={includeProjectRules}
                onChange={(e) => onToggleIncludeProjectRules(e.target.checked)}
                aria-label="携带项目规则"
              />
            </label>
          </div>

          <div className="nisoo-sb-engine-divider" />

          <button type="button" className="nisoo-sb-sources-row" onClick={onOpenToolsSettings}>
            <span className="nisoo-sb-source-chips" aria-hidden="true">
              <span className="nisoo-sb-source-chip">规</span>
              <span className="nisoo-sb-source-chip">忆</span>
              <span className="nisoo-sb-source-chip">M</span>
            </span>
            <span className="nisoo-sb-sources-link">
              <span>工具与连接</span>
              <ChevronRight size={13} aria-hidden="true" />
            </span>
          </button>
        </div>

        {/* 8. 左下头像菜单（IA 定版：次要功能左下收纳点击展开）+ 设置直达 */}
        <footer className="nisoo-sb-footer" ref={avatarMenuRef}>
          {avatarMenuOpen ? (
            <div className="nisoo-avatar-menu" role="menu" aria-label="她的菜单">
              <button
                type="button"
                role="menuitem"
                className="nisoo-avatar-menu-item"
                onClick={() => { setAvatarMenuOpen(false); onOpenRoleGallery(); }}
              >
                <span className="nisoo-ic nisoo-ic-workshop"><Sparkles size={15} strokeWidth={1.85} aria-hidden="true" /></span>
                <span>创意工坊</span>
                <small>角色与装扮</small>
              </button>
              <button
                type="button"
                role="menuitem"
                className="nisoo-avatar-menu-item"
                aria-pressed={workspaceTab === 'partners'}
                onClick={() => { setAvatarMenuOpen(false); onSelectPartners?.(); }}
              >
                <span className="nisoo-ic nisoo-ic-partners"><Users size={15} strokeWidth={1.85} aria-hidden="true" /></span>
                <span>伙伴</span>
                <small>账本也在这</small>
              </button>
              {desktopMode && onTogglePetMode ? (
                <button
                  type="button"
                  role="menuitem"
                  className="nisoo-avatar-menu-item"
                  onClick={() => { setAvatarMenuOpen(false); onTogglePetMode(); }}
                >
                  <span className="nisoo-ic nisoo-ic-pet"><PawPrint size={15} strokeWidth={1.85} aria-hidden="true" /></span>
                  <span>桌面宠物</span>
                  <small>收起到右下角</small>
                </button>
              ) : null}
            </div>
          ) : null}
          <button
            type="button"
            className="nisoo-sb-profile"
            onClick={() => setAvatarMenuOpen((v) => !v)}
            aria-haspopup="menu"
            aria-expanded={avatarMenuOpen}
            title="工坊、伙伴与桌面宠物"
          >
            <span className="nisoo-sb-avatar-md">
              {activePersonaAvatarUrl ? (
                <img src={activePersonaAvatarUrl} alt="" />
              ) : (
                <span>{Array.from((activePersonaName || '阿栖').trim())[0] || '栖'}</span>
              )}
            </span>
            <span className="nisoo-sb-profile-text">
              <strong>{activePersonaName || '阿栖'}</strong>
              <small>{desktopMode ? '本机工作区' : '在线工作区'}</small>
            </span>
            <ChevronDown size={13} aria-hidden="true" />
          </button>

          <div className="nisoo-sb-footer-actions">
            <button
              type="button"
              className="nisoo-sb-icon-btn is-framed"
              onClick={onOpenSettings}
              title="设置 (Ctrl+,)"
              aria-label="设置"
            >
              <span className="nisoo-ic nisoo-ic-gear"><Settings size={14} strokeWidth={1.85} /></span>
            </button>
          </div>
        </footer>
      </div>
    </aside>
  );
});
