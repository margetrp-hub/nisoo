import { enableAutoHideScrollbars } from '@ai-design-system/effects';
import { UiTheme, UiToastProvider } from '@ai-design-system/react';
import { Suspense, lazy, useCallback, useEffect, useMemo, useState } from 'react';
import { createRoot } from 'react-dom/client';
import { LoaderCircle, RefreshCw, TriangleAlert } from 'lucide-react';
import type { ViewId } from './components/AppShell';
import { DesktopWindowControls } from './components/DesktopWindowControls';
import { WorkspaceErrorBoundary } from './components/WorkspaceErrorBoundary';
import { Button } from './components/ui';
import {
  ApiError,
  getSession,
  isNativeCapacitorApp,
  loadDashboard,
  logout,
  type DashboardData,
} from './lib/api';
import { isDesktopQueryOrRuntime } from './lib/desktopBridge';
import { initializeUiTheme, useUiTheme } from './theme';
import './styles.css';
import './theme-tokens.css';
import './theme-ohlao.css';
import './theme-muse.css';
import '@ai-design-system/react/tokens.css';
import '@ai-design-system/react/core.css';
import '@ai-design-system/react/languages.css';
import './admin-console-bootstrap.css';
import './styles/breath-indicators.css';
import './styles/prd-v17.css';

const AppShell = lazy(() => import('./components/AppShell').then((m) => ({ default: m.AppShell })));
const LoginScreen = lazy(() => import('./components/LoginScreen').then((m) => ({ default: m.LoginScreen })));
const AssistantChatPage = lazy(() => import('./pages/AssistantChatPage').then((m) => ({ default: m.AssistantChatPage })));
const OverviewPage = lazy(() => import('./pages/OverviewPage').then((m) => ({ default: m.OverviewPage })));
const ModulePage = lazy(() => import('./pages/ModulePage').then((m) => ({ default: m.ModulePage })));

import {
  VIEW_TITLES,
  extractControlPathView,
  resolveViewAndSection,
  type ResolvedConsoleLocation,
} from './lib/consoleNav';

initializeUiTheme();
if (typeof document !== 'undefined') {
  enableAutoHideScrollbars({ idleMs: 850 });
  if (isDesktopQueryOrRuntime()) {
    void fetch('/__desktop/mark-ui-ready', { method: 'POST' }).catch(() => {});
  }
}

function readInitialAdminLocation(): ResolvedConsoleLocation {
  if (typeof window === 'undefined') return { view: 'overview' };
  const params = new URLSearchParams(window.location.search);
  const pathView = extractControlPathView(window.location.pathname);
  const urlView = pathView || params.get('view');
  const urlSection = params.get('section');
  if (urlView) return resolveViewAndSection(urlView, urlSection);
  try {
    const saved = window.sessionStorage.getItem('erdai.admin.lastView');
    if (saved) {
      const parsed = JSON.parse(saved) as { view?: string; section?: string };
      return resolveViewAndSection(parsed.view, parsed.section);
    }
  } catch {
    // ignore storage errors
  }
  return { view: 'overview' };
}

function buildAdminUrl(view: ViewId, section?: string): string {
  const params = new URLSearchParams();
  if (isDesktopQueryOrRuntime()) params.set('desktop', '1');
  if (section) params.set('section', section);
  const query = params.toString();
  const basePath = view === 'overview' ? '/control' : `/control/${encodeURIComponent(view)}`;
  return query ? `${basePath}?${query}` : basePath;
}

function shouldStartInChatMode(): boolean {
  if (typeof window === 'undefined') return true;
  const params = new URLSearchParams(window.location.search);
  if (params.get('admin') === '1' || extractControlPathView(window.location.pathname) !== null) {
    return false;
  }
  if (window.location.pathname.startsWith('/chat') || isDesktopQueryOrRuntime()) {
    return true;
  }
  try {
    return window.localStorage.getItem('erdai.ui.defaultEntry') !== 'admin';
  } catch {
    return true;
  }
}

