import * as THREE from 'three';

// Collectible figures share a rig. Keep a stable appearance for personal roles too.
const looks: Record<string, [number, number, number]> = {
  aqi: [0x28283c, 0x72998d, 0xffd287], kmei: [0x211e30, 0x6487be, 0xffbd71],
  cmei: [0xae4323, 0x593330, 0xffdb94], gmei: [0xd4c6cc, 0x675678, 0x94d7d8],
  dafeiyu: [0x284c83, 0x417db5, 0x96e2ff], hajimi: [0x6451a7, 0x9375d9, 0xffabcc],
  doubao: [0x58392e, 0xdd836c, 0xffda92], xiaoman: [0x412d33, 0xbb6781, 0xfee6ad],
};

export function createResident(id: string) {
  const palette = Object.values(looks);
  const fallback = palette[Array.from(id).reduce((n,c)=>(31*n+c.charCodeAt(0))>>>0,0)%palette.length];
  const [hair, coat, pin] = Object.hasOwn(looks,id) ? looks[id] : fallback;
  const skin = 0xffc299, cream = 0xfff4dc, ink = 0x251925;
  const root = new THREE.Group(), head = new THREE.Group();
  const sphere = new THREE.SphereGeometry(1, 22, 16);
  const rim = new THREE.TorusGeometry(.135,.014,8,30);
  const materials = new Map<number, THREE.MeshStandardMaterial>();
  function part(
    parent: THREE.Group,
    color: number,
    x: number,
    y: number,
    z: number,
    w: number,
    h: number,
    d: number,
    geometry: THREE.BufferGeometry = sphere,
    castShadow = true,
  ) {
    if (!materials.has(color)) materials.set(color, new THREE.MeshStandardMaterial({ color, roughness: 0.76 }));
    const mesh = new THREE.Mesh(geometry, materials.get(color));
    mesh.scale.set(w, h, d);
    mesh.position.set(x, y, z);
    mesh.castShadow = castShadow;
    parent.add(mesh);
    return mesh;
  }
  root.add(head);
  head.position.y=1.23;
  part(head,hair,0,.02,-.12,.59,.60,.52);
  part(head,skin,0,-.06,.09,.52,.49,.46);
  part(head,hair,0,.27,.02,.58,.38,.53);
  part(root,coat,0,.53,0,.31,.37,.24);
  part(root,cream,0,.72,0,.31,.105,.25);
  part(root,pin,0,.63,.235,.056,.061,.04);
  const eyes: THREE.Group[]=[];
  const arms: THREE.Group[]=[];
  for(const side of [-1,1]) {
    part(root,cream,.134*side,.225,0,.103,.2,.106);
    part(root,ink,.146*side,.093,.04,.132,.093,.176);
    const arm=new THREE.Group();
    arm.position.set(side*.245,.64,0);
    part(arm,coat,0,-.123,0,.109,.205,.115);
    part(arm,skin,0,-.284,.013,.088,.09,.088);
    root.add(arm);
    arms.push(arm);
    part(head,hair,.47*side,-.24,-.05,.17,.45,.31).rotation.z=.16*side;
    part(head,hair,.425*side,.027,.295,.102,.314,.133).rotation.z=side*.28;
    part(head,hair,.17*side,.279,.42,.255,.135,.107).rotation.z=-.51*side;
    const eye = new THREE.Group();
    eye.position.set(side*.195,-.062,.513);
    eye.rotation.y=side*.36;
    part(eye,ink,0,0,0,.066,.093,.028,sphere,false);
    part(eye,0xffffff,-.019,.036,.023,.019,.021,.012,sphere,false);
    eyes.push(eye);
    head.add(eye);
    if(id==='kmei') part(head,ink,side*.187,-.056,.56,1,1,1,rim,false).rotation.y=side*.28;
    part(head,0xf28b80,side*.29,-.169,.447,.073,.032,.019,sphere,false).rotation.y=side*.55;
    if(id==='hajimi' || id==='dafeiyu') {
      part(head,hair,.388*side,.463,-.012,.154,.241,.131).rotation.z=-side*.36;
      part(head,pin,.386*side,.478,.08,.074,.132,.046,sphere,false).rotation.z=-side*.36;
    }
  }
  if(id==='kmei') part(head,ink,0,-.037,.595,.063,.014,.014,sphere,false);
  part(head,0x913f43,0,-.191,.534,.044,.018,.009,sphere,false);
  for(const a of [-.32,.32])part(head,pin,.434,.233+a*.11,.401,.103,.034,.029,sphere,false).rotation.z=a+.51;
  function pose(yaw:number, tilt:number, t:number, jump:number, blink:boolean) {
    root.rotation.y=yaw;
    head.rotation.x=-Math.min(.74,tilt*.72);
    head.rotation.z=.045*Math.sin(t)+jump*.16;
    head.position.y=1.23+.017*Math.sin(t*2);
    root.position.y=.025+jump*.17;
    arms[0].rotation.z=-.28+.05*Math.sin(t*2);
    arms[1].rotation.z=.28+jump*2.15;
    for(const eye of eyes) eye.scale.y=blink ? .12 : 1;
  }
  return {root,pose,dispose(){sphere.dispose();rim.dispose();materials.forEach(m=>m.dispose());}};
}
