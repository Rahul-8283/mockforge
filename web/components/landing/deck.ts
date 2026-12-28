import * as T from "three";
import { RoundedBoxGeometry } from "three/addons/geometries/RoundedBoxGeometry.js";
import { RoomEnvironment } from "three/addons/environments/RoomEnvironment.js";

const tau = Math.PI * 2;
const { smoothstep, lerp } = T.MathUtils;

function finish(color: number, metalness = 0, roughness = .45) {
  return new T.MeshStandardMaterial({ color, metalness, roughness });
}

function part(parent: T.Object3D, shape: T.BufferGeometry, material: T.Material, x: number, y: number, z: number) {
  const mesh = new T.Mesh(shape, material);
  mesh.position.set(x, y, z);
  parent.add(mesh);
  return mesh;
}

function box(parent: T.Object3D, material: T.Material, x: number, y: number, z: number,
  width: number, height: number, depth: number, radius = .04) {
  return part(parent, new RoundedBoxGeometry(width, height, depth, 2, radius), material, x, y, z);
}

function disk(parent: T.Object3D, material: T.Material, x: number, y: number, z: number, radius: number, depth: number) {
  const mesh = part(parent, new T.CylinderGeometry(radius, radius, depth, 96), material, x, y, z);
  mesh.rotation.x = Math.PI / 2;
  return mesh;
}

function ring(parent: T.Object3D, material: T.Material, z: number, radius: number, wire: number) {
  part(parent, new T.TorusGeometry(radius, wire, 8, 100), material, 0, 0, z);
}

// Printed markings and the instrument display sit on the actual moving surfaces.
function panel(parent: T.Object3D, x: number, y: number, z: number, width: number, height: number,
  draw: (ctx: CanvasRenderingContext2D) => void) {
  const source = document.createElement("canvas");
  source.width = Math.round(width * 220);
  source.height = Math.round(height * 220);
  const ctx = source.getContext("2d")!;
  ctx.scale(2.2, 2.2);
  draw(ctx);
  const texture = new T.CanvasTexture(source);
  texture.colorSpace = T.SRGBColorSpace;
  texture.anisotropy = 4;
  const ink = new T.MeshBasicMaterial({ map: texture, transparent: true, depthWrite: false });
  part(parent, new T.PlaneGeometry(width, height), ink, x, y, z);
  return { ctx, texture };
}

function makeReel(orange: T.Material, chrome: T.Material, rubber: T.Material) {
  const spool = new T.Group();
  const tape = finish(0x271912, .25, .52);
  const rim = finish(0xffb353, .75, .21);
  disk(spool, orange, 0, 0, .08, 1.73, .1);
  disk(spool, tape, 0, 0, .26, 1.64, .25);
  for (let i = 0; i < 20; i++) ring(spool, tape, .385, .64 + i * .05, .008);

  const flange = new T.Shape();
  flange.absarc(0, 0, 1.69, 0, tau, false);
  // Radiused windows leave three wide spokes to carry the locking hub.
  for (let i = 0; i < 3; i++) {
    const a = i * tau / 3;
    const hole = new T.Path();
    const point = (x: number, y: number) =>
      new T.Vector2(x, y).rotateAround(new T.Vector2(), a);
    const start = point(.76, -.32);
    hole.moveTo(start.x, start.y);
    function curve(cx: number, cy: number, x: number, y: number) {
      const c = point(cx, cy), p = point(x, y);
      hole.quadraticCurveTo(c.x, c.y, p.x, p.y);
    }
    curve(.67, 0, .76, .32);
    curve(1.07, 1.29, 1.37, .58);
    curve(1.61, 0, 1.37, -.58);
    curve(1.07, -1.29, .76, -.32);
    flange.holes.push(hole);
  }
  part(spool, new T.ExtrudeGeometry(flange, {
    depth: .065, bevelThickness: .035, bevelSize: .035, bevelSegments: 3, curveSegments: 36,
  }), orange, 0, 0, .46);
  ring(spool, rim, .543, 1.705, .015);
  ring(spool, rim, .558, 1.608, .007);
  ring(spool, rim, .558, .635, .011);
  disk(spool, rubber, 0, 0, .59, .56, .12);
  ring(spool, chrome, .65, .495, .019);
  disk(spool, chrome, 0, 0, .69, .345, .11);
  disk(spool, rubber, 0, 0, .748, .28, .015);
  box(spool, chrome, 0, 0, .805, .47, .126, .11, .04);
  for (let i = 0; i < 3; i++) {
    const a = (i + .5) * tau / 3;
    const x = Math.cos(a), y = Math.sin(a);
    disk(spool, rubber, x * .86, y * .86, .56, .079, .014);
    disk(spool, chrome, x * .86, y * .86, .57, .054, .019);
    box(spool, rubber, x * .86, y * .86, .581, .077, .014, .006).rotation.z = a;
  }
  panel(spool, 0, 0, .563, 3.44, 3.44, ctx => {
    ctx.translate(172, 172);
    for (let i = 0; i < 120; i++) {
      ctx.fillStyle = i % 10 ? "#592308a6" : "#fff0c9";
      ctx.fillRect(-.6, -158, 1.2, i % 10 ? 3 : 7);
      ctx.rotate(tau / 120);
    }
    ctx.fillStyle = "#361b10";
    ctx.font = "bold 12px monospace";
    ctx.textAlign = "center";
    ctx.rotate(Math.PI / 6);
    ctx.fillText("MOCKFORGE", 0, -122);
    ctx.rotate(tau / 3);
    ctx.fillRect(-4, -147, 8, 42);
  });
  return spool;
}

