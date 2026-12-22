// SPDX-License-Identifier: Apache-2.0
// The width of the standalone sidebar. In Scope the shell owns the sidebar and its width.
import { patchPreferences, readPreferences, watchPreferences } from './preferences';

export const SIDEBAR_WIDTH_KEY = 'sharkfin:sidebar-width';
export const DEFAULT_SIDEBAR_WIDTH = 240;
export const MIN_SIDEBAR_WIDTH = 180;
export const MAX_SIDEBAR_WIDTH = 480;

export function clampSidebarWidth(px: number): number {
  if (!Number.isFinite(px)) return DEFAULT_SIDEBAR_WIDTH;
  return Math.min(MAX_SIDEBAR_WIDTH, Math.max(MIN_SIDEBAR_WIDTH, Math.round(px)));
}

const isWidth = (value: unknown): value is number =>
  typeof value === 'number' && Number.isFinite(value) && value > 0;

/** The saved width: the host's preference, else this browser's, else the default. */
export function loadSidebarWidth(): number {
  const { sidebarWidth } = readPreferences();
  if (isWidth(sidebarWidth)) return clampSidebarWidth(sidebarWidth);
  if (typeof localStorage === 'undefined' || typeof localStorage.getItem !== 'function') {
    return DEFAULT_SIDEBAR_WIDTH;
  }
  try {
    const raw = localStorage.getItem(SIDEBAR_WIDTH_KEY);
    if (!raw) return DEFAULT_SIDEBAR_WIDTH;
    const parsed = Number(raw);
    if (!Number.isFinite(parsed) || parsed <= 0) return DEFAULT_SIDEBAR_WIDTH;
    return clampSidebarWidth(parsed);
  } catch {
    return DEFAULT_SIDEBAR_WIDTH;
  }
}

export function saveSidebarWidth(px: number): void {
  patchPreferences({ sidebarWidth: clampSidebarWidth(px) }, { immediate: true });
  if (typeof localStorage === 'undefined' || typeof localStorage.setItem !== 'function') {
    return;
  }
  try {
    localStorage.setItem(SIDEBAR_WIDTH_KEY, String(clampSidebarWidth(px)));
  } catch {
    // Ignore storage access failures.
  }
}

/** Follows the width in the host's preferences until the returned function is called. */
export function watchSidebarWidth(cb: (px: number) => void): () => void {
  let last: unknown = readPreferences().sidebarWidth;
  return watchPreferences(({ sidebarWidth }) => {
    if (sidebarWidth === last) return;
    last = sidebarWidth;
    if (isWidth(sidebarWidth)) cb(clampSidebarWidth(sidebarWidth));
  });
}
