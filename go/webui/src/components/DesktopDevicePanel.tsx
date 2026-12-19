import {
  BellOff,
  CheckCircle2,
  Cloud,
  Download,
  FolderOpen,
  Laptop,
  LoaderCircle,
  Minimize2,
  Power,
  RefreshCw,
  ShieldCheck,
  Upload,
  Wifi,
  WifiOff,
} from 'lucide-react';
import { useCallback, useEffect, useRef, useState } from 'react';
import { apiRequest } from '../lib/api';
import {
  type DesktopInfo,
  type RemoteProbeResult,
  getDesktopInfo,
  hideDesktopWindow,
  openDesktopDataDir,
  saveDesktopConnectionMode,
  setDesktopAutostart,
  setDesktopForegroundSense,
  setDesktopPetDisplayMode,
  setDesktopPetMode,
  setDesktopQuietHours,
  setDesktopStartInPetMode,
  testDesktopRemoteServer,
} from '../lib/desktopBridge';

type ImportCounts = {
  styles?: number;
  memories?: number;
  voices?: number;
  sessions?: number;
  messages?: number;
};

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

type WailsAppExtras = {
  ReconnectRemoteServer?: () => Promise<ExtendedDesktopInfo>;
};

function getWailsAppExtras(): WailsAppExtras | null {
  if (typeof window === 'undefined') return null;
  const win = window as unknown as { go?: { main?: { App?: WailsAppExtras } } };
  return win.go?.main?.App || null;
}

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
  const extras = getWailsAppExtras();
  const inDesktopShell = desktopMode && Boolean(extras);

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

  const [testingRemote, setTestingRemote] = useState(false);
  const [reconnecting, setReconnecting] = useState(false);
  const [savingDesktop, setSavingDesktop] = useState(false);
  const [exportingCompanion, setExportingCompanion] = useState(false);
  const [importingCompanion, setImportingCompanion] = useState(false);
  const companionInputRef = useRef<HTMLInputElement | null>(null);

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
    if (!extras?.ReconnectRemoteServer) return;
    setReconnecting(true);
    try {
      const updated = await extras.ReconnectRemoteServer();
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

  const handleExportCompanionBackup = async () => {
    setExportingCompanion(true);
    try {
      const bundle = await apiRequest<Record<string, unknown>>('/api/v1/companion/export');
      const blob = new Blob([JSON.stringify(bundle, null, 2)], { type: 'application/json;charset=utf-8' });
      const url = URL.createObjectURL(blob);
      const a = document.createElement('a');
      a.href = url;
      a.download = `nisoo-companion-backup-${new Date().toISOString().slice(0, 10).replace(/-/g, '')}.json`;
      document.body.appendChild(a);
      a.click();
      a.remove();
      URL.revokeObjectURL(url);
      onFeedback('已导出无密钥伴侣资产包（含关系记忆、口吻、声线与会话）。');
    } catch (err) {
      onFeedback(err instanceof Error ? err.message : '导出伴侣资产包失败', true);
    } finally {
      setExportingCompanion(false);
    }
  };

  const handleImportCompanionBackup = async (file: File | undefined) => {
    if (!file) return;
    setImportingCompanion(true);
    try {
      const parsed = JSON.parse(await file.text()) as Record<string, unknown>;
      const payload = (
        parsed && typeof parsed === 'object' && 'data' in parsed && parsed.version === undefined && parsed.contractVersion === undefined
          ? parsed.data
          : parsed
      ) as Record<string, unknown>;
      const res = await apiRequest<{ imported?: ImportCounts }>('/api/v1/companion/import', {
        method: 'POST',
        body: JSON.stringify(payload),
      });
      const counts = res.imported || {};
      onFeedback(
        `伴侣资产已恢复：记忆 ${counts.memories ?? 0} 条、风格 ${counts.styles ?? 0} 套、声线 ${counts.voices ?? 0} 个、会话 ${counts.sessions ?? 0} 组。`,
      );
      await onDataImported?.();
    } catch (err) {
      onFeedback(err instanceof Error ? err.message : '导入伴侣资产包失败', true);
    } finally {
      setImportingCompanion(false);
    }
  };

  return (
    <>
      {inDesktopShell ? (
        <>
          <div className="muse-settings-group-label">桌面内核与连接切换</div>
          <div className="muse-settings-card muse-vault-form">
            <div className="muse-inline-btn-pair">
              <button
                type="button"
                className={mode === 'local' ? 'muse-primary-pill-sm' : 'muse-soft-pill-sm'}
                onClick={() => setMode('local')}
              >
                <Laptop size={13} /> 本机模式
              </button>
              <button
                type="button"
                className={mode === 'remote' ? 'muse-primary-pill-sm' : 'muse-soft-pill-sm'}
                onClick={() => setMode('remote')}
              >
                <Cloud size={13} /> 云端模式
              </button>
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
                  <span>管理员密钥（DPAPI 加密存本机，不随备份导出）</span>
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
                <div className="muse-inline-btn-pair">
                  <button type="button" className="muse-soft-pill-sm" disabled={testingRemote} onClick={() => void handleTestRemote()}>
                    {testingRemote ? <LoaderCircle size={13} className="spin" /> : <Wifi size={13} />} 测试连接
                  </button>
                  {info?.hasRemoteToken ? (
                    <button
                      type="button"
                      className="muse-soft-pill-sm"
                      onClick={() => {
                        setClearRemoteToken((v) => !v);
                        if (!clearRemoteToken) setRemoteToken('');
                      }}
                    >
                      {clearRemoteToken ? '取消清除令牌' : '清除已存令牌'}
                    </button>
                  ) : null}
                  {info?.mode === 'remote' && extras?.ReconnectRemoteServer ? (
                    <button type="button" className="muse-soft-pill-sm" disabled={reconnecting} onClick={() => void handleReconnectRemote()}>
                      {info.remoteConnected ? <CheckCircle2 size={13} /> : <WifiOff size={13} />}
                      <RefreshCw size={12} className={reconnecting ? 'spin' : ''} /> 重连
                    </button>
                  ) : null}
                </div>
                {probeResult?.versionIncompatible ? (
                  <small role="alert">{probeResult.message || '桌面端版本低于云端最低要求，请先升级客户端。'}</small>
                ) : null}
              </>
            ) : null}

            <span className="muse-settings-divider" />

            {info?.autostartSupported ? (
              <label className="muse-settings-card-row is-clickable">
                <span><Power size={13} /> 开机自启动</span>
                <input
                  type="checkbox"
                  checked={autostartEnabled}
                  onChange={(e) => {
                    void setDesktopAutostart(e.target.checked)
                      .then((actual) => {
                        setAutostartEnabled(actual);
                        onFeedback(actual ? '已启用开机自启动' : '已取消开机自启动');
                      })
                      .catch((err) => onFeedback(err instanceof Error ? err.message : '修改自启动失败', true));
                  }}
                />
              </label>
            ) : null}

            <label className="muse-settings-card-row is-clickable">
              <span><BellOff size={13} /> 夜间免打扰</span>
              <input type="checkbox" checked={quietEnabled} onChange={(e) => setQuietEnabled(e.target.checked)} />
            </label>
            {quietEnabled ? (
              <div className="muse-inline-btn-pair">
                <input type="time" aria-label="免打扰开始" value={quietStart} onChange={(e) => setQuietStart(e.target.value)} />
                <input type="time" aria-label="免打扰结束" value={quietEnd} onChange={(e) => setQuietEnd(e.target.value)} />
              </div>
            ) : null}

            <label className="muse-settings-card-row is-clickable">
              <span>感知当前窗口标题（不截屏，跳过敏感窗口）</span>
              <input type="checkbox" checked={foregroundSenseEnabled} onChange={(e) => setForegroundSenseEnabled(e.target.checked)} />
            </label>

            <label>
              <span>笔记目录（留空使用默认目录）</span>
              <input value={spaceDir} onChange={(e) => setSpaceDir(e.target.value)} placeholder="例如 D:\Notes" />
            </label>

            <div className="muse-settings-card-row">
              <div className="muse-inline-btn-pair">
                <button type="button" className="muse-soft-pill-sm" onClick={() => void openDesktopDataDir()}>
                  <FolderOpen size={13} /> 数据目录
                </button>
                <button
                  type="button"
                  className="muse-soft-pill-sm"
                  onClick={() => {
                    onCloseModal();
                    void setDesktopPetMode(!info?.petMode);
                  }}
                >
                  {info?.petMode ? '退出桌宠' : '切换桌宠'}
                </button>
                <button
                  type="button"
                  className="muse-soft-pill-sm"
                  onClick={() => {
                    onCloseModal();
                    void setDesktopPetDisplayMode('head');
                  }}
                >
                  小头像
                </button>
                <button
                  type="button"
                  className="muse-soft-pill-sm"
                  onClick={() => {
                    onCloseModal();
                    void hideDesktopWindow();
                  }}
                >
                  <Minimize2 size={13} /> 收进托盘
                </button>
              </div>
              <button type="button" className="muse-primary-pill-sm" disabled={savingDesktop} onClick={() => void handleSaveDesktop()}>
                {savingDesktop ? '应用中…' : '保存并应用'}
              </button>
            </div>
          </div>
        </>
      ) : null}

      <div className="muse-settings-group-label">伴侣记忆与资产包</div>
      <div className="muse-settings-card">
        <input
          ref={companionInputRef}
          type="file"
          accept=".json,application/json"
          hidden
          onChange={(e) => {
            void handleImportCompanionBackup(e.target.files?.[0]);
            e.target.value = '';
          }}
        />
        <div className="muse-settings-card-row">
          <div>
            <strong>无密钥伴侣资产包</strong>
            <small>包含关系记忆、口吻、声线与会话，不导出密钥</small>
          </div>
          <div className="muse-inline-btn-pair">
            <button type="button" className="muse-soft-pill-sm" disabled={exportingCompanion} onClick={() => void handleExportCompanionBackup()}>
              <Download size={13} /> {exportingCompanion ? '导出中…' : '导出资产包'}
            </button>
            <button type="button" className="muse-primary-pill-sm" disabled={importingCompanion} onClick={() => companionInputRef.current?.click()}>
              <Upload size={13} /> {importingCompanion ? '恢复中…' : '恢复资产包'}
            </button>
          </div>
        </div>
        <span className="muse-settings-divider" />
        <div className="muse-settings-card-row">
          <small><ShieldCheck size={12} /> 恢复前自动校验 JSON 结构，绝不覆盖现有密钥。</small>
        </div>
      </div>
    </>
  );
}
