import { createResident } from './roomResident';
import * as THREE from 'three';
import { GLTFLoader } from 'three/addons/loaders/GLTFLoader.js';
import { OrbitControls } from 'three/addons/controls/OrbitControls.js';
import type { HomesteadPlacement as Placement, HomesteadRoomRecord } from './HomesteadView';

type Events = {
  persona: string;
  anchor: HTMLElement;
  ready: () => void;
  error: (message: string) => void;
  select: (id: string | null) => void;
  change: (items: Placement[]) => void;
};

export function createRoom(host: HTMLElement, events: Events) {
  const touch = matchMedia('(pointer: coarse)').matches || host.clientWidth < 700;
  const scene = new THREE.Scene();
  const camera = new THREE.OrthographicCamera(-5, 5, 5, -5, .1, 60);
  const renderer = new THREE.WebGLRenderer({alpha:true, antialias:true, powerPreference:touch?'low-power':'default'});
  renderer.setPixelRatio(Math.min(devicePixelRatio, touch ? 1.5 : 2));
  renderer.shadowMap.enabled = true;
  renderer.shadowMap.type = THREE.PCFShadowMap;
  renderer.toneMapping = THREE.ACESFilmicToneMapping;
  renderer.toneMappingExposure = 1.18;
  const canvas = renderer.domElement;
  canvas.className = 'homestead-game-canvas';
  canvas.setAttribute('aria-label','三维家园，拖动旋转，双指或滚轮缩放');
  host.appendChild(canvas);
  const hemi = new THREE.HemisphereLight('#fff3df','#97816c',1.92);
  const sun = new THREE.DirectionalLight('#ffebcd',2.55);
  sun.position.set(4,9,5);
  sun.castShadow = true;
  sun.shadow.mapSize.setScalar(touch ? 768 : 1536);
  sun.shadow.normalBias = .025;
  sun.shadow.bias = -.00035;
  Object.assign(sun.shadow.camera,{left:-6,right:6,top:6,bottom:-6,near:.1,far:26});
  sun.shadow.camera.updateProjectionMatrix();
  scene.add(hemi,sun,new THREE.DirectionalLight('#d9ecff',.45));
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
  const resident = createResident(events.persona);
  scene.add(resident.root);
  const reduced = matchMedia('(prefers-reduced-motion: reduce)');
  let timer = 0, waveUntil = 0, live = false;
  function wave() {
    waveUntil = performance.now()+940;
    draw();
  }
  function useLive(enabled:boolean) { live=enabled; draw(); }
  function pauseChanged() {clearTimeout(timer); draw();}
  document.addEventListener('visibilitychange',pauseChanged);
  reduced.addEventListener('change',pauseChanged);
  let shell: THREE.Object3D | undefined;
  let activeShellId = '';
  let shellRequestNonce = 0;
  const corners: THREE.Vector3[] = [];
  // Fit the visible floor and walls, not the empty upper front corner of a box.
  // OrbitControls owns zoom. Resizing never compounds a camera translation.
  function render() {
    frame = 0;
    const width = host.clientWidth, height = host.clientHeight;
    if (!width || !height || !corners.length) return;
    camera.updateMatrixWorld();
    const bounds = new THREE.Box3();
    for (const p of corners) bounds.expandByPoint(p.clone().applyMatrix4(camera.matrixWorldInverse));
    const center = bounds.getCenter(new THREE.Vector3());
    const size = bounds.getSize(new THREE.Vector3());
    const scale = Math.max(size.x / width, size.y / height) * 1.075;
    camera.left = center.x - width * scale / 2;
    camera.right = center.x + width * scale / 2;
    camera.bottom = center.y - height * scale / 2;
    camera.top = center.y + height * scale / 2;
    camera.updateProjectionMatrix();
    const now = performance.now();
    const wave = reduced.matches ? 0 : Math.sin(Math.PI*Math.max(0,waveUntil-now)/940);
    resident.root.visible = !editing && !live;
    if (!editing) {
      resident.pose(controls.getAzimuthalAngle(),Math.PI/2-controls.getPolarAngle(),reduced.matches?0:now/1000,wave,!reduced.matches && now%4200<160);
      const point=resident.root.position.clone().project(camera);
      const px = height*camera.zoom/(camera.top-camera.bottom);
      const anchor = events.anchor.style;
      anchor.left = `${(1+point.x)*width/2}px`;
      anchor.top = `${(1-point.y)*height/2}px`;
      anchor.width = `${Math.max(44,px*(live?2.1:1.12))}px`;
      anchor.height = `${Math.max(44,px*(live?2.1:1.74))}px`;
    }
    renderer.render(scene,camera);
    clearTimeout(timer);
    if (!editing && !live && !document.hidden && !reduced.matches) {
      timer=window.setTimeout(draw,wave>0 || now<waveUntil ? 32 : touch ? 110 : 80);
    }
  }
  function draw() { if (!closed && !frame) frame = requestAnimationFrame(render); }
  function reset() { controls.reset(); draw(); }
  controls.saveState();
  controls.addEventListener('change',draw);
  const resize = () => {
    if (!host.clientWidth || !host.clientHeight) return;
    renderer.setSize(host.clientWidth,host.clientHeight,false);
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
  let room: HomesteadRoomRecord;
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
    shell?.traverse(mesh => {
      if (!(mesh instanceof THREE.Mesh)) return;
      if (mesh.name.includes('wall')) mesh.material.color.set(({bg_modern_loft:'#f2f1ed',bg_sakura_tatami:'#f8d8d3',bg_cyber_penthouse:'#b8c4ec',bg_rain_conservatory:'#c3d8c8',bg_warm_cottage:'#f4dfc0'} as Record<string,string>)[next.backdropId] || '#e5dfd1');
      if (mesh.name.includes('window_twilight')) mesh.material.color.set(({win_ocean_sunset:'#f6af89',win_rainy_courtyard:'#819ca6',win_aurora_pine:'#498c95'} as Record<string,string>)[next.windowId] || (modern ? '#8eb8e5' : '#344d75'));
    });
    draw();
  }
  function mountShell(shellId: string, initial: boolean) {
    if (activeShellId === shellId && shell) {
      if (room) applyShellTint(room);
      return;
    }
    const nonce = ++shellRequestNonce;
    void load(shellId).then(root => {
      if (closed || nonce !== shellRequestNonce) return;
      if (shell) scene.remove(shell);
      const clone = root.clone();
      shell = clone;
      activeShellId = shellId;
      scene.add(clone);
      corners.length = 0;
      for (const child of clone.children) {
        if (!/floor|wall|oak_cap|oak_end/.test(child.name)) continue;
        const {min,max} = new THREE.Box3().setFromObject(child);
        for (const x of [min.x,max.x]) for (const y of [min.y,max.y]) for (const z of [min.z,max.z]) corners.push(new THREE.Vector3(x,y,z));
      }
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
  mountShell('room-shell', true);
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
        findFloor();
        draw();
      }).catch(()=>{ if (!closed) events.error('家具模型加载失败，请重试。'); });
    }
    findFloor();
    draw();
  }
  const previewMaterial = new THREE.MeshStandardMaterial({color:'#a1d8a4',transparent:true,opacity:.6});
  function mode(edit: boolean, itemId: string, saving: boolean) {
    if (editing !== edit) draw();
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
  function point(e: PointerEvent) {
    const rect = canvas.getBoundingClientRect();
    ray.setFromCamera(new THREE.Vector2(2*(e.clientX-rect.left)/rect.width-1,1-2*(e.clientY-rect.top)/rect.height),camera);
    return ray.ray.intersectPlane(floor,new THREE.Vector3());
  }
  function move(group: THREE.Group, pt: THREE.Vector3) {
    group.position.x = THREE.MathUtils.clamp(pt.x,-3,3);
    group.position.z = THREE.MathUtils.clamp(pt.z,-2.6,2.6);
    const {min,max} = new THREE.Box3().setFromObject(group);
    group.position.x += Math.max(0,-3.32-min.x)-Math.max(0,max.x-3.55);
    group.position.z += Math.max(0,-2.74-min.z)-Math.max(0,max.z-3.05);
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
    const pt = point(e);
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
    document.removeEventListener('visibilitychange',pauseChanged);
    reduced.removeEventListener('change',pauseChanged);
    resident.dispose();
    cancelAnimationFrame(frame);
    observer.disconnect();
    controls.dispose();
    canvas.removeEventListener('pointerdown',down,true);
    canvas.removeEventListener('pointermove',moving);
    canvas.removeEventListener('pointerup',up);
    canvas.removeEventListener('pointercancel',up);
    canvas.removeEventListener('lostpointercapture',up);
    for (const task of models.values()) void task.then(root=>root.traverse(o=>{
      if (o instanceof THREE.Mesh) {
        o.geometry.dispose();
        for (const m of [o.material].flat()) m.dispose();
      }
    }),()=>{});
    previewMaterial.dispose();
    sun.shadow.dispose();
    renderer.dispose();
    canvas.remove();
  }
  return {wave,useLive,sync,style,mode,rotate,reset,dispose};
}
