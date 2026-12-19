import { type SlashCommandItem } from '@ai-design-system/react';
import {
  forwardRef,
  memo,
  type RefObject,
  type SetStateAction,
  useCallback,
  useImperativeHandle,
  useLayoutEffect,
  useRef,
  useState,
} from 'react';
import {
  AgentAiComposer,
  type ComposerMentionOption,
  type QueuedPromptPreview,
  type ReplyToneMode,
} from './AgentAiComposer';

export type ComposerSubmitPayload = {
  text: string;
  rawText: string;
  images: string[];
};

export type ChatComposerHostHandle = {
  focus: (selection?: { start: number; end: number }) => void;
  setDraft: (next: SetStateAction<string>) => void;
  appendDraft: (text: string, separator?: string) => void;
  getDraft: () => string;
  setQuote: (snippet: string) => void;
  addPendingImages: (uris: string[]) => void;
  restoreDraftIfEmpty: (backup: { text: string; images: string[] }) => void;
  clearQuote: () => void;
};

type ChatComposerHostProps = {
  draftStorageKey: string;
  trackingScope: string;
  error: string;
  sending: boolean;
  desktopMode: boolean;
  speechSupported: boolean;
  listening: boolean;
  recorderSupported: boolean;
  recordingAudio: boolean;
  callMode?: boolean;
  vadHint?: string;
  contextLabel?: string;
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
  composerInputRef: RefObject<HTMLTextAreaElement | null>;
  onFileChange: (files: FileList | null) => void;
  onPasteClipboard: () => Promise<void> | void;
  onCaptureScreen?: () => Promise<void> | void;
  onToggleVoiceInput: () => void;
  onToggleAudioRecording: () => Promise<void> | void;
  onToggleCallMode?: () => void;
  onSubmitDraft: (payload: ComposerSubmitPayload) => Promise<void> | void;
  onStopGeneration: () => void;
  onRetryError?: () => void;
  onDismissError?: () => void;
};

function persistDraftSync(key: string, value: string): void {
  if (typeof window === 'undefined' || !key) return;
  try {
    if (value.trim()) {
      window.sessionStorage.setItem(key, value);
    } else {
      window.sessionStorage.removeItem(key);
    }
  } catch {
    // storage unavailable
  }
}

function readDraftSync(key: string): string {
  if (typeof window === 'undefined' || !key) return '';
  try {
    return window.sessionStorage.getItem(key) || '';
  } catch {
    return '';
  }
}

/**
 * Isolates high-frequency `input`, `pendingImages`, and `quotedSnippet` state
 * from `AssistantChatPage` so typing never re-renders the chat page or history,
 * while preserving synchronous `sessionStorage` draft persistence & party isolation.
 */
