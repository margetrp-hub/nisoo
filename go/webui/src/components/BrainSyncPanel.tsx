import { UiDotMatrixNumber } from '@ai-design-system/react';
import {
  Check,
  CheckCircle2,
  Cloud,
  Copy,
  Laptop,
  LoaderCircle,
  Plus,
  QrCode,
  RefreshCw,
  ShieldCheck,
  Smartphone,
  Trash2,
  X,
} from 'lucide-react';
import { memo, useCallback, useEffect, useState, type FormEvent } from 'react';
import { apiRequest } from '../lib/api';

type BrainNodeInfo = {
  nodeId: string;
  nodeName: string;
  nodeKind: 'desktop' | 'cloud' | 'mobile' | string;
  capabilities: string[];
  version: string;
  schemaVersion: number;
  headSeq: number;
};

type BrainSyncPeer = {
  id: string;
  name: string;
  baseUrl: string;
  tokenRef: string;
  tokenReady: boolean;
  mode: 'bidirectional' | 'pull_only' | 'push_only' | string;
  syncVault: boolean;
  syncPresentation?: boolean;
  autoSync: boolean;
  intervalSec: number;
  enabled: boolean;
  remoteNodeId?: string;
  remoteNodeName?: string;
  remoteNodeKind?: string;
  remoteCapabilities?: string[];
  lastPulledSeq: number;
  lastPushedSeq: number;
  lastSyncAt?: string;
  lastStatus?: string;
  lastError?: string;
  lastApplied: number;
  lastPushed: number;
};

type BrainSyncStatusResponse = {
  protocol: string;
  node: BrainNodeInfo;
  peers: BrainSyncPeer[];
  trackedRows: number;
  syncedTables: number;
  vaultReady: boolean;
};

type BrainSyncRunSummary = {
  peerId: string;
  peerName: string;
  ok: boolean;
  pulled: number;
  applied: number;
  pushed: number;
  vaultMerged: number;
  latencyMs: number;
  error?: string;
  syncedAt: string;
};

const CAP_LABELS: Record<string, string> = {
  offline_standalone: '离线独立运行',
  local_fs: '本地文件',
  cli_agents: '本机 CLI',
  '2.5d_stage': '2.5D 舞台',
  '24x7_hub': '24h 同步中枢',
  channels: '通知渠道',
  cron_reminders: '定时值守',
  bot2api_mesh: 'bot2api 集群',
  voice_capture: '随身语音',
  mobile_push: '手机提醒',
};

function nodeKindLabel(kind?: string): string {
  switch (kind) {
    case 'cloud':
      return '云端节点';
    case 'mobile':
      return '手机节点';
    default:
      return '电脑节点';
  }
}

function NodeKindIcon({ kind, size = 14 }: { kind?: string; size?: number }) {
  if (kind === 'cloud') return <Cloud size={size} aria-hidden="true" />;
  if (kind === 'mobile') return <Smartphone size={size} aria-hidden="true" />;
  return <Laptop size={size} aria-hidden="true" />;
}

function formatSyncTime(raw?: string): string {
  if (!raw) return '尚未同步';
  const ts = Date.parse(raw);
  if (!Number.isFinite(ts)) return raw;
  const diffSec = Math.max(0, Math.round((Date.now() - ts) / 1000));
  if (diffSec < 15) return '刚刚';
  if (diffSec < 60) return `${diffSec} 秒前`;
  if (diffSec < 3600) return `${Math.floor(diffSec / 60)} 分钟前`;
  return new Date(ts).toLocaleTimeString('zh-CN', { hour: '2-digit', minute: '2-digit' });
}

type BrainSyncPairQRResponse = {
  source: string;
  targetName: string;
  targetKind: string;
  targetUrl: string;
  pairingUri: string;
  qrSvgDataUri: string;
};

