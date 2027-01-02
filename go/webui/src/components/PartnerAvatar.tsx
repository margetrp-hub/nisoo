import './partner-avatar.css';
import {
  PARTNER_PRESENCE_LABELS,
  partnerAvatarSeed,
  type PartnerPresenceState,
} from './partnerAvatarModel';

export { partnerPresenceState, partnerAvatarSeed, PARTNER_PRESENCE_LABELS } from './partnerAvatarModel';
export type { PartnerPresenceState } from './partnerAvatarModel';

export function PartnerAvatar({
  id,
  name,
  platform,
  account,
  avatarDataUri,
  presence,
  size = 42,
  className = '',
}: {
  id: string;
  name?: string;
  /** Platform dimension of the seed, e.g. preferredEngine / sourceKind. */
  platform?: string;
  /** Account dimension of the seed; defaults to the partner id. */
  account?: string;
  /** Custom avatar always wins over the generated default. */
  avatarDataUri?: string;
  presence?: PartnerPresenceState;
  size?: number;
  className?: string;
}) {
  const seed = partnerAvatarSeed({ id, name, platform, account });
  const label = presence ? `${name || id} · ${PARTNER_PRESENCE_LABELS[presence]}` : name || id;
  return (
    <span
      className={`nisoo-partner-avatar${presence ? ` is-${presence}` : ''} ${className}`.trim()}
      style={{ width: size, height: size, fontSize: Math.max(10, Math.round(size * 0.36)) }}
      role="img"
      aria-label={label}
      title={label}
    >
      {avatarDataUri ? (
        <img src={avatarDataUri} alt="" />
      ) : (
        <span
          className="nisoo-partner-avatar-generated"
          style={{
            background: `linear-gradient(${seed.angle}deg, hsl(${seed.hueA} 40% 42%), hsl(${seed.hueB} 44% 32%))`,
          }}
          aria-hidden="true"
        >
          {seed.initials}
        </span>
      )}
      {presence ? <i className="nisoo-partner-avatar-dot" aria-hidden="true" /> : null}
    </span>
  );
}
