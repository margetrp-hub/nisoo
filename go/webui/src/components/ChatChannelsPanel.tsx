import { Bell, Eye, EyeOff, Plus, Trash2, Users } from 'lucide-react';
import { memo, useCallback, useEffect, useState, type FormEvent } from 'react';
import { apiRequest, collectionItems } from '../lib/api';
import { NisooSelect } from './NisooSelect';

type PlatformRecord = {
  id: string;
  type: string;
  displayName?: string;
  enabled?: boolean;
  credentialConfigured?: boolean;
  settings?: Record<string, unknown>;
  credentialRefs?: Record<string, string>;
};

type PlatformRuntime = {
  id?: string;
  status?: string;
  connected?: boolean;
};

type ChannelKind = 'qq_official' | 'feishu' | 'telegram' | 'discord';

const CHANNEL_PRESETS: Array<{
  kind: ChannelKind;
  label: string;
  defaultId: string;
  defaultName: string;
  idFieldLabel: string;
  idPlaceholder: string;
  secretLabel: string;
  secretCredRef: string;
  secretSlot: string;
  supportsProxy?: boolean;
  hint: string;
}> = [
  {
    kind: 'qq_official',
    label: 'QQ 官方',
    defaultId: 'qq_official',
    defaultName: 'QQ 通知渠道',
    idFieldLabel: 'AppID',
    idPlaceholder: '例如 102030405',
    secretLabel: 'AppSecret',
    secretCredRef: 'NISOO_QQ_SECRET',
    secretSlot: 'secret',
    hint: 'QQ 开放平台获取 AppID 与 AppSecret，填入后自动写入本机凭据保险柜。',
  },
  {
    kind: 'feishu',
    label: '飞书长连接',
    defaultId: 'feishu-main',
    defaultName: '飞书通知渠道',
    idFieldLabel: 'App ID',
    idPlaceholder: '例如 cli_a1b2c3...',
    secretLabel: 'App Secret',
    secretCredRef: 'NISOO_FEISHU_APP_SECRET',
    secretSlot: 'app_secret',
    hint: '免公网域名：飞书开放平台开启长连接与 im.message.receive_v1 事件即可接收提醒与私信。',
  },
  {
    kind: 'telegram',
    label: 'Telegram',
    defaultId: 'telegram-main',
    defaultName: 'Telegram 通知渠道',
    idFieldLabel: 'Bot 用户名（可选）',
    idPlaceholder: '例如 my_nisoo_bot',
    secretLabel: 'Bot Token',
    secretCredRef: 'NISOO_TELEGRAM_BOT_TOKEN',
    secretSlot: 'bot_token',
    supportsProxy: true,
    hint: '由 @BotFather 创建，支持长轮询免公网域名；需要代理时可填写 HTTP 代理地址。',
  },
  {
    kind: 'discord',
    label: 'Discord',
    defaultId: 'discord-main',
    defaultName: 'Discord 通知渠道',
    idFieldLabel: '在线状态文案（可选）',
    idPlaceholder: '值守提醒中',
    secretLabel: 'Bot Token',
    secretCredRef: 'NISOO_DISCORD_BOT_TOKEN',
    secretSlot: 'bot_token',
    supportsProxy: true,
    hint: '在 Discord Developer Portal 开启 Message Content Intent 后填入 Bot Token。',
  },
];

