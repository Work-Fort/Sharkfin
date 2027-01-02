// SPDX-License-Identifier: Apache-2.0
// Scope's window.__WORKFORT_PREFERENCES__ bridge: UI preferences that follow the user across devices. Sharkfin's are
// in the "sharkfin" namespace. Older callers also keep a copy in localStorage; new ones must not.

/** The part of Scope's bridge that Sharkfin uses (docs/frontend/service-contract.md in Scope). */
export interface WorkFortPreferencesBridge {
  /** Reads a namespace synchronously; `{}` when nothing is stored. */
  get<T = Record<string, unknown>>(namespace: string): T;
  /** Merges `partial` in at once and saves it; `immediate` skips the debounce (for the end of a drag). */
  patch(namespace: string, partial: Record<string, unknown>, options?: { immediate?: boolean }): Promise<void>;
  /** Calls back with the new value on every change, from here or another device. Returns the unsubscribe function. */
  subscribe(namespace: string, cb: (value: Record<string, unknown>) => void): () => void;
}

declare global {
  interface Window {
    /** Set by Scope before Sharkfin is mounted in it. Absent in standalone mode. */
    __WORKFORT_PREFERENCES__?: WorkFortPreferencesBridge;
  }
}

const NAMESPACE = 'sharkfin';

/** Sharkfin's preferences. Values come from outside, so check them before use. */
export interface SharkfinPreferences {
  sound?: unknown;
  sidebarWidth?: unknown;
  liveSearch?: unknown;
  linkPreviews?: unknown;
}

function bridge(): WorkFortPreferencesBridge | undefined {
  return typeof window === 'undefined' ? undefined : window.__WORKFORT_PREFERENCES__;
}

/** The host's stored preferences; `{}` without a host. */
export function readPreferences(): SharkfinPreferences {
  try {
    return bridge()?.get<SharkfinPreferences>(NAMESPACE) ?? {};
  } catch {
    return {};
  }
}

/** Stores preferences in the host; does nothing without one. */
export function patchPreferences(
  partial: { sound?: boolean; sidebarWidth?: number; liveSearch?: boolean; linkPreviews?: boolean },
  options?: { immediate?: boolean },
): void {
  try {
    bridge()?.patch(NAMESPACE, partial, options)?.catch(() => {});
  } catch {
    // A failing host must not break the setting, which still holds in this window.
  }
}

/** Follows changes of the host's preferences until the returned function is called. */
export function watchPreferences(cb: (value: SharkfinPreferences) => void): () => void {
  try {
    return bridge()?.subscribe(NAMESPACE, cb) ?? (() => {});
  } catch {
    return () => {};
  }
}
