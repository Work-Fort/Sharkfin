// SPDX-License-Identifier: Apache-2.0
/**
 * What a video's fullscreen button does. On a phone (Scope Android, or any touch screen without hover) the player's
 * own fullscreen is the large view people expect, and it is left alone. On a desktop it would take the whole Scope
 * window into fullscreen (in WebKitGTK it froze the video), so there the message's gallery is the large view instead.
 */

type FullscreenDocument = Document & { webkitFullscreenElement?: Element | null; webkitExitFullscreen?: () => void };
type FullscreenVideo = HTMLVideoElement & { webkitDisplayingFullscreen?: boolean; webkitExitFullscreen?: () => void };

/** Whether videos keep the player's own fullscreen: in Scope Android, and on touch screens without hover. */
export function prefersNativeVideoFullscreen(): boolean {
  return (
    Boolean((window as { WorkFortAndroid?: unknown }).WorkFortAndroid) ||
    (typeof window.matchMedia === 'function' && window.matchMedia('(hover: none) and (pointer: coarse)').matches)
  );
}

/** The player controls a video offers: never the browser's own download, and on a desktop no fullscreen. */
export function videoControlsList(nativeFullscreen: boolean): string {
  return nativeFullscreen ? 'nodownload' : 'nodownload nofullscreen';
}

/** The fullscreen events a video can report, standard and WebKit's (WebKitGTK and Safari use the last). */
export const FULLSCREEN_EVENTS = ['fullscreenchange', 'webkitfullscreenchange', 'webkitbeginfullscreen'] as const;

/** Whether an event from `FULLSCREEN_EVENTS` means the video went into fullscreen (not that it left it). */
export function enteredFullscreen(e: Event, video: HTMLVideoElement): boolean {
  if (e.type === 'webkitbeginfullscreen') return true;
  const doc = document as FullscreenDocument;
  const el = doc.fullscreenElement ?? doc.webkitFullscreenElement ?? null;
  return (!!el && (el === video || el.contains(video))) || !!(video as FullscreenVideo).webkitDisplayingFullscreen;
}

/** Leaves fullscreen, whichever way the video went into it. */
export function exitVideoFullscreen(video: HTMLVideoElement): void {
  const doc = document as FullscreenDocument;
  if (doc.fullscreenElement && typeof doc.exitFullscreen === 'function') {
    void Promise.resolve(doc.exitFullscreen()).catch(() => {});
  }
  if (doc.webkitFullscreenElement) doc.webkitExitFullscreen?.();
  try {
    (video as FullscreenVideo).webkitExitFullscreen?.();
  } catch {
    // Not in fullscreen after all.
  }
}

/**
 * Keeps a desktop video out of fullscreen: when it goes in anyway (a double click, an older WebKit without
 * controlsList), it leaves at once and `instead` runs. Returns what removes the listeners.
 */
export function redirectVideoFullscreen(video: HTMLVideoElement, instead?: () => void): () => void {
  const listener = (e: Event) => {
    if (!enteredFullscreen(e, video)) return;
    exitVideoFullscreen(video);
    instead?.();
  };
  for (const type of FULLSCREEN_EVENTS) video.addEventListener(type, listener);
  return () => {
    for (const type of FULLSCREEN_EVENTS) video.removeEventListener(type, listener);
  };
}
