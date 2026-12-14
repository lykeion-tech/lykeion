import { describe, expect, it } from 'vitest';
import { cameraAt, fit, pointerAt } from '../scripts/hero-camera.mjs';

const view = { width: 1440, height: 900 };

describe('hero camera', () => {
  it('keeps the whole view when asked for it', () => {
    expect(fit({ x: 0, y: 0, ...view }, view)).toEqual({ x: 0, y: 0, ...view });
  });

  it('frames a small box at the minimum width, in the view aspect, inside the view', () => {
    const r = fit({ x: 1400, y: 10, width: 100, height: 50 }, view);
    expect(r.width).toBe(840);
    expect(r.height).toBe(525);
    expect(r.x + r.width).toBe(1440);
    expect(r.y).toBe(0);
  });

  it('eases from the previous shot to the next over its ease time', () => {
    const shots = [
      { t: 0, box: { x: 0, y: 0, ...view }, ease: 0 },
      { t: 10, box: { x: 600, y: 375, width: 840, height: 525 }, ease: 1 },
    ];
    expect(cameraAt(shots, 5, view)).toEqual({ x: 0, y: 0, ...view });
    expect(cameraAt(shots, 11, view)).toEqual({ x: 600, y: 375, width: 840, height: 525 });
    const mid = cameraAt(shots, 10.5, view);
    expect(mid.x).toBeCloseTo(300);
    expect(mid.width).toBeCloseTo(1140);
  });

  it('moves the pointer along its glides and rests between them', () => {
    const pointer = { start: { x: 0, y: 0 }, moves: [{ t0: 2, t1: 4, x0: 0, y0: 0, x1: 100, y1: 50 }], clicks: [] };
    expect(pointerAt(pointer, 1)).toEqual({ x: 0, y: 0 });
    expect(pointerAt(pointer, 3)).toEqual({ x: 50, y: 25 });
    expect(pointerAt(pointer, 9)).toEqual({ x: 100, y: 50 });
  });
});
