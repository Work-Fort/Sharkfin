// SPDX-License-Identifier: Apache-2.0

/**
 * Returns true on primary touch devices (phones/tablets with virtual keyboards)
 * while excluding desktop mice and docked setups with a fine pointer + hover.
 */
export function detectTouchPrimary(): boolean {
  if (typeof window === 'undefined') return false;
  const mm = typeof window.matchMedia === 'function' ? window.matchMedia.bind(window) : null;
  if (mm?.('(hover: hover) and (pointer: fine)')?.matches) return false;
  if (mm?.('(hover: none) and (pointer: coarse)')?.matches) return true;
  return isAndroidApp();
}

export function detectCompactViewport(): boolean {
  if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') return false;
  return Boolean(window.matchMedia('(max-width: 640px)')?.matches);
}

/** Running in Scope's Android app. */
export function isAndroidApp(): boolean {
  return Boolean((window as { WorkFortAndroid?: unknown }).WorkFortAndroid);
}

/** Running in Scope's desktop app, the only host that sets a media address of its own (see client.ts). */
export function isDesktopApp(): boolean {
  return Boolean(window.__WORKFORT_MEDIA__);
}
