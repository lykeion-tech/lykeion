// @vitest-environment happy-dom
import { readFileSync } from 'node:fs';
import { Blob as FileBlob } from 'node:buffer';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { createApp, h, nextTick, shallowRef, type Component } from 'vue';
import DicomViewer from './DicomViewer.vue';
import InchiViewer from './InchiViewer.vue';
import MassXmlViewer from './MassXmlViewer.vue';
import MatlabViewer from './MatlabViewer.vue';
import NetcdfViewer from './NetcdfViewer.vue';
import ParquetViewer from './ParquetViewer.vue';
import ScientificContainerViewer from './ScientificContainerViewer.vue';
import SqliteSnapshotViewer from './SqliteSnapshotViewer.vue';

// Opens real files in each viewer. Only the thread is played: a viewer's
// messages reach the code of its own worker, and are copied both ways as a
// browser copies them.
const code: Record<string, () => Promise<unknown>> = {
  'dicom-worker': () => import('./dicom-worker'),
  'inchi.worker': () => import('./inchi.worker'),
  'mass-xml.worker': () => import('./mass-xml.worker'),
  'matlab-worker': () => import('./matlab-worker'),
  'netcdf-worker': () => import('./netcdf-worker'),
  'parquet-worker': () => import('./parquet-worker'),
  'sqlite-snapshot.worker': () => import('./sqlite-snapshot.worker'),
};
type Listener = ((event: { data: unknown }) => unknown) | null;
const scope = globalThis as unknown as { onmessage: Listener };
const loaded = new Map<string, Listener>();
let threads: Thread[] = [];
let answering = true;
class Thread {
  static fails = false;
  onmessage: Listener = null;
  onerror: ((event: Event) => void) | null = null;
  stopped = false;
  name: string;
  constructor(url: URL | string) {
    if (Thread.fails) throw new Error('No workers here');
    this.name = /([\w.-]+)\.ts/.exec(String(url))![1]!;
    threads.push(this);
  }
  async postMessage(message: unknown) {
    const data = structuredClone(message);
    if (!answering) return;
    if (!loaded.has(this.name)) {
      await code[this.name]!();
      loaded.set(this.name, scope.onmessage);
    }
    vi.stubGlobal('postMessage', (reply: unknown, transfer: Transferable[] = []) => {
      const copy = structuredClone(reply, { transfer });
      if (!this.stopped) this.onmessage?.({ data: copy });
    });
    await loaded.get(this.name)!({ data });
  }
  terminate() {
    this.stopped = true;
  }
}

let unmount: (() => void) | undefined;
const props = shallowRef<Record<string, unknown>>({});
const text = () => document.body.textContent!.replace(/\s+/g, ' ').trim();
const cells = (selector: string) =>
  [...document.querySelectorAll(selector)].map((el) => el.textContent!.trim());
function open(viewer: Component, given: Record<string, unknown>) {
  props.value = given;
  const app = createApp({ render: () => h(viewer, props.value) });
  app.mount(document.body);
  unmount = () => app.unmount();
}
const waiting = /^(Reading|Drawing)/;
const read = () =>
  vi.waitFor(() => expect(document.querySelector('p')?.textContent).not.toMatch(waiting));
async function choose(value: number) {
  const select = document.querySelector('select')!;
  select.value = String(value);
  select.dispatchEvent(new Event('change'));
  await nextTick();
}
const bytes = (name: string) =>
  new Uint8Array(readFileSync(`apps/dashboard/src/features/coresearch/viewers/fixtures/${name}`));
const file = (name: string) => new Blob([bytes(name)]);
const damaged = (name: string) => new Blob([bytes(name).slice(0, -1)]);

