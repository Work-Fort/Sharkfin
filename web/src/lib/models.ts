// SPDX-License-Identifier: Apache-2.0
import type { Attachment } from '@workfort/sharkfin-client';

/** The 3D models the app shows. The values are the names of `<void-model-viewer>`'s formats. */
export type ModelFormat = 'stl' | '3mf' | 'obj' | 'step';

/** The largest model that is drawn, for its picture or in 3D: a bigger one can only be downloaded. */
export const MAX_MODEL_BYTES = 50 * 1024 * 1024;

const TYPES: Record<string, ModelFormat> = {
  'model/stl': 'stl',
  'model/3mf': '3mf',
  'model/obj': 'obj',
  'model/step': 'step',
};

/**
 * The format of a 3D model, or null for another file. By the type alone: the server gives it only to a file whose
 * content it checked, a 3MF archive's size when unpacked included.
 */
export function modelFormat(a: Pick<Attachment, 'contentType'>): ModelFormat | null {
  return TYPES[a.contentType.split(';')[0]!.trim().toLowerCase()] ?? null;
}

/** The format the name of a file on its way to the server says; the browser gives models no type. */
export function modelFormatByName(filename: string): ModelFormat | null {
  const ext = /\.([a-z0-9]+)$/i.exec(filename)?.[1]?.toLowerCase();
  if (ext === 'stp') return 'step';
  return ext === 'stl' || ext === '3mf' || ext === 'obj' || ext === 'step' ? ext : null;
}

/** Where the picture of a model is, from a link to the file that goes through the daemon: its signature covers both. */
export function posterUrl(link: string): string {
  return link.replace(/(\/media\/[^/?#]+)(?=[?#]|$)/, '$1/poster');
}

/** A file's size, as the file chips write it. */
export function formatBytes(bytes: number): string {
  const units = ['B', 'KB', 'MB', 'GB'];
  let n = bytes;
  let unit = 0;
  while (n >= 1000 && unit < units.length - 1) {
    n /= 1000;
    unit++;
  }
  return `${unit === 0 || n >= 100 ? Math.round(n) : Math.round(n * 10) / 10} ${units[unit]}`;
}
