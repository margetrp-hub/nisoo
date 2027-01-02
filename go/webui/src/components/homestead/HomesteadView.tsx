import { createDelayedLoading } from '@ai-design-system/effects';
import { UiEmptyState, UiSkeleton } from '@ai-design-system/react';
import { lazy, memo, Suspense, useCallback, useEffect, useRef, useState } from 'react';
import { apiRequest, type Persona } from '../../lib/api';
import '../../styles/homestead.css';
const HomesteadGameView = lazy(() => import('./HomesteadGameView').then((module) => ({ default: module.HomesteadGameView })));

export type HomesteadSlot = 'backdrop' | 'window' | 'lighting' | 'furniture' | 'decor' | 'ambience';

export interface HomesteadMaterialItem {
  id: string;
  slot: HomesteadSlot;
  name: string;
  tagline: string;
  author: string;
  rarity: string;
  requiredLevel: number;
  workshopFree: boolean;
  preview: Record<string, string>;
  tags: string[];
  downloads: number;
  isCustom: boolean;
  unlocked: boolean;
  unlockSource?: string;
}

export interface HomesteadBondRecord {
  personaId: string;
  personaName?: string;
  affinityPoints: number;
  level: number;
  stageTitle: string;
  levelMinPoints: number;
  nextLevelPoints: number;
  progressPct: number;
  checkinStreak: number;
  lastCheckinDate: string;
  checkedInToday: boolean;
  dailyChatPoints: number;
  dailyChatCap: number;
  dailyInteractPoints: number;
  dailyInteractCap: number;
  totalCheckins: number;
  totalChats: number;
  totalInteractions: number;
  updatedAt: string;
}

export interface HomesteadRoomRecord {
  personaId: string;
  roomName: string;
  backdropId: string;
  windowId: string;
  lightingId: string;
  furnitureId: string;
  decorId: string;
  ambienceId: string;
  customNote: string;
  updatedAt: string;
}

export interface HomesteadPlacement {
  id: string;
  itemId: string;
  x: number;
  y: number;
  z: number;
  rotation: number;
  scale: number;
}

export interface HomesteadPayload {
  personaId: string;
  bond: HomesteadBondRecord;
  room: HomesteadRoomRecord;
  placements: HomesteadPlacement[];
  slotMode: boolean;
  catalog: HomesteadMaterialItem[];
  allBonds: HomesteadBondRecord[];
}

// Legacy servers persist a single selection in each slot, not coordinates.
function slotPlacements(room: HomesteadRoomRecord, catalog: HomesteadMaterialItem[]): HomesteadPlacement[] {
  return [
    { id: 'furniture', itemId: room.furnitureId, x: -1.1, z: -1.4 },
    { id: 'decor', itemId: room.decorId, x: 0, z: room.decorId === 'decor_fairy_lights' ? -2.48 : -0.4 },
  ].filter(p => catalog.some(i => i.id === p.itemId && !i.isCustom))
    .map(p => ({ ...p, y: 0, scale: 1, rotation: 0 }));
}

