import { UiButton, UiDialog } from '@ai-design-system/react';
import { Check, CircleAlert, Download, HardDrive, History, ListChecks, Package, Pencil, Plus, RefreshCw, ShieldCheck, Trash2, Upload, X } from 'lucide-react';
import { lazy, Suspense, useRef, useState, type ChangeEvent } from 'react';
import { TaskDetailDialog } from '../../components/TaskDetailDialog';
import { Button, Panel, PanelHeading } from '../../components/ui';
import { apiRequest, collectionItems, type JsonMap, type ModuleData } from '../../lib/api';
import { fieldSpec, humanValue } from '../../lib/settings-schema';
import { CredentialPanel } from './ModelsModules';

const PointsPage = lazy(() => import('../PointsPage').then((m) => ({ default: m.PointsPage })));
const TaskInboxPage = lazy(() => import('../TaskInboxPage').then((m) => ({ default: m.TaskInboxPage })));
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

const OPS_TABS = new Set(['tasks', 'runs', 'audit', 'points']);

export function OperationsModule({ data, ctx }: { data: ModuleData; ctx: RenderContext }) {
  const [taskRunId, setTaskRunId] = useState<string | null>(null);
  const quality = asRecord(asRecord(data.observability).quality);
  const runs = collectionItems<JsonMap>(data.runs);
  const audit = collectionItems<JsonMap>(data.audit);
  const runStats = asRecord(data.runStats);
  const runStates = asRecord(runStats.runStates);
  const firstResponse = asRecord(runStats.firstResponse);
  const usage = asRecord(data.usageStats);
  const runCount = Object.values(runStates).reduce<number>((total, value) => total + Number(value || 0), 0);
  const modelCalls = Number(usage.calls || 0);
  const pricingComplete = enabled(usage.pricingComplete);
  const active = OPS_TABS.has(ctx.tab) ? ctx.tab : 'tasks';

  return (
    <ModuleShell accent="cyan">
      <WorkspaceHeader
        title="运营"
        subtitle="统筹长期任务派活、近 24 小时响应耗时与回复质量，以及后台操作审计。"
      />

      <MetricRail
        items={[
          { label: '24h 执行总数', value: number(runCount), note: `已投递 ${number(quality.deliveredRuns)} 次` },
          { label: '首响中位数', value: firstResponse.samples ? `${number(firstResponse.p50Ms)} ms` : '暂无', note: '从收到消息到发出首字' },
          { label: '24h 模型调用', value: number(modelCalls), note: `质检通过 ${number(quality.passed)} 次` },
          { label: 'Token 消耗', value: number(usage.totalTokens), note: pricingComplete ? '价格源已覆盖' : '部分调用缺价格表' },
        ]}
      />

      {modelCalls > 0 && !pricingComplete ? (
        <p className="module-notice module-notice-inline">
          <CircleAlert size={15} />
          24 小时内有 {number(usage.unpricedCalls)} 次模型调用缺少价格，Token 统计有效，成本暂不作为结算依据。
        </p>
      ) : null}

      <SectionTabs
        label="运营模块"
        active={active}
        onChange={ctx.setTab}
        tabs={[
          { id: 'tasks', label: '任务' },
          { id: 'runs', label: '运行', count: runs.length },
          { id: 'audit', label: '审计', count: audit.length },
        ]}
      />

      {active === 'tasks' ? (
        <div className="ops-tasks-embed">
          <Suspense fallback={null}>
            <TaskInboxPage />
          </Suspense>
        </div>
      ) : null}

      {active === 'runs' ? (
        <>
          <div className="quality-summary" aria-label="24 小时任务质量">
            <div><span>已生成 / 已投递</span><strong className="tabular-nums">{number(quality.generatedRuns)} / {number(quality.deliveredRuns)}</strong></div>
            <div><span>质检通过 / 未验证</span><strong className="tabular-nums">{number(quality.passed)} / {number(quality.unverified)}</strong></div>
            <div><span>用户明确认可</span><strong className="tabular-nums">{number(quality.accepted)}</strong></div>
            <div><span>纠正 / 重做</span><strong className="tabular-nums">{number(quality.corrections)} / {number(quality.redos)}</strong></div>
          </div>
          {quality.sampleLimited ? <p className="module-notice" role="status">质量统计超过单次读取上限，仅展示最近 10,000 条记录。</p> : null}
          <Panel accent="cyan">
            <PanelHeading title="最近运行记录" description="点击「任务详情」查看完整思考与工具调用，或点「时间线」排查阶段耗时。" />
            <div className="module-record-list">
              {runs.map((run) => (
                <RecordRow
                  key={itemId(run)}
                  item={run}
                  title={`${text(run.state)} · ${text(run.transport)}`}
                  icon="activity"
                  detail={text(run.routeReason, '未记录路由原因')}
                  meta={[text(run.createdAt), `角色 ${text(run.personaId, '-')}`, `${number(run.totalDurationMs)} ms`, text(run.selectedModel, '模型未记录')]}
                  actions={
                    <>
                      <Button variant="ghost" icon={<ListChecks size={14} />} onClick={() => setTaskRunId(itemId(run))}>
                        任务详情
                      </Button>
                      <Button
                        variant="ghost"
                        icon={<History size={14} />}
                        onClick={async () => {
                          try {
                            const timeline = await apiRequest<unknown>(`/api/v1/runs/${encodeURIComponent(itemId(run))}`);
                            ctx.inspect(`运行时间线 · ${itemId(run)}`, '按接收、上下文、路由、模型、质检、Outbox 和投递顺序记录。', timeline);
                          } catch (cause) {
                            ctx.notify?.(cause instanceof Error ? cause.message : '运行时间线读取失败', true);
                          }
                        }}
                      >
                        时间线
                      </Button>
                    </>
                  }
                />
              ))}
              {!runs.length ? <EmptyState text="暂无运行记录。" /> : null}
            </div>
          </Panel>
        </>
      ) : null}

      {active === 'audit' ? (
        <Panel accent="cyan">
          <PanelHeading title="后台操作审计事件" description="记录全部配置变更、凭据写入与关键操作轨迹。" />
          <RecordTable
            items={audit}
            columns={[
              { key: 'createdAt', label: '时间' },
              { key: 'actor', label: '操作者' },
              { key: 'action', label: '动作' },
              { key: 'targetType', label: '目标' },
            ]}
            empty="暂无审计记录。"
          />
        </Panel>
      ) : null}

      {active === 'points' ? (
        <Suspense fallback={<div className="module-empty" role="status">正在加载积分账本…</div>}>
          <PointsPage embedded />
        </Suspense>
      ) : null}

      <TaskDetailDialog runId={taskRunId} onClose={() => setTaskRunId(null)} onChanged={ctx.reload} />
    </ModuleShell>
  );
}

