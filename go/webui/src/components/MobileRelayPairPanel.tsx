import { UiPopconfirm } from '@ai-design-system/react';
import {
  Check,
  Copy,
  LoaderCircle,
  QrCode,
  RefreshCw,
  ShieldCheck,
  Smartphone,
  Trash2,
  Wifi,
} from 'lucide-react';
import { useCallback, useEffect, useState } from 'react';
import { apiRequest } from '../lib/api';

type PairedDevice = {
  deviceId: string;
  deviceName: string;
  platform: string;
  lastRoute: string;
  lastSeenAt: string;
  pairedAt: string;
  connected: boolean;
};

type MobileRelayStatus = {
  enabled: boolean;
  e2eEnabled: boolean;
  lanDirectEnabled: boolean;
  relayUrl: string;
  desktopDeviceId: string;
  lanAddresses: string[];
  pairingUri: string;
  qrSvgDataUri: string;
  routingTokenHash: string;
  pairedDevices: PairedDevice[];
  retiredCodeCount: number;
  pendingApprovalsCount: number;
};

export function MobileRelayPairPanel({
  onFeedback,
}: {
  onFeedback: (msg: string, isErr?: boolean) => void;
}) {
  const [status, setStatus] = useState<MobileRelayStatus | null>(null);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [relayUrlDraft, setRelayUrlDraft] = useState('');
  const [showRelayInput, setShowRelayInput] = useState(false);
  const [copied, setCopied] = useState(false);

  const loadStatus = useCallback(async (signal?: AbortSignal) => {
    try {
      const res = await apiRequest<MobileRelayStatus>('/api/v1/mobile-relay/status', { signal });
      setStatus(res);
      setRelayUrlDraft(res.relayUrl || '');
      if (res.relayUrl) setShowRelayInput(true);
    } catch {
      // Ignore if backend doesn't expose relay endpoint
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    const controller = new AbortController();
    void loadStatus(controller.signal);
    return () => controller.abort();
  }, [loadStatus]);

  const handleToggleEnable = async () => {
    if (busy || !status) return;
    setBusy(true);
    try {
      if (status.enabled) {
        const next = await apiRequest<MobileRelayStatus>('/api/v1/mobile-relay/disable', { method: 'POST' });
        setStatus(next);
        onFeedback('已关闭手机跨端接力并断开活跃隧道。');
      } else {
        const next = await apiRequest<MobileRelayStatus>('/api/v1/mobile-relay/enable', {
          method: 'POST',
          body: JSON.stringify({
            e2eEnabled: true,
            lanDirectEnabled: true,
            relayUrl: relayUrlDraft.trim(),
          }),
        });
        setStatus(next);
        onFeedback('已开启端到端加密配对，手机扫码即可连上桌面端。');
      }
    } catch (err) {
      onFeedback(err instanceof Error ? err.message : '切换配对状态失败', true);
    } finally {
      setBusy(false);
    }
  };

  const handleSaveRelayUrl = async () => {
    if (busy) return;
    setBusy(true);
    try {
      const next = await apiRequest<MobileRelayStatus>('/api/v1/mobile-relay/enable', {
        method: 'POST',
        body: JSON.stringify({
          e2eEnabled: true,
          lanDirectEnabled: true,
          relayUrl: relayUrlDraft.trim(),
        }),
      });
      setStatus(next);
      onFeedback(relayUrlDraft.trim() ? '已保存自托管 E2E 中继地址并刷新二维码。' : '已切换为纯局域网直连模式。');
    } catch (err) {
      onFeedback(err instanceof Error ? err.message : '保存中继地址失败', true);
    } finally {
      setBusy(false);
    }
  };

  const handleRegenerate = async () => {
    if (busy) return;
    setBusy(true);
    try {
      const next = await apiRequest<MobileRelayStatus>('/api/v1/mobile-relay/regenerate', { method: 'POST' });
      setStatus(next);
      onFeedback('配对码已轮换，旧手机需重新扫码接入。');
    } catch (err) {
      onFeedback(err instanceof Error ? err.message : '重置配对码失败', true);
    } finally {
      setBusy(false);
    }
  };

  const handleCopyLink = async () => {
    if (!status?.pairingUri) return;
    try {
      await navigator.clipboard.writeText(status.pairingUri);
      setCopied(true);
      onFeedback('已复制端到端配对链接（请勿公开分享）。');
      window.setTimeout(() => setCopied(false), 1800);
    } catch {
      onFeedback('复制失败，请手动复制配对链接。', true);
    }
  };

  const handleRevokeDevice = async (deviceId: string) => {
    if (busy) return;
    setBusy(true);
    try {
      await apiRequest(`/api/v1/mobile-relay/devices/${encodeURIComponent(deviceId)}`, { method: 'DELETE' });
      await loadStatus();
      onFeedback('已移除该设备并立即阻断其重连权限。');
    } catch (err) {
      onFeedback(err instanceof Error ? err.message : '移除设备失败', true);
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      <div className="nisoo-settings-group-label">手机接力</div>
      <div className="nisoo-settings-card nisoo-relay-card">
        <div className="nisoo-settings-card-row">
          <div>
            <strong>
              <Smartphone size={13} style={{ verticalAlign: '-2px', marginRight: 5 }} aria-hidden="true" />
              手机端到端接力
            </strong>
            <small>局域网直连优先 · 支持自托管盲中继</small>
          </div>
          <button
            type="button"
            className={status?.enabled ? 'nisoo-soft-pill-sm' : 'nisoo-primary-pill-sm'}
            disabled={loading || busy}
            onClick={() => void handleToggleEnable()}
          >
            {busy ? <LoaderCircle size={13} className="spin" /> : <QrCode size={13} />}
            {status?.enabled ? '停用接力' : '开启并生成二维码'}
          </button>
        </div>

        {status?.enabled ? (
          <>
            <span className="nisoo-settings-divider" />
            <div className="nisoo-relay-qr-stage">
              {status.qrSvgDataUri ? (
                <div className="nisoo-relay-qr-frame">
                  <img src={status.qrSvgDataUri} alt="Nisoo 手机扫码配对二维码" width={156} height={156} />
                </div>
              ) : null}
              <div className="nisoo-relay-qr-meta">
                <div className="nisoo-relay-badges">
                  <span className="nisoo-pill-badge is-ok">
                    <ShieldCheck size={11} /> P-256 · AES-256-GCM
                  </span>
                  {status.lanAddresses?.length > 0 ? (
                    <span className="nisoo-pill-badge">
                      <Wifi size={11} /> {status.lanAddresses[0]}
                    </span>
                  ) : null}
                </div>
                <p className="nisoo-relay-hint">
                  手机扫码或粘贴链接即连，审批实时推送。
                </p>
                <div className="nisoo-inline-btn-pair">
                  <button type="button" className="nisoo-soft-pill-sm" onClick={() => void handleCopyLink()}>
                    {copied ? <Check size={12} /> : <Copy size={12} />} {copied ? '已复制' : '复制配对链接'}
                  </button>
                  <UiPopconfirm
                    tone="danger"
                    title="重置手机配对码？"
                    description="旧配对码会立即失效，新设备需要重新扫码连接。"
                    confirmLabel="重置配对码"
                    cancelLabel="取消"
                    disabled={busy}
                    onConfirm={() => void handleRegenerate()}
                    trigger={
                      <button type="button" className="nisoo-soft-pill-sm" disabled={busy}>
                        <RefreshCw size={12} /> 重置配对码
                      </button>
                    }
                  />
                  <button
                    type="button"
                    className="nisoo-soft-pill-sm"
                    onClick={() => setShowRelayInput((v) => !v)}
                  >
                    {showRelayInput ? '收起中继' : '自托管中继'}
                  </button>
                </div>
              </div>
            </div>

            {showRelayInput ? (
              <div className="nisoo-relay-url-row">
                <input
                  type="url"
                  value={relayUrlDraft}
                  onChange={(e) => setRelayUrlDraft(e.target.value)}
                  placeholder="可选：wss://your-nisoo-relay.workers.dev（留空仅局域网直连）"
                />
                <button type="button" className="nisoo-primary-pill-sm" disabled={busy} onClick={() => void handleSaveRelayUrl()}>
                  应用
                </button>
              </div>
            ) : null}

            <span className="nisoo-settings-divider" />
            <div className="nisoo-relay-devices">
              <div className="nisoo-relay-devices-head">
                <span>已配对设备 ({status.pairedDevices?.length ?? 0})</span>
                <small>仅本桌面端可移除设备</small>
              </div>
              {status.pairedDevices?.length ? (
                status.pairedDevices.map((dev) => (
                  <div key={dev.deviceId} className="nisoo-relay-device-row">
                    <div>
                      <strong>{dev.deviceName || dev.deviceId}</strong>
                      <small>
                        {dev.connected ? '在线' : '离线'} · {dev.lastRoute === 'relay' ? '加密中继' : '局域网直连'}
                      </small>
                    </div>
                    <button
                      type="button"
                      className="nisoo-soft-pill-sm"
                      disabled={busy}
                      onClick={() => void handleRevokeDevice(dev.deviceId)}
                    >
                      <Trash2 size={12} /> 移除
                    </button>
                  </div>
                ))
              ) : (
                <p className="nisoo-muted-hint" style={{ margin: '4px 0 0' }}>
                  尚无手机接入，扫码后将显示在线状态与连接通道。
                </p>
              )}
            </div>
          </>
        ) : null}
      </div>
    </>
  );
}
