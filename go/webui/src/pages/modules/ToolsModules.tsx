import { Check, Download, Pencil, Plus, RefreshCw, Search, Trash2, X } from 'lucide-react';
import { useState } from 'react';
import { Button, Panel, PanelHeading } from '../../components/ui';
import { apiRequest, collectionItems, type JsonMap, type ModuleData } from '../../lib/api';
import { PolicyPanel } from './PolicyPanel';
import {
  asRecord,
  CollapsiblePanel,
  EmptyState,
  enabled,
  endpoint,
  filterSuggestions,
  handleSearchEscape,
  itemId,
  MetricRail,
  ModuleShell,
  number,
  RecordRow,
  SectionTabs,
  text,
  useSessionState,
  WorkspaceHeader,
  WorkspaceSplit,
  type RenderContext,
} from './shared';

const TOOL_TABS = new Set(['skills', 'tools', 'mcp', 'knowledge']);

export function ToolsModule({ data, ctx }: { data: ModuleData; ctx: RenderContext }) {
  const skills = collectionItems<JsonMap>(data.skills);
  const tools = collectionItems<JsonMap>(data.tools);
  const mcp = collectionItems<JsonMap>(data.mcp);
  const presets = collectionItems<JsonMap>(data.mcpPresets);
  const docs = collectionItems<JsonMap>(data.documents);
  const candidates = collectionItems<JsonMap>(data.candidates);
  const integrations = collectionItems<JsonMap>(data.integrations);
  const policyMap = Object.fromEntries(integrations.map((item) => [text(item.id), asRecord(item.config)]));

  const [registryQuery, setRegistryQuery] = useState('');
  const [listFilter, setListFilter] = useSessionState('nisoo:mod-tools-q', '');
  const [ecosystemBusy, setEcosystemBusy] = useState(false);
  const [ecosystemNotice, setEcosystemNotice] = useState('');

  const pendingCandidates = candidates.filter((candidate) => text(candidate.status) === 'pending');
  const reviewedCount = candidates.length - pendingCandidates.length;
  const active = TOOL_TABS.has(ctx.tab) ? ctx.tab : ctx.tab === 'presets' ? 'mcp' : 'skills';
  const filterNorm = listFilter.trim().toLowerCase();
  const matchRow = (row: JsonMap, fields: string[]) =>
    !filterNorm || fields.some((field) => text(row[field], '').toLowerCase().includes(filterNorm));
  const filteredSkills = skills.filter((s) => matchRow(s, ['name', 'id', 'description', 'source']));
  const filteredTools = tools.filter((t) => matchRow(t, ['name', 'id', 'description', 'adapterRef', 'capabilities']));
  const filteredMcp = mcp.filter((m) => matchRow(m, ['name', 'id', 'endpoint', 'command', 'toolPrefix']));
  const filteredDocs = docs.filter((d) => matchRow(d, ['title', 'id', 'namespace', 'sourceUri']));

  async function runRegistrySearch() {
    if (ecosystemBusy) return;
    setEcosystemBusy(true);
    setEcosystemNotice('');
    try {
      const result = await apiRequest<JsonMap>(`/api/v1/mcp/registry/search?q=${encodeURIComponent(registryQuery.trim())}&limit=8`);
      ctx.inspect('官方 MCP Registry 搜索结果', '可复制其中 suggestedPayload，直接在本页新增 MCP 服务，或让阿栖通过 manage_mcp_ecosystem 自动注册。', result);
    } catch (cause) {
      setEcosystemNotice(cause instanceof Error ? cause.message : '官方 MCP Registry 搜索失败');
    } finally {
      setEcosystemBusy(false);
    }
  }

  async function installPreset(presetId: string) {
    if (ecosystemBusy) return;
    setEcosystemBusy(true);
    setEcosystemNotice('');
    try {
      const result = await apiRequest<JsonMap>('/api/v1/mcp/presets/install', {
        method: 'POST',
        body: JSON.stringify({ presetId }),
      });
      const hint = text(result.allowlistHint, '');
      setEcosystemNotice(hint || `已预制 ${presetId}。`);
      ctx.reload();
    } catch (cause) {
      setEcosystemNotice(cause instanceof Error ? cause.message : '预制 MCP 安装失败');
    } finally {
      setEcosystemBusy(false);
    }
  }

  return (
    <ModuleShell accent="amber">
      <WorkspaceHeader
        title="技能、工具与知识"
        badge={
          pendingCandidates.length > 0 ? (
            <span className="ws-header-badge is-warn">待审候选知识 {pendingCandidates.length} 条</span>
          ) : undefined
        }
        actions={
          active === 'skills' ? (
            <>
              <Button
                variant="secondary"
                icon={<Download size={15} />}
                onClick={() =>
                  ctx.openEditor(
                    '从 URL / GitHub / ClawHub 导入 SKILL.md',
                    { url: '', slug: '', adminOnly: true },
                    '/api/v1/skills/import',
                    'POST',
                    '支持 SKILL.md 直链、GitHub blob 链接或 clawhub:<slug>；默认仅管理员可触发。',
                  )
                }
              >
                导入 SKILL.md
              </Button>
              <Button
                variant="primary"
                icon={<Plus size={15} />}
                onClick={() =>
                  ctx.openEditor(
                    '新增技能',
                    {
                      id: crypto.randomUUID(),
                      name: '',
                      description: '',
                      instructions: '',
                      enabled: true,
                      activationMode: 'any',
                      triggers: [],
                      attachmentKinds: [],
                      requiredTools: [],
                      requiredMcpServers: [],
                      allowedAuthorities: ['member', 'admin'],
                      personaIds: [],
                      priority: 0,
                    },
                    '/api/v1/skills',
                    'POST',
                  )
                }
              >
                新增技能
              </Button>
            </>
          ) : active === 'tools' ? (
            <Button
              variant="primary"
              icon={<Plus size={15} />}
              onClick={() =>
                ctx.openEditor(
                  '新增工具',
                  {
                    id: crypto.randomUUID(),
                    name: '',
                    description: '',
                    capabilities: [],
                    riskLevel: 0,
                    enabled: true,
                    adapterRef: '',
                    allowedAuthorities: ['member', 'admin'],
                    approvalMode: 'auto',
                    timeoutSeconds: 30,
                    inputSchema: { type: 'object', properties: {} },
                  },
                  '/api/v1/tools',
                  'POST',
                )
              }
            >
              新增工具
            </Button>
          ) : active === 'mcp' ? (
            <Button
              variant="primary"
              icon={<Plus size={15} />}
              onClick={() =>
                ctx.openEditor(
                  '新增 MCP 服务',
                  {
                    id: crypto.randomUUID(),
                    name: '',
                    transport: 'http',
                    endpoint: '',
                    command: '',
                    args: [],
                    toolPrefix: 'mcp',
                    enabled: false,
                    secretRef: '',
                    allowedTools: [],
                    allowedAuthorities: ['admin'],
                    approvalMode: 'admin_only',
                    timeoutSeconds: 30,
                  },
                  '/api/v1/mcp/servers',
                  'POST',
                )
              }
            >
              新增 MCP
            </Button>
          ) : (
            <Button
              variant="primary"
              icon={<Plus size={15} />}
              onClick={() =>
                ctx.openEditor(
                  '新增知识文档',
                  { id: crypto.randomUUID(), namespace: 'default', title: '', sourceUri: '', content: '', metadata: {} },
                  '/api/v1/knowledge/documents',
                  'POST',
                )
              }
            >
              新增知识文档
            </Button>
          )
        }
      />

      <MetricRail
        items={[
          { label: '启用技能', value: `${number(skills.filter((item) => enabled(item.enabled)).length)} / ${number(skills.length)}`, note: '数据库 + 文件热加载' },
          { label: '内置工具', value: number(tools.length), note: '权限与审批受控' },
          { label: 'MCP 服务', value: `${number(mcp.filter((item) => enabled(item.enabled)).length)} / ${number(mcp.length)}`, note: `内置 ${number(presets.length)} 项开源预设` },
          {
            label: '知识文档 / 待审',
            value: `${number(docs.length)} / ${number(pendingCandidates.length)}`,
            tone: pendingCandidates.length > 0 ? 'warn' : 'ok',
            note: pendingCandidates.length > 0 ? '建议及时审批入库' : '审核队列已清空',
          },
        ]}
      />

      <SectionTabs
        label="技能工具与知识分类"
        active={active}
        onChange={(next) => {
          setListFilter('');
          ctx.setTab(next);
        }}
        tabs={[
          { id: 'skills', label: '技能目录', count: skills.length },
          { id: 'tools', label: '内置工具', count: tools.length },
          { id: 'mcp', label: 'MCP 生态与预设', count: mcp.length },
          { id: 'knowledge', label: '知识库与审核', count: docs.length + pendingCandidates.length },
        ]}
      />

      {active === 'skills' ? (
        <Panel accent="amber">
          <PanelHeading title="技能目录" />
          {skills.length > 5 ? (
            <label className="module-filter-bar">
              <Search size={14} aria-hidden="true" />
              <input
                type="search"
                value={listFilter}
                onChange={(e) => setListFilter(e.target.value)}
                onKeyDown={(e) => handleSearchEscape(e, () => setListFilter(''))}
                placeholder={`筛选 ${skills.length} 个技能（名称 / 说明 / 来源）…`}
                aria-label="筛选技能目录"
              />
            </label>
          ) : null}
          <div className="module-record-list">
            {filteredSkills.map((skill) => {
              const isFileSkill = text(skill.source) === 'file' || itemId(skill).startsWith('file:');
              return (
                <RecordRow
                  key={itemId(skill)}
                  item={skill}
                  title={text(skill.name, itemId(skill))}
                  icon={isFileSkill ? 'file' : 'sparkles'}
                  detail={text(skill.description, '无技能说明')}
                  meta={[
                    isFileSkill ? 'SKILL.md 热加载' : '数据库技能',
                    `触发 ${text(skill.triggers, text(skill.attachmentKinds, '始终'))}`,
                    `工具 ${text(skill.requiredTools, '无')}`,
                    `MCP ${text(skill.requiredMcpServers, '无')}`,
                    `优先级 ${text(skill.priority, '0')}`,
                  ]}
                  actions={
                    isFileSkill ? (
                      <span className="module-readonly">文件热加载只读</span>
                    ) : (
                      <>
                        <Button variant="ghost" icon={<Pencil size={14} />} onClick={() => ctx.openEditor('编辑技能', skill, endpoint('/api/v1/skills', itemId(skill)))}>
                          编辑
                        </Button>
                        <Button variant="ghost" icon={enabled(skill.enabled) ? <X size={14} /> : <Check size={14} />} onClick={() => ctx.toggle(endpoint('/api/v1/skills', itemId(skill)), enabled(skill.enabled))}>
                          {enabled(skill.enabled) ? '停用' : '启用'}
                        </Button>
                        <Button
                          variant="ghost"
                          icon={<Trash2 size={14} />}
                          aria-label={`删除技能 ${text(skill.name, itemId(skill))}`}
                          onClick={() => ctx.remove(endpoint('/api/v1/skills', itemId(skill)), '确定删除这个技能？')}
                        />
                      </>
                    )
                  }
                />
              );
            })}
            {!filteredSkills.length ? (
              <EmptyState
                illustration={skills.length ? 'search' : 'empty'}
                text={skills.length ? `未匹配到“${listFilter}”相关技能` : '暂无技能'}
                suggestions={filterSuggestions(
                  listFilter,
                  skills,
                  (s) => `${text(s.name, '')} ${text(s.description, '')} ${text(s.source, '')}`,
                  (s) => text(s.name, itemId(s)),
                  (label) => setListFilter(label),
                )}
                onClear={listFilter ? () => setListFilter('') : undefined}
              />
            ) : null}
          </div>
        </Panel>
      ) : null}

      {active === 'tools' ? (
        <Panel accent="amber">
          <PanelHeading title="内置工具注册表" />
          {tools.length > 5 ? (
            <label className="module-filter-bar">
              <Search size={14} aria-hidden="true" />
              <input
                type="search"
                value={listFilter}
                onChange={(e) => setListFilter(e.target.value)}
                onKeyDown={(e) => handleSearchEscape(e, () => setListFilter(''))}
                placeholder={`筛选 ${tools.length} 个内置工具（名称 / 适配器 / 能力）…`}
                aria-label="筛选工具注册表"
              />
            </label>
          ) : null}
          <div className="module-record-list">
            {filteredTools.map((tool) => (
              <RecordRow
                key={itemId(tool)}
                item={tool}
                title={text(tool.name, itemId(tool))}
                icon="wrench"
                detail={text(tool.description, '无工具说明')}
                meta={[
                  `适配器 ${text(tool.adapterRef, '未配置')}`,
                  `风险 ${text(tool.riskLevel, '0')}`,
                  `审批 ${text(tool.approvalMode, '未设置')}`,
                  text(tool.capabilities, '无能力声明'),
                ]}
                actions={
                  <>
                    <Button variant="ghost" icon={<Pencil size={14} />} onClick={() => ctx.openEditor('编辑工具', tool, endpoint('/api/v1/tools', itemId(tool)))}>
                      编辑
                    </Button>
                    <Button variant="ghost" icon={enabled(tool.enabled) ? <X size={14} /> : <Check size={14} />} onClick={() => ctx.toggle(endpoint('/api/v1/tools', itemId(tool)), enabled(tool.enabled))}>
                      {enabled(tool.enabled) ? '停用' : '启用'}
                    </Button>
                    <Button
                      variant="ghost"
                      icon={<Trash2 size={14} />}
                      aria-label={`删除工具 ${text(tool.name, itemId(tool))}`}
                      onClick={() => ctx.remove(endpoint('/api/v1/tools', itemId(tool)), '确定删除这个工具？')}
                    />
                  </>
                }
              />
            ))}
            {!filteredTools.length ? (
              <EmptyState
                illustration={tools.length ? 'search' : 'empty'}
                text={tools.length ? `未匹配到“${listFilter}”相关工具` : '暂无工具'}
                suggestions={filterSuggestions(
                  listFilter,
                  tools,
                  (t) => `${text(t.name, '')} ${text(t.adapterRef, '')} ${text(t.capabilities, '')}`,
                  (t) => text(t.name, itemId(t)),
                  (label) => setListFilter(label),
                )}
                onClear={listFilter ? () => setListFilter('') : undefined}
              />
            ) : null}
          </div>
        </Panel>
      ) : null}

      {active === 'mcp' ? (
        <WorkspaceSplit
          ratio="wide"
          primary={
            <Panel accent="cyan">
              <PanelHeading title="已安装 MCP 服务" />
              {mcp.length > 5 ? (
                <label className="module-filter-bar">
                  <Search size={14} aria-hidden="true" />
                  <input
                    type="search"
                    value={listFilter}
                    onChange={(e) => setListFilter(e.target.value)}
                    onKeyDown={(e) => handleSearchEscape(e, () => setListFilter(''))}
                    placeholder={`筛选 ${mcp.length} 个 MCP 服务…`}
                    aria-label="筛选 MCP 服务"
                  />
                </label>
              ) : null}
              <div className="module-record-list">
                {filteredMcp.map((server) => (
                  <RecordRow
                    key={itemId(server)}
                    item={server}
                    title={text(server.name, itemId(server))}
                    icon="network"
                    detail={text(server.endpoint, text(server.command, '未配置连接地址'))}
                    meta={[
                      text(server.transport, 'http'),
                      `前缀 ${text(server.toolPrefix, '无')}`,
                      `审批 ${text(server.approvalMode, '未设置')}`,
                      `白名单 ${text(server.allowedTools, '全部')}`,
                    ]}
                    actions={
                      <>
                        {enabled(server.enabled) ? (
                          <Button
                            variant="ghost"
                            icon={<RefreshCw size={14} />}
                            onClick={async () => {
                              try {
                                const result = await apiRequest<JsonMap>(endpoint('/api/v1/mcp/servers', itemId(server)) + '/discover', {
                                  method: 'POST',
                                  body: '{}',
                                });
                                ctx.inspect('MCP 实时发现', '本次结果来自 Core 的实时探测，不会自动写入工具目录。', result);
                              } catch (cause) {
                                const msg = cause instanceof Error ? cause.message : 'MCP 检测失败';
                                setEcosystemNotice(msg);
                                ctx.notify?.(msg, true);
                              }
                            }}
                          >
                            检测
                          </Button>
                        ) : null}
                        {enabled(server.enabled) ? (
                          <Button
                            variant="ghost"
                            icon={<Download size={14} />}
                            onClick={async () => {
                              try {
                                const result = await apiRequest<JsonMap>(endpoint('/api/v1/mcp/servers', itemId(server)) + '/sync-tools', {
                                  method: 'POST',
                                  body: '{}',
                                });
                                ctx.reload();
                                ctx.inspect('MCP 白名单已同步', `已同步 ${number(result.count)} 个工具到允许列表。`, result);
                              } catch (cause) {
                                const msg = cause instanceof Error ? cause.message : '同步工具白名单失败';
                                setEcosystemNotice(msg);
                                ctx.notify?.(msg, true);
                              }
                            }}
                          >
                            同步工具
                          </Button>
                        ) : null}
                        <Button variant="ghost" icon={<Pencil size={14} />} onClick={() => ctx.openEditor('编辑 MCP 服务', server, endpoint('/api/v1/mcp/servers', itemId(server)))}>
                          编辑
                        </Button>
                        {text(server.transport) === 'stdio' ? (
                          <span className="module-readonly">服务端启用</span>
                        ) : (
                          <Button variant="ghost" icon={enabled(server.enabled) ? <X size={14} /> : <Check size={14} />} onClick={() => ctx.toggle(endpoint('/api/v1/mcp/servers', itemId(server)), enabled(server.enabled))}>
                            {enabled(server.enabled) ? '停用' : '启用'}
                          </Button>
                        )}
                        <Button
                          variant="ghost"
                          icon={<Trash2 size={14} />}
                          aria-label={`删除 MCP 服务 ${text(server.name, itemId(server))}`}
                          onClick={() => ctx.remove(endpoint('/api/v1/mcp/servers', itemId(server)), '确定删除这个 MCP 服务？')}
                        />
                      </>
                    }
                  />
                ))}
                {!filteredMcp.length ? (
                  <EmptyState
                    illustration={mcp.length ? 'search' : 'empty'}
                    text={mcp.length ? `未匹配到“${listFilter}”相关 MCP 服务` : '暂无 MCP 服务，可从右侧开源预设一键预制'}
                    suggestions={filterSuggestions(
                      listFilter,
                      mcp,
                      (m) => `${text(m.name, '')} ${text(m.endpoint, '')} ${text(m.toolPrefix, '')}`,
                      (m) => text(m.name, itemId(m)),
                      (label) => setListFilter(label),
                    )}
                    onClear={listFilter ? () => setListFilter('') : undefined}
                  />
                ) : null}
              </div>
            </Panel>
          }
          aside={
            <Panel accent="cyan">
              <PanelHeading title="开源预设 & 官方 Registry" />
              <div className="ws-inline-form" style={{ gridTemplateColumns: 'minmax(0, 1fr) auto' }}>
                <input
                  type="text"
                  value={registryQuery}
                  onChange={(event) => setRegistryQuery(event.target.value)}
                  onKeyDown={(event) => {
                    if (event.nativeEvent.isComposing) return;
                    if (event.key === 'Enter') {
                      event.preventDefault();
                      void runRegistrySearch();
                    }
                  }}
                  placeholder="搜官方 Registry（如 github / sql）"
                  aria-label="搜索官方 MCP Registry"
                />
                <Button variant="secondary" icon={<Search size={14} />} disabled={ecosystemBusy} onClick={() => void runRegistrySearch()}>
                  搜索
                </Button>
              </div>
              {ecosystemNotice ? <p className="module-inline-note">{ecosystemNotice}</p> : null}
              <div className="module-record-list">
                {presets.map((preset) => (
                  <RecordRow
                    key={itemId(preset)}
                    item={preset}
                    title={`${text(preset.name, itemId(preset))}${preset.installed ? '（已装）' : ''}`}
                    icon="network"
                    detail={`${text(preset.description, '')}${text(preset.installHint) ? ' · ' + text(preset.installHint) : ''}`}
                    meta={[`分类 ${text(preset.category, 'general')}`, text(preset.transport, 'http')]}
                    actions={
                      <>
                        <Button variant="primary" disabled={ecosystemBusy || Boolean(preset.installed)} onClick={() => void installPreset(itemId(preset))}>
                          {preset.installed ? '已预制' : '一键预制'}
                        </Button>
                        <Button
                          variant="ghost"
                          icon={<Pencil size={14} />}
                          onClick={() =>
                            ctx.openEditor(
                              `自定义预制 · ${text(preset.name, itemId(preset))}`,
                              {
                                presetId: itemId(preset),
                                id: itemId(preset),
                                name: text(preset.name, ''),
                                transport: text(preset.transport, 'http'),
                                endpoint: text(preset.endpoint, ''),
                                command: text(preset.command, ''),
                                args: Array.isArray(preset.args) ? preset.args : [],
                                toolPrefix: text(preset.toolPrefix, 'mcp'),
                                secretRef: text(preset.secretRef, ''),
                                enabled: false,
                              },
                              '/api/v1/mcp/presets/install',
                              'POST',
                            )
                          }
                        >
                          自定义
                        </Button>
                      </>
                    }
                  />
                ))}
                {!presets.length ? <EmptyState text="暂无 MCP 预设模板。" /> : null}
              </div>
            </Panel>
          }
        />
      ) : null}

      {active === 'knowledge' ? (
        <>
          <WorkspaceSplit
            ratio="wide"
            primary={
              <Panel accent="cyan">
                <PanelHeading title="正式知识文档" />
                {docs.length > 5 ? (
                  <label className="module-filter-bar">
                    <Search size={14} aria-hidden="true" />
                    <input
                      type="search"
                      value={listFilter}
                      onChange={(e) => setListFilter(e.target.value)}
                      onKeyDown={(e) => handleSearchEscape(e, () => setListFilter(''))}
                      placeholder={`筛选 ${docs.length} 篇知识文档（标题 / 命名空间 / 来源）…`}
                      aria-label="筛选正式知识文档"
                    />
                  </label>
                ) : null}
                <div className="module-record-list">
                  {filteredDocs.map((doc) => {
                    const ns = encodeURIComponent(text(doc.namespace, 'default'));
                    const docPath = `/api/v1/knowledge/documents/${encodeURIComponent(itemId(doc))}?namespace=${ns}`;
                    return (
                      <RecordRow
                        key={`${text(doc.namespace, 'default')}:${itemId(doc)}`}
                        item={doc}
                        title={text(doc.title, itemId(doc))}
                        icon="file"
                        detail={text(doc.sourceUri, '手工录入')}
                        meta={[`命名空间 ${text(doc.namespace, 'default')}`, `Hash ${text(doc.contentHash, '未计算')}`, text(doc.updatedAt, '未更新')]}
                        actions={
                          <>
                            <Button variant="ghost" icon={<Pencil size={14} />} onClick={() => ctx.openEditor('编辑知识文档', doc, docPath)}>
                              编辑
                            </Button>
                            <Button
                              variant="ghost"
                              icon={<Trash2 size={14} />}
                              aria-label={`删除知识文档 ${text(doc.title, itemId(doc))}`}
                              onClick={() => ctx.remove(docPath, '确定删除这份知识文档？')}
                            />
                          </>
                        }
                      />
                    );
                  })}
                </div>
                {!filteredDocs.length ? (
                  <EmptyState
                    illustration={docs.length ? 'search' : 'empty'}
                    text={docs.length ? `未匹配到“${listFilter}”相关知识文档` : '暂无正式知识文档'}
                    suggestions={filterSuggestions(
                      listFilter,
                      docs,
                      (d) => `${text(d.title, '')} ${text(d.namespace, '')} ${text(d.sourceUri, '')}`,
                      (d) => text(d.title, itemId(d)),
                      (label) => setListFilter(label),
                    )}
                    onClear={listFilter ? () => setListFilter('') : undefined}
                  />
                ) : null}
              </Panel>
            }
            aside={
              <Panel accent="amber">
                <PanelHeading title="候选知识待审队列" />
                <div className="module-record-list">
                  {pendingCandidates.map((candidate) => (
                    <RecordRow
                      key={itemId(candidate)}
                      item={candidate}
                      title={text(candidate.title, itemId(candidate))}
                      icon="archive"
                      detail={text(candidate.content, '无候选正文')}
                      meta={[text(candidate.source, '未知来源'), text(candidate.createdAt, '未记录')]}
                      actions={
                        <>
                          <Button
                            variant="primary"
                            icon={<Check size={14} />}
                            onClick={() =>
                              apiRequest(`/api/v1/runtime/knowledge-candidates/${encodeURIComponent(itemId(candidate))}/review`, {
                                method: 'POST',
                                body: JSON.stringify({ decision: 'approved', authority: 'admin', knowledgeNamespace: 'default' }),
                              }).then(ctx.reload)
                            }
                          >
                            批准
                          </Button>
                          <Button
                            variant="ghost"
                            onClick={() =>
                              apiRequest(`/api/v1/runtime/knowledge-candidates/${encodeURIComponent(itemId(candidate))}/review`, {
                                method: 'POST',
                                body: JSON.stringify({ decision: 'rejected', authority: 'admin', knowledgeNamespace: 'default' }),
                              }).then(ctx.reload)
                            }
                          >
                            拒绝
                          </Button>
                          <Button
                            variant="ghost"
                            icon={<Trash2 size={14} />}
                            aria-label={`删除候选知识 ${text(candidate.title, itemId(candidate))}`}
                            onClick={() => ctx.remove(`/api/v1/runtime/knowledge-candidates/${encodeURIComponent(itemId(candidate))}`, '确定删除这个候选知识？')}
                          />
                        </>
                      }
                    />
                  ))}
                </div>
                {!pendingCandidates.length ? (
                  <EmptyState
                    text={
                      reviewedCount > 0
                        ? `当前无待审候选（历史已处理 ${reviewedCount} 条，超过 30 天会自动清理）。`
                        : '暂无待审候选知识。'
                    }
                  />
                ) : null}
              </Panel>
            }
          />

          <CollapsiblePanel title="检索向量、文档解析与默认注入策略" summaryMeta="点击展开调整底层 RAG 与上下文注入参数">
            <div className="module-policy-grid">
              <PolicyPanel title="检索与向量" value={policyMap.retrieval_policy} endpointPath="/api/v1/integrations/retrieval_policy" accent="amber" onEdit={ctx.openEditor} />
              <PolicyPanel title="文档与多模态" value={policyMap.document_policy} endpointPath="/api/v1/integrations/document_policy" accent="cyan" onEdit={ctx.openEditor} />
              <PolicyPanel
                title="默认注入策略"
                value={Object.fromEntries(
                  Object.entries(asRecord(data.config)).filter(([k]) => !['learningEnabled', 'learningTopics', 'learningIntervalHours', 'lastCollectedAt'].includes(k)),
                )}
                endpointPath="/api/v1/runtime/config"
                accent="cyan"
                onEdit={ctx.openEditor}
              />
            </div>
          </CollapsiblePanel>
        </>
      ) : null}
    </ModuleShell>
  );
}
