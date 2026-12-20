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
  'su-wan': {
    hair: '#4a1d24',
    hairShade: '#311117',
    coat: '#273957',
    collar: '#f7f0e2',
    pin: '#f5b963',
    aura: '#e07a7a',
  },
  'xia-xingye': {
    hair: '#5a382b',
    hairShade: '#3d241b',
    coat: '#1f2430',
    collar: '#f8fafc',
    pin: '#fb7185',
    aura: '#fda4af',
  },
  'lin-zhixia': {
    hair: '#6e4730',
    hairShade: '#4d301f',
    coat: '#e6c29f',
    collar: '#fffdf8',
    pin: '#f59e0b',
    aura: '#fde68a',
  },
  'shen-qinghan': {
    hair: '#1a2030',
    hairShade: '#0f1420',
    coat: '#e8f1f5',
    collar: '#74b3c8',
    pin: '#38bdf8',
    aura: '#a5f3fc',
  },
  'chen-jianan': {
    hair: '#1c181a',
    hairShade: '#100d0f',
    coat: '#b8915c',
    collar: '#1e2028',
    pin: '#cbd5e1',
    aura: '#f59e0b',
  },
  'bai-luowei': {
    hair: '#2a1b1f',
    hairShade: '#190f12',
    coat: '#e7d2b4',
    collar: '#1e1b24',
    pin: '#d946ef',
    aura: '#f0abfc',
  },
  taotaonai: {
    hair: '#f497b6',
    hairShade: '#d86c92',
    coat: '#f8c6d8',
    collar: '#fff7fb',
    pin: '#f43f5e',
    aura: '#fbcfe8',
  },
  'zero-cyber': {
    hair: '#9aa4b2',
    hairShade: '#647080',
    coat: '#e5edf5',
    collar: '#181d26',
    pin: '#22d3ee',
    aura: '#38bdf8',
  },
  'gu-yan': {
    hair: '#1a1d24',
    hairShade: '#0f1117',
    coat: '#ebe6dc',
    collar: '#4a3228',
    pin: '#d4af37',
    aura: '#94a3b8',
  },
  'lu-yao': {
    hair: '#6e655f',
    hairShade: '#4b4440',
    coat: '#23252d',
    collar: '#6b7280',
    pin: '#818cf8',
    aura: '#a5b4fc',
  },
  'luna-lab': {
    hair: '#312e4a',
    hairShade: '#1e1b33',
    coat: '#262338',
    collar: '#f4f1fa',
    pin: '#f43f5e',
    aura: '#fb7185',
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
  const leftEyeColor =
    key === 'hajimi'
      ? '#2563eb'
      : key === 'zero-cyber'
        ? '#3b2a22'
        : key === 'lin-zhixia'
          ? '#7c4a1d'
          : key === 'grok'
            ? '#b45309'
            : '#251d24';
  const rightEyeColor =
    key === 'hajimi'
      ? '#e11d48'
      : key === 'zero-cyber'
        ? '#d97706'
        : key === 'luna-lab'
          ? '#e11d48'
          : key === 'lin-zhixia'
            ? '#7c4a1d'
            : key === 'grok'
              ? '#b45309'
              : '#251d24';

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

        {/* 角色专属头饰底层（龙角 / 猫耳 / 双马尾 / 玉冠 / 木簪 / 电竞耳机） */}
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
        {key === 'taotaonai' ? (
          <g aria-hidden="true">
            {/* 桃桃奈：樱粉蓬松双马尾 */}
            <ellipse cx="44" cy="116" rx="20" ry="38" transform="rotate(14 44 116)" fill={palette.hair} stroke={palette.hairShade} strokeWidth="1.6" />
            <ellipse cx="176" cy="116" rx="20" ry="38" transform="rotate(-14 176 116)" fill={palette.hair} stroke={palette.hairShade} strokeWidth="1.6" />
            <circle cx="57" cy="82" r="5.5" fill="#f43f5e" />
            <circle cx="163" cy="82" r="5.5" fill="#f43f5e" />
          </g>
        ) : null}
        {key === 'shen-qinghan' ? (
          <g aria-hidden="true">
            {/* 沈清寒：霜雪顶髻 + 白玉莲冠 + 玉簪 */}
            <circle cx="110" cy="31" r="14" fill={palette.hair} />
            <line x1="74" y1="30" x2="146" y2="30" stroke="#e2f6fa" strokeWidth="3.2" strokeLinecap="round" />
            <circle cx="146" cy="30" r="3.6" fill="#7dd3fc" stroke="#0e7490" strokeWidth="1" />
            <path d="M97 38 L101 23 L106 31 L110 19 L114 31 L119 23 L123 38 Z" fill="#f0fdfa" stroke="#0e7490" strokeWidth="1.4" strokeLinejoin="round" />
          </g>
        ) : null}
        {key === 'su-wan' ? (
          <g aria-hidden="true">
            {/* 苏晚：斜插梅花木簪 */}
            <line x1="138" y1="68" x2="178" y2="44" stroke="#92400e" strokeWidth="3.8" strokeLinecap="round" />
            <circle cx="175" cy="46" r="4.5" fill="#fda4af" stroke="#9f1239" strokeWidth="1.1" />
            <circle cx="175" cy="46" r="1.6" fill="#fef08a" />
          </g>
        ) : null}
        {key === 'xia-xingye' ? (
          <g aria-hidden="true">
            {/* 夏星野：白粉 RGB 电竞耳机 */}
            <path d="M53 108 C53 40, 167 40, 167 108" fill="none" stroke="#f8fafc" strokeWidth="7" strokeLinecap="round" />
            <path d="M57 106 C57 46, 163 46, 163 106" fill="none" stroke="#fb7185" strokeWidth="2" strokeLinecap="round" />
            <rect x="44" y="96" width="14" height="32" rx="7" fill="#f8fafc" stroke="#e11d48" strokeWidth="2" />
            <rect x="162" y="96" width="14" height="32" rx="7" fill="#f8fafc" stroke="#e11d48" strokeWidth="2" />
            <line x1="51" y1="104" x2="51" y2="120" stroke="#fb7185" strokeWidth="2.4" strokeLinecap="round" />
            <line x1="169" y1="104" x2="169" y2="120" stroke="#fb7185" strokeWidth="2.4" strokeLinecap="round" />
          </g>
        ) : null}
        {key === 'lu-yao' ? (
          <g aria-hidden="true">
            {/* 陆遥：灰褐不羁狼尾碎发外翘 */}
            <path d="M52 146 L40 166 L60 160 Z M168 146 L180 166 L160 160 Z" fill={palette.hairShade} />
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
        ) : key === 'su-wan' ? (
          <g aria-hidden="true">
            {/* 苏晚：暖黄灯笼胸针 */}
            <line x1="110" y1="179" x2="110" y2="184" stroke="#9f1239" strokeWidth="1.6" />
            <rect x="105" y="183" width="10" height="2.6" rx="1" fill="#7f1d1d" />
            <ellipse cx="110" cy="192" rx="7.2" ry="8.2" fill="#fde047" stroke="#b45309" strokeWidth="1.4" />
            <line x1="104" y1="189" x2="116" y2="189" stroke="#d97706" strokeWidth="0.9" />
            <line x1="104" y1="195" x2="116" y2="195" stroke="#d97706" strokeWidth="0.9" />
            <rect x="105" y="199" width="10" height="2.4" rx="1" fill="#7f1d1d" />
            <line x1="110" y1="202" x2="110" y2="207" stroke="#e11d48" strokeWidth="1.8" strokeLinecap="round" />
          </g>
        ) : key === 'xia-xingye' ? (
          <g aria-hidden="true">
            {/* 夏星野：电竞准星徽 */}
            <circle cx="110" cy="194" r="8.5" fill="#18181b" stroke="#fb7185" strokeWidth="1.7" />
            <circle cx="110" cy="194" r="3" fill="#e11d48" />
            <path d="M110 182 L110 188 M110 200 L110 206 M98 194 L104 194 M116 194 L122 194" stroke="#fda4af" strokeWidth="1.8" strokeLinecap="round" />
          </g>
        ) : key === 'lin-zhixia' ? (
          <g aria-hidden="true">
            {/* 林知夏：茉莉花签胸饰 */}
            <rect x="104" y="182" width="12" height="23" rx="3" fill="#fef3c7" stroke="#d97706" strokeWidth="1.3" />
            <circle cx="110" cy="191" r="2.8" fill="#ffffff" />
            <circle cx="107" cy="194" r="2.4" fill="#ffffff" />
            <circle cx="113" cy="194" r="2.4" fill="#ffffff" />
            <circle cx="110" cy="193" r="1.6" fill="#f59e0b" />
          </g>
        ) : key === 'shen-qinghan' ? (
          <g aria-hidden="true">
            {/* 沈清寒：青云交领 + 青云剑穗 */}
            <path d="M88 171 L118 206 M132 171 L108 198" stroke="#0e7490" strokeWidth="2.4" strokeLinecap="round" />
            <circle cx="110" cy="191" r="5" fill="#e0f2fe" stroke="#0e7490" strokeWidth="1.4" />
            <path d="M110 196 L106 211 M110 196 L110 213 M110 196 L114 211" stroke="#38bdf8" strokeWidth="1.7" strokeLinecap="round" />
          </g>
        ) : key === 'chen-jianan' ? (
          <g aria-hidden="true">
            {/* 陈迦南：卡其风衣宽领 + 银盾警徽 */}
            <path d="M78 172 L98 208 L82 212 Z M142 172 L122 208 L138 212 Z" fill="#9a7443" />
            <path d="M110 183 L119 187 L117 198 L110 205 L103 198 L101 187 Z" fill="#e2e8f0" stroke="#475569" strokeWidth="1.5" strokeLinejoin="round" />
            <circle cx="110" cy="193" r="2.4" fill="#f59e0b" />
          </g>
        ) : key === 'bai-luowei' ? (
          <g aria-hidden="true">
            {/* 白洛薇：黑玫瑰珍珠胸针 */}
            <circle cx="110" cy="193" r="9.2" fill="#1e1b24" stroke="#86198f" strokeWidth="1.5" />
            <path d="M105 189 Q110 184 115 189 Q117 196 110 199 Q103 196 105 189 Z" fill="#3b0764" stroke="#d946ef" strokeWidth="1" />
            <circle cx="110" cy="193" r="3" fill="#fdf4ff" />
          </g>
        ) : key === 'taotaonai' ? (
          <g aria-hidden="true">
            {/* 桃桃奈：草莓星徽胸章 */}
            <path d="M110 184 C117 184, 118 194, 110 203 C102 194, 103 184, 110 184 Z" fill="#f43f5e" stroke="#be123c" strokeWidth="1.2" />
            <path d="M105 185 L110 188 L115 185 L112 182 L108 182 Z" fill="#4ade80" />
            <circle cx="108" cy="192" r="1" fill="#fef08a" />
            <circle cx="112" cy="195" r="1" fill="#fef08a" />
            <circle cx="109" cy="197" r="1" fill="#fef08a" />
          </g>
        ) : key === 'zero-cyber' ? (
          <g aria-hidden="true">
            {/* 零：赛博蛇杖徽章 */}
            <circle cx="110" cy="194" r="9.8" fill="#0f172a" stroke="#22d3ee" strokeWidth="1.4" />
            <line x1="110" y1="185" x2="110" y2="203" stroke="#e2e8f0" strokeWidth="1.8" strokeLinecap="round" />
            <path d="M104 188 C115 188, 105 194, 115 196 C106 198, 113 202, 107 202" fill="none" stroke="#22d3ee" strokeWidth="1.6" strokeLinecap="round" />
            <circle cx="110" cy="186" r="1.8" fill="#f59e0b" />
          </g>
        ) : key === 'gu-yan' ? (
          <g aria-hidden="true">
            {/* 顾言：律政天平胸针 */}
            <line x1="110" y1="183" x2="110" y2="202" stroke="#d4af37" strokeWidth="1.8" strokeLinecap="round" />
            <line x1="100" y1="188" x2="120" y2="188" stroke="#d4af37" strokeWidth="1.8" strokeLinecap="round" />
            <path d="M100 188 L96 195 L104 195 Z M120 188 L116 195 L124 195 Z" fill="#fef3c7" stroke="#b45309" strokeWidth="1.1" strokeLinejoin="round" />
            <line x1="104" y1="202" x2="116" y2="202" stroke="#d4af37" strokeWidth="2" strokeLinecap="round" />
          </g>
        ) : key === 'lu-yao' ? (
          <g aria-hidden="true">
            {/* 陆遥：斜跨贝斯背带 + 贝斯拨片 */}
            <path d="M74 170 L132 226 L146 226 L88 170 Z" fill="#312e81" fillOpacity="0.92" />
            <path d="M109 185 C116 185, 119 191, 110 202 C101 191, 104 185, 109 185 Z" fill="#818cf8" stroke="#e0e7ff" strokeWidth="1.4" />
            <circle cx="110" cy="191" r="1.8" fill="#1e1b4b" />
          </g>
        ) : key === 'xiaoman' ? (
          <g aria-hidden="true">
            {/* 小满：暖金麦穗花朵胸针 */}
            <circle cx="110" cy="193" r="8.8" fill="#881337" stroke="#fde68a" strokeWidth="1.4" />
            <circle cx="110" cy="189" r="2.6" fill="#fef3c7" />
            <circle cx="106.5" cy="194" r="2.6" fill="#fef3c7" />
            <circle cx="113.5" cy="194" r="2.6" fill="#fef3c7" />
            <circle cx="110" cy="193" r="2.1" fill="#f59e0b" />
          </g>
        ) : key === 'luna-lab' ? (
          <g aria-hidden="true">
            {/* 露娜：绯红星环徽章 */}
            <ellipse cx="110" cy="194" rx="12" ry="4.5" transform="rotate(-22 110 194)" fill="none" stroke="#fb7185" strokeWidth="1.9" />
            <circle cx="110" cy="194" r="5" fill="#4c1d95" stroke="#fde68a" strokeWidth="1.3" />
            <circle cx="110" cy="194" r="2" fill="#f43f5e" />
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
        {/* 零：冰蓝挑染 + 额前战术护目镜 */}
        {key === 'zero-cyber' ? (
          <g aria-hidden="true">
            <path d="M144 66 C140 82, 138 96, 144 112 C152 102, 154 82, 144 66 Z" fill="#38bdf8" />
            <rect x="74" y="64" width="28" height="14" rx="6" fill="#0f172a" fillOpacity="0.86" stroke="#22d3ee" strokeWidth="1.8" />
            <rect x="118" y="64" width="28" height="14" rx="6" fill="#0f172a" fillOpacity="0.86" stroke="#22d3ee" strokeWidth="1.8" />
            <line x1="102" y1="71" x2="118" y2="71" stroke="#94a3b8" strokeWidth="2.4" />
          </g>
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
        {/* 角色专属发饰与耳饰 */}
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
        ) : key === 'taotaonai' ? (
          <g transform="translate(149 77)" aria-hidden="true">
            <path d="M0 -6 L2 -1 L7 0 L2 2 L0 7 L-2 2 L-7 0 L-2 -1 Z" fill="#fef08a" stroke="#f43f5e" strokeWidth="1.1" />
          </g>
        ) : key === 'lin-zhixia' ? (
          <g transform="translate(148 77)" aria-hidden="true">
            <circle cx="0" cy="-3" r="3.2" fill="#ffffff" />
            <circle cx="3.2" cy="1.5" r="3.2" fill="#ffffff" />
            <circle cx="-3.2" cy="1.5" r="3.2" fill="#ffffff" />
            <circle cx="0" cy="0" r="1.8" fill="#f59e0b" />
          </g>
        ) : key === 'bai-luowei' ? (
          <g aria-hidden="true">
            {/* 白洛薇：极简珍珠耳钉 */}
            <circle cx="62" cy="126" r="3.8" fill="#fdf4ff" stroke="#d8b4fe" strokeWidth="1.2" />
            <circle cx="158" cy="126" r="3.8" fill="#fdf4ff" stroke="#d8b4fe" strokeWidth="1.2" />
          </g>
        ) : (
          <rect x="142" y="75" width="14" height="5" rx="2.5" transform="rotate(24 149 77)" fill={palette.pin} />
        )}

        {/* 腮红 */}
        <ellipse cx="81" cy="126" rx="9" ry="4.5" fill="#f29489" fillOpacity={petReact ? '0.68' : '0.42'} />
        <ellipse cx="139" cy="126" rx="9" ry="4.5" fill="#f29489" fillOpacity={petReact ? '0.68' : '0.42'} />
        {/* 阿栖：右眼下泪痣 */}
        {key === 'aqi' ? <circle cx="136" cy="122" r="1.4" fill="#4a312c" /> : null}
        {/* 林知夏：精致双侧小梨涡 */}
        {key === 'lin-zhixia' ? (
          <g aria-hidden="true">
            <path d="M87 132 Q89 135 87 137" fill="none" stroke="#c97a63" strokeWidth="1.3" strokeLinecap="round" />
            <path d="M133 132 Q131 135 133 137" fill="none" stroke="#c97a63" strokeWidth="1.3" strokeLinecap="round" />
          </g>
        ) : null}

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

        {/* 零（暗金义眼环） & 露娜（绯红义眼环） */}
        {key === 'zero-cyber' && !blinking && !petReact ? (
          <circle cx="130" cy="113" r="5.1" fill="none" stroke="#fde047" strokeWidth="1.2" strokeDasharray="3 2" aria-hidden="true" />
        ) : null}
        {key === 'luna-lab' && !blinking && !petReact ? (
          <circle cx="130" cy="113" r="5.1" fill="none" stroke="#fda4af" strokeWidth="1.2" strokeDasharray="3 2" aria-hidden="true" />
        ) : null}

        {/* G小谱（细金框矩形眼镜） & 顾言（细金丝圆方眼镜） */}
        {key === 'glm' ? (
          <g fill="none" stroke="#d4af37" strokeWidth="1.6" aria-hidden="true">
            <rect x="78" y="103" width="24" height="19" rx="4" />
            <rect x="118" y="103" width="24" height="19" rx="4" />
            <line x1="102" y1="112" x2="118" y2="112" />
          </g>
        ) : key === 'gu-yan' ? (
          <g fill="none" stroke="#d4af37" strokeWidth="1.35" aria-hidden="true">
            <rect x="77" y="103" width="25" height="20" rx="8" />
            <rect x="118" y="103" width="25" height="20" rx="8" />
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
