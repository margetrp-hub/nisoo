import {
  UiAiComposer,
  UiButton,
  UiSlashCommandMenu,
  UiVoiceWaveBar,
  type SlashCommandItem,
} from '@ai-design-system/react';
import type { DesktopAutonomyMode } from '@ai-design-system/tokens/desktop-shell';
import {
  ArrowUp,
  AtSign,
  Brain,
  Camera,
  Check,
  ChevronDown,
  ClipboardPaste,
  CornerUpLeft,
  ImagePlus,
  ListPlus,
  Mic,
  MicOff,
  Paperclip,
  Radio,
  SlidersHorizontal,
  Square,
  Trash2,
  X,
} from 'lucide-react';
import { type Dispatch, memo, type RefObject, type SetStateAction, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { NisooShellMode } from './types';
import { useSpeakingLevel } from './speakingLevelStore';
import { PartnerAvatar, type PartnerPresenceState } from '../PartnerAvatar';

export type ReplyToneMode = 'natural' | 'concise' | 'deep';

export type ComposerMentionOption = {
  id: string;
  label: string;
  hint?: string;
  kind?: 'persona' | 'agent' | 'bot' | 'memory' | 'action';
  insertText: string;
  onSelect?: () => void;
  /** Partner avatar identity (platform + account seed) and presence ring. */
  avatar?: {
    partnerId: string;
    platform?: string;
    avatarDataUri?: string;
    presence?: PartnerPresenceState;
  };
};

export type QueuedPromptPreview = {
  id: string;
  text: string;
  imageCount?: number;
};

const REPLY_TONE_META: Record<ReplyToneMode, { label: string; hint: string; next: ReplyToneMode }> = {
  natural: { label: '自然聊', hint: '随性自然的熟人陪伴口吻（点击切换语气）', next: 'concise' },
  concise: { label: '简短直给', hint: '1~2 句干净利落直接给重点（点击切换语气）', next: 'deep' },
  deep: { label: '深度细聊', hint: '展开思路、细节与方案（点击切换语气）', next: 'natural' },
};

const VOICE_WAVE_WEIGHTS = [0.32, 0.56, 0.84, 0.62, 1, 0.74, 0.92, 0.48, 0.78, 0.64, 0.44, 0.28] as const;

const ComposerVoiceWaveRow = memo(function ComposerVoiceWaveRow({
  speakingLevelProp,
  active,
  label,
  durationLabel,
  callMode,
  recordingAudio,
  minimal,
  onToggleCallMode,
  onToggleAudioRecording,
  onToggleVoiceInput,
}: {
  speakingLevelProp?: number;
  active: boolean;
  label: string;
  durationLabel: string;
  callMode: boolean;
  recordingAudio: boolean;
  minimal: boolean;
  onToggleCallMode?: () => void;
  onToggleAudioRecording: () => Promise<void> | void;
  onToggleVoiceInput: () => void;
}) {
  const storeLevel = useSpeakingLevel(speakingLevelProp === undefined);
  const speakingLevel = speakingLevelProp ?? storeLevel;
  const voiceLevels = useMemo(() => {
    const scale = 0.35 + Math.min(1, Math.max(0, speakingLevel)) * 0.95;
    return VOICE_WAVE_WEIGHTS.map((weight) => Math.min(1, Math.max(0.14, weight * scale)));
  }, [speakingLevel]);

  return (
    <div className="nisoo-voice-wave-row" role="status">
      <UiVoiceWaveBar
        active={active}
        levels={voiceLevels}
        label={label}
        durationLabel={durationLabel}
        className="nisoo-voice-wave"
      />
      {callMode && onToggleCallMode ? (
        <button type="button" className="nisoo-voice-stop-pill" onClick={onToggleCallMode}>
          挂断
        </button>
      ) : minimal ? (
        recordingAudio ? (
          <button type="button" className="nisoo-voice-stop-pill" onClick={() => void onToggleAudioRecording()}>
            停止录音
          </button>
        ) : (
          <button type="button" className="nisoo-voice-stop-pill" onClick={onToggleVoiceInput}>
            停止聆听
          </button>
        )
      ) : null}
    </div>
  );
});

export const AgentAiComposer = memo(function AgentAiComposer({
  error,
  pendingImages,
  setPendingImages,
  sending,
  input,
  setInput,
  desktopMode,
  speechSupported,
  listening,
  recorderSupported,
  recordingAudio,
  callMode = false,
  vadHint = '',
  speakingLevel,
  suggestions,
  contextLabel,
  quotedSnippet,
  onClearQuote,
  onRecallLastUserMessage,
  queuedPrompts,
  onRemoveQueued,
  onEditQueued,
  replyToneMode = 'natural',
  onChangeReplyToneMode,
  nativeAssistant = 'default',
  onChangeNativeAssistant,
  nativeAssistantOptions,
  onOpenAccountsSettings,
  activeProjectName,
  includeProjectRules = true,
  onToggleProjectRules,
  shellMode: _shellMode = 'chat',
  workAutonomyMode = 'approve',
  onChangeWorkAutonomyMode,
  activeModelLabel,
  personaName = '伙伴',
  turnCount = 0,
  onOpenSettings,
  setupHint: _setupHint,
  minimal = true,
  slashCommands,
  onSlashCommand,
  mentionOptions,
  fileInputRef,
  composerInputRef,
  onFileChange,
  onPasteClipboard,
  onCaptureScreen,
  onToggleVoiceInput,
  onToggleAudioRecording,
  onToggleCallMode,
  onSendMessage,
  onStopGeneration,
  onRetryError,
  onDismissError,
}: {
  error: string;
  pendingImages: string[];
  setPendingImages: Dispatch<SetStateAction<string[]>>;
  sending: boolean;
  input: string;
  setInput: Dispatch<SetStateAction<string>>;
  desktopMode: boolean;
  speechSupported: boolean;
  listening: boolean;
  recorderSupported: boolean;
  recordingAudio: boolean;
  callMode?: boolean;
  vadHint?: string;
  speakingLevel?: number;
  suggestions?: string[];
  contextLabel?: string;
  quotedSnippet?: string;
  onClearQuote?: () => void;
  onRecallLastUserMessage?: () => string | null;
  queuedPrompts?: QueuedPromptPreview[];
  onRemoveQueued?: (id: string) => void;
  onEditQueued?: (id: string) => void;
  replyToneMode?: ReplyToneMode;
  onChangeReplyToneMode?: (mode: ReplyToneMode) => void;
  nativeAssistant?: string;
  onChangeNativeAssistant?: (agent: string) => void;
  nativeAssistantOptions?: Array<{ id: string; label: string; hint?: string }>;
  onOpenAccountsSettings?: () => void;
  activeProjectName?: string;
  includeProjectRules?: boolean;
  onToggleProjectRules?: (enabled: boolean) => void;
  shellMode?: NisooShellMode;
  workAutonomyMode?: DesktopAutonomyMode;
  onChangeWorkAutonomyMode?: (mode: DesktopAutonomyMode) => void;
  activeModelLabel?: string;
  personaName?: string;
  turnCount?: number;
  onOpenSettings?: () => void;
  setupHint?: { onOpenSetup: () => void; onDismiss: () => void } | null;
  minimal?: boolean;
  slashCommands?: ReadonlyArray<SlashCommandItem>;
  onSlashCommand?: (id: string) => void;
  mentionOptions?: ReadonlyArray<ComposerMentionOption>;
  fileInputRef: RefObject<HTMLInputElement | null>;
  composerInputRef?: RefObject<HTMLTextAreaElement | null>;
  onFileChange: (files: FileList | null) => void;
  onPasteClipboard: () => Promise<void> | void;
  onCaptureScreen?: () => Promise<void> | void;
  onToggleVoiceInput: () => void;
  onToggleAudioRecording: () => Promise<void> | void;
  onToggleCallMode?: () => void;
  onSendMessage: (overrideText?: string) => Promise<void> | void;
  onStopGeneration: () => void;
  onRetryError?: () => void;
  onDismissError?: () => void;
}) {
  const [openPopover, setOpenPopover] = useState<'attach' | 'perm' | 'model' | 'think' | 'mobile-params' | null>(null);
  const [popoverLeft, setPopoverLeft] = useState<number>(8);
  const [mentionActiveIdx, setMentionActiveIdx] = useState(0);
  const [mentionDismissedInput, setMentionDismissedInput] = useState<string | null>(null);
  const localTextareaRef = useRef<HTMLTextAreaElement | null>(null);
  const composerFormRef = useRef<HTMLFormElement | null>(null);
  const mountedRef = useRef(true);

  const toggleComposerPopover = useCallback(
    (kind: 'attach' | 'perm' | 'model' | 'think' | 'mobile-params', triggerEl?: HTMLElement | null) => {
      setOpenPopover((cur) => {
        if (cur === kind) return null;
        if (triggerEl && composerFormRef.current) {
          const formRect = composerFormRef.current.getBoundingClientRect();
          const btnRect = triggerEl.getBoundingClientRect();
          const maxLeft = Math.max(8, formRect.width - 236);
          setPopoverLeft(Math.min(maxLeft, Math.max(8, Math.round(btnRect.left - formRect.left))));
        } else {
          setPopoverLeft(8);
        }
        return kind;
      });
    },
    [],
  );

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  const mentionMatch = useMemo(() => {
    if (!mentionOptions || mentionOptions.length === 0) return null;
    if (mentionDismissedInput !== null && mentionDismissedInput === input) return null;
    const m = input.match(/(?:^|\s)@([^\s@]{0,16})$/);
    if (!m) return null;
    const query = (m[1] || '').toLowerCase();
    const filtered = mentionOptions.filter((opt) =>
      !query ||
      opt.label.toLowerCase().includes(query) ||
      (opt.hint || '').toLowerCase().includes(query) ||
      opt.id.toLowerCase().includes(query),
    ).slice(0, 8);
    if (filtered.length === 0) return null;
    return { rawTail: m[0], query, items: filtered };
  }, [input, mentionDismissedInput, mentionOptions]);

  useEffect(() => {
    setMentionActiveIdx(0);
  }, [mentionMatch?.query]);

  const applyMentionOption = (opt: ComposerMentionOption) => {
    if (!mentionMatch) return;
    setMentionDismissedInput(null);
    if (opt.onSelect) {
      opt.onSelect();
    }
    setInput((prev) => {
      const idx = prev.lastIndexOf('@' + mentionMatch.query);
      if (idx < 0) return prev + opt.insertText;
      return prev.slice(0, idx) + opt.insertText;
    });
    window.setTimeout(() => localTextareaRef.current?.focus(), 20);
  };

  const setTextareaEl = useCallback(
    (el: HTMLTextAreaElement | null) => {
      localTextareaRef.current = el;
      if (composerInputRef && 'current' in composerInputRef) {
        (composerInputRef as { current: HTMLTextAreaElement | null }).current = el;
      }
    },
    [composerInputRef],
  );

  useEffect(() => {
    const el = localTextareaRef.current;
    if (!el || !minimal) return;
    if (!input) {
      if (el.style.height !== '24px') {
        el.style.height = '24px';
      }
      el.style.overflowY = 'hidden';
      return;
    }
    const rafId = window.requestAnimationFrame(() => {
      el.style.height = 'auto';
      const rawScrollHeight = el.scrollHeight;
      const nextHeight = `${Math.min(160, Math.max(24, rawScrollHeight))}px`;
      if (el.style.height !== nextHeight) {
        el.style.height = nextHeight;
      }
      el.style.overflowY = rawScrollHeight > 160 ? 'auto' : 'hidden';
    });
    return () => window.cancelAnimationFrame(rafId);
  }, [input, minimal]);

  useEffect(() => {
    if (!openPopover) return;
    const onOutsideClick = (ev: PointerEvent) => {
      if (composerFormRef.current && !composerFormRef.current.contains(ev.target as Node)) {
        setOpenPopover(null);
      }
    };
    const onKeyDown = (ev: KeyboardEvent) => {
      if (ev.key === 'Escape') setOpenPopover(null);
    };
    window.addEventListener('pointerdown', onOutsideClick, { passive: true });
    window.addEventListener('keydown', onKeyDown);
    return () => {
      window.removeEventListener('pointerdown', onOutsideClick);
      window.removeEventListener('keydown', onKeyDown);
    };
  }, [openPopover]);

  const handlePaste = (e: React.ClipboardEvent<HTMLDivElement>) => {
    const items = e.clipboardData?.items;
    if (!items) return;
    for (const item of Array.from(items)) {
      if (item.type.startsWith('image/')) {
        const file = item.getAsFile();
        if (file) {
          const reader = new FileReader();
          reader.onload = () => {
            if (!mountedRef.current) return;
            if (typeof reader.result === 'string') {
              setPendingImages((prev) => (prev.length >= 4 ? prev : [...prev, reader.result as string]));
            }
          };
          reader.readAsDataURL(file);
        }
      }
    }
  };

  const canSend = Boolean(input.trim() || pendingImages.length);
  const slashOpen = Boolean(slashCommands?.length && /^\/[^\s\n]*$/.test(input));
  const slashQuery = slashOpen ? input.slice(1) : '';
  const voiceActive = Boolean(!callMode && (listening || recordingAudio));
  const voiceLabel = callMode
    ? sending
      ? '语音通话 · 正在生成并合成回复'
      : vadHint
        ? `语音通话 · ${vadHint}`
        : listening
          ? '语音通话 · 正在聆听，说完自动发送'
          : '全双工语音通话已接通'
    : recordingAudio
      ? '正在录音，点击右侧按钮停止并转写'
      : '正在语音识别输入…';

  const permOptions = useMemo(
    () => [
      { id: 'approve' as DesktopAutonomyMode, label: '危险先批', hint: '对外发送、删改文件一律等你点头' },
      { id: 'auto' as DesktopAutonomyMode, label: '常规放行', hint: '低风险读取自动推进，高危仍需确认' },
      { id: 'solo' as DesktopAutonomyMode, label: '静默执行', hint: '按当前项目授权自主推进，少打断你' },
    ],
    [],
  );

  const modelOptions = useMemo(() => {
    const defaultOpt = {
      id: 'default',
      label: '自动派单（路由池）',
      shortLabel: '自动派单',
      hint: activeModelLabel ? `默认 · ${activeModelLabel}` : '按主力/重活路由池自动容灾调度',
    };
    const readyList = (nativeAssistantOptions || []).map((opt) => ({
      id: opt.id,
      label: opt.label,
      shortLabel: opt.label.replace(/\s*原生.*$/, '').replace(/\s*CLI$/, ''),
      hint: opt.hint || '已就绪 · 1 对 1 直连',
    }));
    // Keep currently active selection visible even if just switched before probe settles
    if (nativeAssistant && nativeAssistant !== 'default' && !readyList.some((x) => x.id === nativeAssistant)) {
      readyList.unshift({
        id: nativeAssistant,
        label: nativeAssistant,
        shortLabel: nativeAssistant,
        hint: '当前已选直连引擎',
      });
    }
    return [defaultOpt, ...readyList];
  }, [activeModelLabel, nativeAssistant, nativeAssistantOptions]);

  const thinkOptions = useMemo(
    () => [
      { id: 'natural' as ReplyToneMode, label: '标准', hint: '兼顾陪伴温度与清晰结论' },
      { id: 'concise' as ReplyToneMode, label: '简短', hint: '1~2 句直给重点，干净利落' },
      { id: 'deep' as ReplyToneMode, label: '深度', hint: '展开推理、细节与完整方案' },
    ],
    [],
  );

  const activePermLabel = permOptions.find((o) => o.id === workAutonomyMode)?.label || '危险先批';
  const activeModelShort = modelOptions.find((o) => o.id === nativeAssistant)?.shortLabel || '自动派单';
  const activeThinkLabel = thinkOptions.find((o) => o.id === replyToneMode)?.label || '标准';

  if (minimal) {
    return (
      <div className="nisoo-composer-wrap" onPaste={handlePaste}>
        {voiceActive ? (
          <ComposerVoiceWaveRow
            speakingLevelProp={speakingLevel}
            active={Boolean(listening || recordingAudio || sending)}
            label={voiceLabel}
            durationLabel={callMode ? '通话中' : recordingAudio ? '录音中' : '聆听中'}
            callMode={callMode}
            recordingAudio={recordingAudio}
            minimal
            onToggleCallMode={onToggleCallMode}
            onToggleAudioRecording={onToggleAudioRecording}
            onToggleVoiceInput={onToggleVoiceInput}
          />
        ) : null}

        {slashOpen && slashCommands ? (
          <UiSlashCommandMenu
            open
            items={slashCommands}
            query={slashQuery}
            label="快捷指令"
            className="nisoo-slash-menu"
            onSelect={(id) => {
              setInput('');
              onSlashCommand?.(id);
            }}
            onClose={() => setInput('')}
          />
        ) : null}

        {error ? (
          <div className="assistant-chat-error nisoo-chat-error" role="alert" style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8 }}>
            <span>{error}</span>
            <span style={{ display: 'inline-flex', alignItems: 'center', gap: 6, flexShrink: 0 }}>
              {onRetryError ? (
                <button type="button" className="nisoo-soft-pill-sm" disabled={sending} onClick={onRetryError}>
                  重试
                </button>
              ) : null}
              {onDismissError ? (
                <button type="button" className="nisoo-icon-circle-sm" aria-label="关闭错误提示" onClick={onDismissError}>
                  <X size={12} />
                </button>
              ) : null}
            </span>
          </div>
        ) : null}

        <input
          ref={fileInputRef}
          type="file"
          accept="image/*,.txt,.md,.json,.csv,.ts,.tsx,.js,.py,.go,.yaml,.yml,.log,.html,.css"
          multiple
          hidden
          onChange={(e) => {
            onFileChange(e.target.files);
            e.target.value = '';
          }}
        />

        {pendingImages.length ? (
          <div className="nisoo-pending-strip">
            {pendingImages.map((src, idx) => (
              <div key={idx} className="assistant-pending-thumb">
                <img src={src} alt="待发送图片" />
                <button
                  type="button"
                  aria-label="移除图片"
                  onClick={() => setPendingImages((prev) => prev.filter((_, i) => i !== idx))}
                >
                  <Trash2 size={12} />
                </button>
              </div>
            ))}
          </div>
        ) : null}

        {queuedPrompts && queuedPrompts.length > 0 ? (
          <div className="nisoo-queue-strip" role="status" aria-label="待发送队列">
            <div className="nisoo-queue-head">
              <span className="nisoo-queue-badge">
                <ListPlus size={12} /> 排队中 · {queuedPrompts.length}
              </span>
              <small>当前回复结束后将自动依次发送</small>
            </div>
            <div className="nisoo-queue-items">
              {queuedPrompts.map((item) => (
                <div key={item.id} className="nisoo-queue-item">
                  <span className="nisoo-queue-text">
                    {item.text || '（图片消息）'}
                    {item.imageCount ? ` · ${item.imageCount}图` : ''}
                  </span>
                  <div className="nisoo-queue-ops">
                    {onEditQueued ? (
                      <button
                        type="button"
                        onClick={() => onEditQueued(item.id)}
                        title="带回输入框编辑"
                        aria-label="带回输入框编辑"
                      >
                        <CornerUpLeft size={12} />
                      </button>
                    ) : null}
                    {onRemoveQueued ? (
                      <button
                        type="button"
                        onClick={() => onRemoveQueued(item.id)}
                        title="移出队列"
                        aria-label="移出队列"
                      >
                        <X size={12} />
                      </button>
                    ) : null}
                  </div>
                </div>
              ))}
            </div>
          </div>
        ) : null}

        {quotedSnippet ? (
          <div className="nisoo-composer-quote" role="status">
            <span className="nisoo-composer-quote-text">引用：{quotedSnippet}</span>
            {onClearQuote ? (
              <button type="button" onClick={onClearQuote} aria-label="取消引用" title="取消引用">
                ×
              </button>
            ) : null}
          </div>
        ) : null}

        {contextLabel ? (
          <div className="nisoo-composer-context">{contextLabel}</div>
        ) : null}

        {mentionMatch ? (
          <div className="nisoo-mention-popover" role="listbox" aria-label="快捷召唤角色与记忆">
            <div className="nisoo-mention-head">
              <span>@ 快捷点名 · 角色 / Agent / BOT</span>
              <small>↑↓ 选择 · Enter 确认 · Esc 关闭</small>
            </div>
            <div className="nisoo-mention-list">
              {mentionMatch.items.map((opt, idx) => (
                <button
                  key={opt.id}
                  type="button"
                  role="option"
                  aria-selected={idx === mentionActiveIdx}
                  className={`nisoo-mention-item${idx === mentionActiveIdx ? ' is-active' : ''}`}
                  onMouseDown={(e) => {
                    e.preventDefault();
                    applyMentionOption(opt);
                  }}
                >
                  {opt.avatar ? (
                    <PartnerAvatar
                      id={opt.avatar.partnerId}
                      name={opt.label}
                      platform={opt.avatar.platform}
                      account={opt.avatar.partnerId}
                      avatarDataUri={opt.avatar.avatarDataUri}
                      presence={opt.avatar.presence}
                      size={26}
                    />
                  ) : null}
                  <span className={`nisoo-mention-tag is-${opt.kind || 'persona'}`}>
                    {opt.kind === 'agent'
                      ? 'Agent'
                      : opt.kind === 'bot'
                        ? 'BOT'
                        : opt.kind === 'memory'
                          ? '记忆'
                          : opt.kind === 'action'
                            ? '动作'
                            : '角色'}
                  </span>
                  <strong>{opt.label}</strong>
                  {opt.hint ? <small>{opt.hint}</small> : null}
                </button>
              ))}
            </div>
          </div>
        ) : null}

        <form
          ref={composerFormRef}
          className="nisoo-unified-composer"
          onSubmit={(e) => {
            e.preventDefault();
            if (canSend) {
              void onSendMessage(input.trim() ? undefined : '请帮我看一下这张图片');
            }
          }}
        >
          {openPopover === 'attach' ? (
            <div
              className="nisoo-uc-popover"
              role="menu"
              aria-label="输入附件与上下文"
              style={{ left: `${popoverLeft}px` }}
            >
              <div className="nisoo-uc-popover-head">附件与上下文</div>
              <button
                type="button"
                role="menuitem"
                className="nisoo-uc-popover-item"
                onClick={() => {
                  setOpenPopover(null);
                  fileInputRef.current?.click();
                }}
              >
                <span className="nisoo-uc-popover-icon"><ImagePlus size={14} /></span>
                <span className="nisoo-uc-popover-copy">
                  <strong>上传图片或文件</strong>
                  <small>代码、文档、截图直接挂入本轮</small>
                </span>
              </button>
              {desktopMode ? (
                <button
                  type="button"
                  role="menuitem"
                  className="nisoo-uc-popover-item"
                  onClick={() => {
                    setOpenPopover(null);
                    void onPasteClipboard();
                  }}
                >
                  <span className="nisoo-uc-popover-icon"><ClipboardPaste size={14} /></span>
                  <span className="nisoo-uc-popover-copy">
                    <strong>粘贴剪贴板截图</strong>
                    <small>直接读取剪贴板中的图片</small>
                  </span>
                </button>
              ) : null}
              {desktopMode && onCaptureScreen ? (
                <button
                  type="button"
                  role="menuitem"
                  className="nisoo-uc-popover-item"
                  onClick={() => {
                    setOpenPopover(null);
                    void onCaptureScreen();
                  }}
                >
                  <span className="nisoo-uc-popover-icon"><Camera size={14} /></span>
                  <span className="nisoo-uc-popover-copy">
                    <strong>桌面截屏直问</strong>
                    <small>抓取当前屏幕发给{personaName || '伙伴'}</small>
                  </span>
                </button>
              ) : null}
              {recorderSupported ? (
                <button
                  type="button"
                  role="menuitem"
                  className="nisoo-uc-popover-item"
                  onClick={() => {
                    setOpenPopover(null);
                    void onToggleAudioRecording();
                  }}
                >
                  <span className="nisoo-uc-popover-icon"><Radio size={14} /></span>
                  <span className="nisoo-uc-popover-copy">
                    <strong>{recordingAudio ? '结束录音并转写' : '录音转写（STT）'}</strong>
                    <small>口述长需求自动转文字</small>
                  </span>
                </button>
              ) : null}
              {onToggleProjectRules ? (
                <button
                  type="button"
                  role="menuitemcheckbox"
                  aria-checked={includeProjectRules}
                  className={`nisoo-uc-popover-item${includeProjectRules ? ' is-active' : ''}`}
                  onClick={() => {
                    onToggleProjectRules(!includeProjectRules);
                    setOpenPopover(null);
                  }}
                >
                  <span className="nisoo-uc-popover-icon"><Brain size={14} /></span>
                  <span className="nisoo-uc-popover-copy">
                    <strong>携带{activeProjectName ? `「${activeProjectName}」` : '当前项目'}规则</strong>
                    <small>仅同步已确认项目约定，隔离私聊</small>
                  </span>
                  {includeProjectRules ? <Check size={14} className="nisoo-uc-popover-check" /> : null}
                </button>
              ) : null}
            </div>
          ) : null}

          {openPopover === 'perm' && onChangeWorkAutonomyMode ? (
            <div
              className="nisoo-uc-popover"
              role="menu"
              aria-label="切换执行权限"
              style={{ left: `${popoverLeft}px` }}
            >
              <div className="nisoo-uc-popover-head">执行权限边界</div>
              {permOptions.map((opt) => (
                <button
                  key={opt.id}
                  type="button"
                  role="menuitemradio"
                  aria-checked={workAutonomyMode === opt.id}
                  className={`nisoo-uc-popover-item${workAutonomyMode === opt.id ? ' is-active' : ''}`}
                  onClick={() => {
                    onChangeWorkAutonomyMode(opt.id);
                    setOpenPopover(null);
                  }}
                >
                  <span className="nisoo-uc-popover-copy">
                    <strong>{opt.label}</strong>
                    <small>{opt.hint}</small>
                  </span>
                  {workAutonomyMode === opt.id ? <Check size={14} className="nisoo-uc-popover-check" /> : null}
                </button>
              ))}
            </div>
          ) : null}

          {openPopover === 'model' && onChangeNativeAssistant ? (
            <div
              className="nisoo-uc-popover is-tall"
              role="menu"
              aria-label="切换派单与已就绪引擎"
              style={{ left: `${popoverLeft}px` }}
            >
              <div className="nisoo-uc-popover-head">路由派单与已就绪引擎</div>
              {modelOptions.map((opt) => (
                <button
                  key={opt.id}
                  type="button"
                  role="menuitemradio"
                  aria-checked={nativeAssistant === opt.id}
                  className={`nisoo-uc-popover-item${nativeAssistant === opt.id ? ' is-active' : ''}`}
                  onClick={() => {
                    onChangeNativeAssistant(opt.id);
                    setOpenPopover(null);
                  }}
                >
                  <span className="nisoo-uc-popover-copy">
                    <strong>{opt.label}</strong>
                    <small>{opt.hint}</small>
                  </span>
                  {nativeAssistant === opt.id ? <Check size={14} className="nisoo-uc-popover-check" /> : null}
                </button>
              ))}
              {onOpenAccountsSettings || onOpenSettings ? (
                <button
                  type="button"
                  role="menuitem"
                  className="nisoo-uc-popover-item is-footer-link"
                  onClick={() => {
                    setOpenPopover(null);
                    (onOpenAccountsSettings || onOpenSettings)?.();
                  }}
                >
                  <span className="nisoo-uc-popover-copy">
                    <strong>配置官方账号 / 原生 Bot…</strong>
                    <small>接入后将自动出现在此列表</small>
                  </span>
                </button>
              ) : null}
            </div>
          ) : null}

          {openPopover === 'think' && onChangeReplyToneMode ? (
            <div
              className="nisoo-uc-popover"
              role="menu"
              aria-label="切换思考深度"
              style={{ left: `${popoverLeft}px` }}
            >
              <div className="nisoo-uc-popover-head">思考深度与节奏</div>
              {thinkOptions.map((opt) => (
                <button
                  key={opt.id}
                  type="button"
                  role="menuitemradio"
                  aria-checked={replyToneMode === opt.id}
                  className={`nisoo-uc-popover-item${replyToneMode === opt.id ? ' is-active' : ''}`}
                  onClick={() => {
                    onChangeReplyToneMode(opt.id);
                    setOpenPopover(null);
                  }}
                >
                  <span className="nisoo-uc-popover-copy">
                    <strong>{opt.label}</strong>
                    <small>{opt.hint}</small>
                  </span>
                  {replyToneMode === opt.id ? <Check size={14} className="nisoo-uc-popover-check" /> : null}
                </button>
              ))}
            </div>
          ) : null}

          {openPopover === 'mobile-params' ? (
            <div
              className="nisoo-uc-popover is-mobile-params"
              role="dialog"
              aria-label="对话与派单参数设置"
            >
              <div className="nisoo-uc-popover-head">
                <span>派单与回复参数</span>
              </div>
              {onChangeWorkAutonomyMode ? (
                <div className="nisoo-uc-mp-group">
                  <span className="nisoo-uc-mp-label">执行权限</span>
                  <div className="nisoo-uc-mp-pills">
                    {permOptions.map((opt) => (
                      <button
                        key={opt.id}
                        type="button"
                        className={workAutonomyMode === opt.id ? 'is-active' : undefined}
                        onClick={() => onChangeWorkAutonomyMode(opt.id)}
                      >
                        {opt.label}
                      </button>
                    ))}
                  </div>
                </div>
              ) : null}
              {onChangeNativeAssistant ? (
                <div className="nisoo-uc-mp-group">
                  <span className="nisoo-uc-mp-label">执行引擎</span>
                  <div className="nisoo-uc-mp-pills is-wrap">
                    {modelOptions.slice(0, 6).map((opt) => (
                      <button
                        key={opt.id}
                        type="button"
                        className={nativeAssistant === opt.id ? 'is-active' : undefined}
                        onClick={() => onChangeNativeAssistant(opt.id)}
                      >
                        {opt.shortLabel}
                      </button>
                    ))}
                  </div>
                </div>
              ) : null}
              {onChangeReplyToneMode ? (
                <div className="nisoo-uc-mp-group">
                  <span className="nisoo-uc-mp-label">思考深度</span>
                  <div className="nisoo-uc-mp-pills">
                    {thinkOptions.map((opt) => (
                      <button
                        key={opt.id}
                        type="button"
                        className={replyToneMode === opt.id ? 'is-active' : undefined}
                        onClick={() => onChangeReplyToneMode(opt.id)}
                      >
                        {opt.label}
                      </button>
                    ))}
                  </div>
                </div>
              ) : null}
            </div>
          ) : null}

          <textarea
            id="nisoo-main-composer"
            ref={setTextareaEl}
            rows={1}
            value={input}
            placeholder={
              sending
                ? '正在并行处理中，可直接输入排队续发…'
                : nativeAssistant && nativeAssistant !== 'default'
                  ? `直接向 ${nativeAssistant === 'codex' ? 'Codex CLI' : nativeAssistant === 'claude' ? 'Claude Code' : nativeAssistant === 'muse' ? 'Meta Muse' : nativeAssistant} 下达任务或提问…`
                  : `跟${personaName || '伙伴'}说一句话…聊天或派活都在这`
            }
            aria-label="输入消息"
            onChange={(e) => setInput(e.target.value)}
            onKeyDown={(e) => {
              if (e.nativeEvent.isComposing || e.keyCode === 229) return;
              if (mentionMatch) {
                if (e.key === 'Escape') {
                  e.preventDefault();
                  e.stopPropagation();
                  setMentionDismissedInput(input);
                  return;
                }
                if (e.key === 'ArrowDown') {
                  e.preventDefault();
                  setMentionActiveIdx((i) => (i + 1) % mentionMatch.items.length);
                  return;
                }
                if (e.key === 'ArrowUp') {
                  e.preventDefault();
                  setMentionActiveIdx((i) => (i - 1 + mentionMatch.items.length) % mentionMatch.items.length);
                  return;
                }
                if (e.key === 'Enter' || e.key === 'Tab') {
                  e.preventDefault();
                  const chosen = mentionMatch.items[mentionActiveIdx] || mentionMatch.items[0];
                  if (chosen) applyMentionOption(chosen);
                  return;
                }
              }
              if (slashOpen && e.key === 'Escape') {
                e.preventDefault();
                setInput('');
                return;
              }
              if (
                e.key === 'ArrowUp' &&
                !input &&
                !sending &&
                onRecallLastUserMessage &&
                e.currentTarget.selectionStart === 0 &&
                e.currentTarget.selectionEnd === 0
              ) {
                const prevText = onRecallLastUserMessage();
                if (prevText) {
                  e.preventDefault();
                  setInput(prevText);
                }
                return;
              }
              if (e.key === 'Enter' && !e.shiftKey) {
                e.preventDefault();
                if (canSend) {
                  void onSendMessage(input.trim() ? undefined : '请帮我看一下这张图片');
                }
              }
            }}
          />

          <div className="nisoo-unified-composer-bar">
            <div className="nisoo-uc-controls">
              <button
                type="button"
                className="nisoo-uc-icon-btn"
                onClick={() => {
                  setOpenPopover(null);
                  setMentionDismissedInput(null);
                  setInput((prev) => (prev.endsWith('@') ? prev : `${prev}${prev && !/\s$/.test(prev) ? ' ' : ''}@`));
                  window.setTimeout(() => localTextareaRef.current?.focus(), 10);
                }}
                title="@ 召唤伙伴、记忆或派单"
                aria-label="提及伙伴或记忆"
              >
                <AtSign size={14} strokeWidth={1.9} />
              </button>

              <button
                type="button"
                className={`nisoo-uc-icon-btn${openPopover === 'attach' ? ' is-live' : ''}`}
                onClick={(e) => {
                  if (!desktopMode && !recorderSupported && !onToggleProjectRules) {
                    fileInputRef.current?.click();
                    return;
                  }
                  toggleComposerPopover('attach', e.currentTarget);
                }}
                title="上传图片、文件、截屏或项目规则"
                aria-label="添加附件与上下文"
                aria-expanded={openPopover === 'attach'}
              >
                <Paperclip size={14} strokeWidth={1.9} />
              </button>

              {(onChangeWorkAutonomyMode || onChangeNativeAssistant || onChangeReplyToneMode) ? (
                <button
                  type="button"
                  className={`nisoo-uc-mobile-params-btn${openPopover === 'mobile-params' ? ' is-open' : ''}`}
                  onClick={(e) => toggleComposerPopover('mobile-params', e.currentTarget)}
                  aria-label="展开对话与派单参数"
                  aria-expanded={openPopover === 'mobile-params'}
                >
                  <SlidersHorizontal size={12} aria-hidden="true" />
                  <span>{activePermLabel} · {activeModelShort}</span>
                  <ChevronDown size={11} aria-hidden="true" />
                </button>
              ) : null}

              {onChangeWorkAutonomyMode ? (
                <button
                  type="button"
                  className={`nisoo-uc-chip-btn${openPopover === 'perm' ? ' is-open' : ''}`}
                  onClick={(e) => toggleComposerPopover('perm', e.currentTarget)}
                  title="执行权限边界"
                  aria-label="切换执行权限"
                  aria-haspopup="menu"
                  aria-expanded={openPopover === 'perm'}
                >
                  <strong className="nisoo-uc-chip-v">{activePermLabel}</strong>
                  <ChevronDown size={11} aria-hidden="true" />
                </button>
              ) : null}

              {onChangeNativeAssistant ? (
                <button
                  type="button"
                  className={`nisoo-uc-chip-btn${openPopover === 'model' ? ' is-open' : ''}`}
                  onClick={(e) => toggleComposerPopover('model', e.currentTarget)}
                  title={activeModelLabel ? `模型与原生派单 · 当前模型：${activeModelLabel}` : '模型与原生派单'}
                  aria-label={activeModelLabel ? `切换当前执行模型（当前：${activeModelLabel}）` : '切换当前执行模型'}
                  aria-haspopup="menu"
                  aria-expanded={openPopover === 'model'}
                >
                  <strong className="nisoo-uc-chip-v">{activeModelShort}</strong>
                  <ChevronDown size={11} aria-hidden="true" />
                </button>
              ) : null}

              {onChangeReplyToneMode ? (
                <button
                  type="button"
                  className={`nisoo-uc-chip-btn${openPopover === 'think' ? ' is-open' : ''}`}
                  onClick={(e) => toggleComposerPopover('think', e.currentTarget)}
                  title="思考深度与节奏"
                  aria-label="切换回复思考深度"
                  aria-haspopup="menu"
                  aria-expanded={openPopover === 'think'}
                >
                  <strong className="nisoo-uc-chip-v">{activeThinkLabel}</strong>
                  <ChevronDown size={11} aria-hidden="true" />
                </button>
              ) : null}
            </div>

            <div className="nisoo-uc-right">
              {recordingAudio ? (
                <button
                  type="button"
                  className="nisoo-uc-icon-btn is-live"
                  onClick={() => void onToggleAudioRecording()}
                  title="停止录音并转写"
                  aria-label="停止录音并转写"
                >
                  <Radio size={15} />
                </button>
              ) : speechSupported ? (
                <button
                  type="button"
                  className={`nisoo-uc-icon-btn${listening ? ' is-live' : ''}`}
                  onClick={onToggleVoiceInput}
                  title={listening ? '停止语音输入' : '语音输入'}
                  aria-label={listening ? '停止语音输入' : '语音输入'}
                >
                  {listening ? <MicOff size={15} /> : <Mic size={15} />}
                </button>
              ) : recorderSupported ? (
                <button
                  type="button"
                  className="nisoo-uc-icon-btn"
                  onClick={() => void onToggleAudioRecording()}
                  title="语音录音转写"
                  aria-label="语音录音转写"
                >
                  <Mic size={15} />
                </button>
              ) : null}

              {sending && canSend ? (
                <button
                  type="submit"
                  className="nisoo-queue-send-btn"
                  title="加入待发送队列，当前回复结束后自动发送"
                  aria-label="加入待发送队列"
                >
                  <ListPlus size={14} strokeWidth={2.2} />
                </button>
              ) : null}

              {sending ? (
                <button
                  type="button"
                  className="nisoo-uc-send-btn is-stop"
                  onClick={onStopGeneration}
                  title="停止生成"
                  aria-label="停止生成"
                >
                  <Square size={11} fill="currentColor" />
                </button>
              ) : (
                <button
                  type="submit"
                  className="nisoo-uc-send-btn"
                  disabled={!canSend}
                  title="发送消息 (Enter)"
                  aria-label="发送消息"
                >
                  <ArrowUp size={15} strokeWidth={2.2} />
                </button>
              )}
            </div>
          </div>
        </form>
      </div>
    );
  }

  return (
    <div className="nisoo-stage-composer-wrap" onPaste={handlePaste}>
      {voiceActive ? (
        <ComposerVoiceWaveRow
          speakingLevelProp={speakingLevel}
          active={Boolean(listening || recordingAudio || sending)}
          label={voiceLabel}
          durationLabel={callMode ? '通话中' : recordingAudio ? '录音中' : '聆听中'}
          callMode={callMode}
          recordingAudio={recordingAudio}
          minimal={false}
          onToggleCallMode={onToggleCallMode}
          onToggleAudioRecording={onToggleAudioRecording}
          onToggleVoiceInput={onToggleVoiceInput}
        />
      ) : null}

      {slashOpen && slashCommands ? (
        <UiSlashCommandMenu
          open
          items={slashCommands}
          query={slashQuery}
          label="快捷指令"
          className="nisoo-slash-menu"
          onSelect={(id) => {
            setInput('');
            onSlashCommand?.(id);
          }}
          onClose={() => setInput('')}
        />
      ) : null}

      {error ? (
        <div className="assistant-chat-error" role="alert" style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8 }}>
          <span>{error}</span>
          <span style={{ display: 'inline-flex', alignItems: 'center', gap: 6, flexShrink: 0 }}>
            {onRetryError ? (
              <button type="button" className="nisoo-soft-pill-sm" disabled={sending} onClick={onRetryError}>
                重试
              </button>
            ) : null}
            {onDismissError ? (
              <button type="button" className="nisoo-icon-circle-sm" aria-label="关闭错误提示" onClick={onDismissError}>
                <X size={12} />
              </button>
            ) : null}
          </span>
        </div>
      ) : null}

      <input
        ref={fileInputRef}
        type="file"
        accept="image/*"
        multiple
        hidden
        onChange={(e) => {
          onFileChange(e.target.files);
          e.target.value = '';
        }}
      />

      <UiAiComposer
        value={input}
        onValueChange={(next) => setInput(next)}
        onSubmit={(txt) => void onSendMessage(txt)}
        onStop={onStopGeneration}
        busy={sending}
        context={contextLabel}
        placeholder={`跟${personaName || '助手'}说点什么，或拖入代码/图片/文件交给她处理…（Enter 发送，Shift+Enter 换行）`}
        suggestions={suggestions}
        attachments={
          pendingImages.length ? (
            <div className="assistant-pending-images">
              {pendingImages.map((src, idx) => (
                <div key={idx} className="assistant-pending-thumb">
                  <img src={src} alt="待发送图片" />
                  <button
                    type="button"
                    aria-label="移除图片"
                    onClick={() => setPendingImages((prev) => prev.filter((_, i) => i !== idx))}
                  >
                    <Trash2 size={12} />
                  </button>
                </div>
              ))}
              {!input.trim() && !sending ? (
                <UiButton
                  type="button"
                  size="sm"
                  variant="primary"
                  onClick={() => void onSendMessage('请帮我看一下这张图片')}
                >
                  发送图片 ↗
                </UiButton>
              ) : null}
            </div>
          ) : undefined
        }
        tools={
          <div className="nisoo-composer-tools">
            <UiButton
              type="button"
              variant="ghost"
              size="icon-sm"
              onClick={() => fileInputRef.current?.click()}
              disabled={sending}
              title="发送图片"
              aria-label="发送图片"
            >
              <ImagePlus size={15} />
            </UiButton>
            {desktopMode ? (
              <>
                <UiButton
                  type="button"
                  variant="ghost"
                  size="icon-sm"
                  onClick={() => void onPasteClipboard()}
                  disabled={sending}
                  title="粘贴剪贴板截图或文本"
                  aria-label="粘贴剪贴板截图或文本"
                >
                  <ClipboardPaste size={15} />
                </UiButton>
                {onCaptureScreen ? (
                  <UiButton
                    type="button"
                    variant="ghost"
                    size="icon-sm"
                    onClick={() => void onCaptureScreen()}
                    disabled={sending}
                    title="桌面截屏直问（Alt+Shift+S）"
                    aria-label="桌面截屏直问"
                  >
                    <Camera size={15} />
                  </UiButton>
                ) : null}
              </>
            ) : null}
            {speechSupported ? (
              <UiButton
                type="button"
                variant={listening ? 'secondary' : 'ghost'}
                size="icon-sm"
                onClick={onToggleVoiceInput}
                disabled={sending}
                title={listening ? '停止语音输入' : '语音输入'}
                aria-label={listening ? '停止语音输入' : '语音输入'}
              >
                {listening ? <MicOff size={15} /> : <Mic size={15} />}
              </UiButton>
            ) : null}
            {recorderSupported ? (
              <UiButton
                type="button"
                variant={recordingAudio ? 'secondary' : 'ghost'}
                size="icon-sm"
                onClick={() => void onToggleAudioRecording()}
                disabled={sending}
                title={recordingAudio ? '结束录音并转写' : '录音转写（Whisper/STT）'}
                aria-label={recordingAudio ? '结束录音并转写' : '录音转写'}
              >
                <Radio size={15} />
              </UiButton>
            ) : null}
          </div>
        }
      />
    </div>
  );
});