function parseBrainPairingUri(raw: string): { name?: string; url?: string; token?: string } | null {
  const trimmed = raw.trim();
  if (!trimmed.startsWith('nisoo-brain://')) return null;
  try {
    const parsed = new URL(trimmed.replace(/^nisoo-brain:\/\//, 'https://nisoo.local/'));
    const u = parsed.searchParams.get('url')?.trim() || '';
    const t = parsed.searchParams.get('token')?.trim() || '';
    const n = parsed.searchParams.get('name')?.trim() || '';
    if (!u && !t) return null;
    return { name: n || undefined, url: u || undefined, token: t || undefined };
  } catch {
    return null;
  }
}

export const BrainSyncPanel = memo(function BrainSyncPanel({
  onFeedback,
  onSynced,
}: {
  onFeedback?: (msg: string, isErr?: boolean) => void;
  onSynced?: () => Promise<void> | void;
}) {
  const [status, setStatus] = useState<BrainSyncStatusResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [syncingId, setSyncingId] = useState('');
  const [addOpen, setAddOpen] = useState(false);
  const [qrOpen, setQrOpen] = useState(false);
  const [qrLoading, setQrLoading] = useState(false);
  const [qrData, setQrData] = useState<BrainSyncPairQRResponse | null>(null);
  const [copiedUri, setCopiedUri] = useState(false);

  const [peerName, setPeerName] = useState('云端大脑中枢');
  const [peerUrl, setPeerUrl] = useState('');
  const [peerToken, setPeerToken] = useState('');
  const [syncVault, setSyncVault] = useState(true);
  const [syncPresentation, setSyncPresentation] = useState(true);
  const [autoSync, setAutoSync] = useState(true);
  const [saving, setSaving] = useState(false);

  const loadStatus = useCallback(async (signal?: AbortSignal) => {
    try {
      const res = await apiRequest<BrainSyncStatusResponse>('/api/v1/brain-sync/status', { signal });
      if (!signal?.aborted && res) {
        setStatus(res);
      }
    } catch {
      // keep existing state
    } finally {
      if (!signal?.aborted) setLoading(false);
    }
  }, []);

  useEffect(() => {
    const ctrl = new AbortController();
    void loadStatus(ctrl.signal);
    return () => ctrl.abort();
  }, [loadStatus]);

  const handleAddPeer = async (ev: FormEvent) => {
    ev.preventDefault();
    const cleanUrl = peerUrl.trim();
    const cleanTok = peerToken.trim();
    if (!cleanUrl || !cleanTok) {
      onFeedback?.('请填写对端大脑地址与密钥', true);
      return;
    }
    setSaving(true);
    try {
      const res = await apiRequest<{ syncSummary?: BrainSyncRunSummary }>('/api/v1/brain-sync/peers', {
        method: 'POST',
        body: JSON.stringify({
          name: peerName.trim() || '远端大脑节点',
          baseUrl: cleanUrl,
          token: cleanTok,
          mode: 'bidirectional',
          syncVault,
          syncPresentation,
          autoSync,
          intervalSec: 20,
          enabled: true,
          syncNow: true,
        }),
      });
      setPeerToken('');
      setPeerUrl('');
      setAddOpen(false);
      await loadStatus();
      const sum = res?.syncSummary;
      if (sum && !sum.ok) {
        onFeedback?.(`节点已保存，但首次同步暂未完成：${sum.error || '对端不可达'}`, true);
      } else {
        const detail = sum ? `（拉取 ${sum.applied} · 推送 ${sum.pushed}${sum.vaultMerged > 0 ? ` · 密钥 ${sum.vaultMerged}` : ''}）` : '';
        onFeedback?.(`已接入共享大脑并完成首次无感同步${detail}`);
        await onSynced?.();
      }
    } catch (err) {
      onFeedback?.(err instanceof Error ? err.message : '添加同步节点失败', true);
    } finally {
      setSaving(false);
    }
  };

  const handleSyncNow = async (peerId = '') => {
    setSyncingId(peerId || 'all');
    try {
      const res = await apiRequest<{ results?: BrainSyncRunSummary[] }>('/api/v1/brain-sync/sync-now', {
        method: 'POST',
        body: JSON.stringify(peerId ? { peerId } : {}),
      });
      await loadStatus();
      const results = res?.results || [];
      const failed = results.find((r) => !r.ok);
      if (failed) {
        onFeedback?.(`同步「${failed.peerName}」失败：${failed.error || '网络不可达'}`, true);
      } else if (results.length > 0) {
        const applied = results.reduce((acc, r) => acc + (r.applied || 0), 0);
        const pushed = results.reduce((acc, r) => acc + (r.pushed || 0), 0);
        const vault = results.reduce((acc, r) => acc + (r.vaultMerged || 0), 0);
        onFeedback?.(`共享大脑已对齐（合并 ${applied} · 推送 ${pushed}${vault > 0 ? ` · 密钥 ${vault}` : ''}）`);
        if (applied > 0 || vault > 0) {
          await onSynced?.();
        }
      }
    } catch (err) {
      onFeedback?.(err instanceof Error ? err.message : '立即同步失败', true);
    } finally {
      setSyncingId('');
    }
  };

  const handleDeletePeer = async (peer: BrainSyncPeer) => {
    setSyncingId(peer.id);
    try {
      await apiRequest(`/api/v1/brain-sync/peers/${encodeURIComponent(peer.id)}`, { method: 'DELETE' });
      await loadStatus();
      onFeedback?.(`已断开同步节点「${peer.name}」`);
    } catch (err) {
      onFeedback?.(err instanceof Error ? err.message : '移除同步节点失败', true);
    } finally {
      setSyncingId('');
    }
  };

  const handleToggleQR = async () => {
    if (qrOpen) {
      setQrOpen(false);
      return;
    }
    setQrOpen(true);
    setQrLoading(true);
    try {
      const res = await apiRequest<BrainSyncPairQRResponse>('/api/v1/brain-sync/pairing-qr');
      setQrData(res);
    } catch (err) {
      setQrOpen(false);
      onFeedback?.(err instanceof Error ? err.message : '生成配对二维码失败', true);
    } finally {
      setQrLoading(false);
    }
  };

  const handleCopyPairingUri = async () => {
    if (!qrData?.pairingUri) return;
    try {
      await navigator.clipboard.writeText(qrData.pairingUri);
      setCopiedUri(true);
      setTimeout(() => setCopiedUri(false), 1800);
      onFeedback?.('已复制共享大脑配对码（含密钥，请勿发给他人）');
    } catch {
      onFeedback?.('复制失败，请手动复制配对码', true);
    }
  };

  const handlePeerUrlChange = (val: string) => {
    const parsed = parseBrainPairingUri(val);
    if (parsed) {
      if (parsed.name) setPeerName(parsed.name);
      if (parsed.url) setPeerUrl(parsed.url);
      if (parsed.token) setPeerToken(parsed.token);
      onFeedback?.('已自动解析共享大脑配对码，直接点「连接并立即同步」即可');
      return;
    }
    setPeerUrl(val);
  };

  const node = status?.node;
  const peers = status?.peers || [];

  return (
    <>
      <div className="nisoo-settings-group-label" style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
        <span>共享大脑（三端无感同步）</span>
        <div className="nisoo-inline-btn-pair">
          <button
            type="button"
            className="nisoo-soft-pill-sm"
            disabled={qrLoading}
            onClick={() => void handleToggleQR()}
          >
            {qrLoading ? <LoaderCircle size={12.5} className="spin" /> : <QrCode size={12.5} />}
            <span>{qrOpen ? '隐藏二维码' : '新设备配对码'}</span>
          </button>
          {peers.length > 0 ? (
            <button
              type="button"
              className="nisoo-soft-pill-sm"
              disabled={Boolean(syncingId)}
              onClick={() => void handleSyncNow()}
            >
              {syncingId === 'all' ? <LoaderCircle size={12.5} className="spin" /> : <RefreshCw size={12.5} />}
              <span>立即同步</span>
            </button>
          ) : null}
          <button
            type="button"
            className={addOpen ? 'nisoo-soft-pill-sm' : 'nisoo-primary-pill-sm'}
            onClick={() => setAddOpen((v) => !v)}
          >
            {addOpen ? <><X size={12.5} /> 收起</> : <><Plus size={12.5} /> 连接云端 / 设备</>}
          </button>
        </div>
      </div>

      <div className="nisoo-settings-card" aria-label="共享大脑同步状态">
        {loading ? (
          <div className="nisoo-tp-empty">读取共享大脑状态…</div>
        ) : (
          <>
            <div className="nisoo-settings-card-row">
              <div style={{ display: 'flex', alignItems: 'center', gap: 10, minWidth: 0 }}>
                <NodeKindIcon kind={node?.nodeKind} size={16} />
                <div style={{ minWidth: 0 }}>
                  <strong>{node?.nodeName || '当前节点'}</strong>
                  <small>
                    {nodeKindLabel(node?.nodeKind)} · 可独立离线运行 · 自动同步对话、记忆、角色、知识库、工作台账与加密密钥
                  </small>
                </div>
              </div>
              <div className="nisoo-brain-sync-hero-right">
                {typeof node?.headSeq === 'number' ? (
                  <UiDotMatrixNumber
                    className="nisoo-telemetry-matrix"
                    value={node.headSeq}
                    label="同步日志"
                    dotSize={2.5}
                    gap={1.5}
                    tone="accent"
                    ariaLabel={`共享大脑同步日志序号 ${node.headSeq}`}
                  />
                ) : null}
                <span className="nisoo-pill-badge is-ok">
                  <CheckCircle2 size={11} style={{ marginRight: 3, verticalAlign: '-1.5px' }} />
                  独立大脑就绪
                </span>
              </div>
            </div>

            {node?.capabilities && node.capabilities.length > 0 ? (
              <div style={{ display: 'flex', gap: 6, flexWrap: 'wrap', paddingTop: 2 }}>
                {node.capabilities.map((cap) => (
                  <span key={cap} className="nisoo-pill-badge">
                    {CAP_LABELS[cap] || cap}
                  </span>
                ))}
              </div>
            ) : null}

            {qrOpen && qrData ? (
              <>
                <span className="nisoo-settings-divider" />
                <div className="nisoo-settings-card-row" style={{ alignItems: 'flex-start', gap: 14 }}>
                  {qrData.qrSvgDataUri ? (
                    <div
                      style={{
                        background: 'var(--ui-surface)',
                        padding: 8,
                        borderRadius: 10,
                        border: '1px solid var(--ui-border, var(--border-subtle))',
                        flexShrink: 0,
                      }}
                    >
                      <img src={qrData.qrSvgDataUri} alt="共享大脑新设备配对二维码" width={132} height={132} />
                    </div>
                  ) : null}
                  <div style={{ flex: 1, minWidth: 0, display: 'flex', flexDirection: 'column', gap: 6 }}>
                    <strong>用手机或另一台电脑接入「{qrData.targetName}」</strong>
                    <small>
                      {qrData.source === 'cloud_peer'
                        ? '已自动选中你的 24 小时云端中枢，新设备扫码或粘贴配对码后即自动同步全部对话、角色、记忆与加密密钥。'
                        : '同局域网 / Tailscale 下的新设备粘贴配对码即可直接连入本机大脑并自动双向同步。'}
                    </small>
                    <small className="tabular-nums" style={{ opacity: 0.78 }}>{qrData.targetUrl}</small>
                    <div className="nisoo-inline-btn-pair" style={{ marginTop: 2 }}>
                      <button type="button" className="nisoo-primary-pill-sm" onClick={() => void handleCopyPairingUri()}>
                        {copiedUri ? <Check size={12.5} /> : <Copy size={12.5} />}
                        <span>{copiedUri ? '已复制配对码' : '复制一键配对码'}</span>
                      </button>
                      <small><ShieldCheck size={12} style={{ verticalAlign: '-2px', marginRight: 3 }} />含同步凭据，请仅用于本人设备</small>
                    </div>
                  </div>
                </div>
              </>
            ) : null}

            {addOpen ? (
              <>
                <span className="nisoo-settings-divider" />
                <form className="nisoo-onboard-body" onSubmit={(ev) => void handleAddPeer(ev)} aria-label="添加共享大脑对端节点">
                  <div className="nisoo-tp-field-grid">
                    <label className="nisoo-tp-field">
                      <span>对端名称</span>
                      <input
                        type="text"
                        value={peerName}
                        onChange={(e) => setPeerName(e.target.value)}
                        placeholder="例如：云端中枢 (jp-tokyo)"
                        required
                      />
                    </label>
                    <label className="nisoo-tp-field">
                      <span>对端地址或粘贴一键配对码（nisoo-brain://…）</span>
                      <input
                        type="text"
                        value={peerUrl}
                        onChange={(e) => handlePeerUrlChange(e.target.value)}
                        placeholder="http://100.74.105.2:6282 或直接粘贴配对码"
                        required
                      />
                    </label>
                    <label className="nisoo-tp-field is-full">
                      <span>对端管理密钥（用于双向鉴权与 AES-256-GCM 密钥保险柜加密）</span>
                      <input
                        type="password"
                        autoComplete="new-password"
                        value={peerToken}
                        onChange={(e) => setPeerToken(e.target.value)}
                        placeholder="粘贴对端 NISOO_ADMIN_TOKEN…"
                        required
                      />
                    </label>
                  </div>

                  <div className="nisoo-settings-card-row">
                    <div>
                      <strong>无感同步加密密钥保险柜</strong>
                      <small>一端配置好供应商 Key 与 bot2api，其他设备自动可用，免重复填写</small>
                    </div>
                    <button
                      type="button"
                      role="switch"
                      aria-checked={syncVault}
                      className={`nisoo-tp-toggle${syncVault ? ' is-on' : ''}`}
                      onClick={() => setSyncVault((v) => !v)}
                    >
                      <span />
                    </button>
                  </div>

                  <div className="nisoo-settings-card-row">
                    <div>
                      <strong>同步闲聊表现层（2.5D 外观 / 家园 / 贴纸）</strong>
                      <small>关闭后仅同步伙伴、记忆、项目与工作台账，纯干活节点更轻快</small>
                    </div>
                    <button
                      type="button"
                      role="switch"
                      aria-checked={syncPresentation}
                      className={`nisoo-tp-toggle${syncPresentation ? ' is-on' : ''}`}
                      onClick={() => setSyncPresentation((v) => !v)}
                    >
                      <span />
                    </button>
                  </div>

                  <div className="nisoo-settings-card-row">
                    <div>
                      <strong>后台实时无感同步</strong>
                      <small>对话或改配置后数秒内自动与对端合流，断网本地照常运行</small>
                    </div>
                    <button
                      type="button"
                      role="switch"
                      aria-checked={autoSync}
                      className={`nisoo-tp-toggle${autoSync ? ' is-on' : ''}`}
                      onClick={() => setAutoSync((v) => !v)}
                    >
                      <span />
                    </button>
                  </div>

                  <div className="nisoo-tp-form-actions">
                    <small>
                      <ShieldCheck size={12} style={{ verticalAlign: '-2px', marginRight: 3 }} />
                      不覆盖本机物理连接器（如云端 QQ Bot）
                    </small>
                    <button type="submit" className="nisoo-primary-pill-sm" disabled={saving}>
                      {saving ? '连接并同步中…' : '连接并立即同步'}
                    </button>
                  </div>
                </form>
              </>
            ) : null}

            {peers.length > 0 ? (
              <>
                <span className="nisoo-settings-divider" />
                <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
                  {peers.map((p) => {
                    const ok = p.lastStatus === 'ok';
                    const busy = syncingId === p.id || syncingId === 'all';
                    return (
                      <div key={p.id} className="nisoo-bringin-row">
                        <div className="nisoo-bringin-copy">
                          <div className="nisoo-bringin-meta">
                            <NodeKindIcon kind={p.remoteNodeKind || 'cloud'} size={13} />
                            <strong>{p.name}</strong>
                            <span className={`nisoo-pill-badge${ok ? ' is-ok' : ''}`}>
                              {ok ? '已对齐' : p.lastStatus === 'error' ? '待重试' : '待同步'}
                            </span>
                            {p.syncVault ? <span className="nisoo-pill-badge">密钥同步</span> : null}
                            <span className="nisoo-pill-badge">
                              {p.syncPresentation === false ? '仅大脑' : '含表现层'}
                            </span>
                            {p.autoSync ? <span className="nisoo-pill-badge">自动合流</span> : null}
                          </div>
                          <span className="nisoo-bringin-sub tabular-nums">
                            {p.baseUrl} · {formatSyncTime(p.lastSyncAt)}
                            {p.lastError ? ` · ${p.lastError}` : ''}
                          </span>
                        </div>
                        <div className="nisoo-inline-btn-pair">
                          <button
                            type="button"
                            className="nisoo-soft-pill-sm"
                            disabled={busy}
                            onClick={() => void handleSyncNow(p.id)}
                          >
                            {busy ? <LoaderCircle size={12} className="spin" /> : <RefreshCw size={12} />}
                            <span>同步</span>
                          </button>
                          <button
                            type="button"
                            className="nisoo-icon-circle-sm"
                            aria-label={`断开 ${p.name}`}
                            disabled={busy}
                            onClick={() => void handleDeletePeer(p)}
                          >
                            <Trash2 size={12.5} />
                          </button>
                        </div>
                      </div>
                    );
                  })}
                </div>
              </>
            ) : (
              <>
                <span className="nisoo-settings-divider" />
                <div className="nisoo-settings-card-row">
                  <small>尚未连接云端或其他设备；点右上角「连接云端 / 设备」即可开启三端无感共享大脑。</small>
                </div>
              </>
            )}
          </>
        )}
      </div>
    </>
  );
});
