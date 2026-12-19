import { RefreshCw } from 'lucide-react';
import { useEffect, useState } from 'react';
import { ApiError, apiRequest } from '../lib/api';

const names: Record<string, string> = {
  codex: 'Codex',
  dsh: 'DSH',
  antigravity: 'Antigravity (agy)',
  workbuddy: 'WorkBuddy Code',
  claude: 'Claude Code',
  gemini: 'Gemini CLI',
};
type Assistant = {
  id: string;
  protocol: string;
  status: string;
  candidate: string;
  version?: string;
  features?: string[];
};
type AdapterManifestItem = {
  id: string;
  displayName: string;
  kind: string;
  category: string;
  protocol: string;
  binary?: string;
  capabilities?: string[];
  versionRange?: string;
  custom?: boolean;
};
type Manifest = {
  schemaVersion: number;
  dshRevision: number;
  localDsh?: { base: string; model: string };
  providerRevision: number;
  localCodex?: { base: string; model: string };
  localProviders?: Record<string, { provider?: { base: string; model: string }; revision: number }>;
  device: 'core' | 'remote';
  checkedAt: string;
  expiresAt: string;
  items: Assistant[];
};

function statusText(item: Assistant) {
  switch (item.status) {
    case 'initialized': return '握手通过';
    case 'missing': return '未找到，请安装后重检';
    case 'detected': return '已找到，待检测';
    case 'unverified': return `版本未验证，候选版 ${item.candidate}`;
    case 'timeout': return '检测超时，请重试';
    case 'incompatible': return '协议不匹配，请检查版本';
    case 'failed': return '启动失败，请检查安装';
    default: return '状态未知，请重新检测';
  }
}

