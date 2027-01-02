import { enableAutoHideScrollbars } from '@ai-design-system/effects';
import { UiTheme, UiToastProvider } from '@ai-design-system/react';
import { installDesktopNativeGuards } from '@ai-design-system/tokens/desktop-shell';
import { Suspense, lazy, useCallback, useEffect, useState, type ReactNode } from 'react';
import { createRoot } from 'react-dom/client';
import { RefreshCw, TriangleAlert } from 'lucide-react';
import { DesktopWindowControls } from './components/DesktopWindowControls';
import type { SettingsSectionId } from './components/NisooSettingsModal';
import { WorkspaceErrorBoundary } from './components/WorkspaceErrorBoundary';
import { Button, useGlobalUndoShortcut } from './components/ui';
import {
  ApiError,
  ensureAndroidStandaloneCore,
  getSession,
  isNativeCapacitorApp,
  loadDashboard,
  logout,
  type DashboardData,
} from './lib/api';
import {
  installDesktopPolishGuards,
  installTauriDragRegionShim,
  isDesktopQueryOrRuntime,
  markDesktopWindowReady,
  showDesktopWindowSystemMenu,
} from './lib/desktopBridge';
import { resolveLegacyControlRedirect } from './lib/legacyRouteRedirect';
import { initializeUiTheme, useUiTheme } from './theme';
import './styles/app-layers.css';

const LoginScreen = lazy(() => import('./components/LoginScreen').then((m) => ({ default: m.LoginScreen })));
const AssistantChatPage = lazy(() => import('./pages/AssistantChatPage').then((m) => ({ default: m.AssistantChatPage })));

initializeUiTheme();
if (typeof document !== 'undefined') {
  enableAutoHideScrollbars({ idleMs: 850 });
  if (isDesktopQueryOrRuntime()) {
    installDesktopNativeGuards(window);
    installTauriDragRegionShim();
    installDesktopPolishGuards();
  }
}

function readInitialSettingsSection(): SettingsSectionId | null {
  if (typeof window === 'undefined') return null;
  const target = resolveLegacyControlRedirect(window.location.pathname, window.location.search);
  if (target) {
    const cleanUrl = isDesktopQueryOrRuntime() ? '/?desktop=1' : '/chat';
    window.history.replaceState(null, '', cleanUrl);
  }
  return target;
}

function App() {
  const { designSystemTheme: dsTheme } = useUiTheme();
  const [authenticated, setAuthenticated] = useState<boolean | null>(null);
  const [data, setData] = useState<DashboardData | null>(null);
  const [initialSettingsSection, setInitialSettingsSection] = useState<SettingsSectionId | null>(readInitialSettingsSection);
  const [activeInstanceId, setActiveInstanceId] = useState('');
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');

  const refresh = useCallback(async () => {
    setLoading(true);
    setError('');
    try {
      setData(await loadDashboard());
      setAuthenticated(true);
    } catch (cause) {
      const message = cause instanceof Error ? cause.message : '数据加载失败';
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
    return ensureAndroidStandaloneCore()
      .catch(() => false)
      .then(() => getSession())
      .then((isAuthenticated) => {
        setAuthenticated(isAuthenticated);
        if (isAuthenticated) {
          return refresh();
        }
        setLoading(false);
        return undefined;
      })
      .catch((cause) => {
        setError(cause instanceof Error ? cause.message : '暂时无法连接 Nisoo 服务');
        setAuthenticated(null);
        setLoading(false);
      });
  }, [refresh]);

  useEffect(() => { void checkSession(); }, [checkSession]);

  useEffect(() => {
    if (typeof document !== 'undefined') {
      document.title = 'Nisoo';
    }
  }, []);

  useEffect(() => {
    const instances = data?.agentInstances.items || [];
    if (!instances.length) {
      setActiveInstanceId('');
      return;
    }
    setActiveInstanceId((current) => (instances.some((item) => item.id === current) ? current : instances[0].id));
  }, [data]);

  const handleLogout = useCallback(async () => {
    try {
      await logout();
      setAuthenticated(false);
      setData(null);
    } catch (cause) {
      if (cause instanceof ApiError && cause.authRequired) {
        setAuthenticated(false);
        setData(null);
      }
    }
  }, []);

  const isChatSurface = Boolean(authenticated !== false && data);
  let routeContent: ReactNode;

  if (authenticated === false) {
    routeContent = (
      <Suspense fallback={<LoadingScreen />}>
        <LoginScreen onSuccess={() => { setAuthenticated(true); void refresh(); }} />
      </Suspense>
    );
  } else if (loading && !data) {
    routeContent = <LoadingScreen />;
  } else if (!data) {
    routeContent = (
      <main className="loading-screen connection-recovery admin-loading-shell">
        <DesktopTopDragStrip />
        <div className="admin-recovery-card">
          <TriangleAlert size={32} />
          <strong>{isNativeCapacitorApp() ? '无法连接 Nisoo 服务' : '暂时无法连接 Nisoo'}</strong>
          <p role="alert">{error || '未能读取服务状态。'}</p>
          <Button variant="primary" icon={<RefreshCw size={16} />} onClick={() => void checkSession()}>重新连接</Button>
          {isNativeCapacitorApp() && <Button variant="secondary" onClick={() => setAuthenticated(false)}>更改连接</Button>}
        </div>
      </main>
    );
  } else {
    routeContent = (
      <Suspense fallback={<LoadingScreen />}>
        <AssistantChatPage
          data={data}
          activeInstanceId={activeInstanceId}
          initialSettingsSection={initialSettingsSection}
          onConsumeInitialSettingsSection={() => setInitialSettingsSection(null)}
          onLogout={handleLogout}
          onRefresh={refresh}
        />
      </Suspense>
    );
  }

  return (
    <UiTheme
      theme={dsTheme}
      className={isChatSurface ? undefined : 'admin-ui-theme-root'}
      style={isChatSurface ? { display: 'contents' } : undefined}
    >
      <UiToastProvider label="系统通知">
        <GlobalUndoShortcut />
        {routeContent}
      </UiToastProvider>
    </UiTheme>
  );
}

function GlobalUndoShortcut() {
  useGlobalUndoShortcut();
  return null;
}

function DesktopTopDragStrip() {
  if (!isDesktopQueryOrRuntime()) return null;
  return (
    <div
      className="desktop-top-drag-strip is-desktop-drag"
      onContextMenu={(e) => {
        if ((e.target as HTMLElement)?.closest('button,input,select,a')) return;
        e.preventDefault();
        void showDesktopWindowSystemMenu();
      }}
    >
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

if (typeof window !== 'undefined' && isDesktopQueryOrRuntime()) {
  window.requestAnimationFrame(() => {
    window.requestAnimationFrame(() => {
      void markDesktopWindowReady();
    });
  });
}

export default App;
