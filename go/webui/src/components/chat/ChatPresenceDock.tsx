import { ChevronDown } from 'lucide-react';
import { lazy, memo, Suspense, useEffect, useRef, useState } from 'react';
import { resolveMediaUrl } from '../../lib/api';

const PresenceCharacterStage = lazy(() =>
  import('../stage/PresenceCharacterStage').then((m) => ({ default: m.PresenceCharacterStage })),
);

export type PresenceBubble = {
  /** 唯一键：新消息换键即重新冒泡 */
  key: string;
  title?: string;
  text: string;
  /** 状态句（处理中）常驻到状态结束；主动消息几秒后自动淡出 */
  sticky?: boolean;
};

const COLLAPSED_KEY = 'nisoo:chat-presence-collapsed:v1';
const BUBBLE_LIFETIME_MS = 7000;

function loadCollapsed(): boolean {
  try {
    return window.localStorage.getItem(COLLAPSED_KEY) === '1';
  } catch {
    return false;
  }
}

/**
 * 聊天页「她在场」增量：小尺寸无框悬浮的她 + 嘴边气泡。
 * 复用沉浸舞台的 PresenceCharacterStage（资产按角色走 Live2D/3D/状态媒体/内置 rig，
 * 自选角色无资产时落内置 rig 兜底），不新造形象、无形态选择器、无卡片框。
 * 舞台 chunk 与角色资产在浏览器空闲时才挂载，聊天首屏不为她付重型代价；
 * 挂载前用已加载的头像图占位。
 */
export const ChatPresenceDock = memo(function ChatPresenceDock({
  personaId,
  personaName,
  moodLabel,
  moodCode,
  isSpeaking,
  isListening,
  statusText,
  sending,
  hasPendingApproval,
  fallbackVideoUrl,
  fallbackImageUrl,
  bubble,
  onBubbleDismiss,
  compactViewport = false,
}: {
  personaId: string;
  personaName: string;
  moodLabel: string;
  moodCode?: string;
  isSpeaking: boolean;
  isListening?: boolean;
  statusText?: string;
  sending?: boolean;
  hasPendingApproval?: boolean;
  fallbackVideoUrl?: string;
  fallbackImageUrl?: string;
  bubble: PresenceBubble | null;
  onBubbleDismiss?: () => void;
  compactViewport?: boolean;
}) {
  const [collapsed, setCollapsed] = useState<boolean>(loadCollapsed);
  const [stageMounted, setStageMounted] = useState(false);
  const [bubbleVisible, setBubbleVisible] = useState(false);
  const [posterFailed, setPosterFailed] = useState(false);
  const dismissRef = useRef(onBubbleDismiss);
  dismissRef.current = onBubbleDismiss;

  // 空闲挂载舞台：首屏先把对话画出来，她随后淡入
  useEffect(() => {
    if (collapsed) return;
    let idleId = 0;
    let timerId = 0;
    const mount = () => setStageMounted(true);
    if (typeof window.requestIdleCallback === 'function') {
      idleId = window.requestIdleCallback(mount, { timeout: 1200 });
    } else {
      timerId = window.setTimeout(mount, 450);
    }
    return () => {
      if (idleId) window.cancelIdleCallback?.(idleId);
      if (timerId) window.clearTimeout(timerId);
    };
  }, [collapsed]);

  useEffect(() => {
    setPosterFailed(false);
  }, [fallbackImageUrl, personaId]);

  const bubbleKey = bubble?.key || '';
  const bubbleSticky = Boolean(bubble?.sticky);
  useEffect(() => {
    if (!bubbleKey) {
      setBubbleVisible(false);
      return;
    }
    setBubbleVisible(true);
    if (bubbleSticky) return;
    const fadeTimer = window.setTimeout(() => setBubbleVisible(false), BUBBLE_LIFETIME_MS);
    const dismissTimer = window.setTimeout(() => dismissRef.current?.(), BUBBLE_LIFETIME_MS + 450);
    return () => {
      window.clearTimeout(fadeTimer);
      window.clearTimeout(dismissTimer);
    };
  }, [bubbleKey, bubbleSticky]);

  const toggleCollapsed = (next: boolean) => {
    setCollapsed(next);
    try {
      window.localStorage.setItem(COLLAPSED_KEY, next ? '1' : '0');
    } catch {
      // 忽略存储写入错误
    }
  };

  const posterUrl = fallbackImageUrl && !posterFailed ? resolveMediaUrl(fallbackImageUrl) : '';
  const bubbleNode =
    bubble && bubbleVisible ? (
      <div className="nisoo-presence-bubble" role="status" aria-live="polite">
        {bubble.title ? <strong>{bubble.title}</strong> : null}
        <p>{bubble.text}</p>
      </div>
    ) : null;

  if (collapsed) {
    return (
      <div className="nisoo-presence-dock is-collapsed">
        {bubbleNode}
        <button
          type="button"
          className="nisoo-presence-mini-avatar"
          onClick={() => toggleCollapsed(false)}
          title={`让${personaName || '她'}回来陪聊`}
          aria-label={`展开${personaName || '角色'}在场形象`}
        >
          {posterUrl ? (
            <img src={posterUrl} alt="" decoding="async" onError={() => setPosterFailed(true)} />
          ) : (
            <span aria-hidden="true">{(personaName || '她').slice(0, 1)}</span>
          )}
          {bubbleVisible ? <i className="nisoo-presence-mini-dot" aria-hidden="true" /> : null}
        </button>
      </div>
    );
  }

  return (
    <div className="nisoo-presence-dock" aria-label={`${personaName || '角色'}在场`}>
      {bubbleNode}
      <div className="nisoo-presence-stage-slot">
        {stageMounted ? (
          <Suspense
            fallback={
              posterUrl ? (
                <img className="nisoo-presence-poster" src={posterUrl} alt="" decoding="async" />
              ) : (
                <span className="nisoo-presence-poster is-initial" aria-hidden="true">
                  {(personaName || '她').slice(0, 1)}
                </span>
              )
            }
          >
            <PresenceCharacterStage
              personaId={personaId}
              personaName={personaName}
              moodLabel={moodLabel}
              moodCode={moodCode}
              isSpeaking={isSpeaking}
              isListening={isListening}
              statusText={statusText}
              sending={sending}
              hasPendingApproval={hasPendingApproval}
              fallbackVideoUrl={fallbackVideoUrl}
              fallbackImageUrl={fallbackImageUrl}
              compact
              draggableResizable
              defaultSize={compactViewport ? 120 : 210}
              minSize={104}
              maxSize={compactViewport ? 160 : 340}
              persistKey="nisoo:chat-presence-box:v3"
              floatingHint="按住拖动 · 双击复位 · 悬停可调整大小"
            />
          </Suspense>
        ) : posterUrl ? (
          <img
            className="nisoo-presence-poster"
            src={posterUrl}
            alt=""
            decoding="async"
            onError={() => setPosterFailed(true)}
          />
        ) : (
          <span className="nisoo-presence-poster is-initial" aria-hidden="true">
            {(personaName || '她').slice(0, 1)}
          </span>
        )}
        <button
          type="button"
          className="nisoo-presence-collapse-btn"
          onClick={() => toggleCollapsed(true)}
          title="收起为小头像"
          aria-label={`收起${personaName || '角色'}在场形象`}
        >
          <ChevronDown size={13} />
        </button>
      </div>
    </div>
  );
});
