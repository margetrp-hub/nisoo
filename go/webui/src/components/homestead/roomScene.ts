import { createResident } from './roomResident';
import * as THREE from 'three';
import { GLTFLoader } from 'three/addons/loaders/GLTFLoader.js';
import { OrbitControls } from 'three/addons/controls/OrbitControls.js';
import { RoomEnvironment } from 'three/addons/environments/RoomEnvironment.js';
import { isGloballyHidden, subscribeGlobalVisibility } from '../stage/ChibiStateStageMedia';
import type { HomesteadPlacement as Placement, HomesteadRoomRecord } from './HomesteadView';

type Events = {
  persona: string;
  initialRoom?: HomesteadRoomRecord;
  anchor: HTMLElement;
  ready: () => void;
  error: (message: string) => void;
  select: (id: string | null) => void;
  change: (items: Placement[]) => void;
};

const TEXTURE_SLOTS = [
  'map',
  'normalMap',
  'roughnessMap',
  'metalnessMap',
  'emissiveMap',
  'aoMap',
  'alphaMap',
  'bumpMap',
  'lightMap',
  'envMap',
  'specularMap',
  'clearcoatMap',
  'clearcoatRoughnessMap',
  'clearcoatNormalMap',
  'sheenColorMap',
  'sheenRoughnessMap',
  'transmissionMap',
  'thicknessMap',
] as const;

function disposeMaterialWithTextures(mat: THREE.Material, disposedTextures: Set<THREE.Texture>) {
  const rec = mat as unknown as Record<string, unknown>;
  for (const slot of TEXTURE_SLOTS) {
    const val = rec[slot];
    if (val instanceof THREE.Texture && !disposedTextures.has(val)) {
      disposedTextures.add(val);
      val.dispose();
    }
  }
  mat.dispose();
}

