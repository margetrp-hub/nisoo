import { useToast } from '@ai-design-system/react';
import { useEffect, useRef, useState } from 'react';
import { apiRequest, collectionItems } from '../lib/api';
import { voiceRoutePath } from '../lib/voiceRoute';
import { pushUndoableToast } from './ui';
import { NisooSelect } from './NisooSelect';

type Route = { connection: string; model: string; language: string; voice: string; revision: number };
type View = { default: Route; persona: Route; effective: Route; source: 'persona' | 'default' | 'legacy'; ready: boolean };
type Connection = { id: string; provider: string; enabled: boolean; protocol: string };
type Props = { slot: 'stt' | 'tts'; personaId: string; name: string };

export function VoiceRouteSettings({ slot, personaId, name }: Props) {
  const toast = useToast();
  const [opened, setOpened] = useState(false);
  const [scope, setScope] = useState<'default' | 'persona'>('default');
  const [data, setData] = useState<View>();
  const [choices, setChoices] = useState<Connection[]>([]);
  const [draft, setDraft] = useState<Route>();
  const [notice, setNotice] = useState('');
  const [busy, setBusy] = useState(false);
  const [retry, setRetry] = useState(0);
  const stashedDraftsRef = useRef<Partial<Record<'default' | 'persona', Route>>>({});
  const personal = scope === 'persona';
  const tts = slot === 'tts';
  const label = tts ? '朗读' : '转写';
  const legacy = tts ? '沿用原有语音引擎' : '自动选择兼容连接';
  const path = voiceRoutePath(slot, personal ? personaId : '');

  useEffect(() => {
    stashedDraftsRef.current = {};
  }, [personaId, slot]);

  useEffect(() => {
    if (!opened) return;
    const ctrl = new AbortController();
    setNotice('');
    const options = { signal: ctrl.signal };
    void Promise.all([apiRequest<View>(path, options), apiRequest<unknown>('/api/v1/provider-connections', options)])
      .then(([view, connections]) => {
        if (ctrl.signal.aborted) return;
        setChoices(collectionItems<Connection>(connections).filter(c => c.enabled && ['openai_chat_completion', 'openai_compatible'].includes(c.protocol) && c.id !== 'off'));
        setData(view);
        const stashed = stashedDraftsRef.current[scope];
        if (stashed) {
          setDraft({ ...stashed, revision: view[scope].revision });
        } else {
          setDraft(view[scope]);
        }
      }).catch(() => { if (!ctrl.signal.aborted) setNotice(`无法读取${label}设置。`); });
    return () => ctrl.abort();
  }, [opened, scope, path, label, retry]);

  async function save() {
    if (!draft || busy) return;
    setBusy(true);
    setNotice('');
    try {
      const view = await apiRequest<View>(path, { method: 'PUT', body: JSON.stringify(draft) });
      delete stashedDraftsRef.current[scope];
      setData(view);
      setDraft(view[scope]);
      setNotice(`已保存，下次${label}时生效。`);
    } catch (err) {
      setNotice(err instanceof Error ? err.message : '无法确认保存结果，请重新读取。');
    } finally {
      setBusy(false);
    }
  }

  const custom = !!draft?.connection && draft.connection !== 'off';
  const dirty = data && draft && (['connection', 'model', 'voice', 'language'] as const).some(k => draft[k] !== data[scope][k]);
  const target = draft?.connection || (personal ? data?.default.connection : '');
  const effective = data?.effective;
  const status = !effective || data?.source === 'legacy' ? legacy : effective.connection === 'off' ? '已关闭'
    : `${effective.connection || legacy} · ${effective.model} · ${tts ? effective.voice : effective.language || '自动识别'}`;
  const incomplete = tts && custom && (!draft?.model.trim() || !draft.voice.trim());
  const stashedOtherCount = Number(Boolean(stashedDraftsRef.current[scope === 'default' ? 'persona' : 'default']));

  function handleScopeChange(nextScope: 'default' | 'persona') {
    if (nextScope === scope) return;
    const prevScope = scope;
    if (dirty && draft) {
      stashedDraftsRef.current[prevScope] = { ...draft };
      pushUndoableToast(toast, {
        title: '已暂存未保存草稿',
        description: `按 ⌘Z 切回${prevScope === 'persona' ? (name || '角色') : '默认'}${label}设置`,
        onUndo: () => {
          setScope(prevScope);
        },
      });
    } else {
      delete stashedDraftsRef.current[prevScope];
    }
    setScope(nextScope);
  }

  return <details className={`nisoo-settings-card voice-route-settings ${slot}-settings`} onToggle={e => { if (e.currentTarget.open && !opened) setOpened(true); }}>
    <summary>{tts ? '角色朗读' : '录音转写'}{dirty ? ' · 未保存' : stashedOtherCount ? ' · 有暂存' : ''}</summary>
    <div className="nisoo-settings-stack">
      <div className="nisoo-voice-route-row">
        <span>适用范围</span>
        <NisooSelect
          size="sm"
          align="end"
          className="nisoo-settings-select"
          ariaLabel={`${label}适用范围`}
          value={scope}
          disabled={busy}
          onChange={(next) => handleScopeChange(next === 'persona' ? 'persona' : 'default')}
          options={[
            { value: 'default', label: '默认设置' },
            ...(personaId ? [{ value: 'persona', label: `仅 ${name || personaId}` }] : []),
          ]}
        />
      </div>
      {data && draft && <>
        <small>当前{data.source === 'persona' ? '由角色指定' : personal ? '沿用默认设置' : '默认'} · {status}
          {!data.ready && data.source !== 'legacy' && effective?.connection !== 'off' && ' · 连接或凭据不可用'}
          {!tts && data.source === 'legacy' && !data.ready && ' · 暂无可用凭据'}</small>
        <div className="nisoo-voice-route-row">
          <span>{label}连接</span>
          <NisooSelect
            size="sm"
            align="end"
            className="nisoo-settings-select"
            ariaLabel={`${label}连接`}
            value={draft.connection}
            disabled={busy}
            onChange={(next) => setDraft({ ...draft, connection: next })}
            options={[
              { value: '', label: personal ? '继承默认设置' : legacy },
              { value: 'off', label: `关闭${label}` },
              ...(custom && !choices.some(c => c.id === draft.connection)
                ? [{ value: draft.connection, label: '连接不可用', disabled: true }]
                : []),
              ...choices.map(c => ({ value: c.id, label: c.provider === c.id ? c.id : `${c.provider} · ${c.id}` })),
            ]}
          />
        </div>
        {(custom || (personal && !draft.connection && (!tts || (target && target !== 'off')))) && <>
          <label>{tts ? '合成模型' : '识别模型'}<input className="nisoo-native-select" disabled={busy} maxLength={120} value={draft.model}
            placeholder={tts && custom ? '例如 tts-1' : `${personal ? '继承 ' : ''}${data.default.model || 'whisper-1'}`}
            onChange={e => setDraft({ ...draft, model: e.target.value })}/></label>
          {tts ? <label>音色 ID<input className="nisoo-native-select" disabled={busy} maxLength={120} value={draft.voice}
            placeholder={custom ? '例如 alloy' : `继承 ${data.default.voice}`} onChange={e => setDraft({ ...draft, voice: e.target.value })}/></label>
          : <label>语言代码<input className="nisoo-native-select" disabled={busy} maxLength={12} placeholder={personal ? `继承 ${data.default.language || '自动识别'}` : 'zh / en / auto'} value={draft.language} onChange={e => setDraft({ ...draft, language: e.target.value })}/></label>}
        </>}
        {target && target !== 'off' && <small>{tts ? '朗读文字' : '录音'}直连该服务，失败时不自动回落。</small>}
        {!choices.length && <small>暂无可用兼容连接。</small>}
      </>}
      {notice && <small role="status">{notice}</small>}
      <div className="nisoo-settings-card-row stt-actions">
        {personal && draft && <button type="button" className="nisoo-soft-pill-sm" disabled={busy || !(draft.connection || draft.model || draft.language || draft.voice)} onClick={() => setDraft({connection:'', model:'', voice:'', language:'', revision:draft.revision})}>全部继承</button>}
        <button type="button" className="nisoo-soft-pill-sm" disabled={busy} onClick={() => { delete stashedDraftsRef.current[scope]; setRetry(x => x+1); }}>重载</button>
        <button type="button" className="nisoo-primary-pill-sm" disabled={busy || !dirty || incomplete} onClick={() => void save()} aria-label={`保存${label}设置`}>保存</button>
      </div>
    </div>
  </details>;
}
