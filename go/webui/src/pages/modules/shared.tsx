import { createRovingTabindex } from '@ai-design-system/effects';
import {
  Activity,
  Archive,
  BookOpen,
  ChevronDown,
  ChevronLeft,
  ChevronRight,
  CircleAlert,
  Code2,
  Cpu,
  Database,
  FileText,
  Gauge,
  HardDrive,
  KeyRound,
  Laptop,
  Link2,
  ListChecks,
  MessageSquare,
  Network,
  Pencil,
  Route,
  Server,
  Settings2,
  ShieldCheck,
  SlidersHorizontal,
  UserRound,
  Wrench,
} from 'lucide-react';
import { useCallback, useEffect, useRef, useState, type ReactNode } from 'react';
import type { ViewId } from '../../components/AppShell';
import { Button, Panel, PanelHeading, StatusDot } from '../../components/ui';
import { fieldSpec, humanValue } from '../../lib/settings-schema';
import { collectionItems, type JsonMap, type ModuleData } from '../../lib/api';

export type Accent = 'cyan' | 'rose' | 'amber' | 'violet' | 'green';
export type TabId = string;

export type RenderContext = {
  activeInstanceId: string;
  activeInstanceName?: string;
  activePersonaId: string;
  setPersonaId: (id: string) => void;
  tab: string;
  setTab: (tab: string) => void;
  onNavigate: (view: ViewId, section?: string) => void;
  openEditor: (title: string, value: unknown, path: string, method?: 'PUT' | 'POST', description?: string) => void;
  remove: (path: string, message: string) => Promise<void>;
  toggle: (path: string, value: boolean) => Promise<void>;
  inspect: (title: string, description: string, value: unknown) => void;
  notify?: (message: string, isError?: boolean) => void;
  reload: () => void;
  refreshRoot?: () => Promise<void> | void;
};

export const icons: Record<string, typeof Activity> = {
  activity: Activity,
  archive: Archive,
  book: BookOpen,
  code: Code2,
  cpu: Cpu,
  database: Database,
  file: FileText,
  gauge: Gauge,
  hardDrive: HardDrive,
  key: KeyRound,
  laptop: Laptop,
  link: Link2,
  list: ListChecks,
  message: MessageSquare,
  network: Network,
  route: Route,
  server: Server,
  settings: Settings2,
  shield: ShieldCheck,
  sparkles: SlidersHorizontal,
  user: UserRound,
  wrench: Wrench,
};

export function asRecord(value: unknown): JsonMap {
  return value && typeof value === 'object' && !Array.isArray(value) ? value as JsonMap : {};
}

export function text(value: unknown, fallback = '未设置') {
  if (value === undefined || value === null || value === '') return fallback;
  if (Array.isArray(value)) return value.join(' · ') || fallback;
  if (typeof value === 'object') return JSON.stringify(value);
  return String(value);
}

export function number(value: unknown) {
  const parsed = Number(value);
  return Number.isFinite(parsed) ? new Intl.NumberFormat('zh-CN').format(parsed) : '0';
}

export function enabled(value: unknown) {
  return value === true || value === 'true' || value === 1;
}

export function scoreBand(value: unknown) {
  const score = Math.max(0, Math.min(100, Number(value) || 0));
  if (score >= 80) return 'score-80';
  if (score >= 60) return 'score-60';
  if (score >= 40) return 'score-40';
  if (score >= 20) return 'score-20';
  return 'score-0';
}

export function itemId(item: JsonMap) {
  return text(item.id, text(item.lane, 'record'));
}

export function itemStatus(item: JsonMap) {
  if (enabled(item.enabled)) return { label: '启用', tone: 'ok' as const };
  if (item.enabled === false) return { label: '停用', tone: 'idle' as const };
  if (enabled(item.healthy) || ['connected', 'running', 'healthy'].includes(String(item.status))) {
    return { label: '正常', tone: 'ok' as const };
  }
  if (item.status) return { label: text(item.status), tone: 'warn' as const };
  return { label: '已登记', tone: 'idle' as const };
}

export function endpoint(path: string, id?: string) {
  return id ? `${path}/${encodeURIComponent(id)}` : path;
}

export function WorkspaceHeader({
  title,
  subtitle,
  badge,
  actions,
}: {
  title: string;
  subtitle?: string;
  badge?: ReactNode;
  actions?: ReactNode;
}) {
  return (
    <header className="ws-header">
      <div className="ws-header-main">
        <div className="ws-header-title-row">
          <h1>{title}</h1>
          {badge}
        </div>
        {subtitle ? <p className="ws-header-subtitle">{subtitle}</p> : null}
      </div>
      {actions ? <div className="ws-header-actions">{actions}</div> : null}
    </header>
  );
}

export function WorkspaceSplit({
  primary,
  aside,
  ratio = 'wide',
  className = '',
}: {
  primary: ReactNode;
  aside: ReactNode;
  ratio?: 'wide' | 'balanced';
  className?: string;
}) {
  return (
    <div className={`ws-split ws-split-${ratio} ${className}`.trim()}>
      <div className="ws-split-primary">{primary}</div>
      <aside className="ws-split-aside">{aside}</aside>
    </div>
  );
}

