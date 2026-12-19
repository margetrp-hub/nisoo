import { createRovingTabindex, findZeroResultSuggestions, trackDualSpringIndicator } from '@ai-design-system/effects';
import { UiEmptyState, type EmptyIllustration } from '@ai-design-system/react';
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
  Route,
  Server,
  Settings2,
  ShieldCheck,
  SlidersHorizontal,
  UserRound,
  Wrench,
} from 'lucide-react';
import { useCallback, useEffect, useRef, useState, type KeyboardEvent, type ReactNode } from 'react';
import type { ViewId } from '../../components/AppShell';
import { Button, Panel, PanelHeading, StatusDot } from '../../components/ui';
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

const zhSharedNumber = new Intl.NumberFormat('zh-CN');

export function number(value: unknown) {
  const parsed = Number(value);
  return Number.isFinite(parsed) ? zhSharedNumber.format(parsed) : '0';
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

  const tabsKey = tabs.map((t) => t.id).join('|');
  const activeIndex = Math.max(0, tabs.findIndex((t) => t.id === active));

  const rovingRef = useRef<ReturnType<typeof createRovingTabindex> | null>(null);

  useEffect(() => {
    const el = listRef.current;
    if (!el) return undefined;
    const roving = createRovingTabindex(el, {
      itemSelector: '[role="tab"]',
      orientation: 'horizontal',
      loop: true,
    });
    rovingRef.current = roving;
    const stopSpring = trackDualSpringIndicator(el, {
      selector: '[role="tab"][data-state="active"]',
    });
    return () => {
      stopSpring();
      roving.destroy();
      rovingRef.current = null;
    };
  }, [tabsKey]);

  useEffect(() => {
    rovingRef.current?.sync(activeIndex);
  }, [activeIndex, tabsKey]);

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
        <span className="ws-tabs-spring-indicator" aria-hidden="true" />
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

export function useSessionState(storageKey: string, initialValue: string): [string, (next: string) => void] {
  const [value, setValue] = useState<string>(() => {
    try {
      return window.sessionStorage.getItem(storageKey) ?? initialValue;
    } catch {
      return initialValue;
    }
  });
  const setPersisted = useCallback(
    (next: string) => {
      setValue(next);
      try {
        if (next === initialValue) window.sessionStorage.removeItem(storageKey);
        else window.sessionStorage.setItem(storageKey, next);
      } catch {
        // ignore storage quota errors
      }
    },
    [initialValue, storageKey],
  );
  return [value, setPersisted];
}

export function handleSearchEscape(event: KeyboardEvent<HTMLInputElement>, onClear: () => void) {
  if (event.nativeEvent.isComposing) return;
  if (event.key === 'Escape' && event.currentTarget.value) {
    event.preventDefault();
    onClear();
  }
}

export function filterSuggestions<T>(
  query: string,
  items: T[],
  getText: (item: T) => string,
  getLabel: (item: T) => string,
  onSelect: (label: string) => void,
  limit = 3,
): Array<{ label: string; onClick: () => void }> {
  const q = query.trim();
  if (!q || !items.length) return [];
  const fuzzy = findZeroResultSuggestions(q, items, { limit: limit * 2, getText });
  const source = fuzzy.length ? fuzzy : items.slice(0, limit * 2);
  const seen = new Set<string>();
  const out: Array<{ label: string; onClick: () => void }> = [];
  for (const item of source) {
    const label = getLabel(item).trim();
    if (!label || seen.has(label)) continue;
    seen.add(label);
    out.push({ label, onClick: () => onSelect(label) });
    if (out.length >= limit) break;
  }
  return out;
}

export function EmptyState({
  text: message,
  description = '',
  illustration = 'empty',
  action,
  onClear,
  suggestions,
}: {
  text: string;
  description?: string;
  illustration?: EmptyIllustration;
  action?: ReactNode;
  onClear?: () => void;
  suggestions?: Array<{ label: string; onClick: () => void }>;
}) {
  return (
    <UiEmptyState
      illustration={illustration}
      className="module-empty-state"
      title={message}
      description={description}
    >
      {suggestions?.length || onClear || action ? (
        <div className="module-empty-actions">
          {suggestions?.map((sug) => (
            <button key={sug.label} type="button" className="admin-nav-rescue-chip" onClick={sug.onClick}>
              {sug.label}
            </button>
          ))}
          {onClear ? (
            <button type="button" className="admin-nav-rescue-chip is-clear" onClick={onClear}>
              清空筛选
            </button>
          ) : null}
          {action}
        </div>
      ) : null}
    </UiEmptyState>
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
      <span className="tabular-nums">第 {page} / {pages} 页 · 共 {total} 条</span>
      <div>
        <Button variant="ghost" icon={<ChevronLeft size={14} />} aria-label="上一页" title="上一页" disabled={page <= 1} onClick={() => onPage(page - 1)} />
        <Button variant="ghost" icon={<ChevronRight size={14} />} aria-label="下一页" title="下一页" disabled={page >= pages} onClick={() => onPage(page + 1)} />
      </div>
    </div>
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
