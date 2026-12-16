// SPDX-License-Identifier: Apache-2.0

export interface MediaSize {
  width?: number;
  height?: number;
}

const PROBE_TIMEOUT_MS = 3000;

/** Formats whose dimensions the server doesn't read itself. */
export function needsProbe(file: File): boolean {
  return /^(video\/|image\/avif$)/i.test(file.type) && typeof URL.createObjectURL === 'function';
}

/** Dimensions as the browser reads them. Empty when it can't; never rejects. */
export function probeMedia(file: File): Promise<MediaSize> {
  const url = URL.createObjectURL(file);
  const image = file.type.startsWith('image/');
  const el = image ? new Image() : document.createElement('video');
  return new Promise<MediaSize>((resolve) => {
    const timer = setTimeout(() => resolve({}), PROBE_TIMEOUT_MS);
    const done = (size: MediaSize) => {
      clearTimeout(timer);
      resolve(size);
    };
    el.addEventListener('error', () => done({}));
    if (el instanceof HTMLVideoElement) {
      el.preload = 'metadata';
      el.addEventListener('loadedmetadata', () => {
        done(el.videoWidth > 0 && el.videoHeight > 0 ? { width: el.videoWidth, height: el.videoHeight } : {});
      });
    } else {
      el.addEventListener('load', () => {
        done(el.naturalWidth > 0 && el.naturalHeight > 0 ? { width: el.naturalWidth, height: el.naturalHeight } : {});
      });
    }
    el.src = url;
  }).finally(() => {
    el.removeAttribute('src');
    if (el instanceof HTMLVideoElement) el.load();
    URL.revokeObjectURL(url);
  });
}
