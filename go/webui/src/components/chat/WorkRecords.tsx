import { createDelayedLoading, findZeroResultSuggestions } from '@ai-design-system/effects';
import { UiButton, UiEmptyState, UiSkeleton, useToast } from '@ai-design-system/react';
import { AssistantQuestions } from './AssistantQuestions';
import { useEffect, useMemo, useRef, useState } from 'react';
import { ArrowUpRight, Check, ChevronRight, Plus, RefreshCw } from 'lucide-react';
import { ApiError, apiRequest } from '../../lib/api';
import { pushUndoableToast } from '../ui';
import {
  workAPI,
  workHolders as holders,
  WorkPlan,
  type Work,
  type WorkHolder as Holder,
  type WorkProps,
  type WorkSubtask,
} from './workShared';

type WorkDraftStash = {
  result: string;
  next: string;
  rule: string;
  paths: string;
};

export { workAPI, WorkPlan, type Work, type WorkProps, type WorkSubtask };
const states: Record<string,string> = {proposed:'待批准',unknown:'待核实',verified:'写入已核实',occupied:'目标已存在，未覆盖',failed:'写入失败',expired:'批准已过期',rejected:'已拒绝',unverified:'已结束核对，结果未知'};
const primary = 'nisoo-goal-btn-primary';
const ghost = 'nisoo-goal-btn-ghost';
const label = (v: Work) => v.dsh?.at(-1)?.state==='pending' ? 'DSH 等待回执' : v.codex?.at(-1)?.state==='pending' ? 'Codex 等待回执' : v.plan?.state==='unknown' ? '待核实写入' : v.plan?.state==='proposed' ? '待批准' : v.offer ? '待确认交接' : v.status === 'succeeded' ? '已完成' : '待续办';
function saveFile(name:string,text:string,json:boolean) {
  const a = document.createElement('a');
  a.href = URL.createObjectURL(new Blob([text], { type: json ? 'application/json' : 'text/markdown;charset=utf-8' }));
  a.download = name;
  a.click();
  window.setTimeout(() => URL.revokeObjectURL(a.href), 1500);
}
function download(v: Work, json: boolean) {
  const offer = v.offer;
  if (!offer || Date.parse(offer.expires) <= Date.now()) return;
  const packet = { format: 'nisoo-handoff-v1', id: v.id, revision: v.revision, goal: v.goal,
    target: offer.target, expires: offer.expires, next: v.next, result: offer.includeResult ? v.result : undefined,
    scope: '仅供人工交接，不授予工具、付费或外发权限。' };
  const text = json ? JSON.stringify(packet, null, 2) : [
    '# Nisoo 交接单', `${v.id} · v${v.revision} → ${holders[offer.target]}`, `有效期至 ${offer.expires}`, packet.scope,
    '## 目标', v.goal, '## 下一步', v.next, ...(packet.result ? ['## 已选成果', packet.result] : []),
  ].join('\n\n');
  saveFile(`Nisoo-${v.id}-v${v.revision}.${json ? 'json' : 'md'}`,text,json);
}

