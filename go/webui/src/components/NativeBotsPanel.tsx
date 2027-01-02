import { Bot, Eye, EyeOff, Plus, Server } from 'lucide-react';
import { memo, useCallback, useEffect, useState, type FormEvent } from 'react';
import { apiRequest } from '../lib/api';
import {
  defaultBot2ApiGatewayState,
  fetchBot2ApiConfig,
  mergeBot2ApiGatewayState,
  probeBot2ApiGateway,
  saveBot2ApiConfig,
  type Bot2ApiGatewayState,
} from '../lib/bot2apiClient';

type MuseBotState = {
  enabled: boolean;
  mode: 'responses_api' | 'space_webhook';
  apiBase: string;
  model: string;
  credentialRef: string;
  spaceWebhookUrl: string;
  revision: number;
  credentialReady: boolean;
};

export const NativeBotsPanel = memo(function NativeBotsPanel({
  onFeedback,
  onChanged,
  onJumpModels,
}: {
  onFeedback?: (msg: string, isErr?: boolean) => void;
  onChanged?: () => void;
  onJumpModels?: () => void;
}) {
  const [b2a, setB2a] = useState<Bot2ApiGatewayState>(defaultBot2ApiGatewayState);
  const [b2aKeyInput, setB2aKeyInput] = useState('');
  const [showB2aKey, setShowB2aKey] = useState(false);
  const [b2aBusy, setB2aBusy] = useState(false);

  const [muse, setMuse] = useState<MuseBotState>({
    enabled: false,
    mode: 'responses_api',
    apiBase: 'https://api.meta.ai/v1',
    model: 'nisoo-wonder-1.0',
    credentialRef: 'NISOO_MUSE_API_KEY',
    spaceWebhookUrl: '',
    revision: 0,
    credentialReady: false,
  });
  const [apiKeyInput, setApiKeyInput] = useState('');
  const [showKey, setShowKey] = useState(false);
  const [busy, setBusy] = useState(false);

  const loadMuse = useCallback(async (signal?: AbortSignal) => {
    try {
      const res = await apiRequest<Partial<MuseBotState>>('/api/v1/native-bots/muse', { signal });
      if (signal?.aborted || !res) return;
      setMuse((prev) => ({
        enabled: Boolean(res.enabled),
        mode: res.mode === 'space_webhook' ? 'space_webhook' : 'responses_api',
        apiBase: res.apiBase || prev.apiBase,
        model: res.model || prev.model,
        credentialRef: res.credentialRef || prev.credentialRef,
        spaceWebhookUrl: res.spaceWebhookUrl || '',
        revision: Number(res.revision || 0),
        credentialReady: Boolean(res.credentialReady),
      }));
    } catch {
      // keep defaults
    }
  }, []);

  const loadBot2Api = useCallback(async (signal?: AbortSignal) => {
    try {
      const res = await fetchBot2ApiConfig(signal);
      if (signal?.aborted || !res) return;
      setB2a((prev) => mergeBot2ApiGatewayState(prev, res));
    } catch {
      // keep defaults
    }
  }, []);

  useEffect(() => {
    const controller = new AbortController();
    void loadBot2Api(controller.signal);
    void loadMuse(controller.signal);
    return () => controller.abort();
  }, [loadBot2Api, loadMuse]);

  const handleSaveBot2Api = async (ev: FormEvent) => {
    ev.preventDefault();
    setB2aBusy(true);
    try {
      const updated = await saveBot2ApiConfig({
        baseUrl: b2a.baseUrl,
        credentialRef: b2a.credentialRef,
        apiKey: b2aKeyInput,
        enabled: true,
        syncMuseNativeBot: b2a.syncMuseNativeBot,
      });
      setB2a((prev) => mergeBot2ApiGatewayState(prev, { ...updated, enabled: updated?.enabled ?? true }));
      setB2aKeyInput('');
      void loadMuse();
      onFeedback?.('已保存并启用 bot2api 多 Bot 网关（密钥已托管写入本机保险柜）。');
      onChanged?.();
    } catch (err) {
      onFeedback?.(err instanceof Error ? err.message : '保存 bot2api 网关失败', true);
    } finally {
      setB2aBusy(false);
    }
  };

  const handleProbeBot2Api = async () => {
    setB2aBusy(true);
    try {
      const res = await probeBot2ApiGateway({
        baseUrl: b2a.baseUrl,
        apiKey: b2aKeyInput,
        credentialRef: b2a.credentialRef,
      });
      onFeedback?.(res.reason || (res.ok ? 'bot2api 网关探活正常' : 'bot2api 探活未就绪'), !res.ok);
    } catch (err) {
      onFeedback?.(err instanceof Error ? err.message : 'bot2api 探活失败', true);
    } finally {
      setB2aBusy(false);
    }
  };

  const handleSave = async (ev: FormEvent) => {
    ev.preventDefault();
    setBusy(true);
    try {
      const payload: Record<string, unknown> = {
        mode: muse.mode,
        apiBase: muse.apiBase.trim(),
        model: muse.model.trim(),
        credentialRef: muse.credentialRef.trim() || 'NISOO_MUSE_API_KEY',
        spaceWebhookUrl: muse.spaceWebhookUrl.trim(),
        enabled: true,
        revision: muse.revision,
      };
      if (apiKeyInput.trim()) {
        payload.apiKey = apiKeyInput.trim();
      }
      const updated = await apiRequest<Partial<MuseBotState>>('/api/v1/native-bots/muse', {
        method: 'PUT',
        body: JSON.stringify(payload),
      });
      setMuse((prev) => ({
        ...prev,
        enabled: Boolean(updated.enabled),
        revision: Number(updated.revision ?? prev.revision + 1),
        credentialReady: Boolean(updated.credentialReady),
      }));
      setApiKeyInput('');
      onFeedback?.('已保存并启用「Meta Muse 原生 Bot」（密钥已托管写入本机保险柜）。');
      onChanged?.();
    } catch (err) {
      onFeedback?.(err instanceof Error ? err.message : '保存 Meta Muse 连接失败', true);
    } finally {
      setBusy(false);
    }
  };

  const handleToggleEnabled = async (nextEnabled: boolean) => {
    setBusy(true);
    try {
      const updated = await apiRequest<Partial<MuseBotState>>('/api/v1/native-bots/muse', {
        method: 'PUT',
        body: JSON.stringify({
          mode: muse.mode,
          apiBase: muse.apiBase.trim(),
          model: muse.model.trim(),
          credentialRef: muse.credentialRef.trim() || 'NISOO_MUSE_API_KEY',
          spaceWebhookUrl: muse.spaceWebhookUrl.trim(),
          enabled: nextEnabled,
          revision: muse.revision,
        }),
      });
      setMuse((prev) => ({
        ...prev,
        enabled: Boolean(updated.enabled),
        revision: Number(updated.revision ?? prev.revision + 1),
      }));
      onFeedback?.(nextEnabled ? '已启用 Meta Muse 原生 Bot' : '已停用 Meta Muse 原生 Bot');
      onChanged?.();
    } catch (err) {
      onFeedback?.(err instanceof Error ? err.message : '切换状态失败', true);
    } finally {
      setBusy(false);
    }
  };

  const handleProbe = async () => {
    setBusy(true);
    try {
      const res = await apiRequest<{ status?: string; reachable?: boolean; reason?: string }>(
        '/api/v1/native-bots/muse/probe',
        { method: 'POST' },
      );
      const ok = Boolean(res.reachable || res.status === 'ready');
      onFeedback?.(res.reason || `探活状态：${res.status || 'unknown'}`, !ok);
    } catch (err) {
      onFeedback?.(err instanceof Error ? err.message : '探活失败', true);
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="nisoo-settings-stack">
      <div className="nisoo-settings-group-label">bot2api 统一多 Bot 网关</div>
      <form className="nisoo-settings-card" onSubmit={(ev) => void handleSaveBot2Api(ev)} aria-label="bot2api 网关配置">
        <div className="nisoo-settings-card-row">
          <div style={{ display: 'flex', alignItems: 'center', gap: 10 }}>
            <Server size={16} aria-hidden="true" />
            <div>
              <strong>bot2api 网关（10 平台合一）</strong>
              <small>一次接入 Meta Muse、Grok Bot、Hark、Cue · Manus、ChatGPT · Dot、小豆、Hermes、Gemini、OpenClaw 与 Claude Cowork</small>
            </div>
          </div>
          <span className={`nisoo-pill-badge${b2a.enabled && b2a.credentialReady ? ' is-ok' : ''}`}>
            {b2a.enabled && b2a.credentialReady ? '已启用' : '待配置'}
          </span>
        </div>

        <span className="nisoo-settings-divider" />

        <div className="nisoo-tp-field-grid">
          <label className="nisoo-tp-field">
            <span>网关地址</span>
            <input
              type="url"
              value={b2a.baseUrl}
              onChange={(e) => setB2a((cur) => ({ ...cur, baseUrl: e.target.value }))}
              placeholder="http://127.0.0.1:18610 或 Tailscale 地址"
              required
            />
          </label>
          <label className="nisoo-tp-field">
            <span>API Key（{b2a.credentialReady ? '已配置，留空沿用' : 'sk-b2a-... 或主密钥'}）</span>
            <div className="nisoo-tp-key-wrap">
              <input
                type={showB2aKey ? 'text' : 'password'}
                autoComplete="new-password"
                value={b2aKeyInput}
                onChange={(e) => setB2aKeyInput(e.target.value)}
                placeholder={b2a.credentialReady ? '已配置（留空保持不变）' : '粘贴 bot2api 密钥…'}
              />
              <button
                type="button"
                className="nisoo-tp-key-eye"
                onClick={() => setShowB2aKey((v) => !v)}
                aria-label={showB2aKey ? '隐藏密钥' : '显示密钥'}
              >
                {showB2aKey ? <EyeOff size={13} /> : <Eye size={13} />}
              </button>
            </div>
          </label>
        </div>

        <div className="nisoo-tp-form-actions">
          <span className={`nisoo-pill-badge${b2a.credentialReady ? ' is-ok' : ''}`}>
            {b2a.credentialReady ? '凭据已就绪' : '待填入密钥'}
          </span>
          <div className="nisoo-tp-form-btns">
            <button type="button" className="nisoo-soft-pill-sm" disabled={b2aBusy} onClick={() => void handleProbeBot2Api()}>
              探活发现
            </button>
            <button type="submit" className="nisoo-primary-pill-sm" disabled={b2aBusy}>
              {b2aBusy ? '保存中…' : '保存并启用'}
            </button>
          </div>
        </div>
      </form>

      <div className="nisoo-settings-group-label">Meta Muse 原生 Bot</div>
      <form className="nisoo-settings-card" onSubmit={(ev) => void handleSave(ev)} aria-label="Meta Muse 原生 Bot 配置">
        <div className="nisoo-settings-card-row">
          <div style={{ display: 'flex', alignItems: 'center', gap: 10 }}>
            <Bot size={16} aria-hidden="true" />
            <div>
              <strong>Meta Muse 原生连接</strong>
              <small>作为独立重活执行手或在侧栏直连 1 对 1 对话，厂商云端环境由 Muse 自行管理</small>
            </div>
          </div>
          <button
            type="button"
            role="switch"
            aria-checked={muse.enabled}
            className={`nisoo-tp-toggle${muse.enabled ? ' is-on' : ''}`}
            disabled={busy}
            onClick={() => void handleToggleEnabled(!muse.enabled)}
            aria-label={muse.enabled ? '停用 Meta Muse 原生 Bot' : '启用 Meta Muse 原生 Bot'}
          >
            <span />
          </button>
        </div>

        <span className="nisoo-settings-divider" />

        <div className="nisoo-tp-preset-row" role="group" aria-label="连接协议模式">
          <button
            type="button"
            className={`nisoo-tp-preset-pill${muse.mode === 'responses_api' ? ' is-active' : ''}`}
            onClick={() => setMuse((m) => ({ ...m, mode: 'responses_api' }))}
          >
            Responses API（多轮直连）
          </button>
          <button
            type="button"
            className={`nisoo-tp-preset-pill${muse.mode === 'space_webhook' ? ' is-active' : ''}`}
            onClick={() => setMuse((m) => ({ ...m, mode: 'space_webhook' }))}
          >
            Space Webhook（异步回执）
          </button>
        </div>

        <div className="nisoo-tp-field-grid">
          {muse.mode === 'responses_api' ? (
            <>
              <label className="nisoo-tp-field">
                <span>API 地址</span>
                <input
                  type="url"
                  value={muse.apiBase}
                  onChange={(e) => setMuse((m) => ({ ...m, apiBase: e.target.value }))}
                  placeholder="https://api.meta.ai/v1"
                  required
                />
              </label>
              <label className="nisoo-tp-field">
                <span>Bot 模型标识</span>
                <input
                  type="text"
                  value={muse.model}
                  onChange={(e) => setMuse((m) => ({ ...m, model: e.target.value }))}
                  placeholder="nisoo-wonder-1.0"
                  required
                />
              </label>
            </>
          ) : (
            <label className="nisoo-tp-field is-full">
              <span>Space Webhook 地址</span>
              <input
                type="url"
                value={muse.spaceWebhookUrl}
                onChange={(e) => setMuse((m) => ({ ...m, spaceWebhookUrl: e.target.value }))}
                placeholder="https://..."
                required
              />
            </label>
          )}

          <label className="nisoo-tp-field is-full">
            <span>Bot API Key（自动安全托管写入本机保险柜；{muse.credentialReady ? '留空沿用已有密钥' : '首次必填'}）</span>
            <div className="nisoo-tp-key-wrap">
              <input
                type={showKey ? 'text' : 'password'}
                autoComplete="new-password"
                value={apiKeyInput}
                onChange={(e) => setApiKeyInput(e.target.value)}
                placeholder={muse.credentialReady ? '已配置（留空保持不变，输入新值可覆盖）' : '粘贴 Muse Bot 密钥…'}
              />
              <button
                type="button"
                className="nisoo-tp-key-eye"
                onClick={() => setShowKey((v) => !v)}
                aria-label={showKey ? '隐藏密钥' : '显示密钥'}
              >
                {showKey ? <EyeOff size={13} /> : <Eye size={13} />}
              </button>
            </div>
          </label>
        </div>

        <div className="nisoo-tp-form-actions">
          <span className={`nisoo-pill-badge${muse.credentialReady ? ' is-ok' : ''}`}>
            {muse.credentialReady ? '凭据已就绪' : '待填入密钥'}
          </span>
          <div className="nisoo-tp-form-btns">
            <button type="button" className="nisoo-soft-pill-sm" disabled={busy} onClick={() => void handleProbe()}>
              只读探活
            </button>
            <button type="submit" className="nisoo-primary-pill-sm" disabled={busy}>
              {busy ? '保存中…' : '保存并启用'}
            </button>
          </div>
        </div>
      </form>

      <div className="nisoo-settings-group-label">兼容网关</div>
      <section className="nisoo-settings-card">
        <div className="nisoo-settings-card-row">
          <div>
            <strong>添加其他 OpenAI / Responses 兼容外部 Bot</strong>
            <small>任意支持标准中转接口的外部智能体网关，可在「供应商」中作为独立通道接入并参与路由调度</small>
          </div>
          {onJumpModels ? (
            <button type="button" className="nisoo-soft-pill-sm" onClick={onJumpModels}>
              <Plus size={13} /> 前往添加
            </button>
          ) : null}
        </div>
      </section>
    </div>
  );
});
