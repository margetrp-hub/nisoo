import { Check, ChevronRight, Copy, RefreshCw, Terminal } from 'lucide-react';
import { memo, useCallback, useEffect, useState } from 'react';
import { DEFAULT_MAGPIE_API_BASE } from '../config/nisooConfig';
import { apiRequest } from '../lib/api';

type NativeAssistantItem = {
  id: string;
  protocol: string;
  status: string;
  candidate?: string;
  version?: string;
  features?: string[];
};

type NativeAssistantsManifest = {
  schemaVersion: number;
  dshRevision: number;
  localDsh?: { base: string; model: string };
  providerRevision: number;
  localCodex?: { base: string; model: string };
  device: 'core' | 'remote';
  items: NativeAssistantItem[];
};

type AdapterManifestItem = {
  id: string;
  displayName: string;
  category: string;
};

const OFFICIAL_CLI_META: Record<string, { label: string; loginCmd?: string }> = {
  codex: { label: 'Codex CLI（OpenAI 官方订阅）', loginCmd: 'codex login' },
  claude: { label: 'Claude Code（Anthropic 官方订阅）', loginCmd: 'claude login' },
  gemini: { label: 'Gemini CLI（Google 官方账号）', loginCmd: 'gemini' },
  antigravity: { label: 'Antigravity（agy）', loginCmd: 'agy login' },
  workbuddy: { label: 'WorkBuddy Code' },
  dsh: { label: 'DSH 本机助手' },
};

function cliStatusLabel(status: string): { text: string; ok: boolean } {
  switch (status) {
    case 'initialized':
      return { text: '握手通过 · 已就绪', ok: true };
    case 'detected':
      return { text: '已安装 · 待登录或握手', ok: false };
    case 'missing':
      return { text: '未安装或未在 PATH', ok: false };
    case 'unverified':
      return { text: '版本待确认', ok: false };
    case 'timeout':
      return { text: '检测超时', ok: false };
    default:
      return { text: '待检测', ok: false };
  }
}