const NSFW_LEVELS = [
  { id: 'strict', title: '严格纯净', desc: '全年龄日常，拦截性感挑逗与清凉服饰出图。' },
  { id: 'fashion', title: '日常轻时尚', desc: '允许日常时髦穿搭（吊带/短裙/黑丝），拒内衣透视与擦边。' },
  { id: 'relaxed', title: '成人亲密向', desc: '允许成年审美写真与轻度暧昧，严守全裸与未成年红线。' },
] as const;

function NSFWControlPanel({ boundary, onSaved }: { boundary: JsonMap; onSaved: () => void }) {
  const [nsfwEnabled, setNsfwEnabled] = useState(boundary.nsfwEnabled !== false);
  const [nsfwLockQQGroup, setNsfwLockQQGroup] = useState(boundary.nsfwLockQQGroup !== false);
  const [groupLevel, setGroupLevel] = useState(text(boundary.nsfwGroupLevel, 'fashion'));
  const [privateLevel, setPrivateLevel] = useState(text(boundary.nsfwPrivateLevel, 'fashion'));
  const [saving, setSaving] = useState(false);
  const [notice, setNotice] = useState('');

  async function saveNSFW() {
    if (saving) return;
    setSaving(true);
    setNotice('');
    try {
      await apiRequest('/api/v1/integrations/content_boundary_policy', {
        method: 'PUT',
        body: JSON.stringify({
          ...boundary,
          nsfwEnabled,
          nsfwLockQQGroup,
          nsfwGroupLevel: groupLevel,
          nsfwPrivateLevel: privateLevel,
        }),
      });
      setNotice('NSFW 分级策略已保存并即时生效。');
      onSaved();
    } catch (error) {
      setNotice(error instanceof Error ? error.message : '保存失败');
    } finally {
      setSaving(false);
    }
  }

  return (
    <Panel accent="green">
      <PanelHeading
        title="NSFW 尺度分级开关"
        description="按群聊与私聊场景独立控制视觉与文字亲密边界，支持 QQ 群聊强制封顶锁。"
        action={
          <Button variant="primary" disabled={saving} onClick={() => void saveNSFW()}>
            {saving ? '保存中…' : '保存尺度设置'}
          </Button>
        }
      />
      <div className="nsfw-toggle-strip">
        <label className="nsfw-switch-item">
          <input type="checkbox" checked={nsfwEnabled} onChange={(e) => setNsfwEnabled(e.target.checked)} />
          <span><strong>启用分级策略</strong>（关闭后全局回退严格纯净）</span>
        </label>
        <label className="nsfw-switch-item">
          <input type="checkbox" checked={nsfwLockQQGroup} onChange={(e) => setNsfwLockQQGroup(e.target.checked)} />
          <span><strong>QQ 群聊安全锁</strong>（开启后 QQ 群最高封顶为「日常轻时尚」）</span>
        </label>
      </div>
      <div className="nsfw-scope-grid">
        <div className="nsfw-scope-block">
          <h4>群聊场景默认档位</h4>
          <div className="nsfw-tier-list">
            {NSFW_LEVELS.map((tier) => (
              <button
                type="button"
                key={`group-${tier.id}`}
                disabled={!nsfwEnabled}
                className={`nsfw-tier-card ${groupLevel === tier.id ? 'is-selected' : ''}`}
                onClick={() => setGroupLevel(tier.id)}
              >
                <strong>{tier.title}</strong>
                <span>{tier.desc}</span>
              </button>
            ))}
          </div>
          {nsfwEnabled && nsfwLockQQGroup && groupLevel === 'relaxed' ? (
            <p className="module-inline-note">已开启 QQ 群安全锁：QQ 群实际运行时将自动降级为「日常轻时尚」。</p>
          ) : null}
        </div>
        <div className="nsfw-scope-block">
          <h4>私聊场景默认档位</h4>
          <div className="nsfw-tier-list">
            {NSFW_LEVELS.map((tier) => (
              <button
                type="button"
                key={`private-${tier.id}`}
                disabled={!nsfwEnabled}
                className={`nsfw-tier-card ${privateLevel === tier.id ? 'is-selected' : ''}`}
                onClick={() => setPrivateLevel(tier.id)}
              >
                <strong>{tier.title}</strong>
                <span>{tier.desc}</span>
              </button>
            ))}
          </div>
        </div>
      </div>
      {notice ? <p className="module-inline-note">{notice}</p> : null}
    </Panel>
  );
}

