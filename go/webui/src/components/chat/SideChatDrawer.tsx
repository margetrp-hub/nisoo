import { UiPopconfirm } from '@ai-design-system/react';
import { ArrowDown, ArrowUp, CornerDownLeft, GitBranch, Sparkles, Square, Trash2, X } from 'lucide-react';
import { memo, useCallback, useEffect, useRef, useState } from 'react';
import { apiRequest, buildClientAuthHeaders, resolveApiUrl } from '../../lib/api';
import { MarkdownText } from '../MarkdownText';
import { createStreamDeltaCoalescer } from './streamCoalescer';

export type SideChatAnchor = {
  id: string;
  role: 'user' | 'assistant';
  text: string;
};

type SideChatMessage = {
  id: string;
  role: 'user' | 'assistant';
  text: string;
};

export const SideChatDrawer = memo(function SideChatDrawer({
  anchor,
  sessionId = '',
  sessionTitle = '',
  personaId,
  personaName,
  personaAvatarUrl,
  styleId,
  onClose,
  onBringToMain,
  onDeleteBranch,
}: {
  anchor: SideChatAnchor | null;
  sessionId?: string;
  sessionTitle?: string;
  personaId: string;
  personaName: string;
  personaAvatarUrl?: string;
  styleId?: string;
  onClose: () => void;
  onBringToMain: (summary: string) => void;
  onDeleteBranch?: (anchorId: string) => void;
}) {
  const [messages, setMessages] = useState<SideChatMessage[]>([]);
  const [draft, setDraft] = useState('');
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState('');
  const [nearBottom, setNearBottom] = useState(true);
  const abortRef = useRef<AbortController | null>(null);
  const listRef = useRef<HTMLDivElement | null>(null);
  const inputRef = useRef<HTMLTextAreaElement | null>(null);
  const scrollRafRef = useRef(0);
  const messagesRef = useRef(messages);
  messagesRef.current = messages;
  const draftRef = useRef(draft);
  draftRef.current = draft;
  const busyRef = useRef(busy);
  busyRef.current = busy;

  useEffect(() => {
    abortRef.current?.abort();
    abortRef.current = null;
    setMessages([]);
    setDraft('');
    setErr('');
    setBusy(false);
    setNearBottom(true);
    let timer = 0;
    let alive = true;
    if (anchor) {
      timer = window.setTimeout(() => inputRef.current?.focus(), 80);
      void apiRequest<{ messages?: SideChatMessage[] }>(`/api/v1/companion/side-chats/${encodeURIComponent(anchor.id)}`)
        .then((res) => {
          if (alive && Array.isArray(res?.messages) && res.messages.length > 0) {
            setMessages(res.messages);
          }
        })
        .catch(() => {});
    }
    return () => {
      alive = false;
      if (timer) window.clearTimeout(timer);
      abortRef.current?.abort();
      abortRef.current = null;
    };
  }, [anchor?.id]);

  const persistSideChat = useCallback(
    (nextMsgs: SideChatMessage[]) => {
      if (!anchor) return;
      const cleanMsgs = nextMsgs.filter((m) => m.text.trim().length > 0);
      void apiRequest(`/api/v1/companion/side-chats/${encodeURIComponent(anchor.id)}`, {
        method: 'PUT',
        body: JSON.stringify({
          id: anchor.id,
          sessionId,
          anchorMessageId: anchor.id,
          anchorRole: anchor.role,
          anchorText: anchor.text.slice(0, 240),
          sessionTitle,
          personaId,
          messages: cleanMsgs,
        }),
      }).catch(() => {});
    },
    [anchor, personaId, sessionId, sessionTitle],
  );

  useEffect(() => {
    if (!anchor) return;
    const onKey = (ev: KeyboardEvent) => {
      if (ev.isComposing || ev.keyCode === 229) return;
      if (ev.key === 'Escape') {
        ev.preventDefault();
        onClose();
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [anchor, onClose]);

  useEffect(() => {
    if (!nearBottom) return;
    if (scrollRafRef.current) return;
    scrollRafRef.current = window.requestAnimationFrame(() => {
      scrollRafRef.current = 0;
      const el = listRef.current;
      if (el) el.scrollTop = el.scrollHeight;
    });
    return () => {
      if (scrollRafRef.current) {
        window.cancelAnimationFrame(scrollRafRef.current);
        scrollRafRef.current = 0;
      }
    };
  }, [messages, busy, nearBottom]);

  const handleListScroll = useCallback(() => {
    const el = listRef.current;
    if (!el) return;
    const dist = el.scrollHeight - el.scrollTop - el.clientHeight;
    setNearBottom(dist <= 44);
  }, []);

  const scrollSideToBottom = useCallback(() => {
    const el = listRef.current;
    if (!el) return;
    el.scrollTop = el.scrollHeight;
    setNearBottom(true);
  }, []);

  const stopSide = useCallback(() => {
    abortRef.current?.abort();
    abortRef.current = null;
    setBusy(false);
  }, []);

  const sendSide = useCallback(
    async (override?: string) => {
      if (!anchor || busyRef.current) return;
      const text = (override ?? draftRef.current).trim();
      if (!text) return;
      const userMsg: SideChatMessage = { id: `su_${Date.now()}`, role: 'user', text };
      const assistantId = `sa_${Date.now() + 1}`;
      const nextHistory = [...messagesRef.current, userMsg];
      setMessages([...nextHistory, { id: assistantId, role: 'assistant', text: '' }]);
      if (!override) setDraft('');
      busyRef.current = true;
      setBusy(true);
      setErr('');

      const controller = new AbortController();
      abortRef.current = controller;
      let acc = '';
      const applyAssistantText = (nextText: string) => {
        setMessages((prev) => {
          if (prev.length > 0 && prev[prev.length - 1].id === assistantId) {
            const next = prev.slice();
            next[next.length - 1] = { ...next[next.length - 1], text: nextText };
            return next;
          }
          return prev.map((m) => (m.id === assistantId ? { ...m, text: nextText } : m));
        });
      };
      const coalescer = createStreamDeltaCoalescer((pending) => {
        acc += pending;
        applyAssistantText(acc);
      });

      try {
        const anchorPreview = anchor.text.replace(/\s+/g, ' ').trim().slice(0, 320);
        const apiMessages = [
          {
            role: 'user',
            content: `[支线追问上下文 · 不打断主对话]\n原句（${anchor.role === 'assistant' ? personaName : '我'}）：${anchorPreview}\n\n${nextHistory[0].text}`,
          },
          ...nextHistory.slice(1).map((m) => ({ role: m.role, content: m.text })),
        ];

        const response = await fetch(resolveApiUrl('/api/v1/mobile/chat/stream'), {
          method: 'POST',
          signal: controller.signal,
          headers: buildClientAuthHeaders({
            accept: 'text/event-stream',
            'content-type': 'application/json',
          }),
          body: JSON.stringify({
            personaId,
            styleId: styleId || undefined,
            bubbleMode: false,
            messages: apiMessages,
          }),
        });
        if (!response.ok || !response.body) {
          const payload = (await response.json().catch(() => null)) as { error?: { message?: string } } | null;
          throw new Error(payload?.error?.message || `支线发送失败 (${response.status})`);
        }
        const reader = response.body.getReader();
        const decoder = new TextDecoder();
        let buffer = '';

        while (true) {
          const { value, done } = await reader.read();
          if (done) break;
          buffer += decoder.decode(value, { stream: true });
          const blocks = buffer.split(/\r?\n\r?\n/);
          buffer = blocks.pop() || '';
          for (const block of blocks) {
            let evName = 'message';
            const dataLines: string[] = [];
            for (const line of block.split(/\r?\n/)) {
              if (line.startsWith('event:')) evName = line.slice(6).trim();
              else if (line.startsWith('data:')) dataLines.push(line.slice(5).trim());
            }
            if (!dataLines.length) continue;
            let parsed: Record<string, unknown> = {};
            try {
              parsed = JSON.parse(dataLines.join('\n')) as Record<string, unknown>;
            } catch {
              continue;
            }
            if (evName === 'delta' && typeof parsed.delta === 'string') {
              coalescer.push(parsed.delta);
            } else if (evName === 'done') {
              coalescer.flush();
              const reply = typeof parsed.reply === 'string' ? parsed.reply : acc;
              acc = reply;
              applyAssistantText(reply);
            } else if (evName === 'error') {
              coalescer.flush();
              throw new Error(typeof parsed.message === 'string' ? parsed.message : '支线回复异常');
            }
          }
        }
        coalescer.flush();
        const finalMsgs: SideChatMessage[] = [...nextHistory, ...(acc.trim() ? [{ id: assistantId, role: 'assistant' as const, text: acc }] : [])];
        persistSideChat(finalMsgs);
      } catch (cause) {
        coalescer.cancel();
        if ((cause as { name?: string })?.name === 'AbortError') {
          if (acc.trim()) {
            persistSideChat([...nextHistory, { id: assistantId, role: 'assistant', text: acc }]);
          }
        } else {
          setErr(cause instanceof Error ? cause.message : '支线请求失败');
          setMessages((prev) => prev.filter((m) => m.id !== assistantId || Boolean(m.text)));
        }
      } finally {
        coalescer.cancel();
        abortRef.current = null;
        busyRef.current = false;
        setBusy(false);
      }
    },
    [anchor, persistSideChat, personaId, personaName, styleId],
  );

  if (!anchor) return null;

  const quickSidePrompts = [
    '把这段再展开讲细一点',
    '举个直观的例子说明',
    '给我一句能直接用的结论',
  ];

  let lastReply: SideChatMessage | undefined;
  for (let i = messages.length - 1; i >= 0; i -= 1) {
    if (messages[i].role === 'assistant' && messages[i].text.trim()) {
      lastReply = messages[i];
      break;
    }
  }

  return (
    <aside className="nisoo-sidechat-drawer" aria-label="支线小聊">
      <header className="nisoo-sidechat-head">
        <div className="nisoo-sidechat-title">
          <span className="nisoo-sidechat-badge">
            <GitBranch size={13} strokeWidth={2.2} />
          </span>
          <div>
            <strong>支线小聊</strong>
            <small>针对单条消息独立深聊，不打断主线</small>
          </div>
        </div>
        <div style={{ display: 'inline-flex', alignItems: 'center', gap: 4 }}>
          {messages.length > 0 ? (
            <UiPopconfirm
              tone="danger"
              title="删除这条支线小聊？"
              description="删除后该支线的全部历史追问记录无法恢复。"
              confirmLabel="删除支线"
              cancelLabel="取消"
              onConfirm={() => {
                void apiRequest(`/api/v1/companion/side-chats/${encodeURIComponent(anchor.id)}`, { method: 'DELETE' }).catch(() => {});
                setMessages([]);
                onDeleteBranch?.(anchor.id);
                onClose();
              }}
              trigger={
                <button
                  type="button"
                  className="nisoo-icon-circle-sm"
                  title="删除这条支线"
                  aria-label="删除支线小聊"
                >
                  <Trash2 size={14} />
                </button>
              }
            />
          ) : null}
          <button
            type="button"
            className="nisoo-icon-circle-sm"
            onClick={onClose}
            title="关闭支线小聊 (Esc)"
            aria-label="关闭支线小聊"
          >
            <X size={15} />
          </button>
        </div>
      </header>

      <div className="nisoo-sidechat-anchor">
        <span className="nisoo-sidechat-anchor-label">
          {anchor.role === 'assistant' ? `${personaName} 原话` : '我的原话'}
        </span>
        <p>{anchor.text.replace(/\s+/g, ' ').trim()}</p>
      </div>

      <div ref={listRef} className="nisoo-sidechat-stream" onScroll={handleListScroll}>
        {!messages.length ? (
          <div className="nisoo-sidechat-empty">
            <div className="nisoo-sidechat-empty-icon">
              {personaAvatarUrl ? (
                <img src={personaAvatarUrl} alt="" />
              ) : (
                <Sparkles size={16} />
              )}
            </div>
            <p>想针对这句话单独细聊哪部分？不会冲乱主聊天记录。</p>
            <div className="nisoo-sidechat-chips">
              {quickSidePrompts.map((p) => (
                <button key={p} type="button" onClick={() => void sendSide(p)}>
                  {p}
                </button>
              ))}
            </div>
          </div>
        ) : (
          messages.map((m) => (
            <div key={m.id} className={`nisoo-sidechat-msg is-${m.role}`}>
              <div className="nisoo-sidechat-bubble">
                {m.role === 'assistant' ? (
                  m.text ? (
                    <MarkdownText text={m.text} />
                  ) : (
                    <span className="nisoo-typing-dots" aria-label="正在思考">
                      <i />
                      <i />
                      <i />
                    </span>
                  )
                ) : (
                  <p>{m.text}</p>
                )}
              </div>
            </div>
          ))
        )}
        {err ? <p className="nisoo-sidechat-err">{err}</p> : null}
      </div>

      {!nearBottom && messages.length > 0 ? (
        <div className="nisoo-sidechat-jump">
          <button type="button" onClick={scrollSideToBottom} aria-label="回到底部查看最新支线回复">
            <ArrowDown size={12} /> 回到底部
          </button>
        </div>
      ) : null}

      {lastReply && !busy ? (
        <div className="nisoo-sidechat-carry">
          <button
            type="button"
            onClick={() => {
              onBringToMain(lastReply.text.trim().slice(0, 260));
              onClose();
            }}
          >
            <CornerDownLeft size={13} /> 把这条结论带回主对话
          </button>
        </div>
      ) : null}

      <form
        className="nisoo-sidechat-composer"
        onSubmit={(e) => {
          e.preventDefault();
          void sendSide();
        }}
      >
        <textarea
          ref={inputRef}
          rows={1}
          value={draft}
          onChange={(e) => setDraft(e.target.value)}
          onKeyDown={(e) => {
            if (e.nativeEvent.isComposing || e.keyCode === 229) return;
            if (e.key === 'Enter' && !e.shiftKey) {
              e.preventDefault();
              void sendSide();
            }
          }}
          placeholder={`顺着这句单独问问${personaName}…`}
          aria-label="支线追问输入"
        />
        {busy ? (
          <button type="button" className="nisoo-send-btn is-stop" onClick={stopSide} aria-label="停止支线生成">
            <Square size={12} fill="currentColor" />
          </button>
        ) : (
          <button
            type="submit"
            className="nisoo-send-btn"
            disabled={!draft.trim()}
            aria-label="发送支线追问"
          >
            <ArrowUp size={15} strokeWidth={2.3} />
          </button>
        )}
      </form>
    </aside>
  );
});
