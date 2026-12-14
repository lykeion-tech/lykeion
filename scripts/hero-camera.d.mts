export type Box = { x: number; y: number; width: number; height: number };
export type Shot = { t: number; box: Box; ease: number };
export type Pointer = {
  start: { x: number; y: number };
  moves: { t0: number; t1: number; x0: number; y0: number; x1: number; y1: number }[];
  clicks: number[];
};
export function fit(box: Box, view: { width: number; height: number }): Box;
export function cameraAt(shots: Shot[], t: number, view: { width: number; height: number }): Box;
export function pointerAt(pointer: Pointer, t: number): { x: number; y: number };
