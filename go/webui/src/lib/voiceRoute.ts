export function voiceRoutePath(slot: 'tts' | 'stt', id: string) {
  const name = slot === 'tts' ? 'synthesis' : 'transcription';
  return `/api/v1/voice/${name}-route?personaId=${encodeURIComponent(id)}`;
}
