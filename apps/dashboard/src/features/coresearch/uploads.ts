import { computed, ref } from 'vue';
import { ApiError } from '../../api/client';

export interface UploadRow {
  key: number;
  name: string;
  progress: number;
  error?: string;
  retryable?: boolean;
}
export interface UploadJob {
  name: string;
  send: (onProgress: (fraction: number) => void) => Promise<void>;
}

// Sending the same bytes again only helps when the server never judged them, and an
// upload stopped by an account change must not be sent as someone else.
const retryable = (e: unknown) =>
  e instanceof ApiError
    ? e.status === 408 || e.status === 429 || e.status >= 500
    : !(e instanceof DOMException && e.name === 'AbortError');

// Files being uploaded, one at a time. A finished file leaves the list; a failed
// one stays until it is retried or dismissed. Clearing drops the files not yet sent.
export function useUploads() {
  const rows = ref<UploadRow[]>([]);
  const jobs = new Map<number, UploadJob>();
  let next = 0;
  const busy = computed(() => rows.value.some((row) => !row.error));

  function dismiss(key: number) {
    jobs.delete(key);
    rows.value = rows.value.filter((row) => row.key !== key);
  }
  async function run(key: number) {
    const row = rows.value.find((r) => r.key === key),
      job = jobs.get(key);
    if (!row || !job) return;
    try {
      await job.send((fraction) => (row.progress = fraction));
      dismiss(key);
    } catch (e) {
      row.retryable = retryable(e);
      row.error = e instanceof Error ? e.message : String(e);
    }
  }
  async function start(added: UploadJob[]) {
    const keys = added.map((job) => {
      const key = next++;
      jobs.set(key, job);
      rows.value.push({ key, name: job.name, progress: 0 });
      return key;
    });
    for (const key of keys) await run(key);
  }
  async function retry(key: number) {
    const row = rows.value.find((r) => r.key === key);
    if (!row?.error) return;
    row.error = undefined;
    row.progress = 0;
    await run(key);
  }
  function clear() {
    jobs.clear();
    rows.value = [];
  }
  return { rows, busy, start, retry, dismiss, clear };
}
