import { lazy, Suspense, useEffect, useMemo, useRef, useState } from 'react';
import { createRoom } from './roomScene';
import {
  fetchOfficialPretunedRegistry,
  resolveOfficialPretunedPuppet,
  subscribeOfficialPretunedRegistry,
} from '../stage/avatarPackApi';
import { ArrowLeft, Check, ChevronDown, Gift, Heart, Home, LoaderCircle, Lock, Maximize2, Move3d, RotateCw, Scan, Sparkles, Store, Trash2, X } from 'lucide-react';
import type { HomesteadMaterialItem, HomesteadPayload, HomesteadPlacement } from './HomesteadView';
import '../../styles/homestead-game.css';

const Live2DStageCanvas = lazy(() =>
  import('../stage/Live2DStageCanvas').then((m) => ({ default: m.Live2DStageCanvas })),
);

type Props = {
  onOpenWorkshop?: () => void;
  onPlace?: (itemId: string) => void;
  initialItem?: string;
  personaId: string;
  personas: {id:string;name?:string;avatarDataUri?:string}[];
  currentPersona?: {id:string;name?:string;avatarDataUri?:string};
  fallbackImageUrl?: string;
  videoUrl?: string;
  live2d?: import('../stage/avatarPackApi').AvatarPackInfo['live2d'];
  data: HomesteadPayload;
  busy: boolean;
  notice: string;
  onSelectPersona:(id:string)=>void;
  onBackToChat:()=>void;
  onCheckin:()=>void;
  onInteract:(action:'pet'|'gift'|'tidy')=>void;
  onEquip:(item:HomesteadMaterialItem)=>void;
  onClaim:(item:HomesteadMaterialItem)=>Promise<boolean>;
  onSave:(placements:HomesteadPlacement[])=>Promise<void>;
};

const viewKey = 'nisoo.workshop.view';
const categories = { furniture:'家具', decor:'摆件', style:'房间氛围' };
const styleSlotLabels: Record<string, string> = {
  backdrop: '房间基调',
  window: '窗外风景',
  lighting: '灯光氛围',
  ambience: '动态粒子',
};
export function HomesteadGameView(props:Props) {
  return props.onPlace ? <HomeCollection {...props}/> : <Room {...props}/>;
}

function isStyleEquipped(room: HomesteadPayload['room'], item: HomesteadMaterialItem): boolean {
  if (item.slot === 'backdrop') return room.backdropId === item.id;
  if (item.slot === 'window') return room.windowId === item.id;
  if (item.slot === 'lighting') return room.lightingId === item.id;
  if (item.slot === 'ambience') return room.ambienceId === item.id;
  return false;
}

function styleSwatchBackground(item: HomesteadMaterialItem): string {
  const p = item.preview || {};
  if (p.bg) return p.bg;
  if (p.sky) return p.sky;
  if (p.rim && p.color) return `radial-gradient(circle at 35% 35%, ${p.rim}, ${p.color} 68%, #18181b 100%)`;
  if (p.color) return `radial-gradient(circle at 40% 35%, ${p.color}, #1e293b 95%)`;
  return 'linear-gradient(135deg, #d6d3d1, #a8a29e)';
}

