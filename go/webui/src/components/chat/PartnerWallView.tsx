import { Check, LoaderCircle, Pin, RefreshCw, Search, Send, Undo2, Users } from 'lucide-react';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  decidePartner, dispatchPartner, fetchLedger, fetchPartners, filterPartners, formatDuration,
  ledgerStateLabel, parseLedgerDetail, sortPartners,
  type DispatchResult, type LedgerItem, type Partner,
} from '../../lib/partners';
import './partner-wall.css';

const PIN_KEY = 'nisoo.partners.pinned';
const RECENT_KEY = 'nisoo.partners.recent';
function loadList(key: string): string[] {
  try { const v = JSON.parse(localStorage.getItem(key) || '[]'); return Array.isArray(v) ? v.filter((x) => typeof x === 'string') : []; }
  catch { return []; }
}
function saveList(key: string, v: string[]) { try { localStorage.setItem(key, JSON.stringify(v)); } catch { /* ignore */ } }
const initials = (name: string) => name.replace(/[（(].*$/, '').trim().slice(0, 2) || '伙';

export function PartnerWallView({ personaId, personaName, personaAvatarUrl }: {
  personaId: string; personaName: string; personaAvatarUrl?: string;
}) {
  const [partners, setPartners] = useState<Partner[] | null>(null);
  const [ledger, setLedger] = useState<LedgerItem[]>([]);
  const [error, setError] = useState('');
  const [query, setQuery] = useState('');
  const [capability, setCapability] = useState('');
  const [pinned, setPinned] = useState<string[]>(() => loadList(PIN_KEY));
  const [recent, setRecent] = useState<string[]>(() => loadList(RECENT_KEY));
  const [goal, setGoal] = useState('');
  const [context, setContext] = useState('');
  const [partnerId, setPartnerId] = useState(''); // '' = 让她选
  const [cap, setCap] = useState('');
  const [stream, setStream] = useState(true);
  const [dispatching, setDispatching] = useState(false);
  const [elapsed, setElapsed] = useState(0);
  const [result, setResult] = useState<DispatchResult | null>(null);
  const [decided, setDecided] = useState<'approved' | 'rejected' | ''>('');
  const [note, setNote] = useState('');
  const [deciding, setDeciding] = useState(false);
  const [openLedger, setOpenLedger] = useState('');
  const formRef = useRef<HTMLFormElement | null>(null);

  const refresh = useCallback(async () => {
    setError('');
    try {
      const [ps, items] = await Promise.all([fetchPartners(), fetchLedger().catch(() => [])]);
      setPartners(ps); setLedger(items);
    } catch (e) { setError(e instanceof Error ? e.message : '伙伴探活失败'); setPartners((p) => p ?? []); }
  }, []);
  useEffect(() => { void refresh(); }, [refresh]);
  useEffect(() => {
    if (!dispatching) return;
    const t0 = Date.now(); setElapsed(0);
    const t = setInterval(() => setElapsed(Date.now() - t0), 200);
    return () => clearInterval(t);
  }, [dispatching]);

  const capabilities = useMemo(
    () => [...new Set((partners || []).flatMap((p) => p.capabilities || []))].sort(), [partners]);
  const visible = useMemo(
    () => sortPartners(filterPartners(partners || [], query, capability), pinned, recent),
    [partners, query, capability, pinned, recent]);

  const togglePin = (id: string) => {
    const next = pinned.includes(id) ? pinned.filter((x) => x !== id) : [id, ...pinned];
    setPinned(next); saveList(PIN_KEY, next);
  };
  const pickPartner = (p: Partner) => {
    setPartnerId(p.id);
    formRef.current?.scrollIntoView({ behavior: 'smooth', block: 'start' });
  };

  const submit = async (ev: React.FormEvent) => {
    ev.preventDefault();
    if (!goal.trim() || dispatching) return;
    setDispatching(true); setResult(null); setDecided(''); setNote(''); setError('');
    try {
      const r = await dispatchPartner({
        goal: goal.trim(), context: context.trim() || undefined,
        partnerId: partnerId || undefined, capability: cap || undefined,
        personaId: personaName || personaId, stream,
      });
      setResult(r);
      if (r.partnerId) {
        const next = [r.partnerId, ...recent.filter((x) => x !== r.partnerId)].slice(0, 8);
        setRecent(next); saveList(RECENT_KEY, next);
      }
      void refresh();
    } catch (e) { setError(e instanceof Error ? e.message : '派单失败'); }
    finally { setDispatching(false); }
  };

  const decide = async (decision: 'approve' | 'reject') => {
    if (!result || decided || deciding) return;
    setDeciding(true); setError('');
    try {
      const r = await decidePartner(result.delegationId, decision, note.trim() || undefined, result.resultHash || undefined);
      setDecided(r.state === 'approved' ? 'approved' : 'rejected');
      void refresh();
    } catch (e) { setError(e instanceof Error ? e.message : '决策失败'); }
    finally { setDeciding(false); }
  };

  return (
    <section className="partner-wall" aria-label="伙伴">
      <header className="pw-head">
        <div className="pw-her">
          {personaAvatarUrl
            ? <img className="pw-her-avatar" src={personaAvatarUrl} alt="" />
            : <span className="pw-her-avatar pw-initials" aria-hidden="true">{initials(personaName)}</span>}
          <div>
            <h2>{personaName}和她的伙伴</h2>
            <p>你只跟{personaName}说话派活，伙伴在后台干活，结果回来由她汇总、你拍板。</p>
          </div>
        </div>
        <button type="button" className="pw-ghost-btn" onClick={() => void refresh()}>
          <RefreshCw size={15} />重新探活
        </button>
      </header>

      {error ? <p className="pw-error" role="alert">{error}</p> : null}

      <div className="pw-tools">
        <label className="pw-search">
          <Search size={15} aria-hidden="true" />
          <input value={query} onChange={(e) => setQuery(e.target.value)} placeholder="搜伙伴名字或擅长的事" aria-label="搜索伙伴" />
        </label>
        <div className="pw-caps" role="group" aria-label="按擅长筛选">
          <button type="button" className={capability === '' ? 'is-active' : ''} onClick={() => setCapability('')}>全部</button>
          {capabilities.map((c) => (
            <button key={c} type="button" className={capability === c ? 'is-active' : ''} onClick={() => setCapability(c)}>{c}</button>
          ))}
        </div>
      </div>

      {partners === null ? (
        <p className="pw-muted"><LoaderCircle className="pw-spin" size={16} /> 正在看看伙伴们在不在…</p>
      ) : partners.length === 0 ? (
        <div className="pw-empty">
          <Users size={28} aria-hidden="true" />
          <strong>这里还空着，等一位伙伴来坐坐</strong>
          <p>把你已经付费的 Bot 接进来，{personaName}就能带着它们帮你干活。启动 nisoo 前设置环境变量
            <code>NISOO_PARTNERS_FILE</code>（伙伴注册表 JSON）或 <code>NISOO_BOT2API_BASE_URL</code>，
            Key 只放环境变量、不进界面。配置说明见仓库 <code>docs/PARTNER-DISPATCH.md</code>。</p>
        </div>
      ) : visible.length === 0 ? (
        <p className="pw-muted">没有符合的伙伴，换个词或清掉筛选试试。</p>
      ) : (
        <ul className="pw-grid">
          {visible.map((p) => (
            <li key={p.id} className={`pw-card${p.available ? '' : ' is-down'}`}>
              <button type="button" className="pw-card-main" onClick={() => pickPartner(p)}
                aria-label={`让${personaName}派活给 ${p.name}`}>
                <span className="pw-avatar" aria-hidden="true">{initials(p.name)}
                  <span className={`pw-dot${p.available ? ' is-on' : ''}`} />
                </span>
                <span className="pw-name">{p.name}{p.simulated ? <em>模拟</em> : null}</span>
                <span className="pw-status">
                  {p.available ? (p.inFlight > 0 ? `忙碌中 · 在途 ${p.inFlight} 单` : '在线 · 空闲') : '不可用'}
                </span>
                {!p.available && p.detail ? <span className="pw-detail">{p.detail}</span> : null}
                <span className="pw-tags">{(p.capabilities || []).map((c) => <em key={c}>{c}</em>)}</span>
              </button>
              <button type="button" className={`pw-pin${pinned.includes(p.id) ? ' is-pinned' : ''}`}
                onClick={() => togglePin(p.id)} aria-pressed={pinned.includes(p.id)}
                aria-label={`${pinned.includes(p.id) ? '取消置顶' : '置顶'} ${p.name}`} title="置顶常用伙伴">
                <Pin size={14} />
              </button>
            </li>
          ))}
        </ul>
      )}

      <form ref={formRef} className="pw-dispatch" onSubmit={(e) => void submit(e)}>
        <h3>让{personaName}派活</h3>
        <label>这一单要做成什么事（一个可判定的目标）
          <textarea value={goal} onChange={(e) => setGoal(e.target.value)} required rows={2}
            placeholder="例如：复核这份方案的风险点，给出结论" />
        </label>
        <label>背景（可选，伙伴只拿到这一单的背景）
          <textarea value={context} onChange={(e) => setContext(e.target.value)} rows={2} />
        </label>
        <div className="pw-form-row">
          <label>派给谁
            <select value={partnerId} onChange={(e) => setPartnerId(e.target.value)}>
              <option value="">让{personaName}选（按擅长匹配）</option>
              {(partners || []).map((p) => (
                <option key={p.id} value={p.id} disabled={!p.available}>{p.name}{p.available ? '' : '（不可用）'}</option>
              ))}
            </select>
          </label>
          <label>需要擅长
            <select value={cap} onChange={(e) => setCap(e.target.value)}>
              <option value="">不限</option>
              {capabilities.map((c) => <option key={c} value={c}>{c}</option>)}
            </select>
          </label>
          <label className="pw-check">
            <input type="checkbox" checked={stream} onChange={(e) => setStream(e.target.checked)} />流式返回
          </label>
          <button type="submit" className="pw-primary-btn" disabled={dispatching || !goal.trim() || !(partners || []).some((p) => p.available)}>
            {dispatching ? <LoaderCircle className="pw-spin" size={16} /> : <Send size={16} />}
            {dispatching ? `伙伴干活中… ${formatDuration(elapsed)}` : '派出去'}
          </button>
        </div>
        {dispatching ? <p className="pw-muted" role="status">{personaName}已经把单子递出去了，在途 {formatDuration(elapsed)}，回来先给你拍板。</p> : null}
      </form>

      {result ? (
        <article className="pw-decision" aria-label="等你拍板">
          <h3>{decided === 'approved' ? '已记账落地' : decided === 'rejected' ? '已打回' : '等你拍板'}</h3>
          {result.summary ? <p className="pw-summary">{result.summary}</p> : null}
          <p className="pw-muted">为什么派给它：{result.selectionWhy} · 耗时 {formatDuration(result.durationMs)}
            {result.streamChunks ? ` · 流式 ${result.streamChunks} 段` : ''}</p>
          {result.result ? <blockquote className="pw-result">{result.result}</blockquote> : null}
          {result.error ? <p className="pw-error" role="alert">{result.error}</p> : null}
          {result.attempts?.length ? (
            <ul className="pw-attempts">
              {result.attempts.map((a, i) => (
                <li key={i}>{a.ok ? '✓' : '✗'} {a.partnerId} · {formatDuration(a.durationMs)}{a.error ? ` · ${a.error}` : ''}</li>
              ))}
            </ul>
          ) : null}
          {!decided ? (
            <div className="pw-decide-row">
              <input value={note} onChange={(e) => setNote(e.target.value)} placeholder="打回时说一句原因（可选）" aria-label="打回原因" />
              <button type="button" className="pw-primary-btn" disabled={deciding} onClick={() => void decide('approve')}>
                <Check size={16} />批准记账
              </button>
              <button type="button" className="pw-ghost-btn" disabled={deciding} onClick={() => void decide('reject')}>
                <Undo2 size={16} />打回
              </button>
            </div>
          ) : <p className="pw-muted">{decided === 'approved' ? '这一单已经记进账本。' : '这一单已打回，不记账。'}</p>}
        </article>
      ) : null}

      <section className="pw-ledger" aria-label="账本">
        <h3>账本</h3>
        {ledger.length === 0 ? <p className="pw-muted">还没有派过单。派出去的活、谁干的、你批没批，都记在这里。</p> : (
          <ul>
            {ledger.map((item) => {
              const d = parseLedgerDetail(item);
              const open = openLedger === item.delegationId;
              return (
                <li key={item.delegationId} className="pw-ledger-item">
                  <button type="button" className="pw-ledger-head" aria-expanded={open}
                    onClick={() => setOpenLedger(open ? '' : item.delegationId)}>
                    <span className={`pw-state is-${item.state}`}>{ledgerStateLabel(item.state)}</span>
                    <span className="pw-ledger-goal">{item.goal}</span>
                    <span className="pw-muted">{item.fromAgent} → {item.toAgent} · {formatDuration(d.durationMs)} · {new Date(item.createdAt).toLocaleString()}</span>
                  </button>
                  {open ? (
                    <div className="pw-ledger-detail">
                      {d.summary ? <p>{d.summary}</p> : null}
                      {d.result ? <blockquote className="pw-result">{d.result}</blockquote> : null}
                      {d.selectionWhy ? <p className="pw-muted">为什么派给它：{d.selectionWhy}</p> : null}
                      {d.attempts?.length ? (
                        <ul className="pw-attempts">{d.attempts.map((a, i) => (
                          <li key={i}>{a.ok ? '✓' : '✗'} {a.partnerId} · {formatDuration(a.durationMs)}{a.error ? ` · ${a.error}` : ''}</li>))}
                        </ul>) : null}
                      <p className="pw-muted">用量：{d.usage ? JSON.stringify(d.usage) : '伙伴未返回，不编造'}</p>
                      {item.errorMessage ? <p className="pw-muted">备注：{item.errorMessage}</p> : null}
                    </div>
                  ) : null}
                </li>
              );
            })}
          </ul>
        )}
      </section>
    </section>
  );
}
