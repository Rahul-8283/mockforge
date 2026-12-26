import * as T from "three";
import { RoomEnvironment } from "three/addons/environments/RoomEnvironment.js";

function createReel() {
  const reel = new T.Group();
  const metal = (color: number, metalness = .8, roughness = .24) =>
    new T.MeshStandardMaterial({ color, metalness, roughness });
  const amber = metal(0xff6208, .52, .19);
  const gold = metal(0xffad43);
  const chrome = metal(0xfaf7ec);
  const tape = metal(0x301d19, .3, .51);
  const black = metal(0x161618, .4);
  function part(geometry: T.BufferGeometry, material: T.Material, z: number) {
    const mesh = new T.Mesh(geometry, material);
    mesh.position.z = z;
    reel.add(mesh);
    return mesh;
  }
  function ring(radius: number, thickness: number, z: number, material: T.Material) {
    part(new T.TorusGeometry(radius, thickness, 8, 96), material, z);
  }
  function disk(radius: number, depth: number, z: number, material: T.Material) {
    const mesh = part(new T.CylinderGeometry(radius, radius, depth, 96), material, z);
    mesh.rotation.x = Math.PI / 2;
    return mesh;
  }
  disk(.93, .26, 0, tape);
  const plate = new T.Shape();
  const turn = Math.PI * 2;
  plate.absarc(0, 0, .97, 0, turn, false);
  for (let i = 0; i < 6; i++) {
    const angle = i * turn / 6;
    const hole = new T.Path();
    hole.absarc(.606 * Math.cos(angle), .606 * Math.sin(angle), .213, 0, turn, true);
    plate.holes.push(hole);
  }
  const flange = new T.ExtrudeGeometry(plate, {
    depth: .054, bevelThickness: .024, bevelSize: .022, bevelSegments: 3, curveSegments: 48,
  });
  for (const side of [-1, 1]) {
    part(flange, amber, side * .197 - .027);
    ring(.958, .018, side * .248, gold);
    ring(.895, .01, side * .248, black);
    for (let i = 0; i < 7; i++) ring(.43 + i * .058, .005, side * .13, tape);
    disk(.34, .09, side * .258, chrome);
    ring(.34, .018, side * .3, gold);
    disk(.227, .02, side * .307, black);
    ring(.2, .016, side * .32, chrome);
    for (let i = 0; i < 6; i++) {
      const angle = (i + .5) * turn / 6;
      const pin = disk(.031, .018, side * .307, black);
      pin.position.x = .278 * Math.cos(angle);
      pin.position.y = .278 * Math.sin(angle);
      const tooth = part(new T.BoxGeometry(.088, .069, .035), chrome, side * .327);
      tooth.position.x = .161 * Math.cos(angle);
      tooth.position.y = .161 * Math.sin(angle);
      tooth.rotation.z = angle;
    }
  }
  return reel;
}

export function mountReel(host: HTMLElement) {
  const image = document.querySelector<HTMLElement>("[data-cassette]");
  const footer = document.querySelector("footer");
  if (!image || !footer) return;
  const canvas = document.createElement("canvas");
  const context = canvas.getContext("webgl2", { alpha: true, antialias: true });
  if (!context) return;
  const renderer = new T.WebGLRenderer({ canvas, context, alpha: true });
  renderer.setPixelRatio(Math.min(devicePixelRatio, 2));
  renderer.setSize(200, 200);
  const scene = new T.Scene();
  const camera = new T.PerspectiveCamera(32, 1, .1, 20);
  camera.position.z = 4;
  const room = new RoomEnvironment();
  const generator = new T.PMREMGenerator(renderer);
  const lightMap = generator.fromScene(room, .04);
  scene.environment = lightMap.texture;
  room.dispose();
  generator.dispose();
  const key = new T.DirectionalLight(0xfff4dc, 2.4);
  key.position.set(-3, 4, 5);
  const reel = createReel();
  scene.add(reel, key);
  host.append(canvas);

  const { smoothstep, lerp, clamp } = T.MathUtils;
  let frame = 0, last = 0, position = scrollY;
  let originX = 0, originY = 0, start = 0, distance = 0;
  let edge = 0, size = 0, bottom = 0, end = 0, width = 0, height = 0;
  function measure() {
    const box = image!.getBoundingClientRect();
    const foot = footer!.getBoundingClientRect();
    width = document.documentElement.clientWidth;
    height = innerHeight;
    originX = box.left + box.width * .67;
    originY = box.top + scrollY + box.height * .45;
    start = Math.max(0, originY - height * .52);
    distance = Math.min(height * .5, originY - start);
    edge = width - Math.min(foot.left / 2, 110);
    size = Math.min(126, foot.left * .94);
    bottom = foot.top + scrollY;
    end = document.documentElement.scrollHeight - height;
    schedule();
  }
  function draw(now: number) {
    frame = 0;
    const target = clamp(scrollY, 0, end);
    const dt = Math.min(48, now - last);
    last = now;
    if (Math.abs(target - position) > height) position = target;
    position = lerp(position, target, 1 - Math.exp(-dt / 65));
    if (Math.abs(target - position) < .25) position = target;
    else schedule();
    const p = position;
    const launch = smoothstep(p, start, start + distance);
    const dock = smoothstep(p, end - Math.min(240, height * .3), end);
    const progress = clamp((p - start - distance) / Math.max(1, end - start - distance), 0, 1);
    const arc = Math.sin(launch * Math.PI);
    const x = lerp(originX, edge, launch);
    const track = height * (.28 + .49 * progress);
    const y = lerp(originY - p, track, launch) + arc * height * .115;
    const landing = bottom - scrollY;
    // Stay outside the instructions until the footer boundary is visible.
    const move = dock * smoothstep(dock, .2, .8);
    const scale = lerp(size * launch + arc * Math.min(145, width * .22), width < 760 ? 56 : 90, move);
    host.style.opacity = String(smoothstep(launch, 0, .15));
    host.style.transform = `translate3d(${lerp(Math.min(x, width - scale / 2), width / 2, move) - 100}px,${lerp(y, landing, smoothstep(dock, 0, .32)) - 100}px,0) scale(${scale / 200})`;
    if (launch === 0) return;
    reel.rotation.set(
      -.21 + .35 * Math.sin(p * .006) - .55 * arc,
      .38 * Math.sin(p * .004) + 2.85 * arc - .72 * Math.sin(dock * Math.PI),
      -(p - start) * .009 - launch * 2.2 - dock * 3.8,
      "YXZ",
    );
    renderer.render(scene, camera);
  }
  function schedule() {
    if (!frame) frame = requestAnimationFrame(draw);
  }
  const observer = new ResizeObserver(measure);
  observer.observe(document.body);
  observer.observe(image);
  window.addEventListener("scroll", schedule, { passive: true });
  window.addEventListener("resize", measure);
  measure();
  return () => {
    observer.disconnect();
    window.removeEventListener("scroll", schedule);
    window.removeEventListener("resize", measure);
    cancelAnimationFrame(frame);
    reel.children.forEach(mesh => {
      if (mesh instanceof T.Mesh) {
        mesh.geometry.dispose();
        mesh.material.dispose();
      }
    });
    lightMap.dispose();
    renderer.dispose();
    canvas.remove();
  };
}