export function WorkRecords({ workSeed, onConsumeSeed, onReference,openWorkId,onTrack }: WorkProps) {
  const toast = useToast();
  const [items, setItems] = useState<Work[]>([]);
  const [loading, setLoading] = useState(true);
  const [showSkeleton, setShowSkeleton] = useState(false);
  const [draft, setDraft] = useState(() => workSeed ? { ...workSeed, id: crypto.randomUUID() } : null);
  const [project, setProject] = useState('个人');
  const [selected, setSelected] = useState(openWorkId || '');
  const [filter, setFilter] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [refresh, setRefresh] = useState(0);
  const stashedDraftsRef = useRef<Map<string, WorkDraftStash>>(new Map());
  const active = items.find(v => v.id === selected);

  useEffect(() => {
    const delayed = createDelayedLoading({ delayMs: 160, minDurationMs: 280, onChange: setShowSkeleton });
    delayed.setLoading(loading && items.length === 0);
    return () => delayed.destroy();
  }, [loading, items.length]);

  useEffect(() => {
    const abort = new AbortController();
    setLoading(true);
    void apiRequest<Work[]>(workAPI, { signal: abort.signal }).then(data => {
      if (!abort.signal.aborted) setItems(data);
    }).catch(() => { if (!abort.signal.aborted) setError('暂时无法读取事务，请刷新重试。'); })
      .finally(() => { if (!abort.signal.aborted) setLoading(false); });
    return () => abort.abort();
  }, [refresh]);
  function updated(v: Work) {
    setItems(old => [v, ...old.filter(item => item.id !== v.id)]);
    setSelected(v.id);
  }
  function clearDraft() { setDraft(null); onConsumeSeed(); }
  async function create() {
    if (!draft || busy) return;
    setBusy(true); setError('');
    try {
      const v = await apiRequest<Work>(workAPI, { method: 'POST', body: JSON.stringify({ action: 'create', id: draft.id, project, goal: draft.text, source: draft.source }) });
      updated(v); clearDraft(); setFilter('');
    } catch (e) { setError(e instanceof Error ? e.message : '创建失败'); }
    finally { setBusy(false); }
  }
  const filterNeedle = filter.trim().toLowerCase();
  const visible = useMemo(
    () =>
      filterNeedle
        ? items.filter(v => [v.project, v.goal, v.result, v.ruleConfirmed && v.rule, v.id].some(x => x && x.toLowerCase().includes(filterNeedle)))
        : items,
    [filterNeedle, items],
  );
  const zeroSuggestions = useMemo(() => {
    if (!filterNeedle || visible.length > 0) return [];
    return findZeroResultSuggestions(filterNeedle, items, {
      limit: 3,
      getText: (v) => [v.goal, v.project, v.result || ''],
    });
  }, [filterNeedle, items, visible.length]);

  const handleBackFromDetail = (workItem: Work, dirtyDraft?: WorkDraftStash) => {
    if (dirtyDraft) {
      stashedDraftsRef.current.set(workItem.id, dirtyDraft);
      pushUndoableToast(toast, {
        title: '已暂存未保存草稿',
        description: workItem.goal.slice(0, 36),
        tone: 'info',
        duration: 6000,
        undoLabel: '恢复编辑',
        onUndo: () => {
          setSelected(workItem.id);
        },
      });
    } else {
      stashedDraftsRef.current.delete(workItem.id);
    }
    setSelected('');
    setRefresh(x => x + 1);
  };

  return <section className="work-records" aria-label="我的事务" aria-busy={loading && items.length > 0}>
    <div className="work-row"><strong>我的事务</strong>
      {!active && !draft && <><button type="button" className={ghost} aria-label="刷新事务" onClick={() => {setError(''); setRefresh(x => x + 1);}}><RefreshCw size={14}/></button>
        <button type="button" className={primary} onClick={() => setDraft({ text: '', source: '', id: crypto.randomUUID() })}><Plus size={14}/>新建事务</button></>}
    </div>
    {error && <div className="work-row" role="alert"><p style={{ margin: 0 }}>{error}</p><button type="button" className={ghost} onClick={() => { setError(''); setRefresh(x => x + 1); }}>重试</button></div>}
    {draft ? <form onSubmit={e => {e.preventDefault(); void create();}}>
      <label>项目<input required maxLength={80} value={project} onChange={e => setProject(e.target.value)}/></label>
      <label>目标<textarea required maxLength={8000} rows={3} placeholder="想完成什么？" value={draft.text} onChange={e => setDraft({...draft, text: e.target.value})}/></label>
      <div className="work-row"><small>只保存选中的内容，不会自动执行。</small><button type="button" className={ghost} disabled={busy} onClick={clearDraft}>取消</button><button className={primary} disabled={busy || !draft.text.trim() || !project.trim()}>创建事务</button></div>
    </form> : active ? <WorkDetail
      key={active.id}
      item={active}
      initialDraft={stashedDraftsRef.current.get(active.id)}
      onClearStash={(id) => stashedDraftsRef.current.delete(id)}
      onTrack={onTrack}
      updated={updated}
      onReference={onReference}
      back={(dirtyDraft) => handleBackFromDetail(active, dirtyDraft)}
    />
      : <>{items.length>0 && <input aria-label="查找事务" placeholder="查找项目、成果或已采纳的经验" value={filter} onChange={e=>setFilter(e.target.value)} onKeyDown={e => { if (!e.nativeEvent.isComposing && e.key === 'Escape' && filter) { e.preventDefault(); setFilter(''); } }}/>}
        {showSkeleton ? (
          <div style={{ display: 'grid', gap: 8 }}>
            <UiSkeleton lines={2} />
            <UiSkeleton lines={2} />
          </div>
        ) : visible.length===0 ? (
          filter ? (
            <UiEmptyState
              illustration="search"
              title="未匹配到事务"
              description="可清空筛选或查看相近条目"
            >
              {zeroSuggestions.length > 0 ? (
                <div className="work-row" style={{ flexWrap: 'wrap', justifyContent: 'center' }}>
                  {zeroSuggestions.map(s => (
                    <UiButton key={s.id} size="sm" variant="outline" onClick={() => setSelected(s.id)}>
                      {s.goal.slice(0, 18)}
                    </UiButton>
                  ))}
                </div>
              ) : null}
              <UiButton size="sm" variant="secondary" onClick={() => setFilter('')}>清空筛选</UiButton>
            </UiEmptyState>
          ) : (
            <div className="work-records-compact-empty">
              <span>暂无事务 · 从对话转入或点右上角「新建事务」</span>
            </div>
          )
        ) : null}
        {visible.map(v => <button type="button" className="work-item" key={v.id} onClick={()=>setSelected(v.id)}>
          <span><strong>{v.goal}</strong><small>{v.project} · {label(v)} · v{v.revision}{stashedDraftsRef.current.has(v.id) ? ' · 有草稿' : ''}</small></span><ChevronRight size={16}/>
        </button>)}</>}
  </section>;
}

