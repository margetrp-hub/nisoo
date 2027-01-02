import { UiDotMatrixNumber } from '@ai-design-system/react';
import {
  BellOff,
  CheckCircle2,
  ChevronRight,
  Cloud,
  FolderOpen,
  Laptop,
  LoaderCircle,
  Minimize2,
  Power,
  RefreshCw,
  Wifi,
  WifiOff,
} from 'lucide-react';
import { useCallback, useEffect, useState } from 'react';
import { apiRequest } from '../lib/api';
import { BrainSyncPanel } from './BrainSyncPanel';
import { MobileRelayPairPanel } from './MobileRelayPairPanel';
import {
  type DesktopInfo,
  type RemoteProbeResult,
  getDesktopInfo,
  hideDesktopWindow,
  isNativeDesktopShell,
  openDesktopDataDir,
  reconnectDesktopRemoteServer,
  saveDesktopConnectionMode,
  setDesktopAutostart,
  setDesktopForegroundSense,
  setDesktopPetDisplayMode,
  setDesktopPetMode,
  setDesktopQuietHours,
  setDesktopStartInPetMode,
  testDesktopRemoteServer,
} from '../lib/desktopBridge';

type ExtendedDesktopInfo = DesktopInfo & {
  deploymentMode?: string;
  remoteConnected?: boolean;
  remoteVersion?: string;
  remoteLatencyMs?: number;
  remoteLastError?: string;
};

type ExtendedProbeResult = RemoteProbeResult & {
  edition?: string;
  latencyMs?: number;
  capabilities?: string[];
};