function makeDeck() {
  const deck = new T.Group();
  const black = finish(0x111110, .19);
  const rubber = finish(0x080809);
  const shell = finish(0x373735, .47, .34);
  const ivory = finish(0xc5bfb3, .32, .34);
  const chrome = finish(0xd8d6cc, .9, .23);
  const orange = finish(0xff5204, .43, .26);
  box(deck, black, 0, 0, -.54, 8.64, 5.82, .99, .29);
  box(deck, chrome, 0, 0, -.16, 8.72, 5.9, .4, .19);
  box(deck, shell, 0, 0, .008, 8.62, 5.79, .14, .065);
  box(deck, ivory, 0, -2.14, .09, 8.52, 1.39, .11, .05);

  // Soft contact shadows underneath both spindles and guide rollers.
  const reels = [];
  for (const side of [-1, 1]) {
    const x = side * 2.11;
    panel(deck, x, .7, .081, 4.15, 4.15, ctx => {
      const shadow = ctx.createRadialGradient(208, 208, 140, 208, 208, 207);
      shadow.addColorStop(0, "#000e");
      shadow.addColorStop(1, "#0000");
      ctx.fillStyle = shadow;
      ctx.fillRect(0, 0, 415, 415);
    });
    disk(deck, black, x, .875, .12, .65, .075);
    disk(deck, chrome, x, .875, .27, .26, .32);
    const reel = makeReel(orange, chrome, rubber);
    reel.position.set(x, .875, .112);
    deck.add(reel);
    reels.push(reel);
    for (const y of [2.61, -1.13]) {
      disk(deck, black, side * 4, y, .092, .105, .036);
      disk(deck, chrome, side * 4, y, .12, .077, .04);
      box(deck, rubber, side * 4, y, .142, .106, .018, .008).rotation.z = side * .63;
    }
    for (let i = 0; i < 7; i++) {
      box(deck, rubber, side * (2.9 + i * .13), -1.085, .09, .059, .31, .033);
    }
    const guide = side * 1.19;
    disk(deck, rubber, guide, -.86, .34, .265, .46);
    disk(deck, chrome, guide, -.86, .58, .201, .075);
    disk(deck, black, guide, -.86, .63, .103, .04);
    disk(deck, chrome, guide, -.86, .67, .067, .06);
    const band = box(deck, finish(0x482314), side * 1.94, -.935, .36, 1.49, .046, .22);
    band.rotation.z = side * .239;
  }
  box(deck, finish(0x462215), 0, -1.114, .36, 2.57, .04, .21);
  box(deck, black, 0, -.53, .32, 1.69, 1.08, .5, .115);
  box(deck, chrome, 0, -.525, .565, 1.47, .81, .106, .048);
  box(deck, black, 0, -.52, .625, 1.36, .7, .045);
  panel(deck, 0, -.52, .65, 1.28, .6, ctx => {
    ctx.fillStyle = "#ff6220";
    ctx.transform(1, 0, -.36, 1, 11, 0);
    for (let i = 0; i < 3; i++) ctx.fillRect(36 + i * 20, 11, 12, 38);
  });
  panel(deck, 0, 2.3, .085, 2.5, .65, ctx => {
    ctx.textAlign = "center";
    ctx.fillStyle = "#fff9eb";
    ctx.font = "bold 30px Arial";
    ctx.fillText("MockForge", 125, 32);
    ctx.fillStyle = "#c6c3bd";
    ctx.font = "14px monospace";
    ctx.fillText("API  RECORDER", 125, 57);
  });
  box(deck, black, -1.94, -2.13, .17, 4.11, 1.065, .138, .065);
  const display = panel(deck, -1.94, -2.13, .242, 3.94, .91, () => {});
  box(deck, rubber, 1.625, -2.14, .16, 2.65, .94, .117);
  const keys = [0, 1, 2, 3].map(i => {
    const key = new T.Group();
    key.position.set(.675 + i * .635, -2.14, .31);
    deck.add(key);
    box(key, i === 0 ? orange : shell, 0, 0, 0, .596, .824, .236, .056);
    panel(key, 0, 0, .121, .56, .79, ctx => {
      ctx.fillStyle = "#fffcef";
      if (i === 0) {
        ctx.beginPath(); ctx.arc(28, 40, 11, 0, tau); ctx.fill();
      } else if (i === 1) {
        ctx.fillRect(18, 30, 20, 20);
      } else if (i === 2) {
        ctx.beginPath(); ctx.moveTo(19, 27); ctx.lineTo(40, 40); ctx.lineTo(19, 53); ctx.fill();
      } else {
        ctx.fillRect(17, 29, 7, 22); ctx.fillRect(32, 29, 7, 22);
      }
    });
    return key;
  });
  disk(deck, black, 3.56, -2.14, .226, .472, .17);
  disk(deck, chrome, 3.56, -2.14, .394, .413, .273);
  disk(deck, shell, 3.56, -2.14, .532, .36, .018);
  const pointer = box(deck, ivory, 3.56, -2.14, .546, .033, .16, .012);
  return { deck, reels, display, keys, pointer };
}

