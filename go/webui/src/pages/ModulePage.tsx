import { createDelayedLoading } from '@ai-design-system/effects';
import { UiButton, UiCopyButton, UiDialog, UiEmptyState, UiSkeleton, useToast } from '@ai-design-system/react';
import { CheckCircle2, CircleAlert, X } from 'lucide-react';
import { lazy, Suspense, type ReactNode, useEffect, useRef, useState } from 'react';
import type { ViewId } from '../components/AppShell';
import { Button, InfoDialog, pushUndoableToast } from '../components/ui';
import { changedSettings, projectSettings, replacesSettings, sameSettings, settingsPayload, settingPath, submittedSettingsMatch } from '../lib/settings-contracts';
import {
  apiRequest,
  collectionItems,
  loadModuleData,
  readSettingsRecord,
  type JsonMap,
  type ModuleData,
} from '../lib/api';
import { asRecord, enabled, itemId, MetricRail, number, RecordRow, text, type RenderContext } from './modules/shared';

const SettingsEditor = lazy(() => import('../components/SettingsEditor').then((m) => ({ default: m.SettingsEditor })));
const RolesModule = lazy(() => import('./modules/RolesModules').then((m) => ({ default: m.RolesModule })));
const AssetsModule = lazy(() => import('./modules/AssetsModule').then((m) => ({ default: m.AssetsModule })));
const MemoriesModule = lazy(() => import('./modules/MemoriesModule').then((m) => ({ default: m.MemoriesModule })));
const ModelsModule = lazy(() => import('./modules/ModelsModules').then((m) => ({ default: m.ModelsModule })));
const ToolsModule = lazy(() => import('./modules/ToolsModules').then((m) => ({ default: m.ToolsModule })));
const OperationsModule = lazy(() => import('./modules/SystemModules').then((m) => ({ default: m.OperationsModule })));
const RuntimeModule = lazy(() => import('./modules/RuntimeModule').then((m) => ({ default: m.RuntimeModule })));
const SecurityModule = lazy(() => import('./modules/SystemModules').then((m) => ({ default: m.SecurityModule })));
const SystemModule = lazy(() => import('./modules/SystemModules').then((m) => ({ default: m.SystemModule })));

const IRREVERSIBLE_DELETE_RE = /^\/api\/v1\/(personas|platforms|agent-instances|credentials|provider-connections|appearance-libraries)\/[^/]+$/;

function targetRecordIdFromPath(path: string): string {
  const clean = settingPath(path);
  const parts = clean.split('/').filter(Boolean);
  const last = parts[parts.length - 1] || '';
  try {
    return decodeURIComponent(last);
  } catch {
    return last;
  }
}

function patchModuleDataRecords(
  source: ModuleData,
  targetId: string,
  transform: (item: JsonMap) => JsonMap | null,
): { next: ModuleData; matched: boolean } {
  if (!targetId) return { next: source, matched: false };
  let matched = false;
  const next: ModuleData = { ...source };
  for (const [key, value] of Object.entries(source)) {
    if (Array.isArray(value)) {
      let localHit = false;
      const mapped: unknown[] = [];
      for (const entry of value) {
        if (entry && typeof entry === 'object' && !Array.isArray(entry) && itemId(entry as JsonMap) === targetId) {
          localHit = true;
          matched = true;
          const result = transform(entry as JsonMap);
          if (result !== null) mapped.push(result);
        } else {
          mapped.push(entry);
        }
      }
      if (localHit) next[key] = mapped;
    } else if (value && typeof value === 'object' && Array.isArray((value as JsonMap).items)) {
      const container = value as JsonMap;
      const items = container.items as unknown[];
      let localHit = false;
      const mapped: unknown[] = [];
      for (const entry of items) {
        if (entry && typeof entry === 'object' && !Array.isArray(entry) && itemId(entry as JsonMap) === targetId) {
          localHit = true;
          matched = true;
          const result = transform(entry as JsonMap);
          if (result !== null) mapped.push(result);
        } else {
          mapped.push(entry);
        }
      }
      if (localHit) next[key] = { ...container, items: mapped };
    }
  }
  return { next: matched ? next : source, matched };
}