export const ChatComposerHost = memo(
  forwardRef<ChatComposerHostHandle, ChatComposerHostProps>(function ChatComposerHost(
    {
      draftStorageKey,
      trackingScope,
      error,
      sending,
      desktopMode,
      speechSupported,
      listening,
      recorderSupported,
      recordingAudio,
      callMode = false,
      vadHint = '',
      contextLabel,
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
      onSubmitDraft,
      onStopGeneration,
      onRetryError,
      onDismissError,
    },
    ref,
  ) {
    const [input, setInputRaw] = useState(() => readDraftSync(draftStorageKey));
    const [pendingImages, setPendingImages] = useState<string[]>([]);
    const [quotedSnippet, setQuotedSnippet] = useState('');

    const inputRef = useRef(input);
    inputRef.current = input;
    const pendingImagesRef = useRef(pendingImages);
    pendingImagesRef.current = pendingImages;
    const quotedSnippetRef = useRef(quotedSnippet);
    quotedSnippetRef.current = quotedSnippet;
    const draftKeyRef = useRef(draftStorageKey);
    draftKeyRef.current = draftStorageKey;

    useLayoutEffect(() => {
      const saved = readDraftSync(draftStorageKey);
      inputRef.current = saved;
      setInputRaw(saved);
      setQuotedSnippet('');
      setPendingImages([]);
    }, [draftStorageKey, trackingScope]);

    const setInput = useCallback((next: SetStateAction<string>) => {
      setInputRaw((prev) => {
        const resolved = typeof next === 'function' ? next(prev) : next;
        inputRef.current = resolved;
        persistDraftSync(draftKeyRef.current, resolved);
        return resolved;
      });
    }, []);

    const clearQuote = useCallback(() => {
      setQuotedSnippet('');
    }, []);

    useImperativeHandle(
      ref,
      () => ({
        focus(selection) {
          window.setTimeout(() => {
            const el = composerInputRef.current;
            if (!el) return;
            el.focus();
            if (selection) {
              el.setSelectionRange(selection.start, selection.end);
            }
          }, 40);
        },
        setDraft(next) {
          setInput(next);
        },
        appendDraft(text, separator = '\n') {
          if (!text) return;
          setInput((prev) => (prev ? `${prev}${separator}${text}` : text));
        },
        getDraft() {
          return inputRef.current;
        },
        setQuote(snippet) {
          setQuotedSnippet(snippet);
        },
        addPendingImages(uris) {
          if (!uris.length) return;
          setPendingImages((prev) => {
            if (prev.length >= 4) return prev;
            return [...prev, ...uris].slice(0, 4);
          });
        },
        restoreDraftIfEmpty(backup) {
          if (backup.text) {
            setInput((cur) => (cur.trim() ? cur : backup.text));
          }
          if (backup.images.length) {
            setPendingImages((cur) => (cur.length ? cur : backup.images));
          }
        },
        clearQuote() {
          setQuotedSnippet('');
        },
      }),
      [composerInputRef, setInput],
    );

    const handleSendMessage = useCallback(
      async (overrideText?: string) => {
        const rawTrimmed = (overrideText ?? inputRef.current).trim();
        const activeQuote = quotedSnippetRef.current.trim();
        const trimmed =
          activeQuote && rawTrimmed ? `> 引用：${activeQuote}\n\n${rawTrimmed}` : rawTrimmed;
        const imagesToSend = pendingImagesRef.current;
        if (!trimmed && !imagesToSend.length) return;

        inputRef.current = '';
        setInputRaw('');
        setPendingImages([]);
        setQuotedSnippet('');
        persistDraftSync(draftKeyRef.current, '');

        await onSubmitDraft({
          text: trimmed,
          rawText: rawTrimmed,
          images: imagesToSend,
        });
      },
      [onSubmitDraft],
    );

    return (
      <AgentAiComposer
        minimal={minimal}
        error={error}
        pendingImages={pendingImages}
        setPendingImages={setPendingImages}
        sending={sending}
        input={input}
        setInput={setInput}
        desktopMode={desktopMode}
        speechSupported={speechSupported}
        listening={listening}
        recorderSupported={recorderSupported}
        recordingAudio={recordingAudio}
        callMode={callMode}
        vadHint={vadHint}
        contextLabel={contextLabel}
        quotedSnippet={quotedSnippet}
        onClearQuote={clearQuote}
        onRecallLastUserMessage={onRecallLastUserMessage}
        queuedPrompts={queuedPrompts}
        onRemoveQueued={onRemoveQueued}
        onEditQueued={onEditQueued}
        replyToneMode={replyToneMode}
        onChangeReplyToneMode={onChangeReplyToneMode}
        nativeAssistant={nativeAssistant}
        onChangeNativeAssistant={onChangeNativeAssistant}
        nativeAssistantOptions={nativeAssistantOptions}
        activeProjectName={activeProjectName}
        includeProjectRules={includeProjectRules}
        onToggleProjectRules={onToggleProjectRules}
        setupHint={setupHint}
        slashCommands={slashCommands}
        onSlashCommand={onSlashCommand}
        mentionOptions={mentionOptions}
        fileInputRef={fileInputRef}
        composerInputRef={composerInputRef}
        onFileChange={onFileChange}
        onPasteClipboard={onPasteClipboard}
        onCaptureScreen={onCaptureScreen}
        onToggleVoiceInput={onToggleVoiceInput}
        onToggleAudioRecording={onToggleAudioRecording}
        onToggleCallMode={onToggleCallMode}
        onSendMessage={handleSendMessage}
        onStopGeneration={onStopGeneration}
        onRetryError={onRetryError}
        onDismissError={onDismissError}
      />
    );
  }),
);
