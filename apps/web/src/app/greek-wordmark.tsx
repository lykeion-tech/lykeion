'use client';

import { useEffect, useRef, useState } from 'react';
import Link from 'next/link';
import { advance, createWord, hover } from './wordmark';

const latin = [...'lykeion'];
const greek = [...'λύκειον'];
const font = '"Source Serif 4 Variable"';
const rest = [207, 215, 223];
const turned = [150, 172, 194];
const blue = [0, 109, 213];
// 4x4 Bayer matrix: thins the dots evenly towards the bottom edge.
const bayer = [0, 8, 2, 10, 12, 4, 14, 6, 3, 11, 1, 9, 15, 7, 13, 5];

const clamp = (value: number) => Math.min(1, Math.max(0, value));
const mix = (a: number, b: number, t: number) => a + (b - a) * t;
const ease = (t: number) => t < 0.5 ? 4 * t ** 3 : 1 - (2 - 2 * t) ** 3 / 2;

// A dot of one letter, in grid cells. `latin` and `greek` say which of the two shapes it belongs to.
type Dot = { x: number; y: number; latin: boolean; greek: boolean };
type Glyph = { dots: Dot[]; box: number; widths: [number, number]; x: number; left: number; right: number; from: [number, number] };

function mask(character: string, width: number, box: number, rows: number, size: number) {
  const scale = 4;
  const canvas = document.createElement('canvas');
  canvas.width = box * scale;
  canvas.height = rows * scale;
  const context = canvas.getContext('2d', { willReadFrequently: true })!;
  context.font = `600 ${size * scale}px ${font}`;
  context.fillText(character, (box - width) / 2 * scale, Math.round(size * 0.78) * scale);
  const { data } = context.getImageData(0, 0, canvas.width, canvas.height);
  return (x: number, y: number) => {
    let ink = 0;
    for (let v = 0; v < scale; v++) for (let u = 0; u < scale; u++) ink += data[((y * scale + v) * canvas.width + x * scale + u) * 4 + 3];
    return ink / scale ** 2 > 120;
  };
}

function buildGlyphs(width: number, height: number, cell: number): Glyph[] {
  const context = document.createElement('canvas').getContext('2d')!;
  context.font = `600 100px ${font}`;
  const advances = latin.map((letter, i) => [context.measureText(letter).width, context.measureText(greek[i]).width]);
  // Sized so the word fits even when every letter is at its wider shape.
  const size = width / (advances.reduce((sum, pair) => sum + Math.max(...pair), 0) + 24) * 100 / cell;
  const rows = Math.floor(height / cell);
  const glyphs = latin.map((letter, i) => {
    const widths = advances[i].map(advanceWidth => advanceWidth * size / 100) as [number, number];
    const box = Math.ceil(Math.max(...widths) + size * 0.14);
    const inLatin = mask(letter, widths[0], box, rows, size);
    const inGreek = mask(greek[i], widths[1], box, rows, size);
    const dots: Dot[] = [];
    for (let y = 0; y < rows; y++) for (let x = 0; x < box; x++) {
      if (1 - clamp((y / rows - 0.6) / 0.4) * 0.72 <= bayer[y % 4 * 4 + x % 4] / 16) continue;
      const dot = { x, y, latin: inLatin(x, y), greek: inGreek(x, y) };
      if (dot.latin || dot.greek) dots.push(dot);
    }
    return { dots, box, widths, x: 0, left: 0, right: 0, from: [box / 2, rows / 2] } as Glyph;
  });
  // Rest the tail of the y on the bottom edge, which is also the end of the page.
  const lowest = Math.max(...glyphs.flatMap(glyph => glyph.dots.filter(dot => dot.latin).map(dot => dot.y)));
  const drop = height / cell - 1 - lowest;
  for (const glyph of glyphs) for (const dot of glyph.dots) dot.y += drop;
  return glyphs;
}