function renderModule(view: Exclude<ViewId, 'overview'>, data: ModuleData, ctx: RenderContext) {
  let content: ReactNode;
  switch (view) {
    case 'roles': content = <RolesModule data={data} ctx={ctx} />; break;
    case 'assets': content = <AssetsModule data={data} ctx={ctx} />; break;
    case 'memories': content = <MemoriesModule data={data} ctx={ctx} />; break;
    case 'runtime': content = <RuntimeModule data={data} ctx={ctx} />; break;
    case 'operations': content = <OperationsModule data={data} ctx={ctx} />; break;
    case 'models': content = <ModelsModule data={data} ctx={ctx} />; break;
    case 'tools': content = <ToolsModule data={data} ctx={ctx} />; break;
    case 'security': content = <SecurityModule data={data} ctx={ctx} />; break;
    case 'system': content = <SystemModule data={data} ctx={ctx} />; break;
  }
  return <Suspense fallback={<ModuleLoading />}>{content}</Suspense>;
}

export function ModulePage({
  view,
  activeInstanceId,
  activeInstanceName,
  activePersonaId,
  refreshKey = 0,
  initialTab = '',
  onTabChange,
  onRootRefresh,
  onNavigate,
}: {
  view: Exclude<ViewId, 'overview'>;
  activeInstanceId?: string;
  activeInstanceName?: string;
  activePersonaId?: string;
  refreshKey?: number;
  initialTab?: string;
  onTabChange?: (tab: string) => void;
  onRootRefresh?: () => Promise<void> | void;
  onNavigate: (view: ViewId, section?: string) => void;
}) {
  const toast = useToast();
  const [data, setData] = useState<ModuleData | null>(null);
  const [loading, setLoading] = useState(true);
  const [showSkeleton, setShowSkeleton] = useState(false);
  const [error, setError] = useState('');
  const [reloadKey, setReloadKey] = useState(0);
  const loadSeqRef = useRef(0);
  const resolvedFetchRef = useRef<{ view: string; personaId: string; refreshKey: number; reloadKey: number } | null>(null);
  const delayedLoadingRef = useRef<ReturnType<typeof createDelayedLoading> | null>(null);
  const [personaId, setPersonaId] = useState(activePersonaId || '');
  const [tab, setTab] = useState(initialTab);
  const [editor, setEditor] = useState<{ title: string; description: string; value: string; path: string; method: 'PUT' | 'POST'; context?: JsonMap } | null>(null);
  const [editorError, setEditorError] = useState('');
  const [editorLoading, setEditorLoading] = useState(false);
  const editorSnapshot = useRef<{ original: JsonMap; source: JsonMap; existing: boolean }>({ original: {}, source: {}, existing: false });
  const editorRequest = useRef(0);
  const savingRequest = useRef(false);
  const [saving, setSaving] = useState(false);
  const [notice, setNotice] = useState('');
  const [noticeIsError, setNoticeIsError] = useState(false);
  const [pendingDelete, setPendingDelete] = useState<{ path: string; message: string } | null>(null);
  const [deleting, setDeleting] = useState(false);
  const [inspection, setInspection] = useState<{ title: string; description: string; value: unknown } | null>(null);

  const pushNotice = (message: string, isError = false) => {
    setNotice(message);
    setNoticeIsError(isError);
  };

  useEffect(() => {
    if (!notice || noticeIsError) return;
    const timer = window.setTimeout(() => setNotice(''), 4500);
    return () => window.clearTimeout(timer);
  }, [notice, noticeIsError]);

  useEffect(() => setPersonaId(activePersonaId || ''), [activePersonaId, view]);
  useEffect(() => setTab(initialTab), [initialTab]);
  useEffect(() => () => { editorRequest.current += 1; }, []);
  useEffect(() => {
    const ctrl = createDelayedLoading({
      delayMs: 160,
      minDurationMs: 280,
      onChange: (visible) => setShowSkeleton(visible),
    });
    delayedLoadingRef.current = ctrl;
    return () => {
      ctrl.destroy();
      delayedLoadingRef.current = null;
    };
  }, []);

  useEffect(() => {
    const targetPersonaId = personaId || activePersonaId || '';
    const last = resolvedFetchRef.current;
    if (
      last
      && last.view === view
      && last.personaId === targetPersonaId
      && last.refreshKey === refreshKey
      && last.reloadKey === reloadKey
    ) {
      return;
    }
    const ctrl = new AbortController();
    const seq = ++loadSeqRef.current;
    setLoading(true);
    delayedLoadingRef.current?.setLoading(true);
    setError('');
    loadModuleData(view, targetPersonaId, ctrl.signal)
      .then((next) => {
        if (ctrl.signal.aborted || seq !== loadSeqRef.current) return;
        const resolvedPersonaId = (view === 'roles' || view === 'memories')
          ? text(next.selectedPersonaId, targetPersonaId)
          : targetPersonaId;
        resolvedFetchRef.current = { view, personaId: resolvedPersonaId, refreshKey, reloadKey };
        setData(next);
        if ((view === 'roles' || view === 'memories') && resolvedPersonaId !== personaId) {
          setPersonaId(resolvedPersonaId);
        }
      })
      .catch((cause) => {
        if (ctrl.signal.aborted || seq !== loadSeqRef.current || (cause instanceof Error && cause.name === 'AbortError')) return;
        setError(cause instanceof Error ? cause.message : '加载模块失败');
      })
      .finally(() => {
        if (ctrl.signal.aborted || seq !== loadSeqRef.current) return;
        setLoading(false);
        delayedLoadingRef.current?.setLoading(false);
      });
    return () => {
      ctrl.abort();
    };
  }, [activePersonaId, personaId, refreshKey, reloadKey, view]);

  const reload = () => setReloadKey((value) => value + 1);
  const openEditor = async (title: string, value: unknown, path: string, method: 'PUT' | 'POST' = 'PUT', description = '') => {
    if (savingRequest.current) return;
    if (settingPath(path) === '/api/v1/integrations/channel_platforms') {
      onNavigate('runtime', 'channels');
      setTab('channels');
      pushNotice('请在「机器人与渠道 -> 渠道连接」中逐个编辑，新增、停用和删除都会直接保存到对应连接。');
      return;
    }
    const request = ++editorRequest.current;
    setEditorError('');
    setEditorLoading(true);
    try {
      let source = asRecord(value);
      const existing = method === 'PUT' && (Boolean(source.createdAt || source.updatedAt || source.state) || /\/runtime\/(config|media-quotas)$|\/integrations\/|\/routing\/|\/personas\/runtime-profiles\//.test(settingPath(path)));
      if (method === 'POST' && settingPath(path) === '/api/v1/persona-bindings') {
        path = `${path}/${encodeURIComponent(String(source.id || crypto.randomUUID()))}`;
        method = 'PUT';
      }
      if (method === 'PUT' && (settingPath(path).startsWith('/api/v1/knowledge/documents/') || settingPath(path) === '/api/v1/routing/control')) source = await readSettingsRecord(path, source);
      if (request !== editorRequest.current) return;
      const original = projectSettings(path, method, source);
      editorSnapshot.current = { original, source, existing };
      setEditor({ title, description, path, method, value: JSON.stringify(original, null, 2), context: { type: source.type, previous: source.previous } });
    } catch (cause) {
      if (request === editorRequest.current) pushNotice(cause instanceof Error ? cause.message : '无法读取完整设置，请重试。', true);
    } finally {
      if (request === editorRequest.current) setEditorLoading(false);
    }
  };
  const saveEditor = async (value: string, undo = false) => {
    if (!editor || savingRequest.current) return;
    let draft: JsonMap;
    try {
      draft = settingsPayload(editor.path, editor.method, JSON.parse(value));
    } catch (cause) {
      setEditorError(cause instanceof SyntaxError ? '配置格式不完整，请检查后再保存。' : cause instanceof Error ? cause.message : '配置无效，未提交。');
      return;
    }
    savingRequest.current = true;
    setSaving(true);
    setEditorError('');
    try {
      const { original, source, existing } = editorSnapshot.current;
      const full = replacesSettings(editor.path);
      if (existing && full) {
        const latest = projectSettings(editor.path, editor.method, await readSettingsRecord(editor.path, source));
        if (!sameSettings(original, latest)) throw new Error('这项设置已在别处修改。你的草稿仍保留，请复制需要的内容后重新打开设置，避免覆盖最新配置。');
      }
      let payload = existing && !full ? changedSettings(original, draft) : { ...original, ...draft };
      if (settingPath(editor.path) === '/api/v1/runtime/media-quotas') payload = { ...payload, imageDailyLimit: draft.imageDailyLimit, videoDailyLimit: draft.videoDailyLimit };
      if (settingPath(editor.path).startsWith('/api/v1/relationships/')) payload = { ...payload, locked: draft.locked, ...(draft.locked ? { intimacy: draft.intimacy } : {}) };
      if (!Object.keys(payload).length) { setEditor(null); pushNotice('没有需要保存的修改。'); return; }
      if (settingPath(editor.path) === '/api/v1/routing/control') {
        if (!source.revision) throw new Error('当前内核不支持版本核对，请先更新内核。');
        payload = undo ? { undo: true, revision: source.revision } : { ...payload, revision: source.revision };
      }
      const result = await apiRequest<JsonMap>(editor.path, { method: editor.method, body: JSON.stringify(payload) });
      setEditor(null);
      try {
        const readPath = editor.method === 'POST' && (result?.id || payload.id)
          ? `${settingPath(editor.path)}/${encodeURIComponent(String(result?.id || payload.id))}${editor.path.includes('?') ? `?${editor.path.split('?')[1]}` : ''}` : editor.path;
        const readback = projectSettings(editor.path, editor.method, await readSettingsRecord(readPath, { ...source, ...payload }));
        const changed = existing ? changedSettings(original, draft) : payload;
        const differs = Object.entries(changed).some(([key, submitted]) => {
          const actual = readback[key];
          if (key === 'intimacy' && draft.locked === false) return false;
          return !submittedSettingsMatch(submitted, actual, original[key]);
        });
        pushNotice(differs ? '设置已提交，但回读内容与输入不同。请重新打开核对服务端保存的值，不要重复提交。' : '已保存，并重新读取确认。', differs);
      } catch {
        pushNotice('设置已提交，但暂时无法重新读取确认。请刷新查看，不要重复提交。', true);
      }
      reload();
      void onRootRefresh?.();
    } catch (cause) {
      setEditorError(cause instanceof Error ? cause.message : '保存失败，输入已保留，请重试。');
    } finally {
      savingRequest.current = false;
      setSaving(false);
    }
  };
  const remove = async (path: string, message: string) => {
    const cleanPath = settingPath(path);
    if (IRREVERSIBLE_DELETE_RE.test(cleanPath)) {
      setPendingDelete({ path, message });
      return;
    }
    const snapshot = data;
    const targetId = targetRecordIdFromPath(path);
    const patched = snapshot ? patchModuleDataRecords(snapshot, targetId, () => null) : { next: snapshot, matched: false };
    if (patched.matched && patched.next) {
      setData(patched.next);
    }
    pushUndoableToast(toast, {
      title: '已移除记录',
      description: '5 秒内可按 ⌘Z 撤销',
      duration: 5500,
      onUndo: () => {
        if (snapshot) setData(snapshot);
        toast.notify({ title: '已撤销移除', tone: 'info', duration: 2200 });
      },
      onCommit: async () => {
        await apiRequest(path, { method: 'DELETE' });
        if (!patched.matched) reload();
        void onRootRefresh?.();
      },
      onCommitError: (cause) => {
        if (snapshot) setData(snapshot);
        const errMsg = cause instanceof Error ? cause.message : '删除失败';
        toast.notify({
          title: '删除失败，已恢复记录',
          description: errMsg,
          tone: 'danger',
          duration: 6000,
          action: {
            label: '重试',
            onClick: () => { void remove(path, message); },
          },
        });
      },
    });
  };

  const confirmRemove = async () => {
    if (!pendingDelete || deleting) return;
    setDeleting(true);
    try {
      await apiRequest(pendingDelete.path, { method: 'DELETE' });
      setPendingDelete(null);
      toast.notify({ title: '已永久删除', tone: 'success', duration: 2600 });
      reload();
      void onRootRefresh?.();
    } catch (cause) {
      setPendingDelete(null);
      pushNotice(cause instanceof Error ? cause.message : '删除失败', true);
    } finally {
      setDeleting(false);
    }
  };
  const toggle = async (path: string, value: boolean) => {
    const snapshot = data;
    const targetId = targetRecordIdFromPath(path);
    const nextEnabled = !value;
    if (snapshot) {
      const { next, matched } = patchModuleDataRecords(snapshot, targetId, (item) => ({ ...item, enabled: nextEnabled }));
      if (matched) setData(next);
    }
    try {
      const current = settingPath(path).startsWith('/api/v1/persona-bindings/') ? projectSettings(path, 'PUT', await readSettingsRecord(path)) : {};
      await apiRequest(path, { method: 'PUT', body: JSON.stringify({ ...current, enabled: nextEnabled }) });
      toast.notify({ title: nextEnabled ? '已启用' : '已停用', tone: 'success', duration: 2000 });
      void onRootRefresh?.();
    } catch (cause) {
      if (snapshot) setData(snapshot);
      const errMsg = cause instanceof Error ? cause.message : '状态更新失败';
      toast.notify({
        title: '状态更新失败，已回滚',
        description: errMsg,
        tone: 'danger',
        duration: 5000,
        action: {
          label: '重试',
          onClick: () => { void toggle(path, value); },
        },
      });
    }
  };
  const content = (loading && !data)
    ? (showSkeleton ? <ModuleLoading /> : <div className="module-loading-skeleton" aria-busy="true" />)
    : error && !data
      ? <ModuleError message={error} onRetry={reload} />
      : renderModule(view, data || {}, {
    activeInstanceId: activeInstanceId || '',
    activeInstanceName: activeInstanceName || '',
    activePersonaId: personaId,
    setPersonaId,
    tab,
    setTab: (next) => { setTab(next); onTabChange?.(next); },
    onNavigate,
    openEditor,
    remove,
    toggle,
    inspect: (title, description, value) => setInspection({ title, description, value }),
    notify: pushNotice,
    reload,
    refreshRoot: onRootRefresh,
  });

  return (
    <div className="view-stage module-stage" aria-busy={loading && Boolean(data) ? 'true' : undefined}>
      {notice ? (
        <div className={`module-notice${noticeIsError ? ' is-error' : ''}`} role={noticeIsError ? 'alert' : 'status'}>
          {noticeIsError ? <CircleAlert size={15} /> : <CheckCircle2 size={15} />}
          {notice}
          <button type="button" onClick={() => setNotice('')} aria-label="关闭提示"><X size={14} /></button>
        </div>
      ) : null}
      {editorLoading ? <p role="status" className="module-notice">读取设置…</p> : null}
      {content}
      {editor ? (
        <Suspense fallback={null}>
          <SettingsEditor editor={editor} onClose={() => { if (!savingRequest.current) setEditor(null); }} onSave={saveEditor} saving={saving} error={editorError} />
        </Suspense>
      ) : null}
      <UiDialog
        open={Boolean(pendingDelete)}
        onOpenChange={(open) => {
          if (!open && !deleting) setPendingDelete(null);
        }}
        title="永久删除确认"
        description={pendingDelete?.message || '删除后无法恢复，请确认继续。'}
        footer={
          <div className="module-confirm-footer">
            <UiButton size="sm" variant="ghost" disabled={deleting} onClick={() => setPendingDelete(null)}>
              取消
            </UiButton>
            <UiButton size="sm" variant="danger" disabled={deleting} onClick={() => void confirmRemove()}>
              {deleting ? '删除中…' : '确认删除'}
            </UiButton>
          </div>
        }
      />
      <InfoDialog open={Boolean(inspection)} onOpenChange={(open) => !open && setInspection(null)} title={inspection?.title || ''} description={inspection?.description}>
        <div className="inspection-panel">
          {collectionItems<JsonMap>(asRecord(inspection?.value).tools).length ? <MetricRail items={[{ label: '发现工具', value: number(collectionItems(asRecord(inspection?.value).tools).length), accent: 'cyan' }, { label: '协议版本', value: text(asRecord(inspection?.value).protocolVersion, '-'), accent: 'green' }]} /> : null}
          {collectionItems<JsonMap>(asRecord(inspection?.value).tools).map((tool) => (
            <RecordRow key={itemId(tool)} item={tool} title={text(tool.name)} icon="wrench" detail={text(tool.description, '无说明')} meta={[enabled(tool.allowed) ? '已授权' : '未授权']} />
          ))}
          {!collectionItems(asRecord(inspection?.value).tools).length ? (
            <details className="ws-collapsible">
              <summary className="ws-collapsible-summary">
                <div className="ws-collapsible-title">
                  <strong>查看原始 JSON 载荷</strong>
                  <span className="ws-collapsible-meta">诊断数据</span>
                </div>
              </summary>
              <div className="ws-collapsible-body">
                <div className="inspection-json-bar">
                  <UiCopyButton text={JSON.stringify(inspection?.value ?? {}, null, 2)} label="复制 JSON" />
                </div>
                <pre className="inspection-json">{JSON.stringify(inspection?.value ?? {}, null, 2)}</pre>
              </div>
            </details>
          ) : null}
        </div>
      </InfoDialog>
    </div>
  );
}

function ModuleLoading() {
  return (
    <div className="module-loading-skeleton" role="status" aria-label="正在加载模块">
      <div className="module-skeleton-rail">
        <UiSkeleton lines={1} />
        <UiSkeleton lines={1} />
        <UiSkeleton lines={1} />
        <UiSkeleton lines={1} />
      </div>
      <div className="module-skeleton-card">
        <UiSkeleton lines={3} />
      </div>
      <div className="module-skeleton-card">
        <UiSkeleton lines={3} />
      </div>
    </div>
  );
}

function ModuleError({ message, onRetry }: { message: string; onRetry: () => void }) {
  return (
    <UiEmptyState illustration="offline" title="模块数据读取失败" description={message}>
      <Button variant="secondary" onClick={onRetry}>重试</Button>
    </UiEmptyState>
  );
}
