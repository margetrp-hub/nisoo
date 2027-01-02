import {
  ArrowDown,
  ArrowUpRight,
  Camera,
  Check,
  Compass,
  Download,
  Globe,
  LoaderCircle,
  MessageCircle,
  Phone,
  Shirt,
  Sparkles,
  User,
  Volume2,
  Wand2,
  X,
} from 'lucide-react';
import { type ReactNode, type RefObject, memo, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { apiRequest, resolveMediaUrl } from '../../lib/api';
import { ChibiStateStageMedia, useStageVisibilityPaused } from '../stage/ChibiStateStageMedia';
import type { PresenceStateCode } from '../stage/avatarPackApi';
import { ExecutionReceiptCards, type ExecutionReceiptItem } from './ExecutionReceiptCards';
import { ChatMessageItem } from './ChatMessageItem';
import { VoiceCallStage } from './VoiceCallStage';
import {
  DEFAULT_HERO_POSTER_URL,
  getTimeGreeting,
  shouldShowTimestamp,
  type ChatCheckpointInfo,
} from './chatMessageHelpers';
import { buildChatTurns, turnDotsWindow } from './turnDots';
import type { ArtifactPreviewItem, ChatAttachment, ChatMessage, UsedMemoryRef } from './types';
import type { BridgeApprovalNotice } from './useCompanionEvents';
import type { ActiveVoiceSource } from './useVoiceCall';
import type { DayCycle, ExpressionEmotion } from './voiceSentenceEmotion';
import { WorkProgress } from './WorkProgress';

export type { ChatCheckpointInfo };

export const ChatMessageList = memo(function ChatMessageList({
  workProgress,
  trackedWorkId,
  onOpenTrackedWork,
  onDismissTrackedWork,
  messages,
  bubbleMode,
  sending,
  speakingMsgId,
  copiedMsgId,
  quickPrompts,
  personaName,
  personaAvatarUrl,
  personaAvatarVideoUrl,
  presenceState = 'idle',
  presenceAccent,
  presenceLabel,
  personaDescription,
  personaFirstMessage,
  moodLabel,
  callMode = false,
  speakingLevel,
  vadHint = '',
  activeEmotion = 'neutral',
  voiceSource = null,
  expressionItems,
  dayCycle = 'day',
  onToggleCallMode,
  onOpenWardrobe,
  onOpenSideChat,
  pendingApproval,
  approvingQuick = false,
  onQuickApprove,
  listBottomRef,
  onSendPrompt,
  onSpeakMessage,
  onCopyMessage,
  onRegenerateLast,
  onContinueInterrupted,
  onEditUserMessage,
  onRewindToMessage,
  checkpointsByMsgId,
  rewindingMsgId = '',
  onCreateWork,
  onQuoteMessage,
  onSaveToMemory,
  onSaveToSpace,
  onOpenSpaceDrawer,
  onOpenHomestead,
  onOpenQuickSetup,
  boardOpen = false,
  needsModelSetup = false,
  onScrollNearBottomChange,
  showJumpToLatest = false,
  hasUnreadBelow = false,
  onJumpToLatest,
  onPreviewArtifact,
  onSaveWebToKnowledge,
  onApplyAvatarAttachment,
  onRedrawAttachment,
  onSaveLookbookAttachment,
  onShareAvatar,
  onStartVoiceCall,
  receipts = [],
  onReceiptUpdated,
  onOpenMemoryDetail,
  onOpenBoard,
  onDirectChatEngine,
  onSelectPartner,
  onPartnersMutated,
  onOpenProjectDoc,
  onSaveToProjectDoc,
  handoffTargets,
  onHandoffMessage,
  hasPriorSessions = false,
  activeSessionTitle = '',
  directEngineLabel = '',
  hideEmptyHero = false,
}: {
  workProgress?: ReactNode;
  trackedWorkId?: string;
  onOpenTrackedWork?: () => void;
  onDismissTrackedWork?: () => void;
  messages: ChatMessage[];
  bubbleMode: boolean;
  sending: boolean;
  speakingMsgId: string;
  copiedMsgId: string;
  quickPrompts: string[];
  personaName?: string;
  personaAvatarUrl?: string;
  personaAvatarVideoUrl?: string;
  presenceState?: PresenceStateCode;
  presenceAccent?: string;
  presenceLabel?: string;
  personaDescription?: string;
  personaFirstMessage?: string;
  moodLabel?: string;
  callMode?: boolean;
  speakingLevel?: number;
  vadHint?: string;
  activeEmotion?: ExpressionEmotion;
  voiceSource?: ActiveVoiceSource;
  expressionItems?: Record<string, string>;
  dayCycle?: DayCycle;
  onToggleCallMode?: () => void;
  onOpenWardrobe?: () => void;
  onOpenSideChat?: (msg: ChatMessage) => void;
  pendingApproval?: BridgeApprovalNotice | null;
  approvingQuick?: boolean;
  onQuickApprove?: (allow: boolean) => Promise<void> | void;
  listBottomRef: RefObject<HTMLDivElement | null>;
  onSendPrompt: (prompt: string) => Promise<void> | void;
  onSpeakMessage: (msg: ChatMessage, opts?: { text?: string; personaId?: string; voiceId?: string }) => Promise<void> | void;
  onCopyMessage: (msg: ChatMessage) => void;
  onRegenerateLast: () => Promise<void> | void;
  onContinueInterrupted?: (msg: ChatMessage) => Promise<void> | void;
  onEditUserMessage?: (msg: ChatMessage) => void;
  onRewindToMessage?: (msg: ChatMessage, restoreFiles: boolean) => Promise<void> | void;
  checkpointsByMsgId?: ReadonlyMap<string, ChatCheckpointInfo>;
  rewindingMsgId?: string;
  onCreateWork?: (msg: ChatMessage) => void;
  onQuoteMessage?: (msg: ChatMessage) => void;
  onSaveToMemory?: (msg: ChatMessage) => Promise<boolean>;
  onSaveToSpace?: (msg: ChatMessage) => Promise<boolean>;
  onOpenSpaceDrawer?: () => void;
  onOpenHomestead?: () => void;
  onOpenQuickSetup?: () => void;
  boardOpen?: boolean;
  needsModelSetup?: boolean;
  onScrollNearBottomChange?: (nearBottom: boolean) => void;
  showJumpToLatest?: boolean;
  hasUnreadBelow?: boolean;
  onJumpToLatest?: () => void;
  onPreviewArtifact?: (item: ArtifactPreviewItem) => void;
  onSaveWebToKnowledge?: (url: string, msgId: string) => Promise<string | null>;
  onApplyAvatarAttachment?: (att: ChatAttachment, msg: ChatMessage) => Promise<void> | void;
  onRedrawAttachment?: (att: ChatAttachment, msg: ChatMessage, tweak: string) => Promise<void> | void;
  onSaveLookbookAttachment?: (att: ChatAttachment, msg: ChatMessage) => Promise<void> | void;
  onShareAvatar?: (focusMediaUrl?: string) => void;
  onStartVoiceCall?: () => void;
  receipts?: ExecutionReceiptItem[];
  onReceiptUpdated?: (updated: ExecutionReceiptItem) => void;
  onOpenMemoryDetail?: (mem: UsedMemoryRef) => void;
  onOpenBoard?: () => void;
  onDirectChatEngine?: (engineId: string) => void;
  onSelectPartner?: (personaId: string) => void;
  onPartnersMutated?: () => void;
  onOpenProjectDoc?: (projectId: string, docPath: string, projectName?: string) => void;
  onSaveToProjectDoc?: (msg: ChatMessage, docPath: string) => Promise<void> | void;
  handoffTargets?: ReadonlyArray<{ id: string; title: string; engineId?: string }>;
  onHandoffMessage?: (msg: ChatMessage, target: { targetSessionId?: string; openNewSession?: boolean; title?: string }) => Promise<void> | void;
  hasPriorSessions?: boolean;
  activeSessionTitle?: string;
  directEngineLabel?: string;
  hideEmptyHero?: boolean;
}) {
  const [savingId, setSavingId] = useState('');
  const [savedIds, setSavedIds] = useState<Record<string, boolean>>({});
  const [savingSpaceId, setSavingSpaceId] = useState('');
  const [savedSpaceIds, setSavedSpaceIds] = useState<Record<string, boolean>>({});
  const [savingWebId, setSavingWebId] = useState('');
  const [savedWebDocs, setSavedWebDocs] = useState<Record<string, string>>({});
  const [activeTurn, setActiveTurn] = useState(0);
  const turns = useMemo(() => buildChatTurns(messages), [messages]);
  const dotsWindow = useMemo(() => turnDotsWindow(turns.length, activeTurn), [turns.length, activeTurn]);

  useEffect(() => {
    if (turns.length > 0) {
      setActiveTurn(turns.length - 1);
    }
  }, [turns.length]);

  const jumpToTurn = useCallback((idx: number) => {
    const turn = turns[idx];
    if (!turn) return;
    setActiveTurn(idx);
    const el = containerRef.current?.querySelector(`[data-msg-id="${CSS.escape(turn.messageId)}"]`);
    if (el) {
      el.scrollIntoView({ behavior: 'smooth', block: 'start' });
    }
  }, [turns]);
  const [applyingAttKey, setApplyingAttKey] = useState('');
  const [heroVideoFailedUrl, setHeroVideoFailedUrl] = useState('');
  const [heroPosterFailed, setHeroPosterFailed] = useState(false);
  const [briefing, setBriefing] = useState<{
    greeting: string;
    summaryLine: string;
    pendingApprovals: number;
    runningWorks: number;
    activeWatchdogs: number;
    enabledMcpCount: number;
    readyHarnesses: string[];
    sshHosts: string[];
    actions: Array<{ id: string; label: string; hint?: string; prompt: string; kind: string; badge?: string }>;
  } | null>(null);
  const heroStageRef = useRef<HTMLDivElement | null>(null);
  const hasWorkProgress = Boolean(workProgress || trackedWorkId);
  const hasSessionActivity = messages.length > 0 || receipts.length > 0 || sending || hasWorkProgress;
  const heroVisible = !hasSessionActivity && !hideEmptyHero;

  useEffect(() => {
    if (!heroVisible || directEngineLabel) return;
    let cancelled = false;
    void apiRequest<{
      greeting: string;
      summaryLine: string;
      pendingApprovals: number;
      runningWorks: number;
      activeWatchdogs: number;
      enabledMcpCount: number;
      readyHarnesses: string[];
      sshHosts: string[];
      actions: Array<{ id: string; label: string; hint?: string; prompt: string; kind: string; badge?: string }>;
    }>('/api/v1/companion/proactive/briefing')
      .then((res) => {
        if (!cancelled && res && Array.isArray(res.actions)) {
          setBriefing(res);
        }
      })
      .catch(() => {
        // Keep graceful fallback when briefing endpoint is unavailable
      });
    return () => {
      cancelled = true;
    };
  }, [directEngineLabel, heroVisible, personaName]);
  const showOnboardingStarters =
    !needsModelSetup &&
    !hasPriorSessions &&
    !directEngineLabel &&
    (!activeSessionTitle || activeSessionTitle === '新对话' || activeSessionTitle === '日常陪伴');
  const heroMediaPaused = useStageVisibilityPaused(heroStageRef, false, heroVisible);

  const { receiptsByMsgId, trailingReceipts } = useMemo(() => {
    const byMsg = new Map<string, ExecutionReceiptItem[]>();
    const trailing: ExecutionReceiptItem[] = [];
    const aiMsgs = messages.filter((m) => m.role === 'assistant');
    for (const item of receipts) {
      const isTrace =
        (item.kind === 'command_receipt' && item.state !== 'unknown_after_crash') ||
        item.kind === 'diff_card';
      if (!isTrace || aiMsgs.length === 0) {
        trailing.push(item);
        continue;
      }
      const explicitId = typeof item.payload?.afterMessageId === 'string' ? item.payload.afterMessageId : '';
      let targetMsg = explicitId ? aiMsgs.find((m) => m.id === explicitId) : undefined;
      if (!targetMsg) {
        const ts = Date.parse(item.createdAt || '');
        if (Number.isFinite(ts)) {
          for (let i = aiMsgs.length - 1; i >= 0; i -= 1) {
            if (aiMsgs[i].createdAt <= ts + 60000) {
              targetMsg = aiMsgs[i];
              break;
            }
          }
        }
      }
      if (!targetMsg) targetMsg = aiMsgs[aiMsgs.length - 1];
      const bucket = byMsg.get(targetMsg.id) || [];
      bucket.push(item);
      byMsg.set(targetMsg.id, bucket);
    }
    return { receiptsByMsgId: byMsg, trailingReceipts: trailing };
  }, [messages, receipts]);

  useEffect(() => {
    setHeroVideoFailedUrl('');
  }, [personaAvatarVideoUrl]);

  useEffect(() => {
    setHeroPosterFailed(false);
  }, [personaAvatarUrl]);

  const activeHeroVideoUrl =
    personaAvatarVideoUrl && personaAvatarVideoUrl !== heroVideoFailedUrl ? personaAvatarVideoUrl : '';
  const activeHeroPosterUrl = (!heroPosterFailed && personaAvatarUrl) || DEFAULT_HERO_POSTER_URL;
  const [lightboxImage, setLightboxImage] = useState<{ src: string; label?: string } | null>(null);
  const lightboxDialogRef = useRef<HTMLDialogElement | null>(null);
  const containerRef = useRef<HTMLElement | null>(null);
  const scrollRafRef = useRef<number>(0);
  const lastNearBottomRef = useRef<boolean | null>(null);
  const savingIdRef = useRef('');
  const savedIdsRef = useRef<Record<string, boolean>>({});
  const savingSpaceIdRef = useRef('');
  const savedSpaceIdsRef = useRef<Record<string, boolean>>({});
  const savingWebIdRef = useRef('');
  const applyingAttKeyRef = useRef('');
  savingIdRef.current = savingId;
  savedIdsRef.current = savedIds;
  savingSpaceIdRef.current = savingSpaceId;
  savedSpaceIdsRef.current = savedSpaceIds;
  savingWebIdRef.current = savingWebId;
  applyingAttKeyRef.current = applyingAttKey;

  useEffect(() => {
    const dialog = lightboxDialogRef.current;
    if (!dialog) return;
    if (lightboxImage) {
      if (!dialog.open) dialog.showModal();
    } else if (dialog.open) {
      dialog.close();
    }
  }, [lightboxImage]);

  useEffect(() => {
    const dialog = lightboxDialogRef.current;
    if (!dialog) return;
    const onClose = () => setLightboxImage(null);
    let pressedOutside = false;
    const isOutside = (ev: PointerEvent) => {
      const sheet = dialog.firstElementChild;
      if (!sheet) return false;
      const r = sheet.getBoundingClientRect();
      return ev.clientX < r.left || ev.clientX > r.right || ev.clientY < r.top || ev.clientY > r.bottom;
    };
    const onDown = (ev: PointerEvent) => {
      pressedOutside = isOutside(ev);
    };
    const onUp = (ev: PointerEvent) => {
      if (pressedOutside && isOutside(ev) && dialog.open) dialog.close();
      pressedOutside = false;
    };
    dialog.addEventListener('close', onClose);
    dialog.addEventListener('pointerdown', onDown);
    dialog.addEventListener('pointerup', onUp);
    return () => {
      dialog.removeEventListener('close', onClose);
      dialog.removeEventListener('pointerdown', onDown);
      dialog.removeEventListener('pointerup', onUp);
    };
  }, []);

  const handlePreviewImage = useCallback((src: string, label?: string) => {
    if (src) setLightboxImage({ src, label });
  }, []);

  useEffect(() => () => {
    if (scrollRafRef.current) {
      window.cancelAnimationFrame(scrollRafRef.current);
      scrollRafRef.current = 0;
    }
  }, []);

  const handleScroll = useCallback(() => {
    if (!onScrollNearBottomChange || scrollRafRef.current) return;
    scrollRafRef.current = window.requestAnimationFrame(() => {
      scrollRafRef.current = 0;
      const el = containerRef.current;
      if (!el) return;
      const nearBottom = el.scrollHeight - el.scrollTop - el.clientHeight <= 80;
      if (lastNearBottomRef.current !== nearBottom) {
        lastNearBottomRef.current = nearBottom;
        onScrollNearBottomChange(nearBottom);
      }
    });
  }, [onScrollNearBottomChange]);

  const handleRemember = useCallback((msg: ChatMessage) => {
    if (!onSaveToMemory || savingIdRef.current === msg.id || savedIdsRef.current[msg.id]) return;
    setSavingId(msg.id);
    void onSaveToMemory(msg)
      .then((ok) => {
        if (ok) {
          setSavedIds((prev) => ({ ...prev, [msg.id]: true }));
        }
      })
      .finally(() => {
        setSavingId('');
      });
  }, [onSaveToMemory]);

  const handleSaveSpace = useCallback((msg: ChatMessage) => {
    if (!onSaveToSpace || savingSpaceIdRef.current === msg.id || savedSpaceIdsRef.current[msg.id]) return;
    setSavingSpaceId(msg.id);
    void onSaveToSpace(msg)
      .then((ok) => {
        if (ok) {
          setSavedSpaceIds((prev) => ({ ...prev, [msg.id]: true }));
        }
      })
      .finally(() => {
        setSavingSpaceId('');
      });
  }, [onSaveToSpace]);

  const handleSaveWeb = useCallback((url: string, msgId: string) => {
    if (!onSaveWebToKnowledge || savingWebIdRef.current === msgId) return;
    setSavingWebId(msgId);
    void onSaveWebToKnowledge(url, msgId)
      .then((docId) => {
        if (docId) {
          setSavedWebDocs((prev) => ({ ...prev, [msgId]: docId }));
        }
      })
      .finally(() => {
        setSavingWebId('');
      });
  }, [onSaveWebToKnowledge]);

  const handleApplyAttachment = useCallback((att: ChatAttachment, msg: ChatMessage, attKey: string) => {
    if (!onApplyAvatarAttachment || applyingAttKeyRef.current === attKey) return;
    setApplyingAttKey(attKey);
    void Promise.resolve(onApplyAvatarAttachment(att, msg)).finally(() => {
      setApplyingAttKey((cur) => (cur === attKey ? '' : cur));
    });
  }, [onApplyAvatarAttachment]);

  return (
    <main
      ref={containerRef}
      className="assistant-chat-messages"
      aria-live="polite"
      onScroll={handleScroll}
    >
      <div className="assistant-chat-stream">
        {callMode ? (
          <VoiceCallStage
            activeHeroVideoUrl={activeHeroVideoUrl}
            activeHeroPosterUrl={activeHeroPosterUrl}
            personaName={personaName}
            speakingLevelProp={speakingLevel}
            vadHint={vadHint}
            sending={sending}
            activeEmotion={activeEmotion}
            voiceSource={voiceSource}
            expressionItems={expressionItems}
            dayCycle={dayCycle}
            onToggleCallMode={onToggleCallMode}
          />
        ) : null}

        {heroVisible ? (
          <section className={`assistant-chat-empty is-meta-hero nisoo-chat-stage-shell is-time-${dayCycle}`}>
            <div ref={heroStageRef} className="nisoo-empty-avatar-wrap" data-presence={presenceState}>
              <button
                type="button"
                className={`nisoo-empty-avatar${activeHeroVideoUrl ? ' is-video' : ''}`}
                onClick={onOpenWardrobe}
                disabled={!onOpenWardrobe}
                title={onOpenWardrobe ? `${personaName || '伙伴'} · 点击更换 2.5D 外观` : `${personaName || '伙伴'} 外观`}
                aria-label={`${personaName || '伙伴'} 外观${presenceLabel ? `（${presenceLabel}）` : ''}`}
              >
                {activeHeroVideoUrl ? (
                  <ChibiStateStageMedia
                    url={activeHeroVideoUrl}
                    forceVideo
                    paused={heroMediaPaused}
                    mediaClassName="nisoo-empty-avatar-video"
                    alt={`${personaName || '伙伴'} 外观`}
                    onMediaError={(bad) => setHeroVideoFailedUrl(bad)}
                  />
                ) : (
                  <img
                    src={activeHeroPosterUrl}
                    alt={`${personaName || '伙伴'} 外观`}
                    decoding="async"
                    onError={() => setHeroPosterFailed(true)}
                  />
                )}
              </button>
              <span
                className="nisoo-empty-presence-dot"
                style={{ backgroundColor: presenceAccent || '#22c55e' }}
                title={presenceLabel || moodLabel || '在线'}
                aria-hidden="true"
              />
            </div>

            <div className="nisoo-hero-presence-pill">
              <span className="nisoo-hero-presence-dot" style={{ backgroundColor: directEngineLabel ? '#64748b' : (presenceAccent || '#22c55e') }} />
              <span>
                {directEngineLabel
                  ? `1 对 1 直连 · ${directEngineLabel}`
                  : `${personaName || '伙伴'} · ${moodLabel || presenceLabel || '在线'}`}
              </span>
            </div>

            <h2>{directEngineLabel ? `${directEngineLabel} 会话` : (briefing?.greeting || getTimeGreeting(personaName))}</h2>

            {!directEngineLabel && briefing ? (
              <div className="nisoo-proactive-briefing" aria-label="伙伴主动简报">
                <div className="nisoo-pb-head">
                  <span className="nisoo-pb-pulse" aria-hidden="true" />
                  <p className="nisoo-pb-summary">{briefing.summaryLine}</p>
                </div>
                <div className="nisoo-pb-stats">
                  {briefing.sshHosts.length > 0 ? (
                    <span className="nisoo-pb-chip is-accent">SSH 主机 · {briefing.sshHosts.length}</span>
                  ) : null}
                  {briefing.readyHarnesses.length > 0 ? (
                    <span className="nisoo-pb-chip is-ok">本机工具 · {briefing.readyHarnesses.slice(0, 3).join(' / ')}</span>
                  ) : null}
                  <span className={`nisoo-pb-chip${briefing.pendingApprovals > 0 ? ' is-warn' : ''}`}>
                    待拍板 · {briefing.pendingApprovals}
                  </span>
                  <span className="nisoo-pb-chip">后台值守 · {briefing.activeWatchdogs}</span>
                </div>
                {briefing.actions.length > 0 ? (
                  <div className="nisoo-pb-actions" aria-label="主动一键动作">
                    {briefing.actions.map((act, idx) => (
                      <button
                        key={act.id}
                        type="button"
                        className={`nisoo-pb-action-card${act.kind === 'primary' ? ' is-primary' : ''}`}
                        style={{ '--stagger': idx } as React.CSSProperties}
                        onClick={() => void onSendPrompt(act.prompt)}
                      >
                        <span className="nisoo-pb-action-top">
                          <strong>{act.label}</strong>
                          {act.badge ? <span className="nisoo-pb-action-badge">{act.badge}</span> : null}
                        </span>
                        {act.hint ? <small>{act.hint}</small> : null}
                      </button>
                    ))}
                  </div>
                ) : null}
              </div>
            ) : (!hasPriorSessions || directEngineLabel) ? (
              <p className="nisoo-hero-opener-bubble">
                {directEngineLabel
                  ? '直接执行，结果留在当前会话与本地项目中。'
                  : (personaFirstMessage?.trim() || personaDescription?.trim() || '直接说需求，或用 @ 点名外部引擎与伙伴协作。')}
              </p>
            ) : null}

            {needsModelSetup ? (
              <div className="nisoo-suggestion-pills" aria-label="快速开始" style={{ marginBottom: 4 }}>
                {onOpenQuickSetup ? (
                  <button
                    type="button"
                    className="nisoo-suggestion-pill is-primary-starter"
                    onClick={onOpenQuickSetup}
                  >
                    <Sparkles size={13} strokeWidth={2} className="nisoo-suggestion-icon" aria-hidden="true" />
                    <span>30 秒连接模型开聊</span>
                  </button>
                ) : null}
                <button
                  type="button"
                  className="nisoo-suggestion-pill"
                  onClick={() =>
                    void onSpeakMessage(
                      {
                        id: 'nisoo-greeting-preview',
                        role: 'assistant',
                        text: personaFirstMessage?.trim() || `嗨，我是${personaName || '伙伴'}，随时开始。`,
                        createdAt: Date.now(),
                      },
                      {
                        text: personaFirstMessage?.trim() || `嗨，我是${personaName || '伙伴'}，随时开始。`,
                      },
                    )
                  }
                >
                  <Volume2 size={13} strokeWidth={2} className="nisoo-suggestion-icon" aria-hidden="true" />
                  <span>听{personaName || '伙伴'}打个招呼</span>
                </button>
              </div>
            ) : null}

            {showOnboardingStarters && !briefing && (
              <div className="nisoo-starter-grid" aria-label="快速起手">
                {quickPrompts.slice(0, 3).map((prompt, idx) => {
                  const StarterIcon = idx === 0 ? MessageCircle : idx === 1 ? Globe : Compass;
                  const starterTag = idx === 0 ? '直接聊 · 记住偏好' : idx === 1 ? '理素材 · 先出结构' : '派后台 · 看审批看板';
                  return (
                    <button
                      key={prompt}
                      type="button"
                      className="nisoo-starter-card"
                      style={{ '--stagger': idx } as React.CSSProperties}
                      onClick={() => void onSendPrompt(prompt)}
                    >
                      <span className="nisoo-starter-tag">
                        <span className="nisoo-starter-tag-left">
                          <StarterIcon size={12} strokeWidth={1.9} aria-hidden="true" />
                          <span>{starterTag}</span>
                        </span>
                        <ArrowUpRight size={12} strokeWidth={1.9} className="nisoo-starter-arrow" aria-hidden="true" />
                      </span>
                      <span className="nisoo-starter-text">{prompt}</span>
                    </button>
                  );
                })}
              </div>
            )}
          </section>
        ) : (
          messages.map((msg, idx) => {
            const prevSame = idx > 0 && messages[idx - 1].role === msg.role && !shouldShowTimestamp(messages, idx);
            const nextSame = idx < messages.length - 1 && messages[idx + 1].role === msg.role && !shouldShowTimestamp(messages, idx + 1);
            const groupPos: 'single' | 'first' | 'middle' | 'last' =
              prevSame && nextSame ? 'middle' : prevSame ? 'last' : nextSame ? 'first' : 'single';
            const isLast = idx === messages.length - 1;
            return (
              <ChatMessageItem
                key={msg.id}
                msg={msg}
                bubbleMode={bubbleMode}
                groupPos={groupPos}
                personaName={personaName}
                personaAvatarUrl={!heroPosterFailed && personaAvatarUrl ? personaAvatarUrl : ''}
                isLastMessage={isLast}
                canRegenerate={msg.role === 'assistant' && isLast && !sending}
                showTime={shouldShowTimestamp(messages, idx)}
                isSpeaking={speakingMsgId === msg.id}
                isCopied={copiedMsgId === msg.id}
                isSavingMemory={savingId === msg.id}
                isSavedMemory={Boolean(savedIds[msg.id])}
                isSavingSpace={savingSpaceId === msg.id}
                isSavedSpace={Boolean(savedSpaceIds[msg.id])}
                isSavingWeb={savingWebId === msg.id}
                savedWebDocId={savedWebDocs[msg.id]}
                applyingAttKey={applyingAttKey.startsWith(`${msg.id}:`) ? applyingAttKey : ''}
                onSpeakMessage={onSpeakMessage}
                onCopyMessage={onCopyMessage}
                onRegenerateLast={onRegenerateLast}
                onContinueInterrupted={onContinueInterrupted}
                onEditUserMessage={onEditUserMessage}
                onRewindToMessage={!sending && onRewindToMessage ? onRewindToMessage : undefined}
                checkpointInfo={checkpointsByMsgId?.get(msg.id)}
                rewindingThisMsg={rewindingMsgId === msg.id}
                onCreateWork={onCreateWork}
                onQuoteMessage={onQuoteMessage}
                onOpenSideChat={onOpenSideChat}
                onPreviewImage={handlePreviewImage}
                onRemember={onSaveToMemory ? handleRemember : undefined}
                onSaveSpace={onSaveToSpace ? handleSaveSpace : undefined}
                onOpenSpaceDrawer={onOpenSpaceDrawer}
                onPreviewArtifact={onPreviewArtifact}
                onSaveWeb={onSaveWebToKnowledge ? handleSaveWeb : undefined}
                onApplyAttachment={onApplyAvatarAttachment ? handleApplyAttachment : undefined}
                onRedrawAttachment={onRedrawAttachment}
                onSaveLookbookAttachment={onSaveLookbookAttachment}
                onShareAvatar={onShareAvatar}
                onStartVoiceCall={onStartVoiceCall}
                onOpenMemoryDetail={onOpenMemoryDetail}
                onOpenBoard={onOpenBoard}
                onDirectChatEngine={onDirectChatEngine}
                onSelectPartner={onSelectPartner}
                onPartnersMutated={onPartnersMutated}
                onOpenProjectDoc={onOpenProjectDoc}
                onSaveToProjectDoc={onSaveToProjectDoc}
                handoffTargets={handoffTargets}
                onHandoffMessage={onHandoffMessage}
                anchoredReceipts={receiptsByMsgId.get(msg.id)}
                onReceiptUpdated={onReceiptUpdated}
                onDecisionSubmitted={(prompt) => void onSendPrompt(prompt)}
              />
            );
          })
        )}
        {workProgress ??
          (trackedWorkId && onOpenTrackedWork && onDismissTrackedWork ? (
            <WorkProgress
              key={trackedWorkId}
              id={trackedWorkId}
              expanded={!messages.length}
              onOpen={onOpenTrackedWork}
              onDismiss={onDismissTrackedWork}
            />
          ) : null)}
        {trailingReceipts.length > 0 ? (
          <ExecutionReceiptCards
            items={trailingReceipts}
            onUpdated={onReceiptUpdated}
            onOpenBoard={onOpenBoard}
            onDirectChatEngine={onDirectChatEngine}
            onSelectPartner={onSelectPartner}
            onPartnersMutated={onPartnersMutated}
            onOpenProjectDoc={onOpenProjectDoc}
            onDecisionSubmitted={(prompt) => void onSendPrompt(prompt)}
            boardOpen={boardOpen}
          />
        ) : null}
        {pendingApproval && onQuickApprove ? (
          <div className="nisoo-msg-group">
            <article className="nisoo-inline-approval-card is-pending" aria-label="待确认执行卡片">
              <div className="nisoo-ia-head">
                <span className="nisoo-ia-eyebrow">
                  <i className="nisoo-dot is-amber" aria-hidden="true" />
                  <span>待确认</span>
                </span>
                <strong className="nisoo-ia-title">{pendingApproval.title}</strong>
              </div>
              <p className="nisoo-ia-desc">
                {pendingApproval.text || '对外发送或敏感操作一律等你点头。也可以点右屏窄条，在待确认列表里逐条批。'}
              </p>
              <div className="nisoo-ia-actions">
                <button
                  type="button"
                  className="nisoo-btn-amber"
                  disabled={approvingQuick}
                  onClick={() => void onQuickApprove(true)}
                >
                  {approvingQuick ? '处理中…' : '批准执行'}
                </button>
                <button
                  type="button"
                  className="nisoo-btn-soft"
                  disabled={approvingQuick}
                  onClick={() => void onQuickApprove(false)}
                >
                  退回
                </button>
                {onOpenBoard ? (
                  <button type="button" className="nisoo-btn-soft" onClick={onOpenBoard}>
                    看派单链路
                  </button>
                ) : null}
              </div>
            </article>
          </div>
        ) : null}
        <div ref={listBottomRef} className="nisoo-list-bottom-sentinel" aria-hidden="true" />
      </div>

      {turns.length >= 2 ? (
        <nav
          className="nisoo-turn-dots"
          aria-label="对话轮次定位"
          onKeyDown={(e) => {
            if (e.key === 'ArrowDown') {
              e.preventDefault();
              jumpToTurn(Math.min(turns.length - 1, activeTurn + 1));
            } else if (e.key === 'ArrowUp') {
              e.preventDefault();
              jumpToTurn(Math.max(0, activeTurn - 1));
            } else if (e.key === 'Home') {
              e.preventDefault();
              jumpToTurn(0);
            } else if (e.key === 'End') {
              e.preventDefault();
              jumpToTurn(turns.length - 1);
            }
          }}
        >
          {dotsWindow.start > 0 ? <span className="nisoo-turn-dots-more" aria-hidden="true">⋯</span> : null}
          {turns.slice(dotsWindow.start, dotsWindow.end).map((turn) => {
            const isCurrent = turn.index === activeTurn;
            return (
              <button
                key={turn.messageId}
                type="button"
                className={`nisoo-turn-dot${isCurrent ? ' is-active' : ''}`}
                aria-current={isCurrent ? 'step' : undefined}
                aria-label={`第 ${turn.index + 1} 轮：${turn.summary}`}
                title={`第 ${turn.index + 1} 轮 · ${turn.summary}`}
                onClick={() => jumpToTurn(turn.index)}
              >
                <span className="nisoo-turn-dot-tip" aria-hidden="true">{turn.summary}</span>
              </button>
            );
          })}
          {dotsWindow.end < turns.length ? <span className="nisoo-turn-dots-more" aria-hidden="true">⋯</span> : null}
        </nav>
      ) : null}

      {showJumpToLatest && onJumpToLatest ? (
        <button
          type="button"
          className={`assistant-jump-latest-btn${hasUnreadBelow ? ' has-unread' : ''}`}
          onClick={onJumpToLatest}
          title="回到底部查看最新回复"
        >
          {hasUnreadBelow ? <span className="nisoo-jump-unread-dot" aria-hidden="true" /> : null}
          <ArrowDown size={13} /> {hasUnreadBelow ? '有新回复' : '回到底部'}
        </button>
      ) : null}

      <dialog ref={lightboxDialogRef} className="nisoo-lightbox-dialog" aria-label="图片大图预览">
        {lightboxImage ? (
          <div className="nisoo-lightbox-sheet">
            <div className="nisoo-lightbox-bar">
              <span className="nisoo-lightbox-title">{lightboxImage.label || '图片预览'}</span>
              <div className="nisoo-lightbox-ops">
                <a
                  href={lightboxImage.src}
                  download={lightboxImage.label ? `${lightboxImage.label.replace(/[\\/:*?"<>|]/g, '_')}.png` : 'image.png'}
                  target="_blank"
                  rel="noopener noreferrer"
                  className="nisoo-lightbox-action"
                >
                  <Download size={14} /> 保存原图
                </a>
                <button
                  type="button"
                  className="nisoo-icon-circle-sm"
                  onClick={() => setLightboxImage(null)}
                  aria-label="关闭预览"
                  autoFocus
                >
                  <X size={16} />
                </button>
              </div>
            </div>
            <div className="nisoo-lightbox-stage">
              <img src={lightboxImage.src} alt={lightboxImage.label || '高清原图'} />
            </div>
          </div>
        ) : null}
      </dialog>
    </main>
  );
});
