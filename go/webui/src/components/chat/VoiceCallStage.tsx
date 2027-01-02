import { PhoneOff } from 'lucide-react';
import { memo, useEffect, useMemo, useRef, type CSSProperties } from 'react';
import { resolveMediaUrl } from '../../lib/api';
import { setDesktopMediaActive } from '../../lib/desktopBridge';
import { ChibiStateStageMedia, useStageVisibilityPaused } from '../stage/ChibiStateStageMedia';
import { useSpeakingLevel } from './speakingLevelStore';
import type { ActiveVoiceSource } from './useVoiceCall';
import {
  EXPRESSION_EMOTIONS,
  EXPRESSION_EMOTION_LABELS,
  type DayCycle,
  type ExpressionEmotion,
} from './voiceSentenceEmotion';

export const VoiceCallStage = memo(function VoiceCallStage({
  activeHeroVideoUrl,
  activeHeroPosterUrl,
  personaName,
  speakingLevelProp,
  vadHint,
  sending,
  activeEmotion = 'neutral',
  voiceSource = null,
  expressionItems,
  dayCycle = 'day',
  onToggleCallMode,
}: {
  activeHeroVideoUrl: string;
  activeHeroPosterUrl: string;
  personaName?: string;
  speakingLevelProp?: number;
  vadHint: string;
  sending: boolean;
  activeEmotion?: ExpressionEmotion;
  voiceSource?: ActiveVoiceSource;
  expressionItems?: Record<string, string>;
  dayCycle?: DayCycle;
  onToggleCallMode?: () => void;
}) {
  const stageRef = useRef<HTMLElement | null>(null);
  const paused = useStageVisibilityPaused(stageRef);

  useEffect(() => {
    void setDesktopMediaActive(true);
    return () => {
      void setDesktopMediaActive(false);
    };
  }, []);
  const storeLevel = useSpeakingLevel(speakingLevelProp === undefined);
  const speakingLevel = speakingLevelProp ?? storeLevel;
  const loadedEmotions = useMemo(
    () => EXPRESSION_EMOTIONS.filter((e) => Boolean(expressionItems?.[e])),
    [expressionItems],
  );
  const shownEmotion: ExpressionEmotion =
    expressionItems?.[activeEmotion]
      ? activeEmotion
      : expressionItems?.neutral
        ? 'neutral'
        : loadedEmotions[0] || 'neutral';

  return (
    <section ref={stageRef} className={`nisoo-voice-call-stage nisoo-chat-stage-shell is-time-${dayCycle}`} aria-label="实时语音通话中">
      <div
        className="nisoo-voice-call-orb"
        style={{
          '--voice-pulse': (1 + Math.min(0.24, speakingLevel * 0.35)).toFixed(3),
          '--level': speakingLevel.toFixed(3),
        } as CSSProperties}
      >
        <span className="nisoo-voice-call-ring" aria-hidden="true" />
        <div className="nisoo-voice-call-media">
          {loadedEmotions.length > 0 ? (
            <div className="nisoo-expression-stack" aria-label={`当前表情：${EXPRESSION_EMOTION_LABELS[shownEmotion]}`}>
              {loadedEmotions.map((emo) => (
                <img
                  key={emo}
                  src={resolveMediaUrl(expressionItems![emo])}
                  alt={`${personaName || '伙伴'} ${EXPRESSION_EMOTION_LABELS[emo]}`}
                  className={`nisoo-expression-layer${emo === shownEmotion ? ' is-shown' : ''}`}
                />
              ))}
            </div>
          ) : activeHeroVideoUrl ? (
            <ChibiStateStageMedia
              url={activeHeroVideoUrl}
              forceVideo
              paused={paused}
              mediaClassName="nisoo-empty-avatar-video"
              alt={`${personaName || '伙伴'} 实时语音形象`}
            />
          ) : (
            <img src={activeHeroPosterUrl} alt={personaName || '伙伴'} />
          )}
        </div>
      </div>
      <div className="nisoo-voice-call-meta">
        <div className="nisoo-voice-call-status">
          <span className="nisoo-voice-live-dot" aria-hidden="true" />
          <strong>{personaName || '伙伴'} · 全双工通话中</strong>
          {loadedEmotions.length > 0 ? (
            <span className="nisoo-stage-voice-source">{EXPRESSION_EMOTION_LABELS[shownEmotion]}</span>
          ) : null}
          {voiceSource === 'spare' ? (
            <span className="nisoo-stage-voice-source is-spare" title="本轮主声线暂不可用，已锁定备用声线保持音色一致">
              备用声线
            </span>
          ) : null}
        </div>
        <p>{vadHint || (sending ? '正在组织回复并合成声线…' : '正在聆听你说话，说完自动回应')}</p>
      </div>
      {onToggleCallMode ? (
        <button
          type="button"
          className="nisoo-voice-hangup-btn"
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
