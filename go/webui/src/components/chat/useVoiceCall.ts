import { type Dispatch, type MutableRefObject, type SetStateAction, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { apiRequest, fetchAuthenticatedAudioUrl, resolveApiUrl } from '../../lib/api';
import { voiceRoutePath } from '../../lib/voiceRoute';
import { speakingLevelStore } from './speakingLevelStore';
import type { ChatMessage, SpeechRecognitionLike } from './types';
import { inferSentenceEmotion, type ExpressionEmotion } from './voiceSentenceEmotion';

const ECHO_GUARD_MS = 700;
const EMOTION_REST_MS = 5000;
const MIC_CONSTRAINTS: MediaStreamConstraints = {
  audio: {
    echoCancellation: true,
    noiseSuppression: true,
    autoGainControl: true,
    channelCount: 1,
  },
};

export type ActiveVoiceSource = 'primary' | 'spare' | 'text' | null;

type TtsQueueItem = {
  text: string;
  msgId: string;
  personaId?: string;
  voiceId?: string;
  emotion?: ExpressionEmotion;
};

type PrefetchedAudio = {
  source: 'primary' | 'spare' | 'text';
  audioHandle?: { url: string; revoke: () => void };
  fallbackMessage?: string;
};

function getSpeechConstructor(): (new () => SpeechRecognitionLike) | null {
  if (typeof window === 'undefined') return null;
  const win = window as unknown as {
    SpeechRecognition?: new () => SpeechRecognitionLike;
    webkitSpeechRecognition?: new () => SpeechRecognitionLike;
  };
  return win.SpeechRecognition || win.webkitSpeechRecognition || null;
}

export function useVoiceCall({
  personaId,
  selectedVoiceId,
  selectedVoiceEngine,
  sendingRef,
  setInput,
  setError,
  setAutoTts,
  onSendTranscript,
}: {
  personaId: string;
  selectedVoiceId: string;
  selectedVoiceEngine: string;
  sendingRef: MutableRefObject<boolean>;
  setInput: Dispatch<SetStateAction<string>>;
  setError: Dispatch<SetStateAction<string>>;
  setAutoTts: Dispatch<SetStateAction<boolean>>;
  onSendTranscript: (text: string) => Promise<void> | void;
}) {
  const [listening, setListening] = useState(false);
  const [recordingAudio, setRecordingAudio] = useState(false);
  const [speakingMsgId, setSpeakingMsgId] = useState('');
  const [speakingPersonaId, setSpeakingPersonaId] = useState('');
  const [voiceSource, setVoiceSource] = useState<ActiveVoiceSource>(null);
  const [activeEmotion, setActiveEmotion] = useState<ExpressionEmotion>('neutral');
  const [callMode, setCallMode] = useState(false);
  const [vadHint, setVadHint] = useState('');

  const recognitionRef = useRef<SpeechRecognitionLike | null>(null);
  const mediaRecorderRef = useRef<MediaRecorder | null>(null);
  const recordingStreamRef = useRef<MediaStream | null>(null);
  const audioPlayerRef = useRef<HTMLAudioElement | null>(null);
  const activePlaybackCleanupRef = useRef<(() => void) | null>(null);
  const ttsAbortRef = useRef<AbortController | null>(null);
  const sttAbortRef = useRef<AbortController | null>(null);
  const lipSyncTimerRef = useRef<number | null>(null);
  const lipSyncRafRef = useRef<number>(0);
  const lipSyncCtxRef = useRef<AudioContext | null>(null);
  const lipSyncNodesRef = useRef<{ source: MediaElementAudioSourceNode; analyser: AnalyserNode } | null>(null);
  const pendingTimersRef = useRef<Set<number>>(new Set());
  const emotionRestTimerRef = useRef<number | null>(null);
  const unmountedRef = useRef(false);
  const lastLevelCommitRef = useRef<{ value: number; at: number }>({ value: 0, at: 0 });
  const callModeRef = useRef(false);
  const ttsQueueRef = useRef<TtsQueueItem[]>([]);
  const ttsBusyRef = useRef(false);
  const ttsGenRef = useRef(0);
  const turnLockedSpareRef = useRef<{ msgId: string; locked: boolean }>({ msgId: '', locked: false });
  const recordingLockRef = useRef(false);
  const vadCleanupRef = useRef<(() => void) | null>(null);
  const bargeInCleanupRef = useRef<(() => void) | null>(null);
  const onSendRef = useRef(onSendTranscript);
  const startCallListeningRef = useRef<() => void>(() => {});

  useEffect(() => {
    unmountedRef.current = false;
    return () => {
      unmountedRef.current = true;
    };
  }, []);

  useEffect(() => {
    onSendRef.current = onSendTranscript;
  });

  const scheduleTimeout = useCallback((fn: () => void, delayMs: number) => {
    if (typeof window === 'undefined' || unmountedRef.current) return;
    const id = window.setTimeout(() => {
      pendingTimersRef.current.delete(id);
      if (!unmountedRef.current) fn();
    }, delayMs);
    pendingTimersRef.current.add(id);
  }, []);

  const clearPendingTimers = useCallback(() => {
    if (typeof window === 'undefined') return;
    pendingTimersRef.current.forEach((id) => window.clearTimeout(id));
    pendingTimersRef.current.clear();
  }, []);

  const commitSpeakingLevel = useCallback((next: number, force = false) => {
    if (unmountedRef.current) return;
    if (!force && typeof document !== 'undefined' && document.hidden) return;
    const clamped = next <= 0.005 ? 0 : Math.min(1, next);
    const now = typeof performance !== 'undefined' ? performance.now() : Date.now();
    const prev = lastLevelCommitRef.current;
    if (!force) {
      if (now - prev.at < 80) return;
      if (Math.abs(clamped - prev.value) < 0.04 && (clamped === 0) === (prev.value === 0)) return;
    } else if (clamped === prev.value) {
      return;
    }
    lastLevelCommitRef.current = { value: clamped, at: now };
    speakingLevelStore.set(clamped);
  }, []);

  const speechSupported = useMemo(() => Boolean(getSpeechConstructor()), []);
  const recorderSupported = useMemo(
    () => typeof window !== 'undefined' && typeof MediaRecorder !== 'undefined' && Boolean(navigator.mediaDevices?.getUserMedia),
    [],
  );

  const stopLipSyncMeter = useCallback(() => {
    if (lipSyncRafRef.current && typeof window !== 'undefined') {
      window.cancelAnimationFrame(lipSyncRafRef.current);
      lipSyncRafRef.current = 0;
    }
    if (lipSyncTimerRef.current !== null && typeof window !== 'undefined') {
      window.clearInterval(lipSyncTimerRef.current);
      lipSyncTimerRef.current = null;
    }
    if (lipSyncNodesRef.current) {
      try {
        lipSyncNodesRef.current.source.disconnect();
        lipSyncNodesRef.current.analyser.disconnect();
      } catch {
        // ignore disconnect errors
      }
      lipSyncNodesRef.current = null;
    }
    commitSpeakingLevel(0, true);
  }, [commitSpeakingLevel]);

  const startLipSyncForAudio = useCallback((audio: HTMLAudioElement) => {
    stopLipSyncMeter();
    if (typeof window === 'undefined') return;
    let analyser: AnalyserNode | null = null;
    let timeData: Float32Array<ArrayBuffer> | null = null;
    try {
      const AudioCtx = window.AudioContext || (window as unknown as { webkitAudioContext?: typeof AudioContext }).webkitAudioContext;
      if (AudioCtx) {
        let ctx = lipSyncCtxRef.current;
        if (!ctx || ctx.state === 'closed') {
          ctx = new AudioCtx();
          lipSyncCtxRef.current = ctx;
        }
        if (ctx.state === 'suspended') {
          void ctx.resume().catch(() => {});
        }
        const source = ctx.createMediaElementSource(audio);
        analyser = ctx.createAnalyser();
        analyser.fftSize = 256;
        source.connect(analyser);
        analyser.connect(ctx.destination);
        lipSyncNodesRef.current = { source, analyser };
        timeData = new Float32Array(analyser.fftSize);
      }
    } catch {
      analyser = null;
      timeData = null;
    }
    // Exponential rAF smoothing (level = level * 0.7 + cur * 0.3) matching natural voice energy.
    let smoothed = 0;
    const tick = () => {
      if (unmountedRef.current) return;
      if (typeof document === 'undefined' || !document.hidden) {
        let cur = 0;
        if (analyser && timeData) {
          analyser.getFloatTimeDomainData(timeData);
          let sumSq = 0;
          for (let i = 0; i < timeData.length; i++) {
            const v = timeData[i];
            sumSq += v * v;
          }
          const rms = Math.sqrt(sumSq / timeData.length);
          cur = Math.min(1, rms * 3.8);
        }
        smoothed = smoothed * 0.7 + cur * 0.3;
        speakingLevelStore.set(smoothed < 0.008 ? 0 : smoothed);
      }
      lipSyncRafRef.current = window.requestAnimationFrame(tick);
    };
    lipSyncRafRef.current = window.requestAnimationFrame(tick);
  }, [stopLipSyncMeter]);

  const startLipSyncFallback = useCallback(() => {
    stopLipSyncMeter();
    if (typeof window === 'undefined') return;
    let phase = 0;
    lipSyncTimerRef.current = window.setInterval(() => {
      if (typeof document !== 'undefined' && document.hidden) return;
      phase += 0.75;
      commitSpeakingLevel(0.24 + Math.abs(Math.sin(phase)) * 0.62);
    }, 90);
  }, [commitSpeakingLevel, stopLipSyncMeter]);

  const stopVadLoop = useCallback(() => {
    if (vadCleanupRef.current) {
      vadCleanupRef.current();
      vadCleanupRef.current = null;
    }
  }, []);

  const stopBargeInMonitor = useCallback(() => {
    if (bargeInCleanupRef.current) {
      bargeInCleanupRef.current();
      bargeInCleanupRef.current = null;
    }
  }, []);

  const stopAudioPlayback = useCallback(() => {
    ttsGenRef.current += 1;
    ttsQueueRef.current = [];
    ttsBusyRef.current = false;
    ttsAbortRef.current?.abort();
    ttsAbortRef.current = null;
    stopBargeInMonitor();
    stopLipSyncMeter();
    if (audioPlayerRef.current) {
      const player = audioPlayerRef.current;
      player.onended = null;
      player.onerror = null;
      player.pause();
      player.removeAttribute('src');
      player.load();
      audioPlayerRef.current = null;
    }
    // Always invoke active playback cleanup so Blob ObjectURLs revoke and drainTtsQueue Promise resolves.
    if (activePlaybackCleanupRef.current) {
      const cleanup = activePlaybackCleanupRef.current;
      activePlaybackCleanupRef.current = null;
      cleanup();
    }
    if (typeof window !== 'undefined' && 'speechSynthesis' in window) {
      window.speechSynthesis.cancel();
    }
    if (emotionRestTimerRef.current !== null && typeof window !== 'undefined') {
      window.clearTimeout(emotionRestTimerRef.current);
      emotionRestTimerRef.current = null;
    }
    if (!unmountedRef.current) {
      setSpeakingMsgId('');
      setSpeakingPersonaId('');
      setVoiceSource(null);
      setActiveEmotion('neutral');
    }
  }, [stopBargeInMonitor, stopLipSyncMeter]);

  // A recording and its eventual response belong to one character only.
  const recordingEpoch=useRef(0);
  useEffect(()=>{
    recordingEpoch.current++;
    callModeRef.current=false;
    sttAbortRef.current?.abort();
    sttAbortRef.current=null;
    setCallMode(false);setListening(false);setRecordingAudio(false);setVadHint('');
    stopVadLoop();
    clearPendingTimers();
    stopBargeInMonitor();
    if(recognitionRef.current){recognitionRef.current.onresult=null;try { recognitionRef.current.stop(); } catch { /* already stopped */ }}
    const current=mediaRecorderRef.current;
    if(current && current.state!=='inactive') current.stop();
  },[personaId,stopVadLoop,clearPendingTimers,stopBargeInMonitor]);
  const recordingRoute = useCallback(async () => {
    const epoch = recordingEpoch.current;
    try {
      if (!personaId) throw new Error();
      const route = await apiRequest<{version:string;ready:boolean}>(voiceRoutePath('stt', personaId));
      if (route.ready && route.version) return route.version;
      if (epoch === recordingEpoch.current && !unmountedRef.current) setError('录音转写已关闭或连接不可用，请使用文字输入。');
    } catch {
      if (epoch === recordingEpoch.current && !unmountedRef.current) setError('无法确认录音转写设置，请稍后重试。');
    }
  }, [personaId, setError]);

  const startVadFallback = useCallback(async () => {
    if (!callModeRef.current || sendingRef.current) return;
    stopVadLoop();
    const epoch = recordingEpoch.current;
    const endCall = (reason?: string) => {
      if (epoch !== recordingEpoch.current || unmountedRef.current) return;
      callModeRef.current = false;
      setCallMode(false);
      setVadHint('');
      setListening(false);
      if (reason) setError(reason);
    };
    if (!recorderSupported) return endCall('当前环境不支持录音。');
    const version = await recordingRoute();
    if (epoch !== recordingEpoch.current || !callModeRef.current || unmountedRef.current) return;
    if (!version) return endCall();
    let stream: MediaStream;
    try {
      stream = await navigator.mediaDevices.getUserMedia(MIC_CONSTRAINTS);
    } catch {
      return endCall('未获取麦克风权限，请检查系统设置。');
    }
    if (unmountedRef.current || !callModeRef.current || epoch!==recordingEpoch.current) {
      stream.getTracks().forEach((t) => t.stop());
      return;
    }
    const AudioCtx = window.AudioContext || (window as unknown as { webkitAudioContext?: typeof AudioContext }).webkitAudioContext;
    if (!AudioCtx) {
      stream.getTracks().forEach((t) => t.stop());
      return endCall('当前环境不支持静音断句。');
    }
    let audioCtx: AudioContext | null = null;
    let analyser: AnalyserNode;
    let recorder: MediaRecorder;
    try {
      audioCtx = new AudioCtx();
      const source = audioCtx.createMediaStreamSource(stream);
      analyser = audioCtx.createAnalyser();
      analyser.fftSize = 1024;
      source.connect(analyser);
      recorder = new MediaRecorder(stream);
    } catch {
      stream.getTracks().forEach((t) => t.stop());
      if (audioCtx) void audioCtx.close().catch(() => {});
      return endCall('当前环境无法启动静音断句录音。');
    }
    const buf = new Float32Array(analyser.fftSize);
    const chunks: BlobPart[] = [];
    let spokeAt = 0;
    let lastLoudAt = 0;
    let stopped = false;

    recorder.ondataavailable = (ev) => {
      if (ev.data.size > 0) chunks.push(ev.data);
    };
    recorder.onstop = async () => {
      if (unmountedRef.current || !callModeRef.current || epoch!==recordingEpoch.current || spokeAt === 0 || chunks.length === 0) return;
      const blob = new Blob(chunks, { type: recorder.mimeType || 'audio/webm' });
      if (blob.size < 800) return endCall('录音过短，请重试。');
      const form = new FormData();
      form.append('file', blob, 'vad.webm');
      form.append('personaId',personaId);form.append('routeVersion',version);
      try {
        const {text}=await apiRequest<{text:string}>('/api/v1/voice/stt',{method:'POST',body:form});
        if (epoch!==recordingEpoch.current || unmountedRef.current || !callModeRef.current)return;
        if(text?.trim()){void onSendRef.current(text.trim());return;}
      } catch(err){
        return endCall(err instanceof Error ? err.message : '转写失败，请使用文字输入。');
      }
      if (callModeRef.current && !sendingRef.current && !unmountedRef.current) {
        scheduleTimeout(() => startCallListeningRef.current(), 300);
      }
    };

    const cleanup = () => {
      if (stopped) return;
      stopped = true;
      window.clearInterval(timer);
      if (recorder.state !== 'inactive') {
        try { recorder.stop(); } catch { /* ignore */ }
      }
      stream.getTracks().forEach((t) => t.stop());
      void audioCtx?.close().catch(() => {});
      setListening(false);
    };
    vadCleanupRef.current = cleanup;
    setListening(true);
    setVadHint('正在通过静音断句聆听（VAD）…');
    recorder.start();

    const timer = window.setInterval(() => {
      if (!callModeRef.current || sendingRef.current) {
        cleanup();
        return;
      }
      analyser.getFloatTimeDomainData(buf);
      let sum = 0;
      for (let i = 0; i < buf.length; i++) sum += buf[i] * buf[i];
      const rms = Math.sqrt(sum / buf.length);
      const now = Date.now();
      if (rms > 0.025) {
        if (spokeAt === 0) spokeAt = now;
        lastLoudAt = now;
      } else if (spokeAt > 0 && now - lastLoudAt > 1300) {
        cleanup();
      }
    }, 120);
  }, [recorderSupported, sendingRef, stopVadLoop,personaId,recordingRoute,setError,scheduleTimeout]);

  const startCallListening = useCallback(() => {
    if (!callModeRef.current || sendingRef.current) return;
    const SpeechCtor = getSpeechConstructor();
    if (!SpeechCtor) {
      void startVadFallback();
      return;
    }
    setVadHint('');
    try { recognitionRef.current?.stop(); } catch { /* ignore */ }
    const rec = new SpeechCtor();
    rec.lang = 'zh-CN';
    rec.interimResults = false;
    rec.maxAlternatives = 1;
    rec.onresult = (event) => {
      const chunk = event.results?.[0]?.[0]?.transcript?.trim();
      setListening(false);
      if (chunk) {
        void onSendRef.current(chunk);
      } else if (callModeRef.current && !sendingRef.current) {
        scheduleTimeout(() => startCallListeningRef.current(), 350);
      }
    };
    rec.onerror = () => setListening(false);
    rec.onend = () => setListening(false);
    recognitionRef.current = rec;
    setListening(true);
    try {
      rec.start();
    } catch {
      setListening(false);
    }
  }, [sendingRef, startVadFallback]);

  useEffect(() => {
    startCallListeningRef.current = startCallListening;
  }, [startCallListening]);

  const startBargeInMonitor = useCallback(async () => {
    if (!callModeRef.current || !recorderSupported || bargeInCleanupRef.current) return;
    let stream: MediaStream;
    try {
      stream = await navigator.mediaDevices.getUserMedia(MIC_CONSTRAINTS);
    } catch {
      return;
    }
    if (unmountedRef.current || !callModeRef.current || !ttsBusyRef.current) {
      stream.getTracks().forEach((t) => t.stop());
      return;
    }
    const AudioCtx = window.AudioContext || (window as unknown as { webkitAudioContext?: typeof AudioContext }).webkitAudioContext;
    if (!AudioCtx) {
      stream.getTracks().forEach((t) => t.stop());
      return;
    }
    let ctx: AudioContext | null = null;
    let analyser: AnalyserNode;
    try {
      ctx = new AudioCtx();
      const src = ctx.createMediaStreamSource(stream);
      analyser = ctx.createAnalyser();
      analyser.fftSize = 512;
      src.connect(analyser);
    } catch {
      stream.getTracks().forEach((t) => t.stop());
      if (ctx) void ctx.close().catch(() => {});
      return;
    }
    const buf = new Float32Array(analyser.fftSize);
    let speechHits = 0;
    let timer = 0;
    const cleanup = () => {
      if (timer) window.clearInterval(timer);
      stream.getTracks().forEach((t) => t.stop());
      void ctx?.close().catch(() => {});
    };
    bargeInCleanupRef.current = cleanup;
    timer = window.setInterval(() => {
      if (!callModeRef.current || !ttsBusyRef.current) {
        stopBargeInMonitor();
        return;
      }
      analyser.getFloatTimeDomainData(buf);
      let sum = 0;
      for (let i = 0; i < buf.length; i++) sum += buf[i] * buf[i];
      const rms = Math.sqrt(sum / buf.length);
      if (rms > 0.065) {
        speechHits += 1;
        if (speechHits >= 3) {
          setVadHint('检测到插话，已打断并切入聆听');
          stopAudioPlayback();
          scheduleTimeout(() => startCallListeningRef.current(), 80);
        }
      } else {
        speechHits = 0;
      }
    }, 90);
  }, [recorderSupported, stopAudioPlayback, stopBargeInMonitor]);

  const drainTtsQueue = useCallback(async () => {
    if (ttsBusyRef.current) return;
    ttsBusyRef.current = true;
    const gen = ttsGenRef.current;
    if (emotionRestTimerRef.current !== null && typeof window !== 'undefined') {
      window.clearTimeout(emotionRestTimerRef.current);
      emotionRestTimerRef.current = null;
    }
    if (callModeRef.current) {
      void startBargeInMonitor();
    }

    const inferEngine = (vid: string): string => {
      const trimmed = (vid || '').trim();
      if (!trimmed) return selectedVoiceEngine || '';
      if (trimmed.includes('-') && trimmed.endsWith('Neural')) return 'edge';
      if (/^[0-9a-f]{24,64}$/i.test(trimmed)) return 'fish';
      return selectedVoiceEngine || '';
    };

    const prefetchSentence = async (item: TtsQueueItem, signal: AbortSignal): Promise<PrefetchedAudio> => {
      if (turnLockedSpareRef.current.msgId !== item.msgId) {
        turnLockedSpareRef.current = { msgId: item.msgId, locked: false };
      }
      // Once this turn degrades to spare voice, stay on spare for the rest of the reply
      // so one reply never bounces back and forth between two different voices.
      if (turnLockedSpareRef.current.locked) {
        return { source: 'spare' };
      }
      const targetPersona = item.personaId || personaId;
      const targetVoice = item.voiceId || selectedVoiceId;
      try {
        const res = await apiRequest<{ ok: boolean; audioUrl?: string; fallback?: string; message?: string }>(
          '/api/v1/voice/tts',
          {
            method: 'POST',
            signal,
            body: JSON.stringify({
              text: item.text,
              chatPlayback: true,
              personaId: targetPersona,
              voice: targetVoice,
              engine: inferEngine(item.voiceId || ''),
            }),
          },
        );
        if (signal.aborted || unmountedRef.current || gen !== ttsGenRef.current) {
          return { source: 'text' };
        }
        if (res.fallback === 'text') {
          return { source: 'text', fallbackMessage: res.message || '朗读不可用，已保留文字。' };
        }
        if (res.ok && res.audioUrl) {
          let audioHandle: { url: string; revoke: () => void };
          try {
            audioHandle = await fetchAuthenticatedAudioUrl(res.audioUrl);
          } catch {
            audioHandle = { url: resolveApiUrl(res.audioUrl), revoke: () => {} };
          }
          if (signal.aborted || unmountedRef.current || gen !== ttsGenRef.current) {
            audioHandle.revoke();
            return { source: 'text' };
          }
          return { source: 'primary', audioHandle };
        }
        turnLockedSpareRef.current = { msgId: item.msgId, locked: true };
        return { source: 'spare' };
      } catch (err) {
        if (err instanceof Error && err.name === 'AbortError') {
          return { source: 'text' };
        }
        turnLockedSpareRef.current = { msgId: item.msgId, locked: true };
        return { source: 'spare' };
      }
    };

    const turnController = new AbortController();
    ttsAbortRef.current = turnController;
    let prefetchedNext: { item: TtsQueueItem; promise: Promise<PrefetchedAudio> } | null = null;

    try {
      while (ttsQueueRef.current.length > 0 || prefetchedNext) {
        if (unmountedRef.current || gen !== ttsGenRef.current) break;

        let currentItem: TtsQueueItem | undefined;
        let currentPromise: Promise<PrefetchedAudio>;
        if (prefetchedNext) {
          currentItem = prefetchedNext.item;
          currentPromise = prefetchedNext.promise;
          prefetchedNext = null;
        } else {
          currentItem = ttsQueueRef.current.shift();
          if (!currentItem || !currentItem.text.trim()) continue;
          currentPromise = prefetchSentence(currentItem, turnController.signal);
        }

        // Kick off parallel prefetch of the next sentence right before waiting/playing this one.
        if (ttsQueueRef.current.length > 0) {
          const lookahead = ttsQueueRef.current.shift();
          if (lookahead && lookahead.text.trim()) {
            prefetchedNext = {
              item: lookahead,
              promise: prefetchSentence(lookahead, turnController.signal),
            };
          }
        }

        const targetPersona = currentItem.personaId || personaId;
        setSpeakingMsgId(currentItem.msgId);
        setSpeakingPersonaId(targetPersona);
        setActiveEmotion(currentItem.emotion || inferSentenceEmotion(currentItem.text));

        const fetched = await currentPromise;
        if (unmountedRef.current || gen !== ttsGenRef.current) {
          fetched.audioHandle?.revoke();
          break;
        }

        if (fetched.source === 'text' && fetched.fallbackMessage) {
          setVoiceSource('text');
          setError(fetched.fallbackMessage);
          ttsQueueRef.current = [];
          break;
        }

        if (fetched.source === 'primary' && fetched.audioHandle) {
          setVoiceSource('primary');
          const handle = fetched.audioHandle;
          await new Promise<void>((resolve) => {
            let settled = false;
            const finish = () => {
              if (settled) return;
              settled = true;
              if (activePlaybackCleanupRef.current === finish) {
                activePlaybackCleanupRef.current = null;
              }
              stopLipSyncMeter();
              handle.revoke();
              resolve();
            };
            activePlaybackCleanupRef.current = finish;
            const audio = new Audio(handle.url);
            audioPlayerRef.current = audio;
            startLipSyncForAudio(audio);
            audio.onended = finish;
            audio.onerror = finish;
            audio.play().catch(finish);
          });
          continue;
        }

        if (fetched.source === 'spare' && typeof window !== 'undefined' && 'speechSynthesis' in window) {
          setVoiceSource('spare');
          const textToSpeak = currentItem.text.replace(/```[\s\S]*?```/g, '代码片段');
          await new Promise<void>((resolve) => {
            let settled = false;
            const finish = () => {
              if (settled) return;
              settled = true;
              if (activePlaybackCleanupRef.current === finish) {
                activePlaybackCleanupRef.current = null;
              }
              stopLipSyncMeter();
              resolve();
            };
            activePlaybackCleanupRef.current = finish;
            const utter = new SpeechSynthesisUtterance(textToSpeak);
            utter.lang = 'zh-CN';
            utter.rate = 1.05;
            startLipSyncFallback();
            utter.onend = finish;
            utter.onerror = finish;
            window.speechSynthesis.speak(utter);
          });
        }
      }
    } finally {
      if (ttsAbortRef.current === turnController) {
        ttsAbortRef.current = null;
      }
      if (prefetchedNext) {
        void prefetchedNext.promise.then((res) => res.audioHandle?.revoke()).catch(() => {});
      }
      if (gen === ttsGenRef.current) {
        ttsBusyRef.current = false;
        stopBargeInMonitor();
        stopLipSyncMeter();
        setSpeakingMsgId('');
        setSpeakingPersonaId('');
        setVoiceSource(null);
        // Smoothly return facial expression to neutral after 5s of post-reply rest.
        if (typeof window !== 'undefined' && !unmountedRef.current) {
          emotionRestTimerRef.current = window.setTimeout(() => {
            emotionRestTimerRef.current = null;
            if (!unmountedRef.current && !ttsBusyRef.current) {
              setActiveEmotion('neutral');
            }
          }, EMOTION_REST_MS);
        }
        // 700ms post-speech echo-fade guard before reopening microphone to prevent self-hearing.
        if (callModeRef.current && !sendingRef.current && !unmountedRef.current) {
          scheduleTimeout(() => {
            if (callModeRef.current && !sendingRef.current && !ttsBusyRef.current && !unmountedRef.current) {
              startCallListeningRef.current();
            }
          }, ECHO_GUARD_MS);
        }
      }
    }
  }, [personaId, scheduleTimeout, setError, selectedVoiceEngine, selectedVoiceId, sendingRef, startBargeInMonitor, startLipSyncFallback, startLipSyncForAudio, stopBargeInMonitor, stopLipSyncMeter]);

  const enqueueTtsText = useCallback((chunk: string, msgId: string, opts?: { personaId?: string; voiceId?: string; emotion?: ExpressionEmotion }) => {
    const clean = chunk.trim();
    if (!clean) return;
    ttsQueueRef.current.push({
      text: clean,
      msgId,
      personaId: opts?.personaId,
      voiceId: opts?.voiceId,
      emotion: opts?.emotion || inferSentenceEmotion(clean),
    });
    void drainTtsQueue();
  }, [drainTtsQueue]);

  const speakMessage = useCallback(async (msg: ChatMessage, opts?: { text?: string; personaId?: string; voiceId?: string }) => {
    const text = (opts?.text ?? msg.text ?? '').trim();
    if (!text) return;
    if (speakingMsgId === msg.id && !opts?.text) {
      stopAudioPlayback();
      return;
    }
    stopAudioPlayback();
    if (!opts?.text && msg.partyReplies && msg.partyReplies.length > 0) {
      msg.partyReplies.forEach((turn) => {
        if (turn.text.trim()) {
          enqueueTtsText(turn.text, msg.id, { personaId: turn.personaId, voiceId: turn.voiceId });
        }
      });
      return;
    }
    enqueueTtsText(text, msg.id, opts);
  }, [enqueueTtsText, speakingMsgId, stopAudioPlayback]);

  const toggleAudioRecording = useCallback(async () => {
    if (recordingAudio && mediaRecorderRef.current) {
      mediaRecorderRef.current.stop();
      setRecordingAudio(false);
      return;
    }
    if (recordingLockRef.current) return;
    recordingLockRef.current = true;
    const epoch=recordingEpoch.current;
    try {
      const version=await recordingRoute();
      if(!version || epoch!==recordingEpoch.current || unmountedRef.current)return;
      const stream = await navigator.mediaDevices.getUserMedia(MIC_CONSTRAINTS);
      if (unmountedRef.current || epoch!==recordingEpoch.current) {
        stream.getTracks().forEach((tr) => tr.stop());
        return;
      }
      recordingStreamRef.current = stream;
      const recorder = new MediaRecorder(stream);
      const captured:BlobPart[]=[];
      recorder.ondataavailable = (ev) => {
        if (ev.data.size > 0) captured.push(ev.data);
      };
      recorder.onstop = async () => {
        stream.getTracks().forEach((tr) => tr.stop());
        if (recordingStreamRef.current === stream) {
          recordingStreamRef.current = null;
        }
        const chunks = captured;
        if (unmountedRef.current || epoch!==recordingEpoch.current) return;
        const blob = new Blob(chunks, { type: recorder.mimeType || 'audio/webm' });
        if (blob.size === 0) return;
        const form = new FormData();
        form.append('file', blob, 'voice.webm');
        form.append('personaId',personaId);form.append('routeVersion',version);
        const sttController = new AbortController();
        sttAbortRef.current = sttController;
        try {
          const {text}=await apiRequest<{text:string}>('/api/v1/voice/stt',{method:'POST',body:form,signal:sttController.signal});
          if (!unmountedRef.current && epoch===recordingEpoch.current && text) setInput(prev=>prev?`${prev} ${text}`:text);
        } catch(err){
          if (err instanceof Error && err.name === 'AbortError') return;
          if (!unmountedRef.current && epoch===recordingEpoch.current) setError(err instanceof Error?err.message:'转写失败，请使用文字输入。');
        } finally {
          if (sttAbortRef.current === sttController) sttAbortRef.current = null;
        }
      };
      mediaRecorderRef.current = recorder;
      recorder.start();
      setRecordingAudio(true);
    } catch {
      if (epoch !== recordingEpoch.current || unmountedRef.current) return;
      recordingStreamRef.current?.getTracks().forEach(track => track.stop());
      setError('无法打开麦克风权限，请检查系统设置。');
    } finally {
      recordingLockRef.current = false;
    }
  }, [personaId,recordingRoute,recordingAudio, setError, setInput]);

  const toggleVoiceInput = useCallback(() => {
    if (listening && recognitionRef.current) {
      recognitionRef.current.stop();
      setListening(false);
      return;
    }
    const SpeechCtor = getSpeechConstructor();
    if (!SpeechCtor) {
      void toggleAudioRecording();
      return;
    }
    const rec = new SpeechCtor();
    rec.lang = 'zh-CN';
    rec.interimResults = false;
    rec.maxAlternatives = 1;
    rec.onresult = (event) => {
      const chunk = event.results?.[0]?.[0]?.transcript?.trim();
      if (chunk) setInput((prev) => (prev ? `${prev} ${chunk}` : chunk));
    };
    rec.onerror = () => setListening(false);
    rec.onend = () => setListening(false);
    recognitionRef.current = rec;
    setListening(true);
    try {
      rec.start();
    } catch {
      setListening(false);
    }
  }, [listening, setInput, toggleAudioRecording]);

  const toggleCallMode = useCallback(() => {
    if (callModeRef.current) {
      recordingEpoch.current++;
      if (recognitionRef.current) recognitionRef.current.onresult = null;
      clearPendingTimers();
      callModeRef.current = false;
      setCallMode(false);
      setVadHint('');
      try { recognitionRef.current?.stop(); } catch { /* ignore */ }
      stopVadLoop();
      setListening(false);
      stopAudioPlayback();
      return;
    }
    callModeRef.current = true;
    setCallMode(true);
    setAutoTts(true);
    startCallListening();
  }, [setAutoTts, startCallListening, stopAudioPlayback, stopVadLoop, clearPendingTimers]);

  const resumeCallAfterRound = useCallback(() => {
    if (callModeRef.current && !ttsBusyRef.current && ttsQueueRef.current.length === 0) {
      scheduleTimeout(() => {
        if (callModeRef.current && !ttsBusyRef.current && !sendingRef.current && !unmountedRef.current) {
          startCallListeningRef.current();
        }
      }, ECHO_GUARD_MS);
    }
  }, [scheduleTimeout, sendingRef]);

  useEffect(() => () => {
    clearPendingTimers();
    if (emotionRestTimerRef.current !== null && typeof window !== 'undefined') {
      window.clearTimeout(emotionRestTimerRef.current);
      emotionRestTimerRef.current = null;
    }
    sttAbortRef.current?.abort();
    sttAbortRef.current = null;
    stopBargeInMonitor();
    stopVadLoop();
    stopAudioPlayback();
    if (lipSyncCtxRef.current) {
      void lipSyncCtxRef.current.close().catch(() => {});
      lipSyncCtxRef.current = null;
    }
    if (recognitionRef.current) {
      recognitionRef.current.onresult = null;
      recognitionRef.current.onerror = null;
      recognitionRef.current.onend = null;
      try { recognitionRef.current.stop(); } catch { /* ignore */ }
      recognitionRef.current = null;
    }
    if (mediaRecorderRef.current && mediaRecorderRef.current.state !== 'inactive') {
      try { mediaRecorderRef.current.stop(); } catch { /* ignore */ }
    }
    mediaRecorderRef.current = null;
    if (recordingStreamRef.current) {
      recordingStreamRef.current.getTracks().forEach((tr) => tr.stop());
      recordingStreamRef.current = null;
    }
  }, [clearPendingTimers, stopAudioPlayback, stopBargeInMonitor, stopVadLoop]);

  return {
    listening,
    recordingAudio,
    speakingMsgId,
    speakingPersonaId,
    voiceSource,
    activeEmotion,
    callMode,
    callModeRef,
    vadHint,
    speechSupported,
    recorderSupported,
    ttsBusyRef,
    enqueueTtsText,
    stopAudioPlayback,
    speakMessage,
    toggleVoiceInput,
    toggleAudioRecording,
    toggleCallMode,
    resumeCallAfterRound,
  };
}