export function CollapsiblePanel({
  title,
  summaryMeta,
  defaultOpen = false,
  children,
}: {
  title: string;
  summaryMeta?: string;
  defaultOpen?: boolean;
  children: ReactNode;
}) {
  return (
    <details className="ws-collapsible" open={defaultOpen}>
      <summary className="ws-collapsible-summary">
        <div className="ws-collapsible-title">
          <ChevronDown size={15} className="ws-collapsible-caret" aria-hidden="true" />
          <strong>{title}</strong>
          {summaryMeta ? <span className="ws-collapsible-meta">{summaryMeta}</span> : null}
        </div>
      </summary>
      <div className="ws-collapsible-body">{children}</div>
    </details>
  );
}

export function SectionTabs({
  tabs,
  active,
  onChange,
  label = '功能切换',
}: {
  tabs: Array<{ id: TabId; label: string; count?: number }>;
  active: TabId;
  onChange: (id: TabId) => void;
  label?: string;
}) {
  const listRef = useRef<HTMLDivElement>(null);
  const [overflow, setOverflow] = useState({ left: false, right: false });

  const syncOverflow = useCallback(() => {
    const el = listRef.current;
    if (!el) return;
    setOverflow({
      left: el.scrollLeft > 4,
      right: el.scrollLeft + el.clientWidth < el.scrollWidth - 4,
    });
  }, []);

  useEffect(() => {
    syncOverflow();
    const el = listRef.current;
    if (!el) return undefined;
    const ro = typeof ResizeObserver !== 'undefined' ? new ResizeObserver(syncOverflow) : null;
    ro?.observe(el);
    return () => ro?.disconnect();
  }, [syncOverflow, tabs.length]);

  useEffect(() => {
    const el = listRef.current;
    if (!el) return undefined;
    const roving = createRovingTabindex(el, {
      itemSelector: '[role="tab"]',
      orientation: 'horizontal',
      loop: true,
    });
    const activeIndex = Math.max(0, tabs.findIndex((t) => t.id === active));
    roving.sync(activeIndex);
    return () => roving.destroy();
  }, [active, tabs]);

  useEffect(() => {
    const el = listRef.current;
    if (!el) return;
    const activeBtn = el.querySelector<HTMLElement>('[data-state="active"]');
    const reduced = typeof window !== 'undefined' && window.matchMedia?.('(prefers-reduced-motion: reduce)').matches;
    activeBtn?.scrollIntoView({ block: 'nearest', inline: 'nearest', behavior: reduced ? 'auto' : 'smooth' });
  }, [active]);

  return (
    <div
      className={`ws-tabs-wrap${overflow.left ? ' is-overflow-left' : ''}${overflow.right ? ' is-overflow-right' : ''}`}
    >
      <div
        ref={listRef}
        className="module-tabs"
        role="tablist"
        aria-label={label}
        onScroll={syncOverflow}
      >
        {tabs.map((tab) => (
          <button
            className="module-tab"
            type="button"
            role="tab"
            tabIndex={active === tab.id ? 0 : -1}
            aria-selected={active === tab.id}
            data-state={active === tab.id ? 'active' : 'inactive'}
            key={tab.id}
            onClick={() => onChange(tab.id)}
          >
            <span>{tab.label}</span>
            {tab.count === undefined ? null : <strong className="tabular-nums">{number(tab.count)}</strong>}
          </button>
        ))}
      </div>
    </div>
  );
}

export function MetricRail({
  items,
}: {
  items: Array<{ label: string; value: ReactNode; note?: string; accent?: Accent; tone?: 'ok' | 'warn' | 'bad' | 'idle' }>;
}) {
  return (
    <div className="module-metric-rail ws-metric-rail">
      {items.map((item) => (
        <article className="module-metric ws-metric-cell" key={item.label}>
          <div className="ws-metric-label">
            {item.tone ? <StatusDot tone={item.tone} /> : null}
            <span>{item.label}</span>
          </div>
          <strong className="tabular-nums">{item.value}</strong>
          {item.note ? <small>{item.note}</small> : null}
        </article>
      ))}
    </div>
  );
}

export function RowActions({ children }: { children: ReactNode }) {
  return <div className="module-row-actions">{children}</div>;
}

export function StatusLabel({ value }: { value: unknown }) {
  const status = itemStatus(asRecord(value));
  return (
    <span className="module-status">
      <StatusDot tone={status.tone} />
      {status.label}
    </span>
  );
}

export function EmptyState({ text: message, action }: { text: string; action?: ReactNode }) {
  return (
    <div className="module-empty">
      <CircleAlert size={20} />
      <strong>{message}</strong>
      {action}
    </div>
  );
}

