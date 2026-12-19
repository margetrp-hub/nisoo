import { useCallback, useEffect, useRef, useState } from 'react';
import { apiRequest, fetchAuthenticatedAudioUrl } from '../../lib/api';

type VoiceTtsResponse = {
  ok?: boolean;
  audioUrl?: string;
  fallback?: string;
  voice?: string;
  styleHint?: string;
};

export type VoiceAuditionOptions = {
  body: Record<string, unknown>;
  credentials?: RequestCredentials;
  fallbackSpeechText?: string;
  onFallbackSpeech?: (res: VoiceTtsResponse) => void;
  onNoAudio?: (res: VoiceTtsResponse) => void;
  onPlaybackError?: () => void;
  onRequestError?: (err: unknown) => void;
};

/**
 * Shared voice audition hook with guaranteed Blob ObjectURL revocation,
 * AbortController cancellation, and request generation guards against overlapping clicks.
 */
export function useVoiceAudition() {
  const [auditioningId, setAuditioningId] = useState('');
  const audioRef = useRef<HTMLAudioElement | null>(null);
  const revokeRef = useRef<(() => void) | null>(null);
  const abortRef = useRef<AbortController | null>(null);
  const reqSeqRef = useRef(0);
  const unmountedRef = useRef(false);

  const cleanupMedia = useCallback(() => {
    if (audioRef.current) {
      const el = audioRef.current;
      el.onended = null;
      el.onerror = null;
      el.pause();
      el.removeAttribute('src');
      el.load();
      audioRef.current = null;
    }
    if (revokeRef.current) {
      const revoke = revokeRef.current;
      revokeRef.current = null;
      revoke();
    }
    if (typeof window !== 'undefined' && 'speechSynthesis' in window) {
      window.speechSynthesis.cancel();
    }
  }, []);

  const stopAudition = useCallback(() => {
    reqSeqRef.current += 1;
    abortRef.current?.abort();
    abortRef.current = null;
    cleanupMedia();
    if (!unmountedRef.current) {
      setAuditioningId('');
    }
  }, [cleanupMedia]);

  useEffect(() => {
    unmountedRef.current = false;
    return () => {
      unmountedRef.current = true;
      reqSeqRef.current += 1;
      abortRef.current?.abort();
      abortRef.current = null;
      cleanupMedia();
    };
  }, [cleanupMedia]);

  const toggleAudition = useCallback(
    async (id: string, opts: VoiceAuditionOptions) => {
      const cleanId = id.trim();
      if (!cleanId) return;
      if (auditioningId === cleanId) {
        stopAudition();
        return;
      }

      stopAudition();
      const seq = ++reqSeqRef.current;
      const controller = new AbortController();
      abortRef.current = controller;
      setAuditioningId(cleanId);

      try {
        const res = await apiRequest<VoiceTtsResponse>('/api/v1/voice/tts', {
          method: 'POST',
          credentials: opts.credentials,
          signal: controller.signal,
          body: JSON.stringify(opts.body),
        });
        if (unmountedRef.current || reqSeqRef.current !== seq) return;

        if (res?.audioUrl) {
          const handle = await fetchAuthenticatedAudioUrl(res.audioUrl);
          if (unmountedRef.current || reqSeqRef.current !== seq) {
            handle.revoke();
            return;
          }
          const audio = new Audio(handle.url);
          audioRef.current = audio;
          revokeRef.current = handle.revoke;

          const finish = () => {
            if (reqSeqRef.current === seq) {
              stopAudition();
            } else {
              handle.revoke();
            }
          };

          audio.onended = finish;
          audio.onerror = () => {
            finish();
            opts.onPlaybackError?.();
          };
          try {
            await audio.play();
          } catch {
            finish();
            opts.onPlaybackError?.();
          }
          return;
        }

        if (opts.fallbackSpeechText && typeof window !== 'undefined' && 'speechSynthesis' in window) {
          const utter = new SpeechSynthesisUtterance(opts.fallbackSpeechText);
          utter.lang = 'zh-CN';
          utter.onend = () => {
            if (reqSeqRef.current === seq) stopAudition();
          };
          utter.onerror = () => {
            if (reqSeqRef.current === seq) stopAudition();
          };
          window.speechSynthesis.speak(utter);
          opts.onFallbackSpeech?.(res || {});
          return;
        }

        stopAudition();
        opts.onNoAudio?.(res || {});
      } catch (err) {
        if (err instanceof Error && err.name === 'AbortError') return;
        if (reqSeqRef.current === seq) {
          stopAudition();
          opts.onRequestError?.(err);
        }
      }
    },
    [auditioningId, stopAudition],
  );

  return {
    auditioningId,
    stopAudition,
    toggleAudition,
  };
}
