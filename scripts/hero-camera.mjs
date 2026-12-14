// Turns the hero recording (test-results/demo/take.json and its 2x frames)
// into a 30 fps master video: the camera eases between the recorder's shots,
// a pointer follows its logged path, and the end crossfades into the start so
// the loop has no jump. Run by scripts/record-hero.sh.
import { spawn } from 'node:child_process';
import { readFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { pathToFileURL } from 'node:url';

const ASPECT = 1.6;
const MIN_WIDTH = 840; // the closest the camera gets: about 1.7x
const OUT = { width: 1920, height: 1200, fps: 30 };
const LOOP_FADE = 0.6;

const ease = (p) => (p < 0.5 ? 4 * p * p * p : 1 - (-2 * p + 2) ** 3 / 2);
const clamp = (v, lo, hi) => Math.min(Math.max(v, lo), hi);
const lerp = (a, b, p) => a + (b - a) * p;

// fit grows a box to the view's aspect and the minimum width, centred on the
// box, and keeps it inside the view.
export function fit(box, view) {
  let width = Math.max(box.width, box.height * ASPECT, MIN_WIDTH);
  width = Math.min(width, view.width);
  const height = width / ASPECT;
  const x = clamp(box.x + box.width / 2 - width / 2, 0, view.width - width);
  const y = clamp(box.y + box.height / 2 - height / 2, 0, view.height - height);
  return { x, y, width, height };
}

// cameraAt is the framed rectangle at time t: each shot eases in from the
// one before it over its ease seconds.
export function cameraAt(shots, t, view) {
  let i = shots.findLastIndex((s) => s.t <= t);
  if (i < 0) i = 0;
  const to = fit(shots[i].box, view);
  if (i === 0 || !shots[i].ease) return to;
  const from = fit(shots[i - 1].box, view);
  const p = ease(clamp((t - shots[i].t) / shots[i].ease, 0, 1));
  return { x: lerp(from.x, to.x, p), y: lerp(from.y, to.y, p), width: lerp(from.width, to.width, p), height: lerp(from.height, to.height, p) };
}

// pointerAt is where the pointer is at time t, easing along each glide.
export function pointerAt(pointer, t) {
  const m = pointer.moves.findLast((m) => m.t0 <= t);
  if (!m) return pointer.start;
  const p = ease(clamp((t - m.t0) / (m.t1 - m.t0 || 1), 0, 1));
  return { x: lerp(m.x0, m.x1, p), y: lerp(m.y0, m.y1, p) };
}

const pointerSVG = (size, scale) =>
  Buffer.from(`<svg xmlns="http://www.w3.org/2000/svg" width="${size}" height="${Math.round(size * 1.27)}" viewBox="0 0 22 28"><g transform="translate(2 2) scale(${scale}) translate(-2 -2)"><path d="M2 2v20l5.2-4.8 3.6 8.3 3.4-1.5-3.6-8.1H18z" fill="#111" stroke="#fff" stroke-width="1.6" stroke-linejoin="round"/></g></svg>`);

async function main() {
  const sharp = createRequire(new URL('../apps/web/package.json', import.meta.url))('sharp');
  const take = JSON.parse(readFileSync('test-results/demo/take.json', 'utf8'));
  const t0 = take.frames[0].t;
  const duration = take.end - t0;
  const total = Math.round(duration * OUT.fps);
  const ffmpeg = spawn('ffmpeg', ['-v', 'error', '-y', '-f', 'rawvideo', '-pix_fmt', 'rgb24', '-s', `${OUT.width}x${OUT.height}`,
    '-r', String(OUT.fps), '-i', '-', '-c:v', 'libx264', '-preset', 'medium', '-crf', '12', '-pix_fmt', 'yuv420p', 'test-results/demo/master.mp4'],
  { stdio: ['pipe', 'inherit', 'inherit'] });
  const done = new Promise((resolve, reject) => ffmpeg.on('close', (code) => (code ? reject(new Error(`ffmpeg exited ${code}`)) : resolve())));
  let first = null;
  let source = 0;
  for (let n = 0; n < total; n++) {
    const t = t0 + n / OUT.fps;
    while (source + 1 < take.frames.length && take.frames[source + 1].t <= t) source++;
    const cam = cameraAt(take.shots, t, take.view);
    const k = OUT.width / cam.width;
    const at = pointerAt(take.pointer, t);
    const pressed = take.pointer.clicks.some((c) => t >= c && t < c + 0.18);
    const size = Math.round(22 * k);
    let frame = await sharp(take.frames[source].file)
      .extract({ left: Math.round(cam.x * take.scale), top: Math.round(cam.y * take.scale),
        width: Math.round(cam.width * take.scale), height: Math.round(cam.height * take.scale) })
      .resize(OUT.width, OUT.height, { kernel: 'lanczos3' })
      .composite([{ input: pointerSVG(size, pressed ? 0.82 : 1),
        left: clamp(Math.round((at.x - cam.x) * k - 2 * k), 0, OUT.width - 1),
        top: clamp(Math.round((at.y - cam.y) * k - 2 * k), 0, OUT.height - 1) }])
      .removeAlpha().raw().toBuffer();
    if (n === 0) first = frame;
    const fade = (t - (take.end - LOOP_FADE)) / LOOP_FADE;
    if (fade > 0) {
      const p = ease(clamp(fade, 0, 1));
      const mixed = Buffer.allocUnsafe(frame.length);
      for (let i = 0; i < frame.length; i++) mixed[i] = frame[i] + (first[i] - frame[i]) * p;
      frame = mixed;
    }
    if (!ffmpeg.stdin.write(frame)) await new Promise((r) => ffmpeg.stdin.once('drain', r));
  }
  ffmpeg.stdin.end();
  await done;
  console.log(`master.mp4: ${total} frames, ${duration.toFixed(1)} s`);
}

if (import.meta.url === pathToFileURL(process.argv[1] ?? '').href) await main();