export function NativeAssistants() {
  const [attempt, setAttempt] = useState(0);
  const [manifest, setManifest] = useState<Manifest>();
  const [busy, setBusy] = useState(true);
  const [message, setMessage] = useState('');
  const [hidden, setHidden] = useState(false);
  useEffect(() => {
    const controller = new AbortController();
    let expiry: number | undefined;
    setBusy(true);
    setMessage('');
    void apiRequest<Manifest>('/api/v1/system/native-assistants', {
      method: attempt ? 'POST' : 'GET', signal: controller.signal,
    }).then(data => {
      if (controller.signal.aborted) return;
      if (data.device === 'remote') { setHidden(true); return; }
      const ttl = Date.parse(data.expiresAt) - Date.parse(data.checkedAt);
      if (data.schemaVersion !== 1 || data.device !== 'core' || !Array.isArray(data.items) || !(ttl > 0)) {
        throw new Error('Unsupported manifest');
      }
      setManifest(data);
      expiry = window.setTimeout(() => {
        setManifest(undefined);
        setMessage('检测结果已过期，请重新检测。');
      }, Math.min(ttl, 300_000));
    }).catch(error => {
      if (controller.signal.aborted) return;
      setManifest(undefined);
      if (error instanceof ApiError && [401, 403, 404].includes(error.status)) setHidden(true);
      else setMessage(error instanceof ApiError && error.status === 409 ? '已有检测在进行，请稍后重试。' : '无法读取状态，请检查连接后重试。');
    }).finally(() => { if (!controller.signal.aborted) setBusy(false); });
    return () => { controller.abort(); window.clearTimeout(expiry); };
  }, [attempt]);

  const [saving, setSaving] = useState(false);
  const [manifests, setManifests] = useState<AdapterManifestItem[]>([]);
  const [customId, setCustomId] = useState('');
  const [customName, setCustomName] = useState('');
  const [customBinary, setCustomBinary] = useState('');
  const [customArgs, setCustomArgs] = useState('--acp');
  const [customResume, setCustomResume] = useState(true);
  useEffect(() => {
    const controller = new AbortController();
    void apiRequest<{ items?: AdapterManifestItem[] }>('/api/v1/adapters/manifests', { signal: controller.signal })
      .then((res) => {
        if (!controller.signal.aborted) {
          setManifests(Array.isArray(res.items) ? res.items : []);
        }
      })
      .catch(() => {});
    return () => controller.abort();
  }, [attempt]);
  const [dshPort, setDshPort] = useState('');
  useEffect(() => setDshPort(manifest?.localDsh ? new URL(manifest.localDsh.base).port : ''), [manifest?.dshRevision]);
  const [port, setPort] = useState('');
  const [model, setModel] = useState('');
  useEffect(() => {
    setPort(manifest?.localCodex ? new URL(manifest.localCodex.base).port : '');
    setModel(manifest?.localCodex?.model || '');
  }, [manifest?.providerRevision]);
  async function registerCustomACP() {
    if (!customId.trim() || !customName.trim() || !customBinary.trim() || saving) return;
    setSaving(true);
    setMessage('');
    try {
      const capabilities = customResume ? ['text_turn', 'thread_resume'] : ['text_turn'];
      await apiRequest('/api/v1/adapters/manifests', {
        method: 'POST',
        body: JSON.stringify({
          id: customId.trim().toLowerCase(),
          displayName: customName.trim(),
          kind: 'cli',
          category: 'assistant',
          protocol: 'acp_stdio',
          binary: customBinary.trim(),
          args: customArgs.split(/\s+/).map((x) => x.trim()).filter(Boolean),
          capabilities,
          permissionLevel: 'local_scoped',
          versionRange: '>=0.1.0',
          readOnly: false,
        }),
      });
      setCustomId('');
      setCustomName('');
      setCustomBinary('');
      setMessage('已登记声明式 ACP 助手清单，点击「重新检测」即可核验本机能力。');
      setAttempt((n) => n + 1);
    } catch (e) {
      setMessage(e instanceof Error ? e.message : '登记 ACP 助手清单失败');
    } finally {
      setSaving(false);
    }
  }
  async function save(disconnect = false, agent: 'codex' | 'dsh' = 'codex') {
    if (!manifest || saving || busy) return;
    const dsh = agent === 'dsh';
    setSaving(true); setMessage('');
    try {
      const updated = await apiRequest<Manifest>('/api/v1/system/native-assistants', {
        method: 'PUT', body: JSON.stringify({ agent, revision: dsh ? manifest.dshRevision : manifest.providerRevision, disconnect,
          provider: disconnect ? undefined : { base: `http://127.0.0.1:${Number(dsh ? dshPort : port)}/v1`, model: dsh ? 'deepseek-v4-flash' : model.trim() } }),
      });
      setManifest(updated); setMessage(disconnect ? '已断开，保留原有记录。' : `已保存。打开「我的事务」或主对话即可调用 ${names[agent] || agent}。`);
    } catch (e) { setMessage(e instanceof Error ? e.message : '保存失败，请重新检测。'); }
    finally { setSaving(false); }
  }
  if (hidden) return null;
  return (
    <section className="muse-settings-card" aria-label="原生助手" aria-busy={busy}>
      <div className="muse-settings-card-row">
        <div>
          <strong>原生助手</strong>
          <small>检测只检查程序和协议。</small>
        </div>
        <button type="button" className="muse-soft-pill-sm" disabled={busy || saving} onClick={() => setAttempt(n => n + 1)}>
          <RefreshCw size={13} className={busy ? 'spin' : ''} />
          {busy ? '检测中…' : attempt || message ? '重新检测' : '检测连接'}
        </button>
      </div>
      <div className="muse-settings-stack" aria-live="polite">
        {message && <small>{message}</small>}
        {manifest?.items.map(item => (
          <div key={item.id} className="muse-settings-list-row">
            <div>
              <strong>{names[item.id] || item.id}</strong>
              <small>
                {item.protocol}{item.version ? ` · ${item.version}` : ''}
                {item.features?.length ? ` · 能力: ${item.features.join('/')}` : ''}
              </small>
            </div>
            <small>{busy ? '检测中…' : statusText(item)}</small>
          </div>
        ))}
        {manifest && manifest.providerRevision >= 0 && <details className="codex-local-setup">
          <summary>Codex 本机模型 · {manifest.localCodex?.model || '未开启'}</summary>
          <small>使用兼容 Responses 的本机服务。服务可能转发内容或计费，请确认来源。此处无需填密钥。</small>
          <label>本机端口<input aria-label="本机端口" type="number" min="1" max="65535" value={port} onChange={e=>setPort(e.target.value)}/></label>
          <label>模型名称<input aria-label="本机模型名称" maxLength={100} value={model} onChange={e=>setModel(e.target.value)}/></label>
          <small>仅在事务中确认后发送。更换连接后需新开会话。</small>
          <div className="muse-settings-card-row">
            <button type="button" className="muse-soft-pill-sm" disabled={busy||saving||!Number.isInteger(Number(port))||Number(port)<1||Number(port)>65535||!model.trim()} onClick={()=>void save()}>保存本机连接</button>
            {manifest.localCodex && <button type="button" className="muse-soft-pill-sm" disabled={busy||saving} onClick={()=>void save(true)}>断开连接</button>}
          </div>
        </details>}
        {manifest && manifest.dshRevision >= 0 && <details className="dsh-local-setup">
          <summary>DSH 本机模型 · {manifest.localDsh?.model || '未开启'}</summary>
          <small>需要兼容 Messages 的本机服务，使用 deepseek-v4-flash。只发送已确认的问答，服务可能转发或计费。</small>
          <label>DSH 端口<input type="number" min="1" max="65535" value={dshPort} onChange={e => setDshPort(e.target.value)} /></label>
          <div className="muse-settings-card-row">
            <button type="button" className="muse-soft-pill-sm" disabled={busy || saving || !Number.isInteger(Number(dshPort)) || Number(dshPort) < 1 || Number(dshPort) > 65535} onClick={() => void save(false, 'dsh')}>保存 DSH 连接</button>
            {manifest.localDsh && <button type="button" className="muse-soft-pill-sm" disabled={busy || saving} onClick={() => void save(true, 'dsh')}>断开 DSH</button>}
          </div>
        </details>}
        <details className="codex-local-setup">
          <summary>声明式 ACP 助手清单（已登记 {manifests.filter((m) => m.category === 'assistant').length} 项）</summary>
          <small>补充兼容 ACP 1 stdio 的本机助手（如 Antigravity、WorkBuddy Code、Claude Code、Gemini CLI 或自定义 CLI）。未声明恢复能力时自动降级为单轮，保留原会话与草稿。</small>
          <label>助手 ID<input placeholder="例如 custom-acp" value={customId} onChange={(e) => setCustomId(e.target.value)} /></label>
          <label>显示名称<input placeholder="例如 Custom ACP 助手" value={customName} onChange={(e) => setCustomName(e.target.value)} /></label>
          <label>程序名（不含路径）<input placeholder="例如 agy / claude / gemini" value={customBinary} onChange={(e) => setCustomBinary(e.target.value)} /></label>
          <label>启动参数<input placeholder="--acp" value={customArgs} onChange={(e) => setCustomArgs(e.target.value)} /></label>
          <label className="muse-settings-card-row is-clickable">
            <span>声明支持多轮会话恢复 (thread_resume)</span>
            <input type="checkbox" checked={customResume} onChange={(e) => setCustomResume(e.target.checked)} />
          </label>
          <div className="muse-settings-card-row">
            <button type="button" className="muse-soft-pill-sm" disabled={saving || !customId.trim() || !customName.trim() || !customBinary.trim()} onClick={() => void registerCustomACP()}>
              校验并登记 ACP 清单
            </button>
          </div>
        </details>
      </div>
    </section>
  );
}
