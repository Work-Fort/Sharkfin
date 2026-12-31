// SPDX-License-Identifier: Apache-2.0
import type { Attachment, LiveDesignSession, MessageMetadata } from '@workfort/sharkfin-client';
import { formatTime } from './date';
import { documentKind } from './documents';
import { modelFormat, modelFormatByName } from './models';

/** What a design shows, for its icon. */
export type DesignIcon = 'model' | 'board' | 'page' | 'image';

/** The type and name of a design's file. */
export type DesignFile = Pick<Attachment, 'contentType' | 'filename'>;

/** How the viewer shows a file, or null for one it can't show. */
export type DesignView = { as: 'model'; format: string } | { as: 'image' } | { as: 'page' };

/** The design a message announces, from metadata that only the server sets. */
export function announcedDesign(metadata: MessageMetadata | undefined): string | null {
  const ref = metadata?.live_design as { session_id?: unknown } | null | undefined;
  return typeof ref?.session_id === 'string' && ref.session_id ? ref.session_id : null;
}

export function designView(file: DesignFile): DesignView | null {
  const type = file.contentType.split(';')[0]!.trim().toLowerCase();
  const format = modelFormat(file) ?? modelFormatByName(file.filename);
  if (format) return { as: 'model', format };
  // Reported to the owner as unsupported until the 3D view can read it.
  if (type === 'model/gltf-binary' || /\.glb$/i.test(file.filename)) return { as: 'model', format: 'glb' };
  if (/^image\/(png|jpeg|webp|gif|avif|svg\+xml)$/.test(type) || /\.svg$/i.test(file.filename)) return { as: 'image' };
  return documentKind(file) === 'html' ? { as: 'page' } : null;
}

export function designIcon(design: Pick<LiveDesignSession, 'kind'>, file: DesignFile | undefined): DesignIcon {
  if (design.kind === 'cad_live') return 'board';
  if (design.kind === 'web_preview') return 'page';
  const view = file && designView(file);
  return view && view.as !== 'model' ? view.as : 'model';
}

/** Whether `next` may take the place of `current`: never an older revision, and never live again after the end. */
export function supersedesDesign(next: LiveDesignSession, current: LiveDesignSession | undefined): boolean {
  if (!current) return true;
  if (current.status === 'ended' && next.status !== 'ended') return false;
  if (next.revision !== current.revision) return next.revision > current.revision;
  return next.status !== current.status || Date.parse(next.updatedAt) >= Date.parse(current.updatedAt);
}

/** Live ones first, then ended ones, the newest first in each group. */
export function sortDesigns(designs: readonly LiveDesignSession[]): LiveDesignSession[] {
  return [...designs].sort(
    (a, b) =>
      Number(a.status === 'ended') - Number(b.status === 'ended') ||
      Date.parse(b.startedAt) - Date.parse(a.startedAt) ||
      b.messageId - a.messageId,
  );
}

export type DesignStatus = 'Live' | 'Ended' | 'Disconnected';

/** Without a connection nothing says that a design is still live. */
export function designStatus(design: Pick<LiveDesignSession, 'status'>, connected: boolean): DesignStatus {
  if (design.status === 'ended') return 'Ended';
  return connected ? 'Live' : 'Disconnected';
}

const endedAt = (design: LiveDesignSession) => `Ended at ${formatTime(design.endedAt ?? design.updatedAt)}`;

export function cardSubtitle(design: LiveDesignSession, connected: boolean): string {
  const status = designStatus(design, connected);
  return status === 'Live' ? `Live design by ${design.owner}` : status === 'Ended' ? endedAt(design) : status;
}

export function menuSubtitle(design: LiveDesignSession, connected: boolean): string {
  const status = designStatus(design, connected);
  return status === 'Live' ? `Live, by ${design.owner}` : status === 'Ended' ? endedAt(design) : status;
}

/** The type and name the server gives a file it sends. */
export function fileFromHeaders(headers: Headers): DesignFile {
  const disposition = headers.get('Content-Disposition') ?? '';
  const encoded = /filename\*=(?:UTF-8|utf-8)''([^;]+)/.exec(disposition)?.[1];
  let filename = /filename="((?:[^"\\]|\\.)*)"/.exec(disposition)?.[1] ?? /filename=([^;"\s]+)/.exec(disposition)?.[1] ?? '';
  if (encoded) {
    try {
      filename = decodeURIComponent(encoded);
    } catch {
      // The plain name will do.
    }
  }
  return { contentType: headers.get('Content-Type') ?? '', filename };
}

// ---- What this browser remembers ---------------------------------------------

export const PANE_WIDTH_KEY = 'sharkfin:live-design-width';
export const PANE_HEIGHT_KEY = 'sharkfin:live-design-height';
const HINT_KEY = 'sharkfin:live-design-hint-done';
const OPEN_KEY = 'sharkfin:live-design-open';

function read(storage: () => Storage, key: string): string | null {
  try {
    return storage().getItem(key);
  } catch {
    return null;
  }
}

function write(storage: () => Storage, key: string, value: string): void {
  try {
    storage().setItem(key, value);
  } catch {
    // Not remembered, then.
  }
}

const local = () => window.localStorage;
const session = () => window.sessionStorage;

/** A saved size of the pane in pixels, or null for the default. */
export function loadPaneSize(key: string): number | null {
  const px = Number(read(local, key));
  return Number.isFinite(px) && px > 0 ? px : null;
}
export const savePaneSize = (key: string, px: number): void => write(local, key, String(Math.round(px)));

export const hintDone = (): boolean => read(local, HINT_KEY) === '1';
export const saveHintDone = (): void => write(local, HINT_KEY, '1');

type Point = { x: number; y: number; z: number };
/** The camera of the 3D view: `fov` is from top to bottom, in degrees. */
export type ViewCamera = { position: Point; target: Point; up: Point; fov: number };
/** Room around a part, as the 3D view leaves by itself. */
const FIT_MARGIN = 1.15;

/** Looks from where `camera` does at a whole sphere, and keeps `free` pixels at the bottom of the view clear of it. */
export function fitAbove(camera: ViewCamera, center: Point, radius: number, width: number, height: number, free: number): ViewCamera {
  const room = Math.max(1, height - free);
  const { position: p, target: t, up } = camera;
  const back = { x: p.x - t.x, y: p.y - t.y, z: p.z - t.z };
  const away = Math.hypot(back.x, back.y, back.z);
  const tan = Math.tan((camera.fov * Math.PI) / 360);
  const distance = ((radius * FIT_MARGIN) / Math.sin(Math.atan(tan * Math.min(1, width / room)))) * (height / room);
  // The part goes up by half of what stays free.
  const down = (free * distance * tan) / height;
  const move = (from: Point, dir: Point, by: number): Point => ({ x: from.x + dir.x * by, y: from.y + dir.y * by, z: from.z + dir.z * by });
  const target = move(center, up, -down);
  return { target, position: move(target, back, distance / away), up, fov: camera.fov };
}

/** Which design is open in each channel (by UUID), in this tab. */
export function loadOpenDesigns(): Map<string, string> {
  try {
    const saved: unknown = JSON.parse(read(session, OPEN_KEY) ?? '{}');
    return new Map(Object.entries(saved ?? {}).filter((e): e is [string, string] => typeof e[1] === 'string'));
  } catch {
    return new Map();
  }
}
export const saveOpenDesigns = (open: ReadonlyMap<string, string>): void =>
  write(session, OPEN_KEY, JSON.stringify(Object.fromEntries(open)));