function HomeCollection(props: Props) {
  const {data, busy, notice} = props;
  const [category, setCategory] = useState<keyof typeof categories>('furniture');
  const [showcase, setShowcase] = useState(() => {
    try { return localStorage.getItem(viewKey) === 'showcase'; } catch { return false; }
  });
  const switchView = (next: boolean) => {
    setShowcase(next);
    try { localStorage.setItem(viewKey, next ? 'showcase' : 'grid'); } catch { /* Storage may be disabled. */ }
  };
  const choose = async (item: HomesteadMaterialItem) => {
    if (data.slotMode || category==='style') {
      if (item.unlocked) props.onEquip(item);
      else await props.onClaim(item);
      return;
    }
    if (!item.unlocked && !await props.onClaim(item)) return;
    props.onPlace?.(item.id);
  };
  const items = data.catalog.filter(i=>category==='style' ? ['backdrop','window','lighting','ambience'].includes(i.slot) : i.slot===category);
  const categoryCounts = useMemo(() => ({
    furniture: data.catalog.filter(i => i.slot === 'furniture').length,
    decor: data.catalog.filter(i => i.slot === 'decor').length,
    style: data.catalog.filter(i => ['backdrop', 'window', 'lighting', 'ambience'].includes(i.slot)).length,
  }), [data.catalog]);
  const placementCounts = useMemo(() => {
    const counts = new Map<string, number>();
    for (const p of data.placements) {
      counts.set(p.itemId, (counts.get(p.itemId) || 0) + 1);
    }
    return counts;
  }, [data.placements]);
  return <div className="homestead-game-root studio-home">
    <aside className={`hg-workshop-drawer${showcase && category!=='style' ? ' is-showcase' : ''}`}>
        <div className="hg-drawer-head"><h2>{props.currentPersona?.name}的小屋</h2>
          {category!=='style' && <div className="hg-view-switch" role="group" aria-label="展示方式">
            <button aria-pressed={!showcase} onClick={()=>switchView(false)}>物品格</button>
            <button aria-pressed={showcase} onClick={()=>switchView(true)}>展柜</button>
          </div>}
          </div>
        <div className="hg-workshop-tabs">{(Object.keys(categories) as Array<keyof typeof categories>).map(key=><button key={key} aria-pressed={category===key} onClick={()=>setCategory(key)}><span>{categories[key]}</span><em className="hg-tab-count tabular-nums">{categoryCounts[key]}</em></button>)}</div>
        {data.slotMode && category!=='style' && <small>当前服务支持各选一件家具和摆件，升级后可自由布置。</small>}
        <div key={`${category}-${showcase}`} className={`hg-workshop-list${category==='style' ? '' : ' hg-catalog'}`}>{items.map(item=>{
          if (category==='style') {
            const active = isStyleEquipped(data.room, item);
            return <article className={`hg-workshop-item${active ? ' is-equipped' : ''}`} key={item.id}>
              <span className="hg-style-swatch" style={{ background: styleSwatchBackground(item) }} aria-hidden="true" />
              <div className="hg-workshop-item-copy">
                <div className="hg-workshop-item-head">
                  <strong>{item.name}</strong>
                  <span className="hg-slot-pill">{styleSlotLabels[item.slot] || item.slot}</span>
                  {active && <span className="hg-active-pill"><Check size={11}/>使用中</span>}
                </div>
                <small>{item.tagline}</small>
              </div>
              <button disabled={busy || active} onClick={()=>void choose(item)}>{active ? '已应用' : item.unlocked ? '应用' : '领取应用'}</button>
            </article>;
          }
          const count = placementCounts.get(item.id) || 0;
          const action = item.isCustom?'缺少模型':data.slotMode?(count?'使用中':item.unlocked?'换上':'领取换上'):count?'再放一件':item.unlocked?'摆放':'领取布置';
          return <article key={item.id}>
            <button className="hg-miniature" disabled={busy || item.isCustom || (data.slotMode && count>0)} title={`${item.name} · ${item.tagline}`}
              aria-label={`${item.name}，${action}`} onClick={()=>void choose(item)}>
              {count>0 && <span className="hg-count" title={`房间内有 ${count} 件`}>×{count}</span>}
              {item.isCustom ? <Lock size={24}/> : <img src={`/models/homestead/thumbs/${encodeURIComponent(item.id)}.webp`} alt="" draggable={false}/>}
              <strong>{item.name.split('与')[0]}</strong>
              <small>{!item.unlocked && <Gift size={12}/>}{action}</small>
            </button>
          </article>;
        })}</div>
      </aside>
    {notice && <div role="status">{notice}</div>}
  </div>;
}