export default function GreekWordmark() {
  const canvasRef = useRef<HTMLCanvasElement>(null);
  const word = useRef(createWord(latin.length));
  const [complete, setComplete] = useState(false);

  useEffect(() => {
    const canvas = canvasRef.current!;
    const context = canvas.getContext('2d');
    if (!context) return;
    const state = word.current;
    const reduced = window.matchMedia('(prefers-reduced-motion: reduce)');
    let glyphs: Glyph[] = [];
    let cell = 6, width = 0, height = 0, frame = 0, last = 0, live = true;

    function draw() {
      context!.clearRect(0, 0, width, height);
      const gap = width / cell * 0.005;
      const spans = glyphs.map((glyph, i) => mix(...glyph.widths, ease(state.letters[i].t)));
      let x = (width / cell - spans.reduce((sum, span) => sum + span + gap, -gap)) / 2;
      glyphs.forEach((glyph, i) => {
        glyph.left = x;
        glyph.right = x + spans[i];
        glyph.x = Math.round((x + spans[i] / 2 - glyph.box / 2) * cell) / cell;
        x += spans[i] + gap;
        const { t } = state.letters[i];
        const [fromX, fromY] = glyph.from;
        const far = Math.hypot(Math.max(fromX, glyph.box - fromX), Math.max(fromY, height / cell - fromY));
        context!.fillStyle = `rgb(${rest.map((value, c) => Math.round(mix(mix(value, turned[c], ease(t)), blue[c], state.blue)))})`;
        for (const dot of glyph.dots) {
          // The wave: dots further from where the pointer came in change later.
          const local = clamp(t * 2.6 - 1.6 * Math.hypot(dot.x - fromX, dot.y - fromY) / far);
          const lift = Math.sin(Math.PI * local);
          const scale = dot.latin && dot.greek ? 1 - 0.55 * lift : dot.latin ? 1 - ease(local) : ease(local);
          if (scale < 0.04) continue;
          const side = cell * 0.84 * scale;
          context!.fillRect((glyph.x + dot.x) * cell + (cell - side) / 2, (dot.y - lift * 1.1) * cell + (cell - side) / 2, side, side);
        }
      });
    }
    function tick(now: number) {
      const busy = advance(state, now, Math.min(50, now - last), reduced.matches);
      last = now;
      setComplete(state.completeAt !== null);
      draw();
      frame = busy ? requestAnimationFrame(tick) : 0;
    }
    function point(x: number, y: number) {
      const column = x / cell;
      const index = glyphs.findIndex(glyph => column >= glyph.left - 0.5 && column < glyph.right + 0.5);
      if (index >= 0 && state.letters[index].t === 0 && state.letters[index].to === 0) glyphs[index].from = [column - glyphs[index].x, y / cell];
      hover(state, index < 0 ? null : index, performance.now());
      if (index >= 0 && !frame) { last = performance.now(); frame = requestAnimationFrame(tick); }
    }
    let previous: number | null = null;
    function move(event: PointerEvent) {
      const box = canvas.getBoundingClientRect();
      const x = event.clientX - box.left, y = event.clientY - box.top;
      // Fill in between events, so a fast sweep does not skip letters.
      if (previous !== null) {
        const steps = Math.ceil(Math.abs(x - previous) / 12);
        for (let i = 1; i < steps; i++) point(mix(previous, x, i / steps), y);
      }
      point(x, y);
      previous = x;
    }
    function leave() {
      previous = null;
      hover(state, null, performance.now());
    }
    const release = (event: PointerEvent) => { if (event.pointerType !== 'mouse') leave(); };

    function build() {
      if (!live || (canvas.clientWidth === width && canvas.clientHeight === height)) return;
      width = canvas.clientWidth;
      height = canvas.clientHeight;
      if (!width || !height) return;
      const ratio = Math.min(2, window.devicePixelRatio || 1);
      canvas.width = width * ratio;
      canvas.height = height * ratio;
      context!.setTransform(ratio, 0, 0, ratio, 0, 0);
      cell = width < 700 ? 3 : width < 1000 ? 5 : 6;
      glyphs = buildGlyphs(width, height, cell);
      draw();
    }
    const resize = new ResizeObserver(build);
    // The Greek font file and the drawing wait until the footer is close to the screen.
    const near = new IntersectionObserver(([entry]) => {
      if (!entry.isIntersecting) return;
      near.disconnect();
      void Promise.allSettled([latin, greek].map(letters => document.fonts.load(`600 100px ${font}`, letters.join('')))).then(() => {
        if (live) resize.observe(canvas);
      });
    }, { rootMargin: '600px' });
    near.observe(canvas);
    canvas.addEventListener('pointerdown', move);
    canvas.addEventListener('pointermove', move);
    canvas.addEventListener('pointerleave', leave);
    canvas.addEventListener('pointercancel', leave);
    canvas.addEventListener('pointerup', release);
    return () => {
      live = false;
      cancelAnimationFrame(frame);
      near.disconnect();
      resize.disconnect();
      canvas.removeEventListener('pointerdown', move);
      canvas.removeEventListener('pointermove', move);
      canvas.removeEventListener('pointerleave', leave);
      canvas.removeEventListener('pointercancel', leave);
      canvas.removeEventListener('pointerup', release);
    };
  }, []);

  const hold = () => { word.current.held = true; };
  const release = () => { word.current.held = false; };
  return <div className="wordmark wrap">
    <p className="wordmark-note" data-on={complete || undefined} inert={!complete} onPointerEnter={hold} onPointerLeave={release} onFocus={hold} onBlur={release}><Link href="/about/"><span lang="el">Λύκειον</span>: the school founded by Aristotle in Athens, and where our name comes from.</Link></p>
    <canvas ref={canvasRef} aria-hidden="true"/>
  </div>;
}
