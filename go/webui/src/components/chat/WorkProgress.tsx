import { UiStepper, type StepperItem } from '@ai-design-system/react';
import { ArrowUpRight, ChevronDown, X } from 'lucide-react';
import { memo, useEffect, useRef, useState } from 'react';
import { workAPI, WorkPlan, type Work } from './workShared';
import { readGlobalPageHidden } from '../stage/ChibiStateStageMedia';
import { ApiError, apiRequest } from '../../lib/api';

type Progress = {revision:number;goal:string;state:string;events:{id:number;at:string;kind:string}[]};
const lines:Record<string,string> = {
  codex_request:'已确认发送给 Codex。',codex_completed:'Codex 已回复，请打开事务核对。',codex_failed:'Codex 返回失败。',
  codex_unavailable:'Codex 暂不可用。',codex_unknown:'Codex 的结果待核实。',codex_blocked:'Codex 请求额外权限，已停止。',
  codex_local_stopped:'本机已停止本轮请求，服务商处理情况未知。',
  codex_changed:'原生会话已变化。',codex_interrupted:'Codex 处理已中止。',codex_abandon:'已结束等待，未重复发送。',
  create:'已记下目标，还没有执行。',save:'进度已保存，可以从这里继续。',verify:'已核对所选资料，文件摘要已保存。',
  plan:'写入计划已生成。',reject:'你已拒绝，文件未改动。',approve:'你批准了本次写入。',
  receipt_verified:'写入成功，回读内容与预览一致。',receipt_unknown:'还无法确认写入结果。请先核对，不会自动重写。',
  receipt_failed:'这次写入失败，请检查个人空间。',receipt_occupied:'同名文件已存在，原文件已保留。',receipt_expired:'批准已过期，没有写入。',
  reconcile:'已请求重新核对文件。',abandon:'已结束核对，写入结果仍未确认。',rule:'已采纳这条经验。',withdraw:'已移除这条经验。',
  offer:'交接单已准备好，等待你核实对方接手。',accept:'你已确认接手方，尚无工具执行回执。',decline:'交接已收回。',
  finish:'你已确认完成，成果可随时查看。',reopen:'事务已重新打开，可以继续办理。',
};
for (const [kind,text] of Object.entries(lines)) {
  if(kind.startsWith('codex_')) lines[kind.replace('codex_','dsh_')]=text.replace('Codex','DSH');
}
const stateText: Record<string,string> = {
  dsh_pending:'等待 DSH',codex_pending:'等待 Codex', proposed:'等你批准', expired:'已过期', unknown:'待核实', verified:'已核实', failed:'写入失败', occupied:'未覆盖',
  handoff:'待确认接手', succeeded:'已完成', rejected:'已拒绝', unverified:'结果未知', checkpointed:'待续办',
};

function buildWorkProgressSteps(progress: Progress): StepperItem[] {
  const st = progress.state;
  const isSucceeded = st === 'succeeded';
  const isVerified = st === 'verified';
  const isConfirming = st === 'proposed' || st === 'handoff';
  const isError =
    st === 'failed' ||
    st === 'expired' ||
    st === 'rejected' ||
    st === 'unknown' ||
    st === 'unverified' ||
    st === 'occupied';
  const isPreparing = st === 'dsh_pending' || st === 'codex_pending' || st === 'checkpointed' || !stateText[st];

  return [
    { id: 'record', title: '记下目标', status: 'done' },
    {
      id: 'prepare',
      title: st === 'codex_pending' ? '等待 Codex' : st === 'dsh_pending' ? '等待 DSH' : '推进中',
      status: isPreparing ? 'current' : 'done',
    },
    {
      id: 'confirm',
      title: isConfirming ? (stateText[st] || '核对确认') : isError ? (stateText[st] || '待核实') : '核对确认',
      status: isError ? 'error' : isVerified || isSucceeded ? 'done' : isConfirming ? 'current' : 'pending',
    },
    {
      id: 'done',
      title: '已完成',
      status: isSucceeded ? 'done' : isVerified ? 'current' : 'pending',
    },
  ];
}

type Props = {id:string; expanded:boolean; onOpen:()=>void; onDismiss:()=>void};