export const HomesteadView = memo(function HomesteadView({
  personaId,
  personas,
  currentPersona,
  fallbackImageUrl, live2d, videoUrl,
  onSelectPersona,
  onBackToChat,
  onBondChanged, onPlace, onOpenWorkshop, initialItem,
}: {
  personaId: string;
  personas: Persona[];
  currentPersona?: Persona;
  fallbackImageUrl?: string;
  videoUrl?: string;
  live2d?: import('../stage/avatarPackApi').AvatarPackInfo['live2d'];
  onSelectPersona: (nextPersonaId: string) => void;
  onBackToChat: () => void;
  onPlace?: (id: string) => void;
  onOpenWorkshop?: () => void;
  initialItem?: string;
  onBondChanged?: (bond: HomesteadBondRecord) => void;
}) {
  const [initialPlacement] = useState(initialItem);
  const [data, setData] = useState<HomesteadPayload | null>(null);
  const [loading, setLoading] = useState(true);
  const [showSkeleton, setShowSkeleton] = useState(false);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    const delayed = createDelayedLoading({ delayMs: 160, minDurationMs: 280, onChange: setShowSkeleton });
    delayed.setLoading(loading && !data);
    return () => delayed.destroy();
  }, [loading, data]);
  const [notice, setNotice] = useState('');
  const dataRef = useRef(data);
  dataRef.current = data;
  const busyRef = useRef(busy);
  busyRef.current = busy;
  const loadAbortRef = useRef<AbortController | null>(null);
  const loadSeqRef = useRef(0);
  const showNotice = useCallback((msg: string) => {
    setNotice(msg);
  }, []);

  useEffect(() => {
    if (!notice) return;
    const timer = window.setTimeout(() => setNotice(''), 3200);
    return () => window.clearTimeout(timer);
  }, [notice]);

  const loadHomestead = useCallback(async (pid: string) => {
    loadAbortRef.current?.abort();
    const controller = new AbortController();
    loadAbortRef.current = controller;
    const seq = ++loadSeqRef.current;
    setLoading(true);
    try {
      const res = await apiRequest<Omit<HomesteadPayload, 'slotMode' | 'placements'> & { placements?: HomesteadPlacement[] }>(
        `/api/v1/companion/homestead?personaId=${encodeURIComponent(pid)}`,
        { signal: controller.signal },
      );
      if (controller.signal.aborted || loadSeqRef.current !== seq) return;
      setData({ ...res, slotMode: !Array.isArray(res.placements), placements: res.placements ?? slotPlacements(res.room, res.catalog) });
      onBondChanged?.(res.bond);
    } catch (err) {
      if (err instanceof Error && err.name === 'AbortError') return;
      if (loadSeqRef.current === seq) {
        showNotice(err instanceof Error ? err.message : '加载家园数据失败');
      }
    } finally {
      if (loadSeqRef.current === seq) {
        setLoading(false);
      }
    }
  }, [onBondChanged, showNotice]);

  useEffect(() => {
    void loadHomestead(personaId);
    return () => {
      loadAbortRef.current?.abort();
    };
  }, [personaId, loadHomestead]);

  const handleCheckin = useCallback(async () => {
    if (!dataRef.current || busyRef.current) return;
    setBusy(true);
    try {
      const res = await apiRequest<{
        bond: HomesteadBondRecord;
        gainedPoints: number;
        alreadyChecked: boolean;
        catalog: HomesteadMaterialItem[];
        allBonds: HomesteadBondRecord[];
      }>('/api/v1/companion/homestead/checkin', {
        method: 'POST',
        body: JSON.stringify({ personaId }),
      });
      setData((prev) =>
        prev
          ? { ...prev, bond: res.bond, catalog: res.catalog || prev.catalog, allBonds: res.allBonds || prev.allBonds }
          : prev,
      );
      onBondChanged?.(res.bond);
      if (res.alreadyChecked) {
        showNotice(`今天已经给 ${res.bond.personaName || currentPersona?.name} 签过到啦，明天再来继续连签！`);
      } else {
        showNotice(
          `今日签到成功！${res.bond.personaName || currentPersona?.name} 亲密度 +${res.gainedPoints}（连续 ${res.bond.checkinStreak} 天）`,
        );
      }
    } catch (err) {
      showNotice(err instanceof Error ? err.message : '签到失败');
    } finally {
      setBusy(false);
    }
  }, [currentPersona?.name, onBondChanged, personaId, showNotice]);

  const handleInteract = useCallback(async (action: 'pet' | 'gift' | 'tidy') => {
    if (!dataRef.current || busyRef.current) return;
    setBusy(true);
    try {
      const res = await apiRequest<{
        bond: HomesteadBondRecord;
        gainedPoints: number;
        reaction: string;
        catalog: HomesteadMaterialItem[];
        allBonds: HomesteadBondRecord[];
      }>('/api/v1/companion/homestead/interact', {
        method: 'POST',
        body: JSON.stringify({ personaId, action }),
      });
      setData((prev) =>
        prev
          ? { ...prev, bond: res.bond, catalog: res.catalog || prev.catalog, allBonds: res.allBonds || prev.allBonds }
          : prev,
      );
      onBondChanged?.(res.bond);
      showNotice(res.reaction);
    } catch (err) {
      showNotice(err instanceof Error ? err.message : '互动失败');
    } finally {
      setBusy(false);
    }
  }, [onBondChanged, personaId, showNotice]);

  const handleEquipItem = useCallback(async (item: HomesteadMaterialItem) => {
    if (!dataRef.current || busyRef.current) return;
    if (!item.unlocked) {
      showNotice(`「${item.name}」需亲密 Lv.${item.requiredLevel} 解锁，也可点击「工坊直领」直接获得！`);
      return;
    }
    setBusy(true);
    try {
      const res = await apiRequest<{ room: HomesteadRoomRecord }>('/api/v1/companion/homestead/room', {
        method: 'PUT',
        body: JSON.stringify({
          personaId,
          [`${item.slot}Id`]: item.id,
        }),
      });
      setData((prev) => (prev ? { ...prev, room: res.room, placements: prev.slotMode ? slotPlacements(res.room, prev.catalog) : prev.placements } : prev));
      onPlace?.('');
      showNotice(`已为 ${currentPersona?.name || '她'} 换上「${item.name}」`);
    } catch (err) {
      showNotice(err instanceof Error ? err.message : '更换装扮失败');
    } finally {
      setBusy(false);
    }
  }, [currentPersona?.name, onPlace, personaId, showNotice]);

  const handleClaimWorkshop = useCallback(async (item: HomesteadMaterialItem, equipNow: boolean): Promise<boolean> => {
    if (!dataRef.current || busyRef.current) return false;
    setBusy(true);
    try {
      const res = await apiRequest<{
        item: HomesteadMaterialItem;
        room?: HomesteadRoomRecord;
        catalog: HomesteadMaterialItem[];
      }>('/api/v1/companion/workshop/claim', {
        method: 'POST',
        body: JSON.stringify({
          personaId,
          itemId: item.id,
          applyAllPersonas: false,
          equipNow,
        }),
      });
      setData((prev) =>
        prev
          ? {
              ...prev,
              room: res.room || prev.room,
              placements: prev.slotMode && res.room ? slotPlacements(res.room, res.catalog || prev.catalog) : prev.placements,
              catalog: res.catalog || prev.catalog,
            }
          : prev,
      );
      showNotice(
        equipNow
          ? `已在创意工坊直接获得「${item.name}」并装进 ${currentPersona?.name || '她'} 的房子！`
          : `已在创意工坊直接获得「${item.name}」`,
      );
      if (equipNow) onPlace?.('');
      return true;
    } catch (err) {
      showNotice(err instanceof Error ? err.message : '工坊领取失败');
      return false;
    } finally {
      setBusy(false);
    }
  }, [currentPersona?.name, onPlace, personaId, showNotice]);

  const handleSavePlacements = useCallback(async (placements: HomesteadPlacement[]) => {
    try {
      const res = await apiRequest<{ placements: HomesteadPlacement[] }>('/api/v1/companion/homestead/placements', {
        method: 'PUT',
        body: JSON.stringify({ personaId, placements }),
      });
      if (!Array.isArray(res.placements)) throw new Error('服务未确认房间布置，请重新加载家园');
      setData((prev) => (prev ? { ...prev, placements: res.placements } : prev));
    } catch (err) {
      showNotice(err instanceof Error ? err.message : '保存房间布置失败');
      throw err;
    }
  }, [personaId, showNotice]);

  const handleInteractCb = useCallback((action: 'pet' | 'gift' | 'tidy') => {
    void handleInteract(action);
  }, [handleInteract]);

  const handleClaimCb = useCallback((item: HomesteadMaterialItem) => {
    const slotMode = Boolean(dataRef.current?.slotMode);
    return handleClaimWorkshop(item, slotMode || (item.slot !== 'decor' && item.slot !== 'furniture'));
  }, [handleClaimWorkshop]);

  if (!data) {
    return (
      <section className="homestead-root" role="status" style={{ padding: 24, display: 'grid', placeItems: 'center' }}>
        {loading ? (
          showSkeleton ? (
            <div style={{ width: 'min(420px, 100%)', display: 'grid', gap: 12 }}>
              <UiSkeleton lines={3} />
              <UiSkeleton lines={2} />
            </div>
          ) : null
        ) : (
          <UiEmptyState
            illustration="offline"
            title="家园暂时无法连接"
            description={notice || '请检查服务连接状态后重试。'}
          >
            <div style={{ display: 'flex', gap: 8, justifyContent: 'center' }}>
              <button type="button" className="nisoo-primary-pill-sm" onClick={() => void loadHomestead(personaId)}>
                重新连接
              </button>
              <button type="button" className="nisoo-soft-pill-sm" onClick={onBackToChat}>
                返回对话
              </button>
            </div>
          </UiEmptyState>
        )}
      </section>
    );
  }
  return <Suspense fallback={<section className="homestead-root" role="status" style={{ padding: 24, display: 'grid', placeItems: 'center' }}><div style={{ width: 'min(420px, 100%)' }}><UiSkeleton lines={3} /></div></section>}>
    <HomesteadGameView
      onPlace={onPlace} onOpenWorkshop={onOpenWorkshop} initialItem={initialPlacement}
      personaId={personaId}
      personas={personas}
      currentPersona={currentPersona}
      fallbackImageUrl={fallbackImageUrl} videoUrl={videoUrl} live2d={live2d}
      data={data}
      busy={busy}
      notice={notice}
      onSelectPersona={onSelectPersona}
      onBackToChat={onBackToChat}
      onCheckin={handleCheckin}
      onInteract={handleInteractCb}
      onEquip={handleEquipItem}
      onClaim={handleClaimCb}
      onSave={handleSavePlacements}
    />
  </Suspense>;
});
