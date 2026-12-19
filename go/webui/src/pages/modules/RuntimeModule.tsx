import { Check, MessageSquarePlus, Pencil, Play, Plus, Route, Sparkles, Trash2, X } from 'lucide-react';
import { useEffect, useState, type FormEvent } from 'react';
import { Button, Panel, PanelHeading } from '../../components/ui';
import { apiRequest, collectionItems, type JsonMap, type ModuleData } from '../../lib/api';
import { PolicyPanel } from './PolicyPanel';
import {
  asRecord,
  CollapsiblePanel,
  EmptyState,
  enabled,
  endpoint,
  itemId,
  MetricRail,
  ModuleShell,
  number,
  RecordRow,
  RecordTable,
  SectionTabs,
  text,
  WorkspaceHeader,
  WorkspaceSplit,
  type RenderContext,
} from './shared';

const RUNTIME_TABS = new Set(['instances', 'channels', 'chat', 'notify']);

export function RuntimeModule({ data, ctx }: { data: ModuleData; ctx: RenderContext }) {
  const instances = collectionItems<JsonMap>(data.agentInstances);
  const platforms = collectionItems<JsonMap>(data.platforms);
  const runtime = collectionItems<JsonMap>(data.platformRuntime);
  const platformCatalog = collectionItems<JsonMap>(data.platformCatalog);
  const people = collectionItems<JsonMap>(data.personas);
  const templates = collectionItems<JsonMap>(data.agentPolicyTemplates);
  const groupSlang = collectionItems<JsonMap>(data.groupSlang);
  const theaterInitial = asRecord(data.theaterPolicy);
  const policies = Object.fromEntries(collectionItems<JsonMap>(data.integrations).map((entry) => [text(entry.id), asRecord(entry.config)]));

  const [modelInstance, setModelInstance] = useState<{ id: string; name: string } | null>(null);

  // Group slang state
  const [slangGroupRef, setSlangGroupRef] = useState('*');
  const [slangTerm, setSlangTerm] = useState('');
  const [slangMeaning, setSlangMeaning] = useState('');
  const [slangExample, setSlangExample] = useState('');
  const [slangBusy, setSlangBusy] = useState(false);

  // Daily theater state
  const [theaterEnabled, setTheaterEnabled] = useState(theaterInitial.enabled !== false);
  const [theaterMaxPerDay, setTheaterMaxPerDay] = useState(String(theaterInitial.maxPerDay || 2));
  const [theaterQuietStart, setTheaterQuietStart] = useState(text(theaterInitial.quietStart, '23:30'));
  const [theaterQuietEnd, setTheaterQuietEnd] = useState(text(theaterInitial.quietEnd, '08:00'));
  const [theaterBusy, setTheaterBusy] = useState(false);
  const [theaterNotice, setTheaterNotice] = useState('');

  const runtimeMap = new Map(runtime.map((item) => [text(item.id), item]));
  const active = RUNTIME_TABS.has(ctx.tab)
    ? ctx.tab
    : ctx.tab === 'community' || ctx.tab === 'commands'
      ? 'chat'
      : 'instances';
  const onlinePlatforms = runtime.filter((r) => text(r.status) === 'connected').length;

  const submitSlang = async (event: FormEvent) => {
    event.preventDefault();
    if (!slangTerm.trim() || !slangMeaning.trim() || slangBusy) return;
    setSlangBusy(true);
    try {
      await apiRequest('/api/v1/group-slang', {
        method: 'POST',
        body: JSON.stringify({
          groupRef: slangGroupRef.trim() || '*',
          term: slangTerm.trim(),
          meaning: slangMeaning.trim(),
          example: slangExample.trim(),
          status: 'active',
        }),
      });
      setSlangTerm('');
      setSlangMeaning('');
      setSlangExample('');
      ctx.notify?.('群黑话词条已入库并即时生效。');
      ctx.reload();
    } catch (cause) {
      ctx.notify?.(cause instanceof Error ? cause.message : '保存群梗词条失败', true);
    } finally {
      setSlangBusy(false);
    }
  };

  const saveTheaterPolicy = async (event: FormEvent) => {
    event.preventDefault();
    if (theaterBusy) return;
    setTheaterBusy(true);
    setTheaterNotice('');
    try {
      await apiRequest('/api/v1/companion/theater/policy', {
        method: 'PUT',
        body: JSON.stringify({
          enabled: theaterEnabled,
          maxPerDay: Math.max(1, Number(theaterMaxPerDay) || 2),
          quietStart: theaterQuietStart.trim() || '23:30',
          quietEnd: theaterQuietEnd.trim() || '08:00',
        }),
      });
      setTheaterNotice('每日角色小剧场策略已保存并生效。');
      ctx.reload();
    } catch (cause) {
      setTheaterNotice(cause instanceof Error ? cause.message : '保存小剧场策略失败');
    } finally {
      setTheaterBusy(false);
    }
  };

  const triggerTheaterOnce = async () => {
    if (theaterBusy) return;
    setTheaterBusy(true);
    setTheaterNotice('');
    try {
      const res = await apiRequest<JsonMap>('/api/v1/companion/theater/trigger?force=1', { method: 'POST', body: '{}' });
      setTheaterNotice(text(res.summary || res.message, '已手动触发一次角色小剧场互动检查。'));
    } catch (cause) {
      setTheaterNotice(cause instanceof Error ? cause.message : '触发小剧场失败');
    } finally {
      setTheaterBusy(false);
    }
  };

  return (
    <ModuleShell accent="green">
      <WorkspaceHeader
        title="渠道"
        subtitle="管理机器人运行实例、QQ/飞书/TG/Discord 渠道连接、群聊拟人节奏（含群梗小剧场与命令）与多渠道告警通知。"
        badge={
          <span className={`ws-header-badge ${onlinePlatforms > 0 ? 'is-ok' : ''}`}>
            在线渠道 {onlinePlatforms} / {platforms.length}
          </span>
        }
        actions={
          active === 'channels' ? (
            <Button
              variant="primary"
              icon={<Plus size={15} />}
              onClick={() =>
                ctx.openEditor(
                  '新增平台连接器',
                  { id: crypto.randomUUID(), type: 'aiocqhttp', displayName: '', enabled: false, settings: {}, credentialRefs: {} },
                  '/api/v1/platforms',
                  'POST',
                )
              }
            >
              新增平台连接器
            </Button>
          ) : (
            <Button
              variant="primary"
              icon={<Plus size={15} />}
              onClick={() =>
                ctx.openEditor(
                  '新增运行实例',
                  { id: crypto.randomUUID(), displayName: '', personaId: text(people[0]?.id, ''), policyTemplateId: '', enabled: false },
                  '/api/v1/agent-instances',
                  'POST',
                )
              }
            >
              新增运行实例
            </Button>
          )
        }
      />

      <MetricRail
        items={[
          { label: '启用实例', value: `${number(instances.filter((item) => enabled(item.enabled)).length)} / ${number(instances.length)}`, note: '支持多群多角色分身' },
          {
            label: '渠道连接',
            value: `${number(onlinePlatforms)} / ${number(platforms.length)}`,
            tone: onlinePlatforms > 0 ? 'ok' : 'idle',
            note: '实时连接 / 已登记',
          },
          { label: '群梗黑话', value: number(groupSlang.length), note: '帮助群聊读懂内部梗' },
          { label: '策略模板', value: number(templates.length), note: '实例权限与隔离基线' },
        ]}
      />

      <SectionTabs
        label="渠道子视图"
        active={active}
        onChange={ctx.setTab}
        tabs={[
          { id: 'instances', label: '机器人', count: instances.length },
          { id: 'channels', label: '渠道连接', count: platforms.length },
          { id: 'chat', label: '群聊策略', count: groupSlang.length },
          { id: 'notify', label: '通知' },
        ]}
      />

      {active === 'instances' ? (
        <WorkspaceSplit
          ratio="wide"
          primary={
            <Panel accent="green">
              <PanelHeading title="机器人运行实例" description="每个实例绑定独立值班角色、记忆命名空间与闲置切回策略。" />
              <div className="module-record-list">
                {instances.map((instance) => {
                  const persona = people.find((item) => text(item.id) === text(instance.personaId));
                  const overrides = asRecord(instance.overrides);
                  const defaultPID = text(overrides.defaultPersonaId, '');
                  const idleMinutes = Number(overrides.idleRevertMinutes || 0);
                  const defaultPersona = defaultPID ? people.find((item) => text(item.id) === defaultPID) : undefined;
                  const meta = [`策略 ${text(instance.policyTemplateId, '未绑定')}`];
                  if (defaultPID && idleMinutes > 0) {
                    meta.push(`闲置 ${idleMinutes} 分钟切回 ${text(defaultPersona?.name, defaultPID)}`);
                  }
                  meta.push(text(instance.updatedAt, '未更新'));
                  return (
                    <RecordRow
                      key={itemId(instance)}
                      item={instance}
                      current={itemId(instance) === ctx.activeInstanceId}
                      title={`${text(instance.displayName, itemId(instance))}${itemId(instance) === ctx.activeInstanceId ? ' · 当前选中' : ''}`}
                      icon="activity"
                      detail={`${text(persona?.name, text(instance.personaId, '未绑定角色'))} · ${text(instance.memoryNamespace, '默认记忆命名空间')}`}
                      meta={meta}
                      actions={
                        <>
                          <Button variant="ghost" icon={<Route size={14} />} onClick={() => setModelInstance({ id: itemId(instance), name: text(instance.displayName, itemId(instance)) })}>
                            模型来源
                          </Button>
                          <Button variant="ghost" icon={<Pencil size={14} />} onClick={() => ctx.openEditor(`实例配置 · ${text(instance.displayName)}`, instance, endpoint('/api/v1/agent-instances', itemId(instance)))}>
                            编辑
                          </Button>
                          <Button variant="ghost" icon={enabled(instance.enabled) ? <X size={14} /> : <Check size={14} />} onClick={() => ctx.toggle(endpoint('/api/v1/agent-instances', itemId(instance)), enabled(instance.enabled))}>
                            {enabled(instance.enabled) ? '停用' : '启用'}
                          </Button>
                        </>
                      }
                    />
                  );
                })}
                {!instances.length ? <EmptyState text="暂无运行实例。" /> : null}
              </div>
              {modelInstance ? (
                <InlineInstanceModelsPanel instance={modelInstance} onClose={() => setModelInstance(null)} />
              ) : null}
            </Panel>
          }
          aside={
            <Panel accent="cyan">
              <PanelHeading
                title="实例策略模板"
                description="复用工具白名单、安全边界与限流配置。"
                action={
                  <Button
                    variant="secondary"
                    icon={<Plus size={14} />}
                    onClick={() =>
                      ctx.openEditor(
                        '新增策略模板',
                        { id: crypto.randomUUID(), name: '', description: '', config: {}, version: 1, enabled: true },
                        '/api/v1/agent-policy-templates',
                        'POST',
                      )
                    }
                  >
                    新增模板
                  </Button>
                }
              />
              <div className="module-record-list">
                {templates.map((tpl) => (
                  <RecordRow
                    key={itemId(tpl)}
                    item={tpl}
                    title={text(tpl.name, itemId(tpl))}
                    icon="settings"
                    detail={text(tpl.description, '无模板说明')}
                    meta={[`版本 ${text(tpl.version, '1')}`, text(tpl.updatedAt, '未更新')]}
                    actions={
                      <>
                        <Button variant="ghost" icon={<Pencil size={14} />} onClick={() => ctx.openEditor(`编辑策略模板 · ${text(tpl.name)}`, tpl, endpoint('/api/v1/agent-policy-templates', itemId(tpl)))}>
                          编辑
                        </Button>
                        <Button
                          variant="ghost"
                          icon={<Trash2 size={14} />}
                          aria-label={`删除策略模板 ${text(tpl.name, itemId(tpl))}`}
                          onClick={() => ctx.remove(endpoint('/api/v1/agent-policy-templates', itemId(tpl)), '确定删除这个策略模板？')}
                        />
                      </>
                    }
                  />
                ))}
                {!templates.length ? <EmptyState text="暂无策略模板。" /> : null}
              </div>
            </Panel>
          }
        />
      ) : null}

      {active === 'channels' ? (
        <>
          <WorkspaceSplit
            ratio="wide"
            primary={
              <Panel accent="cyan">
                <PanelHeading
                  title="已接入平台连接器"
                  description="管理 QQ OneBot、飞书长连接、Telegram 与 Discord 连接状态。"
                  action={
                    <div className="row-actions">
                      <Button
                        variant="ghost"
                        icon={<Plus size={14} />}
                        onClick={() =>
                          ctx.openEditor(
                            '快速接入 · Discord 频道',
                            {
                              id: 'discord-main',
                              type: 'discord',
                              displayName: 'Discord Bot',
                              enabled: false,
                              settings: { enable_group_chat: true, allow_channel_ids: '', admin_ids: '', http_proxy: '', discord_activity_name: '陪你聊天中', discord_api_base_url: '', discord_gateway_url: '' },
                              credentialRefs: { bot_token: 'ERDAI_DISCORD_BOT_TOKEN' },
                            },
                            '/api/v1/platforms',
                            'POST',
                            '自有频道高频聊天不被封控：开启 Message Content Intent 后填入 Bot Token。',
                          )
                        }
                      >
                        + Discord
                      </Button>
                      <Button
                        variant="ghost"
                        icon={<Plus size={14} />}
                        onClick={() =>
                          ctx.openEditor(
                            '快速接入 · 飞书长连接',
                            {
                              id: 'feishu-main',
                              type: 'feishu',
                              displayName: '飞书官方长连接',
                              enabled: false,
                              settings: { app_id: '', admin_open_ids: [], enable_group_chat: true, region: 'feishu' },
                              credentialRefs: { app_secret: 'ERDAI_FEISHU_APP_SECRET' },
                            },
                            '/api/v1/platforms',
                            'POST',
                            '无需公网域名：飞书开放平台开启长连接与 im.message.receive_v1 即可。',
                          )
                        }
                      >
                        + 飞书
                      </Button>
                      <Button
                        variant="ghost"
                        icon={<Plus size={14} />}
                        onClick={() =>
                          ctx.openEditor(
                            '快速接入 · Telegram',
                            {
                              id: 'telegram-main',
                              type: 'telegram',
                              displayName: 'Telegram Long Polling',
                              enabled: false,
                              settings: { bot_username: '', admin_ids: [], enable_group_chat: true, http_proxy: '' },
                              credentialRefs: { bot_token: 'ERDAI_TELEGRAM_BOT_TOKEN' },
                            },
                            '/api/v1/platforms',
                            'POST',
                            '无需公网域名：由 Core 主动长轮询拉取更新，需要时可填 http_proxy 代理地址。',
                          )
                        }
                      >
                        + Telegram
                      </Button>
                    </div>
                  }
                />
                <div className="module-record-list">
                  {platforms.map((platform) => (
                    <RecordRow
                      key={itemId(platform)}
                      item={platform}
                      title={text(platform.displayName, itemId(platform))}
                      icon="network"
                      detail={`${text(platform.type, 'custom')} · ${enabled(platform.credentialConfigured) ? '凭据已配置' : '凭据未配置'}`}
                      meta={[
                        `运行 ${text(runtimeMap.get(itemId(platform))?.status, '未探测')}`,
                        `参数 ${number(Object.keys(asRecord(platform.settings)).length)} 项`,
                        text(platform.compatibilitySource, 'native'),
                      ]}
                      actions={
                        <>
                          <Button variant="ghost" icon={<Pencil size={14} />} onClick={() => ctx.openEditor('编辑平台连接器', platform, endpoint('/api/v1/platforms', itemId(platform)))}>
                            编辑
                          </Button>
                          <Button variant="ghost" icon={enabled(platform.enabled) ? <X size={14} /> : <Check size={14} />} onClick={() => ctx.toggle(endpoint('/api/v1/platforms', itemId(platform)), enabled(platform.enabled))}>
                            {enabled(platform.enabled) ? '停用' : '启用'}
                          </Button>
                          {platform.compatibilitySource ? null : (
                            <Button
                              variant="ghost"
                              icon={<Trash2 size={14} />}
                              aria-label={`删除平台连接器 ${text(platform.displayName, itemId(platform))}`}
                              onClick={() => ctx.remove(endpoint('/api/v1/platforms', itemId(platform)), '确定删除这个平台连接器？')}
                            />
                          )}
                        </>
                      }
                    />
                  ))}
                  {!platforms.length ? <EmptyState text="暂无平台连接器。" /> : null}
                </div>
              </Panel>
            }
            aside={
              <PolicyPanel
                title="消息接管模式"
                description="控制入口队列、去重窗口与防回环规则。"
                value={policies.channel_runtime}
                endpointPath="/api/v1/integrations/channel_runtime"
                accent="cyan"
                compact
                onEdit={ctx.openEditor}
              />
            }
          />
          <CollapsiblePanel title="内核内置平台能力清单" summaryMeta={`支持 ${platformCatalog.length} 种消息协议`}>
            <RecordTable
              items={platformCatalog}
              columns={[
                { key: 'type', label: '类型' },
                { key: 'displayName', label: '名称' },
                { key: 'supportsStreaming', label: '支持流式' },
                { key: 'credentialFields', label: '凭据字段' },
              ]}
              empty="暂无平台目录。"
            />
          </CollapsiblePanel>
        </>
      ) : null}

      {active === 'chat' ? (
        <>
          <div className="module-policy-grid">
            <PolicyPanel title="群聊与主动接话" description="群聊接话频率、静默拦截、随机接话与决策模型配置。" value={policies.group_chat_policy} endpointPath="/api/v1/integrations/group_chat_policy" accent="green" maxFields={8} onEdit={ctx.openEditor} />
            <PolicyPanel title="回复分段与拟人节奏" description="控制多气泡拆分、打字停顿和情绪标点节奏。" value={policies.message_policy} endpointPath="/api/v1/integrations/message_policy" accent="amber" maxFields={8} onEdit={ctx.openEditor} />
            <PolicyPanel title="上下文与任务理解" description="对话上下文窗口、主动记忆唤醒与意图理解参数。" value={policies.companion_policy} endpointPath="/api/v1/integrations/companion_policy" accent="cyan" maxFields={8} onEdit={ctx.openEditor} />
          </div>

          <WorkspaceSplit
            ratio="wide"
            primary={
              <Panel accent="amber">
                <PanelHeading
                  title="群梗黑话词库"
                  description="收录群里的内部黑话与口头梗，帮助角色自然听懂群友话茬，不尴尬也不强行玩梗。"
                />
                <form className="ws-inline-form" onSubmit={(e) => void submitSlang(e)}>
                  <input type="text" value={slangGroupRef} onChange={(e) => setSlangGroupRef(e.target.value)} placeholder="群号（* 为全局通用）" aria-label="适用群号" />
                  <input type="text" value={slangTerm} onChange={(e) => setSlangTerm(e.target.value)} placeholder="黑话 / 群梗词" aria-label="黑话词条" />
                  <input type="text" value={slangMeaning} onChange={(e) => setSlangMeaning(e.target.value)} placeholder="含义解释" aria-label="含义解释" />
                  <input type="text" value={slangExample} onChange={(e) => setSlangExample(e.target.value)} placeholder="语境示例（可选）" aria-label="示例" />
                  <Button type="submit" variant="primary" icon={<MessageSquarePlus size={14} />} disabled={slangBusy || !slangTerm.trim() || !slangMeaning.trim()}>
                    {slangBusy ? '添加中…' : '添加词条'}
                  </Button>
                </form>
                <div className="module-record-list">
                  {groupSlang.map((entry) => (
                    <RecordRow
                      key={itemId(entry)}
                      item={{ ...entry, enabled: text(entry.status, 'active') !== 'disabled' }}
                      title={text(entry.term, itemId(entry))}
                      icon="message"
                      detail={`${text(entry.meaning, '')}${entry.example ? ` · 例：${text(entry.example)}` : ''}`}
                      meta={[
                        `群域 ${text(entry.groupRef, '*')}`,
                        `命中 ${number(entry.hitCount)} 次`,
                        text(entry.updatedAt, ''),
                      ]}
                      actions={
                        <Button
                          variant="ghost"
                          icon={<Trash2 size={14} />}
                          aria-label={`删除群黑话 ${text(entry.term, itemId(entry))}`}
                          onClick={() => ctx.remove(`/api/v1/group-slang/${encodeURIComponent(itemId(entry))}`, `确定删除群梗「${text(entry.term, itemId(entry))}」？`)}
                        />
                      }
                    />
                  ))}
                </div>
                {!groupSlang.length ? <EmptyState text="暂无群梗黑话词条，可在上方快速录入。" /> : null}
              </Panel>
            }
            aside={
              <Panel accent="rose">
                <PanelHeading
                  title="每日角色小剧场"
                  description="让角色在非静默时段主动发布鲜活日常小剧场互动。"
                />
                <form className="ws-vertical-form" onSubmit={(e) => void saveTheaterPolicy(e)}>
                  <label className="nsfw-switch-item">
                    <input type="checkbox" checked={theaterEnabled} onChange={(e) => setTheaterEnabled(e.target.checked)} />
                    <span><strong>开启每日角色小剧场</strong></span>
                  </label>
                  <label>
                    <span>每日最高触发次数</span>
                    <input type="number" min="1" max="10" value={theaterMaxPerDay} onChange={(e) => setTheaterMaxPerDay(e.target.value)} />
                  </label>
                  <div className="ws-form-row-2">
                    <label>
                      <span>夜间静默开始</span>
                      <input type="text" value={theaterQuietStart} onChange={(e) => setTheaterQuietStart(e.target.value)} placeholder="23:30" />
                    </label>
                    <label>
                      <span>夜间静默结束</span>
                      <input type="text" value={theaterQuietEnd} onChange={(e) => setTheaterQuietEnd(e.target.value)} placeholder="08:00" />
                    </label>
                  </div>
                  <div className="quick-model-actions">
                    <Button type="button" variant="secondary" icon={<Play size={14} />} disabled={theaterBusy} onClick={() => void triggerTheaterOnce()}>
                      立即试播一次
                    </Button>
                    <Button type="submit" variant="primary" icon={<Sparkles size={14} />} disabled={theaterBusy}>
                      {theaterBusy ? '保存中…' : '保存小剧场'}
                    </Button>
                  </div>
                  {theaterNotice ? <p className="module-inline-note">{theaterNotice}</p> : null}
                </form>
              </Panel>
            }
          />

          <CollapsiblePanel title="外部渠道监控命令策略" summaryMeta="配置可选的 /渠道 与 /雷达 状态命令">
            <div className="module-policy-grid">
              <PolicyPanel title="渠道监控与 /雷达 命令" description="配置跨平台 /渠道 实时监控分组、/雷达 数据源与模型推荐映射。" value={policies.ops_policy} endpointPath="/api/v1/integrations/ops_policy" accent="cyan" maxFields={10} onEdit={ctx.openEditor} />
              <PolicyPanel title="历史社群活动策略（已停用）" description="保留旧实例社群活动配置只读兼容，新实例默认停用积分与签到兑换。" value={policies.affiliate_policy} endpointPath="/api/v1/integrations/affiliate_policy" accent="amber" maxFields={10} onEdit={ctx.openEditor} />
            </div>
          </CollapsiblePanel>
        </>
      ) : null}

      {active === 'notify' ? (
        <PolicyPanel
          title="多渠道通知路由策略"
          description="配置异常告警、任务审批、升级状态向 Telegram / 飞书 / QQ 管理员的推送路由。"
          value={policies.notify_policy}
          endpointPath="/api/v1/integrations/notify_policy"
          accent="cyan"
          maxFields={10}
          onEdit={ctx.openEditor}
        />
      ) : null}

    </ModuleShell>
  );
}