const modes = [
  ["REC", "POST /v1/orders", "LIVE API", "200  412ms"],
  ["SAVE", "orders.yaml", "REDACTED", "ON DISK"],
  ["PLAY", "POST /v1/orders", "OFFLINE", "200    1ms"],
  ["TEST", "POST /v1/orders", "RATE LIMIT", "429"],
];

function screen(ctx: CanvasRenderingContext2D, step: number, spin: number) {
  const [mode, file, source, status] = modes[step];
  const light = step === 2 ? "#bafa99" : "#ff762b";
  ctx.fillStyle = "#121614";
  ctx.fillRect(0, 0, 394, 91);
  ctx.fillStyle = light;
  ctx.font = "bold 23px monospace";
  ctx.fillText(mode, 10, 27);
  ctx.fillStyle = "#f4f2de";
  ctx.fillText(file, 104, 27);
  for (let i = 0; i < 65; i++) {
    const amplitude = Math.abs(Math.cos(i * .31 + spin) * Math.sin(.86 * i + spin));
    const h = step === 3 ? 2 : 3 + amplitude * 24;
    ctx.fillStyle = i % 5 === 0 ? "#fff0ab" : light;
    ctx.fillRect(i * 5.8 + 10, 48 - h / 2, 3, h);
  }
  ctx.fillStyle = light;
  ctx.font = "bold 21px monospace";
  ctx.fillText(source, 10, 83);
  ctx.textAlign = "right";
  ctx.fillText(status, 384, 83);
  ctx.textAlign = "left";
}