function Room(props: Props) {
  const {personaId, personas, currentPersona, data, busy, notice, onSave} = props;
  const anchor = useRef<HTMLButtonElement>(null);
  const [liveReady,setLiveReady] = useState(false);
  const live = props.live2d;
  const [liveFailed,setLiveFailed] = useState(false);
  const [useFigure,setUseFigure] = useState(false);
  const [registryRev, setRegistryRev] = useState(0);
  useEffect(() => {
    const unsub = subscribeOfficialPretunedRegistry(() => setRegistryRev((r) => r + 1));
    void fetchOfficialPretunedRegistry();
    return unsub;
  }, []);
  const showLive = !!live?.modelJsonUrl && !useFigure;
  const isAcrylicStandee = Boolean(registryRev >= 0 && resolveOfficialPretunedPuppet(personaId)?.homesteadStandee?.idleUrl);
  const appearance = !live?.modelJsonUrl
    ? (isAcrylicStandee ? '2.5D 高清亚克力立牌' : '3D 人偶 · 暂无 Live2D')
    : useFigure
      ? (isAcrylicStandee ? '2.5D 高清亚克力立牌' : '3D 人偶')
      : liveFailed
        ? (isAcrylicStandee ? 'Live2D 加载失败 · 已用 2.5D 立牌' : 'Live2D 加载失败 · 已用 3D 人偶')
        : liveReady
          ? 'Live2D'
          : '正在加载 Live2D';
  const interact = (action:'pet'|'gift') => {
    scene.current?.wave();
    props.onInteract(action);
  };
  const host = useRef<HTMLDivElement>(null);
  const scene = useRef<ReturnType<typeof createRoom> | null>(null);
  const [edit, setEdit] = useState(!!props.initialItem);
  const [selectedId, select] = useState<string|null>(null);
  const [placing, place] = useState(props.initialItem || '');
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState('');
  const [ready, setReady] = useState(false);
  const [attempt, retry] = useState(0);
  const [menu, setMenu] = useState(false);
  const [failed, setFailed] = useState(false);
  const catalog = useMemo(()=>new Map(data.catalog.map(item=>[item.id,item])),[data.catalog]);
  const selected = data.placements.find(p=>p.id===selectedId);
  const name = currentPersona?.name || '伙伴';
  const bondPct = Math.max(0, Math.min(100, Math.round(data.bond.progressPct)));
  const image = currentPersona?.avatarDataUri || props.fallbackImageUrl;
  const avatar = props.videoUrl ? <video className="hg-avatar" src={props.videoUrl} muted playsInline preload="metadata" aria-hidden="true"/>
    : image && (personaId==='aqi' || !image.endsWith('/avatars/default-poster.jpg')) ? <img src={image} alt=""/>
    : <span className="hg-avatar" aria-hidden="true">{name.slice(0,1)}</span>;
  const commit = async (items: HomesteadPlacement[]) => {
    const active = scene.current;
    if (!active || saving) return;
    setSaving(true);
    setFailed(false);
    place('');
    active.mode(true,'',true);
    active.sync(items);
    try { await onSave(items); }
    catch {
      active.sync(data.placements);
      select(null);
      setFailed(true);
    } finally { setSaving(false); }
  };
  const latest = useRef(commit);
  latest.current = commit;
  const initPersonaRef = useRef(personaId);
  initPersonaRef.current = personaId;
  const initRoomRef = useRef(data.room);
  initRoomRef.current = data.room;

  useEffect(()=>{
    setReady(false);
    setError('');
    try {
      const active = createRoom(host.current!, {
        persona: initPersonaRef.current,
        initialRoom: initRoomRef.current,
        anchor: anchor.current!,
        ready:()=>setReady(true), error:setError, select, change:items=>void latest.current(items),
      });
      scene.current = active;
      return ()=>{ active.dispose();scene.current=null; };
    } catch { setError('当前设备无法启动 3D 画面，请检查硬件加速。'); }
  },[attempt]);

  const prevPersonaRef = useRef(personaId);
  useEffect(() => {
    if (prevPersonaRef.current === personaId) return;
    prevPersonaRef.current = personaId;
    setEdit(false);
    place('');
    select(null);
    setLiveReady(false);
    setLiveFailed(false);
    scene.current?.setPersona(personaId);
  }, [personaId]);

  useEffect(() => {
    setLiveReady(false);
    setLiveFailed(false);
  }, [live?.modelJsonUrl]);

  useEffect(()=>scene.current?.useLive(showLive && liveReady && !liveFailed),[showLive,liveFailed,liveReady,attempt,personaId,ready]);
  useEffect(()=>scene.current?.sync(data.placements),[data.placements,attempt,ready]);
  useEffect(()=>scene.current?.style(data.room),[data.room,attempt,ready]);
  useEffect(()=>scene.current?.mode(edit,placing,saving),[edit,placing,saving,attempt,ready]);
  const fullscreen = async () => {
    try {
      if (document.fullscreenElement) await document.exitFullscreen();
      else await host.current?.closest('.homestead-game-root')?.requestFullscreen();
    } catch { scene.current?.reset(); }
  };
  const toggleEdit = () => {setEdit(!edit);place('');select(null);};
  const actions = <div className="hg-room-actions">
    {!data.slotMode && <button disabled={saving} className={edit?'is-active':''} onClick={toggleEdit}><Move3d size={17}/>{edit?'完成布置':'布置房间'}</button>}
    <button disabled={saving} onClick={()=>{place('');select(null);props.onOpenWorkshop?.();}}><Store size={17}/>2.5D 外观</button>
    <button disabled={busy || data.bond.checkedInToday} onClick={props.onCheckin}><Sparkles size={17}/>{data.bond.checkedInToday?'已签到':'每日签到'}</button>
  </div>;
  return <section className="homestead-game-root" aria-label="伙伴家园">
    <header className="homestead-game-topbar">
      <button className="hg-icon-btn" aria-label="返回对话" onClick={props.onBackToChat}><ArrowLeft size={19}/></button>
      <div className="homestead-game-brand"><Home size={18}/>家园</div>
      <div className="homestead-role-switcher">
        <button className="homestead-role-current" disabled={saving||busy} aria-expanded={menu} onClick={()=>setMenu(!menu)}>{avatar}<span>{name}</span><small style={{opacity:0.7,fontSize:11,marginLeft:2}}>已入住 {personas.length}</small><ChevronDown size={15}/></button>
        {menu && <div className="homestead-role-menu">{personas.map(role=><button key={role.id} onClick={()=>{setMenu(false);props.onSelectPersona(role.id);}}><span>{role.name}</span>{role.id===personaId && <Check size={16}/>}</button>)}</div>}
      </div>
      <div className="homestead-game-top-actions">
        <button type="button" className="hg-icon-btn" disabled={!live?.modelJsonUrl} aria-label={appearance} title={appearance} onClick={()=>setUseFigure(!useFigure)}>{showLive && liveReady && !liveFailed ? '2D':'3D'}</button>
        <span className="hg-save-state" data-failed={failed} role="status">{data.slotMode?'单件模式':saving?'保存中':failed?'保存失败，已还原':'已保存'}</span>
        <button className="hg-icon-btn" aria-label="重置视角" title="重置视角" onClick={()=>scene.current?.reset()}><Scan size={19}/></button>
        {document.fullscreenEnabled && <button className="hg-icon-btn" aria-label="全屏" onClick={()=>void fullscreen()}><Maximize2 size={17}/></button>}
      </div>
    </header>
    <div className="homestead-game-stage">
      <div className="hg-room">
        <div className="hg-scene-brand"><strong>{data.room.roomName || `${name}的小屋`}</strong><small>{appearance}</small></div>
        <div ref={host} className="hg-viewport" onPointerDown={()=>setMenu(false)}>
          <button ref={anchor} type="button" className="hg-resident" aria-label={`摸摸${name}`} title={`摸摸${name}`}
            hidden={edit || !ready || !!error} disabled={busy} onClick={()=>interact('pet')}>
            {showLive && live && (
              <Suspense fallback={null}>
                <Live2DStageCanvas key={live.modelJsonUrl} onLoadFailure={setLiveFailed} {...live} compact paused={edit} presenceState="idle" speakingLevel={0} isSpeaking={false} onReady={setLiveReady}/>
              </Suspense>
            )}
          </button>
          {!ready && !error && <div className="hg-loading"><LoaderCircle size={20}/>正在打开家园…</div>}
          {error && <div className="hg-error" role="alert">{error}<button onClick={()=>{place('');retry(attempt+1);}}>重试</button></div>}
        </div>
        {edit && selected ? <div className="hg-object-tools"><span>{catalog.get(selected.itemId)?.name}</span>
          <button disabled={saving} aria-label="旋转45度" onClick={()=>scene.current?.rotate(selected)}><RotateCw size={17}/></button>
          <button disabled={saving} aria-label="收回家具" onClick={()=>{select(null);void commit(data.placements.filter(p=>p!==selected));}}><Trash2 size={17}/></button>
          <button aria-label="取消选择" onClick={()=>select(null)}><X size={17}/></button></div>
        : placing ? <div className="hg-placement-hint"><span>点地面放下「{catalog.get(placing)?.name}」</span><button onClick={()=>place('')}>取消</button></div>
        : <div className="hg-camera-hint">{edit?'拖动家具移动，点选后旋转或收回':'拖动旋转视角 · 双指或滚轮缩放'}</div>}
        <div className="hg-dock">
          {!edit && <aside className="hg-companion-card">{avatar}<div><strong>{name}</strong><small>Lv.{data.bond.level} · {data.bond.stageTitle}</small><span className="hg-bond-rail" role="progressbar" aria-label="亲密度" aria-valuemin={0} aria-valuemax={100} aria-valuenow={bondPct}><span className="hg-bond-fill" style={{width:`${bondPct}%`}}/></span></div>
            <button disabled={busy} onClick={()=>interact('pet')}><Heart size={16}/>摸摸</button><button disabled={busy} onClick={()=>interact('gift')}><Gift size={16}/>投喂</button></aside>}
          {actions}
        </div>
      </div>
      {notice && <div className="hg-toast" role="status">{notice}</div>}
    </div>
  </section>;
}
