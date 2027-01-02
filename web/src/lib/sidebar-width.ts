// SPDX-License-Identifier: Apache-2.0
// The width of the standalone sidebar. In Scope the shell owns the sidebar and its width.
import { patchPreferences, readPreferences, watchPreferences } from './preferences';

export const DEFAULT_SIDEBAR_WIDTH = 264;
export const MIN_SIDEBAR_WIDTH = 180;
export const MAX_SIDEBAR_WIDTH = 480;

export function clampSidebarWidth(px: number): number {
  if (!Number.isFinite(px)) return DEFAULT_SIDEBAR_WIDTH;
  return Math.min(MAX_SIDEBAR_WIDTH, Math.max(MIN_SIDEBAR_WIDTH, Math.round(px)));
}

const isWidth = (value: unknown): value is number =>
  typeof value === 'number' && Number.isFinite(value) && value > 0;

/** The saved width, else the default. */
export function loadSidebarWidth(): number {
  const { sidebarWidth } = readPreferences();
  return isWidth(sidebarWidth) ? clampSidebarWidth(sidebarWidth) : DEFAULT_SIDEBAR_WIDTH;
}

export function saveSidebarWidth(px: number): void {
  patchPreferences({ sidebarWidth: clampSidebarWidth(px) }, { immediate: true });
}

/** Follows the width in the preferences until the returned function is called. */
export function watchSidebarWidth(cb: (px: number) => void): () => void {
  let last: unknown = readPreferences().sidebarWidth;
  return watchPreferences(({ sidebarWidth }) => {
    if (sidebarWidth === last) return;
    last = sidebarWidth;
    if (isWidth(sidebarWidth)) cb(clampSidebarWidth(sidebarWidth));
  });
}
