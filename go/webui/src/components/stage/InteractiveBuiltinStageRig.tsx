import { memo, useEffect, useId, useState, type CSSProperties } from 'react';
import { useSpeakingLevel } from '../chat/speakingLevelStore';

type RigPalette = {
  hair: string;
  hairShade: string;
  coat: string;
  collar: string;
  pin: string;
  aura: string;
};

const RIG_PALETTES: Record<string, RigPalette> = {
  aqi: {
    hair: '#2b2b3d',
    hairShade: '#1d1d2b',
    coat: '#5f8b7f',
    collar: '#f9f3e7',
    pin: '#f2b866',
    aura: '#e6c58b',
  },
  kmei: {
    hair: '#232033',
    hairShade: '#161423',
    coat: '#5578ab',
    collar: '#f6f3ee',
    pin: '#f6b360',
    aura: '#8eb1e6',
  },
  cmei: {
    hair: '#9e3e22',
    hairShade: '#762c17',
    coat: '#5a3a37',
    collar: '#fdf4e4',
    pin: '#f6cf7f',
    aura: '#e89d7a',
  },
  gmei: {
    hair: '#c8bcc2',
    hairShade: '#9d9098',
    coat: '#5f506e',
    collar: '#f8f5fb',
    pin: '#83cbcd',
    aura: '#a8d5d7',
  },
  dafeiyu: {
    hair: '#2a4d7d',
    hairShade: '#1d3659',
    coat: '#3f6ea6',
    collar: '#f2f7fc',
    pin: '#8bd3f5',
    aura: '#89c4eb',
  },
  hajimi: {
    hair: '#5c4b97',
    hairShade: '#423470',
    coat: '#7d63bd',
    collar: '#faf3fa',
    pin: '#f4a1c3',
    aura: '#c9a9ea',
  },
  doubao: {
    hair: '#553a30',
    hairShade: '#3d2821',
    coat: '#cf7b66',
    collar: '#fcf4ea',
    pin: '#f5cc82',
    aura: '#ebb296',
  },
  xiaoman: {
    hair: '#432f34',
    hairShade: '#2e1f23',
    coat: '#ab6179',
    collar: '#fdf5eb',
    pin: '#f8dc9d',
    aura: '#df9db2',
  },
};

const PALETTE_LIST = Object.values(RIG_PALETTES);

function pickPalette(personaId: string): RigPalette {
  const key = (personaId || 'aqi').trim().toLowerCase();
  if (Object.prototype.hasOwnProperty.call(RIG_PALETTES, key)) {
    return RIG_PALETTES[key];
  }
  const hash = Array.from(key).reduce((acc, ch) => (31 * acc + ch.charCodeAt(0)) >>> 0, 0);
  return PALETTE_LIST[hash % PALETTE_LIST.length];
}

/**
 * Built-in Apache-2.0 procedural 2.5D interactive companion avatar.
 * Provides immediate blinking, breathing, speech lip-sync, and click-hop expression
 * out-of-the-box without requiring third-party proprietary media packs.
 */
