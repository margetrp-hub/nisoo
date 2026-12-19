import { Pencil, Plus, Search, Sparkles, Trash2 } from 'lucide-react';
import { useState } from 'react';
import { Button, Panel, PanelHeading } from '../../components/ui';
import { apiRequest, collectionItems, type JsonMap, type ModuleData } from '../../lib/api';
import { PolicyPanel } from './PolicyPanel';
import {
  asRecord,
  EmptyState,
  filterSuggestions,
  handleSearchEscape,
  itemId,
  MetricRail,
  ModuleShell,
  number,
  PersonaSelector,
  RecordRow,
  RowActions,
  scoreBand,
  SectionTabs,
  text,
  useSessionState,
  WorkspaceHeader,
  WorkspaceSplit,
  type RenderContext,
} from './shared';

const MEMORY_TABS = new Set(['relationships', 'facts', 'workspace', 'policy']);

export function MemoriesModule({ data, ctx }: { data: ModuleData; ctx: RenderContext }) {
  const memories = collectionItems<JsonMap>(data.memories);
  const relationships = collectionItems<JsonMap>(data.relationships);
  const integrations = collectionItems<JsonMap>(data.integrations);
  const memoryPolicy = asRecord(integrations.find((item) => text(item.id) === 'memory_policy')?.config);
  const active = MEMORY_TABS.has(ctx.tab) ? ctx.tab : 'relationships';

  const [dreamReport, setDreamReport] = useState<JsonMap | null>(null);
  const [workspaceDoc, setWorkspaceDoc] = useState<JsonMap | null>(null);
  const [workspaceFile, setWorkspaceFile] = useState<'soulMarkdown' | 'memoryMarkdown' | 'skillsMarkdown'>('soulMarkdown');
  const [workspaceBusy, setWorkspaceBusy] = useState(false);
  const [workspaceNotice, setWorkspaceNotice] = useState('');
  const [factFilter, setFactFilter] = useSessionState('nisoo:mod-facts-q', '');

  const factFilterNorm = factFilter.trim().toLowerCase();
  const filteredMemories = memories.filter(
    (m) =>
      !factFilterNorm ||
      `${text(m.content, '')} ${text(m.kind, '')} ${text(m.scopeReference, '')}`.toLowerCase().includes(factFilterNorm),
  );

  async function runDream(dryRun: boolean) {
    setWorkspaceBusy(true);
    setWorkspaceNotice('');
    try {
      const persona = encodeURIComponent(ctx.activePersonaId || '');
      const result = await apiRequest<JsonMap>(
        `/api/v1/memory/dream?personaId=${persona}&dryRun=${dryRun ? 'true' : 'false'}`,
        { method: 'POST' },
      );
      setDreamReport(result);
      setWorkspaceNotice(dryRun ? '已完成自动整理预览（未改动数据）。' : '已完成自动整理与去重。');
      if (!dryRun) ctx.reload();
    } catch (error) {
      setWorkspaceNotice(error instanceof Error ? error.message : '自动整理执行失败');
    } finally {
      setWorkspaceBusy(false);
    }
  }

  async function loadWorkspace(sync: boolean) {
    setWorkspaceBusy(true);
    setWorkspaceNotice('');
    try {
      const persona = encodeURIComponent(ctx.activePersonaId || '');
      const result = sync
        ? await apiRequest<JsonMap>(`/api/v1/workspace/markdown/sync?personaId=${persona}`, { method: 'POST' })
        : await apiRequest<JsonMap>(`/api/v1/workspace/markdown?personaId=${persona}`);
      setWorkspaceDoc(result);
      setWorkspaceNotice(sync ? '已同步写入数据卷 workspace/ 目录。' : '已加载当前工作区 Markdown 快照。');
    } catch (error) {
      setWorkspaceNotice(error instanceof Error ? error.message : '加载工作区失败');
    } finally {
      setWorkspaceBusy(false);
    }
  }

  const lockedCount = relationships.filter((r) => Boolean(asRecord(r.state).intimacyLocked)).length;

  return (
    <ModuleShell accent="rose">
      <WorkspaceHeader
        title="记忆"
        actions={
          <>
            <PersonaSelector data={data} ctx={ctx} />
            <Button
              variant="primary"
              icon={<Plus size={15} />}
              onClick={() =>
                ctx.openEditor(
                  '新增事实记忆',
                  {
                    id: crypto.randomUUID(),
                    personaId: ctx.activePersonaId,
                    scopeKind: 'user',
                    scopeReference: '',
                    content: '',
                    kind: 'fact',
                    confidence: 1,
                    importance: 0.7,
                  },
                  '/api/v1/memories',
                  'POST',
                )
              }
            >
              新增记忆
            </Button>
          </>
        }
      />

      <MetricRail
        items={[
          { label: '关系档案', value: number(relationships.length), note: `人工锁定 ${number(lockedCount)} 位` },
          { label: '事实记忆', value: number(memories.length), note: '按用户/群聊域隔离召回' },
          {
            label: '记忆开关',
            value: memoryPolicy.enabled === false ? '已关闭' : '运行中',
            tone: memoryPolicy.enabled === false ? 'idle' : 'ok',
            note: '自动提炼与向量召回',
          },
        ]}
      />

      <SectionTabs
        label="记忆与关系子视图"
        active={active}
        onChange={ctx.setTab}
        tabs={[
          { id: 'relationships', label: '关系', count: relationships.length },
          { id: 'facts', label: '事实', count: memories.length },
          { id: 'workspace', label: '工作区' },
          { id: 'policy', label: '策略' },
        ]}
      />

      {active === 'relationships' ? (
        <Panel accent="rose">
          <PanelHeading title="关系档案" />
          <div className="relationship-modern-grid">
            {relationships.map((relationship) => {
              const state = asRecord(relationship.state);
              return (
                <article className="relationship-modern-card" key={itemId(relationship)}>
                  <div className="relationship-modern-head">
                    <div>
                      <strong>{text(relationship.senderDisplayName, '未命名成员')}</strong>
                      <span>
                        {text(state.stage, '新成员')} · {state.intimacyLocked ? '人工锁定' : '自动演化'}
                      </span>
                    </div>
                    <strong className="tabular-nums">
                      {number(state.intimacy)}
                      <small>/ 100</small>
                    </strong>
                  </div>
                  <div className="relationship-meter">
                    <span className={`relationship-meter-value ${scoreBand(state.intimacy)}`} />
                  </div>
                  <p>
                    互动 {number(state.interactionCount)} 次 · 完整回复 {number(state.replyCount)} 次
                  </p>
                  <RowActions>
                    <Button
                      variant="ghost"
                      onClick={() =>
                        ctx.openEditor(
                          `调整关系 · ${text(relationship.senderDisplayName)}`,
                          relationship,
                          `/api/v1/relationships/${encodeURIComponent(itemId(relationship))}`,
                        )
                      }
                    >
                      调整
                    </Button>
                    <Button
                      variant="ghost"
                      icon={<Trash2 size={14} />}
                      aria-label={`清除关系 ${text(relationship.senderDisplayName, itemId(relationship))}`}
                      onClick={() =>
                        ctx.remove(`/api/v1/relationships/${encodeURIComponent(itemId(relationship))}`, '确定清除这段关系记录？')
                      }
                    />
                  </RowActions>
                </article>
              );
            })}
          </div>
          {!relationships.length ? <EmptyState text="关系会在真实互动后自动建立。" /> : null}
        </Panel>
      ) : null}

      {active === 'facts' ? (
        <WorkspaceSplit
          ratio="wide"
          primary={
            <Panel accent="cyan">
              <PanelHeading title="事实记忆清单" />
              {memories.length > 5 ? (
                <label className="module-filter-bar">
                  <Search size={14} aria-hidden="true" />
                  <input
                    type="search"
                    value={factFilter}
                    onChange={(e) => setFactFilter(e.target.value)}
                    onKeyDown={(e) => handleSearchEscape(e, () => setFactFilter(''))}
                    placeholder={`筛选 ${memories.length} 条记忆（内容 / 类型 / 用户标识）…`}
                    aria-label="筛选事实记忆"
                  />
                </label>
              ) : null}
              <div className="module-record-list">
                {filteredMemories.map((memory) => (
                  <RecordRow
                    key={itemId(memory)}
                    item={memory}
                    title={text(memory.content)}
                    icon="database"
                    meta={[
                      text(memory.kind),
                      text(memory.scopeReference),
                      `重要度 ${text(memory.importance)}`,
                      `召回 ${number(memory.accessCount)} 次`,
                    ]}
                    actions={
                      <>
                        <Button
                          variant="ghost"
                          icon={<Pencil size={14} />}
                          onClick={() => ctx.openEditor('纠正记忆', memory, `/api/v1/memories/${encodeURIComponent(itemId(memory))}?version=${encodeURIComponent(text(memory.updatedAt))}`)}
                        >
                          编辑
                        </Button>
                        <Button
                          variant="ghost"
                          icon={<Trash2 size={14} />}
                          aria-label="删除事实记忆"
                          onClick={() =>
                            ctx.remove(
                              `/api/v1/memories/${encodeURIComponent(itemId(memory))}?version=${encodeURIComponent(text(memory.updatedAt))}&personaId=${encodeURIComponent(text(memory.personaId, ctx.activePersonaId))}&scopeKind=${encodeURIComponent(text(memory.scopeKind, 'user'))}&scopeReference=${encodeURIComponent(text(memory.scopeReference, ''))}`,
                              '确定删除这条记忆？',
                            )
                          }
                        />
                      </>
                    }
                  />
                ))}
              </div>
              {!filteredMemories.length ? (
                <EmptyState
                  illustration={memories.length ? 'search' : 'empty'}
                  text={memories.length ? `未匹配到“${factFilter}”相关记忆` : '这个角色还没有可管理的记忆'}
                  suggestions={filterSuggestions(
                    factFilter,
                    memories,
                    (m) => `${text(m.content, '')} ${text(m.kind, '')} ${text(m.scopeReference, '')}`,
                    (m) => text(m.kind, text(m.scopeReference, text(m.content, '').slice(0, 12))),
                    (label) => setFactFilter(label),
                  )}
                  onClear={factFilter ? () => setFactFilter('') : undefined}
                />
              ) : null}
            </Panel>
          }
          aside={
            <PolicyPanel
              title="记忆与关系策略"
              value={memoryPolicy}
              endpointPath="/api/v1/integrations/memory_policy"
              accent="rose"
              compact
              onEdit={ctx.openEditor}
            />
          }
        />
      ) : null}

      {active === 'workspace' ? (
        <Panel accent="cyan">
          <PanelHeading
            title="Markdown 工作区与自动整理"
            action={
              <div className="row-actions">
                <Button variant="ghost" disabled={workspaceBusy} onClick={() => void runDream(true)}>
                  预览自动整理
                </Button>
                <Button variant="secondary" icon={<Sparkles size={14} />} disabled={workspaceBusy} onClick={() => void runDream(false)}>
                  立即整理去重
                </Button>
                <Button variant="ghost" disabled={workspaceBusy} onClick={() => void loadWorkspace(false)}>
                  加载工作区视图
                </Button>
                <Button variant="primary" disabled={workspaceBusy} onClick={() => void loadWorkspace(true)}>
                  同步导出文件
                </Button>
              </div>
            }
          />
          {workspaceNotice ? <p className="module-inline-note">{workspaceNotice}</p> : null}
          {dreamReport ? (
            <div className="module-record-list" style={{ marginBottom: 16 }}>
              <RecordRow
                item={dreamReport}
                title={`自动整理报告（${dreamReport.dryRun ? '仅预览' : '已执行'}）`}
                icon="sparkles"
                meta={[
                  `扫描 ${number(dreamReport.scanned)} 条`,
                  `去重 ${number(dreamReport.deduplicated)} 条`,
                  `过期清理 ${number(dreamReport.expiredCleaned)} 条`,
                  `保留 ${number(dreamReport.kept)} 条`,
                ]}
              />
            </div>
          ) : null}
          {workspaceDoc ? (
            <div>
              <div className="row-actions" style={{ marginBottom: 12 }}>
                <Button variant={workspaceFile === 'soulMarkdown' ? 'primary' : 'ghost'} onClick={() => setWorkspaceFile('soulMarkdown')}>
                  SOUL.md
                </Button>
                <Button variant={workspaceFile === 'memoryMarkdown' ? 'primary' : 'ghost'} onClick={() => setWorkspaceFile('memoryMarkdown')}>
                  MEMORY.md
                </Button>
                <Button variant={workspaceFile === 'skillsMarkdown' ? 'primary' : 'ghost'} onClick={() => setWorkspaceFile('skillsMarkdown')}>
                  SKILLS.md
                </Button>
              </div>
              <pre className="ws-code-preview">{text(workspaceDoc[workspaceFile], '（空内容）')}</pre>
            </div>
          ) : (
            <EmptyState text="点击「加载工作区视图」即可实时预览角色的 SOUL.md、MEMORY.md 与 SKILLS.md。" />
          )}
        </Panel>
      ) : null}

      {active === 'policy' ? (
        <PolicyPanel
          title="记忆与关系策略"
          value={memoryPolicy}
          endpointPath="/api/v1/integrations/memory_policy"
          accent="rose"
          maxFields={12}
          onEdit={ctx.openEditor}
        />
      ) : null}
    </ModuleShell>
  );
}
