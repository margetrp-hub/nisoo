import {
  ArrowRightLeft,
  ArrowUpRight,
  BookmarkPlus,
  Check,
  Copy,
  Download,
  FilePlus2,
  GitBranch,
  Globe,
  History,
  LoaderCircle,
  MessageCircle,
  MoreHorizontal,
  Paperclip,
  Pencil,
  Phone,
  Quote,
  RotateCcw,
  Share,
  Shirt,
  Sparkles,
  Square,
  ThumbsDown,
  ThumbsUp,
  User,
  Volume2,
  Wand2,
  ZoomIn,
} from 'lucide-react';
import { memo, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { apiRequest, resolveMediaUrl } from '../../lib/api';
import { MarkdownText } from '../MarkdownText';
import { ExecutionReceiptCards, type ExecutionReceiptItem } from './ExecutionReceiptCards';
import { HarnessToolTimeline } from './HarnessToolTimeline';
import { formatBubbleTime, stripMoodTag, type ChatCheckpointInfo } from './chatMessageHelpers';
import type { ArtifactPreviewItem, ChatAttachment, ChatMessage, UsedMemoryRef } from './types';

export const ChatMessageItem = memo(function ChatMessageItem({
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
  onContinueInterrupted,
  onEditUserMessage,
  onRewindToMessage,
  checkpointInfo,
  rewindingThisMsg,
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
  onRedrawAttachment,
  onSaveLookbookAttachment,
  onShareAvatar,
  onStartVoiceCall,
  onOpenMemoryDetail,
  onOpenBoard,
  onDirectChatEngine,
  onSelectPartner,
  onPartnersMutated,
  onOpenProjectDoc,
  onSaveToProjectDoc,
  handoffTargets,
  onHandoffMessage,
  anchoredReceipts,
  onReceiptUpdated,
  onDecisionSubmitted,
}: {
  msg: ChatMessage;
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
  onContinueInterrupted?: (msg: ChatMessage) => Promise<void> | void;
  onEditUserMessage?: (msg: ChatMessage) => void;
  onRewindToMessage?: (msg: ChatMessage, restoreFiles: boolean) => Promise<void> | void;
  checkpointInfo?: ChatCheckpointInfo;
  rewindingThisMsg?: boolean;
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
  onRedrawAttachment?: (att: ChatAttachment, msg: ChatMessage, tweak: string) => Promise<void> | void;
  onSaveLookbookAttachment?: (att: ChatAttachment, msg: ChatMessage) => Promise<void> | void;
  onShareAvatar?: (focusMediaUrl?: string) => void;
  onStartVoiceCall?: () => void;
  onOpenMemoryDetail?: (mem: UsedMemoryRef) => void;
  onOpenBoard?: () => void;
  onDirectChatEngine?: (engineId: string) => void;
  onSelectPartner?: (personaId: string) => void;
  onPartnersMutated?: () => void;
  onOpenProjectDoc?: (projectId: string, docPath: string, projectName?: string) => void;
  onSaveToProjectDoc?: (msg: ChatMessage, docPath: string) => Promise<void> | void;
  handoffTargets?: ReadonlyArray<{ id: string; title: string; engineId?: string }>;
  onHandoffMessage?: (msg: ChatMessage, target: { targetSessionId?: string; openNewSession?: boolean; title?: string }) => Promise<void> | void;
  anchoredReceipts?: ExecutionReceiptItem[];
  onReceiptUpdated?: (updated: ExecutionReceiptItem) => void;
  onDecisionSubmitted?: (summaryPrompt: string) => void;
}) {
  const showAvatar = msg.role === 'assistant' && (groupPos === 'single' || groupPos === 'first');
  const showUserBadge = msg.role === 'user' && (groupPos === 'single' || groupPos === 'first');
  const [actionsPinned, setActionsPinned] = useState(false);
  const [thoughtOpen, setThoughtOpen] = useState(false);
  const [feedbackVote, setFeedbackVote] = useState<'positive' | 'negative' | ''>('');
  const [openRedrawKey, setOpenRedrawKey] = useState('');
  const [crystallizeOpen, setCrystallizeOpen] = useState(false);
  const [crystallizePath, setCrystallizePath] = useState('');
  const [crystallizing, setCrystallizing] = useState(false);
  const [crystallizedDone, setCrystallizedDone] = useState(false);
  const [handoffOpen, setHandoffOpen] = useState(false);
  const [handoffBusy, setHandoffBusy] = useState(false);
  const [handoffDone, setHandoffDone] = useState(false);
  const [moreMenuOpen, setMoreMenuOpen] = useState(false);
  const moreMenuRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    if (!moreMenuOpen) return;
    const onPointerDown = (e: PointerEvent) => {
      if (moreMenuRef.current && !moreMenuRef.current.contains(e.target as Node)) {
        setMoreMenuOpen(false);
      }
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setMoreMenuOpen(false);
    };
    window.addEventListener('pointerdown', onPointerDown);
    window.addEventListener('keydown', onKeyDown);
    return () => {
      window.removeEventListener('pointerdown', onPointerDown);
      window.removeEventListener('keydown', onKeyDown);
    };
  }, [moreMenuOpen]);

  const relativeTimeText = useMemo(() => {
    const ts = msg.createdAt;
    if (!ts || !Number.isFinite(ts)) return '';
    const diffSec = Math.max(0, Math.floor((Date.now() - ts) / 1000));
    if (diffSec < 60) return '刚刚';
    const diffMin = Math.floor(diffSec / 60);
    if (diffMin < 60) return `${diffMin} 分钟前`;
    const diffHr = Math.floor(diffMin / 60);
    if (diffHr < 24) return `${diffHr} 小时前`;
    const diffDay = Math.floor(diffHr / 24);
    if (diffDay === 1) return '昨天';
    return `${diffDay} 天前`;
  }, [msg.createdAt]);

  const handleFeedback = useCallback(
    (polarity: 'positive' | 'negative') => {
      const next = feedbackVote === polarity ? '' : polarity;
      setFeedbackVote(next);
      if (!next) return;
      void apiRequest('/api/v1/companion/persona-feedback', {
        method: 'POST',
        body: JSON.stringify({
          personaId: personaName || 'primary',
          assistantText: (msg.text || '').slice(0, 600),
          polarity: next,
          note: next === 'positive' ? 'inline_thumbs_up' : 'inline_thumbs_down',
        }),
      }).catch(() => {});
    },
    [feedbackVote, msg.text],
  );
  const [redrawTweak, setRedrawTweak] = useState('');
  const [redrawBusyKey, setRedrawBusyKey] = useState('');
  const [savedLookbookKeys, setSavedLookbookKeys] = useState<Record<string, boolean>>({});
  const renderBubbles = useMemo(() => {
    const raw =
      msg.role === 'assistant' && bubbleMode && !msg.statusText && msg.segments && msg.segments.length > 1
        ? msg.segments
        : [msg.text];
    return msg.role === 'assistant' ? raw.map((seg) => (seg ? stripMoodTag(seg) : '')) : raw;
  }, [bubbleMode, msg.role, msg.segments, msg.statusText, msg.text]);

  const [rewindPromptOpen, setRewindPromptOpen] = useState(false);

  const renderRewindConfirmBar = () => {
    if (!rewindPromptOpen || !onRewindToMessage) return null;
    const hasWorkspaceFiles = Boolean(checkpointInfo && (checkpointInfo.workspaceRoot || checkpointInfo.fileCount > 0));
    return (
      <div className="nisoo-rewind-inline-bar" role="group" aria-label="确认回退此轮">
        <span>{msg.role === 'user' ? '回退到这句之前并填回输入框？' : '回退到此回复（清理后续轮次）？'}</span>
        <div className="nisoo-rewind-inline-actions">
          <button
            type="button"
            className="nisoo-rewind-btn"
            disabled={rewindingThisMsg}
            onClick={() => {
              setRewindPromptOpen(false);
              void onRewindToMessage(msg, false);
            }}
          >
            只回退对话
          </button>
          <button
            type="button"
            className="nisoo-rewind-btn is-primary"
            disabled={rewindingThisMsg || !hasWorkspaceFiles}
            title={
              hasWorkspaceFiles
                ? `还原此轮快照涉及的 ${checkpointInfo?.fileCount || 0} 份工作区文件并清理新增文件`
                : '当前会话未绑定本地项目目录，仅支持回退对话'
            }
            onClick={() => {
              setRewindPromptOpen(false);
              void onRewindToMessage(msg, true);
            }}
          >
            回退并还原文件{checkpointInfo && checkpointInfo.fileCount > 0 ? ` (${checkpointInfo.fileCount})` : ''}
          </button>
          <button
            type="button"
            className="nisoo-rewind-btn is-ghost"
            onClick={() => setRewindPromptOpen(false)}
          >
            取消
          </button>
        </div>
      </div>
    );
  };

  return (
    <div
      className={isLastMessage ? 'nisoo-msg-group is-last-msg' : 'nisoo-msg-group'}
      data-msg-id={msg.id}
      data-msg-role={msg.role}
    >
      {showTime ? (
        <div className="nisoo-time-divider" aria-label="消息时间">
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
        <div className="nisoo-msg-row-shell">
          {msg.role === 'assistant' ? (
            <div className={`nisoo-msg-avatar-col${showAvatar ? '' : ' is-spacer'}`} aria-hidden={!showAvatar}>
              {showAvatar ? (
                personaAvatarUrl ? (
                  <img
                    src={resolveMediaUrl(personaAvatarUrl)}
                    alt={personaName || '伙伴'}
                    className="nisoo-msg-avatar-img"
                    decoding="async"
                  />
                ) : (
                  <span className="nisoo-msg-avatar-badge" aria-label={personaName || '伙伴'}>
                    {(personaName || '').toLowerCase().includes('muse')
                      ? 'Ms'
                      : Array.from((personaName || '伙').trim())[0] || '伙'}
                  </span>
                )
              ) : null}
            </div>
          ) : null}
          <div className="nisoo-msg-col-body">
        <div className="assistant-msg-stack">
          {msg.images?.length ? (
            <div className="assistant-msg-bubble">
              <div className="assistant-msg-images">
                {msg.images.map((src, imgIdx) => (
                  <button
                    key={imgIdx}
                    type="button"
                    className="nisoo-img-zoom-btn"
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
                    <div className="nisoo-thought-inline-note">
                      <Sparkles size={11} aria-hidden="true" />
                      <span>心声：{turn.innerThought}</span>
                    </div>
                  ) : null}
                </div>
              ))}
            </div>
          ) : (
            renderBubbles.map((seg, segIdx) => (
              <div key={segIdx} className={`assistant-msg-bubble${segIdx === 0 && msg.statusText && !seg && !msg.toolSteps?.length ? ' is-thinking-only' : ''}`}>
                {segIdx === 0 && msg.role === 'assistant' && msg.toolSteps && msg.toolSteps.length > 0 ? (
                  <HarnessToolTimeline steps={msg.toolSteps} />
                ) : null}
                {segIdx === 0 && msg.statusText && !(msg.toolSteps && msg.toolSteps.some((s) => s.status === 'running')) ? (
                  <div className="nisoo-status-pill-tier" role="status">
                    <span className="nisoo-status-pill-dot" aria-hidden="true" />
                    <span className="nisoo-status-pill-text">{msg.statusText}</span>
                    {!seg ? (
                      <span className="nisoo-typing-dots" aria-hidden="true">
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
                        <div key={aIdx} className="nisoo-avatar-tryon-card">
                          <button
                            type="button"
                            className="nisoo-img-zoom-btn is-card"
                            onClick={() => onPreviewImage?.(attUrl, imgLabel)}
                            title="点击放大查看高清原图"
                            aria-label={`放大查看 ${imgLabel}`}
                          >
                            <img
                              src={attUrl}
                              alt={imgLabel}
                              className="nisoo-avatar-tryon-img"
                              loading="lazy"
                              decoding="async"
                            />
                            <span className="nisoo-img-zoom-badge" aria-hidden="true">
                              <ZoomIn size={13} />
                            </span>
                          </button>
                          {att.avatarApplied ? (
                            <div className="nisoo-avatar-applied-card">
                              <div className="nisoo-avatar-applied-head">
                                <User size={14} />
                                <span>我换上{att.avatarLabel || '新造型'}了</span>
                              </div>
                              <p className="nisoo-avatar-applied-sub">
                                把新造型分享给朋友们，或点通话听听我的声音
                              </p>
                              <div className="nisoo-avatar-applied-ops">
                                <button
                                  type="button"
                                  className="nisoo-primary-pill-sm"
                                  onClick={() => onShareAvatar?.(attUrl)}
                                >
                                  <Share size={12} /> 分享我的新头像
                                </button>
                                <button
                                  type="button"
                                  className="nisoo-soft-pill-sm"
                                  onClick={() => onStartVoiceCall?.()}
                                >
                                  <Phone size={12} /> 拨通语音
                                </button>
                              </div>
                            </div>
                          ) : att.avatarCandidateId ? (
                            <div className="nisoo-avatar-tryon-bar">
                              <span className="nisoo-avatar-tryon-tip">
                                {att.avatarLabel || att.name || '新造型试穿预览'}
                              </span>
                              <button
                                type="button"
                                className="nisoo-primary-pill-sm"
                                disabled={isApplying}
                                onClick={() => onApplyAttachment?.(att, msg, attKey)}
                              >
                                {isApplying ? '换上中…' : '去换上'}
                              </button>
                            </div>
                          ) : (
                            <>
                              <div className="assistant-media-meta is-image-bar">
                                <button
                                  type="button"
                                  className="assistant-media-inline-btn"
                                  onClick={() => onPreviewImage?.(attUrl, imgLabel)}
                                >
                                  <ZoomIn size={12} /> 大图
                                </button>
                                {onRedrawAttachment ? (
                                  <button
                                    type="button"
                                    className="assistant-media-inline-btn"
                                    onClick={() => {
                                      setOpenRedrawKey((prev) => (prev === attKey ? '' : attKey));
                                      setRedrawTweak('');
                                    }}
                                  >
                                    <Wand2 size={12} /> {openRedrawKey === attKey ? '收起' : '提示词 / 重绘'}
                                  </button>
                                ) : null}
                                {onSaveLookbookAttachment ? (
                                  <button
                                    type="button"
                                    className="assistant-media-inline-btn"
                                    disabled={Boolean(savedLookbookKeys[attKey])}
                                    onClick={() => {
                                      void Promise.resolve(onSaveLookbookAttachment(att, msg)).then(() => {
                                        setSavedLookbookKeys((prev) => ({ ...prev, [attKey]: true }));
                                      });
                                    }}
                                  >
                                    {savedLookbookKeys[attKey] ? <Check size={12} /> : <Shirt size={12} />}{' '}
                                    {savedLookbookKeys[attKey] ? '已收录' : '收录穿搭'}
                                  </button>
                                ) : null}
                                <a href={attUrl} download={att.name || 'image.png'} target="_blank" rel="noopener noreferrer">
                                  <Download size={12} /> 保存原图
                                </a>
                              </div>
                              {openRedrawKey === attKey && onRedrawAttachment ? (
                                <div className="nisoo-img-redraw-drawer">
                                  {att.prompt ? (
                                    <pre className="nisoo-img-redraw-prompt">{att.prompt}</pre>
                                  ) : (
                                    <p className="nisoo-scene-ooc-tip">输入本次想要微调的光线、构图、表情或穿搭细节：</p>
                                  )}
                                  <div className="nisoo-img-redraw-row">
                                    <input
                                      type="text"
                                      value={redrawTweak}
                                      onChange={(e) => setRedrawTweak(e.target.value)}
                                      placeholder="微调要求（可选，如：换成暖光窗边、笑意更自然）"
                                      onKeyDown={(e) => {
                                        if (e.key === 'Enter' && redrawBusyKey !== attKey) {
                                          e.preventDefault();
                                          setRedrawBusyKey(attKey);
                                          void Promise.resolve(onRedrawAttachment(att, msg, redrawTweak.trim())).finally(() => {
                                            setRedrawBusyKey('');
                                            setOpenRedrawKey('');
                                          });
                                        }
                                      }}
                                    />
                                    <button
                                      type="button"
                                      className="nisoo-primary-pill-sm"
                                      disabled={redrawBusyKey === attKey}
                                      onClick={() => {
                                        setRedrawBusyKey(attKey);
                                        void Promise.resolve(onRedrawAttachment(att, msg, redrawTweak.trim())).finally(() => {
                                          setRedrawBusyKey('');
                                          setOpenRedrawKey('');
                                        });
                                      }}
                                    >
                                      {redrawBusyKey === attKey ? '重绘中…' : '微调重绘'}
                                    </button>
                                  </div>
                                </div>
                              ) : null}
                            </>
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
          <div className={`nisoo-inner-thought-wrap${thoughtOpen ? ' is-open' : ''}`}>
            <button
              type="button"
              className="nisoo-inner-thought-toggle"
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
              <div className="nisoo-inner-thought-card" role="note" aria-label="角色内心独白">
                <p>“{msg.innerThought}”</p>
              </div>
            ) : null}
          </div>
        ) : null}

        {msg.role === 'assistant' && !msg.statusText && (msg.interrupted || msg.mood === 'interrupted') && onContinueInterrupted ? (
          <div className="nisoo-interrupted-resume-bar" role="status" aria-label="流式回复中断">
            <span>输出中断，已为你保留已生成内容</span>
            <button
              type="button"
              className="nisoo-soft-pill-sm"
              onClick={() => void onContinueInterrupted(msg)}
            >
              继续生成
            </button>
          </div>
        ) : null}

        {msg.role === 'assistant' && !msg.statusText && msg.text ? (
          <div
            className={`assistant-msg-actions is-micro-bar${isLastMessage ? ' is-pinned-bar' : ''}${moreMenuOpen ? ' is-menu-open' : ''}`}
            aria-label="回复快捷操作"
          >
            <button
              type="button"
              className={`nisoo-micro-icon-btn${isCopied ? ' is-active' : ''}`}
              onClick={() => onCopyMessage(msg)}
              title={isCopied ? '已复制' : '复制'}
              aria-label={isCopied ? '已复制' : '复制'}
            >
              {isCopied ? <Check size={13} strokeWidth={1.8} /> : <Copy size={13} strokeWidth={1.7} />}
            </button>
            <button
              type="button"
              className={`nisoo-micro-icon-btn${isSpeaking ? ' is-active' : ''}`}
              onClick={() => void onSpeakMessage(msg)}
              title={isSpeaking ? '停止朗读' : '朗读'}
              aria-label={isSpeaking ? '停止朗读' : '朗读'}
            >
              {isSpeaking ? <Square size={12} strokeWidth={1.8} /> : <Volume2 size={13} strokeWidth={1.7} />}
            </button>
            {canRegenerate ? (
              <button
                type="button"
                className="nisoo-micro-icon-btn"
                onClick={() => void onRegenerateLast()}
                title="重新生成"
                aria-label="重新生成"
              >
                <RotateCcw size={13} strokeWidth={1.7} />
              </button>
            ) : null}
            <div className="nisoo-msg-more-wrap" ref={moreMenuRef}>
              <button
                type="button"
                className={`nisoo-micro-icon-btn${moreMenuOpen ? ' is-active' : ''}`}
                onClick={() => setMoreMenuOpen((v) => !v)}
                title="更多操作"
                aria-label="更多操作"
                aria-expanded={moreMenuOpen}
                aria-haspopup="menu"
              >
                <MoreHorizontal size={13} strokeWidth={1.7} />
              </button>
              {moreMenuOpen ? (
                <div className="nisoo-msg-more-menu" role="menu" aria-label="更多回复操作">
                  {onOpenSideChat ? (
                    <button
                      type="button"
                      role="menuitem"
                      className="nisoo-msg-more-item"
                      onClick={() => {
                        setMoreMenuOpen(false);
                        onOpenSideChat(msg);
                      }}
                    >
                      <GitBranch size={13} strokeWidth={1.7} />
                      <span>旁聊分支</span>
                    </button>
                  ) : null}
                  {onRewindToMessage ? (
                    <button
                      type="button"
                      role="menuitem"
                      className={`nisoo-msg-more-item${rewindPromptOpen ? ' is-active' : ''}`}
                      disabled={rewindingThisMsg}
                      onClick={() => {
                        setMoreMenuOpen(false);
                        setRewindPromptOpen((v) => !v);
                      }}
                    >
                      <History size={13} strokeWidth={1.7} />
                      <span>回退到此轮</span>
                    </button>
                  ) : null}
                  {onSaveToProjectDoc && msg.text.trim().length >= 24 ? (
                    <button
                      type="button"
                      role="menuitem"
                      className={`nisoo-msg-more-item${crystallizeOpen || crystallizedDone ? ' is-active' : ''}`}
                      onClick={() => {
                        setMoreMenuOpen(false);
                        if (!crystallizeOpen && !crystallizePath) {
                          const now = new Date();
                          const stamp = `${String(now.getMonth() + 1).padStart(2, '0')}${String(now.getDate()).padStart(2, '0')}-${String(now.getHours()).padStart(2, '0')}${String(now.getMinutes()).padStart(2, '0')}`;
                          const firstLine = msg.text.split(/\r?\n/).find((l) => l.trim().length > 2)?.replace(/^#+\s*/, '').replace(/[\\/:*?"<>|\s]+/g, '-').slice(0, 18) || '笔记';
                          setCrystallizePath(`notes/${stamp}-${firstLine}.md`);
                        }
                        setCrystallizeOpen((v) => !v);
                      }}
                    >
                      {crystallizedDone ? <Check size={13} strokeWidth={1.8} /> : <FilePlus2 size={13} strokeWidth={1.7} />}
                      <span>{crystallizedDone ? '已沉淀到项目' : '沉淀到项目文档'}</span>
                    </button>
                  ) : null}
                  {onHandoffMessage ? (
                    <button
                      type="button"
                      role="menuitem"
                      className={`nisoo-msg-more-item${handoffOpen || handoffDone ? ' is-active' : ''}`}
                      onClick={() => {
                        setMoreMenuOpen(false);
                        setHandoffOpen((v) => !v);
                      }}
                    >
                      {handoffDone ? <Check size={13} strokeWidth={1.8} /> : <ArrowRightLeft size={13} strokeWidth={1.7} />}
                      <span>{handoffDone ? '已交接给其他会话' : '交接给其他会话'}</span>
                    </button>
                  ) : null}
                  {onRemember ? (
                    <button
                      type="button"
                      role="menuitem"
                      className={`nisoo-msg-more-item${isSavedMemory ? ' is-active' : ''}`}
                      disabled={isSavingMemory || isSavedMemory}
                      onClick={() => {
                        setMoreMenuOpen(false);
                        onRemember(msg);
                      }}
                    >
                      {isSavedMemory ? <Check size={13} strokeWidth={1.8} /> : <BookmarkPlus size={13} strokeWidth={1.7} />}
                      <span>{isSavedMemory ? '已记入长期记忆' : '记入长期记忆'}</span>
                    </button>
                  ) : null}
                  <div className="nisoo-msg-more-sep" role="separator" />
                  <div className="nisoo-msg-more-vote-row">
                    <button
                      type="button"
                      role="menuitem"
                      className={`nisoo-msg-more-item${feedbackVote === 'positive' ? ' is-active' : ''}`}
                      aria-pressed={feedbackVote === 'positive'}
                      onClick={() => {
                        handleFeedback('positive');
                        setMoreMenuOpen(false);
                      }}
                    >
                      <ThumbsUp size={13} strokeWidth={1.7} />
                      <span>赞同</span>
                    </button>
                    <button
                      type="button"
                      role="menuitem"
                      className={`nisoo-msg-more-item${feedbackVote === 'negative' ? ' is-active-neg' : ''}`}
                      aria-pressed={feedbackVote === 'negative'}
                      onClick={() => {
                        handleFeedback('negative');
                        setMoreMenuOpen(false);
                      }}
                    >
                      <ThumbsDown size={13} strokeWidth={1.7} />
                      <span>踩</span>
                    </button>
                  </div>
                </div>
              ) : null}
            </div>
            {relativeTimeText ? (
              <span className="nisoo-micro-time tabular-nums">{relativeTimeText}</span>
            ) : null}
          </div>
        ) : null}

        {msg.role === 'assistant' ? renderRewindConfirmBar() : null}

        {handoffOpen && onHandoffMessage ? (
          <div className="nisoo-rewind-inline-bar nisoo-handoff-bar" role="group" aria-label="交接成果到其他会话">
            <span>交接到：</span>
            <div className="nisoo-rewind-inline-actions">
              {(handoffTargets || []).slice(0, 4).map((t) => (
                <button
                  key={t.id}
                  type="button"
                  className="nisoo-rewind-btn"
                  disabled={handoffBusy}
                  onClick={() => {
                    setHandoffBusy(true);
                    void Promise.resolve(onHandoffMessage(msg, { targetSessionId: t.id }))
                      .then(() => {
                        setHandoffDone(true);
                        setHandoffOpen(false);
                      })
                      .finally(() => setHandoffBusy(false));
                  }}
                >
                  {t.title}{t.engineId ? ` · ${t.engineId}` : ''}
                </button>
              ))}
              <button
                type="button"
                className="nisoo-rewind-btn is-primary"
                disabled={handoffBusy}
                onClick={() => {
                  setHandoffBusy(true);
                  void Promise.resolve(onHandoffMessage(msg, { openNewSession: true }))
                    .then(() => {
                      setHandoffDone(true);
                      setHandoffOpen(false);
                    })
                    .finally(() => setHandoffBusy(false));
                }}
              >
                + 新会话承接
              </button>
              <button
                type="button"
                className="nisoo-rewind-btn is-ghost"
                onClick={() => setHandoffOpen(false)}
              >
                取消
              </button>
            </div>
          </div>
        ) : null}

        {msg.role === 'user' && msg.text ? (
          <div className="assistant-msg-actions is-user is-micro-bar" aria-label="消息快捷操作">
            {onEditUserMessage ? (
              <button
                type="button"
                className="nisoo-micro-icon-btn"
                onClick={() => onEditUserMessage(msg)}
                title="重新编辑"
                aria-label="编辑"
              >
                <Pencil size={12} strokeWidth={1.7} />
              </button>
            ) : null}
            {onRewindToMessage ? (
              <button
                type="button"
                className={`nisoo-micro-icon-btn${rewindPromptOpen ? ' is-active' : ''}`}
                disabled={rewindingThisMsg}
                onClick={() => setRewindPromptOpen((v) => !v)}
                title="回退到此轮（可选还原文件）"
                aria-label="回退到此轮"
              >
                <History size={12} strokeWidth={1.7} />
              </button>
            ) : null}
            {onOpenSideChat ? (
              <button
                type="button"
                className="nisoo-micro-icon-btn"
                onClick={() => onOpenSideChat(msg)}
                title="围绕这句开旁聊"
                aria-label="旁聊"
              >
                <GitBranch size={12} strokeWidth={1.7} />
              </button>
            ) : null}
            <button
              type="button"
              className={`nisoo-micro-icon-btn${isCopied ? ' is-active' : ''}`}
              onClick={() => onCopyMessage(msg)}
              title={isCopied ? '已复制' : '复制'}
              aria-label="复制"
            >
              {isCopied ? <Check size={12} strokeWidth={1.8} /> : <Copy size={12} strokeWidth={1.7} />}
            </button>
          </div>
        ) : null}
        {crystallizeOpen && onSaveToProjectDoc ? (
          <form
            className="nisoo-rewind-inline-bar"
            onSubmit={(e) => {
              e.preventDefault();
              const targetPath = crystallizePath.trim();
              if (!targetPath || crystallizing) return;
              setCrystallizing(true);
              void Promise.resolve(onSaveToProjectDoc(msg, targetPath))
                .then(() => {
                  setCrystallizedDone(true);
                  setCrystallizeOpen(false);
                })
                .finally(() => setCrystallizing(false));
            }}
          >
            <span>沉淀到项目：</span>
            <input
              type="text"
              value={crystallizePath}
              onChange={(e) => setCrystallizePath(e.target.value)}
              placeholder="notes/结论.md"
              style={{
                flex: '1 1 160px',
                minWidth: 140,
                height: 26,
                padding: '0 8px',
                borderRadius: 7,
                border: '1px solid var(--nisoo-border, var(--line))',
                background: 'var(--nisoo-surface, var(--ui-surface))',
                color: 'inherit',
                fontSize: 12,
              }}
            />
            <button type="submit" className="nisoo-primary-pill-sm" disabled={crystallizing || !crystallizePath.trim()}>
              {crystallizing ? '保存中…' : '保存并预览'}
            </button>
            <button type="button" className="nisoo-soft-pill-sm" onClick={() => setCrystallizeOpen(false)}>
              取消
            </button>
          </form>
        ) : null}
        {msg.role === 'user' ? renderRewindConfirmBar() : null}
        {msg.role === 'assistant' && !msg.statusText && anchoredReceipts && anchoredReceipts.length > 0 ? (
          <ExecutionReceiptCards
            items={anchoredReceipts}
            onUpdated={onReceiptUpdated}
            onOpenBoard={onOpenBoard}
            onDirectChatEngine={onDirectChatEngine}
            onSelectPartner={onSelectPartner}
            onPartnersMutated={onPartnersMutated}
            onOpenProjectDoc={onOpenProjectDoc}
            onDecisionSubmitted={onDecisionSubmitted}
            inline
          />
        ) : null}
        {msg.role === 'assistant' && !msg.statusText && msg.autoCaptured && (msg.autoCaptured.reminder || msg.autoCaptured.memory) ? (
          <div className="nisoo-trace-strip is-inline-msg" aria-label="后台自动记录摘要">
            <div className="nisoo-trace-line-1">
              <span className="nisoo-trace-label">
                后台：
                {msg.autoCaptured.reminder ? `已写入日程「${msg.autoCaptured.reminder.title}」` : ''}
                {msg.autoCaptured.reminder && msg.autoCaptured.memory ? ' · ' : ''}
                {msg.autoCaptured.memory ? `已沉淀记忆「${msg.autoCaptured.memory.title}」` : ''}
              </span>
              <span className="nisoo-trace-status is-ok">已记台账</span>
              {onOpenBoard ? (
                <button type="button" className="nisoo-trace-link" onClick={onOpenBoard}>
                  看看板
                </button>
              ) : null}
            </div>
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
          {msg.role === 'user' ? (
            <div className={`nisoo-msg-avatar-col is-user-badge${showUserBadge ? '' : ' is-spacer'}`} aria-hidden={!showUserBadge}>
              {showUserBadge ? <span className="nisoo-user-avatar-chip">我</span> : null}
            </div>
          ) : null}
        </div>
      </article>
    </div>
  );
});