export const WorkProgress = memo(function WorkProgress({id, expanded, onOpen, onDismiss}: Props) {
  const [value, setValue] = useState<Progress>();
  const [offline, setOffline] = useState(false);
  const [open, setOpen] = useState(expanded);
  const [refresh, setRefresh] = useState(0);
  const [notice, setNotice] = useState('');
  const [preview, setPreview] = useState<Work>();
  const [busy, setBusy] = useState(false);
  const dialog = useRef<HTMLDialogElement>(null);
  const encoded = encodeURIComponent(id);

  useEffect(() => {
    let running = false;
    let timer = 0;
    const controller = new AbortController();
    async function read(fromInterval = false) {
      if (running || document.hidden || (fromInterval && readGlobalPageHidden())) return;
      running = true;
      try {
        const data = await apiRequest<Progress>(`${workAPI}?view=progress&id=${encoded}`, {signal:controller.signal});
        if (controller.signal.aborted) return;
        setValue(old => old?.revision === data.revision && old.state === data.state ? old : data);
        setOffline(false);
        // Verifier V10: stop 10s interval ONLY on terminal 'succeeded' (keep active for 'verified', handoff, and recovery).
        if (data.state === 'succeeded' && timer) {
          window.clearInterval(timer);
          timer = 0;
        }
      } catch {
        if (!controller.signal.aborted) {setValue(undefined); setOffline(true);}
      } finally {running = false;}
    }
    const onInterval = () => { void read(true); };
    const onWake = () => { void read(false); };
    void read(false);
    timer = window.setInterval(onInterval, 10000);
    document.addEventListener('visibilitychange', onWake);
    window.addEventListener('online', onWake);
    return () => {
      controller.abort();
      if (timer) window.clearInterval(timer);
      document.removeEventListener('visibilitychange', onWake);
      window.removeEventListener('online', onWake);
    };
  },[encoded,refresh]);

  useEffect(() => {
    if (!preview) return;
    if (preview.revision !== value?.revision || value.state !== 'proposed') {
      dialog.current?.close();
      setNotice('计划已变化或无法核实，请重新查看。');
    } else if (dialog.current && !dialog.current.open) {
      dialog.current.showModal();
    }
  },[preview,value]);

  async function review() {
    setNotice(''); setBusy(true);
    try {
      const [current] = await apiRequest<Work[]>(`${workAPI}?id=${encoded}`);
      if (current?.revision === value?.revision && current?.plan?.state === 'proposed') setPreview(current);
      else {setNotice('计划已变化，请重新查看。'); setRefresh(n => n+1);}
    } catch {setNotice('暂时无法读取计划，请稍后再试。');}
    finally {setBusy(false);}
  }

  async function decide(action:string) {
    if (!preview || busy) return;
    setBusy(true);
    try {
      await apiRequest<Work>(workAPI, {method:'POST',body:JSON.stringify({id,revision:preview.revision,action})});
      setNotice('');
    } catch (err) {
      setNotice(err instanceof ApiError && err.status === 409 ? '另一端已更新计划，此次操作未执行。' : '暂时无法确认结果，请打开事务核对。');
    } finally {
      dialog.current?.close(); setPreview(undefined); setValue(undefined);
      setRefresh(n => n+1); setBusy(false);
    }
  }

  const events = value?.events.filter(e => lines[e.kind.slice(5)]).slice(0,expanded ? 6 : 3).reverse() || [];
  const lastEvent = events.at(-1);
  return <section className="work-progress" aria-label="事务进展">
    <div className="work-progress-top">
      <button type="button" aria-expanded={open} onClick={() => setOpen(!open)}>
        <strong title={value?.goal}>{value?.goal || (offline ? '暂时无法核对进度' : '读取进度…')}</strong>
        <small role="status">{value && (stateText[value.state] || '待续办')}</small><ChevronDown size={15}/>
      </button>
      <button type="button" aria-label="停止在此对话跟进" onClick={onDismiss}><X size={16}/></button>
    </div>
    {open && <div className="work-updates">
      {value ? (
        <UiStepper
          variant="dots"
          className="work-progress-stepper"
          label="事务阶段进度"
          steps={buildWorkProgressSteps(value)}
        />
      ) : null}
      {events.map(ev => <p key={ev.id} title={new Date(ev.at).toLocaleString()}>
        {lines[ev.kind.slice(5)]}

      </p>)}
      {value?.state === 'expired' && <p>有效期已过，请打开事务核对。</p>}
      {notice && <small role="status">{notice}</small>}
      <div className="work-update-actions">
        {lastEvent && <time dateTime={lastEvent.at} title={new Date(lastEvent.at).toLocaleString()}>更新于 {new Date(lastEvent.at).toLocaleTimeString('zh-CN',{hour:'2-digit',minute:'2-digit'})}</time>}
        {value?.state === 'proposed' && <button type="button" disabled={busy} onClick={review}>查看写入计划</button>}
        {offline && <button type="button" onClick={() => setRefresh(n => n+1)}>重新连接</button>}
        <button type="button" onClick={onOpen}>打开事务 <ArrowUpRight size={15}/></button>
      </div>
    </div>}
    <dialog className="work-review" aria-label="确认本地写入" ref={dialog} onClose={() => setPreview(undefined)}>
      {preview && <div className="work-records"><fieldset disabled={busy}>
        <div className="work-row"><strong>{preview.goal}</strong>
          <button className="nisoo-goal-btn-ghost" aria-label="关闭预览" onClick={() => dialog.current?.close()}><X size={16}/></button>
        </div>
        <WorkPlan item={preview} blocked={busy} act={decide}/>
      </fieldset></div>}
    </dialog>
  </section>;
});