export const ChatChannelsPanel = memo(function ChatChannelsPanel({
  onFeedback,
}: {
  onFeedback?: (msg: string, isErr?: boolean) => void;
}) {
  const [platforms, setPlatforms] = useState<PlatformRecord[]>([]);
  const [runtimeMap, setRuntimeMap] = useState<Record<string, PlatformRuntime>>({});
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [addOpen, setAddOpen] = useState(false);
  const [kind, setKind] = useState<ChannelKind>('feishu');
  const [primaryInput, setPrimaryInput] = useState('');
  const [secretInput, setSecretInput] = useState('');
  const [proxyInput, setProxyInput] = useState('');
  const [channelMode, setChannelMode] = useState<'notify_dm' | 'group_bot'>('notify_dm');
  const [showSecret, setShowSecret] = useState(false);
  const [confirmDeleteId, setConfirmDeleteId] = useState('');

  const preset = CHANNEL_PRESETS.find((p) => p.kind === kind) || CHANNEL_PRESETS[0];

  const loadChannels = useCallback(async (signal?: AbortSignal) => {
    try {
      const [listRes, rtRes] = await Promise.all([
        apiRequest<unknown>('/api/v1/platforms', { signal }).catch(() => null),
        apiRequest<unknown>('/api/v1/platforms/runtime-status', { signal }).catch(() => null),
      ]);
      if (signal?.aborted) return;
      setPlatforms(listRes ? collectionItems<PlatformRecord>(listRes) : []);
      const rtList = rtRes ? collectionItems<PlatformRuntime>(rtRes) : [];
      const nextMap: Record<string, PlatformRuntime> = {};
      for (const item of rtList) {
        if (item.id) nextMap[item.id] = item;
      }
      setRuntimeMap(nextMap);
    } finally {
      if (!signal?.aborted) setLoading(false);
    }
  }, []);

  useEffect(() => {
    const controller = new AbortController();
    void loadChannels(controller.signal);
    return () => controller.abort();
  }, [loadChannels]);

  const handleSaveChannel = async (ev: FormEvent) => {
    ev.preventDefault();
    const cleanPrimary = primaryInput.trim();
    const cleanSecret = secretInput.trim();
    if ((kind === 'qq_official' || kind === 'feishu') && !cleanPrimary) {
      onFeedback?.(`请填写 ${preset.idFieldLabel}`, true);
      return;
    }
    if (!cleanSecret) {
      onFeedback?.(`请填写 ${preset.secretLabel}`, true);
      return;
    }
    setBusy(true);
    try {
      // 1. Save secret safely into managed credential store (never plaintext in platform row)
      await apiRequest(`/api/v1/credentials/${encodeURIComponent(preset.secretCredRef)}`, {
        method: 'PUT',
        body: JSON.stringify({ value: cleanSecret }),
      });

      // 2. Build platform payload (default: notify/DM only; group bot mode is opt-in)
      const existing = platforms.find((p) => p.id === preset.defaultId);
      const enableGroupBot = channelMode === 'group_bot';
      let settings: Record<string, unknown> = {};
      if (kind === 'qq_official') {
        settings = {
          appid: cleanPrimary,
          admin_openids: '',
          enable_group_c2c: enableGroupBot,
          enable_guild_direct_message: true,
        };
      } else if (kind === 'feishu') {
        settings = {
          app_id: cleanPrimary,
          admin_open_ids: '',
          enable_group_chat: enableGroupBot,
          region: 'feishu',
        };
      } else if (kind === 'telegram') {
        settings = {
          bot_username: cleanPrimary.replace(/^@/, ''),
          admin_ids: '',
          enable_group_chat: enableGroupBot,
          http_proxy: proxyInput.trim(),
        };
      } else {
        settings = {
          enable_group_chat: enableGroupBot,
          allow_channel_ids: '',
          admin_ids: '',
          http_proxy: proxyInput.trim(),
          discord_activity_name: cleanPrimary || '值守提醒中',
          discord_api_base_url: '',
          discord_gateway_url: '',
        };
      }

      const body = {
        id: preset.defaultId,
        type: kind,
        displayName: preset.defaultName,
        enabled: true,
        settings,
        credentialRefs: { [preset.secretSlot]: preset.secretCredRef },
      };

      if (existing) {
        await apiRequest(`/api/v1/platforms/${encodeURIComponent(existing.id)}`, {
          method: 'PUT',
          body: JSON.stringify(body),
        });
      } else {
        await apiRequest('/api/v1/platforms', {
          method: 'POST',
          body: JSON.stringify(body),
        });
      }

      setPrimaryInput('');
      setSecretInput('');
      setProxyInput('');
      setChannelMode('notify_dm');
      setAddOpen(false);
      await loadChannels();
      onFeedback?.(`已接入「${preset.defaultName}」（${enableGroupBot ? '已开启群聊机器人模式' : '仅通知与私信模式'}）。`);
    } catch (err) {
      onFeedback?.(err instanceof Error ? err.message : '接入通知渠道失败', true);
    } finally {
      setBusy(false);
    }
  };

  const isGroupBotEnabled = (p: PlatformRecord): boolean => {
    const s = p.settings || {};
    if (p.type === 'qq_official') return Boolean(s.enable_group_c2c);
    return Boolean(s.enable_group_chat);
  };

  const handleToggleGroupBotMode = async (p: PlatformRecord) => {
    const nextGroup = !isGroupBotEnabled(p);
    const nextSettings: Record<string, unknown> = { ...(p.settings || {}) };
    if (p.type === 'qq_official') nextSettings.enable_group_c2c = nextGroup;
    else nextSettings.enable_group_chat = nextGroup;
    setBusy(true);
    try {
      await apiRequest(`/api/v1/platforms/${encodeURIComponent(p.id)}`, {
        method: 'PUT',
        body: JSON.stringify({
          type: p.type,
          displayName: p.displayName || p.id,
          enabled: Boolean(p.enabled),
          settings: nextSettings,
          credentialRefs: p.credentialRefs || {},
        }),
      });
      await loadChannels();
      onFeedback?.(
        nextGroup
          ? `「${p.displayName || p.id}」已开启群聊机器人模式`
          : `「${p.displayName || p.id}」已切回仅通知与私信模式`,
      );
    } catch (err) {
      onFeedback?.(err instanceof Error ? err.message : '切换渠道模式失败', true);
    } finally {
      setBusy(false);
    }
  };

  const handleTogglePlatform = async (p: PlatformRecord) => {
    setBusy(true);
    try {
      await apiRequest(`/api/v1/platforms/${encodeURIComponent(p.id)}`, {
        method: 'PUT',
        body: JSON.stringify({
          type: p.type,
          displayName: p.displayName || p.id,
          enabled: !p.enabled,
          settings: p.settings || {},
          credentialRefs: p.credentialRefs || {},
        }),
      });
      await loadChannels();
      onFeedback?.(!p.enabled ? `已启用「${p.displayName || p.id}」` : `已停用「${p.displayName || p.id}」`);
    } catch (err) {
      onFeedback?.(err instanceof Error ? err.message : '切换渠道状态失败', true);
    } finally {
      setBusy(false);
    }
  };

  const handleDeletePlatform = async (p: PlatformRecord) => {
    if (confirmDeleteId !== p.id) {
      setConfirmDeleteId(p.id);
      return;
    }
    setBusy(true);
    setConfirmDeleteId('');
    try {
      await apiRequest(`/api/v1/platforms/${encodeURIComponent(p.id)}`, { method: 'DELETE' });
      await loadChannels();
      onFeedback?.(`已移除渠道「${p.displayName || p.id}」`);
    } catch (err) {
      onFeedback?.(err instanceof Error ? err.message : '移除渠道失败（内置默认项可选择停用）', true);
    } finally {
      setBusy(false);
    }
  };

  return (
    <section className="nisoo-token-pool-card" aria-label="通知渠道管理">
      <div className="nisoo-tp-head">
        <div className="nisoo-tp-title-row">
          <Bell size={14} aria-hidden="true" />
          <strong>通知渠道（QQ / 飞书 / Telegram / Discord）</strong>
          <span className="nisoo-tp-count tabular-nums">{platforms.filter((p) => p.enabled).length}/{platforms.length}</span>
        </div>
        <button
          type="button"
          className={addOpen ? 'nisoo-soft-pill-sm' : 'nisoo-primary-pill-sm'}
          aria-expanded={addOpen}
          onClick={() => setAddOpen((v) => !v)}
        >
          {addOpen ? '收起' : <><Plus size={13} /> 接入通知渠道</>}
        </button>
      </div>

      {addOpen ? (
        <form className="nisoo-tp-add-form" onSubmit={(ev) => void handleSaveChannel(ev)}>
          <div className="nisoo-tp-preset-row" role="group" aria-label="选择通知渠道平台">
            {CHANNEL_PRESETS.map((item) => (
              <button
                key={item.kind}
                type="button"
                className={`nisoo-tp-preset-pill${kind === item.kind ? ' is-active' : ''}`}
                onClick={() => {
                  setKind(item.kind);
                  setPrimaryInput('');
                  setSecretInput('');
                }}
              >
                {item.label}
              </button>
            ))}
          </div>

          <p className="nisoo-tp-sub">{preset.hint}</p>

          <div className="nisoo-tp-field-grid">
            <label className="nisoo-tp-field">
              <span>{preset.idFieldLabel}</span>
              <input
                type="text"
                value={primaryInput}
                onChange={(e) => setPrimaryInput(e.target.value)}
                placeholder={preset.idPlaceholder}
                required={kind === 'qq_official' || kind === 'feishu'}
              />
            </label>

            <label className="nisoo-tp-field">
              <span>{preset.secretLabel}</span>
              <div className="nisoo-tp-key-wrap">
                <input
                  type={showSecret ? 'text' : 'password'}
                  autoComplete="new-password"
                  value={secretInput}
                  onChange={(e) => setSecretInput(e.target.value)}
                  placeholder="粘贴密钥 / Token"
                  required
                />
                <button
                  type="button"
                  className="nisoo-tp-key-eye"
                  onClick={() => setShowSecret((v) => !v)}
                  aria-label={showSecret ? '隐藏密钥' : '显示密钥'}
                >
                  {showSecret ? <EyeOff size={13} /> : <Eye size={13} />}
                </button>
              </div>
            </label>

            {preset.supportsProxy ? (
              <label className="nisoo-tp-field is-full">
                <span>HTTP 代理地址（可选，直连留空）</span>
                <input
                  type="text"
                  value={proxyInput}
                  onChange={(e) => setProxyInput(e.target.value)}
                  placeholder="例如 http://127.0.0.1:7890"
                />
              </label>
            ) : null}

            <div className="nisoo-tp-field is-full">
              <span>渠道模式</span>
              <NisooSelect
                ariaLabel="通知渠道模式"
                value={channelMode}
                onChange={(next) => setChannelMode(next as 'notify_dm' | 'group_bot')}
                options={[
                  { value: 'notify_dm', label: '仅通知与私信（默认 · 推送任务提醒、审批与主人私聊）' },
                  { value: 'group_bot', label: '群聊机器人模式（额外允许在群聊中被 @ 闲聊互动）' },
                ]}
              />
            </div>
          </div>

          <div className="nisoo-tp-form-actions">
            <span className="nisoo-tp-sub">群聊机器人仅作为渠道下的可选模式，随时可一键开关</span>
            <button type="submit" className="nisoo-primary-pill-sm" disabled={busy}>
              {busy ? '保存中…' : '保存并启用'}
            </button>
          </div>
        </form>
      ) : null}

      {loading ? (
        <div className="nisoo-tp-empty">正在读取已配置渠道…</div>
      ) : platforms.length === 0 ? (
        <div className="nisoo-tp-empty">暂未接入外部通知渠道。点击右上角「接入通知渠道」用于接收任务推送、审批提醒与私信，按需开启群聊机器人模式。</div>
      ) : (
        <ul className="nisoo-tp-list" aria-label="已接入的通知渠道列表">
          {platforms.map((p) => {
            const rt = runtimeMap[p.id];
            const online = Boolean(rt?.connected || rt?.status === 'connected');
            const groupModeOn = isGroupBotEnabled(p);
            const dotClass = !p.enabled ? 'is-muted' : online ? 'is-ok' : 'is-warn';
            const isConfirmDel = confirmDeleteId === p.id;
            return (
              <li key={p.id} className={`nisoo-tp-row${!p.enabled ? ' is-disabled' : ''}`}>
                <span className={`nisoo-status-circle ${dotClass}`} aria-hidden="true" />
                <div className="nisoo-tp-info">
                  <div className="nisoo-tp-name-line">
                    <strong>{p.displayName || p.id}</strong>
                    <span className="nisoo-tp-kind">{groupModeOn ? '群聊机器人模式' : '通知 / 私信'}</span>
                  </div>
                  <span className="nisoo-tp-sub">
                    {p.type} · {p.credentialConfigured ? '凭据已就绪' : '缺少凭据'} · {online ? '在线' : p.enabled ? '已启用待连接' : '已停用'}
                  </span>
                </div>
                <div className="nisoo-tp-ops">
                  <button
                    type="button"
                    className="nisoo-soft-pill-sm"
                    disabled={busy || !p.enabled}
                    onClick={() => void handleToggleGroupBotMode(p)}
                    title={
                      !p.enabled
                        ? '请先启用此通知渠道后再切换模式'
                        : groupModeOn
                          ? '当前开启群聊机器人模式，点击切回仅通知与私信'
                          : '点击开启群聊机器人模式'
                    }
                  >
                    <Users size={12} aria-hidden="true" /> {groupModeOn ? '群聊模式' : '仅通知'}
                  </button>
                  {p.id !== 'qq_official' ? (
                    <button
                      type="button"
                      className={`nisoo-tp-del-btn${isConfirmDel ? ' is-confirm' : ''}`}
                      disabled={busy}
                      onClick={() => void handleDeletePlatform(p)}
                      onBlur={() => {
                        if (isConfirmDel) setConfirmDeleteId('');
                      }}
                      title={isConfirmDel ? '再次点击确认移除' : '移除此渠道'}
                    >
                      {isConfirmDel ? <span>确认删</span> : <Trash2 size={12.5} />}
                    </button>
                  ) : null}
                  <button
                    type="button"
                    role="switch"
                    aria-checked={Boolean(p.enabled)}
                    className={`nisoo-tp-toggle${p.enabled ? ' is-on' : ''}`}
                    disabled={busy}
                    onClick={() => void handleTogglePlatform(p)}
                    aria-label={p.enabled ? `停用 ${p.displayName || p.id}` : `启用 ${p.displayName || p.id}`}
                  >
                    <span />
                  </button>
                </div>
              </li>
            );
          })}
        </ul>
      )}
    </section>
  );
});