export const InteractiveBuiltinStageRig = memo(function InteractiveBuiltinStageRig({
  personaId,
  personaName,
  stateLabel,
  accent,
  speakingLevel,
  isSpeaking,
  petReact,
  compact = false,
  paused = false,
}: {
  personaId: string;
  personaName: string;
  stateLabel: string;
  accent: string;
  speakingLevel?: number;
  isSpeaking: boolean;
  petReact: boolean;
  compact?: boolean;
  paused?: boolean;
}) {
  const uid = useId().replace(/[^a-zA-Z0-9_-]/g, '');
  const liveSpeakingLevel = useSpeakingLevel(isSpeaking && !paused && speakingLevel === undefined);
  const resolvedSpeakingLevel = speakingLevel ?? liveSpeakingLevel;
  const [blinking, setBlinking] = useState(false);

  useEffect(() => {
    if (paused) {
      setBlinking(false);
      return undefined;
    }
    let alive = true;
    let outerTimer = 0;
    let innerTimer = 0;
    const schedule = () => {
      const wait = 2600 + Math.round(Math.random() * 2600);
      outerTimer = window.setTimeout(() => {
        if (!alive) return;
        setBlinking(true);
        innerTimer = window.setTimeout(() => {
          if (!alive) return;
          setBlinking(false);
          schedule();
        }, 145);
      }, wait);
    };
    schedule();
    return () => {
      alive = false;
      window.clearTimeout(outerTimer);
      window.clearTimeout(innerTimer);
    };
  }, [paused]);

  const palette = pickPalette(personaId);
  const mouthOpen = isSpeaking ? Math.min(1, Math.max(0.28, resolvedSpeakingLevel * 1.4)) : petReact ? 0.45 : 0;
  const mouthRy = 1.6 + mouthOpen * 5.2;
  const eyeScaleY = blinking ? 0.14 : 1;
  const displayName = (personaName || '阿栖').trim();
  const auraId = `nisoo-rig-aura-${uid}`;

  return (
    <div
      className={`nisoo-stage-rig${compact ? ' is-compact' : ''}${petReact ? ' is-pet-react' : ''}${isSpeaking ? ' is-speaking' : ''}`}
      role="img"
      aria-label={`${displayName} 交互形象（${stateLabel}）`}
      style={{ '--rig-accent': accent || palette.pin } as CSSProperties}
    >
      <svg viewBox="0 0 220 240" className="nisoo-stage-rig-svg" aria-hidden="true">
        <defs>
          <radialGradient id={auraId} cx="50%" cy="44%" r="48%">
            <stop offset="0%" stopColor={palette.aura} stopOpacity="0.34" />
            <stop offset="100%" stopColor={palette.aura} stopOpacity="0" />
          </radialGradient>
        </defs>

        {/* 柔光暖灯底晕 */}
        <circle cx="110" cy="116" r="88" fill={`url(#${auraId})`} />

        {/* 后层披发 */}
        <path
          d="M52 108 C46 150, 52 186, 68 202 L152 202 C168 186, 174 150, 168 108 C164 62, 142 36, 110 36 C78 36, 56 62, 52 108 Z"
          fill={palette.hairShade}
        />

        {/* 肩部与暖灯小屋圆领外套 */}
        <path
          d="M54 226 C56 184, 76 168, 110 168 C144 168, 164 184, 166 226 Z"
          fill={palette.coat}
        />
        <path
          d="M84 170 Q110 192 136 170 L128 164 Q110 176 92 164 Z"
          fill={palette.collar}
        />
        {/* 胸口双圆窗 oo 暖灯徽章 */}
        <rect x="97" y="185" width="26" height="14" rx="7" fill="#231f1c" fillOpacity="0.88" />
        <circle cx="105" cy="192" r="3.4" fill={palette.pin} />
        <circle cx="115" cy="192" r="3.4" fill={palette.pin} />

        {/* 颈部与头部 */}
        <rect x="100" y="152" width="20" height="20" rx="8" fill="#f7c8a6" />
        <ellipse cx="110" cy="112" rx="48" ry="46" fill="#ffd8bc" />

        {/* 刘海与两鬓 */}
        <path
          d="M58 104 C58 60, 80 38, 110 38 C140 38, 162 60, 162 104 C156 88, 146 76, 134 74 C128 86, 118 92, 108 86 C98 92, 86 86, 80 74 C70 78, 63 90, 58 104 Z"
          fill={palette.hair}
        />
        {/* 俏皮呆毛 */}
        <path
          d="M110 39 C114 23, 128 22, 124 34"
          fill="none"
          stroke={palette.hair}
          strokeWidth="4.2"
          strokeLinecap="round"
        />
        {/* 侧边小发夹 */}
        <rect x="142" y="75" width="14" height="5" rx="2.5" transform="rotate(24 149 77)" fill={palette.pin} />

        {/* 腮红 */}
        <ellipse cx="81" cy="126" rx="9" ry="4.5" fill="#f29489" fillOpacity={petReact ? '0.68' : '0.42'} />
        <ellipse cx="139" cy="126" rx="9" ry="4.5" fill="#f29489" fillOpacity={petReact ? '0.68' : '0.42'} />

        {/* 双眼（支持自然眨眼） */}
        <g transform={`translate(90 113) scale(1 ${eyeScaleY})`}>
          {petReact && !blinking ? (
            <path d="M-8 2 Q0 -7 8 2" fill="none" stroke="#251d24" strokeWidth="3.2" strokeLinecap="round" />
          ) : (
            <>
              <ellipse cx="0" cy="0" rx="7.2" ry="9.4" fill="#251d24" />
              <circle cx="-2.4" cy="-3.2" r="2.4" fill="#ffffff" />
              <circle cx="2.2" cy="3.1" r="1.2" fill={palette.pin} fillOpacity="0.9" />
            </>
          )}
        </g>
        <g transform={`translate(130 113) scale(1 ${eyeScaleY})`}>
          {petReact && !blinking ? (
            <path d="M-8 2 Q0 -7 8 2" fill="none" stroke="#251d24" strokeWidth="3.2" strokeLinecap="round" />
          ) : (
            <>
              <ellipse cx="0" cy="0" rx="7.2" ry="9.4" fill="#251d24" />
              <circle cx="-2.4" cy="-3.2" r="2.4" fill="#ffffff" />
              <circle cx="2.2" cy="3.1" r="1.2" fill={palette.pin} fillOpacity="0.9" />
            </>
          )}
        </g>

        {/* 实时声压口型 */}
        {mouthOpen > 0.12 ? (
          <ellipse cx="110" cy="133" rx="6.5" ry={mouthRy} fill="#a34952" />
        ) : (
          <path
            d="M103 132 Q110 137 117 132"
            fill="none"
            stroke="#8e4449"
            strokeWidth="2.4"
            strokeLinecap="round"
          />
        )}
      </svg>

      {!compact ? (
        <div className="nisoo-stage-rig-pill">
          <span className="nisoo-stage-rig-dot" aria-hidden="true" />
          <strong>{displayName}</strong>
          <span>{stateLabel}</span>
        </div>
      ) : null}
    </div>
  );
});
