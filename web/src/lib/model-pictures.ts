// SPDX-License-Identifier: Apache-2.0
// Pictures of the 3D models that came without one (sent by the CLI or an agent), drawn here from the file itself.
import { modelPoster } from './model-poster';

const MAX_PICTURES = 40;
const MAX_BYTES = 10 * 1024 * 1024;

/** By attachment, the one used longest ago first. Blobs, not object URLs: those belong to whoever shows them. */
const cache = new Map<string, Blob>();
let cachedBytes = 0;

function remember(id: string, picture: Blob): void {
  cache.set(id, picture);
  cachedBytes += picture.size;
  for (const [oldest, { size }] of cache) {
    if (cache.size <= MAX_PICTURES && cachedBytes <= MAX_BYTES) break;
    cache.delete(oldest);
    cachedBytes -= size;
  }
}

function recall(id: string): Blob | undefined {
  const picture = cache.get(id);
  if (picture) {
    cache.delete(id);
    cache.set(id, picture);
  }
  return picture;
}

interface Job {
  picture: Promise<Blob | null>;
  abort: AbortController;
  /** How many still want the picture: without any, the job stops. */
  waiting: number;
}
const jobs = new Map<string, Job>();
let last: Promise<unknown> = Promise.resolve();

/** One file at a time, the download included: a channel full of models would hold them all in memory otherwise. */
function start(id: string, filename: string, fetchFile: (signal: AbortSignal) => Promise<ArrayBuffer>): Job {
  const abort = new AbortController();
  const { signal } = abort;
  const picture = last.then(async () => {
    try {
      signal.throwIfAborted();
      const file = new Blob([await fetchFile(signal)]);
      signal.throwIfAborted();
      const drawn = await modelPoster(file, filename, signal);
      if (drawn) remember(id, drawn);
      return drawn;
    } catch {
      return null;
    } finally {
      if (jobs.get(id) === job) jobs.delete(id);
    }
  });
  last = picture;
  const job: Job = { picture, abort, waiting: 0 };
  jobs.set(id, job);
  return job;
}

/**
 * The picture of an attached model, drawn from its file unless it was lately; null when there is none to be had, or
 * after `signal` aborts. Never rejects. Those who ask for the same model at the same time share one download.
 */
export function modelPicture(
  id: string,
  filename: string,
  fetchFile: (signal: AbortSignal) => Promise<ArrayBuffer>,
  signal: AbortSignal,
): Promise<Blob | null> {
  if (signal.aborted) return Promise.resolve(null);
  const known = recall(id);
  if (known) return Promise.resolve(known);
  const job = jobs.get(id) ?? start(id, filename, fetchFile);
  job.waiting++;
  return new Promise((resolve) => {
    const leave = () => {
      resolve(null);
      if (--job.waiting > 0) return;
      // Whoever asks from now on starts anew.
      if (jobs.get(id) === job) jobs.delete(id);
      job.abort.abort();
    };
    signal.addEventListener('abort', leave, { once: true });
    void job.picture.then((picture) => {
      signal.removeEventListener('abort', leave);
      resolve(picture);
    });
  });
}
