export type MuseWorkspaceTab = 'chat' | 'homestead' | 'presence' | 'space' | 'goals' | 'partners' | 'agents';
export type NisooShellMode = 'chat' | 'work';

export type ChatAttachment = {
  kind?: string;
  name?: string;
  url?: string;
  path?: string;
  mimeType?: string;
  avatarCandidateId?: string;
  avatarLabel?: string;
  avatarApplied?: boolean;
  prompt?: string;
};

export type CompanionActivityItem = {
  id: string;
  personaId: string;
  kind: string;
  title: string;
  detail: string;
  mediaUrl?: string;
  createdAt: string;
};

export type ChatAutoCapture = {
  reminder?: {
    id: string;
    title: string;
    message: string;
    triggerAt: string;
  };
  memory?: {
    id: string;
    title: string;
    content: string;
  };
};

export type PartyTurnReply = {
  personaId: string;
  personaName: string;
  text: string;
  moodLabel?: string;
  innerThought?: string;
  voiceId?: string;
};

export type WebReadMeta = {
  url: string;
  title: string;
  charCount?: number;
  savedDocId?: string;
};

export type ArtifactPreviewItem = {
  title: string;
  language: 'html' | 'svg' | 'mcp-app';
  code: string;
};

export type UsedMemoryRef = {
  id: string;
  summary: string;
  kind?: string;
  personaId: string;
  scopeKind: string;
  scopeReference: string;
  updatedAt?: string;
};

export type ChatToolStep = {
  id: string;
  name: string;
  label: string;
  summary?: string;
  status: 'running' | 'done' | 'error' | 'waiting_approval' | string;
  output?: string;
  durationMs?: number;
};

export type ChatMessage = {
  id: string;
  role: 'user' | 'assistant';
  text: string;
  mood?: string;
  innerThought?: string;
  segments?: string[];
  statusText?: string;
  interrupted?: boolean;
  toolSteps?: ChatToolStep[];
  images?: string[];
  attachments?: ChatAttachment[];
  autoCaptured?: ChatAutoCapture;
  partyReplies?: PartyTurnReply[];
  webRead?: WebReadMeta;
  usedMemories?: UsedMemoryRef[];
  createdAt: number;
};

export type CompanionSession = {
  id: string;
  personaId: string;
  projectId?: string;
  engineId?: string;
  nativeThreadId?: string;
  isEphemeral?: boolean;
  mode?: 'work' | 'chitchat' | '';
  title: string;
  styleId: string;
  pinned: boolean;
  bubbleMode: boolean;
  autoTts: boolean;
  messageCount: number;
  lastMessagePreview: string;
  updatedAt: string;
};

export type StylePreset = {
  id: string;
  name: string;
  tagline?: string;
  custom?: boolean;
};

export type CompanionStateInfo = {
  mood: string;
  moodLabel: string;
  timeOfDay: string;
  memoryCount: number;
};

export type SpeechRecognitionLike = {
  lang: string;
  interimResults: boolean;
  maxAlternatives: number;
  onresult: ((event: { results: ArrayLike<ArrayLike<{ transcript: string }>> }) => void) | null;
  onerror: ((event: { error?: string }) => void) | null;
  onend: (() => void) | null;
  start: () => void;
  stop: () => void;
};

export const BUILTIN_PARTY_OPTIONS = [
  { id: 'party_rational', name: '林墨 · 理性拆解官' },
  { id: 'party_spark', name: '小葵 · 灵感气氛组' },
] as const;
