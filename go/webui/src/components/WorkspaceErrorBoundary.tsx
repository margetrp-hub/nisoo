import { AlertTriangle, RefreshCw, RotateCcw } from 'lucide-react';
import { Component, type ErrorInfo, type ReactNode } from 'react';

const CHUNK_RELOAD_GUARD_KEY = 'nisoo_webui_chunk_reload';

type Props = {
  children: ReactNode;
};

type State = {
  error: Error | null;
};

function isChunkLoadFailure(error: Error): boolean {
  const msg = error.message || '';
  return (
    /Failed to fetch dynamically imported module/i.test(msg) ||
    /Importing a module script failed/i.test(msg) ||
    /Loading chunk [\w-]+ failed/i.test(msg)
  );
}

export class WorkspaceErrorBoundary extends Component<Props, State> {
  state: State = { error: null };

  private syncPageHidden = () => {
    if (typeof document === 'undefined') return;
    if (document.hidden) {
      document.documentElement.dataset.pageHidden = 'true';
    } else {
      delete document.documentElement.dataset.pageHidden;
    }
  };

  private handlePageHide = () => {
    if (typeof document === 'undefined') return;
    document.documentElement.dataset.pageHidden = 'true';
  };

  componentDidMount() {
    if (typeof document === 'undefined' || typeof window === 'undefined') return;
    this.syncPageHidden();
    document.addEventListener('visibilitychange', this.syncPageHidden, { passive: true });
    window.addEventListener('pagehide', this.handlePageHide, { passive: true });
    window.addEventListener('pageshow', this.syncPageHidden, { passive: true });
  }

  componentWillUnmount() {
    if (typeof document === 'undefined' || typeof window === 'undefined') return;
    document.removeEventListener('visibilitychange', this.syncPageHidden);
    window.removeEventListener('pagehide', this.handlePageHide);
    window.removeEventListener('pageshow', this.syncPageHidden);
    delete document.documentElement.dataset.pageHidden;
  }

  static getDerivedStateFromError(error: Error): State {
    return { error };
  }

  componentDidCatch(error: Error, _info: ErrorInfo) {
    if (typeof window === 'undefined' || !isChunkLoadFailure(error)) {
      return;
    }
    try {
      const currentTarget = `${window.location.pathname}${window.location.search}`;
      const lastReloaded = window.sessionStorage.getItem(CHUNK_RELOAD_GUARD_KEY);
      if (lastReloaded !== currentTarget) {
        window.sessionStorage.setItem(CHUNK_RELOAD_GUARD_KEY, currentTarget);
        window.location.reload();
      }
    } catch {
      // 忽略存储限制，回退到手动恢复界面
    }
  }

  private handleReset = () => {
    this.setState({ error: null });
  };

  private handleReload = () => {
    if (typeof window === 'undefined') return;
    try {
      window.sessionStorage.removeItem(CHUNK_RELOAD_GUARD_KEY);
    } catch {
      // 忽略异常
    }
    window.location.reload();
  };

  render() {
    if (!this.state.error) {
      return this.props.children;
    }
    return (
      <main className="loading-screen connection-recovery admin-loading-shell">
        <div className="admin-recovery-card nisoo-card-breath is-breath-alert" role="alert">
          <AlertTriangle size={30} />
          <strong>工作台视图遇到意外错误</strong>
          <p>
            可能由刚刚升级版本引发前端资源更新，或当前页面遇到未捕获异常。
            {this.state.error.message ? `（${this.state.error.message}）` : ''}
          </p>
          <div style={{ display: 'inline-flex', gap: 10, flexWrap: 'wrap', justifyContent: 'center' }}>
            <button type="button" className="nisoo-goal-btn-ghost" onClick={this.handleReset}>
              <RotateCcw size={14} /> 重试渲染
            </button>
            <button type="button" className="nisoo-goal-btn-primary" onClick={this.handleReload}>
              <RefreshCw size={14} /> 刷新工作台
            </button>
          </div>
        </div>
      </main>
    );
  }
}