const SECURITY_TABS = new Set(['boundary', 'rules']);

export function SecurityModule({ data, ctx }: { data: ModuleData; ctx: RenderContext }) {
  const directives = collectionItems<JsonMap>(data.directives);
  const integrations = collectionItems<JsonMap>(data.integrations);
  const boundary = asRecord(integrations.find((item) => text(item.id) === 'content_boundary_policy')?.config);
  const config = asRecord(data.config);
  const protectedRules = Array.isArray(config.protectedRules) ? config.protectedRules : [];
  const active = SECURITY_TABS.has(ctx.tab) ? ctx.tab : ctx.tab === 'directives' ? 'rules' : 'boundary';
  const nsfwSummary = boundary.nsfwEnabled === false ? '强制纯净' : `群 ${text(boundary.nsfwGroupLevel, 'fashion')} · 私 ${text(boundary.nsfwPrivateLevel, 'fashion')}`;

  return (
    <ModuleShell accent="green">
      <WorkspaceHeader
        title="安全"
        subtitle="集中管理群聊/私聊尺度分级、管理员长期硬指令与底层受保护安全红线（多渠道通知路由已归入「渠道 → 通知」）。"
        actions={
          active === 'rules' ? (
            <Button
              variant="primary"
              icon={<Plus size={15} />}
              onClick={() => ctx.openEditor('新增管理员指令', { id: crypto.randomUUID(), content: '', enabled: true }, '/api/v1/runtime/directives', 'POST')}
            >
              新增长期指令
            </Button>
          ) : undefined
        }
      />

      <MetricRail
        items={[
          { label: '内容护栏', value: enabled(boundary.enabled) ? '已开启' : '未开启', tone: enabled(boundary.enabled) ? 'ok' : 'warn' },
          { label: 'NSFW 分级', value: nsfwSummary, note: boundary.nsfwLockQQGroup !== false ? 'QQ群安全锁生效中' : '未开启QQ群封顶' },
          { label: '管理员长期指令', value: `${number(directives.filter((item) => enabled(item.enabled)).length)} / ${number(directives.length)}`, note: '最高优先级系统注入' },
          { label: '系统受保护红线', value: `${number(protectedRules.length)} 条`, note: '不可被对话覆盖' },
        ]}
      />

      <SectionTabs
        label="安全子视图"
        active={active}
        onChange={ctx.setTab}
        tabs={[
          { id: 'boundary', label: '内容边界' },
          { id: 'rules', label: '规则', count: directives.length },
        ]}
      />

      {active === 'boundary' ? (
        <WorkspaceSplit
          ratio="wide"
          primary={
            <NSFWControlPanel
              key={`${String(boundary.nsfwEnabled)}-${text(boundary.nsfwGroupLevel)}-${text(boundary.nsfwPrivateLevel)}-${String(boundary.nsfwLockQQGroup)}`}
              boundary={boundary}
              onSaved={ctx.reload}
            />
          }
          aside={
            <PolicyPanel
              title="详细边界与拦截策略"
              description="细粒度违禁拦截、敏感词策略与提示词保护。"
              value={boundary}
              endpointPath="/api/v1/integrations/content_boundary_policy"
              accent="green"
              compact
              onEdit={ctx.openEditor}
            />
          }
        />
      ) : null}

      {active === 'rules' ? (
        <WorkspaceSplit
          ratio="wide"
          primary={
            <Panel accent="cyan">
              <PanelHeading title="管理员长期指令" description="对所有对话持续生效的管理员硬要求。" />
              <div className="module-record-list">
                {directives.map((directive) => (
                  <RecordRow
                    key={itemId(directive)}
                    item={directive}
                    title={`${enabled(directive.enabled) ? '启用' : '停用'} · ${itemId(directive)}`}
                    icon="shield"
                    detail={text(directive.content, '无指令内容')}
                    meta={[text(directive.updatedAt, '未更新'), text(directive.authority, 'admin')]}
                    actions={
                      <>
                        <Button variant="ghost" icon={<Pencil size={14} />} onClick={() => ctx.openEditor('编辑管理员指令', directive, endpoint('/api/v1/runtime/directives', itemId(directive)))}>
                          编辑
                        </Button>
                        <Button variant="ghost" icon={enabled(directive.enabled) ? <X size={14} /> : <Check size={14} />} onClick={() => ctx.toggle(endpoint('/api/v1/runtime/directives', itemId(directive)), enabled(directive.enabled))}>
                          {enabled(directive.enabled) ? '停用' : '启用'}
                        </Button>
                        <Button
                          variant="ghost"
                          icon={<Trash2 size={14} />}
                          aria-label="删除管理员指令"
                          onClick={() => ctx.remove(endpoint('/api/v1/runtime/directives', itemId(directive)), '确定删除这条管理员指令？')}
                        />
                      </>
                    }
                  />
                ))}
                {!directives.length ? <EmptyState text="暂无管理员长期指令。" /> : null}
              </div>
            </Panel>
          }
          aside={
            <PolicyPanel
              title="系统受保护安全规则"
              description="底层不可被群聊对话覆盖的核心安全护栏。"
              value={{ protectedRules: config.protectedRules }}
              endpointPath="/api/v1/runtime/config"
              accent="rose"
              compact
              onEdit={ctx.openEditor}
            />
          }
        />
      ) : null}
    </ModuleShell>
  );
}

