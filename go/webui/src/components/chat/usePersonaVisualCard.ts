import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  apiRequest,
  type AppearanceLibrary,
  type Persona,
  type PersonaVisualReference,
} from '../../lib/api';
import {
  AVATAR_PACK_UPDATED_EVENT,
  fetchAvatarPack,
  isVideoMediaURL,
  type AvatarPackInfo,
  type PresenceStateCode,
} from '../stage/avatarPackApi';

export type PersonaVisualCardData = {
  library?: AppearanceLibrary;
  references: PersonaVisualReference[];
  galleryImages: PersonaVisualReference[];
  videoReferences: PersonaVisualReference[];
  pack: AvatarPackInfo | null;
  primaryImageUrl: string;
  liveMediaUrl: string;
  liveMediaIsVideo: boolean;
  hasLive2D: boolean;
  loading: boolean;
  refresh: () => void;
};

const DEFAULT_COMPANION_ID = 'aqi';
const BUILTIN_DEFAULT_IDLE_VIDEO = '/avatars/default-idle.mp4';
const BUILTIN_DEFAULT_POSTER_IMAGE = '/avatars/default-poster.jpg';

export function usePersonaVisualCard(
  personaId: string,
  persona: Persona | undefined,
  presenceState: PresenceStateCode,
): PersonaVisualCardData {
  const [library, setLibrary] = useState<AppearanceLibrary | undefined>(undefined);
  const [references, setReferences] = useState<PersonaVisualReference[]>([]);
  const [pack, setPack] = useState<AvatarPackInfo | null>(null);
  const [loading, setLoading] = useState(false);
  const [nonce, setNonce] = useState(0);

  const refresh = useCallback(() => {
    setNonce((n) => n + 1);
  }, []);

  useEffect(() => {
    const pid = personaId || 'erdai';
    if (pid === '__direct__') {
      setPack(null);
      setLibrary(undefined);
      setReferences([]);
      setLoading(false);
      return;
    }
    let alive = true;
    setLoading(true);

    const load = async () => {
      const [bindingRes, packRes] = await Promise.allSettled([
        apiRequest<{ libraryId?: string; library?: AppearanceLibrary }>(
          `/api/v1/personas/${encodeURIComponent(pid)}/appearance-library?namespace=default`,
        ),
        fetchAvatarPack(pid),
      ]);

      if (!alive) return;

      if (packRes.status === 'fulfilled' && packRes.value) {
        setPack(packRes.value);
      } else {
        setPack(null);
      }

      if (bindingRes.status === 'fulfilled' && bindingRes.value) {
        const nextLib = bindingRes.value.library;
        const libId = bindingRes.value.libraryId || nextLib?.id || '';
        setLibrary(nextLib);
        if (libId) {
          try {
            const refRes = await apiRequest<{ items?: PersonaVisualReference[] }>(
              `/api/v1/appearance-libraries/${encodeURIComponent(libId)}/references?namespace=default`,
            );
            if (!alive) return;
            const list = Array.isArray(refRes?.items)
              ? refRes.items.filter((item) => item.enabled !== false)
              : [];
            setReferences(list);
          } catch {
            if (alive) setReferences([]);
          }
        } else {
          setReferences([]);
        }
      } else {
        setLibrary(undefined);
        setReferences([]);
      }

      if (alive) setLoading(false);
    };

    void load();

    const onUpdated = (ev: Event) => {
      const detail = (ev as CustomEvent<AvatarPackInfo>).detail;
      if (detail && detail.personaId === pid) {
        setPack(detail);
      }
    };
    window.addEventListener(AVATAR_PACK_UPDATED_EVENT, onUpdated);

    return () => {
      alive = false;
      window.removeEventListener(AVATAR_PACK_UPDATED_EVENT, onUpdated);
    };
  }, [personaId, nonce]);

  const galleryImages = useMemo(() => {
    return references
      .filter((ref) => ref.mediaType !== 'video' && Boolean(ref.contentUrl))
      .slice()
      .sort((a, b) => {
        if (Boolean(a.isPrimary) !== Boolean(b.isPrimary)) {
          return a.isPrimary ? -1 : 1;
        }
        return (a.sortOrder ?? 999) - (b.sortOrder ?? 999);
      });
  }, [references]);

  const videoReferences = useMemo(() => {
    return references
      .filter((ref) => ref.mediaType === 'video' && Boolean(ref.contentUrl))
      .slice()
      .sort((a, b) => (a.sortOrder ?? 999) - (b.sortOrder ?? 999));
  }, [references]);

  const liveMediaUrl = useMemo(() => {
    if (pack?.mode === 'states' || (pack?.mode === 'live2d' && !pack.live2d?.hasCubismCore)) {
      const states = pack.states || {};
      const slotUrl = states[presenceState] || states.idle || '';
      if (slotUrl) return slotUrl;
    }
    if (videoReferences[0]?.contentUrl) {
      return videoReferences[0].contentUrl;
    }
    if (!personaId || personaId === DEFAULT_COMPANION_ID) {
      return BUILTIN_DEFAULT_IDLE_VIDEO;
    }
    return '';
  }, [pack, personaId, presenceState, videoReferences]);

  const liveMediaIsVideo = Boolean(
    liveMediaUrl &&
      (isVideoMediaURL(liveMediaUrl) ||
        liveMediaUrl === videoReferences[0]?.contentUrl ||
        liveMediaUrl === BUILTIN_DEFAULT_IDLE_VIDEO),
  );
  const hasLive2D = Boolean(pack?.mode === 'live2d' && pack.live2d?.hasCubismCore && pack.live2d?.modelJsonUrl);

  const primaryImageUrl = useMemo(() => {
    const primaryRef = galleryImages.find((ref) => ref.isPrimary)?.contentUrl;
    if (primaryRef) return primaryRef;
    if (galleryImages[0]?.contentUrl) return galleryImages[0].contentUrl;
    if (library?.previewUrl) return library.previewUrl;
    if (persona?.avatarDataUri) return persona.avatarDataUri;
    if (pack?.mode === 'states' || (pack?.mode === 'live2d' && !pack.live2d?.hasCubismCore)) {
      const candidate = pack.states?.[presenceState] || pack.states?.idle || '';
      if (candidate && !isVideoMediaURL(candidate)) return candidate;
    }
    if (!personaId || personaId === DEFAULT_COMPANION_ID) {
      return BUILTIN_DEFAULT_POSTER_IMAGE;
    }
    return '';
  }, [galleryImages, library?.previewUrl, pack, persona?.avatarDataUri, personaId, presenceState]);

  return {
    library,
    references,
    galleryImages,
    videoReferences,
    pack,
    primaryImageUrl,
    liveMediaUrl,
    liveMediaIsVideo,
    hasLive2D,
    loading,
    refresh,
  };
}
