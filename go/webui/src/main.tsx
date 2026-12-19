import { enableAutoHideScrollbars } from '@ai-design-system/effects';
import { UiAuthCharacters, UiAuthLayout, UiTheme, UiToastProvider, type CharacterMode } from '@ai-design-system/react';
import { Suspense, lazy, useCallback, useEffect, useMemo, useState } from 'react';
import { createRoot } from 'react-dom/client';
import { Compass, Eye, EyeOff, KeyRound, LoaderCircle, LockKeyhole, RefreshCw, ShieldCheck, TriangleAlert, UserRound } from 'lucide-react';
import { AppShell, type ViewId } from './components/AppShell';
import { DesktopWindowControls } from './components/DesktopWindowControls';
import { NisooBrandMark } from './components/NisooBrandMark';
import { WorkspaceErrorBoundary } from './components/WorkspaceErrorBoundary';
import { Button } from './components/ui';
import {
  ApiError,
  getCloudConnectionConfig,
  getSession,
  isNativeCapacitorApp,
  loadDashboard,
  login,
  logout,
  connectCloud,
  type DashboardData,
} from './lib/api';
import { isDesktopQueryOrRuntime } from './lib/desktopBridge';
import { initializeUiTheme, useUiTheme } from './theme';
import './styles.css';
import './points.css';
import './shell-friendly.css';
import './theme-tokens.css';
import './theme-ohlao.css';
import './theme-muse.css';
import '@ai-design-system/react/style.css';
import '@ai-design-system/react/languages.css';
import './admin-console.css';
import './styles/breath-indicators.css';
import './styles/prd-v17.css';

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

  if (authenticated === false) {
    return (
      <UiTheme theme={dsTheme} className="admin-ui-theme-root">
        <UiToastProvider label="系统通知">
          <LoginScreen onSuccess={() => { setAuthenticated(true); void refresh(); }} />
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
        onDismissMigrationNotice={() => setMigrationNotice('')}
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
      </UiToastProvider>
    </UiTheme>
  );
}

