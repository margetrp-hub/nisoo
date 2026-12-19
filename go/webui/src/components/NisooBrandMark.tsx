import { memo } from 'react';

/**
 * Canonical Nisoo Warm-Window House ('oo') brand mark.
 * Neutral charcoal + warm-paper palette matching public/favicon.svg.
 */
export const NisooBrandMark = memo(function NisooBrandMark({
  size = 28,
  className = '',
  title = 'Nisoo',
}: {
  size?: number;
  className?: string;
  title?: string;
}) {
  return (
    <svg
      xmlns="http://www.w3.org/2000/svg"
      viewBox="0 0 64 64"
      width={size}
      height={size}
      fill="none"
      className={className ? `nisoo-brand-mark ${className}` : 'nisoo-brand-mark'}
      role="img"
      aria-label={title}
    >
      <defs>
        <linearGradient id="nisooMarkCharcoal" x1="8" y1="4" x2="56" y2="60" gradientUnits="userSpaceOnUse">
          <stop offset="0%" stopColor="#272420" />
          <stop offset="100%" stopColor="#141311" />
        </linearGradient>
        <radialGradient id="nisooMarkWindow" cx="42%" cy="38%" r="58%">
          <stop offset="0%" stopColor="#fffbeb" />
          <stop offset="52%" stopColor="#fde68a" />
          <stop offset="100%" stopColor="#d97706" />
        </radialGradient>
      </defs>
      <rect x="2" y="2" width="60" height="60" rx="16" fill="url(#nisooMarkCharcoal)" stroke="#3b352d" strokeWidth="1.5" />
      <path d="M13 31.5 L32 14.5 L51 31.5" stroke="#efe6d5" strokeWidth="4.2" strokeLinecap="round" strokeLinejoin="round" />
      <rect x="17.5" y="30" width="29" height="20.5" rx="7.5" fill="#1d1a16" stroke="#c8bcab" strokeWidth="2.1" />
      <circle cx="26.5" cy="40.2" r="4.5" fill="url(#nisooMarkWindow)" />
      <circle cx="37.5" cy="40.2" r="4.5" fill="url(#nisooMarkWindow)" />
      <circle cx="25.2" cy="38.9" r="1.15" fill="#ffffff" />
      <circle cx="36.2" cy="38.9" r="1.15" fill="#ffffff" />
    </svg>
  );
});
