import { UiApprovalCard } from '@ai-design-system/react';
import {
  ArrowDown,
  BookmarkPlus,
  Camera,
  Check,
  Compass,
  Copy,
  Download,
  GitBranch,
  Globe,
  MessageCircle,
  Paperclip,
  Pencil,
  Phone,
  PhoneOff,
  Quote,
  RotateCcw,
  Share,
  Sparkles,
  Square,
  User,
  Volume2,
  X,
  ZoomIn,
} from 'lucide-react';
import { type ReactNode, type RefObject, memo, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { resolveMediaUrl } from '../../lib/api';
import { MarkdownText } from '../MarkdownText';
import { ChibiStateStageMedia, useStageVisibilityPaused } from '../stage/ChibiStateStageMedia';
import type { PresenceStateCode } from '../stage/avatarPackApi';
import { ExecutionReceiptCards, type ExecutionReceiptItem } from './ExecutionReceiptCards';
import { useSpeakingLevel } from './speakingLevelStore';
import type { ArtifactPreviewItem, ChatAttachment, ChatMessage, UsedMemoryRef } from './types';
import type { BridgeApprovalNotice } from './useCompanionEvents';
import { WorkProgress } from './WorkProgress';
import { buildChatTurns, turnDotsWindow } from './turnDots';

const DEFAULT_HERO_POSTER_URL = '/avatars/default-poster.jpg';
const BUBBLE_TIME_FMT = new Intl.DateTimeFormat('zh-CN', {
  hour: 'numeric',
  minute: '2-digit',
  hour12: false,
});

function stripMoodTag(text: string): string {
  return text
    .replace(/\s*(?:\[(?:thought|inner|心声)\s*[:：]\s*[^\]]+?\]|【(?:心声|内心独白|悄悄想)\s*[:：]\s*[^】]+?】)\s*/gi, ' ')
    .replace(/\s*\[mood:(happy|shy|pout|surprised|sleepy|calm)\]\s*/gi, ' ')
    // Also strip incomplete/unclosed control tags while SSE streaming is still receiving tokens.
    .replace(/\s*(?:\[(?:thought|inner|心声|mood)\s*[:：]?[^\]]*|【(?:心声|内心独白|悄悄想)\s*[:：]?[^】]*)$/gi, '')
    .trim();
}

function getTimeGreeting(personaName?: string): string {
  const hour = new Date().getHours();
  const name = personaName || '阿栖';
  if (hour < 6) return `夜深了，${name}还亮着灯陪你呢`;
  if (hour < 11) return `早安，醒了没？${name}已经上线啦`;
  if (hour < 14) return `午安，忙了一上午，先歇两分钟吧`;
  if (hour < 19) return `下午好，${name}就在手边，随时喊我`;
  return `晚上好，今天过得怎么样？跟我说说`;
}

function formatBubbleTime(ts: number): string {
  if (!ts) return '';
  const dt = new Date(ts);
  if (Number.isNaN(dt.getTime())) return '';
  return BUBBLE_TIME_FMT.format(dt);
}

function shouldShowTimestamp(messages: ChatMessage[], idx: number): boolean {
  const cur = messages[idx];
  if (!cur?.createdAt) return false;
  if (idx === 0) return true;
  const prev = messages[idx - 1];
  if (!prev?.createdAt) return true;
  return cur.createdAt - prev.createdAt >= 5 * 60 * 1000;
}

const VoiceCallStage = memo(function VoiceCallStage({
  activeHeroVideoUrl,
  activeHeroPosterUrl,
  personaName,
  speakingLevelProp,
  vadHint,
  sending,
  onToggleCallMode,
}: {
  activeHeroVideoUrl: string;
  activeHeroPosterUrl: string;
  personaName?: string;
  speakingLevelProp?: number;
  vadHint: string;
  sending: boolean;
  onToggleCallMode?: () => void;
}) {
  const stageRef = useRef<HTMLElement | null>(null);
  const paused = useStageVisibilityPaused(stageRef);
  const storeLevel = useSpeakingLevel(speakingLevelProp === undefined);
  const speakingLevel = speakingLevelProp ?? storeLevel;

  return (
    <section ref={stageRef} className="muse-voice-call-stage" aria-label="实时语音通话中">
      <div
        className="muse-voice-call-orb"
        style={{ '--voice-pulse': (1 + Math.min(0.24, speakingLevel * 0.35)).toFixed(3) } as React.CSSProperties}
      >
        <span className="muse-voice-call-ring" aria-hidden="true" />
        <div className="muse-voice-call-media">
          {activeHeroVideoUrl ? (
            <ChibiStateStageMedia
              url={activeHeroVideoUrl}
              forceVideo
              paused={paused}
              mediaClassName="muse-empty-avatar-video"
              alt={`${personaName || '阿栖'} 实时语音形象`}
            />
          ) : (
            <img src={activeHeroPosterUrl} alt={personaName || '阿栖'} />
          )}
        </div>
      </div>
      <div className="muse-voice-call-meta">
        <div className="muse-voice-call-status">
          <span className="muse-voice-live-dot" aria-hidden="true" />
          <strong>{personaName || '阿栖'} · 全双工通话中</strong>
        </div>
        <p>{vadHint || (sending ? '正在组织回复并合成声线…' : '正在聆听你说话，说完自动回应')}</p>
      </div>
      {onToggleCallMode ? (
        <button
          type="button"
          className="muse-voice-hangup-btn"
          onClick={onToggleCallMode}
          title="挂断实时语音通话"
          aria-label="挂断语音通话"
        >
          <PhoneOff size={16} /> 挂断
        </button>
      ) : null}
    </section>
  );
});