export function mountDeck(canvas: HTMLCanvasElement, select: (index: number) => void) {
  const context = canvas.getContext("webgl2", { alpha: true, antialias: true });
  if (!context) return;
  const renderer = new T.WebGLRenderer({ canvas, context, alpha: true });
  renderer.setPixelRatio(Math.min(devicePixelRatio, 2));
  const scene = new T.Scene();
  const camera = new T.PerspectiveCamera(29, 1, .1, 50);
  const room = new RoomEnvironment();
  const generator = new T.PMREMGenerator(renderer);
  const lightMap = generator.fromScene(room, .055);
  scene.environment = lightMap.texture;
  scene.environmentIntensity = .82;
  room.dispose();
  generator.dispose();
  const light = new T.DirectionalLight(0xfff7ec, 1.65);
  light.position.set(-4, 6, 7);
  const { deck, reels, display, keys, pointer } = makeDeck();
  scene.add(deck, light);
  const ray = new T.Raycaster();
  const point = new T.Vector2();
  function pick(event: MouseEvent) {
    const bounds = canvas.getBoundingClientRect();
    point.set(
      (event.clientX - bounds.left) * 2 / bounds.width - 1,
      1 - (event.clientY - bounds.top) * 2 / bounds.height,
    );
    ray.setFromCamera(point, camera);
    const hit = ray.intersectObjects(keys)[0];
    return hit ? keys.findIndex(key => key === hit.object.parent) : -1;
  }
  function hover(event: MouseEvent) {
    canvas.style.cursor = pick(event) >= 0 ? "pointer" : "";
  }
  function press(event: MouseEvent) {
    const index = pick(event);
    if (index >= 0) select(index);
  }
  canvas.addEventListener("mousemove", hover);
  canvas.addEventListener("click", press);

  let step = 0, progress = 0, target = 0, frame = 0, last = 0;
  let spin = 0, run = 0, visible = false, reduced = false;
  let lastDisplay = -1, lastMode = -1;
  const aims = [-.32, .21, -.14, .27];
  const rotations = [0, -4, 1, -6];
  function draw(now: number) {
    frame = 0;
    const dt = Math.min(.06, (now - last) / 1000);
    last = now;
    const ease = reduced ? 1 : 1 - Math.exp(-dt * 9);
    progress = lerp(progress, target, ease);
    const stage = Math.max(0, Math.min(3, progress));
    const i = Math.min(2, Math.floor(stage));
    const mix = smoothstep(stage - i, 0, 1);
    const motion = Math.sin(mix * Math.PI);
    const yaw = lerp(aims[i], aims[i + 1], mix);
    deck.rotation.set(-.15 - motion * .15 + Math.min(0, progress) * .32, yaw, yaw * .18, "YXZ");
    const lift = smoothstep(-progress, .02, 1);
    deck.scale.setScalar(1 - .27 * lift);
    if (run > 0 && !reduced) {
      spin -= dt * Math.min(1, run * 2) * (step === 1 ? .5 : 1.6);
      run -= dt;
    }
    const angle = spin + lerp(rotations[i], rotations[i + 1], mix);
    // Seat the reels on their axles as the deck enters the viewport.
    reels.forEach((reel, index) => {
      const side = index ? 1 : -1;
      reel.position.set(side * (2.11 + lift * .83), .875, .112 + lift * 2.4);
      reel.rotation.set(-lift * .8, side * lift * .55, angle + lift * 3.2 + (index ? .65 : -.25));
    });
    keys.forEach((key, n) => {
      key.position.z = lerp(key.position.z, n === step ? .212 : .35, ease);
    });
    const dial = stage * 1.18 - 1.8;
    pointer.rotation.z = -dial;
    pointer.position.set(3.56 + Math.sin(dial) * .24, -2.14 + Math.cos(dial) * .24, .546);
    if (lastMode !== step || Math.abs(angle - lastDisplay) > .07) {
      screen(display.ctx, step, angle);
      display.texture.needsUpdate = true;
      lastDisplay = angle;
      lastMode = step;
    }
    renderer.render(scene, camera);
    if (!reduced && (run > 0 || Math.abs(target - progress) > .001)) schedule();
  }
  function schedule() {
    if (visible && !frame) frame = requestAnimationFrame(draw);
  }
  const resize = new ResizeObserver(() => {
    const { clientWidth: w, clientHeight: h } = canvas;
    if (!w || !h) return;
    camera.aspect = w / h;
    camera.position.z = Math.max(7.4, 10.3 / camera.aspect) / (2 * Math.tan(camera.fov * Math.PI / 360));
    camera.updateProjectionMatrix();
    renderer.setSize(w, h, false);
    schedule();
  });
  resize.observe(canvas);
  const observer = new IntersectionObserver(([entry]) => {
    visible = entry.isIntersecting;
    if (visible) schedule();
  });
  observer.observe(canvas);
  return {
    update(next: number, position: number, still: boolean) {
      if (lastMode >= 0 && next === step && target === position && reduced === still) return;
      if (next !== step || lastMode < 0) run = next === 3 ? .6 : 3.4;
      step = next;
      reduced = still;
      target = still ? next : position;
      schedule();
    },
    dispose() {
      cancelAnimationFrame(frame);
      canvas.removeEventListener("mousemove", hover);
      canvas.removeEventListener("click", press);
      resize.disconnect();
      observer.disconnect();
      deck.traverse(mesh => {
        if (mesh instanceof T.Mesh) {
          mesh.geometry.dispose();
          mesh.material.map?.dispose();
          mesh.material.dispose();
        }
      });
      lightMap.dispose();
      renderer.dispose();
    },
  };
}
