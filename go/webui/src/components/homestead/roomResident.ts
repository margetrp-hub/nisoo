import * as THREE from 'three';

// Collectible figures share a rig. Keep a stable appearance for all 20 public + 2 private roles.
const looks: Record<string, [number, number, number]> = {
  // 招牌看板 (1)
  aqi: [0x28283c, 0x72998d, 0xffd287],
  // 模型天团 (9)
  doubao: [0x58392e, 0xdd836c, 0xffda92],
  glm: [0x2b3e7c, 0xeef4fa, 0x22d3ee],
  qwen: [0x202b44, 0x3d5886, 0xd9c68a],
  grok: [0xc8c9d4, 0x23242b, 0xf59e0b],
  cmei: [0xae4323, 0x593330, 0xffdb94],
  gmei: [0xd4c6cc, 0x675678, 0x94d7d8],
  hajimi: [0x6451a7, 0x9375d9, 0xffabcc],
  kmei: [0x211e30, 0x6487be, 0xffbd71],
  dafeiyu: [0x284c83, 0x417db5, 0x96e2ff],
  // 经典原创 (10)
  'su-wan': [0x4a1d24, 0x273957, 0xf5b963],
  'xia-xingye': [0x5a382b, 0x1f2430, 0xfb7185],
  'lin-zhixia': [0x6e4730, 0xe6c29f, 0xf59e0b],
  'shen-qinghan': [0x1a2030, 0xe8f1f5, 0x38bdf8],
  'chen-jianan': [0x1c181a, 0xb8915c, 0xcbd5e1],
  'bai-luowei': [0x2a1b1f, 0xe7d2b4, 0xd946ef],
  taotaonai: [0xf497b6, 0xf8c6d8, 0xf43f5e],
  'zero-cyber': [0x9aa4b2, 0xe5edf5, 0x22d3ee],
  'gu-yan': [0x1a1d24, 0xebe6dc, 0xd4af37],
  'lu-yao': [0x6e655f, 0x23252d, 0x818cf8],
  // 私有专属 (2)
  xiaoman: [0x412d33, 0xbb6781, 0xfee6ad],
  'luna-lab': [0x312e4a, 0x262338, 0xf43f5e],
};