function WorkDetail({item: v, initialDraft, onClearStash, updated, back, onReference,onTrack}: {onTrack?:WorkProps['onTrack'];item: Work; initialDraft?: WorkDraftStash; onClearStash: (id: string) => void; updated: (v:Work)=>void; back:(dirtyDraft?: WorkDraftStash)=>void; onReference: WorkProps['onReference']}) {
  const [result,setResult] = useState(initialDraft?.result ?? (v.result || ''));
  const [next,setNext] = useState(initialDraft?.next ?? (v.next || ''));
  const [rule,setRule] = useState(initialDraft?.rule ?? (v.rule || ''));
  const [target,setTarget] = useState<Holder>(v.holder==='codex' ? 'dsh':'codex');
  const [includeResult,setInclude] = useState(false);
  const [paths,setPaths] = useState(initialDraft?.paths ?? (v.files?.map(x=>x.path).join('\n') || ''));
  const [conflict,setConflict] = useState<Work>();
  const [busy,setBusy] = useState(false);
  const [notice,setNotice] = useState('');
  const stopButton=useRef<HTMLButtonElement>(null);
  const [asking,setAsking] = useState(false);
  const [stopping,setStopping] = useState(false);
  const [subTitle,setSubTitle] = useState('');
  const [subTarget,setSubTarget] = useState('');
  const [swarmScopes,setSwarmScopes] = useState('');
  const [swarmBudget,setSwarmBudget] = useState(String(v.taskBudgetLimitUsd || ''));
  const [swarmSingleCapable,setSwarmSingleCapable] = useState(false);
  const [swarmReview,setSwarmReview] = useState(false);
  useEffect(()=>{
    if (asking) stopButton.current?.scrollIntoView({block:'nearest'});
  },[asking]);
  const done = v.status==='succeeded';
  const dirty = result!==(v.result||'') || next!==(v.next||'') || rule!==(v.rule||'');
  const expired = v.offer && Date.parse(v.offer.expires)<=Date.now();
  const fields = {result,next,rule};
  function load(item:Work) {
    onClearStash(item.id);
    updated(item);setConflict(undefined);setNotice('');setInclude(false);
    setTarget(item.holder==='codex'?'dsh':'codex');
    setResult(item.result||'');setNext(item.next||'');setRule(item.rule||'');setPaths(item.files?.map(x=>x.path).join('\n')||'');
  }
  async function stopAssistant() {
    if (!asking || stopping) return;
    setStopping(true);
    try {
      await apiRequest(workAPI,{method:'POST',body:JSON.stringify({id:v.id,revision:v.revision,action:'assistant_stop'})});
    } catch {
      setStopping(false);
      setNotice('尚未确认停止，请核对回执或重试。');
    }
  }
  async function act(action:string, extra:object={}) {
    if (busy) return;
    setBusy(true);setAsking(action==='codex_request' || action==='dsh_request');setNotice('');
    try {
      const current = await apiRequest<Work>(workAPI,{method:'POST',body:JSON.stringify({id:v.id,revision:v.revision,action,...extra})});
      load(current);
    } catch (err) {
      setNotice(err instanceof Error ? err.message : '未能确认结果，请刷新核实。');
      if (err instanceof ApiError && err.status===409) {
        const fresh=await apiRequest<Work[]>(`${workAPI}?id=${encodeURIComponent(v.id)}`).catch(()=>[]);
        if (fresh[0]) setConflict(fresh[0]);
      }
    } finally {setBusy(false);setAsking(false);setStopping(false);}
  }
  async function exportRecord(handoff?:boolean) {
    const [fresh]=await apiRequest<Work[]>(`${workAPI}?id=${encodeURIComponent(v.id)}`).catch(()=>[]);
    if(!fresh || fresh.revision!==v.revision){setNotice('进度已变化或连接不可用，请刷新。');setConflict(fresh);return;}
    if (handoff!==undefined) {
      if (!fresh.offer || Date.parse(fresh.offer.expires)<=Date.now()){setNotice('交接单已过期');return;}
      download(fresh,handoff);return;
    }
    const text = [`# ${fresh.project} · 私人事务`,`${fresh.id} · v${fresh.revision} · ${label(fresh)} · ${holders[fresh.holder]}`,
      '## 目标',fresh.goal,'## 成果',fresh.result || '未登记','## 下一步',fresh.next || '未登记',
      ...(fresh.ruleConfirmed ? ['## 已确认经验',fresh.rule] : []),
      ...(fresh.files?.length ? ['## 资料索引（不含原文件）', ...fresh.files.map(f=>`${f.path} · SHA-256 ${f.sha256} · ${f.checked}`)] : [])].join('\n\n');
    saveFile(`Nisoo-private-${fresh.id}-v${fresh.revision}.md`,text,false);
  }
  const selectedPaths=paths.split('\n').map(x=>x.trim()).filter(Boolean);
  return <>
    {asking && <div className="work-row" role="status">
      <small>{stopping ? '正在停止本机请求，等待回执…' : '助手正在处理，最多等待 90 秒。'}</small>
      <button ref={stopButton} className={ghost} disabled={stopping} onClick={()=>void stopAssistant()}>停止本轮</button>
    </div>}
    <fieldset disabled={busy}>
    <div className="work-row"><small>{v.project} · v{v.revision} · {label(v)} · {holders[v.holder]}</small><button className={ghost} onClick={()=>{back(dirty ? { result, next, rule, paths } : undefined);}}>返回事务</button></div>
    <div className="work-row"><strong>{v.goal}</strong>{onTrack && <button className={ghost} disabled={dirty || !!conflict} onClick={()=>onTrack(v.id)}>在对话中跟进</button>}<button className={ghost} disabled={dirty || !!conflict} onClick={()=>void exportRecord()}>导出私人档案</button><a className={ghost} href={`/api/v1/jobs/workspace/archive?id=${encodeURIComponent(v.id)}`} download>标准归档 (.zip)</a></div>
    {notice && <p role="status">{notice}</p>}
    {conflict && <div className="work-inset"><strong>另一端已保存 v{conflict.revision} · {label(conflict)}</strong>
      <p>成果　{conflict.result || '无'}<br/>下一步　{conflict.next || '无'}<br/>经验　{conflict.rule || '无'}</p>
      <div className="work-row"><button className={ghost} onClick={()=>load(conflict)}>采用另一端</button>
        {dirty && !conflict.offer && conflict.status!=='succeeded' && <button className={ghost} onClick={()=>{updated(conflict);setConflict(undefined);setNotice('保留了本地草稿。请对照修改后再保存。'); if (result===(v.result||'')) setResult(conflict.result||''); if (next===(v.next||'')) setNext(conflict.next||''); if (conflict.rule!==v.rule) setRule(conflict.rule||'');}}>保留草稿并合并</button>}
      </div></div>}
    {v.receipts?.length ? <details><summary>写入记录 · {v.receipts.length}</summary>{v.receipts.map(p=><p key={p.revision}>{states[p.state]} · v{p.revision}<br/>{p.path}<br/>SHA-256 · {p.sha256}</p>)}</details> : null}
    <AssistantQuestions key={v.id} work={v} enabled={!dirty && !done && !conflict && !v.offer && v.holder==='manual' && !['proposed','unknown'].includes(v.plan?.state||'')}
      act={act} reuse={text=>setResult(current=>[current,text].filter(Boolean).join('\n\n'))}/>
    <WorkPlan item={v} blocked={!!conflict} act={act} />
    {v.codex?.at(-1)?.state==='pending' || v.dsh?.at(-1)?.state==='pending' || v.plan?.state==='proposed' || v.plan?.state==='unknown' ? null : v.offer ? <div className="work-inset">
      <strong>人工交接给 {holders[v.offer.target]}</strong>
      <p>下一步　{v.next}</p>{v.offer.includeResult && <p>成果　{v.result}</p>}
      <small>截至 {new Date(v.offer.expires).toLocaleString()}。文件下载后仍需人工核实接收。</small>
      <div className="work-row">
        {!expired && <><button className={ghost} onClick={()=>void exportRecord(false)}>导出 Markdown</button><button className={ghost} onClick={()=>void exportRecord(true)}>导出 JSON</button>
        <button className={primary} onClick={()=>void act('accept',{target:v.offer?.target})}>已核实对方接手</button></>}
        <button className={ghost} onClick={()=>void act('decline')}>确认对方未执行，收回</button>
      </div></div> : <>
      <label>成果<textarea rows={3} readOnly={done} value={result} placeholder="结论、已完成事项或检查结果" onChange={e=>setResult(e.target.value)}/></label>
      <label>下一步<input readOnly={done} value={next} placeholder="还有什么需要跟进？" onChange={e=>setNext(e.target.value)}/></label>
      <label>{v.ruleConfirmed && rule===v.rule?'已采纳的经验':'经验候选'}<input readOnly={done} value={rule} placeholder="可选，确认后才可供其他对话引用" onChange={e=>setRule(e.target.value)}/></label>
      <div className="work-row">
        {!done && <button className={primary} disabled={!dirty || !!conflict} onClick={()=>void act('save',fields)}>保存进度</button>}
        {!dirty && !done && v.result && v.holder==='manual' && <button className={ghost} onClick={()=>void act('plan')}>预览写入我的空间</button>}
        {!dirty && v.rule && !v.ruleConfirmed && <button className={ghost} onClick={()=>void act('rule')}>采纳经验</button>}
        {!dirty && v.rule && <button className={ghost} onClick={()=>void act('withdraw')}>{v.ruleConfirmed?'撤回经验':'忽略候选'}</button>}
        {onTrack && !dirty && v.result && <button className={ghost} onClick={async()=>{
          const [fresh]=await apiRequest<Work[]>(`${workAPI}?id=${encodeURIComponent(v.id)}`).catch(()=>[]);
          if (!fresh || fresh.revision!==v.revision) {setNotice('进度已变化或连接不可用，请刷新。');setConflict(fresh);return;}
          onReference([`[${fresh.project} · ${fresh.id} · v${fresh.revision}]`,fresh.result,fresh.ruleConfirmed ? fresh.rule : ''].filter(Boolean).join('\n'),fresh.id);
        }}><ArrowUpRight size={14}/>引用到对话</button>}
        <button className={ghost} disabled={dirty || (!done && !v.result && !v.files?.length)} onClick={()=>void act(done?'reopen':'finish')}><Check size={14}/>{done?'继续办理':'确认完成'}</button>
      </div>
      <details><summary>核对本地资料 {v.files?.length ? `· ${v.files.length} 份` : ''}</summary>
        {v.files?.map(f=><p key={f.path}>{f.path}<br/><small>SHA-256 · {f.sha256}</small></p>)}
        {!done && <><textarea rows={2} aria-label="资料相对路径" placeholder="个人空间中的相对路径，每行一份，最多两份" value={paths} onChange={e=>setPaths(e.target.value)}/>
        <button className={ghost} disabled={dirty || !selectedPaths.length || selectedPaths.length>2} onClick={()=>void act('verify',{paths:selectedPaths})}>只读核对并更新引用</button></>}
      </details>
      {!done && <details><summary>按需协作 Swarm P1（最多 2 并发 · 共享预算）{v.subtasks?.length ? ` · ${v.subtasks.length}` : ''}</summary><div className="work-inset">
        <div className="work-row">
          <small>
            模式：{v.swarmMode === 'single' ? '单人直办' : v.swarmMode === 'parallel_verify' ? '有限双路并行核查' : v.swarmMode === 'independent_review' ? '主核查 + 独立复核' : '待评估'}
            {v.taskBudgetLimitUsd ? ` · 预算 已用 $${(v.taskBudgetSpentUsd || 0).toFixed(2)} / 预留 $${(v.taskBudgetReservedUsd || 0).toFixed(2)} / 上限 $${v.taskBudgetLimitUsd.toFixed(2)}` : ''}
          </small>
        </div>
        {v.swarmReason ? <small>{v.swarmReason}</small> : null}
        <div className="work-row">
          <input aria-label="授权资料范围" placeholder="独立授权范围（逗号分隔，如 纪要,进度）" value={swarmScopes} onChange={e=>setSwarmScopes(e.target.value)}/>
          <input aria-label="任务预算上限" type="number" step="0.1" min="0" placeholder="预算上限 USD" value={swarmBudget} onChange={e=>setSwarmBudget(e.target.value)}/>
        </div>
        <div className="work-row">
          <label><input type="checkbox" checked={swarmSingleCapable} onChange={e=>setSwarmSingleCapable(e.target.checked)}/>单模型可独立覆盖（免多余协作）</label>
          <label><input type="checkbox" checked={swarmReview} onChange={e=>setSwarmReview(e.target.checked)}/>需要独立复核</label>
          <button type="button" className={ghost} disabled={dirty} onClick={()=>void act('swarm_evaluate',{swarm:{
            authorizedScopes: swarmScopes.split(/[,，\n]+/).map(x=>x.trim()).filter(Boolean),
            capableSingleExecutor: swarmSingleCapable,
            requireIndependentReview: swarmReview,
            budgetLimitUsd: Number(swarmBudget) || 0,
          }})}>智能评估执行方式</button>
        </div>
        {v.subtasks?.map(st=><div key={st.id} className="work-row">
          <span>
            <strong>{st.title}</strong>
            <small> · {st.status}{st.targetPath ? ` · ${st.targetPath}` : ''}{st.missingSource ? ` · 缺项: ${st.missingSource}` : ''}</small>
          </span>
          <div className="work-row">
            {st.status==='pending' && <button type="button" className={ghost} onClick={()=>void act('subtask_start',{swarm:{subtaskId:st.id,estimatedUsd:0.25}})}>预留并启动</button>}
            {st.status==='running' && <button type="button" className={ghost} onClick={()=>void act('subtask_settle',{swarm:{subtaskId:st.id,actualUsd:0.2,result:'已完成核查'}})}>核销并完成</button>}
            {st.authorizedScopes?.length && st.status!=='done' ? <button type="button" className={ghost} onClick={()=>void act('swarm_revoke_scope',{swarm:{revokedScope:st.authorizedScopes![0]}})}>撤权暂停</button> : null}
          </div>
        </div>)}
        {v.subtasks?.some(st=>st.status==='done') && v.subtasks?.some(st=>st.status==='paused_permission' || st.status==='paused_budget') ? (
          <div className="work-row">
            <button type="button" className={primary} onClick={()=>void act('accept_partial_draft')}>接受带缺项标记的草稿</button>
          </div>
        ) : null}
        <div className="work-row">
          <input aria-label="子任务标题" placeholder="手动拆分一个具体子任务…" value={subTitle} onChange={e=>setSubTitle(e.target.value)}/>
          <input aria-label="目标文件路径" placeholder="可选：目标文件（同文件串行）" value={subTarget} onChange={e=>setSubTarget(e.target.value)}/>
          <button type="button" className={ghost} disabled={dirty || !subTitle.trim()} onClick={()=>{void act('subtask_upsert',{subtask:{title:subTitle.trim(),targetPath:subTarget.trim(),status:'pending'}});setSubTitle('');setSubTarget('');}}>添加子任务</button>
        </div>
      </div></details>}
      {!done && <details><summary>手工交接</summary><div className="work-inset">
        <label>接收方<select value={target} onChange={e=>setTarget(e.target.value as Holder)}>{Object.entries(holders).filter(([id])=>id!==v.holder).map(([id,name])=><option key={id} value={id}>{name}</option>)}</select></label>
        <label className="work-row"><input type="checkbox" checked={includeResult} onChange={e=>setInclude(e.target.checked)}/>附上成果</label>
        <small>交接单包含目标和下一步，不含原会话、经验或附件。仅生成文件，不自动调用助手。外部费用未知。</small>
        <button className={primary} disabled={dirty || !v.next} onClick={()=>void act('offer',{target,includeResult})}>生成交接单</button>
      </div></details>}
    </>}
  </fieldset></>;
}