export function DesktopDevicePanel({
  desktopMode,
  onCloseModal,
  onDesktopInfoChange,
  onDataImported,
  onFeedback,
}: {
  desktopMode: boolean;
  onCloseModal: () => void;
  onDesktopInfoChange?: (info: DesktopInfo) => void;
  onDataImported?: () => Promise<void> | void;
  onFeedback: (msg: string, isErr?: boolean) => void;
}) {
  const inDesktopShell = desktopMode && isNativeDesktopShell();

  const [info, setInfo] = useState<ExtendedDesktopInfo | null>(null);
  const [probeResult, setProbeResult] = useState<ExtendedProbeResult | null>(null);
  const [mode, setMode] = useState<'local' | 'remote'>('local');
  const [remoteUrl, setRemoteUrl] = useState('');
  const [remoteToken, setRemoteToken] = useState('');
  const [clearRemoteToken, setClearRemoteToken] = useState(false);
  const [quietEnabled, setQuietEnabled] = useState(false);
  const [quietStart, setQuietStart] = useState('23:30');
  const [quietEnd, setQuietEnd] = useState('07:30');
  const [autostartEnabled, setAutostartEnabled] = useState(false);
  const [startInPetMode, setStartInPetMode] = useState(false);
  const [foregroundSenseEnabled, setForegroundSenseEnabled] = useState(false);
  const [spaceDir, setSpaceDir] = useState('');
  const [showAdvanced, setShowAdvanced] = useState(false);

  const [testingRemote, setTestingRemote] = useState(false);
  const [reconnecting, setReconnecting] = useState(false);
  const [savingDesktop, setSavingDesktop] = useState(false);

  const applyInfo = useCallback((next: ExtendedDesktopInfo) => {
    setInfo(next);
    setMode(next.mode === 'remote' ? 'remote' : 'local');
    setRemoteUrl(next.remoteUrl || '');
    setQuietEnabled(Boolean(next.quietHoursEnabled));
    setQuietStart(next.quietStart || '23:30');
    setQuietEnd(next.quietEnd || '07:30');
    setAutostartEnabled(Boolean(next.autostartEnabled));
    setStartInPetMode(Boolean(next.startInPetMode));
    setForegroundSenseEnabled(Boolean(next.foregroundSenseEnabled));
  }, []);

  useEffect(() => {
    const controller = new AbortController();
    if (inDesktopShell) {
      void getDesktopInfo().then((next) => applyInfo(next as ExtendedDesktopInfo)).catch(() => {});
    }
    void apiRequest<{ workspaceDir?: string }>('/api/v1/workbench/config', { signal: controller.signal })
      .then((cfg) => setSpaceDir(cfg.workspaceDir || ''))
      .catch(() => {});
    return () => controller.abort();
  }, [inDesktopShell, applyInfo]);

  const handleTestRemote = async () => {
    if (!remoteUrl.trim()) {
      onFeedback('请先填写 24 小时云端 Nisoo 服务地址', true);
      return;
    }
    setTestingRemote(true);
    try {
      const res = (await testDesktopRemoteServer(remoteUrl.trim(), clearRemoteToken ? '' : remoteToken.trim())) as ExtendedProbeResult;
      setProbeResult(res);
      if (res.ok) {
        onFeedback(
          res.authRequired
            ? `${res.message || '服务可达'}；请填写管理员密钥后保存切换。`
            : `远程连接成功${res.version ? `（v${res.version}）` : ''}${res.authVerified ? ' · 鉴权通过' : ''}`,
        );
      } else {
        onFeedback(res.message || '无法连上远程服务，请检查地址与端口。', true);
      }
    } catch (err) {
      onFeedback(err instanceof Error ? err.message : '测通失败', true);
    } finally {
      setTestingRemote(false);
    }
  };

  const handleReconnectRemote = async () => {
    setReconnecting(true);
    try {
      const updated = (await reconnectDesktopRemoteServer()) as ExtendedDesktopInfo | null;
      if (!updated) return;
      applyInfo(updated);
      onDesktopInfoChange?.(updated);
      onFeedback(updated.remoteConnected ? '已恢复云端联机。' : (updated.remoteLastError || '重连失败，可暂先切回本机模式。'), !updated.remoteConnected);
    } catch (err) {
      onFeedback(err instanceof Error ? err.message : '重连失败', true);
    } finally {
      setReconnecting(false);
    }
  };

  const handleSaveDesktop = async () => {
    if (mode === 'remote' && !remoteUrl.trim()) {
      onFeedback('切换到云端模式需要填写服务端地址', true);
      return;
    }
    setSavingDesktop(true);
    try {
      await setDesktopQuietHours(quietEnabled, quietStart, quietEnd);
      await setDesktopStartInPetMode(startInPetMode);
      await setDesktopForegroundSense(foregroundSenseEnabled);
      await apiRequest('/api/v1/workbench/config', {
        method: 'PUT',
        body: JSON.stringify({ workspaceDir: spaceDir.trim(), foregroundSenseEnabled }),
      }).catch(() => {});
      const updated = (await saveDesktopConnectionMode(
        mode,
        remoteUrl.trim(),
        remoteToken.trim(),
        clearRemoteToken,
      )) as ExtendedDesktopInfo;
      setRemoteToken('');
      setClearRemoteToken(false);
      applyInfo(updated);
      onDesktopInfoChange?.(updated);
      onFeedback(mode === 'remote' ? `已切换为云端模式（${updated.remoteUrl || remoteUrl.trim()}）` : '已切换为本机独立模式。');
    } catch (err) {
      onFeedback(err instanceof Error ? err.message : '保存桌面设置失败', true);
    } finally {
      setSavingDesktop(false);
    }
  };

  const remoteLatencyMs =
    typeof probeResult?.latencyMs === 'number' && Number.isFinite(probeResult.latencyMs) && probeResult.latencyMs >= 0
      ? Math.round(probeResult.latencyMs)
      : typeof info?.remoteLatencyMs === 'number' && Number.isFinite(info.remoteLatencyMs) && info.remoteLatencyMs >= 0
        ? Math.round(info.remoteLatencyMs)
        : null;
  const remoteLatencyTone =
    remoteLatencyMs === null
      ? 'text'
      : remoteLatencyMs <= 120
        ? 'success'
        : remoteLatencyMs <= 300
          ? 'warning'
          : 'danger';

  return (
    <>
      <BrainSyncPanel onFeedback={onFeedback} onSynced={onDataImported} />

      {inDesktopShell ? (
        <>
          <div className="nisoo-settings-group-label">桌面体验</div>
          <div className="nisoo-settings-card nisoo-vault-form">
            {info?.mode === 'remote' && remoteLatencyMs !== null && !showAdvanced ? (
              <div className="nisoo-settings-card-row">
                <div>
                  <strong><Cloud size={13} style={{ verticalAlign: '-2px', marginRight: 4 }} />云端直连状态</strong>
                  <small>{info.remoteUrl || '已接入远端服务'}</small>
                </div>
                <UiDotMatrixNumber
                  className="nisoo-telemetry-matrix"
                  value={remoteLatencyMs}
                  label="云端延迟"
                  unit="ms"
                  dotSize={2.5}
                  gap={1.5}
                  tone={remoteLatencyTone}
                  ariaLabel={`云端连接延迟 ${remoteLatencyMs} 毫秒`}
                />
              </div>
            ) : null}
            {info?.autostartSupported ? (
              <div className="nisoo-settings-card-row">
                <div>
                  <strong><Power size={13} style={{ verticalAlign: '-2px', marginRight: 4 }} />开机自启动</strong>
                </div>
                <button
                  type="button"
                  role="switch"
                  aria-checked={autostartEnabled}
                  aria-label="开机自启动"
                  className={`nisoo-tp-toggle${autostartEnabled ? ' is-on' : ''}`}
                  onClick={() => {
                    const next = !autostartEnabled;
                    void setDesktopAutostart(next)
                      .then((actual) => {
                        setAutostartEnabled(actual);
                        onFeedback(actual ? '已启用开机自启动' : '已取消开机自启动');
                      })
                      .catch((err) => onFeedback(err instanceof Error ? err.message : '修改自启动失败', true));
                  }}
                >
                  <span />
                </button>
              </div>
            ) : null}

            <div className="nisoo-settings-card-row">
              <div>
                <strong><BellOff size={13} style={{ verticalAlign: '-2px', marginRight: 4 }} />夜间免打扰</strong>
              </div>
              <button
                type="button"
                role="switch"
                aria-checked={quietEnabled}
                aria-label="夜间免打扰"
                className={`nisoo-tp-toggle${quietEnabled ? ' is-on' : ''}`}
                onClick={() => setQuietEnabled((v) => !v)}
              >
                <span />
              </button>
            </div>
            {quietEnabled ? (
              <div className="nisoo-inline-btn-pair">
                <input type="time" aria-label="免打扰开始" value={quietStart} onChange={(e) => setQuietStart(e.target.value)} />
                <input type="time" aria-label="免打扰结束" value={quietEnd} onChange={(e) => setQuietEnd(e.target.value)} />
              </div>
            ) : null}

            <div className="nisoo-settings-card-row">
              <div>
                <strong>感知当前窗口标题</strong>
                <small>仅读取前景标题，不截屏，自动跳过敏感窗口</small>
              </div>
              <button
                type="button"
                role="switch"
                aria-checked={foregroundSenseEnabled}
                aria-label="感知当前窗口标题"
                className={`nisoo-tp-toggle${foregroundSenseEnabled ? ' is-on' : ''}`}
                onClick={() => setForegroundSenseEnabled((v) => !v)}
              >
                <span />
              </button>
            </div>

            <label>
              <span>笔记目录（留空使用默认目录）</span>
              <input value={spaceDir} onChange={(e) => setSpaceDir(e.target.value)} placeholder="例如 D:\Notes" />
            </label>

            <div className="nisoo-settings-card-row">
              <div className="nisoo-inline-btn-pair">
                <button type="button" className="nisoo-soft-pill-sm" onClick={() => void openDesktopDataDir()}>
                  <FolderOpen size={13} /> 数据目录
                </button>
                <button
                  type="button"
                  className="nisoo-soft-pill-sm"
                  onClick={() => {
                    onCloseModal();
                    void setDesktopPetMode(!info?.petMode);
                  }}
                >
                  {info?.petMode ? '退出桌宠' : '切换桌宠'}
                </button>
                <button
                  type="button"
                  className="nisoo-soft-pill-sm"
                  onClick={() => {
                    onCloseModal();
                    void setDesktopPetDisplayMode('head');
                  }}
                >
                  小头像
                </button>
                <button
                  type="button"
                  className="nisoo-soft-pill-sm"
                  onClick={() => {
                    onCloseModal();
                    void hideDesktopWindow();
                  }}
                >
                  <Minimize2 size={13} /> 收进托盘
                </button>
              </div>
              <button type="button" className="nisoo-primary-pill-sm" disabled={savingDesktop} onClick={() => void handleSaveDesktop()}>
                {savingDesktop ? '应用中…' : '保存并应用'}
              </button>
            </div>
          </div>
        </>
      ) : null}

      <button
        type="button"
        className={`nisoo-settings-adv-link${showAdvanced ? ' is-open' : ''}`}
        aria-expanded={showAdvanced}
        onClick={() => setShowAdvanced((v) => !v)}
      >
        <span>高级连接（云端直连 · 手机中继）</span>
        <ChevronRight size={14} className="nisoo-settings-adv-chevron" />
      </button>

      {showAdvanced ? (
        <div className="nisoo-settings-stack">
          {inDesktopShell ? (
            <>
              <div className="nisoo-settings-group-label">桌面运行模式</div>
              <div className="nisoo-settings-card nisoo-vault-form">
                <div className="nisoo-settings-card-row">
                  <div className="nisoo-inline-btn-pair">
                    <button
                      type="button"
                      className={mode === 'local' ? 'nisoo-primary-pill-sm' : 'nisoo-soft-pill-sm'}
                      onClick={() => setMode('local')}
                    >
                      <Laptop size={13} /> 本机独立（推荐）
                    </button>
                    <button
                      type="button"
                      className={mode === 'remote' ? 'nisoo-primary-pill-sm' : 'nisoo-soft-pill-sm'}
                      onClick={() => setMode('remote')}
                    >
                      <Cloud size={13} /> 纯云端直连
                    </button>
                  </div>
                  {remoteLatencyMs !== null ? (
                    <UiDotMatrixNumber
                      className="nisoo-telemetry-matrix"
                      value={remoteLatencyMs}
                      label="云端延迟"
                      unit="ms"
                      dotSize={2.5}
                      gap={1.5}
                      tone={remoteLatencyTone}
                      ariaLabel={`云端连接延迟 ${remoteLatencyMs} 毫秒`}
                    />
                  ) : null}
                </div>

                {mode === 'remote' ? (
                  <>
                    <label>
                      <span>云端服务地址</span>
                      <input
                        type="url"
                        value={remoteUrl}
                        onChange={(e) => setRemoteUrl(e.target.value)}
                        placeholder="https://nisoo.example.com"
                      />
                    </label>
                    <label>
                      <span>管理员密钥（DPAPI / Keychain 加密存本机）</span>
                      <input
                        type="password"
                        autoComplete="off"
                        disabled={clearRemoteToken}
                        value={remoteToken}
                        onChange={(e) => {
                          setRemoteToken(e.target.value);
                          if (clearRemoteToken) setClearRemoteToken(false);
                        }}
                        placeholder={info?.hasRemoteToken ? '留空沿用已存密钥' : '输入云端管理员密钥'}
                      />
                    </label>
                    <div className="nisoo-inline-btn-pair">
                      <button type="button" className="nisoo-soft-pill-sm" disabled={testingRemote} onClick={() => void handleTestRemote()}>
                        {testingRemote ? <LoaderCircle size={13} className="spin" /> : <Wifi size={13} />} 测试连接
                      </button>
                      {info?.hasRemoteToken ? (
                        <button
                          type="button"
                          className="nisoo-soft-pill-sm"
                          onClick={() => {
                            setClearRemoteToken((v) => !v);
                            if (!clearRemoteToken) setRemoteToken('');
                          }}
                        >
                          {clearRemoteToken ? '取消清除令牌' : '清除已存令牌'}
                        </button>
                      ) : null}
                      {info?.mode === 'remote' ? (
                        <button type="button" className="nisoo-soft-pill-sm" disabled={reconnecting} onClick={() => void handleReconnectRemote()}>
                          {info.remoteConnected ? <CheckCircle2 size={13} /> : <WifiOff size={13} />}
                          <RefreshCw size={12} className={reconnecting ? 'spin' : ''} /> 重连
                        </button>
                      ) : null}
                      <button type="button" className="nisoo-primary-pill-sm" disabled={savingDesktop} onClick={() => void handleSaveDesktop()}>
                        {savingDesktop ? '切换中…' : '保存模式'}
                      </button>
                    </div>
                    {probeResult?.versionIncompatible ? (
                      <small role="alert">{probeResult.message || '桌面端版本低于云端最低要求，请先升级客户端。'}</small>
                    ) : null}
                  </>
                ) : (
                  <small>默认以本机独立大脑运行，并通过上方「共享大脑」与云端/手机无感双向同步，断网照常可用。</small>
                )}
              </div>
            </>
          ) : null}

          <MobileRelayPairPanel onFeedback={onFeedback} />
        </div>
      ) : null}
    </>
  );
}
