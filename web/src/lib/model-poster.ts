// SPDX-License-Identifier: Apache-2.0
import type { VoidModelViewer } from '@voidable/model-viewer';
import { MAX_MODEL_BYTES, modelFormatByName, type ModelFormat } from './models';

const WIDTH = 640;
const HEIGHT = 480;
/** How long a message waits for the picture of a model. Without one the model shows as a card with its format. */
const TIMEOUT_MS = 10_000;

/** Loads <void-model-viewer>. three.js itself loads with the first model. */
export function loadModelViewer(): Promise<unknown> {
  return Promise.all([import('@voidable/model-viewer'), import('@voidable/theme/components/model-viewer.css')]);
}

/** The viewer with the still pictures that come with the Voidable release after 0.68.0; until then models have none. */
type StillViewer = VoidModelViewer & {
  toBlob?: (options: { width: number; height: number; background: string }) => Promise<Blob>;
};

async function draw(file: Blob, format: ModelFormat, signal: AbortSignal): Promise<Blob> {
  await loadModelViewer();
  signal.throwIfAborted();
  const viewer = document.createElement('void-model-viewer') as StillViewer;
  if (!viewer.toBlob) throw new Error('this <void-model-viewer> makes no pictures');
  viewer.hidden = true;
  viewer.format = format;
  viewer.hideDimensions = true;
  viewer.model = file;
  try {
    await new Promise<void>((resolve, reject) => {
      signal.addEventListener('abort', () => reject(signal.reason as Error), { once: true });
      viewer.addEventListener('void-load', () => resolve(), { once: true });
      viewer.addEventListener('void-error', (e) => reject(new Error(e.detail.message)), { once: true });
      document.body.append(viewer);
    });
    // Transparent, so that it fits the light and the dark theme of whoever sees it.
    return await viewer.toBlob({ width: WIDTH, height: HEIGHT, background: 'transparent' });
  } finally {
    viewer.remove();
  }
}

let last: Promise<unknown> = Promise.resolve();

/**
 * A still picture of a 3D model, for messages to show without drawing it; null when there is none to be had (not a
 * model, too large, no WebGL, a damaged file, too slow). Never rejects. One at a time: a browser has few WebGL contexts.
 */
export function modelPoster(file: Blob, filename: string, signal: AbortSignal): Promise<Blob | null> {
  const format = modelFormatByName(filename);
  if (!format || file.size > MAX_MODEL_BYTES) return Promise.resolve(null);
  const poster = last.then(async () => {
    const timeout = new AbortController();
    const timer = setTimeout(() => timeout.abort(new Error('timed out')), TIMEOUT_MS);
    try {
      return await draw(file, format, AbortSignal.any([signal, timeout.signal]));
    } catch {
      return null;
    } finally {
      clearTimeout(timer);
    }
  });
  last = poster;
  return poster;
}
