import { useEffect, useState } from 'react';
import type { Work } from './WorkRecords';
import { apiRequest } from '../../lib/api';

export type AssistantProvider = {base: string; model: string};
export type AssistantTurn = {
  providerRevision:number; provider: AssistantProvider; prompt: string; reply?: string; revision: number;
  thread?: string; turn?: string; state: string;
};
const states: Record<string,string> = {
  local_stopped:'本机已停止', completed:'已收到回复', pending:'等待回执', failed:'模型返回失败', blocked:'需要额外权限，已停止',
  unavailable:'启动或版本检查失败', interrupted:'已中止', unknown:'结果待核实', changed:'原会话已变化',
};
const ghost='nisoo-goal-btn-ghost';
type Assistant='codex'|'dsh';
const names={codex:'Codex',dsh:'DSH'};
type Connection={provider?:AssistantProvider;revision:number};
type Props={
  work: Work; enabled: boolean; act: (action: string, fields?: object) => Promise<void>; reuse: (text:string)=>void;
};
export function AssistantQuestions(props:Props) {
  const {work}=props;
  const [selected,setSelected]=useState<Assistant>();
  const [connections,setConnections]=useState<Partial<Record<Assistant,Connection>>>({});
  useEffect(()=>{
    const ctrl=new AbortController();
    void apiRequest<{localCodex?:AssistantProvider;localDsh?:AssistantProvider;providerRevision:number;dshRevision:number;items:{id:string;status:string}[]}>('/api/v1/system/native-assistants',{signal:ctrl.signal})
      .then(v=>{
        if(ctrl.signal.aborted) return;
        const detected=(id:Assistant)=>v.items.some(i=>i.id===id && i.status==='detected');
        setConnections({codex:{provider:detected('codex')?v.localCodex:undefined,revision:v.providerRevision},dsh:{provider:detected('dsh')?v.localDsh:undefined,revision:v.dshRevision}});
      }).catch(()=>{});
    return ()=>ctrl.abort();
  },[]);
  const latest:Assistant=(work.dsh?.at(-1)?.revision??-1)>(work.codex?.at(-1)?.revision??-1)?'dsh':'codex';
  const available=(['codex','dsh'] as const).filter(id=>work[id]?.length || connections[id]?.provider);
  const agent=selected || (available.includes(latest)?latest:available[0]);
  if (!agent) return null;
  const pending=work[latest]?.at(-1)?.state==='pending';
  return <div>
    {available.length>1 && !pending && <div className="work-row" role="group" aria-label="选择原生助手">
      {available.map(id=><button key={id} aria-pressed={agent===id} className={agent===id?'nisoo-goal-btn-primary':ghost} onClick={()=>setSelected(id)}>{names[id]}</button>)}
    </div>}
    {available.map(id=><div key={id} hidden={id!==agent}>
      <Questions {...props} enabled={props.enabled && !pending} agent={id} connection={connections[id]}/>
    </div>)}
  </div>;
}
function Questions({work,enabled,act,reuse,agent,connection}:Props & {agent:Assistant;connection?:Connection}) {
  const {provider,revision}=connection || {revision:-1};
  const name=names[agent];
  const [question,setQuestion]=useState('');
  const [restart,setRestart]=useState(false);
  const [preview,setPreview]=useState(false);
  const turns=work[agent] || [];
  const last=turns.at(-1);
  const [selected,setSelected]=useState<string[]>([]);
  const choices=[['目标',work.goal],['成果',work.result],['下一步',work.next],['已采纳经验',work.ruleConfirmed ? work.rule : undefined]] as const;
  const context=choices.filter(([name,text])=>text && selected.includes(name)).map(([name,text])=>`【${name}】\n${text}`);
  const prompt=[question.trim(), ...context].join('\n\n');
  const length=Array.from(prompt).length;
  const canResume=last?.state==='completed' && last.providerRevision===revision && last.provider.base===provider?.base && last.provider.model===provider?.model;
  if(!last && (!provider || !enabled)) return null;
  return <details className={`${agent}-questions native-questions`} open={!!last}>
    <summary>询问 {name}{last ? ` · ${states[last.state] || '待核实'}` : ' · 本机模型'}</summary>
    <div className="work-inset">
      {turns.map((t,i)=><details key={t.revision} open={i===turns.length-1}>
        <summary>v{t.revision} · {t.provider.model} · {states[t.state] || '待核实'}</summary>
        <p className="codex-prompt">{t.prompt}</p>
        {t.reply && <p className="codex-answer">{t.reply}</p>}
        {t.state==='local_stopped' && <small>本机已停止等待。服务商可能已收到问题，费用未知。下次将另开会话。</small>}
        {t.thread && <details><summary>查看原生回执</summary><small>线程　{t.thread}<br/>{t.turn ? `轮次　${t.turn}` : agent==='dsh' ? 'ACP 未提供轮次编号' : '轮次待核实'}</small></details>}
        {t.reply && enabled && last?.state!=='pending' && <button className={ghost} onClick={()=>reuse(t.reply!)}>追加到成果草稿</button>}
      </details>)}
      {last?.state==='pending' ? <><small>返回列表后重新打开可核对结果。中断后不会重发。</small>
        <button className={ghost} onClick={()=>void act(`${agent}_abandon`)}>保留未知状态并结束等待</button></> : enabled && provider && <>
        <small>{provider.model} · {provider.base} · 只读会话<br/>本机服务可能转发请求。费用未知，记录保存在本机。</small>
        {preview ? <><strong>{canResume && !restart ? '继续原会话，先前提交的资料仍在上下文中' : `新建独立 ${name} 线程`}</strong>
          <p className="codex-preview">{prompt}</p><small>本轮新增 {length} 字，不附带文件或私聊。</small>
          <div className="work-row"><button className={ghost} onClick={()=>setPreview(false)}>修改问题</button>
            <button className="nisoo-goal-btn-primary" onClick={()=>void act(`${agent}_request`,{[agent]:provider,providerRevision:revision,question:prompt,newThread:!canResume||restart})}>确认发送给 {name}</button></div>
        </> : <>
          <textarea rows={3} maxLength={4000} aria-label={`给 ${name} 的问题`} value={question} placeholder={`输入这次要交给 ${name} 的内容`} onChange={e=>setQuestion(e.target.value)}/>
          <div className="work-row" role="group" aria-label="本轮附上">
            <small>本轮附上</small>
            {choices.map(([name,text])=>text && <label className="work-row" key={name}>
              <input type="checkbox" checked={selected.includes(name)} onChange={e=>setSelected(e.target.checked ? [...selected,name] : selected.filter(key=>key!==name))}/>{name}
            </label>)}
          </div>
          {canResume && <label className="work-row"><input type="checkbox" checked={restart} onChange={e=>setRestart(e.target.checked)}/>另开会话</label>}
          <div className="work-row">
            <small aria-live="polite">{length > 4000 ? '内容过长，请减少附带资料或缩短问题' : `${length} / 4000 字`}</small>
            <button className={ghost} disabled={!question.trim() || length>4000} onClick={()=>setPreview(true)}>预览问题</button>
          </div>
        </>}
      </>}
    </div>
  </details>;
}