export function createRoom(host: HTMLElement, events: Events) {
  const touch = matchMedia('(pointer: coarse)').matches || host.clientWidth < 700;
  const scene = new THREE.Scene();
  const camera = new THREE.OrthographicCamera(-5, 5, 5, -5, .1, 60);
  const renderer = new THREE.WebGLRenderer({alpha:true, antialias:true, powerPreference:touch?'low-power':'default'});
  renderer.setPixelRatio(Math.min(devicePixelRatio, touch ? 1.5 : 2));
  renderer.shadowMap.enabled = true;
  renderer.shadowMap.autoUpdate = false;
  renderer.shadowMap.type = THREE.PCFShadowMap;
  renderer.toneMapping = THREE.ACESFilmicToneMapping;
  renderer.toneMappingExposure = 1.16;
  const pmrem = new THREE.PMREMGenerator(renderer);
  const envRoom = new RoomEnvironment();
  const envTarget = pmrem.fromScene(envRoom, 0.04);
  envRoom.dispose();
  scene.environment = envTarget.texture;
  scene.environmentIntensity = 0.52;
  const canvas = renderer.domElement;
  canvas.className = 'homestead-game-canvas';
  canvas.setAttribute('aria-label','三维家园，拖动旋转，双指或滚轮缩放');
  host.appendChild(canvas);
  const hemi = new THREE.HemisphereLight('#fff3df','#97816c',1.92);
  const sun = new THREE.DirectionalLight('#ffebcd',2.55);
  sun.position.set(4,9,5);
  sun.castShadow = true;
  sun.shadow.mapSize.setScalar(touch ? 512 : 1024);
  sun.shadow.normalBias = .025;
  sun.shadow.bias = -.00035;
  Object.assign(sun.shadow.camera,{left:-6,right:6,top:6,bottom:-6,near:.1,far:26});
  sun.shadow.camera.updateProjectionMatrix();
  const fillLight = new THREE.DirectionalLight('#d9ecff',.45);
  scene.add(hemi,sun,fillLight);

  // Dynamic 3D Ambience Particle System (stardust | rain | sakura | fireflies | snow)
  const AMBIENCE_COUNT = touch ? 36 : 64;
  const ambPositions = new Float32Array(AMBIENCE_COUNT * 3);
  const ambPhases = new Float32Array(AMBIENCE_COUNT);
  for (let i = 0; i < AMBIENCE_COUNT; i++) {
    ambPositions[i * 3] = (Math.random() - 0.5) * 6.4;
    ambPositions[i * 3 + 1] = 0.4 + Math.random() * 3.8;
    ambPositions[i * 3 + 2] = (Math.random() - 0.5) * 5.2;
    ambPhases[i] = Math.random() * Math.PI * 2;
  }
  const ambGeo = new THREE.BufferGeometry();
  ambGeo.setAttribute('position', new THREE.BufferAttribute(ambPositions, 3));
  const ambMat = new THREE.PointsMaterial({
    color: '#dbeafe',
    size: 0.10,
    transparent: true,
    opacity: 0.65,
    depthWrite: false,
    sizeAttenuation: true,
  });
  const ambPoints = new THREE.Points(ambGeo, ambMat);
  ambPoints.frustumCulled = false;
  scene.add(ambPoints);
  let activeAmbience = events.initialRoom?.ambienceId || 'amb_stardust';
  let lastAmbTick = performance.now();

  function applyAmbienceStyle(ambienceId: string) {
    activeAmbience = ambienceId || 'amb_stardust';
    const presets: Record<string, { color: string; size: number; opacity: number }> = {
      amb_stardust: { color: '#dbeafe', size: 0.095, opacity: 0.65 },
      amb_soft_rain: { color: '#99f6e4', size: 0.075, opacity: 0.55 },
      amb_sakura_petals: { color: '#fbcfe8', size: 0.145, opacity: 0.82 },
      amb_fireflies: { color: '#fde047', size: 0.135, opacity: 0.88 },
      amb_winter_snow: { color: '#f1f5f9', size: 0.115, opacity: 0.78 },
    };
    const cfg = presets[activeAmbience] || presets.amb_stardust;
    ambMat.color.set(cfg.color);
    ambMat.size = cfg.size;
    ambMat.opacity = cfg.opacity;
  }
  applyAmbienceStyle(activeAmbience);

  function stepAmbience(now: number) {
    const dt = Math.min(0.12, Math.max(0.008, (now - lastAmbTick) / 1000));
    lastAmbTick = now;
    if (reduced.matches) return;
    const t = now * 0.001;
    const pos = ambGeo.attributes.position as THREE.BufferAttribute;
    const arr = pos.array as Float32Array;
    for (let i = 0; i < AMBIENCE_COUNT; i++) {
      const ix = i * 3;
      const ph = ambPhases[i];
      if (activeAmbience === 'amb_soft_rain') {
        arr[ix] -= dt * 0.42;
        arr[ix + 1] -= dt * 3.1;
        if (arr[ix + 1] < 0.15) { arr[ix + 1] = 4.3; arr[ix] = (Math.random() - 0.5) * 6.4; }
      } else if (activeAmbience === 'amb_sakura_petals') {
        arr[ix] += Math.sin(t * 1.2 + ph) * dt * 0.34;
        arr[ix + 1] -= dt * 0.46;
        arr[ix + 2] += Math.cos(t * 0.9 + ph) * dt * 0.22;
        if (arr[ix + 1] < 0.15) { arr[ix + 1] = 4.2; arr[ix] = (Math.random() - 0.5) * 6.2; }
      } else if (activeAmbience === 'amb_winter_snow') {
        arr[ix] += Math.sin(t * 0.7 + ph) * dt * 0.18;
        arr[ix + 1] -= dt * 0.36;
        if (arr[ix + 1] < 0.15) { arr[ix + 1] = 4.2; arr[ix] = (Math.random() - 0.5) * 6.2; }
      } else if (activeAmbience === 'amb_fireflies') {
        arr[ix] += Math.sin(t * 0.95 + ph) * dt * 0.28;
        arr[ix + 1] += Math.cos(t * 1.3 + ph) * dt * 0.22;
        arr[ix + 2] += Math.sin(t * 0.75 + ph * 1.7) * dt * 0.22;
        if (arr[ix + 1] < 0.35) arr[ix + 1] = 0.45;
        if (arr[ix + 1] > 3.9) arr[ix + 1] = 3.8;
      } else {
        arr[ix] += Math.sin(t * 0.45 + ph) * dt * 0.08;
        arr[ix + 1] += dt * 0.14;
        if (arr[ix + 1] > 4.2) { arr[ix + 1] = 0.35; arr[ix] = (Math.random() - 0.5) * 6.2; }
      }
    }
    if (activeAmbience === 'amb_fireflies') {
      ambMat.opacity = 0.56 + 0.34 * (0.5 + 0.5 * Math.sin(t * 2.4));
    }
    pos.needsUpdate = true;
  }
  camera.position.set(8,10,12);
  const controls = new OrbitControls(camera,canvas);
  controls.target.set(0,2,0);
  controls.enablePan = false;
  controls.minAzimuthAngle = .06;
  controls.maxAzimuthAngle = Math.PI/2-.1;
  controls.minPolarAngle = .42;
  controls.maxPolarAngle = 1.2;
  controls.minZoom = .8;
  controls.maxZoom = 2.5;
  controls.rotateSpeed = .55;
  controls.update();
  let closed = false, frame = 0;
  let resident = createResident(events.persona, () => draw());
  let activePersonaId = events.persona;
  scene.add(resident.root);
  const reduced = matchMedia('(prefers-reduced-motion: reduce)');
  let timer = 0, waveUntil = 0, live = false, inViewport = true;
  let viewW = host.clientWidth, viewH = host.clientHeight;
  let cachedRect: DOMRect | null = null;
  let shadowDirty = true;
  const lastAnchor = { x: NaN, y: NaN, w: NaN, h: NaN };

  // Scratch math objects reused across frames to eliminate GC churn.
  const scratchBounds = new THREE.Box3();
  const scratchVec = new THREE.Vector3();
  const scratchCenter = new THREE.Vector3();
  const scratchSize = new THREE.Vector3();
  const scratchProj = new THREE.Vector3();
  const scratchNdc = new THREE.Vector2();
  const scratchHit = new THREE.Vector3();
  const scratchFloorBox = new THREE.Box3();

  function markShadowDirty() {
    shadowDirty = true;
  }
  function wave() {
    waveUntil = performance.now()+940;
    markShadowDirty();
    draw();
  }
  function useLive(enabled:boolean) {
    if (live !== enabled) {
      live = enabled;
      markShadowDirty();
    }
    draw();
  }
  function pauseChanged() {clearTimeout(timer); draw();}
  const unsubGlobalVis = subscribeGlobalVisibility(pauseChanged);
  reduced.addEventListener('change',pauseChanged);
  const io = typeof IntersectionObserver !== 'undefined'
    ? new IntersectionObserver((entries) => {
        const entry = entries[0];
        if (!entry) return;
        const next = entry.isIntersecting;
        if (next !== inViewport) {
          inViewport = next;
          pauseChanged();
        }
      }, { threshold: 0.01 })
    : null;
  io?.observe(host);

  let shell: THREE.Object3D | undefined;
  const shellClonedMaterials: THREE.Material[] = [];
  let activeShellId = '';
  let shellRequestNonce = 0;
  const corners: THREE.Vector3[] = [];
  // Fit the visible floor and walls, not the empty upper front corner of a box.
  // OrbitControls owns zoom. Resizing never compounds a camera translation.
  function render() {
    frame = 0;
    const width = viewW, height = viewH;
    if (!width || !height || !corners.length) return;
    camera.updateMatrixWorld();
    scratchBounds.makeEmpty();
    for (let i = 0; i < corners.length; i++) {
      scratchVec.copy(corners[i]).applyMatrix4(camera.matrixWorldInverse);
      scratchBounds.expandByPoint(scratchVec);
    }
    scratchBounds.getCenter(scratchCenter);
    scratchBounds.getSize(scratchSize);
    const scale = Math.max(scratchSize.x / width, scratchSize.y / height) * 1.075;
    camera.left = scratchCenter.x - width * scale / 2;
    camera.right = scratchCenter.x + width * scale / 2;
    camera.bottom = scratchCenter.y - height * scale / 2;
    camera.top = scratchCenter.y + height * scale / 2;
    camera.updateProjectionMatrix();
    const now = performance.now();
    const waveAmt = reduced.matches ? 0 : Math.sin(Math.PI*Math.max(0,waveUntil-now)/940);
    const showResident = !editing && !live;
    resident.root.visible = showResident;
    if (!editing) {
      if (showResident) {
        resident.pose(controls.getAzimuthalAngle(),Math.PI/2-controls.getPolarAngle(),reduced.matches?0:now/1000,waveAmt,!reduced.matches && now%4200<160);
        if (waveAmt > 0 || now < waveUntil) shadowDirty = true;
      }
      scratchProj.copy(resident.root.position).project(camera);
      const px = height*camera.zoom/(camera.top-camera.bottom);
      const nextX = Math.round((1 + scratchProj.x) * width / 2);
      const nextY = Math.round((1 - scratchProj.y) * height / 2);
      const nextW = Math.round(Math.max(44, px * (live ? 2.1 : 1.12)));
      const nextH = Math.round(Math.max(44, px * (live ? 2.1 : 1.74)));
      if (nextX !== lastAnchor.x || nextY !== lastAnchor.y || nextW !== lastAnchor.w || nextH !== lastAnchor.h) {
        lastAnchor.x = nextX;
        lastAnchor.y = nextY;
        lastAnchor.w = nextW;
        lastAnchor.h = nextH;
        const anchor = events.anchor.style;
        anchor.left = `${nextX}px`;
        anchor.top = `${nextY}px`;
        anchor.width = `${nextW}px`;
        anchor.height = `${nextH}px`;
      }
    }
    if (shadowDirty) {
      renderer.shadowMap.needsUpdate = true;
      shadowDirty = false;
    }
    stepAmbience(now);
    renderer.render(scene,camera);
    clearTimeout(timer);
    if (!editing && !live && inViewport && !isGloballyHidden() && !reduced.matches) {
      timer=window.setTimeout(draw,waveAmt>0 || now<waveUntil ? 32 : touch ? 110 : 80);
    }
  }
  function draw() { if (!closed && !frame) frame = requestAnimationFrame(render); }
  function reset() { controls.reset(); draw(); }
  controls.saveState();
  controls.addEventListener('change',draw);
  const resize = () => {
    const w = host.clientWidth, h = host.clientHeight;
    if (!w || !h) return;
    viewW = w;
    viewH = h;
    cachedRect = null;
    renderer.setSize(w,h,false);
    camera.zoom = 1;
    draw();
  };
  const observer = new ResizeObserver(resize);
  observer.observe(host);
  resize();

  const loader = new GLTFLoader();
  const models = new Map<string, Promise<THREE.Group>>();
  const groups = new Map<string, THREE.Group>();
  let items: Placement[] = [];
  let editing = false, locked = false, placing = '';
  let ghost: THREE.Group | undefined;
  let room: HomesteadRoomRecord | undefined = events.initialRoom;
  function load(id: string) {
    let model = models.get(id);
    if (!model) {
      model = loader.loadAsync(`/models/homestead/${encodeURIComponent(id)}.glb`).then(({scene:root}) => {
        root.traverse(mesh => {
          if (mesh instanceof THREE.Mesh) {
            mesh.receiveShadow = true;
            mesh.castShadow = !/city_|star|moon|parquet_seam/.test(mesh.name);
          }
        });
        return root;
      });
      models.set(id,model);
      model.catch(()=>models.delete(id));
    }
    return model;
  }
  function targetShellId(next?: HomesteadRoomRecord) {
    if (next && (next.backdropId === 'bg_modern_loft' || next.backdropId === 'bg_cyber_penthouse')) {
      return 'room-modern-loft';
    }
    return 'room-shell';
  }
  function applyShellTint(next: HomesteadRoomRecord) {
    const night = next.lightingId.includes('moon');
    const modern = next.backdropId === 'bg_modern_loft';
    sun.color.set(night ? '#b7ceff' : next.lightingId.includes('sunset') ? '#ffad77' : next.lightingId.includes('neon') ? '#deaaff' : modern ? '#ffffff' : '#ffebcd');
    sun.intensity = night ? 1.25 : modern ? 2.75 : 2.55;
    hemi.color.set(night ? '#dae4ff' : modern ? '#f5f8fc' : '#fff3df');
    const wallHex = ({bg_modern_loft:'#f2f1ed',bg_sakura_tatami:'#f8d8d3',bg_cyber_penthouse:'#b8c4ec',bg_rain_conservatory:'#c3d8c8',bg_warm_cottage:'#f4dfc0'} as Record<string,string>)[next.backdropId] || '#e5dfd1';
    const winHex = ({win_ocean_sunset:'#f6af89',win_rainy_courtyard:'#819ca6',win_aurora_pine:'#498c95'} as Record<string,string>)[next.windowId] || (modern ? '#8eb8e5' : '#344d75');
    shell?.traverse(mesh => {
      if (!(mesh instanceof THREE.Mesh)) return;
      const mats = Array.isArray(mesh.material) ? mesh.material : [mesh.material];
      if (mesh.name.includes('wall')) {
        for (const m of mats) {
          if (m && 'color' in m && m.color instanceof THREE.Color) m.color.set(wallHex);
        }
      }
      if (mesh.name.includes('window_twilight')) {
        for (const m of mats) {
          if (m && 'color' in m && m.color instanceof THREE.Color) m.color.set(winHex);
        }
      }
    });
    applyAmbienceStyle(next.ambienceId);
    markShadowDirty();
    draw();
  }
  function disposeShellClonedMaterials() {
    for (const m of shellClonedMaterials) m.dispose();
    shellClonedMaterials.length = 0;
  }
  function mountShell(shellId: string, initial: boolean) {
    if (activeShellId === shellId && shell) {
      if (room) applyShellTint(room);
      return;
    }
    const nonce = ++shellRequestNonce;
    void load(shellId).then(root => {
      if (closed || nonce !== shellRequestNonce) return;
      if (shell) {
        scene.remove(shell);
        disposeShellClonedMaterials();
      }
      const clone = root.clone();
      // Clone only tintable wall/window materials so cached GLB template materials stay immutable.
      clone.traverse((o) => {
        if (!(o instanceof THREE.Mesh)) return;
        if (!o.name.includes('wall') && !o.name.includes('window_twilight')) return;
        if (Array.isArray(o.material)) {
          o.material = o.material.map((m) => {
            const c = m.clone();
            shellClonedMaterials.push(c);
            return c;
          });
        } else if (o.material) {
          const c = o.material.clone();
          shellClonedMaterials.push(c);
          o.material = c;
        }
      });
      shell = clone;
      activeShellId = shellId;
      scene.add(clone);
      corners.length = 0;
      for (const child of clone.children) {
        if (!/floor|wall|oak_cap|oak_end/.test(child.name)) continue;
        const {min,max} = new THREE.Box3().setFromObject(child);
        for (const x of [min.x,max.x]) for (const y of [min.y,max.y]) for (const z of [min.z,max.z]) corners.push(new THREE.Vector3(x,y,z));
      }
      markShadowDirty();
      if (room) applyShellTint(room);
      if (initial) events.ready();
      else draw();
    }).catch(()=>{
      if (!closed && initial) events.error('房间模型加载失败，请重试。');
    });
  }
  function style(next: HomesteadRoomRecord) {
    room = next;
    const wanted = targetShellId(next);
    if (activeShellId && activeShellId !== wanted) {
      mountShell(wanted, false);
      return;
    }
    applyShellTint(next);
  }
  mountShell(targetShellId(events.initialRoom), true);
  function setPersona(nextPersonaId: string) {
    if (!nextPersonaId || nextPersonaId === activePersonaId) return;
    activePersonaId = nextPersonaId;
    const prevPos = resident.root.position.clone();
    scene.remove(resident.root);
    resident.dispose();
    resident = createResident(nextPersonaId, () => draw());
    resident.root.position.copy(prevPos);
    scene.add(resident.root);
    markShadowDirty();
    findFloor();
    draw();
  }
  function transform(group: THREE.Group, item: Placement) {
    group.position.set(item.x,item.y,item.z);
    group.rotation.y = item.rotation;
    group.scale.setScalar(item.scale);
  }
  function findFloor() {
    const solids = [...groups.values()].map(group=>new THREE.Box3().setFromObject(group))
      .filter(box=>box.max.y>.14 && box.min.y<1.9);
    // Prefer the rug, then nearby free floor. Re-evaluate only after layout changes.
    const sight = new THREE.Ray(new THREE.Vector3(), new THREE.Vector3(8,8,12).normalize());
    const hit = new THREE.Vector3();
    let best = -Infinity;
    for (let x=-2.5;x<=2.5;x+=.5) for(let z=-1.75;z<=2.25;z+=.5) {
      // Reserve a clear line of sight from the default camera, including the shoulders.
      let blocked = 0;
      for(const side of [-.4,0,.4]) {
        sight.origin.set(x+side,.32,z-side*.66);
        if(solids.some(box=>sight.intersectBox(box,hit))) blocked++;
      }
      let gap=1;
      for(const box of solids) gap=Math.min(gap,Math.hypot(Math.max(box.min.x-x,0,x-box.max.x),Math.max(box.min.z-z,0,z-box.max.z)));
      const score=10*Math.min(.64,gap)-(x*x+(z-1.25)**2)*.22-blocked*1.8;
      if(score>best) {best=score;resident.root.position.set(x,.025,z);}
    }
  }
  function sync(next: Placement[]) {
    items = next;
    for (const [id,group] of groups) {
      if (!items.some(p=>p.id===id && p.itemId===group.userData.itemId)) {
        scene.remove(group);
        groups.delete(id);
      }
    }
    for (const p of items) {
      const group = groups.get(p.id);
      if (group) { transform(group,p); continue; }
      void load(p.itemId).then(model=>{
        const current = items.find(item=>item.id===p.id && item.itemId===p.itemId);
        if (closed || !current || groups.has(p.id)) return;
        const clone = model.clone();
        clone.userData = {id:p.id,itemId:p.itemId};
        transform(clone,current);
        groups.set(p.id,clone);
        scene.add(clone);
        markShadowDirty();
        findFloor();
        draw();
      }).catch(()=>{ if (!closed) events.error('家具模型加载失败，请重试。'); });
    }
    markShadowDirty();
    findFloor();
    draw();
  }
  const previewMaterial = new THREE.MeshStandardMaterial({color:'#a1d8a4',transparent:true,opacity:.6});
  function mode(edit: boolean, itemId: string, saving: boolean) {
    if (editing !== edit) {
      markShadowDirty();
      draw();
    }
    editing = edit;
    locked = saving;
    if (placing === itemId) return;
    placing = itemId;
    if (ghost) scene.remove(ghost);
    ghost = undefined;
    draw();
    if (itemId) void load(itemId).then(model=>{
      if (closed || placing!==itemId || ghost) return;
      ghost = model.clone();
      ghost.traverse(o=>{if (o instanceof THREE.Mesh) {o.material=previewMaterial;o.castShadow=false;}});
      scene.add(ghost);
      draw();
    }).catch(()=>{if (!closed && placing===itemId) events.error('此物品暂时没有可用的三维模型。');});
  }
  const ray = new THREE.Raycaster();
  const floor = new THREE.Plane(new THREE.Vector3(0,1,0),0);
  function point(e: PointerEvent, refreshRect = false) {
    if (refreshRect || !cachedRect) cachedRect = canvas.getBoundingClientRect();
    const rect = cachedRect;
    if (!rect.width || !rect.height) return null;
    scratchNdc.set(2*(e.clientX-rect.left)/rect.width-1,1-2*(e.clientY-rect.top)/rect.height);
    ray.setFromCamera(scratchNdc,camera);
    return ray.ray.intersectPlane(floor,scratchHit);
  }
  function move(group: THREE.Group, pt: THREE.Vector3) {
    group.position.x = THREE.MathUtils.clamp(pt.x,-3,3);
    group.position.z = THREE.MathUtils.clamp(pt.z,-2.6,2.6);
    scratchFloorBox.setFromObject(group);
    group.position.x += Math.max(0,-3.32-scratchFloorBox.min.x)-Math.max(0,scratchFloorBox.max.x-3.55);
    group.position.z += Math.max(0,-2.74-scratchFloorBox.min.z)-Math.max(0,scratchFloorBox.max.z-3.05);
    markShadowDirty();
    draw();
  }
  function rotate(item: Placement) {
    const group = groups.get(item.id);
    if (!group || locked) return;
    group.rotation.y = item.rotation + Math.PI / 4;
    move(group, group.position.clone());
    const {x, z} = group.position;
    events.change(items.map(p => p.id === item.id ? {...p, x, z, rotation:group.rotation.y} : p));
  }
  let drag: {pointer:number; group:THREE.Group; offset:THREE.Vector3} | undefined;
  function down(e: PointerEvent) {
    if (!editing || locked || e.button!==0 || !e.isPrimary) return;
    const pt = point(e, true);
    if (!pt) return;
    if (placing) {
      if (!ghost || Math.abs(pt.x)>3.6 || Math.abs(pt.z)>3.1) return;
      e.stopImmediatePropagation();
      move(ghost,pt);
      const {x,z} = ghost.position;
      const id = THREE.MathUtils.generateUUID();
      events.select(id);
      events.change([...items,{id,itemId:placing,x,y:0,z,rotation:0,scale:1}]);
      return;
    }
    let obj: THREE.Object3D | null = ray.intersectObjects([...groups.values()],true)[0]?.object;
    while (obj && !obj.userData.id) obj = obj.parent;
    if (!(obj instanceof THREE.Group)) {events.select(null);return;}
    e.stopImmediatePropagation();
    canvas.setPointerCapture(e.pointerId);
    drag = {pointer:e.pointerId, group:obj, offset:obj.position.clone().sub(pt)};
    events.select(obj.userData.id);
    controls.enabled = false;
  }
  function moving(e: PointerEvent) {
    if (drag?.pointer!==e.pointerId && !ghost) return;
    const pt = point(e);
    if (!pt) return;
    if (drag) move(drag.group,pt.add(drag.offset));
    else if (ghost) move(ghost,pt);
  }
  function up(e: PointerEvent) {
    if (!drag || drag.pointer!==e.pointerId) return;
    const {group} = drag;
    drag = undefined;
    controls.enabled = true;
    if (canvas.hasPointerCapture(e.pointerId)) canvas.releasePointerCapture(e.pointerId);
    const original = items.find(p=>p.id===group.userData.id);
    if (!original) return;
    if (e.type!=='pointerup') {transform(group,original);draw();return;}
    const {x,z} = group.position;
    if (x!==original.x || z!==original.z) events.change(items.map(p=>p===original?{...p,x,z}:p));
  }
  canvas.addEventListener('pointerdown',down,true);
  canvas.addEventListener('pointermove',moving);
  canvas.addEventListener('pointerup',up);
  canvas.addEventListener('pointercancel',up);
  canvas.addEventListener('lostpointercapture',up);
  function dispose() {
    closed = true;
    clearTimeout(timer);
    unsubGlobalVis();
    reduced.removeEventListener('change',pauseChanged);
    io?.disconnect();
    resident.dispose();
    cancelAnimationFrame(frame);
    observer.disconnect();
    controls.dispose();
    canvas.removeEventListener('pointerdown',down,true);
    canvas.removeEventListener('pointermove',moving);
    canvas.removeEventListener('pointerup',up);
    canvas.removeEventListener('pointercancel',up);
    canvas.removeEventListener('lostpointercapture',up);
    disposeShellClonedMaterials();
    const disposedTextures = new Set<THREE.Texture>();
    const modelTasks = [...models.values()];
    models.clear();
    for (const task of modelTasks) void task.then(root=>root.traverse(o=>{
      if (o instanceof THREE.Mesh) {
        o.geometry.dispose();
        for (const m of [o.material].flat()) {
          if (m) disposeMaterialWithTextures(m, disposedTextures);
        }
      }
    }),()=>{});
    previewMaterial.dispose();
    ambGeo.dispose();
    ambMat.dispose();
    sun.shadow.dispose();
    scene.environment = null;
    envTarget.dispose();
    pmrem.dispose();
    scene.clear();
    renderer.dispose();
    canvas.remove();
  }
  return {wave,useLive,setPersona,sync,style,mode,rotate,reset,dispose};
}