const SYSTEM_TABS = new Set(['credentials', 'config', 'sync', 'maintenance']);
const SYSTEM_ENV_KEYS = [
  'mediaCheckUrl',
  'searchBaseUrl',
  'voiceApiBase',
  'edgeTtsProxy',
  'edgeTtsDisable',
  'modelTimeoutSeconds',
  'videoAsyncHandoffSeconds',
  'centralPointsUrl',
  'qqAdminOpenIds',
  'mcpAllowedHosts',
  'opsTgChatId',
] as const;

export function SystemModule({ data, ctx }: { data: ModuleData; ctx: RenderContext }) {
  const credentialConfig = asRecord(data.credentials);
  const credentials = collectionItems<JsonMap>(credentialConfig);
  const serviceTokens = collectionItems<JsonMap>(data.serviceTokens);
  const integrations = collectionItems<JsonMap>(data.integrations);
  const policies = Object.fromEntries(integrations.map((entry) => [text(entry.id), asRecord(entry.config)]));
  const systemEnvPolicy = policies.system_env_policy || {};
  const config = asRecord(data.config);
  const layers = collectionItems<JsonMap>(data.configLayers);
  const installation = asRecord(data.installation);
  const overview = asRecord(data.overview);
  const updateStatus = asRecord(data.updateStatus);
  const proSyncStatus = asRecord(data.proSyncStatus);
  const proSyncSummary = asRecord(proSyncStatus.summary);
  const runtimeVersion = text(proSyncStatus.runtimeVersion ?? installation.runtimeVersion ?? overview.runtimeVersion, 'unknown');
  const schemaVersion = text(overview.schemaVersion ?? installation.schemaVersion, '-');
  const active = SYSTEM_TABS.has(ctx.tab)
    ? ctx.tab
    : ctx.tab === 'env' || ctx.tab === 'defaults' || ctx.tab === 'layers'
      ? 'config'
      : 'credentials';

  // Pro-Sync & maintenance state
  const [syncBusy, setSyncBusy] = useState(false);
  const [syncNotice, setSyncNotice] = useState('');
  const [syncError, setSyncError] = useState('');
  const [gcBusy, setGcBusy] = useState(false);
  const [gcNotice, setGcNotice] = useState('');
  const [gcError, setGcError] = useState('');
  const [gcReport, setGcReport] = useState<JsonMap | null>(null);
  const [gcConfirmOpen, setGcConfirmOpen] = useState(false);
  const [pendingImport, setPendingImport] = useState<{ fileName: string; bundle: unknown; summary: string } | null>(null);
  const importInputRef = useRef<HTMLInputElement | null>(null);

  const formatBytes = (raw: unknown): string => {
    const bytes = Number(raw);
    if (!Number.isFinite(bytes) || bytes <= 0) return '0 B';
    if (bytes < 1024) return `${Math.round(bytes)} B`;
    if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
    if (bytes < 1024 * 1024 * 1024) return `${(bytes / (1024 * 1024)).toFixed(2)} MB`;
    return `${(bytes / (1024 * 1024 * 1024)).toFixed(2)} GB`;
  };

  const exportProSync = async () => {
    setSyncBusy(true);
    setSyncNotice('');
    setSyncError('');
    try {
      const bundle = await apiRequest<JsonMap>('/api/v1/pro-sync/export');
      const blob = new Blob([JSON.stringify(bundle, null, 2)], { type: 'application/json;charset=utf-8' });
      const url = URL.createObjectURL(blob);
      const a = document.createElement('a');
      a.href = url;
      a.download = `erdai-pro-sync-${new Date().toISOString().slice(0, 10)}.json`;
      a.click();
      URL.revokeObjectURL(url);
      setSyncNotice('已导出零密钥 Pro-Sync 配置同步包（已通过 Zero-Secret 护栏校验，不含任何 API Key）。');
    } catch (cause) {
      setSyncError(cause instanceof Error ? cause.message : '导出同步包失败');
    } finally {
      setSyncBusy(false);
    }
  };

  const handleImportBundleFile = async (event: ChangeEvent<HTMLInputElement>) => {
    const file = event.target.files?.[0];
    event.target.value = '';
    if (!file) return;
    setSyncBusy(true);
    setSyncNotice('');
    setSyncError('');
    try {
      const raw = await file.text();
      const parsed = JSON.parse(raw);
      const validation = await apiRequest<JsonMap>('/api/v1/pro-sync/validate', { method: 'POST', body: JSON.stringify(parsed) });
      const summaryObj = asRecord(validation.summary ?? asRecord(parsed).summary);
      const parts: string[] = [];
      if (summaryObj.skills !== undefined) parts.push(`技能 ${number(summaryObj.skills)}`);
      if (summaryObj.mcpServers !== undefined) parts.push(`MCP ${number(summaryObj.mcpServers)}`);
      if (summaryObj.companionSessions !== undefined) parts.push(`伴侣会话 ${number(summaryObj.companionSessions)}`);
      if (summaryObj.relationshipMemories !== undefined) parts.push(`关系记忆 ${number(summaryObj.relationshipMemories)}`);
      setPendingImport({
        fileName: file.name,
        bundle: parsed,
        summary: parts.length ? `校验通过（${parts.join(' · ')}）。导入将覆盖/合并当前整机角色、策略与记忆配置，是否继续？` : '已通过 Zero-Secret 校验。导入将覆盖/合并当前整机角色、策略与记忆配置，是否继续？',
      });
    } catch (cause) {
      setSyncError(cause instanceof Error ? cause.message : '导入或校验同步包失败');
    } finally {
      setSyncBusy(false);
    }
  };

  const confirmImportBundle = async () => {
    if (!pendingImport || syncBusy) return;
    setSyncBusy(true);
    setSyncNotice('');
    setSyncError('');
    try {
      await apiRequest('/api/v1/pro-sync/import', { method: 'POST', body: JSON.stringify({ bundle: pendingImport.bundle }) });
      setSyncNotice(`已成功导入同步包「${pendingImport.fileName}」。`);
      setPendingImport(null);
      ctx.reload();
      await ctx.refreshRoot?.();
    } catch (cause) {
      setSyncError(cause instanceof Error ? cause.message : '导入同步包失败');
    } finally {
      setSyncBusy(false);
    }
  };

  const runMediaGC = async (dryRun: boolean) => {
    setGcBusy(true);
    setGcNotice('');
    setGcError('');
    try {
      const report = await apiRequest<JsonMap>('/api/v1/maintenance/media-gc', {
        method: 'POST',
        body: JSON.stringify({ dryRun }),
      });
      setGcReport(report);
      setGcNotice(dryRun ? '已完成过期媒体模拟扫描（未删除任何文件）。' : '已完成过期媒体磁盘回收。');
    } catch (cause) {
      setGcError(cause instanceof Error ? cause.message : '媒体清理失败');
    } finally {
      setGcBusy(false);
    }
  };

  const exportFlywheel = async () => {
    setSyncBusy(true);
    setGcNotice('');
    setGcError('');
    try {
      const result = await apiRequest<JsonMap>('/api/v1/flywheel/training-export?limit=100');
      const blob = new Blob([JSON.stringify(result, null, 2)], { type: 'application/json;charset=utf-8' });
      const url = URL.createObjectURL(blob);
      const a = document.createElement('a');
      a.href = url;
      a.download = `erdai-flywheel-export-${new Date().toISOString().slice(0, 10)}.json`;
      a.click();
      URL.revokeObjectURL(url);
      setGcNotice('已导出脱敏对话飞轮数据集，可用于后续角色与路由微调。');
    } catch (cause) {
      setGcError(cause instanceof Error ? cause.message : '飞轮数据导出失败');
    } finally {
      setSyncBusy(false);
    }
  };

  return (
    <ModuleShell accent="green">
      <WorkspaceHeader
        title="系统、凭据与同步"
        subtitle="集中托管加密凭据、热更新系统环境策略、零密钥整机配置同步包与媒体存储维护。"
        badge={
          <span className="ws-header-badge">
            Core {runtimeVersion} · Schema v{schemaVersion}
          </span>
        }
      />

      <MetricRail
        items={[
          { label: '已配业务凭据', value: `${number(credentials.filter((c) => enabled(c.configured)).length)} / ${number(credentials.length)}`, note: '热生效且加密落盘' },
          { label: '内部服务令牌', value: `${number(serviceTokens.filter((c) => enabled(c.configured)).length)} / ${number(serviceTokens.length)}`, note: '服务间安全鉴权' },
          { label: '运行版本', value: runtimeVersion, note: `部署模式 ${text(proSyncStatus.deploymentMode, 'standard')}` },
          {
            label: '升级代理',
            value: enabled(updateStatus.agentReady) ? '已连接' : '待连接',
            tone: enabled(updateStatus.agentReady) ? 'ok' : 'idle',
            note: `状态 ${text(updateStatus.state, 'idle')}`,
          },
        ]}
      />

      <SectionTabs
        label="系统与维护子视图"
        active={active}
        onChange={ctx.setTab}
        tabs={[
          { id: 'credentials', label: '凭据', count: credentials.length + serviceTokens.length },
          { id: 'config', label: '运行配置', count: layers.length },
          { id: 'sync', label: '同步' },
          { id: 'maintenance', label: '更新与维护' },
        ]}
      />

      {active === 'credentials' ? (
        <CredentialPanel
          credentials={credentials}
          serviceTokens={serviceTokens}
          credentialFileConfigured={enabled(credentialConfig.credentialFileConfigured)}
          onReload={ctx.reload}
        />
      ) : null}

      {active === 'config' ? (
        <>
          <Panel accent="cyan">
            <PanelHeading
              title="系统环境变量（热更新生效）"
              description="修改后即时作用于当前进程，无需重启容器或桌面端。"
              action={
                <Button variant="primary" icon={<Pencil size={15} />} onClick={() => ctx.openEditor('编辑系统环境策略', systemEnvPolicy, '/api/v1/integrations/system_env_policy', 'PUT')}>
                  编辑全部参数
                </Button>
              }
            />
            <div className="policy-preview system-env-grid">
              {SYSTEM_ENV_KEYS.map((key) => (
                <div key={key}>
                  <span>{fieldSpec('/api/v1/integrations/system_env_policy', key).label}</span>
                  <strong>{humanValue('/api/v1/integrations/system_env_policy', key, systemEnvPolicy[key])}</strong>
                </div>
              ))}
            </div>
          </Panel>

          <PolicyPanel
            title="默认回复与基础开关"
            description="控制当前全局默认角色、注入开关和基础运行参数。"
            value={config}
            endpointPath="/api/v1/runtime/config"
            accent="cyan"
            maxFields={10}
            onEdit={ctx.openEditor}
          />

          <CollapsiblePanel title="配置生效分层明细" summaryMeta={`共 ${layers.length} 层优先级`}>
            <RecordTable
              items={layers}
              columns={[
                { key: 'layer', label: '层级' },
                { key: 'label', label: '名称' },
                { key: 'source', label: '来源' },
                { key: 'consumes', label: '作用域' },
                { key: 'description', label: '说明' },
              ]}
              empty="暂无配置分层数据。"
            />
          </CollapsiblePanel>
        </>
      ) : null}

      {active === 'sync' ? (
        <WorkspaceSplit
          ratio="balanced"
          primary={
            <Panel accent="cyan">
              <PanelHeading
                title="Pro-Sync 零密钥整机同步包"
                description="在桌面端与远端服务器之间一键迁移全部角色、外观库、世界书、技能与策略，内置零密钥脱敏护栏。"
                action={
                  <div className="row-actions">
                    <input ref={importInputRef} type="file" accept="application/json,.json" style={{ display: 'none' }} onChange={(e) => void handleImportBundleFile(e)} />
                    <Button variant="secondary" icon={<Upload size={14} />} disabled={syncBusy} onClick={() => importInputRef.current?.click()}>
                      校验并导入包
                    </Button>
                    <Button variant="primary" icon={<Download size={14} />} disabled={syncBusy} onClick={() => void exportProSync()}>
                      导出同步包
                    </Button>
                  </div>
                }
              />
              {syncNotice ? <p className="module-notice" style={{ marginBottom: 10 }}>{syncNotice}</p> : null}
              {syncError ? <p className="module-notice is-error" style={{ marginBottom: 10 }}>{syncError}</p> : null}
              <div className="policy-preview">
                <div><span>协议版本</span><strong>{text(proSyncStatus.contractVersion, 'erdai-pro-sync-v1')}</strong></div>
                <div><span>部署形态</span><strong>{text(proSyncStatus.deploymentMode, '-')}</strong></div>
                <div><span>技能 / MCP</span><strong>{number(proSyncSummary.skills)} / {number(proSyncSummary.mcpServers)}</strong></div>
                <div><span>伴侣会话</span><strong>{number(proSyncSummary.companionSessions)}</strong></div>
                <div><span>关系记忆</span><strong>{number(proSyncSummary.relationshipMemories)}</strong></div>
                <div><span>角色音色</span><strong>{number(proSyncSummary.personaVoices)}</strong></div>
              </div>
              <p className="ws-policy-more">
                <ShieldCheck size={12} style={{ verticalAlign: '-2px', marginRight: 4 }} />
                Zero-Secret Guardrail：导出自动剔除所有真实 API Key / Token，仅保留凭据名引用。
              </p>
            </Panel>
          }
          aside={
            <Panel accent="rose">
              <PanelHeading
                title="Nisoo Pack v1 角色包迁移"
                description="按单个或全部角色导出结构化角色包（含音色、外观锚点、样本、世界书与专属技能），支持导入前冲突预览、三策略切换与一键撤销回滚。"
                action={
                  <Button variant="primary" icon={<Package size={14} />} onClick={() => ctx.onNavigate('roles', 'cards')}>
                    前往角色工坊导入 / 导出
                  </Button>
                }
              />
              <div className="policy-preview is-compact">
                <div><span>包格式</span><strong>nisoo-pack v1</strong></div>
                <div><span>兼容导入</span><strong>SillyTavern CCv3 JSON</strong></div>
                <div><span>安全边界</span><strong>零密钥 + 排除聊天记录</strong></div>
                <div><span>回滚保护</span><strong>覆盖前自动留存快照</strong></div>
              </div>
              <p className="ws-policy-more">
                <ShieldCheck size={12} style={{ verticalAlign: '-2px', marginRight: 4 }} />
                角色作品包的导入、导出与撤销统一收敛至「角色 → 角色卡 / 工坊」单一入口，此处专注工作区整机同步。
              </p>
            </Panel>
          }
        />
      ) : null}

      {active === 'maintenance' ? (
        <WorkspaceSplit
          ratio="balanced"
          primary={
            <Panel accent="green">
              <PanelHeading title="实例运行与版本状态" description="当前内核版本、数据库结构与升级通道。" />
              <div className="policy-preview is-compact">
                <div><span>程序版本</span><strong>{runtimeVersion}</strong></div>
                <div><span>Schema 版本</span><strong>v{schemaVersion}</strong></div>
                <div><span>初始化状态</span><strong>{enabled(installation.ready) ? '已就绪' : '待补齐配置'}</strong></div>
                <div><span>升级代理</span><strong>{enabled(updateStatus.agentReady) ? '已连接' : '未就绪'} · {text(updateStatus.state, 'idle')}</strong></div>
              </div>
            </Panel>
          }
          aside={
            <Panel accent="amber">
              <PanelHeading title="存储维护与训练飞轮" description="按需扫描回收过期临时媒体，或导出脱敏对话用于持续微调。" />
              {gcNotice ? <p className="module-notice" style={{ marginBottom: 10 }}>{gcNotice}</p> : null}
              {gcError ? <p className="module-notice is-error" style={{ marginBottom: 10 }}>{gcError}</p> : null}
              <div className="ws-vertical-form">
                <div className="quick-model-actions">
                  <Button variant="secondary" icon={<HardDrive size={14} />} disabled={gcBusy} onClick={() => void runMediaGC(true)}>
                    {gcBusy ? '扫描中…' : '模拟扫描媒体'}
                  </Button>
                  <Button variant="secondary" icon={<RefreshCw size={14} />} disabled={gcBusy} onClick={() => setGcConfirmOpen(true)}>
                    清理过期媒体
                  </Button>
                </div>
                {gcReport ? (
                  <div className="ws-sim-result">
                    <div className="bento-kv-list">
                      <div className="bento-kv-row">
                        <span>模式</span>
                        <strong>{gcReport.dryRun ? '模拟扫描（未删除）' : '已执行清理'}</strong>
                      </div>
                      <div className="bento-kv-row">
                        <span>{gcReport.dryRun ? '待清理文件' : '已清理文件'}</span>
                        <strong className="tabular-nums">
                          {number(gcReport.dryRun ? (gcReport.candidateFiles ?? gcReport.deletedFiles ?? 0) : (gcReport.deletedFiles ?? gcReport.candidateFiles ?? 0))} 个
                        </strong>
                      </div>
                      <div className="bento-kv-row">
                        <span>{gcReport.dryRun ? '预计释放空间' : '实际释放空间'}</span>
                        <strong className="tabular-nums">
                          {formatBytes(
                            gcReport.dryRun
                              ? (gcReport.candidateBytes ?? gcReport.freedBytes ?? gcReport.reclaimedBytes ?? 0)
                              : (gcReport.deletedBytes ?? gcReport.freedBytes ?? gcReport.reclaimedBytes ?? gcReport.candidateBytes ?? 0),
                          )}
                        </strong>
                      </div>
                    </div>
                  </div>
                ) : null}
                <div style={{ borderTop: '1px solid var(--line-soft)', paddingTop: 12, marginTop: 4 }}>
                  <Button variant="secondary" icon={<Download size={14} />} disabled={syncBusy} onClick={() => void exportFlywheel()}>
                    导出脱敏对话飞轮数据集（JSON）
                  </Button>
                </div>
              </div>
            </Panel>
          }
        />
      ) : null}

      <UiDialog
        open={gcConfirmOpen}
        onOpenChange={(open) => { if (!open && !gcBusy) setGcConfirmOpen(false); }}
        title="确认执行过期媒体磁盘清理"
        description="将永久删除过期临时媒体文件以回收磁盘空间，操作不可撤销。建议先点击「模拟扫描媒体」确认待清理范围。"
        footer={
          <div className="module-confirm-footer">
            <UiButton size="sm" variant="ghost" disabled={gcBusy} onClick={() => setGcConfirmOpen(false)}>取消</UiButton>
            <UiButton size="sm" variant="danger" disabled={gcBusy} onClick={() => { setGcConfirmOpen(false); void runMediaGC(false); }}>
              {gcBusy ? '清理中…' : '确认清理'}
            </UiButton>
          </div>
        }
      />

      <UiDialog
        open={Boolean(pendingImport)}
        onOpenChange={(open) => { if (!open && !syncBusy) setPendingImport(null); }}
        title={`确认导入同步包「${pendingImport?.fileName || ''}」`}
        description={pendingImport?.summary || '导入将应用同步包内的角色与系统策略，是否继续？'}
        footer={
          <div className="module-confirm-footer">
            <UiButton size="sm" variant="ghost" disabled={syncBusy} onClick={() => setPendingImport(null)}>取消</UiButton>
            <UiButton size="sm" variant="primary" disabled={syncBusy} onClick={() => void confirmImportBundle()}>
              {syncBusy ? '导入中…' : '确认导入'}
            </UiButton>
          </div>
        }
      />
    </ModuleShell>
  );
}
