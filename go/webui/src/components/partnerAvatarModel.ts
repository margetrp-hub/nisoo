export type PartnerPresenceState = 'online' | 'working' | 'cooldown' | 'invalid';

export const PARTNER_PRESENCE_LABELS: Record<PartnerPresenceState, string> = {
  online: '在线',
  working: '执行中',
  cooldown: '冷却中',
  invalid: '已失效',
};

/**
 * Derive the four-state presence ring from whatever status fields a surface
 * has. Archived/disabled and credential-expired partners read as invalid;
 * rate-limited / cooling partners read as cooldown; anything with live work
 * is working; the rest are online.
 */
export function partnerPresenceState(input: {
  status?: string;
  lifecycleTier?: string;
  activeTaskCount?: number;
}): PartnerPresenceState {
  const status = (input.status || '').toLowerCase();
  if (
    input.lifecycleTier === 'archived' ||
    ['archived', 'disabled', 'invalid', 'expired', 'offline', 'missing', 'unavailable', 'error'].includes(status)
  ) {
    return 'invalid';
  }
  if (['cooldown', 'cooling', 'rate_limited', 'rate-limited', 'throttled', 'quota_exhausted'].includes(status)) {
    return 'cooldown';
  }
  if (status === 'working' || status === 'running' || (input.activeTaskCount || 0) > 0) {
    return 'working';
  }
  return 'online';
}

function hashSeed(seed: string): number {
  let h = 2166136261;
  for (let i = 0; i < seed.length; i += 1) {
    h ^= seed.charCodeAt(i);
    h = Math.imul(h, 16777619);
  }
  return h >>> 0;
}

/**
 * Deterministic default avatar identity: the seed is platform + account, so
 * two accounts on the same platform still get different hues/patterns, and
 * the same partner looks identical on every surface and every launch.
 */
export function partnerAvatarSeed(input: {
  id: string;
  name?: string;
  platform?: string;
  account?: string;
}): { hueA: number; hueB: number; angle: number; initials: string } {
  const platform = (input.platform || '').trim().toLowerCase();
  const account = (input.account || input.id || '').trim().toLowerCase();
  const h = hashSeed(`${platform}::${account}`);
  const hueA = h % 360;
  const hueB = (hueA + 40 + ((h >> 9) % 80)) % 360;
  const angle = (h >> 17) % 360;
  const label = (input.name || input.id || '?').trim();
  const initials = Array.from(label).slice(0, 2).join('').toUpperCase() || '?';
  return { hueA, hueB, angle, initials };
}