export function createResident(id: string) {
  const key = (id || 'aqi').trim().toLowerCase();
  const palette = Object.values(looks);
  const fallback = palette[Array.from(key).reduce((n, c) => (31 * n + c.charCodeAt(0)) >>> 0, 0) % palette.length];
  const [hair, coat, pin] = Object.hasOwn(looks, key) ? looks[key] : fallback;
  const skin = 0xffc299, cream = 0xfff4dc, ink = 0x251925;
  const root = new THREE.Group(), head = new THREE.Group();
  const sphere = new THREE.SphereGeometry(1, 22, 16);
  const rim = new THREE.TorusGeometry(.135, .014, 8, 30);
  const horn = new THREE.ConeGeometry(.072, .29, 12);
  const band = new THREE.TorusGeometry(.59, .034, 8, 28, Math.PI);
  const geometries: THREE.BufferGeometry[] = [sphere, rim, horn, band];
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
  head.position.y = 1.23;
  part(head, hair, 0, .02, -.12, .59, .60, .52);
  part(head, skin, 0, -.06, .09, .52, .49, .46);
  part(head, hair, 0, .27, .02, .58, .38, .53);
  part(root, coat, 0, .53, 0, .31, .37, .24);
  part(root, cream, 0, .72, 0, .31, .105, .25);
  part(root, pin, 0, .63, .235, .056, .061, .04);
  if (key === 'doubao') {
    // SEED豆包：针织红围巾
    part(root, 0xdc2626, 0, .735, .02, .34, .115, .29);
    part(root, 0xb91c1c, .13, .57, .22, .085, .19, .055).rotation.z = -.18;
  }
  const hasGlasses = key === 'glm' || key === 'gu-yan';
  const glassesColor = 0xd4af37;
  const eyes: THREE.Group[] = [];
  const arms: THREE.Group[] = [];
  for (const side of [-1, 1]) {
    part(root, cream, .134 * side, .225, 0, .103, .2, .106);
    part(root, ink, .146 * side, .093, .04, .132, .093, .176);
    const arm = new THREE.Group();
    arm.position.set(side * .245, .64, 0);
    part(arm, coat, 0, -.123, 0, .109, .205, .115);
    part(arm, skin, 0, -.284, .013, .088, .09, .088);
    root.add(arm);
    arms.push(arm);
    part(head, hair, .47 * side, -.24, -.05, .17, .45, .31).rotation.z = .16 * side;
    part(head, hair, .425 * side, .027, .295, .102, .314, .133).rotation.z = side * .28;
    part(head, hair, .17 * side, .279, .42, .255, .135, .107).rotation.z = -.51 * side;
    const eye = new THREE.Group();
    eye.position.set(side * .195, -.062, .513);
    eye.rotation.y = side * .36;
    const eyeColor =
      key === 'hajimi'
        ? (side < 0 ? 0x2563eb : 0xe11d48)
        : key === 'zero-cyber' && side > 0
          ? 0xd97706
          : key === 'luna-lab' && side > 0
            ? 0xe11d48
            : ink;
    part(eye, eyeColor, 0, 0, 0, .066, .093, .028, sphere, false);
    part(eye, 0xffffff, -.019, .036, .023, .019, .021, .012, sphere, false);
    eyes.push(eye);
    head.add(eye);
    if (hasGlasses) {
      part(head, glassesColor, side * .187, -.056, .56, 1, 1, 1, rim, false).rotation.y = side * .28;
    }
    part(head, 0xf28b80, side * .29, -.169, .447, .073, .032, .019, sphere, false).rotation.y = side * .55;
    if (key === 'hajimi') {
      // 哈吉米：专属毛绒猫耳
      part(head, hair, .388 * side, .463, -.012, .154, .241, .131).rotation.z = -side * .36;
      part(head, pin, .386 * side, .478, .08, .074, .132, .046, sphere, false).rotation.z = -side * .36;
    }
    if (key === 'gmei') {
      // G妹：白玉龙角
      const dragonHorn = part(head, 0xa7e3d2, .31 * side, .57, .04, 1, 1, 1, horn);
      dragonHorn.rotation.z = -side * .34;
      dragonHorn.rotation.x = -.16;
      part(head, 0x0f766e, .265 * side, .455, .06, .075, .038, .075, sphere, false);
    }
    if (key === 'xia-xingye') {
      // 夏星野：白粉电竞耳机耳罩
      part(head, 0xf8fafc, .585 * side, -.01, .06, .11, .195, .175);
      part(head, 0xfb7185, .645 * side, -.01, .06, .042, .125, .125, sphere, false);
    }
    if (key === 'taotaonai') {
      // 桃桃奈：樱粉蓬松双马尾发球 + 草莓绑带
      part(head, 0xf43f5e, .55 * side, .19, -.05, .085, .085, .085);
      part(head, hair, .71 * side, -.04, -.09, .24, .36, .23).rotation.z = side * .22;
    }
  }
  if (hasGlasses) {
    // G小谱 & 顾言：细金丝眼镜鼻梁
    part(head, glassesColor, 0, -.037, .595, .063, .014, .014, sphere, false);
  }
  if (key === 'xia-xingye') {
    // 夏星野：白色头戴耳机弓梁
    part(head, 0xf8fafc, 0, .06, .05, 1, 1, 1, band, false);
  }
  if (key === 'dafeiyu') {
    // 大肥鱼：俏皮呆毛 + 白色蕾丝发箍 + 喷水小蓝鲸头饰
    part(head, 0xf8fbff, 0, .08, .12, .96, .96, .96, band, false);
    part(head, hair, .04, .69, .05, .055, .165, .055).rotation.z = -.32;
    part(head, 0x38bdf8, -.16, .63, .17, .125, .082, .088);
    part(head, 0x1d4ed8, -.28, .64, .16, .055, .072, .045).rotation.z = .42;
  }
  if (key === 'shen-qinghan') {
    // 沈清寒：顶髻 + 白玉莲冠 + 玉簪
    part(head, hair, 0, .61, -.04, .21, .18, .20);
    part(head, 0xe8f6f8, 0, .71, .02, .145, .125, .12);
    part(head, 0x7dd3fc, 0, .64, -.03, .42, .028, .028, sphere, false);
  }
  if (key === 'su-wan') {
    // 苏晚：梅花木簪
    const pinBar = part(head, 0x92400e, .34, .34, -.06, .34, .028, .028, sphere, false);
    pinBar.rotation.z = .54;
    part(head, 0xfda4af, .54, .47, -.04, .065, .065, .045, sphere, false);
  }
  if (key === 'grok') {
    // X妹：绯红挑染
    part(head, 0xe11d48, -.37, .05, .36, .072, .24, .085, sphere, false).rotation.z = -.26;
  }
  if (key === 'zero-cyber') {
    // 零：额前赛博护目镜 + 冰蓝挑染
    part(head, 0x38bdf8, .36, .06, .36, .068, .23, .08, sphere, false).rotation.z = .24;
    part(head, 0x0f172a, -.17, .24, .51, .14, .08, .05, sphere, false);
    part(head, 0x0f172a, .17, .24, .51, .14, .08, .05, sphere, false);
    part(head, 0x22d3ee, 0, .24, .53, .36, .022, .022, sphere, false);
  }
  part(head, 0x913f43, 0, -.191, .534, .044, .018, .009, sphere, false);
  for (const a of [-.32, .32]) part(head, pin, .434, .233 + a * .11, .401, .103, .034, .029, sphere, false).rotation.z = a + .51;
  function pose(yaw: number, tilt: number, t: number, jump: number, blink: boolean) {
    root.rotation.y = yaw;
    head.rotation.x = -Math.min(.74, tilt * .72);
    head.rotation.z = .045 * Math.sin(t) + jump * .16;
    head.position.y = 1.23 + .017 * Math.sin(t * 2);
    root.position.y = .025 + jump * .17;
    arms[0].rotation.z = -.28 + .05 * Math.sin(t * 2);
    arms[1].rotation.z = .28 + jump * 2.15;
    for (const eye of eyes) eye.scale.y = blink ? .12 : 1;
  }
  return {
    root,
    pose,
    dispose() {
      geometries.forEach((g) => g.dispose());
      materials.forEach((m) => m.dispose());
    },
  };
}