export function RecordRow({
  item,
  title,
  icon = 'database',
  meta = [],
  detail,
  actions,
  current = false,
}: {
  item: JsonMap;
  title: string;
  icon?: string;
  meta?: string[];
  detail?: string;
  actions?: ReactNode;
  current?: boolean;
}) {
  const Icon = icons[icon] || Database;
  return (
    <article className={`module-record ${current ? 'is-current' : ''}`}>
      <span className="module-record-icon"><Icon size={16} /></span>
      <div className="module-record-main">
        <div className="module-record-title">
          <strong>{title}</strong>
          <StatusLabel value={item} />
        </div>
        {detail ? <p>{detail}</p> : null}
        <div className="module-record-meta">
          {meta.filter(Boolean).map((value) => <span key={value}>{value}</span>)}
        </div>
      </div>
      {actions ? <RowActions>{actions}</RowActions> : null}
    </article>
  );
}

export function RecordTable({
  items,
  columns,
  empty = '暂无记录',
}: {
  items: JsonMap[];
  columns: Array<{ key: string; label: string }>;
  empty?: string;
}) {
  const pageSize = 8;
  const [page, setPage] = useState(1);
  const pages = Math.max(1, Math.ceil(items.length / pageSize));
  useEffect(() => setPage((current) => Math.min(current, pages)), [pages]);
  if (!items.length) return <EmptyState text={empty} />;
  const visibleItems = items.slice((page - 1) * pageSize, page * pageSize);
  return (
    <div className="module-table-shell">
      <div className="module-table-wrap">
        <table className="module-table">
          <thead><tr>{columns.map((column) => <th key={column.key}>{column.label}</th>)}</tr></thead>
          <tbody>
            {visibleItems.map((item, index) => (
              <tr key={itemId(item) + index}>
                {columns.map((column) => <td key={column.key}>{text(item[column.key], '-')}</td>)}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      <TablePager page={page} pages={pages} total={items.length} pageSize={pageSize} onPage={setPage} />
    </div>
  );
}

export function TablePager({ page, pages, total, pageSize, onPage }: { page: number; pages: number; total: number; pageSize: number; onPage: (page: number) => void }) {
  if (total <= pageSize) return null;
  return (
    <div className="module-table-pager">
      <span>第 {page} / {pages} 页 · 共 {total} 条</span>
      <div>
        <Button variant="ghost" icon={<ChevronLeft size={14} />} aria-label="上一页" title="上一页" disabled={page <= 1} onClick={() => onPage(page - 1)} />
        <Button variant="ghost" icon={<ChevronRight size={14} />} aria-label="下一页" title="下一页" disabled={page >= pages} onClick={() => onPage(page + 1)} />
      </div>
    </div>
  );
}

export function PolicyPanel({
  title,
  description,
  value,
  endpointPath,
  accent = 'cyan',
  compact = false,
  maxFields = 6,
  onEdit,
}: {
  title: string;
  description?: string;
  value: unknown;
  endpointPath: string;
  accent?: Accent;
  compact?: boolean;
  maxFields?: number;
  onEdit: (title: string, value: unknown, path: string, method?: 'PUT' | 'POST') => void;
}) {
  const entries = Object.entries(asRecord(value))
    .filter(([key]) => !fieldSpec(endpointPath, key).readOnly)
    .sort(([a], [b]) => Number(Boolean(fieldSpec(endpointPath, a).advanced)) - Number(Boolean(fieldSpec(endpointPath, b).advanced)));
  const visible = entries.slice(0, maxFields);
  return (
    <Panel accent={accent} className={compact ? 'ws-policy-compact' : ''}>
      <PanelHeading
        title={title}
        description={description}
        action={<Button variant="ghost" icon={<Pencil size={14} />} onClick={() => onEdit(title, value, endpointPath, 'PUT')}>编辑</Button>}
      />
      <div className={`policy-preview${compact ? ' is-compact' : ''}`}>
        {visible.map(([key, entry]) => (
          <div key={key}><span>{fieldSpec(endpointPath, key).label}</span><strong>{humanValue(endpointPath, key, entry)}</strong></div>
        ))}
        {!visible.length ? <span className="muted">尚未配置策略字段</span> : null}
      </div>
      {entries.length > maxFields ? (
        <p className="ws-policy-more">共 {entries.length} 项配置，点击右上角「编辑」调整全部参数</p>
      ) : null}
    </Panel>
  );
}

export function ModuleShell({ children, accent = 'cyan' }: { children: ReactNode; accent?: Accent }) {
  return <div className={`module-body module-body-${accent}`}>{children}</div>;
}

export function PersonaSelector({ data, ctx }: { data: ModuleData; ctx: RenderContext }) {
  const people = collectionItems<JsonMap>(data.personas);
  if (!people.length) return null;
  const selected = ctx.activePersonaId || text(people[0].id);
  return (
    <label className="module-select">
      <span>当前角色</span>
      <select value={selected} onChange={(event) => ctx.setPersonaId(event.target.value)}>
        {people.map((persona) => <option value={text(persona.id)} key={text(persona.id)}>{text(persona.name, text(persona.id))}</option>)}
      </select>
    </label>
  );
}