const ChatMessageItem = memo(function ChatMessageItem({
  msg,
  bubbleMode,
  groupPos,
  personaName,
  personaAvatarUrl,
  isLastMessage,
  canRegenerate,
  showTime,
  isSpeaking,
  isCopied,
  isSavingMemory,
  isSavedMemory,
  isSavingSpace,
  isSavedSpace,
  isSavingWeb,
  savedWebDocId,
  applyingAttKey,
  onSpeakMessage,
  onCopyMessage,
  onRegenerateLast,
  onEditUserMessage,
  onCreateWork,
  onQuoteMessage,
  onOpenSideChat,
  onPreviewImage,
  onRemember,
  onSaveSpace,
  onOpenSpaceDrawer,
  onPreviewArtifact,
  onSaveWeb,
  onApplyAttachment,
  onShareAvatar,
  onStartVoiceCall,
  onOpenMemoryDetail,
  turnAnchorIndex,
}: {
  msg: ChatMessage;
  turnAnchorIndex?: number;
  bubbleMode: boolean;
  groupPos: 'single' | 'first' | 'middle' | 'last';
  personaName?: string;
  personaAvatarUrl?: string;
  isLastMessage: boolean;
  canRegenerate: boolean;
  showTime: boolean;
  isSpeaking: boolean;
  isCopied: boolean;
  isSavingMemory: boolean;
  isSavedMemory: boolean;
  isSavingSpace: boolean;
  isSavedSpace: boolean;
  isSavingWeb: boolean;
  savedWebDocId?: string;
  applyingAttKey: string;
  onSpeakMessage: (msg: ChatMessage, opts?: { text?: string; personaId?: string; voiceId?: string }) => Promise<void> | void;
  onCopyMessage: (msg: ChatMessage) => void;
  onRegenerateLast: () => Promise<void> | void;
  onEditUserMessage?: (msg: ChatMessage) => void;
  onCreateWork?: (msg: ChatMessage) => void;
  onQuoteMessage?: (msg: ChatMessage) => void;
  onOpenSideChat?: (msg: ChatMessage) => void;
  onPreviewImage?: (src: string, label?: string) => void;
  onRemember?: (msg: ChatMessage) => void;
  onSaveSpace?: (msg: ChatMessage) => void;
  onOpenSpaceDrawer?: () => void;
  onPreviewArtifact?: (item: ArtifactPreviewItem) => void;
  onSaveWeb?: (url: string, msgId: string) => void;
  onApplyAttachment?: (att: ChatAttachment, msg: ChatMessage, attKey: string) => void;
  onShareAvatar?: (focusMediaUrl?: string) => void;
  onStartVoiceCall?: () => void;
  onOpenMemoryDetail?: (mem: UsedMemoryRef) => void;
}) {
  const showAvatar = msg.role === 'assistant' && (groupPos === 'single' || groupPos === 'first');
  const [actionsPinned, setActionsPinned] = useState(false);
  const [thoughtOpen, setThoughtOpen] = useState(false);
  const renderBubbles = useMemo(() => {
    const raw =
      msg.role === 'assistant' && bubbleMode && !msg.statusText && msg.segments && msg.segments.length > 1
        ? msg.segments
        : [msg.text];
    return msg.role === 'assistant' ? raw.map((seg) => (seg ? stripMoodTag(seg) : '')) : raw;
  }, [bubbleMode, msg.role, msg.segments, msg.statusText, msg.text]);

  return (
    <div
      className={isLastMessage ? 'muse-msg-group is-last-msg' : 'muse-msg-group'}
      data-turn-anchor={turnAnchorIndex !== undefined ? turnAnchorIndex : undefined}
    >
      {showTime ? (
        <div className="muse-time-divider" aria-label="消息时间">
          {formatBubbleTime(msg.createdAt)}
        </div>
      ) : null}
      <article
        className={`assistant-msg assistant-msg-${msg.role} is-group-${groupPos}${actionsPinned ? ' is-actions-pinned' : ''}`}
        onClick={() => {
          if (window.matchMedia?.('(hover: none)').matches) {
            setActionsPinned((v) => !v);
          }
        }}
      >
        <div className="muse-msg-row-shell">
          {msg.role === 'assistant' ? (
            <div className={`muse-msg-avatar-col${showAvatar ? '' : ' is-spacer'}`} aria-hidden={!showAvatar}>
              {showAvatar ? (
                <img
                  src={resolveMediaUrl(personaAvatarUrl || DEFAULT_HERO_POSTER_URL)}
                  alt={personaName || '阿栖'}
                  className="muse-msg-avatar-img"
                  decoding="async"
                />
              ) : null}
            </div>
          ) : null}
          <div className="muse-msg-col-body">
        <div className="assistant-msg-stack">
          {msg.images?.length ? (
            <div className="assistant-msg-bubble">
              <div className="assistant-msg-images">
                {msg.images.map((src, imgIdx) => (
                  <button
                    key={imgIdx}
                    type="button"
                    className="muse-img-zoom-btn"
                    onClick={() => onPreviewImage?.(src, `上传图片 ${imgIdx + 1}`)}
                    title="点击放大查看"
                    aria-label="放大查看上传图片"
                  >
                    <img src={resolveMediaUrl(src)} alt="上传图片" loading="lazy" decoding="async" />
                  </button>
                ))}
              </div>
              {msg.text ? <p>{msg.text}</p> : null}
            </div>
          ) : msg.role === 'assistant' && msg.partyReplies && msg.partyReplies.length > 0 && !msg.statusText ? (
            <div className="assistant-party-turns">
              {msg.partyReplies.map((turn, turnIdx) => (
                <div key={`${turn.personaId}-${turnIdx}`} className="assistant-msg-bubble assistant-party-bubble">
                  <div className="assistant-party-turn-head">
                    <span className="assistant-party-speaker" style={{ display: 'inline-flex', alignItems: 'center', gap: 4 }}>
                      <User size={12} /> {turn.personaName}
                    </span>
                    {turn.moodLabel ? <span className="studio-badge">{turn.moodLabel}</span> : null}
                    <button
                      type="button"
                      className="assistant-turn-speak-btn"
                      onClick={() => void onSpeakMessage(msg, { text: turn.text, personaId: turn.personaId, voiceId: turn.voiceId })}
                      title={`用 ${turn.personaName} 的声线朗读这一段`}
                    >
                      <Volume2 size={11} /> 朗读
                    </button>
                  </div>
                  <MarkdownText text={turn.text} onPreviewArtifact={onPreviewArtifact} />
                  {turn.innerThought ? (
                    <div className="muse-thought-inline-note">
                      <Sparkles size={11} aria-hidden="true" />
                      <span>心声：{turn.innerThought}</span>
                    </div>
                  ) : null}
                </div>
              ))}
            </div>
          ) : (
            renderBubbles.map((seg, segIdx) => (
              <div key={segIdx} className={`assistant-msg-bubble${segIdx === 0 && msg.statusText && !seg ? ' is-thinking-only' : ''}`}>
                {segIdx === 0 && msg.statusText ? (
                  <div className="muse-status-pill-tier" role="status">
                    <span className="muse-status-pill-dot" aria-hidden="true" />
                    <span className="muse-status-pill-text">{msg.statusText}</span>
                    {!seg ? (
                      <span className="muse-typing-dots" aria-hidden="true">
                        <i />
                        <i />
                        <i />
                      </span>
                    ) : null}
                  </div>
                ) : null}
                {msg.role === 'assistant' ? (
                  seg ? <MarkdownText text={seg} onPreviewArtifact={onPreviewArtifact} /> : null
                ) : (
                  <p>{seg}</p>
                )}
                {segIdx === renderBubbles.length - 1 && msg.attachments?.length ? (
                  <div className="assistant-msg-attachments">
                    {msg.attachments.map((att, aIdx) => {
                      const attUrl = resolveMediaUrl(att.url || '');
                      const isImage = Boolean(
                        attUrl && (att.kind === 'image' || att.mimeType?.startsWith('image/')),
                      );
                      const isAudio = Boolean(
                        attUrl &&
                          (att.kind === 'audio' ||
                            att.mimeType?.startsWith('audio/') ||
                            /\.(mp3|wav|ogg|m4a|opus|flac)(\?|$)/i.test(attUrl)),
                      );
                      const isVideo = Boolean(
                        attUrl &&
                          (att.kind === 'video' ||
                            att.mimeType?.startsWith('video/') ||
                            /\.(mp4|webm|mov)(\?|$)/i.test(attUrl)),
                      );
                      if (isAudio) {
                        return (
                          <div key={aIdx} className="assistant-audio-card">
                            <audio controls preload="metadata" src={attUrl} />
                            <div className="assistant-media-meta">
                              <span>{att.name || '语音片段'}</span>
                              <a href={attUrl} download={att.name || 'audio'} target="_blank" rel="noopener noreferrer" title="下载音频">
                                <Download size={12} /> 下载
                              </a>
                            </div>
                          </div>
                        );
                      }
                      if (isVideo) {
                        return (
                          <div key={aIdx} className="assistant-video-card">
                            <video controls playsInline preload="metadata" src={attUrl} className="assistant-video-player" />
                            <div className="assistant-media-meta">
                              <span>{att.name || '视频片段'}</span>
                              <a href={attUrl} download={att.name || 'video.mp4'} target="_blank" rel="noopener noreferrer" title="下载视频">
                                <Download size={12} /> 下载
                              </a>
                            </div>
                          </div>
                        );
                      }
                      if (!isImage) {
                        if (attUrl) {
                          return (
                            <a
                              key={aIdx}
                              href={attUrl}
                              target="_blank"
                              rel="noopener noreferrer"
                              download={att.name || undefined}
                              className="assistant-att-chip is-link"
                              style={{ display: 'inline-flex', alignItems: 'center', gap: 4 }}
                            >
                              <Paperclip size={11} /> {att.name || '下载附件'}
                            </a>
                          );
                        }
                        return (
                          <span
                            key={aIdx}
                            className="assistant-att-chip"
                            style={{ display: 'inline-flex', alignItems: 'center', gap: 4 }}
                          >
                            <Paperclip size={11} /> {att.name}
                          </span>
                        );
                      }
                      const attKey = `${msg.id}:${aIdx}:${att.avatarCandidateId || attUrl}`;
                      const isApplying = applyingAttKey === attKey;
                      const imgLabel = att.avatarLabel || att.name || '图片预览';
                      return (
                        <div key={aIdx} className="muse-avatar-tryon-card">
                          <button
                            type="button"
                            className="muse-img-zoom-btn is-card"
                            onClick={() => onPreviewImage?.(attUrl, imgLabel)}
                            title="点击放大查看高清原图"
                            aria-label={`放大查看 ${imgLabel}`}
                          >
                            <img
                              src={attUrl}
                              alt={imgLabel}
                              className="muse-avatar-tryon-img"
                              loading="lazy"
                              decoding="async"
                            />
                            <span className="muse-img-zoom-badge" aria-hidden="true">
                              <ZoomIn size={13} />
                            </span>
                          </button>
                          {att.avatarApplied ? (
                            <div className="muse-avatar-applied-card">
                              <div className="muse-avatar-applied-head">
                                <User size={14} />
                                <span>我换上{att.avatarLabel || '新造型'}了</span>
                              </div>
                              <p className="muse-avatar-applied-sub">
                                把新造型分享给朋友们，或点通话听听我的声音
                              </p>
                              <div className="muse-avatar-applied-ops">
                                <button
                                  type="button"
                                  className="muse-primary-pill-sm"
                                  onClick={() => onShareAvatar?.(attUrl)}
                                >
                                  <Share size={12} /> 分享我的新头像
                                </button>
                                <button
                                  type="button"
                                  className="muse-soft-pill-sm"
                                  onClick={() => onStartVoiceCall?.()}
                                >
                                  <Phone size={12} /> 拨通语音
                                </button>
                              </div>
                            </div>
                          ) : att.avatarCandidateId ? (
                            <div className="muse-avatar-tryon-bar">
                              <span className="muse-avatar-tryon-tip">
                                {att.avatarLabel || att.name || '新造型试穿预览'}
                              </span>
                              <button
                                type="button"
                                className="muse-primary-pill-sm"
                                disabled={isApplying}
                                onClick={() => onApplyAttachment?.(att, msg, attKey)}
                              >
                                {isApplying ? '换上中…' : '去换上'}
                              </button>
                            </div>
                          ) : (
                            <div className="assistant-media-meta is-image-bar">
                              <button
                                type="button"
                                className="assistant-media-inline-btn"
                                onClick={() => onPreviewImage?.(attUrl, imgLabel)}
                              >
                                <ZoomIn size={12} /> 大图
                              </button>
                              <a href={attUrl} download={att.name || 'image.png'} target="_blank" rel="noopener noreferrer">
                                <Download size={12} /> 保存原图
                              </a>
                            </div>
                          )}
                        </div>
                      );
                    })}
                  </div>
                ) : null}
                {segIdx === renderBubbles.length - 1 && msg.webRead?.url ? (
                  <div className="assistant-web-meta-card">
                    <div className="assistant-web-meta-head">
                      <Globe size={13} />
                      <strong>{msg.webRead.title || msg.webRead.url}</strong>
                      {msg.webRead.charCount ? <span className="studio-badge">{msg.webRead.charCount} 字</span> : null}
                    </div>
                    <div className="assistant-web-meta-actions">
                      {msg.webRead.savedDocId || savedWebDocId ? (
                        <span className="studio-badge" style={{ display: 'inline-flex', alignItems: 'center', gap: 4 }}>
                          <Check size={11} strokeWidth={2.4} /> 已存入知识库
                        </span>
                      ) : onSaveWeb ? (
                        <button
                          type="button"
                          disabled={isSavingWeb}
                          onClick={() => {
                            if (msg.webRead?.url) onSaveWeb(msg.webRead.url, msg.id);
                          }}
                        >
                          <BookmarkPlus size={12} /> {isSavingWeb ? '存入中…' : '存入知识库'}
                        </button>
                      ) : null}
                    </div>
                  </div>
                ) : null}
              </div>
            ))
          )}
        </div>

        {msg.role === 'assistant' && !msg.statusText && msg.innerThought ? (
          <div className={`muse-inner-thought-wrap${thoughtOpen ? ' is-open' : ''}`}>
            <button
              type="button"
              className="muse-inner-thought-toggle"
              aria-expanded={thoughtOpen}
              onClick={(e) => {
                e.stopPropagation();
                setThoughtOpen((v) => !v);
              }}
              title={thoughtOpen ? '收起角色心声' : '偷看她此刻心里真正想什么'}
            >
              <Sparkles size={11} aria-hidden="true" />
              <span>{thoughtOpen ? `${personaName || '她'}的心声` : '偷看她此刻的心声…'}</span>
            </button>
            {thoughtOpen ? (
              <div className="muse-inner-thought-card" role="note" aria-label="角色内心独白">
                <p>“{msg.innerThought}”</p>
              </div>
            ) : null}
          </div>
        ) : null}

        {msg.role === 'assistant' && !msg.statusText && msg.text ? (
          <div className="assistant-msg-actions">
            <button
              type="button"
              onClick={() => void onSpeakMessage(msg)}
              title={isSpeaking ? '停止朗读' : '用角色声线朗读'}
            >
              {isSpeaking ? <Square size={12} /> : <Volume2 size={12} />}
              {isSpeaking ? '停' : '朗读'}
            </button>
            {onCreateWork && <button type="button" onClick={() => onCreateWork(msg)}><BookmarkPlus size={12} /> 转为事务</button>}
            <button type="button" onClick={() => onCopyMessage(msg)}>
              {isCopied ? <Check size={12} /> : <Copy size={12} />}
              {isCopied ? '已复制' : '复制'}
            </button>
            {onQuoteMessage ? (
              <button type="button" onClick={() => onQuoteMessage(msg)} title="引用这段回复继续追问">
                <Quote size={12} /> 引用
              </button>
            ) : null}
            {onOpenSideChat ? (
              <button type="button" onClick={() => onOpenSideChat(msg)} title="开一条独立支线细聊这句，不打断主对话">
                <GitBranch size={12} /> 支线
              </button>
            ) : null}
            {canRegenerate ? (
              <button type="button" onClick={() => void onRegenerateLast()}>
                <RotateCcw size={12} /> 重说
              </button>
            ) : null}
            {onRemember ? (
              <button
                type="button"
                disabled={isSavingMemory || isSavedMemory}
                onClick={() => onRemember(msg)}
                title="把这条重要回复记入阿栖的长期记忆库"
              >
                {isSavedMemory ? <Check size={12} /> : <BookmarkPlus size={12} />}
                {isSavedMemory ? '已记住' : isSavingMemory ? '记忆中…' : '记住'}
              </button>
            ) : null}
            {onSaveSpace ? (
              <button
                type="button"
                disabled={isSavingSpace}
                onClick={() => {
                  if (isSavedSpace) {
                    onOpenSpaceDrawer?.();
                  } else {
                    onSaveSpace(msg);
                  }
                }}
                title={isSavedSpace ? '打开我的空间查看这条笔记' : '把这段高价值回答沉淀到我的空间笔记'}
              >
                {isSavedSpace ? <Check size={12} /> : <BookmarkPlus size={12} />}
                {isSavedSpace ? '已存空间' : isSavingSpace ? '写入中…' : '存笔记'}
              </button>
            ) : null}
          </div>
        ) : null}

        {msg.role === 'user' && msg.text ? (
          <div className="assistant-msg-actions is-user">
            {onEditUserMessage ? (
              <button
                type="button"
                onClick={() => onEditUserMessage(msg)}
                title="带回输入框重新编辑"
              >
                <Pencil size={12} /> 编辑
              </button>
            ) : null}
            {onOpenSideChat ? (
              <button
                type="button"
                onClick={() => onOpenSideChat(msg)}
                title="围绕这句开一条独立支线小聊"
              >
                <GitBranch size={12} /> 支线
              </button>
            ) : null}
            {onCreateWork && <button type="button" onClick={() => onCreateWork(msg)}><BookmarkPlus size={12} /> 转为事务</button>}
            <button type="button" onClick={() => onCopyMessage(msg)}>
              {isCopied ? <Check size={12} /> : <Copy size={12} />}
              {isCopied ? '已复制' : '复制'}
            </button>
          </div>
        ) : null}
        {msg.role === 'assistant' && msg.usedMemories && msg.usedMemories.length > 0 && onOpenMemoryDetail ? (
          <div className="nisoo-used-memories-bar" aria-label="本轮参考的记忆">
            {msg.usedMemories.map((mem) => (
              <button
                key={mem.id}
                type="button"
                className="nisoo-used-memory-chip"
                onClick={() => onOpenMemoryDetail(mem)}
                title="点击打开与资料中心同源的单条记忆详情"
              >
                参考记忆：{mem.summary.slice(0, 18)}
              </button>
            ))}
          </div>
        ) : null}
          </div>
        </div>
      </article>
    </div>
  );
});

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
  onEditUserMessage,
  onCreateWork,
  onQuoteMessage,
  onSaveToMemory,
  onSaveToSpace,
  onOpenSpaceDrawer,
  onOpenHomestead,
  needsModelSetup = false,
  onScrollNearBottomChange,
  showJumpToLatest = false,
  hasUnreadBelow = false,
  onJumpToLatest,
  onPreviewArtifact,
  onSaveWebToKnowledge,
  onApplyAvatarAttachment,
  onShareAvatar,
  onStartVoiceCall,
  receipts = [],
  onReceiptUpdated,
  onOpenMemoryDetail,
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
  onEditUserMessage?: (msg: ChatMessage) => void;
  onCreateWork?: (msg: ChatMessage) => void;
  onQuoteMessage?: (msg: ChatMessage) => void;
  onSaveToMemory?: (msg: ChatMessage) => Promise<boolean>;
  onSaveToSpace?: (msg: ChatMessage) => Promise<boolean>;
  onOpenSpaceDrawer?: () => void;
  onOpenHomestead?: () => void;
  needsModelSetup?: boolean;
  onScrollNearBottomChange?: (nearBottom: boolean) => void;
  showJumpToLatest?: boolean;
  hasUnreadBelow?: boolean;
  onJumpToLatest?: () => void;
  onPreviewArtifact?: (item: ArtifactPreviewItem) => void;
  onSaveWebToKnowledge?: (url: string, msgId: string) => Promise<string | null>;
  onApplyAvatarAttachment?: (att: ChatAttachment, msg: ChatMessage) => Promise<void> | void;
  onShareAvatar?: (focusMediaUrl?: string) => void;
  onStartVoiceCall?: () => void;
  receipts?: ExecutionReceiptItem[];
  onReceiptUpdated?: (updated: ExecutionReceiptItem) => void;
  onOpenMemoryDetail?: (mem: UsedMemoryRef) => void;
}) {
  const [savingId, setSavingId] = useState('');
  const [savedIds, setSavedIds] = useState<Record<string, boolean>>({});
  const [savingSpaceId, setSavingSpaceId] = useState('');
  const [savedSpaceIds, setSavedSpaceIds] = useState<Record<string, boolean>>({});
  const [savingWebId, setSavingWebId] = useState('');
  const [savedWebDocs, setSavedWebDocs] = useState<Record<string, string>>({});
  const [applyingAttKey, setApplyingAttKey] = useState('');
  const [heroVideoFailedUrl, setHeroVideoFailedUrl] = useState('');
  const [heroPosterFailed, setHeroPosterFailed] = useState(false);
  const heroStageRef = useRef<HTMLDivElement | null>(null);
  const hasWorkProgress = Boolean(workProgress || trackedWorkId);
  const heroVisible = !messages.length && !hasWorkProgress;
  const heroMediaPaused = useStageVisibilityPaused(heroStageRef, false, heroVisible);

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
  const turns = useMemo(() => buildChatTurns(messages), [messages]);
  const turnIndexByMessageId = useMemo(() => {
    const map = new Map<string, number>();
    for (const turn of turns) map.set(turn.messageId, turn.index);
    return map;
  }, [turns]);
  const [activeTurn, setActiveTurn] = useState(0);
  const activeTurnRef = useRef(0);
  const setActiveTurnBoth = useCallback((next: number) => {
    if (activeTurnRef.current !== next) {
      activeTurnRef.current = next;
      setActiveTurn(next);
    }
  }, []);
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
    if (scrollRafRef.current) return;
    scrollRafRef.current = window.requestAnimationFrame(() => {
      scrollRafRef.current = 0;
      const el = containerRef.current;
      if (!el) return;
      const nearBottom = el.scrollHeight - el.scrollTop - el.clientHeight <= 80;
      if (onScrollNearBottomChange && lastNearBottomRef.current !== nearBottom) {
        lastNearBottomRef.current = nearBottom;
        onScrollNearBottomChange(nearBottom);
      }
      // turn dots 当前轮：最后一个越过容器顶部判定线的轮次锚点（二分，只读少量 rect）
      const anchors = el.querySelectorAll<HTMLElement>('[data-turn-anchor]');
      if (!anchors.length) return;
      if (nearBottom) {
        setActiveTurnBoth(anchors.length - 1);
        return;
      }
      const threshold = el.getBoundingClientRect().top + 140;
      let lo = 0;
      let hi = anchors.length - 1;
      let current = 0;
      while (lo <= hi) {
        const mid = (lo + hi) >> 1;
        if (anchors[mid].getBoundingClientRect().top <= threshold) {
          current = mid;
          lo = mid + 1;
        } else {
          hi = mid - 1;
        }
      }
      setActiveTurnBoth(current);
    });
  }, [onScrollNearBottomChange, setActiveTurnBoth]);

  // 无滚动（内容未溢出）或停在底部时，当前轮校准为最后一轮
  useEffect(() => {
    if (!turns.length) return;
    const raf = window.requestAnimationFrame(() => {
      const el = containerRef.current;
      if (!el) return;
      const nearBottom = el.scrollHeight - el.scrollTop - el.clientHeight <= 80;
      if (nearBottom) setActiveTurnBoth(turns.length - 1);
    });
    return () => window.cancelAnimationFrame(raf);
  }, [turns.length, setActiveTurnBoth]);

  const jumpToTurn = useCallback(
    (turnIndex: number) => {
      const el = containerRef.current;
      const anchor = el?.querySelector<HTMLElement>(`[data-turn-anchor="${turnIndex}"]`);
      if (!anchor) return;
      const reduced = window.matchMedia?.('(prefers-reduced-motion: reduce)').matches;
      anchor.scrollIntoView({ behavior: reduced ? 'auto' : 'smooth', block: 'start' });
      setActiveTurnBoth(turnIndex);
    },
    [setActiveTurnBoth],
  );

  const handleTurnDotsKeyDown = useCallback(
    (ev: React.KeyboardEvent<HTMLElement>) => {
      if (!['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(ev.key)) return;
      ev.preventDefault();
      const total = turns.length;
      if (!total) return;
      const next =
        ev.key === 'Home'
          ? 0
          : ev.key === 'End'
            ? total - 1
            : Math.max(0, Math.min(total - 1, activeTurnRef.current + (ev.key === 'ArrowDown' ? 1 : -1)));
      jumpToTurn(next);
      window.requestAnimationFrame(() => {
        document
          .querySelector<HTMLElement>(`.nisoo-turn-dot[data-turn-index="${next}"]`)
          ?.focus({ preventScroll: true });
      });
    },
    [jumpToTurn, turns.length],
  );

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

  const dotsWindow = turnDotsWindow(turns.length, activeTurn);
  const visibleTurns = turns.slice(dotsWindow.start, dotsWindow.end);

  return (
    <div className="nisoo-chat-list-wrap">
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
            onToggleCallMode={onToggleCallMode}
          />
        ) : null}

        {heroVisible ? (
          <section className="assistant-chat-empty is-meta-hero">
            <div ref={heroStageRef} className="muse-empty-avatar-wrap" data-presence={presenceState}>
              <button
                type="button"
                className={`muse-empty-avatar${activeHeroVideoUrl ? ' is-video' : ''}`}
                onClick={onOpenWardrobe}
                disabled={!onOpenWardrobe}
                title={onOpenWardrobe ? `${personaName || '阿栖'} · 点击更换动态形象或衣橱` : `${personaName || '阿栖'} 动态形象`}
                aria-label={`${personaName || '阿栖'} 动态形象${presenceLabel ? `（${presenceLabel}）` : ''}`}
              >
                {activeHeroVideoUrl ? (
                  <ChibiStateStageMedia
                    url={activeHeroVideoUrl}
                    forceVideo
                    paused={heroMediaPaused}
                    mediaClassName="muse-empty-avatar-video"
                    alt={`${personaName || '阿栖'} 动态形象`}
                    onMediaError={(bad) => setHeroVideoFailedUrl(bad)}
                  />
                ) : (
                  <img
                    src={activeHeroPosterUrl}
                    alt={`${personaName || '阿栖'} 角色形象`}
                    decoding="async"
                    onError={() => setHeroPosterFailed(true)}
                  />
                )}
              </button>
              <span
                className="muse-empty-presence-dot"
                style={{ backgroundColor: presenceAccent || '#22c55e' }}
                title={presenceLabel || moodLabel || '在线陪伴中'}
                aria-hidden="true"
              />
            </div>

            <div className="muse-hero-presence-pill">
              <span className="muse-hero-presence-dot" style={{ backgroundColor: presenceAccent || '#22c55e' }} />
              <span>{personaName || '阿栖'} · {moodLabel || presenceLabel || '在线陪伴中'}</span>
            </div>

            <h2>{getTimeGreeting(personaName)}</h2>

            <p className="muse-hero-opener-bubble">
              {personaFirstMessage?.trim() || personaDescription?.trim() || '我在呢，想聊点什么或者有什么事直接说。'}
            </p>

            {needsModelSetup ? (
              <div className="muse-suggestion-pills" aria-label="先体验" style={{ marginBottom: 4 }}>
                <button
                  type="button"
                  className="muse-suggestion-pill"
                  onClick={() =>
                    void onSpeakMessage(
                      {
                        id: 'nisoo-greeting-preview',
                        role: 'assistant',
                        text: personaFirstMessage?.trim() || `嗨，我是${personaName || '阿栖'}，很高兴见到你呀。`,
                        createdAt: Date.now(),
                      },
                      {
                        text: personaFirstMessage?.trim() || `嗨，我是${personaName || '阿栖'}，很高兴见到你呀。`,
                      },
                    )
                  }
                >
                  <Volume2 size={13} strokeWidth={2} className="muse-suggestion-icon" aria-hidden="true" />
                  <span>听{personaName || '阿栖'}打个招呼</span>
                </button>
                {onOpenHomestead ? (
                  <button
                    type="button"
                    className="muse-suggestion-pill"
                    onClick={onOpenHomestead}
                  >
                    <Compass size={13} strokeWidth={2} className="muse-suggestion-icon" aria-hidden="true" />
                    <span>逛逛{personaName || '阿栖'}的家园</span>
                  </button>
                ) : null}
              </div>
            ) : null}

            {!needsModelSetup && (
              <div className="muse-suggestion-pills" aria-label="快捷开场灵感">
                {quickPrompts.map((prompt, idx) => {
                  const StarterIcon =
                    idx === 0 ? MessageCircle : idx === 1 ? Camera : idx === 2 ? Globe : Compass;
                  return (
                    <button
                      key={prompt}
                      type="button"
                      className="muse-suggestion-pill"
                      style={{ '--stagger': idx } as React.CSSProperties}
                      onClick={() => void onSendPrompt(prompt)}
                    >
                      <StarterIcon size={13} strokeWidth={2} className="muse-suggestion-icon" aria-hidden="true" />
                      <span>{prompt}</span>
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
                personaAvatarUrl={activeHeroPosterUrl}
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
                onEditUserMessage={onEditUserMessage}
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
                onShareAvatar={onShareAvatar}
                onStartVoiceCall={onStartVoiceCall}
                onOpenMemoryDetail={onOpenMemoryDetail}
                turnAnchorIndex={turnIndexByMessageId.get(msg.id)}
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
        {receipts.length > 0 ? (
          <ExecutionReceiptCards items={receipts} onUpdated={onReceiptUpdated} />
        ) : null}
        {pendingApproval && onQuickApprove ? (
          <div className="muse-msg-group">
            <UiApprovalCard
              title={pendingApproval.title}
              description={pendingApproval.text}
              risk="medium"
              status="pending"
              approveLabel="批准执行"
              rejectLabel="暂不执行"
              busy={approvingQuick}
              onApprove={() => void onQuickApprove(true)}
              onReject={() => void onQuickApprove(false)}
              className="muse-approval-card erdai-card-breath is-breath-attention"
            />
          </div>
        ) : null}
        <div ref={listBottomRef} />
      </div>

      {showJumpToLatest && onJumpToLatest ? (
        <button
          type="button"
          className={`assistant-jump-latest-btn${hasUnreadBelow ? ' has-unread' : ''}`}
          onClick={onJumpToLatest}
          title="回到底部查看最新回复"
        >
          {hasUnreadBelow ? <span className="muse-jump-unread-dot" aria-hidden="true" /> : null}
          <ArrowDown size={13} /> {hasUnreadBelow ? '有新回复' : '回到底部'}
        </button>
      ) : null}

      <dialog ref={lightboxDialogRef} className="muse-lightbox-dialog" aria-label="图片大图预览">
        {lightboxImage ? (
          <div className="muse-lightbox-sheet">
            <div className="muse-lightbox-bar">
              <span className="muse-lightbox-title">{lightboxImage.label || '图片预览'}</span>
              <div className="muse-lightbox-ops">
                <a
                  href={lightboxImage.src}
                  download={lightboxImage.label ? `${lightboxImage.label.replace(/[\\/:*?"<>|]/g, '_')}.png` : 'image.png'}
                  target="_blank"
                  rel="noopener noreferrer"
                  className="muse-lightbox-action"
                >
                  <Download size={14} /> 保存原图
                </a>
                <button
                  type="button"
                  className="muse-icon-circle-sm"
                  onClick={() => setLightboxImage(null)}
                  aria-label="关闭预览"
                  autoFocus
                >
                  <X size={16} />
                </button>
              </div>
            </div>
            <div className="muse-lightbox-stage">
              <img src={lightboxImage.src} alt={lightboxImage.label || '高清原图'} />
            </div>
          </div>
        ) : null}
      </dialog>
    </main>
    {turns.length >= 2 && !callMode ? (
      <nav
        className="nisoo-turn-dots"
        aria-label="对话轮次导航"
        onKeyDown={handleTurnDotsKeyDown}
      >
        {dotsWindow.start > 0 ? (
          <span className="nisoo-turn-dots-more" aria-hidden="true">⋯</span>
        ) : null}
        {visibleTurns.map((turn) => (
          <button
            key={turn.messageId}
            type="button"
            className={`nisoo-turn-dot${turn.index === activeTurn ? ' is-active' : ''}`}
            data-turn-index={turn.index}
            tabIndex={turn.index === activeTurn ? 0 : -1}
            aria-current={turn.index === activeTurn ? 'true' : undefined}
            aria-label={`第 ${turn.index + 1} 轮：${turn.summary}`}
            onClick={() => jumpToTurn(turn.index)}
          >
            <span className="nisoo-turn-dot-tip" aria-hidden="true">
              {turn.summary}
            </span>
          </button>
        ))}
        {dotsWindow.end < turns.length ? (
          <span className="nisoo-turn-dots-more" aria-hidden="true">⋯</span>
        ) : null}
      </nav>
    ) : null}
    </div>
  );
});