export const OfficialAccountsPanel = memo(function OfficialAccountsPanel({
  onFeedback,
  onChanged,
}: {
  onFeedback?: (msg: string, isErr?: boolean) => void;
  onChanged?: () => void;
}) {
  const [manifest, setManifest] = useState<NativeAssistantsManifest | null>(null);
  const [scanning, setScanning] = useState(true);
  const [copiedCmd, setCopiedCmd] = useState('');
  const [magpieBusy, setMagpieBusy] = useState(false);

  const [codexPort, setCodexPort] = useState('');
  const [codexModel, setCodexModel] = useState('');
  const [dshPort, setDshPort] = useState('');

  const [acpManifests, setAcpManifests] = useState<AdapterManifestItem[]>([]);
  const [customId, setCustomId] = useState('');
  const [customName, setCustomName] = useState('');
  const [customBin, setCustomBin] = useState('');
  const [customArgs, setCustomArgs] = useState('--acp');
  const [advancedOpen, setAdvancedOpen] = useState(false);

  const loadAccounts = useCallback(
    async (forceScan = false, signal?: AbortSignal) => {
      setScanning(true);
      try {
        const [man, adp] = await Promise.all([
          apiRequest<NativeAssistantsManifest>('/api/v1/system/native-assistants', {
            method: forceScan ? 'POST' : 'GET',
            signal,
          }).catch(() => null),
          apiRequest<{ items?: AdapterManifestItem[] }>('/api/v1/adapters/manifests', { signal }).catch(() => null),
        ]);
        if (signal?.aborted) return;
        if (man && man.device === 'core') {
          setManifest(man);
          setCodexPort(man.localCodex ? new URL(man.localCodex.base).port : '');
          setCodexModel(man.localCodex?.model || '');
          setDshPort(man.localDsh ? new URL(man.localDsh.base).port : '');
        }
        if (adp && Array.isArray(adp.items)) {
          setAcpManifests(adp.items.filter((m) => m.category === 'assistant'));
        }
        if (forceScan) {
          await apiRequest('/api/v1/token-pool?refresh=1').catch(() => null);
          onFeedback?.('已完成本机官方订阅 CLI 扫描，状态已同步至模型算力池。');
          onChanged?.();
        }
      } catch (err) {
        if (!signal?.aborted) {
          onFeedback?.(err instanceof Error ? err.message : '扫描官方账号状态失败', true);
        }
      } finally {
        if (!signal?.aborted) setScanning(false);
      }
    },
    [onChanged, onFeedback],
  );

  useEffect(() => {
    const controller = new AbortController();
    void loadAccounts(false, controller.signal);
    return () => controller.abort();
  }, [loadAccounts]);

  const copyCommand = (cmd: string) => {
    if (navigator.clipboard?.writeText) {
      void navigator.clipboard.writeText(cmd).then(() => {
        setCopiedCmd(cmd);
        window.setTimeout(() => setCopiedCmd((cur) => (cur === cmd ? '' : cur)), 1800);
      });
    }
  };

  const handleConnectMagpie = async () => {
    setMagpieBusy(true);
    try {
      await apiRequest('/api/v1/quick-setup', {
        method: 'POST',
        body: JSON.stringify({
          providerPreset: 'magpie',
          apiBase: DEFAULT_MAGPIE_API_BASE,
          model: 'gpt-5.4',
          replyStylePresetId: 'lively-natural',
        }),
      });
      await apiRequest('/api/v1/token-pool?refresh=1').catch(() => null);
      onFeedback?.('已接入并启用 Magpie 本机订阅代理（127.0.0.1:3425）。');
      onChanged?.();
    } catch (err) {
      onFeedback?.(err instanceof Error ? err.message : '接入 Magpie 失败，请确认 3425 端口已运行。', true);
    } finally {
      setMagpieBusy(false);
    }
  };

  const handleSaveLocalPort = async (agent: 'codex' | 'dsh', disconnect = false) => {
    if (!manifest) return;
    setScanning(true);
    try {
      const isDsh = agent === 'dsh';
      const portVal = Number(isDsh ? dshPort : codexPort);
      const updated = await apiRequest<NativeAssistantsManifest>('/api/v1/system/native-assistants', {
        method: 'PUT',
        body: JSON.stringify({
          agent,
          revision: isDsh ? manifest.dshRevision : manifest.providerRevision,
          disconnect,
          provider: disconnect
            ? undefined
            : {
                base: `http://127.0.0.1:${portVal}/v1`,
                model: isDsh ? 'deepseek-v4-flash' : codexModel.trim(),
              },
        }),
      });
      setManifest(updated);
      await apiRequest('/api/v1/token-pool?refresh=1').catch(() => null);
      onFeedback?.(disconnect ? `已断开 ${agent.toUpperCase()} 本机连接。` : `已保存 ${agent.toUpperCase()} 本机连接。`);
      onChanged?.();
    } catch (err) {
      onFeedback?.(err instanceof Error ? err.message : '保存本机端口失败', true);
    } finally {
      setScanning(false);
    }
  };

  const handleRegisterCustomACP = async () => {
    if (!customId.trim() || !customName.trim() || !customBin.trim()) return;
    setScanning(true);
    try {
      await apiRequest('/api/v1/adapters/manifests', {
        method: 'POST',
        body: JSON.stringify({
          id: customId.trim().toLowerCase(),
          displayName: customName.trim(),
          kind: 'cli',
          category: 'assistant',
          protocol: 'acp_stdio',
          binary: customBin.trim(),
          args: customArgs.split(/\s+/).map((x) => x.trim()).filter(Boolean),
          capabilities: ['text_turn', 'thread_resume'],
          permissionLevel: 'local_scoped',
          versionRange: '>=0.1.0',
          readOnly: false,
        }),
      });
      setCustomId('');
      setCustomName('');
      setCustomBin('');
      await loadAccounts(true);
      onFeedback?.('已登记自定义 ACP 订阅 CLI 并完成重检。');
    } catch (err) {
      onFeedback?.(err instanceof Error ? err.message : '登记自定义 CLI 失败', true);
      setScanning(false);
    }
  };

  const cliItems = manifest?.items?.length
    ? manifest.items
    : [
        { id: 'codex', protocol: 'cli', status: 'missing' },
        { id: 'claude', protocol: 'cli', status: 'missing' },
        { id: 'gemini', protocol: 'cli', status: 'missing' },
      ];

  return (
    <div className="nisoo-settings-stack">
      <div className="nisoo-settings-group-label" style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
        <span>本机 CLI</span>
        <button
          type="button"
          className="nisoo-soft-pill-sm"
          disabled={scanning}
          onClick={() => void loadAccounts(true)}
        >
          <RefreshCw size={12} className={scanning ? 'spin' : ''} />
          <span>{scanning ? '扫描中…' : '重新扫描'}</span>
        </button>
      </div>

      <section className="nisoo-settings-card" aria-label="本机官方订阅 CLI 状态">
        {cliItems.map((cli, idx) => {
          const meta = OFFICIAL_CLI_META[cli.id] || { label: cli.id };
          const st = cliStatusLabel(cli.status);
          return (
            <div key={cli.id}>
              {idx > 0 ? <div className="nisoo-settings-divider" style={{ marginBottom: 12 }} /> : null}
              <div className="nisoo-settings-card-row">
                <div style={{ display: 'flex', alignItems: 'center', gap: 10, minWidth: 0 }}>
                  <span className={`nisoo-status-circle ${st.ok ? 'is-ok' : 'is-muted'}`} aria-hidden="true" />
                  <div style={{ minWidth: 0 }}>
                    <strong>{meta.label}</strong>
                    <small>
                      {st.text}
                      {cli.version ? ` · ${cli.version}` : ''}
                    </small>
                  </div>
                </div>
                {!st.ok && meta.loginCmd ? (
                  <button
                    type="button"
                    className="nisoo-tp-cmd-btn"
                    onClick={() => copyCommand(meta.loginCmd!)}
                    title={`复制终端登录命令：${meta.loginCmd}`}
                  >
                    {copiedCmd === meta.loginCmd ? <Check size={11} /> : <Copy size={11} />}
                    <code>{meta.loginCmd}</code>
                  </button>
                ) : (
                  <span className={`nisoo-pill-badge${st.ok ? ' is-ok' : ''}`}>
                    {st.ok ? '已连接' : '未就绪'}
                  </span>
                )}
              </div>
            </div>
          );
        })}
      </section>

      <div className="nisoo-settings-group-label">代理</div>
      <section className="nisoo-settings-card" aria-label="Magpie 本机订阅代理">
        <div className="nisoo-settings-card-row">
          <div>
            <strong>Magpie 本机订阅代理</strong>
            <small>免 API Key 接入本机 127.0.0.1:3425，自动把官方订阅额度纳入算力池</small>
          </div>
          <button
            type="button"
            className="nisoo-primary-pill-sm"
            disabled={magpieBusy}
            onClick={() => void handleConnectMagpie()}
          >
            <Terminal size={12.5} /> {magpieBusy ? '接入中…' : '一键接入'}
          </button>
        </div>
      </section>

      <button
        type="button"
        className={`nisoo-settings-adv-link${advancedOpen ? ' is-open' : ''}`}
        aria-expanded={advancedOpen}
        onClick={() => setAdvancedOpen((v) => !v)}
      >
        <span>高级设置</span>
        <ChevronRight size={14} className="nisoo-settings-adv-chevron" />
      </button>

      {advancedOpen ? (
        <div className="nisoo-settings-adv-panel">
          {manifest && (manifest.providerRevision >= 0 || manifest.dshRevision >= 0) ? (
            <>
              <div className="nisoo-settings-group-label">端口映射</div>
              <section className="nisoo-settings-card">
                {manifest.providerRevision >= 0 ? (
                  <div className="nisoo-tp-field-grid">
                    <label className="nisoo-tp-field">
                      <span>Codex 本机端口</span>
                      <input
                        type="number"
                        min="1"
                        max="65535"
                        value={codexPort}
                        onChange={(e) => setCodexPort(e.target.value)}
                        placeholder="例如 8317"
                      />
                    </label>
                    <label className="nisoo-tp-field">
                      <span>模型名称</span>
                      <input
                        type="text"
                        value={codexModel}
                        onChange={(e) => setCodexModel(e.target.value)}
                        placeholder="gpt-5.4"
                      />
                    </label>
                    <div className="nisoo-tp-field is-full">
                      <div className="nisoo-tp-form-btns">
                        <button
                          type="button"
                          className="nisoo-soft-pill-sm"
                          disabled={scanning || !codexPort || !codexModel.trim()}
                          onClick={() => void handleSaveLocalPort('codex', false)}
                        >
                          保存 Codex 端口
                        </button>
                        {manifest.localCodex ? (
                          <button
                            type="button"
                            className="nisoo-soft-pill-sm"
                            disabled={scanning}
                            onClick={() => void handleSaveLocalPort('codex', true)}
                          >
                            断开
                          </button>
                        ) : null}
                      </div>
                    </div>
                  </div>
                ) : null}

                {manifest.dshRevision >= 0 ? (
                  <>
                    <span className="nisoo-settings-divider" />
                    <div className="nisoo-settings-card-row">
                      <label className="nisoo-tp-field" style={{ flex: 1 }}>
                        <span>DSH 本机端口（deepseek-v4-flash）</span>
                        <input
                          type="number"
                          min="1"
                          max="65535"
                          value={dshPort}
                          onChange={(e) => setDshPort(e.target.value)}
                          placeholder="例如 9001"
                        />
                      </label>
                      <div className="nisoo-tp-form-btns" style={{ alignSelf: 'flex-end' }}>
                        <button
                          type="button"
                          className="nisoo-soft-pill-sm"
                          disabled={scanning || !dshPort}
                          onClick={() => void handleSaveLocalPort('dsh', false)}
                        >
                          保存 DSH
                        </button>
                        {manifest.localDsh ? (
                          <button
                            type="button"
                            className="nisoo-soft-pill-sm"
                            disabled={scanning}
                            onClick={() => void handleSaveLocalPort('dsh', true)}
                          >
                            断开
                          </button>
                        ) : null}
                      </div>
                    </div>
                  </>
                ) : null}
              </section>
            </>
          ) : null}

          <div className="nisoo-settings-group-label">自定义 ACP（已登记 {acpManifests.length}）</div>
          <section className="nisoo-settings-card">
            <div className="nisoo-tp-field-grid">
              <label className="nisoo-tp-field">
                <span>助手 ID</span>
                <input type="text" value={customId} onChange={(e) => setCustomId(e.target.value)} placeholder="例如 custom-acp" />
              </label>
              <label className="nisoo-tp-field">
                <span>显示名称</span>
                <input type="text" value={customName} onChange={(e) => setCustomName(e.target.value)} placeholder="自定义订阅助手" />
              </label>
              <label className="nisoo-tp-field">
                <span>程序名（不含路径）</span>
                <input type="text" value={customBin} onChange={(e) => setCustomBin(e.target.value)} placeholder="claude / agy / gemini" />
              </label>
              <label className="nisoo-tp-field">
                <span>启动参数</span>
                <input type="text" value={customArgs} onChange={(e) => setCustomArgs(e.target.value)} placeholder="--acp" />
              </label>
            </div>
            <div style={{ display: 'flex', justifyContent: 'flex-end' }}>
              <button
                type="button"
                className="nisoo-soft-pill-sm"
                disabled={scanning || !customId.trim() || !customName.trim() || !customBin.trim()}
                onClick={() => void handleRegisterCustomACP()}
              >
                校验并登记自定义 CLI
              </button>
            </div>
          </section>
        </div>
      ) : null}
    </div>
  );
});
