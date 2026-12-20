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
  glm: {
    hair: '#2b3e7c',
    hairShade: '#1d2b57',
    coat: '#eef4fa',
    collar: '#365899',
    pin: '#22d3ee',
    aura: '#67e8f9',
  },
  qwen: {
    hair: '#202b44',
    hairShade: '#141c2e',
    coat: '#3d5886',
    collar: '#f8f4ea',
    pin: '#d9c68a',
    aura: '#9ec5d6',
  },
  grok: {
    hair: '#c8c9d4',
    hairShade: '#8b8e9e',
    coat: '#23242b',
    collar: '#d4384e',
    pin: '#f59e0b',
    aura: '#f43f5e',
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

  const key = (personaId || 'aqi').trim().toLowerCase();
  const palette = pickPalette(key);
  const mouthOpen = isSpeaking ? Math.min(1, Math.max(0.28, resolvedSpeakingLevel * 1.4)) : petReact ? 0.45 : 0;
  const mouthRy = 1.6 + mouthOpen * 5.2;
  const eyeScaleY = blinking ? 0.14 : 1;
  const displayName = (personaName || '阿栖').trim();
  const auraId = `nisoo-rig-aura-${uid}`;
  const leftEyeColor = key === 'hajimi' ? '#2563eb' : '#251d24';
  const rightEyeColor = key === 'hajimi' ? '#e11d48' : '#251d24';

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

        {/* 角色专属头饰底层（龙角 / 猫耳 / 女仆发箍） */}
        {key === 'gmei' ? (
          <g aria-hidden="true">
            <path d="M74 52 C60 34, 58 22, 68 18 C72 28, 76 38, 84 44 Z" fill="#a7e3d2" fillOpacity="0.86" stroke="#0f766e" strokeWidth="1.4" />
            <path d="M146 52 C160 34, 162 22, 152 18 C148 28, 144 38, 136 44 Z" fill="#a7e3d2" fillOpacity="0.86" stroke="#0f766e" strokeWidth="1.4" />
          </g>
        ) : null}
        {key === 'hajimi' ? (
          <g aria-hidden="true">
            <path d="M62 66 L54 26 L88 46 Z" fill={palette.hair} stroke={palette.hairShade} strokeWidth="2" strokeLinejoin="round" />
            <path d="M65 59 L60 35 L80 48 Z" fill="#f9a8d4" fillOpacity="0.82" />
            <path d="M158 66 L166 26 L132 46 Z" fill={palette.hair} stroke={palette.hairShade} strokeWidth="2" strokeLinejoin="round" />
            <path d="M155 59 L160 35 L140 48 Z" fill="#f9a8d4" fillOpacity="0.82" />
          </g>
        ) : null}

        {/* 后层披发 */}
        <path
          d="M52 108 C46 150, 52 186, 68 202 L152 202 C168 186, 174 150, 168 108 C164 62, 142 36, 110 36 C78 36, 56 62, 52 108 Z"
          fill={palette.hairShade}
        />

        {/* 肩部与角色服饰 */}
        <path
          d="M54 226 C56 184, 76 168, 110 168 C144 168, 164 184, 166 226 Z"
          fill={palette.coat}
        />
        <path
          d="M84 170 Q110 192 136 170 L128 164 Q110 176 92 164 Z"
          fill={palette.collar}
        />

        {/* 大肥鱼：白蕾丝女仆围裙与喷水小蓝鲸徽章 */}
        {key === 'dafeiyu' ? (
          <g aria-hidden="true">
            <path d="M84 178 L136 178 L142 226 L78 226 Z" fill="#f8fbff" />
            <path d="M98 206 C98 197, 118 195, 122 203 C124 206, 120 212, 108 212 C102 212, 98 209, 98 206 Z" fill="#1d4ed8" />
            <path d="M121 203 L127 199 L126 206 Z" fill="#1d4ed8" />
            <path d="M108 196 Q106 189 102 191 M108 196 Q111 189 115 191" fill="none" stroke="#38bdf8" strokeWidth="1.8" strokeLinecap="round" />
            <circle cx="104" cy="204" r="1.2" fill="#ffffff" />
          </g>
        ) : key === 'doubao' ? (
          <g aria-hidden="true">
            {/* SEED豆包：针织红围巾 + 青色萌芽种子胸针 */}
            <path d="M76 166 Q110 184 144 166 Q146 182 110 190 Q74 182 76 166 Z" fill="#dc2626" />
            <path d="M122 180 L138 218 L120 220 L110 186 Z" fill="#b91c1c" />
            <circle cx="106" cy="184" r="8" fill="#fef3c7" stroke="#f59e0b" strokeWidth="1.5" />
            <path d="M106 188 L106 180 M106 183 C102 179, 99 182, 103 185 M106 182 C110 178, 113 181, 109 184" fill="none" stroke="#06b6d4" strokeWidth="1.9" strokeLinecap="round" />
          </g>
        ) : key === 'glm' ? (
          <g aria-hidden="true">
            {/* G小谱：电光蓝 Z-棱镜立方徽章 */}
            <polygon points="110,181 121,187 121,199 110,205 99,199 99,187" fill="#1e3a8a" stroke="#22d3ee" strokeWidth="1.6" />
            <path d="M104 189 L116 189 L104 197 L116 197" fill="none" stroke="#67e8f9" strokeWidth="2.1" strokeLinecap="round" strokeLinejoin="round" />
          </g>
        ) : key === 'qwen' ? (
          <g aria-hidden="true">
            {/* 千问大小姐：紫蓝六瓣星结玉佩 */}
            <circle cx="110" cy="193" r="9.5" fill="#4c1d95" stroke="#c4b5fd" strokeWidth="1.4" />
            <path d="M110 185 L110 201 M103 189 L117 197 M117 189 L103 197" stroke="#e9d5ff" strokeWidth="2.1" strokeLinecap="round" />
            <circle cx="110" cy="193" r="2.8" fill="#fef08a" />
          </g>
        ) : key === 'grok' ? (
          <g aria-hidden="true">
            {/* X妹：金属 X 颈环 + 斜切日食环 Ø 胸章 */}
            <rect x="96" y="162" width="28" height="6" rx="3" fill="#18181b" stroke="#94a3b8" strokeWidth="1.1" />
            <path d="M107 162.5 L113 167.5 M113 162.5 L107 167.5" stroke="#f8fafc" strokeWidth="1.7" strokeLinecap="round" />
            <circle cx="110" cy="194" r="8.5" fill="none" stroke="#f59e0b" strokeWidth="2.4" />
            <line x1="101" y1="201" x2="119" y2="187" stroke="#f43f5e" strokeWidth="2.2" strokeLinecap="round" />
          </g>
        ) : key === 'cmei' ? (
          <g aria-hidden="true">
            {/* C妹：暖陶金 12 芒星徽章 */}
            <circle cx="110" cy="193" r="9.5" fill="#7c2d12" stroke="#fcd34d" strokeWidth="1.2" />
            <path d="M110 185 L110 201 M102 193 L118 193 M104.5 187.5 L115.5 198.5 M115.5 187.5 L104.5 198.5 M106.5 185.8 L113.5 200.2 M113.5 185.8 L106.5 200.2" stroke="#fde68a" strokeWidth="1.5" strokeLinecap="round" />
            <circle cx="110" cy="193" r="2.6" fill="#fef3c7" />
          </g>
        ) : key === 'gmei' ? (
          <g aria-hidden="true">
            {/* G妹：翡翠旋结胸针 */}
            <circle cx="110" cy="193" r="9.5" fill="#0f766e" stroke="#99f6e4" strokeWidth="1.5" />
            <path d="M110 186 C115 186, 117 193, 110 195 C104 196, 104 189, 110 190" fill="none" stroke="#ecfdf5" strokeWidth="2" strokeLinecap="round" />
          </g>
        ) : key === 'hajimi' ? (
          <g aria-hidden="true">
            {/* 哈吉米：四角星 ✦ 胸饰 */}
            <path d="M110 183 L113 190 L120 193 L113 196 L110 203 L107 196 L100 193 L107 190 Z" fill="#f4a1c3" stroke="#fdf4ff" strokeWidth="1.3" />
          </g>
        ) : key === 'kmei' ? (
          <g aria-hidden="true">
            {/* K妹：银色弯月领结徽章 */}
            <path d="M113 185 A8 8 0 1 0 113 201 A5.8 5.8 0 1 1 113 185 Z" fill="#e2e8f0" stroke="#38bdf8" strokeWidth="1.2" />
            <circle cx="116" cy="190" r="1.8" fill="#fbbf24" />
          </g>
        ) : (
          <g aria-hidden="true">
            {/* 阿栖（默认）：胸口双圆窗 oo 暖灯徽章 */}
            <rect x="97" y="185" width="26" height="14" rx="7" fill="#231f1c" fillOpacity="0.88" />
            <circle cx="105" cy="192" r="3.4" fill={palette.pin} />
            <circle cx="115" cy="192" r="3.4" fill={palette.pin} />
          </g>
        )}

        {/* 颈部与头部 */}
        <rect x="100" y="152" width="20" height="20" rx="8" fill="#f7c8a6" />
        <ellipse cx="110" cy="112" rx="48" ry="46" fill="#ffd8bc" />

        {/* 刘海与两鬓 */}
        <path
          d="M58 104 C58 60, 80 38, 110 38 C140 38, 162 60, 162 104 C156 88, 146 76, 134 74 C128 86, 118 92, 108 86 C98 92, 86 86, 80 74 C70 78, 63 90, 58 104 Z"
          fill={palette.hair}
        />
        {/* X妹：左侧绯红挑染 */}
        {key === 'grok' ? (
          <path d="M68 68 C73 82, 76 96, 72 114 C65 104, 62 84, 68 68 Z" fill="#e11d48" />
        ) : null}
        {/* 大肥鱼：白色蕾丝女仆发箍 */}
        {key === 'dafeiyu' ? (
          <path d="M64 72 Q110 34 156 72" fill="none" stroke="#ffffff" strokeWidth="6.5" strokeLinecap="round" strokeDasharray="3 5" />
        ) : null}
        {/* 俏皮呆毛 */}
        <path
          d="M110 39 C114 23, 128 22, 124 34"
          fill="none"
          stroke={palette.hair}
          strokeWidth="4.2"
          strokeLinecap="round"
        />
        {/* 角色专属发饰 */}
        {key === 'qwen' ? (
          <g transform="translate(148 76)" aria-hidden="true">
            <circle cx="0" cy="-4" r="3.6" fill="#ffffff" />
            <circle cx="4" cy="1" r="3.6" fill="#ffffff" />
            <circle cx="-4" cy="1" r="3.6" fill="#ffffff" />
            <circle cx="0" cy="4" r="3.2" fill="#f8fafc" />
            <circle cx="0" cy="0" r="2.2" fill="#fde047" />
          </g>
        ) : key === 'glm' ? (
          <polygon points="148,71 155,74.5 155,81.5 148,85 141,81.5 141,74.5" fill="#22d3ee" stroke="#1e3a8a" strokeWidth="1.2" />
        ) : key === 'cmei' ? (
          <path d="M148 70 L149.8 75 L155 76.5 L149.8 78 L148 83 L146.2 78 L141 76.5 L146.2 75 Z" fill="#f6cf7f" />
        ) : key === 'kmei' ? (
          <g transform="translate(148 77)" aria-hidden="true">
            <path d="M2 -6 A6 6 0 1 0 2 6 A4.4 4.4 0 1 1 2 -6 Z" fill="#e2e8f0" />
            <circle cx="4" cy="-2" r="1.5" fill="#fbbf24" />
          </g>
        ) : (
          <rect x="142" y="75" width="14" height="5" rx="2.5" transform="rotate(24 149 77)" fill={palette.pin} />
        )}

        {/* 腮红 */}
        <ellipse cx="81" cy="126" rx="9" ry="4.5" fill="#f29489" fillOpacity={petReact ? '0.68' : '0.42'} />
        <ellipse cx="139" cy="126" rx="9" ry="4.5" fill="#f29489" fillOpacity={petReact ? '0.68' : '0.42'} />
        {/* 阿栖：右眼下泪痣 */}
        {key === 'aqi' ? <circle cx="136" cy="122" r="1.4" fill="#4a312c" /> : null}

        {/* 双眼（支持自然眨眼 + 哈吉米异色瞳） */}
        <g transform={`translate(90 113) scale(1 ${eyeScaleY})`}>
          {petReact && !blinking ? (
            <path d="M-8 2 Q0 -7 8 2" fill="none" stroke="#251d24" strokeWidth="3.2" strokeLinecap="round" />
          ) : (
            <>
              <ellipse cx="0" cy="0" rx="7.2" ry="9.4" fill={leftEyeColor} />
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
              <ellipse cx="0" cy="0" rx="7.2" ry="9.4" fill={rightEyeColor} />
              <circle cx="-2.4" cy="-3.2" r="2.4" fill="#ffffff" />
              <circle cx="2.2" cy="3.1" r="1.2" fill={palette.pin} fillOpacity="0.9" />
            </>
          )}
        </g>

        {/* G小谱：细金框矩形眼镜 */}
        {key === 'glm' ? (
          <g fill="none" stroke="#d4af37" strokeWidth="1.6" aria-hidden="true">
            <rect x="78" y="103" width="24" height="19" rx="4" />
            <rect x="118" y="103" width="24" height="19" rx="4" />
            <line x1="102" y1="112" x2="118" y2="112" />
          </g>
        ) : null}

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
