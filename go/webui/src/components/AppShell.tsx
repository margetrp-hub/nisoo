import {
  createRovingTabindex,
  createScrollRestoration,
  findZeroResultSuggestions,
  scoreFuzzyMatch,
} from '@ai-design-system/effects';
import {
  DEFAULT_BUNDLES,
  UiAppearancePicker,
  UiBadge,
  UiDialog,
  UiDropdownMenu,
  UiEmptyState,
  UiShortcutHelpDialog,
  UiShortcutKey,
  UiTooltip,
  type UiMenuItem,
} from '@ai-design-system/react';
import {
  ArrowLeft,
  Bot,
  Cable,
  ChevronDown,
  Clock3,
  Cpu,
  Database,
  Image,
  LayoutDashboard,
  LogOut,
  Menu,
  Moon,
  Palette,
  RefreshCw,
  Search,
  Settings,
  ShieldCheck,
  SlidersHorizontal,
  Sun,
  Wrench,
  X,
} from 'lucide-react';
import { memo, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import type { AgentInstance, Persona } from '../lib/api';
import {
  CONSOLE_NAV_GROUPS,
  VIEW_TIERS,
  readConsoleProMode,
  saveConsoleProMode,
  type ViewId,
} from '../lib/consoleNav';
import { isDesktopQueryOrRuntime, toggleMaximiseDesktopWindow } from '../lib/desktopBridge';
import { useUiTheme } from '../theme';
import { DesktopWindowControls } from './DesktopWindowControls';
import { NisooBrandMark } from './NisooBrandMark';
import { hasPendingUndo, isEditableKeyboardTarget, StatusDot, triggerLatestUndo } from './ui';
import '../console-modules.css';
import '../admin-console.css';

export type { ViewId } from '../lib/consoleNav';

type NavIcon = typeof LayoutDashboard;
export type Navigate = (view: ViewId, section?: string) => void;

const VIEW_ICONS: Record<ViewId, NavIcon> = {
  overview: LayoutDashboard,
  roles: Bot,
  memories: Database,
  assets: Image,
  runtime: Cable,
  models: Cpu,
  tools: Wrench,
  security: ShieldCheck,
  operations: Clock3,
  system: Settings,
};

type NavGroup = {
  id: string;
  label: string;
  accent: 'cyan' | 'rose' | 'amber' | 'violet' | 'green';
  items: Array<{
    id: ViewId;
    section?: string;
    label: string;
    tier: 'core' | 'pro';
    icon: NavIcon;
    keywords?: string;
  }>;
};

const navGroups: NavGroup[] = CONSOLE_NAV_GROUPS.map((group) => ({
  id: group.id,
  label: group.label,
  accent: group.accent,
  items: group.items.map((item) => ({
    id: item.id,
    section: item.section,
    label: item.label,
    tier: item.tier,
    icon: VIEW_ICONS[item.id],
    keywords: item.keywords,
  })),
}));

type CommandEntry = {
  id: string;
  label: string;
  group: string;
  keywords: string;
  shortcut?: string[];
};

export const AppShell = memo(function AppShell({
  activeView,
  activeInstance,
  instances,
  personas = [],
  activePersona,
  connected,
  refreshing = false,
  loggingOut = false,
  pendingCandidatesCount = 0,
  migrationNotice = '',
  onDismissMigrationNotice,
  onNavigate,
  onOpenChat,
  onInstanceChange,
  onRefresh,
  onLogout,
  children,
}: {
  activeView: ViewId;
  activeSection?: string;
  activeInstance?: AgentInstance;
  instances: AgentInstance[];
  personas?: Persona[];
  activePersona?: Persona;
  connected: boolean;
  refreshing?: boolean;
  loggingOut?: boolean;
  pendingCandidatesCount?: number;
  migrationNotice?: string;
  onDismissMigrationNotice?: () => void;
  onNavigate: Navigate;
  onOpenChat?: () => void;
  onInstanceChange: (id: string) => void;
  onRefresh: () => void;
  onLogout: () => void;
  children: ReactNode;
}) {
  const [search, setSearch] = useState('');
  const [proMode, setProMode] = useState<boolean>(readConsoleProMode);
  const [commandOpen, setCommandOpen] = useState(false);
  const [commandQuery, setCommandQuery] = useState('');
  const [commandIndex, setCommandIndex] = useState(0);
  const [shortcutsOpen, setShortcutsOpen] = useState(false);
  const [mobileNavOpen, setMobileNavOpen] = useState(false);
  const [headerCondensed, setHeaderCondensed] = useState(false);

  const toggleProMode = (next?: boolean) => {
    setProMode((prev) => {
      const value = typeof next === 'boolean' ? next : !prev;
      saveConsoleProMode(value);
      return value;
    });
  };
  const workspaceRef = useRef<HTMLElement | null>(null);
  const searchInputRef = useRef<HTMLInputElement | null>(null);
  const commandInputRef = useRef<HTMLInputElement | null>(null);
  const mobileDockRef = useRef<HTMLElement | null>(null);
  const scrollRestorerRef = useRef<ReturnType<typeof createScrollRestoration> | null>(null);
  const prevViewRef = useRef<ViewId>(activeView);
  const {
    isDark,
    mode,
    design,
    palette,
    pack,
    fontId,
    fontSize,
    densityId,
    setMode,
    setDesign,
    setPalette,
    setFont,
    setFontSize,
    setDensity,
    applyBundle,
    resetAppearance,
    toggleColorScheme,
  } = useUiTheme();

  if (!scrollRestorerRef.current) {
    scrollRestorerRef.current = createScrollRestoration({ storageKey: 'erdai:admin-scroll:v1' });
  }

  useEffect(() => {
    if (!mobileNavOpen) return undefined;
    const onEsc = (ev: KeyboardEvent) => {
      if (ev.key === 'Escape') setMobileNavOpen(false);
    };
    window.addEventListener('keydown', onEsc);
    return () => window.removeEventListener('keydown', onEsc);
  }, [mobileNavOpen]);

  useEffect(() => {
    const el = workspaceRef.current;
    const restorer = scrollRestorerRef.current;
    if (!el || !restorer) return;
    if (prevViewRef.current !== activeView) {
      restorer.save(prevViewRef.current, el);
      prevViewRef.current = activeView;
    }
    const restored = restorer.restore(activeView, el);
    if (!restored) {
      el.scrollTo({ top: 0 });
    }
  }, [activeView]);

  useEffect(() => {
    const el = workspaceRef.current;
    const restorer = scrollRestorerRef.current;
    if (!el || !restorer) return undefined;
    let raf = 0;
    const onScroll = () => {
      if (raf) return;
      raf = window.requestAnimationFrame(() => {
        raf = 0;
        restorer.save(activeView, el);
        setHeaderCondensed((prev) => {
          const next = el.scrollTop > 24;
          return prev === next ? prev : next;
        });
      });
    };
    setHeaderCondensed(el.scrollTop > 24);
    el.addEventListener('scroll', onScroll, { passive: true });
    return () => {
      if (raf) window.cancelAnimationFrame(raf);
      el.removeEventListener('scroll', onScroll);
    };
  }, [activeView]);

  useEffect(() => {
    const dock = mobileDockRef.current;
    if (!dock) return undefined;
    const roving = createRovingTabindex(dock, {
      itemSelector: 'button',
      orientation: 'horizontal',
      loop: true,
    });
    roving.sync(0);
    return () => roving.destroy();
  }, []);
  const desktopMode = isDesktopQueryOrRuntime();
  const instanceMenuItems = useMemo<UiMenuItem[]>(
    () =>
      instances.map((instance) => ({
        id: instance.id,
        label: `${instance.id === activeInstance?.id ? '✓ ' : ''}${instance.displayName || instance.id}`,
      })),
    [activeInstance?.id, instances],
  );

  useEffect(() => {
    const onKeyDown = (ev: KeyboardEvent) => {
      if (ev.isComposing || ev.keyCode === 229) return;
      if ((ev.ctrlKey || ev.metaKey) && ev.key.toLowerCase() === 'k') {
        ev.preventDefault();
        setCommandOpen((open) => !open);
      } else if ((ev.ctrlKey || ev.metaKey) && ev.key === '/') {
        ev.preventDefault();
        setShortcutsOpen((open) => !open);
      } else if (
        ev.key === '/' &&
        !ev.ctrlKey &&
        !ev.metaKey &&
        !ev.altKey &&
        !commandOpen &&
        !shortcutsOpen &&
        !isEditableKeyboardTarget(ev.target) &&
        !document.querySelector('[role="dialog"], dialog[open]')
      ) {
        const input = searchInputRef.current;
        if (input) {
          ev.preventDefault();
          input.focus();
          input.select();
        }
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [commandOpen, shortcutsOpen]);

  useEffect(() => {
    if (!commandOpen) return;
    setCommandQuery('');
    setCommandIndex(0);
    const id = window.setTimeout(() => {
      commandInputRef.current?.focus();
    }, 35);
    return () => window.clearTimeout(id);
  }, [commandOpen]);

  const commandEntries = useMemo<CommandEntry[]>(() => {
    const list: CommandEntry[] = [];
    if (onOpenChat) {
      list.push({ id: 'action:chat', group: '常用意图', label: '返回陪伴对话', keywords: 'chat companion 对话 陪聊 返回' });
    }
    if (activePersona?.name || activePersona?.id) {
      const pName = activePersona.name || activePersona.id;
      list.push(
        { id: 'nav:roles:appearance', group: '常用意图', label: `定制「${pName}」外观与场景`, keywords: 'appearance avatar look 形象 外观 换肤 场景' },
        { id: 'nav:roles:voice', group: '常用意图', label: `配置「${pName}」声线与试听`, keywords: 'voice tts audio 声音 音色 朗读 试听' },
        { id: 'nav:memories:relationships', group: '常用意图', label: `查看「${pName}」关系与记忆`, keywords: 'memory relationship 记忆 关系 亲密度' },
      );
    }
    list.push(
      { id: 'action:refresh', group: '常用意图', label: '刷新控制台数据', keywords: 'refresh reload sync 刷新 重载 同步' },
      { id: 'action:undo', group: '常用意图', label: '撤销上次操作', keywords: 'undo rollback revert 撤销 撤回 恢复', shortcut: ['Ctrl', 'Z'] },
      { id: 'action:toggle-pro', group: '常用意图', label: proMode ? '切回精简 6 页菜单' : '展开全部 10 页专业功能', keywords: 'pro mode menu 专业 完整 精简 菜单' },
      { id: 'action:shortcuts', group: '常用意图', label: '查看键盘快捷键', keywords: 'shortcut hotkey kbd 快捷键 键位 帮助', shortcut: ['Ctrl', '/'] },
      { id: 'action:toggle-theme', group: '外观风格', label: isDark ? '切换为浅色主题' : '切换为暗色主题', keywords: 'theme dark light mode 明暗 浅色 暗色 深色 主题' },
      ...DEFAULT_BUNDLES.map((bundle) => ({
        id: `bundle:${bundle.id}`,
        group: '外观风格',
        label: `套用风格 · ${bundle.label}`,
        keywords: `style bundle theme preset ${bundle.id} ${bundle.label} 风格 外观 主题 皮肤`,
      })),
      ...CONSOLE_NAV_GROUPS.flatMap((group) =>
        group.items.flatMap((item) => [
          {
            id: `nav:${item.id}:${item.section || ''}`,
            group: group.label,
            label: `${item.label}${item.tier === 'pro' ? ' · 专业' : ''}`,
            keywords: `${group.label} ${item.label} ${item.keywords || ''} ${item.id}`,
          },
          ...item.tabs.map((tab) => ({
            id: `nav:${item.id}:${tab.id}`,
            group: group.label,
            label: `${item.label} → ${tab.label}`,
            keywords: `${group.label} ${item.label} ${tab.label} ${tab.keywords || ''} ${item.id} ${tab.id}`,
          })),
        ]),
      ),
      ...personas.slice(0, 16).map((persona) => ({
        id: `persona:${persona.id}`,
        group: '角色与实例',
        label: `角色 · ${persona.name || persona.id}`,
        keywords: `persona role character ${persona.name || ''} ${persona.id} 角色 人设`,
      })),
      ...instances.slice(0, 12).map((inst) => ({
        id: `instance:${inst.id}`,
        group: '角色与实例',
        label: `智能体 · ${inst.displayName || inst.id}（${inst.enabled === false ? '已停用' : '运行中'}）`,
        keywords: `instance bot agent ${inst.displayName || ''} ${inst.id} 智能体 机器人 实例`,
      })),
    );
    return list;
  }, [activePersona?.id, activePersona?.name, instances, isDark, onOpenChat, personas, proMode]);

  const filteredCommands = useMemo(() => {
    const q = commandQuery.trim();
    if (!q) return commandEntries.slice(0, 28);
    const ql = q.toLowerCase();
    return commandEntries
      .map((entry) => {
        const hay = `${entry.label} ${entry.keywords} ${entry.group}`;
        const exact = hay.toLowerCase().includes(ql) ? 2 : 0;
        const fuzzy = scoreFuzzyMatch(q, hay);
        return { entry, score: exact + fuzzy };
      })
      .filter((row) => row.score > 0.25)
      .sort((a, b) => b.score - a.score)
      .slice(0, 24)
      .map((row) => row.entry);
  }, [commandEntries, commandQuery]);

  const commandSuggestions = useMemo(() => {
    if (!commandQuery.trim() || filteredCommands.length > 0) return [];
    const fuzzy = findZeroResultSuggestions(commandQuery.trim(), commandEntries, {
      limit: 4,
      getText: (entry) => `${entry.label} ${entry.keywords}`,
    });
    return fuzzy.length ? fuzzy : commandEntries.slice(0, 4);
  }, [commandEntries, commandQuery, filteredCommands.length]);

  useEffect(() => {
    setCommandIndex(0);
  }, [commandQuery, commandOpen]);

  const handleCommandSelect = (id: string) => {
    setCommandOpen(false);
    if (id === 'action:chat') {
      onOpenChat?.();
      return;
    }
    if (id === 'action:toggle-pro') {
      toggleProMode();
      return;
    }
    if (id === 'action:toggle-theme') {
      toggleColorScheme();
      return;
    }
    if (id === 'action:refresh') {
      onRefresh();
      return;
    }
    if (id === 'action:shortcuts') {
      setShortcutsOpen(true);
      return;
    }
    if (id === 'action:undo') {
      if (hasPendingUndo()) triggerLatestUndo();
      return;
    }
    if (id.startsWith('bundle:')) {
      const bundleId = id.slice('bundle:'.length);
      const bundle = DEFAULT_BUNDLES.find((b) => b.id === bundleId);
      if (bundle) applyBundle(bundle);
      return;
    }
    if (id.startsWith('persona:')) {
      onNavigate('roles', 'cards');
      setMobileNavOpen(false);
      return;
    }
    if (id.startsWith('instance:')) {
      const instId = id.slice('instance:'.length);
      if (instId) onInstanceChange(instId);
      onNavigate('runtime', 'instances');
      setMobileNavOpen(false);
      return;
    }
    if (id.startsWith('nav:')) {
      const [, view, section] = id.split(':');
      if (view) {
        onNavigate(view as ViewId, section || undefined);
        setMobileNavOpen(false);
      }
    }
  };

  const matchesActive = (item: NavGroup['items'][number]) => item.id === activeView;
  const activeGroup = navGroups.find((group) => group.items.some(matchesActive)) || navGroups[0];
  const activeItem = activeGroup.items.find(matchesActive) || activeGroup.items[0];
  const isViewingHiddenProPage = !proMode && VIEW_TIERS[activeView] === 'pro';
  const query = search.trim().toLowerCase();

  const filteredGroups = useMemo(
    () =>
      navGroups
        .map((group) => ({
          ...group,
          items: group.items.filter((item) => {
            // When user types a search filter, search across all 10 pages so pro features remain discoverable.
            if (!query && !proMode && item.tier === 'pro') {
              return false;
            }
            return !query || `${item.label} ${item.keywords || ''} ${group.label}`.toLowerCase().includes(query);
          }),
        }))
        .filter((group) => group.items.length > 0),
    [proMode, query],
  );

  const allNavItems = useMemo(() => navGroups.flatMap((group) => group.items), []);
  const navSuggestions = useMemo(() => {
    if (!query || filteredGroups.length > 0) return [];
    const fuzzy = findZeroResultSuggestions(query, allNavItems, {
      limit: 3,
      getText: (item) => `${item.label} ${item.keywords || ''}`,
    });
    if (fuzzy.length > 0) return fuzzy;
    return allNavItems.filter((item) => item.id === 'models' || item.id === 'system' || item.id === 'runtime').slice(0, 3);
  }, [allNavItems, filteredGroups.length, query]);

  return (
    <div className="admin-shell">
      <a className="erdai-skip-link" href="#admin-main-workspace">跳至工作区正文</a>
      <header
        className={`admin-topbar${desktopMode ? ' is-desktop-drag' : ''}${headerCondensed ? ' is-condensed' : ''}`}
        onDoubleClick={(event) => {
          if (!desktopMode) return;
          if ((event.target as HTMLElement)?.closest('button,select,input,a,[role="button"]')) return;
          void toggleMaximiseDesktopWindow();
        }}
      >
        <div className="admin-topbar-left">
          {onOpenChat ? (
            <button
              type="button"
              className="admin-back-pill"
              onClick={onOpenChat}
              title="返回 Nisoo 陪伴界面"
            >
              <ArrowLeft size={14} />
              <span>返回陪伴</span>
            </button>
          ) : null}
          <div className="admin-brand">
            <NisooBrandMark size={24} title="Nisoo 控制台" />
            <strong>Nisoo</strong>
            <UiBadge tone="neutral" className="admin-brand-badge">控制台</UiBadge>
          </div>
        </div>

        <div className="admin-topbar-center">
          <div className="admin-instance-pill">
            <span className="admin-instance-label">智能体</span>
            {instances.length ? (
              <UiDropdownMenu
                label="选择机器人"
                items={instanceMenuItems}
                onSelect={onInstanceChange}
                trigger={
                  <button
                    type="button"
                    className="admin-dropdown-btn"
                    aria-label="选择机器人"
                    title={activeInstance?.displayName || activeInstance?.id || '选择机器人'}
                  >
                    <span>{activeInstance?.displayName || activeInstance?.id || '未选择'}</span>
                    <ChevronDown size={13} aria-hidden="true" />
                  </button>
                }
              />
            ) : (
              <strong className="admin-instance-empty">尚未添加</strong>
            )}
            <span className="admin-instance-sep" aria-hidden="true" />
            <button
              type="button"
              className="admin-instance-persona is-clickable"
              title="点击前往角色工坊管理当前值班角色"
              onClick={() => onNavigate('roles', 'cards')}
            >
              {activePersona?.name || activePersona?.id || '未选择角色'}
            </button>
          </div>
        </div>

        <div className="admin-topbar-right">
          <button
            type="button"
            className="admin-cmd-trigger"
            onClick={() => setCommandOpen(true)}
            title="快捷命令 (Ctrl+K)"
            aria-label="打开全局快捷命令面板"
          >
            <Search size={13} aria-hidden="true" />
            <span>快捷命令</span>
            <UiShortcutKey keys={['Ctrl', 'K']} />
          </button>

          <UiTooltip text={isDark ? '切换为浅色主题' : '切换为暗色主题'} side="bottom">
            <button
              type="button"
              className="admin-icon-btn"
              onClick={toggleColorScheme}
              aria-label={isDark ? '切换为浅色主题' : '切换为暗色主题'}
              aria-pressed={isDark}
            >
              {isDark ? <Sun size={15} /> : <Moon size={15} />}
            </button>
          </UiTooltip>

          <div className="admin-theme-wrap">
            <UiAppearancePicker
              mode={mode}
              design={design}
              palette={palette}
              pack={pack}
              font={fontId}
              fontSize={fontSize}
              density={densityId}
              adaptivePreview
              showMoreBundles
              showReset
              align="end"
              onModeChange={setMode}
              onBundleSelect={applyBundle}
              onDesignChange={setDesign}
              onPaletteChange={setPalette}
              onFontChange={setFont}
              onFontSizeChange={setFontSize}
              onDensityChange={setDensity}
              onReset={resetAppearance}
              trigger={
                <button
                  type="button"
                  className="admin-dropdown-btn is-theme"
                  aria-label="外观与主题设置"
                  title="外观与主题设置"
                >
                  <Palette size={13} aria-hidden="true" />
                  <span>外观</span>
                  <ChevronDown size={12} aria-hidden="true" />
                </button>
              }
            />
          </div>

          <span
            className={`admin-conn-pill ${connected ? 'is-online' : 'is-offline'}`}
            title={connected ? '管理引擎连接正常' : '连接异常，请刷新重试'}
          >
            <StatusDot tone={connected ? 'ok' : 'bad'} />
            <span>{connected ? '已连接' : '连接异常'}</span>
          </span>

          <UiTooltip text="刷新管理数据" side="bottom">
            <button
              type="button"
              className="admin-icon-btn"
              onClick={onRefresh}
              disabled={refreshing || loggingOut}
              aria-label="刷新数据"
            >
              <RefreshCw size={15} className={refreshing ? 'spin' : ''} />
            </button>
          </UiTooltip>

          <UiTooltip text={loggingOut ? '正在退出…' : '退出登录'} side="bottom">
            <button
              type="button"
              className="admin-icon-btn"
              onClick={onLogout}
              disabled={loggingOut || refreshing}
              aria-label="退出登录"
            >
              <LogOut size={15} />
            </button>
          </UiTooltip>

          {desktopMode ? <DesktopWindowControls /> : null}
        </div>
      </header>

      <div className="admin-body">
        {mobileNavOpen ? (
          <div
            className="admin-mobile-backdrop"
            aria-hidden="true"
            onClick={() => setMobileNavOpen(false)}
          />
        ) : null}

        <div className="admin-mobile-bar">
          <button
            className="admin-mobile-toggle"
            type="button"
            onClick={() => setMobileNavOpen((open) => !open)}
            aria-expanded={mobileNavOpen}
            aria-controls="admin-navigation"
          >
            <Menu size={16} />
            <span className="admin-mobile-current">{activeGroup.label} · {activeItem.label}</span>
            <ChevronDown size={15} />
          </button>
        </div>

        <aside className={`admin-sidebar ${mobileNavOpen ? 'is-mobile-open' : ''}`}>
          <div className="admin-drawer-mobile-head">
            <div className="admin-brand">
              <NisooBrandMark size={22} title="Nisoo 控制台" />
              <strong>功能导航</strong>
            </div>
            <button
              type="button"
              className="admin-icon-btn"
              aria-label="关闭导航菜单"
              onClick={() => setMobileNavOpen(false)}
            >
              <X size={16} />
            </button>
          </div>

          <label className="admin-nav-search">
            <Search size={14} aria-hidden="true" />
            <input
              ref={searchInputRef}
              type="search"
              value={search}
              onChange={(event) => setSearch(event.target.value)}
              onKeyDown={(event) => {
                if (event.nativeEvent.isComposing || event.keyCode === 229) return;
                if (event.key === 'Enter') {
                  const first = filteredGroups[0]?.items[0];
                  if (first) {
                    event.preventDefault();
                    onNavigate(first.id, first.section);
                    setMobileNavOpen(false);
                    setSearch('');
                  }
                } else if (event.key === 'Escape' && search) {
                  event.preventDefault();
                  setSearch('');
                }
              }}
              placeholder="筛选功能 (/)"
              aria-label="查找功能"
            />
            {search ? (
              <button
                type="button"
                className="admin-nav-clear"
                aria-label="清空筛选"
                onClick={() => setSearch('')}
              >
                <X size={13} />
              </button>
            ) : (
              <UiShortcutKey keys={['/']} />
            )}
          </label>

          <nav className="admin-nav" id="admin-navigation" aria-label="管理后台导航">
            {filteredGroups.map((group) => (
              <div className={`admin-nav-group is-accent-${group.accent}`} key={group.id}>
                <div className="admin-nav-group-label">{group.label}</div>
                <div className="admin-nav-items">
                  {group.items.map((item) => {
                    const Icon = item.icon;
                    const active = matchesActive(item);
                    const showPending = item.id === 'tools' && pendingCandidatesCount > 0;
                    return (
                      <button
                        className={`admin-nav-item ${active ? 'is-active' : ''}`}
                        key={`${item.id}-${item.section || ''}`}
                        type="button"
                        aria-current={active ? 'page' : undefined}
                        onClick={() => {
                          onNavigate(item.id, item.section);
                          setMobileNavOpen(false);
                          setSearch('');
                        }}
                      >
                        <Icon size={15} className="admin-nav-icon" />
                        <span className="admin-nav-text">{item.label}</span>
                        {showPending ? (
                          <span className="admin-nav-badge tabular-nums" aria-hidden="true" title={`待审候选知识 ${pendingCandidatesCount} 条`}>
                            {pendingCandidatesCount > 99 ? '99+' : pendingCandidatesCount}
                          </span>
                        ) : item.id === 'roles' && personas.length > 0 ? (
                          <span className="admin-nav-count tabular-nums" aria-hidden="true">{personas.length}</span>
                        ) : item.id === 'runtime' && instances.length > 0 ? (
                          <span className="admin-nav-count tabular-nums" aria-hidden="true">{instances.length}</span>
                        ) : null}
                      </button>
                    );
                  })}
                </div>
              </div>
            ))}
            {!filteredGroups.length ? (
              <div className="admin-nav-empty" role="status">
                <UiEmptyState
                  illustration="search"
                  className="admin-nav-empty-state"
                  title={`未找到“${search}”`}
                  description="试试以下常用入口"
                >
                  <div className="admin-nav-rescue-actions">
                    {navSuggestions.map((item) => (
                      <button
                        key={`rescue-${item.id}`}
                        type="button"
                        className="admin-nav-rescue-chip"
                        onClick={() => {
                          onNavigate(item.id, item.section);
                          setMobileNavOpen(false);
                          setSearch('');
                        }}
                      >
                        {item.label}
                      </button>
                    ))}
                    <button
                      type="button"
                      className="admin-nav-rescue-chip is-clear"
                      onClick={() => setSearch('')}
                    >
                      清空筛选
                    </button>
                  </div>
                </UiEmptyState>
              </div>
            ) : null}
          </nav>

          <div className="admin-sidebar-footer" style={{ flexDirection: 'column', alignItems: 'stretch', gap: 10 }}>
            {/* 参考 Splice 底部 24 小时微型柱状健康遥测卡 */}
            <div className="nisoo-console-telemetry" aria-label="最近 24 小时运行状态">
              <div className="nisoo-console-telemetry-head">
                <span className="nisoo-console-telemetry-label">最近 24 小时</span>
                <span className="nisoo-console-telemetry-state">
                  <StatusDot tone={connected ? 'ok' : 'bad'} />
                  <span>{connected ? '运行正常' : '连接断开'}</span>
                </span>
              </div>
              <div className="nisoo-console-sparkbars" aria-hidden="true">
                {[22, 18, 16, 14, 24, 34, 48, 62, 74, 88, 92, 82, 78, 64, 72, 84, 96, 86, 70, 58, 44, 36, 28, 20].map((pct, idx) => (
                  <span
                    key={idx}
                    className={`nisoo-console-sparkbar${idx === 12 ? ' is-peak' : ''}${!connected ? ' is-offline' : ''}`}
                    style={{ height: `${connected ? pct : Math.max(14, Math.round(pct * 0.35))}%` }}
                  />
                ))}
              </div>
              <div className="nisoo-console-sparkaxis tabular-nums" aria-hidden="true">
                <span>00</span>
                <span>06</span>
                <span>12</span>
                <span>18</span>
                <span>23</span>
              </div>
              <div className="nisoo-console-telemetry-meta tabular-nums">
                <span>{personas.length} 角色 · {instances.length} 实例</span>
                <span>{pendingCandidatesCount > 0 ? `${pendingCandidatesCount} 待审` : '0 异常'}</span>
              </div>
            </div>

            <button
              type="button"
              className={`admin-nav-item nisoo-pro-toggle-row ${proMode ? 'is-active' : ''}`}
              style={{ width: '100%', justifyContent: 'space-between', padding: '7px 10px' }}
              aria-pressed={proMode}
              onClick={() => toggleProMode()}
              title={proMode ? '当前展示全部 10 页；点击切回精简 6 核心页' : '当前为精简 6 核心页；点击展开素材/工具/安全/运营全部 10 页'}
            >
              <span style={{ display: 'inline-flex', alignItems: 'center', gap: 7 }}>
                <SlidersHorizontal size={14} aria-hidden="true" />
                <span>显示专业功能</span>
              </span>
              <span className={`nisoo-fake-switch${proMode ? ' is-on' : ''}`} aria-hidden="true">
                <span className="nisoo-fake-switch-thumb" />
              </span>
            </button>
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8 }}>
              <div className="admin-sidebar-status">
                <strong style={{ fontSize: 12 }}>{activePersona?.name || 'Nisoo'}</strong>
                <span style={{ fontSize: 11, opacity: 0.72 }}>{proMode ? '10 页完整' : '6 页精简'}</span>
              </div>
              <button
                type="button"
                className="admin-sidebar-chat-btn"
                onClick={() => setShortcutsOpen(true)}
                title="查看 Nisoo 控制台键盘快捷键 (Ctrl+/)"
              >
                <span>快捷键</span>
              </button>
            </div>
          </div>
        </aside>

        <main className="admin-workspace" id="admin-main-workspace" ref={workspaceRef}>
          <div className="admin-workspace-inner">
            {activeView !== 'overview' ? (
              <nav className="admin-breadcrumb" aria-label="当前位置">
                <button type="button" className="admin-breadcrumb-link" onClick={() => onNavigate('overview')}>
                  总览
                </button>
                <span className="admin-breadcrumb-sep" aria-hidden="true">/</span>
                <span>{activeGroup.label}</span>
                <span className="admin-breadcrumb-sep" aria-hidden="true">/</span>
                <strong>{activeItem.label}</strong>
              </nav>
            ) : null}
            {migrationNotice ? (
              <div className="module-notice" role="status" style={{ marginBottom: 12 }}>
                <span>{migrationNotice}（旧链接已自动重定向）</span>
                {onDismissMigrationNotice ? (
                  <button type="button" onClick={onDismissMigrationNotice} aria-label="关闭迁移提示">
                    <X size={14} />
                  </button>
                ) : null}
              </div>
            ) : null}
            {isViewingHiddenProPage ? (
              <div className="module-notice" role="status" style={{ marginBottom: 12, justifyContent: 'space-between' }}>
                <span>你正在查看专业层页面「{activeItem.label}」，当前侧栏仅显示 6 个核心页。</span>
                <button
                  type="button"
                  className="admin-nav-rescue-chip"
                  onClick={() => toggleProMode(true)}
                >
                  展开全部 10 页
                </button>
              </div>
            ) : null}
            {children}
          </div>
        </main>
      </div>

      <nav ref={mobileDockRef} className="admin-mobile-dock" aria-label="移动端快捷导航">
        {[
          { id: 'overview' as ViewId, label: '总览', icon: LayoutDashboard },
          { id: 'roles' as ViewId, section: 'cards', label: '角色', icon: Bot },
          { id: 'memories' as ViewId, section: 'relationships', label: '记忆', icon: Database },
          { id: 'runtime' as ViewId, section: 'instances', label: '渠道', icon: Cable },
          { id: 'models' as ViewId, section: 'connections', label: '模型', icon: Cpu },
        ].map((item) => {
          const Icon = item.icon;
          const isCurrent = activeView === item.id;
          return (
            <button
              key={item.id}
              type="button"
              className={`admin-mobile-dock-btn ${isCurrent ? 'is-active' : ''}`}
              aria-current={isCurrent ? 'page' : undefined}
              onClick={() => {
                onNavigate(item.id, item.section);
                setMobileNavOpen(false);
              }}
            >
              <Icon size={17} />
              <span>{item.label}</span>
            </button>
          );
        })}
        <button
          type="button"
          className={`admin-mobile-dock-btn ${mobileNavOpen ? 'is-active' : ''}`}
          aria-expanded={mobileNavOpen}
          onClick={() => setMobileNavOpen((open) => !open)}
        >
          <Menu size={17} />
          <span>全部</span>
        </button>
      </nav>

      <UiDialog
        open={commandOpen}
        onOpenChange={setCommandOpen}
        title="快捷命令"
        description=""
        className="admin-command-dialog"
      >
        <input
          ref={commandInputRef}
          type="search"
          className="ui-input"
          aria-label="搜索命令"
          placeholder="输入意图、模块或风格，如：路由 / 黑金 / 刷新…"
          value={commandQuery}
          onChange={(ev) => setCommandQuery(ev.target.value)}
          onKeyDown={(ev) => {
            if (ev.nativeEvent.isComposing || ev.keyCode === 229) return;
            if (!filteredCommands.length) return;
            if (ev.key === 'ArrowDown') {
              ev.preventDefault();
              setCommandIndex((prev) => (prev + 1) % filteredCommands.length);
            } else if (ev.key === 'ArrowUp') {
              ev.preventDefault();
              setCommandIndex((prev) => (prev - 1 + filteredCommands.length) % filteredCommands.length);
            } else if (ev.key === 'Enter') {
              ev.preventDefault();
              const picked = filteredCommands[commandIndex] || filteredCommands[0];
              if (picked) handleCommandSelect(picked.id);
            }
          }}
        />
        {filteredCommands.length ? (
          <div className="ui-command-list" role="listbox" aria-label="命令结果">
            {filteredCommands.map((entry, idx) => {
              const prevGroup = idx > 0 ? filteredCommands[idx - 1].group : '';
              return (
                <div key={entry.id}>
                  {entry.group !== prevGroup ? (
                    <div className="admin-command-group-label" aria-hidden="true">{entry.group}</div>
                  ) : null}
                  <button
                    type="button"
                    role="option"
                    aria-selected={commandIndex === idx}
                    data-highlighted={commandIndex === idx || undefined}
                    className="ui-menu-item"
                    onMouseEnter={() => setCommandIndex(idx)}
                    onClick={() => handleCommandSelect(entry.id)}
                  >
                    <span>{entry.label}</span>
                    {entry.shortcut ? <UiShortcutKey keys={entry.shortcut} /> : null}
                  </button>
                </div>
              );
            })}
          </div>
        ) : (
          <UiEmptyState
            illustration="search"
            className="admin-command-empty"
            title={`没有匹配“${commandQuery}”的命令`}
            description="可直接执行以下推荐动作"
          >
            <div className="admin-nav-rescue-actions">
              {commandSuggestions.map((entry) => (
                <button
                  key={`cmd-sug-${entry.id}`}
                  type="button"
                  className="admin-nav-rescue-chip"
                  onClick={() => handleCommandSelect(entry.id)}
                >
                  {entry.label}
                </button>
              ))}
              <button
                type="button"
                className="admin-nav-rescue-chip is-clear"
                onClick={() => {
                  setCommandQuery('');
                  commandInputRef.current?.focus();
                }}
              >
                清空筛选
              </button>
            </div>
          </UiEmptyState>
        )}
      </UiDialog>

      <UiShortcutHelpDialog
        open={shortcutsOpen}
        onOpenChange={setShortcutsOpen}
        title="控制中心快捷键"
        bindings={[
          { action: '打开全局快捷命令中心', keys: ['Ctrl', 'K'] },
          { action: '聚焦左侧功能筛选', keys: ['/'] },
          { action: '撤销上次可逆操作', keys: ['Ctrl', 'Z'] },
          { action: '在配置编辑器中保存', keys: ['Ctrl', 'S'] },
          { action: '关闭顶层弹窗或清空筛选', keys: ['Esc'] },
          { action: '打开 / 关闭快捷键列表', keys: ['Ctrl', '/'] },
        ]}
      />
    </div>
  );
});