type InstanceModelPref = {
  lane: string;
  preference: string;
  source: string;
  mode: string;
  endpoint: { id: string; model: string; enabled: boolean } | null;
  layers: Array<{ source: string; value: string; enabled: boolean; overridden: boolean }>;
};

type InstanceModelsPayload = { enabled: boolean; automaticRouting: boolean; models: InstanceModelPref[] };
const MODEL_SOURCES: Record<string, string> = { public: '公共设置', persona: '角色设置', template: '策略模板', instance: '机器人覆盖' };
const MODEL_LANES: Record<string, string> = { chat: '日常聊天', task: '复杂任务', decision: '群内接话判断' };

function InlineInstanceModelsPanel({ instance, onClose }: { instance: { id: string; name: string }; onClose: () => void }) {
  const [data, setData] = useState<InstanceModelsPayload | null>(null);
  const [error, setError] = useState('');
  const [retry, setRetry] = useState(0);
  useEffect(() => {
    setData(null);
    setError('');
    const controller = new AbortController();
    apiRequest<InstanceModelsPayload>(`/api/v1/agent-instances/${encodeURIComponent(instance.id)}/effective-models`, { signal: controller.signal })
      .then((value) => { if (!controller.signal.aborted) setData(value); })
      .catch((cause: unknown) => { if (!controller.signal.aborted) setError(cause instanceof Error ? cause.message : '模型来源读取失败'); });
    return () => controller.abort();
  }, [instance.id, retry]);

  return (
    <section className="model-source-section" aria-label={`模型来源对照 · ${instance.name}`}>
      <div className="module-inline-header">
        <div>
          <h3>当前模型偏好与来源 · {instance.name}</h3>
          <p className="module-inline-note">后面的已设置项覆盖前面的设置，实际调用还会受模型状态、消息类型和备用路由影响。</p>
        </div>
        <Button type="button" variant="ghost" icon={<X size={14} />} onClick={onClose}>收起</Button>
      </div>
      {error ? (
        <div role="alert">
          <p>{error}</p>
          <Button type="button" variant="secondary" onClick={() => setRetry((v) => v + 1)}>重新读取</Button>
        </div>
      ) : !data ? (
        <p role="status">正在读取模型来源…</p>
      ) : (
        <>
          {!data.enabled ? <p className="module-notice">这个机器人已停用；以下是保存的配置。</p> : null}
          <p className="module-inline-note">自动模型路由：{data.automaticRouting ? '已开启' : '已关闭'}</p>
          {data.models.map((model) => (
            <div key={model.lane} className="model-source-section">
              <h4>{MODEL_LANES[model.lane] || model.lane}</h4>
              <p>
                <strong>
                  {model.mode === 'heuristic' ? '本地规则判断' : model.mode === 'public_default' ? '公共默认 / 路由选择' : model.endpoint?.model || model.preference}
                </strong>
                {model.preference ? ` · 来自${MODEL_SOURCES[model.source] || model.source}` : ''}
              </p>
              {model.preference && (!model.endpoint || !model.endpoint.enabled) ? (
                <p className="module-notice">{model.endpoint ? '配置的模型已停用。' : '找不到配置的模型。'}</p>
              ) : null}
              <div className="fact-list">
                {model.layers.map((layer) => (
                  <div className="fact-row" key={layer.source}>
                    <span>{MODEL_SOURCES[layer.source] || layer.source}</span>
                    <strong>
                      {!layer.enabled ? '未启用' : layer.value || '未设置，继续继承'}
                      {layer.enabled && layer.value ? (layer.overridden ? '（已被覆盖）' : '（当前采用）') : ''}
                    </strong>
                  </div>
                ))}
              </div>
            </div>
          ))}
        </>
      )}
    </section>
  );
}