function App() {
  const { designSystemTheme: dsTheme } = useUiTheme();
  const [authenticated, setAuthenticated] = useState<boolean | null>(null);
  const [data, setData] = useState<DashboardData | null>(null);
  const initialAdminLoc = useMemo(() => readInitialAdminLocation(), []);
  const [chatMode, setChatMode] = useState<boolean>(shouldStartInChatMode);
  const [activeView, setActiveView] = useState<ViewId>(initialAdminLoc.view);
  const [activeSection, setActiveSection] = useState<string | undefined>(initialAdminLoc.section);
  const [migrationNotice, setMigrationNotice] = useState<string>(initialAdminLoc.migratedFrom || '');
  const [activeInstanceId, setActiveInstanceId] = useState('');
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [logoutError, setLogoutError] = useState('');
  const [loggingOut, setLoggingOut] = useState(false);
  const [refreshNonce, setRefreshNonce] = useState(0);

  const refresh = useCallback(async () => {
    setLoading(true);
    setError('');
    try {
      setData(await loadDashboard());
      setAuthenticated(true);
    } catch (cause) {
      const message = cause instanceof Error ? cause.message : '管理数据加载失败';
      if (cause instanceof ApiError && cause.authRequired) {
        setAuthenticated(false);
        setData(null);
      } else {
        setError(message);
      }
    } finally {
      setLoading(false);
    }
  }, []);

  const checkSession = useCallback(() => {
    setLoading(true);
    setError('');
    return getSession()
      .then((isAuthenticated) => {
        setAuthenticated(isAuthenticated);
        if (isAuthenticated) {
          return refresh();
        }
        setLoading(false);
        return undefined;
      })
      .catch((cause) => {
        setError(cause instanceof Error ? cause.message : '暂时无法连接管理服务');
        setAuthenticated(null);
        setLoading(false);
      });
  }, [refresh]);

  useEffect(() => { void checkSession(); }, [checkSession]);

  useEffect(() => {
    const syncRoute = () => {
      const inChat = shouldStartInChatMode();
      setChatMode(inChat);
      if (!inChat) {
        const params = new URLSearchParams(window.location.search);
        const pathView = extractControlPathView(window.location.pathname);
        const loc = resolveViewAndSection(pathView || params.get('view'), params.get('section'));
        setActiveView(loc.view);
        setActiveSection(loc.section);
        setMigrationNotice(loc.migratedFrom || '');
      }
    };
    window.addEventListener('popstate', syncRoute);
    return () => window.removeEventListener('popstate', syncRoute);
  }, []);

  useEffect(() => {
    if (typeof document === 'undefined') return;
    document.title = chatMode ? 'Nisoo' : `${VIEW_TITLES[activeView] || '总览'} · Nisoo 控制台`;
  }, [activeView, chatMode]);

  const openChat = useCallback(() => {
    if (isDesktopQueryOrRuntime()) {
      window.history.pushState(null, '', '/?desktop=1');
    } else if (!window.location.pathname.startsWith('/chat') || window.location.search.includes('admin=1')) {
      window.history.pushState(null, '', '/chat');
    }
    setChatMode(true);
  }, []);

  const openAdmin = useCallback(() => {
    const targetUrl = buildAdminUrl(activeView, activeSection);
    if (`${window.location.pathname}${window.location.search}` !== targetUrl) {
      window.history.pushState(null, '', targetUrl);
    }
    setChatMode(false);
  }, [activeSection, activeView]);

  const navigate = useCallback((view: ViewId | string, section?: string) => {
    const resolved = resolveViewAndSection(String(view), section);
    setActiveView(resolved.view);
    setActiveSection(resolved.section);
    setMigrationNotice(resolved.migratedFrom || '');
    try {
      window.sessionStorage.setItem('erdai.admin.lastView', JSON.stringify({ view: resolved.view, section: resolved.section }));
    } catch {
      // ignore
    }
    const targetUrl = buildAdminUrl(resolved.view, resolved.section);
    if (`${window.location.pathname}${window.location.search}` !== targetUrl) {
      window.history.pushState(null, '', targetUrl);
    }
  }, []);

  const handleModuleTabChange = useCallback(
    (nextSection: string) => {
      setActiveSection(nextSection);
      try {
        window.sessionStorage.setItem('erdai.admin.lastView', JSON.stringify({ view: activeView, section: nextSection }));
      } catch {
        // ignore
      }
      const targetUrl = buildAdminUrl(activeView, nextSection);
      if (`${window.location.pathname}${window.location.search}` !== targetUrl) {
        window.history.replaceState(null, '', targetUrl);
      }
    },
    [activeView],
  );

  const activePersona = useMemo(
    () => {
      const instance = data?.agentInstances.items?.find((item) => item.id === activeInstanceId);
      const preferredId = data?.config.activePersonaId || (instance?.enabled === true ? instance.personaId : '') || instance?.personaId;
      return data?.personas.items?.find((persona) => persona.id === preferredId);
    },
    [activeInstanceId, data],
  );
  const activeInstance = useMemo(
    () => data?.agentInstances.items?.find((item) => item.id === activeInstanceId),
    [activeInstanceId, data],
  );
  const instances = data?.agentInstances.items || [];

  useEffect(() => {
    if (!instances.length) {
      setActiveInstanceId('');
      return;
    }
    setActiveInstanceId((current) => instances.some((item) => item.id === current) ? current : instances[0].id);
  }, [data]);
  const refreshAll = useCallback(async () => {
    setRefreshNonce((value) => value + 1);
    await refresh();
  }, [refresh]);

  const handleLogout = useCallback(async () => {
    setLoggingOut(true);
    setLogoutError('');
    try {
      await logout();
      setAuthenticated(false);
      setData(null);
    } catch (cause) {
      if (cause instanceof ApiError && cause.authRequired) {
        setAuthenticated(false);
        setData(null);
      } else {
        setLogoutError(`退出登录未完成，请重试。${cause instanceof Error ? cause.message : ''}`);
      }
    } finally {
      setLoggingOut(false);
    }
  }, []);

  const dismissMigrationNotice = useCallback(() => setMigrationNotice(''), []);

  if (authenticated === false) {
    return (
      <UiTheme theme={dsTheme} className="admin-ui-theme-root">
        <UiToastProvider label="系统通知">
          <Suspense fallback={<LoadingScreen />}>
            <LoginScreen onSuccess={() => { setAuthenticated(true); void refresh(); }} />
          </Suspense>
        </UiToastProvider>
      </UiTheme>
    );
  }

  if (loading && !data) {
    return (
      <UiTheme theme={dsTheme} className="admin-ui-theme-root">
        <LoadingScreen />
      </UiTheme>
    );
  }

  if (!data) {
    return (
      <UiTheme theme={dsTheme} className="admin-ui-theme-root">
        <UiToastProvider label="系统通知">
          <main className="loading-screen connection-recovery admin-loading-shell">
            <DesktopTopDragStrip />
            <div className="admin-recovery-card">
              <TriangleAlert size={32} />
              <strong>{isNativeCapacitorApp() ? '无法连接 Nisoo 服务' : '暂时无法打开管理后台'}</strong>
              <p role="alert">{error || '没有读取到管理数据，请重试。'}</p>
              <Button variant="primary" icon={<RefreshCw size={16} />} onClick={() => void checkSession()}>重新连接</Button>
              {isNativeCapacitorApp() && <Button variant="secondary" onClick={() => setAuthenticated(false)}>更改连接</Button>}
            </div>
          </main>
        </UiToastProvider>
      </UiTheme>
    );
  }

  if (chatMode) {
    return (
      <Suspense fallback={<UiTheme theme={dsTheme} className="admin-ui-theme-root"><LoadingScreen /></UiTheme>}>
        <AssistantChatPage
          data={data}
          activeInstanceId={activeInstanceId}
          onOpenAdmin={openAdmin}
          onLogout={handleLogout}
          onRefresh={refreshAll}
        />
      </Suspense>
    );
  }

  return (
    <UiTheme theme={dsTheme} className="admin-ui-theme-root">
      <UiToastProvider label="系统通知">
        <Suspense fallback={<LoadingScreen />}>
          <AppShell
            activeView={activeView}
            activeSection={activeSection}
            activeInstance={activeInstance}
            instances={instances}
            personas={data.personas.items || []}
            activePersona={activePersona}
            connected={!error}
            refreshing={loading}
            loggingOut={loggingOut}
            pendingCandidatesCount={Number(data.overview.counts?.knowledge_candidates || 0)}
            migrationNotice={migrationNotice}
            onDismissMigrationNotice={dismissMigrationNotice}
            onNavigate={navigate}
            onOpenChat={openChat}
            onInstanceChange={setActiveInstanceId}
            onRefresh={refreshAll}
            onLogout={handleLogout}
          >
            <Suspense fallback={<div className="admin-inline-loading"><LoaderCircle className="spin" size={18} /><span>正在切换模块…</span></div>}>
              {activeView === 'overview' ? (
                <OverviewPage data={data} activeInstanceId={activeInstanceId} onNavigate={navigate} onOpenChat={openChat} onRefresh={refreshAll} />
              ) : (
                <ModulePage
                  key={activeView}
                  view={activeView}
                  initialTab={activeSection}
                  onTabChange={handleModuleTabChange}
                  activeInstanceId={activeInstanceId}
                  activeInstanceName={activeInstance?.displayName || activeInstance?.id || ''}
                  activePersonaId={activePersona?.id || data.config.activePersonaId}
                  refreshKey={refreshNonce}
                  onRootRefresh={refreshAll}
                  onNavigate={navigate}
                />
              )}
            </Suspense>
            {error || logoutError ? <div className="toast-error" role="alert"><TriangleAlert size={16} /><span>{error ? `${error} · 当前显示上次读取的数据` : logoutError}</span>{error ? <Button onClick={refreshAll} disabled={loading}>重试</Button> : <Button onClick={() => setLogoutError('')}>知道了</Button>}</div> : null}
          </AppShell>
        </Suspense>
      </UiToastProvider>
    </UiTheme>
  );
}

function DesktopTopDragStrip() {
  if (!isDesktopQueryOrRuntime()) return null;
  return (
    <div className="desktop-top-drag-strip is-desktop-drag">
      <span className="desktop-top-drag-title">Nisoo</span>
      <DesktopWindowControls />
    </div>
  );
}

function LoadingScreen() {
  return (
    <main className="loading-screen admin-loading-shell">
      <DesktopTopDragStrip />
      <div className="admin-loading-card">
        <div className="loading-beacon" />
        <LoaderCircle className="spin" size={22} />
        <strong>正在打开 Nisoo</strong>
        <span>读取角色与运行状态</span>
      </div>
    </main>
  );
}

const appRoot = import.meta.hot?.data.appRoot || createRoot(document.getElementById('root')!);
if (import.meta.hot) import.meta.hot.data.appRoot = appRoot;
appRoot.render(
  <WorkspaceErrorBoundary>
    <App />
  </WorkspaceErrorBoundary>,
);

export default App;
