import {
  UiAiComposer,
  UiButton,
  UiGlowBorder,
  UiSlashCommandMenu,
  UiVoiceWaveBar,
  type SlashCommandItem,
} from '@ai-design-system/react';
import {
  ArrowUp,
  Camera,
  ClipboardPaste,
  CornerUpLeft,
  ImagePlus,
  ListPlus,
  Mic,
  MicOff,
  Plus,
  Radio,
  SlidersHorizontal,
  Sparkles,
  Square,
  Trash2,
  X,
} from 'lucide-react';
import { type Dispatch, memo, type RefObject, type SetStateAction, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useSpeakingLevel } from './speakingLevelStore';

export type ReplyToneMode = 'natural' | 'concise' | 'deep';

export type ComposerMentionOption = {
  id: string;
  label: string;
  hint?: string;
  kind?: 'persona' | 'memory' | 'action';
  insertText: string;
  onSelect?: () => void;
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
    <div className="muse-voice-wave-row" role="status">
      <UiVoiceWaveBar
        active={active}
        levels={voiceLevels}
        label={label}
        durationLabel={durationLabel}
        className="muse-voice-wave"
      />
      {callMode && onToggleCallMode ? (
        <button type="button" className="muse-voice-stop-pill" onClick={onToggleCallMode}>
          挂断
        </button>
      ) : minimal ? (
        recordingAudio ? (
          <button type="button" className="muse-voice-stop-pill" onClick={() => void onToggleAudioRecording()}>
            停止录音
          </button>
        ) : (
          <button type="button" className="muse-voice-stop-pill" onClick={onToggleVoiceInput}>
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
  activeProjectName,
  includeProjectRules = true,
  onToggleProjectRules,
  setupHint,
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
  nativeAssistantOptions?: Array<{ id: string; label: string }>;
  activeProjectName?: string;
  includeProjectRules?: boolean;
  onToggleProjectRules?: (enabled: boolean) => void;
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
  const [menuOpen, setMenuOpen] = useState(false);
  const [mentionActiveIdx, setMentionActiveIdx] = useState(0);
  const localTextareaRef = useRef<HTMLTextAreaElement | null>(null);
  const menuWrapRef = useRef<HTMLDivElement | null>(null);
  const mountedRef = useRef(true);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  const mentionMatch = useMemo(() => {
    if (!mentionOptions || mentionOptions.length === 0) return null;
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
  }, [input, mentionOptions]);

  useEffect(() => {
    setMentionActiveIdx(0);
  }, [mentionMatch?.query]);

  const applyMentionOption = (opt: ComposerMentionOption) => {
    if (!mentionMatch) return;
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
    if (!menuOpen) return;
    const onOutsideClick = (ev: PointerEvent) => {
      if (menuWrapRef.current && !menuWrapRef.current.contains(ev.target as Node)) {
        setMenuOpen(false);
      }
    };
    const onKeyDown = (ev: KeyboardEvent) => {
      if (ev.key === 'Escape') setMenuOpen(false);
    };
    window.addEventListener('pointerdown', onOutsideClick, { passive: true });
    window.addEventListener('keydown', onKeyDown);
    return () => {
      window.removeEventListener('pointerdown', onOutsideClick);
      window.removeEventListener('keydown', onKeyDown);
    };
  }, [menuOpen]);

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
  const toneInfo = REPLY_TONE_META[replyToneMode] || REPLY_TONE_META.natural;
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

  if (minimal) {
    return (
      <div className="muse-composer-wrap" onPaste={handlePaste}>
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
            className="muse-slash-menu"
            onSelect={(id) => {
              setInput('');
              onSlashCommand?.(id);
            }}
            onClose={() => setInput('')}
          />
        ) : null}

        {error ? (
          <div className="assistant-chat-error muse-chat-error" role="alert" style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8 }}>
            <span>{error}</span>
            <span style={{ display: 'inline-flex', alignItems: 'center', gap: 6, flexShrink: 0 }}>
              {onRetryError ? (
                <button type="button" className="muse-soft-pill-sm" disabled={sending} onClick={onRetryError}>
                  重试
                </button>
              ) : null}
              {onDismissError ? (
                <button type="button" className="muse-icon-circle-sm" aria-label="关闭错误提示" onClick={onDismissError}>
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
          <div className="muse-pending-strip">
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

        {setupHint ? (
          <div className="muse-setup-inline-pill" role="status">
            <span className="muse-setup-inline-dot" aria-hidden="true" />
            <span className="muse-setup-inline-text">连接模型后即可对话</span>
            <button type="button" className="muse-setup-inline-cta" onClick={setupHint.onOpenSetup}>
              <SlidersHorizontal size={12} /> 连接模型
            </button>
            <button
              type="button"
              className="muse-setup-inline-close"
              onClick={setupHint.onDismiss}
              aria-label="收起配置提示"
              title="稍后再说"
            >
              <X size={13} />
            </button>
          </div>
        ) : null}

        {queuedPrompts && queuedPrompts.length > 0 ? (
          <div className="muse-queue-strip" role="status" aria-label="待发送队列">
            <div className="muse-queue-head">
              <span className="muse-queue-badge">
                <ListPlus size={12} /> 排队中 · {queuedPrompts.length}
              </span>
              <small>当前回复结束后将自动依次发送</small>
            </div>
            <div className="muse-queue-items">
              {queuedPrompts.map((item) => (
                <div key={item.id} className="muse-queue-item">
                  <span className="muse-queue-text">
                    {item.text || '（图片消息）'}
                    {item.imageCount ? ` · ${item.imageCount}图` : ''}
                  </span>
                  <div className="muse-queue-ops">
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
          <div className="muse-composer-quote" role="status">
            <span className="muse-composer-quote-text">引用：{quotedSnippet}</span>
            {onClearQuote ? (
              <button type="button" onClick={onClearQuote} aria-label="取消引用" title="取消引用">
                ×
              </button>
            ) : null}
          </div>
        ) : null}

        {contextLabel ? (
          <div className="muse-composer-context">{contextLabel}</div>
        ) : null}

        {mentionMatch ? (
          <div className="muse-mention-popover" role="listbox" aria-label="快捷召唤角色与记忆">
            <div className="muse-mention-head">
              <span>@ 快捷召唤 · 角色 / 记忆档案</span>
              <small>↑↓ 选择 · Enter 确认</small>
            </div>
            <div className="muse-mention-list">
              {mentionMatch.items.map((opt, idx) => (
                <button
                  key={opt.id}
                  type="button"
                  role="option"
                  aria-selected={idx === mentionActiveIdx}
                  className={`muse-mention-item${idx === mentionActiveIdx ? ' is-active' : ''}`}
                  onMouseDown={(e) => {
                    e.preventDefault();
                    applyMentionOption(opt);
                  }}
                >
                  <span className={`muse-mention-tag is-${opt.kind || 'persona'}`}>
                    {opt.kind === 'memory' ? '记忆' : opt.kind === 'action' ? '动作' : '角色'}
                  </span>
                  <strong>{opt.label}</strong>
                  {opt.hint ? <small>{opt.hint}</small> : null}
                </button>
              ))}
            </div>
          </div>
        ) : null}

        <UiGlowBorder
          paused={!sending && !callMode}
          duration={sending ? 3.2 : 4.8}
          className={`muse-composer-glow${sending || callMode ? ' is-active' : ''}`}
        >
        <form
          className="muse-composer-pill is-meta-dock"
          onSubmit={(e) => {
            e.preventDefault();
            if (canSend) {
              void onSendMessage(input.trim() ? undefined : '请帮我看一下这张图片');
            }
          }}
        >
          <textarea
            id="muse-main-composer"
            ref={setTextareaEl}
            rows={1}
            value={input}
            placeholder={
              sending
                ? '正在回复中，直接输入并回车即可自动排队续发…'
                : '随便聊聊，键入 @ 召唤角色/记忆，或 / 唤起快捷指令…'
            }
            aria-label="输入消息"
            onChange={(e) => setInput(e.target.value)}
            onKeyDown={(e) => {
              if (e.nativeEvent.isComposing || e.keyCode === 229) return;
              if (mentionMatch) {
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

          <div className="muse-composer-toolbar">
            <div className="muse-composer-left">
              <div className="muse-composer-plus-wrap" ref={menuWrapRef}>
                <button
                  type="button"
                  className={`muse-plus-btn${menuOpen ? ' is-open' : ''}`}
                  onClick={() => {
                    if (!desktopMode && !recorderSupported) {
                      fileInputRef.current?.click();
                      return;
                    }
                    setMenuOpen((v) => !v);
                  }}
                  title="上传图片、文件或截屏"
                  aria-label="更多输入工具"
                  aria-expanded={menuOpen}
                >
                  <Plus size={17} strokeWidth={2.1} />
                </button>

                {menuOpen ? (
                  <div className="muse-attach-popover" role="menu" aria-label="输入附件与工具">
                    <button
                      type="button"
                      role="menuitem"
                      onClick={() => {
                        setMenuOpen(false);
                        fileInputRef.current?.click();
                      }}
                    >
                      <ImagePlus size={15} /> 上传图片或文件
                    </button>
                    {desktopMode ? (
                      <button
                        type="button"
                        role="menuitem"
                        onClick={() => {
                          setMenuOpen(false);
                          void onPasteClipboard();
                        }}
                      >
                        <ClipboardPaste size={15} /> 粘贴剪贴板截图
                      </button>
                    ) : null}
                    {desktopMode && onCaptureScreen ? (
                      <button
                        type="button"
                        role="menuitem"
                        onClick={() => {
                          setMenuOpen(false);
                          void onCaptureScreen();
                        }}
                      >
                        <Camera size={15} /> 桌面截屏直问
                      </button>
                    ) : null}
                    {recorderSupported ? (
                      <button
                        type="button"
                        role="menuitem"
                        onClick={() => {
                          setMenuOpen(false);
                          void onToggleAudioRecording();
                        }}
                      >
                        <Radio size={15} /> {recordingAudio ? '结束录音并转写' : '录音转写（Whisper/STT）'}
                      </button>
                    ) : null}
                  </div>
                ) : null}
              </div>

              {onChangeReplyToneMode ? (
                <button
                  type="button"
                  className={`muse-tone-chip${replyToneMode !== 'natural' ? ' is-custom' : ''}`}
                  onClick={() => onChangeReplyToneMode(toneInfo.next)}
                  title={toneInfo.hint}
                  aria-label={`当前回复节奏：${toneInfo.label}，点击切换`}
                >
                  <Sparkles size={12} strokeWidth={2} />
                  <span>{toneInfo.label}</span>
                </button>
              ) : null}

              {onChangeNativeAssistant ? (
                <label className="nisoo-composer-native-chip" title="选择由 Nisoo 默认对话或本机原生编程助手执行">
                  <span>助手</span>
                  <select
                    aria-label="切换当前执行助手"
                    value={nativeAssistant}
                    onChange={(e) => onChangeNativeAssistant(e.target.value)}
                  >
                    <option value="default">Nisoo 默认</option>
                    <option value="codex">Codex 原生</option>
                    <option value="dsh">DSH 原生</option>
                    <option value="antigravity">Antigravity (ACP)</option>
                    <option value="workbuddy">WorkBuddy Code (ACP)</option>
                    <option value="claude">Claude Code (ACP)</option>
                    <option value="gemini">Gemini CLI (ACP)</option>
                    {(nativeAssistantOptions || [])
                      .filter((opt) => !['default', 'codex', 'dsh', 'antigravity', 'workbuddy', 'claude', 'gemini'].includes(opt.id))
                      .map((opt) => (
                        <option key={opt.id} value={opt.id}>{opt.label}</option>
                      ))}
                  </select>
                </label>
              ) : null}

              {nativeAssistant !== 'default' && onToggleProjectRules ? (
                <label className="nisoo-composer-native-chip" title="仅共享当前项目的已确认规则，不含角色私人闲聊">
                  <input
                    type="checkbox"
                    checked={includeProjectRules}
                    onChange={(e) => onToggleProjectRules(e.target.checked)}
                  />
                  <span>{activeProjectName ? `${activeProjectName} 规则` : '项目规则'}</span>
                </label>
              ) : null}
            </div>

            <div className="muse-composer-right">
              {recordingAudio ? (
                <button
                  type="button"
                  className="muse-mic-btn is-live"
                  onClick={() => void onToggleAudioRecording()}
                  title="停止录音并转写"
                  aria-label="停止录音并转写"
                >
                  <Radio size={16} />
                </button>
              ) : speechSupported ? (
                <button
                  type="button"
                  className={`muse-mic-btn${listening ? ' is-live' : ''}`}
                  onClick={onToggleVoiceInput}
                  title={listening ? '停止语音输入' : '语音输入'}
                  aria-label={listening ? '停止语音输入' : '语音输入'}
                >
                  {listening ? <MicOff size={16} /> : <Mic size={16} />}
                </button>
              ) : recorderSupported ? (
                <button
                  type="button"
                  className="muse-mic-btn"
                  onClick={() => void onToggleAudioRecording()}
                  title="语音录音转写"
                  aria-label="语音录音转写"
                >
                  <Mic size={16} />
                </button>
              ) : null}

              {sending && canSend ? (
                <button
                  type="submit"
                  className="muse-queue-send-btn"
                  title="加入待发送队列，当前回复结束后自动发送"
                  aria-label="加入待发送队列"
                >
                  <ListPlus size={15} strokeWidth={2.2} />
                </button>
              ) : null}

              {sending ? (
                <button
                  type="button"
                  className="muse-send-btn is-stop"
                  onClick={onStopGeneration}
                  title="停止生成"
                  aria-label="停止生成"
                >
                  <Square size={12} fill="currentColor" />
                </button>
              ) : canSend ? (
                <button
                  type="submit"
                  className="muse-send-btn"
                  title="发送消息 (Enter)"
                  aria-label="发送消息"
                >
                  <ArrowUp size={16} strokeWidth={2.3} />
                </button>
              ) : null}
            </div>
          </div>
        </form>
        </UiGlowBorder>
      </div>
    );
  }

  return (
    <div className="erdai-composer-wrap" onPaste={handlePaste}>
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
          className="muse-slash-menu"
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
              <button type="button" className="muse-soft-pill-sm" disabled={sending} onClick={onRetryError}>
                重试
              </button>
            ) : null}
            {onDismissError ? (
              <button type="button" className="muse-icon-circle-sm" aria-label="关闭错误提示" onClick={onDismissError}>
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
        placeholder="跟阿栖说点什么，或拖入代码/图片/文件交给她处理…（Enter 发送，Shift+Enter 换行）"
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
          <div className="erdai-composer-tools">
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