beforeEach(() => {
  threads = [];
  answering = true;
  Thread.fails = false;
  vi.stubGlobal('Blob', FileBlob);
  vi.stubGlobal('Worker', Thread);
});
afterEach(() => {
  unmount?.();
  unmount = undefined;
  document.body.innerHTML = '';
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

it('shows the exact values of each MATLAB variable', async () => {
  open(MatlabViewer, { blob: file('matrix-v7.mat') });
  await read();
  expect(cells('option')).toEqual(['A', 'large']);
  expect(text()).toContain('2 × 2');
  expect(cells('li')).toEqual(['1', '3', '2', '4']);
  await choose(1);
  expect(cells('li')).toEqual(['9007199254740993', '-9007199254740993']);
});

it('shows NetCDF values with their units, and says when scaling is not applied', async () => {
  open(NetcdfViewer, { blob: file('classic-cdf1.nc') });
  await read();
  const names = cells('option');
  expect(names).toEqual(['x', 'temp', 'flag']);
  expect(cells('li')).toEqual(['-1', '0', '100']);
  await choose(names.indexOf('temp'));
  expect(cells('li')).toEqual(['1', '2', '3', '4', '5', '6']);
  expect(text()).toMatch(/units \S+ ?K/);
  expect(text()).toContain('scale_factor');
  expect(text()).toContain('scale, offset, units and fill attributes are not applied');
});

it('shows Parquet rows, telling an absent value from the word null', async () => {
  open(ParquetViewer, { blob: file('optional-primitives.parquet') });
  await read();
  expect(text()).toContain('Showing 4 of 4 rows');
  expect(cells('tbody tr:first-child td')).toEqual(['1', 'NULL', 'null']);
  expect(document.querySelectorAll('.null-value')).toHaveLength(5);
  expect(cells('tbody tr:last-child td')).toEqual(['NULL', 'NULL', '']);
});

it('says when only part of a Parquet file is shown', async () => {
  open(ParquetViewer, { blob: file('optional-multipage.parquet') });
  await read();
  expect(text()).toContain('Showing 200 of 400 rows');
  expect(document.querySelectorAll('tbody tr')).toHaveLength(200);
});

it('shows stored SQLite records, and why a table cannot be read', async () => {
  open(SqliteSnapshotViewer, { blob: file('sqlite-snapshot.db') });
  await read();
  const tables = cells('option');
  await choose(tables.indexOf('samples'));
  expect(cells('tbody tr')).toHaveLength(2);
  expect(cells('tbody tr:first-child td').slice(1)).toEqual(['alpha', '9223372036854775807']);
  await choose(tables.indexOf('no_rowid'));
  expect(document.querySelector('table')).toBeNull();
  expect(cells('section > p').at(-1)).not.toBe('');
});

it('says when only the first records of a SQLite table are shown', async () => {
  open(SqliteSnapshotViewer, { blob: file('sqlite-edge.db') });
  await read();
  await choose(cells('option').indexOf('many'));
  expect(text()).toContain('Showing the first 25 stored records.');
  expect(cells('tbody tr')).toHaveLength(25);
});

const pairs = (values: number[]) => {
  const view = new DataView(new ArrayBuffer(values.length * 4));
  values.forEach((v, i) => view.setFloat32(i * 4, v, false));
  return btoa(String.fromCharCode(...new Uint8Array(view.buffer)));
};
const scan = (n: number, peaks: number[]) =>
  `<scan num="${n}" peaksCount="${peaks.length / 2}"><peaks precision="32" byteOrder="network" compressionType="none">${pairs(peaks)}</peaks></scan>`;
const spectra = `<mzXML><msRun>${scan(1, [100, 5, 200, 10])}${scan(2, [150, 7, 250, 1, 300, 2])}</msRun></mzXML>`;

it('draws the chosen spectrum', async () => {
  open(MassXmlViewer, { text: spectra, extension: 'mzxml', partial: false });
  await read();
  expect(text()).toContain('2 peaks · summed decoded peak intensity 15');
  expect(text()).toContain('m/z 100–200');
  expect(document.querySelectorAll('line')).toHaveLength(2);
  await choose(1);
  expect(text()).toContain('3 peaks · summed decoded peak intensity 10');
  expect(text()).toContain('m/z 150–300');
  expect(document.querySelectorAll('line')).toHaveLength(3);
});

it('draws a DICOM image pixel for pixel', async () => {
  const put = vi.fn();
  vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue({
    putImageData: put,
  } as never);
  vi.stubGlobal(
    'ImageData',
    class {
      constructor(
        readonly data: Uint8ClampedArray,
        readonly width: number,
        readonly height: number,
      ) {}
    },
  );
  open(DicomViewer, { blob: file('dicom/implicit-mono-8.dcm') });
  await vi.waitFor(() => expect(put).toHaveBeenCalled());
  const image = put.mock.calls[0]![0] as { data: Uint8ClampedArray; width: number };
  expect(image.width).toBe(2);
  expect([...image.data].filter((_, i) => i % 4 === 0)).toEqual([0, 64, 128, 255]);
  expect(document.querySelector('canvas')).toMatchObject({ width: 2, height: 2 });
  expect(text()).toContain('not for diagnosis');
});

it.each([
  ['netcdf', 'classic-cdf1.nc', 'NetCDF preview', 'netcdf-worker'],
  ['matlab', 'matrix-v5.mat', 'MATLAB preview', 'matlab-worker'],
])('opens an ordinary %s file in its own reader', async (format, name, label, worker) => {
  open(ScientificContainerViewer, { blob: file(name), format });
  await vi.waitFor(() => expect(document.querySelector(`[aria-label="${label}"]`)).toBeTruthy());
  expect(threads.map((t) => t.name)).toEqual([worker]);
});

it.each([
  ['netcdf', 'targeted-real.nc4'],
  ['matlab', 'targeted-real-mat73.mat'],
])('sends an HDF5 %s file to the HDF reader', async (format, name) => {
  answering = false;
  open(ScientificContainerViewer, { blob: file(name), format });
  await vi.waitFor(() => expect(threads.map((t) => t.name)).toEqual(['targeted-worker']));
});

const big = { size: 5 * 1024 * 1024 };
it.each<[string, Component, Record<string, unknown>]>([
  ['MATLAB', MatlabViewer, { blob: damaged('matrix-v5.mat') }],
  ['NetCDF', NetcdfViewer, { blob: damaged('classic-cdf1.nc') }],
  ['Parquet', ParquetViewer, { blob: damaged('plain-required.parquet') }],
  ['SQLite', SqliteSnapshotViewer, { blob: new FileBlob([new Uint8Array(100)]) }],
  ['large SQLite', SqliteSnapshotViewer, { blob: big }],
  ['DICOM', DicomViewer, { blob: new FileBlob([new Uint8Array(200)]) }],
  ['mzXML', MassXmlViewer, { text: spectra.slice(0, 90), extension: 'mzxml', partial: false }],
  ['partly loaded mzXML', MassXmlViewer, { text: spectra, extension: 'mzxml', partial: true }],
  ['InChI', InchiViewer, { text: 'not an InChI', partial: false }],
  ['partly loaded InChI', InchiViewer, { text: 'InChI=1S/CH4/h1H4', partial: true }],
])('shows nothing but the reason for a damaged or cut short %s file', async (_, viewer, given) => {
  open(viewer, given);
  await vi.waitFor(() => expect(text()).toMatch(/preview unavailable/i));
  expect(document.querySelector('table, ol, svg, canvas, select, img')).toBeNull();
});

const viewers: [string, Component, Record<string, unknown>, Record<string, unknown>][] = [
  ['MATLAB', MatlabViewer, { blob: file('matrix-v5.mat') }, { blob: file('matrix-v4.mat') }],
  ['NetCDF', NetcdfViewer, { blob: file('classic-cdf1.nc') }, { blob: file('classic-cdf2.nc') }],
  [
    'Parquet',
    ParquetViewer,
    { blob: file('plain-required.parquet') },
    { blob: file('optional-primitives.parquet') },
  ],
  [
    'SQLite',
    SqliteSnapshotViewer,
    { blob: file('sqlite-snapshot.db') },
    { blob: file('sqlite-edge.db') },
  ],
  [
    'DICOM',
    DicomViewer,
    { blob: file('dicom/implicit-mono-8.dcm') },
    { blob: file('dicom/implicit-mono-16.dcm') },
  ],
  [
    'mzXML',
    MassXmlViewer,
    { text: spectra, extension: 'mzxml', partial: false },
    { text: `${spectra} `, extension: 'mzxml', partial: false },
  ],
  [
    'InChI',
    InchiViewer,
    { text: 'InChI=1S/CH4/h1H4', partial: false },
    { text: 'InChI=1S/C2H6/c1-2/h1-2H3', partial: false },
  ],
];
it.each(viewers)(
  'stops reading a %s file it no longer shows, and one that takes too long',
  async (_, viewer, first, second) => {
    vi.useFakeTimers();
    answering = false;
    open(viewer, first);
    const [stale] = threads;
    const late = stale!.onmessage;
    props.value = second;
    await nextTick();
    expect(stale!.stopped).toBe(true);
    expect(threads).toHaveLength(2);
    late?.({ data: null });
    await nextTick();
    expect(text()).toMatch(/Reading|Drawing/);
    await vi.advanceTimersByTimeAsync(10_000);
    expect(threads[1]!.stopped).toBe(true);
    expect(text()).toMatch(/preview unavailable/i);
  },
);
it.each(viewers)('says so when the %s reader crashes or cannot start', async (_, viewer, given) => {
  answering = false;
  open(viewer, given);
  threads[0]!.onerror!(new Event('error'));
  await nextTick();
  expect(threads[0]!.stopped).toBe(true);
  expect(text()).toMatch(/preview unavailable/i);
  unmount!();
  Thread.fails = true;
  open(viewer, given);
  await nextTick();
  expect(text()).toMatch(/preview unavailable/i);
});

it('draws a molecule from its InChI', async () => {
  let svg: Blob | undefined;
  vi.spyOn(URL, 'createObjectURL').mockImplementation((blob) => {
    svg = blob as Blob;
    return 'blob:molecule';
  });
  open(InchiViewer, { text: 'InChI=1S/C2H6O/c1-2-3/h3H,2H2,1H3', partial: false });
  await vi.waitFor(() => expect(document.querySelector('img')).toBeTruthy(), 10_000);
  expect(await svg!.text()).toMatch(/<svg[^]*class='atom-2'[^]*<\/svg>/);
});

const drawing = '<svg xmlns="http://www.w3.org/2000/svg"><path d="M0 0"/></svg>';
it('shows a molecule as an image, and refuses a drawing that carries a script', async () => {
  answering = false;
  const made = vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:molecule');
  const freed = vi.spyOn(URL, 'revokeObjectURL').mockReturnValue();
  open(InchiViewer, { text: 'InChI=1S/CH4/h1H4', partial: false });
  threads[0]!.onmessage!({ data: drawing });
  await nextTick();
  expect(document.querySelector('img')!.getAttribute('src')).toBe('blob:molecule');
  props.value = { text: 'InChI=1S/C2H6/c1-2/h1-2H3', partial: false };
  await nextTick();
  expect(freed).toHaveBeenCalledWith('blob:molecule');
  threads[1]!.onmessage!({ data: drawing.replace('<path', '<script>1</script><path') });
  await nextTick();
  expect(document.querySelector('img')).toBeNull();
  expect(text()).toContain('Preview unavailable');
  expect(made).toHaveBeenCalledOnce();
});