function LoginScreen({ onSuccess }: { onSuccess: () => void }) {
  const [mode, setMode] = useState<'token' | 'password'>('token');
  const [cloudUrl, setCloudUrl] = useState(() => getCloudConnectionConfig().serverUrl);
  const [token, setToken] = useState(() => getCloudConnectionConfig().token);
  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
  const [showSecret, setShowSecret] = useState(false);
  const [focusField, setFocusField] = useState<'none' | 'username' | 'secret'>('none');
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState('');
  const native = isNativeCapacitorApp();
  const showCloudUrlField = native || Boolean(cloudUrl) || typeof window !== 'undefined' && window.innerWidth < 900;

  const characterMode: CharacterMode =
    focusField === 'secret'
      ? showSecret
        ? 'reveal'
        : 'password'
      : focusField === 'username'
        ? 'typing'
        : 'idle';

  return (
    <main className="auth-layout friendly-auth admin-auth-shell erdai-auth-split-host">
      <DesktopTopDragStrip />
      <div className="auth-grid" />
      <UiAuthLayout
        label="Nisoo 管理员登录"
        className={native ? 'erdai-auth-split native-connect' : 'erdai-auth-split erdai-card-breath is-breath-live'}
        visual={!native && (
          <div className="erdai-auth-visual-panel">
            <div className="erdai-auth-visual-head">
              <div className="auth-mark" style={{ background: 'transparent', padding: 0, boxShadow: 'none' }}>
                <NisooBrandMark size={40} title="Nisoo" />
              </div>
              <div>
                <span className="hero-kicker">Nisoo</span>
                <h2>本地优先 · 长期陪伴</h2>
              </div>
            </div>
            <div className="erdai-auth-characters-wrap">
              <UiAuthCharacters mode={characterMode} />
            </div>
            <div className="erdai-auth-highlights">
              <span><Compass size={13} /> 有记忆、有外观、有声音的角色群像</span>
              <span><ShieldCheck size={13} /> 本机私藏或 24h 云端陪伴 · 数据始终归你</span>
            </div>
          </div>
        )}
        footer={
          <small className="auth-footnote">
            <LockKeyhole size={13} /> 仅管理员可进入，请勿分享登录信息。
          </small>
        }
      >
        <section className="auth-panel erdai-auth-form-card">
          {!native && <span className="hero-kicker">Nisoo</span>}
          <h1>{native ? <><NisooBrandMark size={36} />连接 Nisoo</> : '欢迎回来'}</h1>
          <p>
            {native
              ? '连接你的服务，继续使用已有的角色和记忆。'
              : '进入陪伴空间，或管理你的角色、记忆与渠道。'}
          </p>
          {!native && <div className="login-modes" role="group" aria-label="选择登录方式">
            <button
              type="button"
              aria-pressed={mode === 'token'}
              disabled={submitting}
              onClick={() => {
                setMode('token');
                setError('');
                setFocusField('none');
              }}
            >
              登录密钥
            </button>
            <button
              type="button"
              aria-pressed={mode === 'password'}
              disabled={submitting}
              onClick={() => {
                setMode('password');
                setError('');
                setFocusField('none');
              }}
            >
              账号密码
            </button>
          </div>}
          <form
            onSubmit={async (event) => {
              event.preventDefault();
              setSubmitting(true);
              setError('');
              try {
                const trimmedCloud = cloudUrl.trim().replace(/\/+$/, '');
                if (isNativeCapacitorApp() && !trimmedCloud) {
                  throw new Error('请先填写 Nisoo 服务的 HTTPS 地址');
                }
                if (mode === 'token' && !token.trim()) {
                  throw new Error('请填写管理员密钥');
                }
                if (mode === 'password' && (!username.trim() || !password)) {
                  throw new Error('请填写管理员账号和密码');
                }
                if (trimmedCloud) {
                  if (mode !== 'token') throw new Error('连接远程服务请使用登录密钥。');
                  await connectCloud({ serverUrl: trimmedCloud, token });
                } else {
                  await login(mode === 'token' ? { token: token.trim() } : { username: username.trim(), password });
                }
                onSuccess();
              } catch (cause) {
                setError(cause instanceof Error ? cause.message : '登录失败');
              } finally {
                setSubmitting(false);
              }
            }}
          >
            {showCloudUrlField ? (
              <label className="input-field">
                <span>{native ? '服务地址（HTTPS）' : '云端服务地址（可选，连远端时填）'}</span>
                <span className="input-wrap">
                  <Compass size={15} />
                  <input
                    type="url"
                    autoCapitalize="none"
                    spellCheck={false}
                    enterKeyHint="next"
                    required={native}
                    value={cloudUrl}
                    onChange={(event) => { setCloudUrl(event.target.value); setToken(''); setPassword(''); setError(''); }}
                    placeholder="https://nisoo.example.com"
                    disabled={submitting}
                  />
                </span>
              </label>
            ) : null}
            {mode === 'password' ? (
              <>
                <label className="input-field">
                  <span>管理员账号</span>
                  <span className="input-wrap">
                    <UserRound size={15} />
                    <input
                      type="text"
                      value={username}
                      onChange={(event) => setUsername(event.target.value)}
                      onFocus={() => setFocusField('username')}
                      onBlur={() => setFocusField('none')}
                      autoComplete="username"
                      placeholder="输入管理员账号"
                      required
                      disabled={submitting}
                    />
                  </span>
                </label>
                <label className="input-field">
                  <span>管理员密码</span>
                  <span className="input-wrap">
                    <KeyRound size={15} />
                    <input
                      type={showSecret ? 'text' : 'password'}
                      value={password}
                      onChange={(event) => setPassword(event.target.value)}
                      onFocus={() => setFocusField('secret')}
                      onBlur={() => setFocusField('none')}
                      autoComplete="current-password"
                      placeholder="管理员密码"
                      required
                      disabled={submitting}
                    />
                    <button
                      type="button"
                      className="erdai-secret-eye-btn"
                      onMouseDown={(ev) => ev.preventDefault()}
                      onClick={() => setShowSecret((v) => !v)}
                      aria-label={showSecret ? '隐藏密码' : '显示密码'}
                    >
                      {showSecret ? <EyeOff size={15} /> : <Eye size={15} />}
                    </button>
                  </span>
                </label>
                <p className="login-help">仅适用于已设置管理员账号密码的服务。没有账号时，请使用登录密钥。</p>
              </>
            ) : (
              <label className="input-field">
                <span>管理员登录密钥</span>
                <span className="input-wrap">
                  <LockKeyhole size={15} />
                  <input
                    type={showSecret ? 'text' : 'password'}
                    enterKeyHint="go"
                    value={token}
                    onChange={(event) => setToken(event.target.value)}
                    onFocus={() => setFocusField('secret')}
                    onBlur={() => setFocusField('none')}
                    autoComplete="off"
                    placeholder="粘贴你的登录密钥"
                    required
                    disabled={submitting}
                    aria-describedby="login-token-help"
                  />
                  <button
                    type="button"
                    className="erdai-secret-eye-btn"
                    onMouseDown={(ev) => ev.preventDefault()}
                    onClick={() => setShowSecret((v) => !v)}
                    aria-label={showSecret ? '隐藏密钥' : '显示密钥'}
                  >
                    {showSecret ? <EyeOff size={15} /> : <Eye size={15} />}
                  </button>
                </span>
                <small className="login-help" id="login-token-help">{native ? '使用部署 Nisoo Core 时设置的管理员密钥。' : '填写部署时设置的管理员密钥，这种方式无需账号密码。'}</small>
              </label>
            )}
            {error ? <p className="form-error" role="alert">{error}</p> : null}
            <Button variant="primary" type="submit" disabled={submitting} icon={submitting ? <LoaderCircle className="spin" size={16} /> : <LockKeyhole size={16} />}>
              {submitting ? '正在登录…' : native ? '连接并登录' : '进入 Nisoo'}
            </Button>
          </form>
        </section>
      </UiAuthLayout>
    </main>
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
