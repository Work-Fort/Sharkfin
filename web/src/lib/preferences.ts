// SPDX-License-Identifier: Apache-2.0
// Sharkfin's UI preferences. Scope's window.__WORKFORT_PREFERENCES__ bridge keeps them in the user's database record, so
// they follow the user across devices; Sharkfin's are in the "sharkfin" namespace. Without Scope they last as long as
// the page. Nothing is put in browser storage (test/no-browser-storage.test.ts).

/** The part of Scope's bridge that Sharkfin uses (docs/frontend/service-contract.md in Scope). */
export interface WorkFortPreferencesBridge {
  /** Reads a namespace synchronously; `{}` when nothing is stored. */
  get<T = Record<string, unknown>>(namespace: string): T;
  /**
   * Merges `partial` in at once (RFC 7396: null deletes a key) and saves it; `immediate` skips the debounce (for the
   * end of a drag). Changes nothing and rejects when the namespace would exceed 16 KiB.
   */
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
  imageSize?: unknown;
  liveDesignPaneWidth?: unknown;
  liveDesignPaneHeight?: unknown;
  liveDesignHintDismissed?: unknown;
  /** The UUID of the channel last open, or its name. */
  lastChannel?: unknown;
  /** By channel UUID (or name): true for a channel whose sub-channels are folded away. */
  collapsedChannels?: unknown;
  /** By section: true when the user opened it, false when they closed it. */
  openTeamSections?: unknown;
  /** Unsent text, see drafts.ts. */
  drafts?: unknown;
}

type Values = Record<string, unknown>;

const isObject = (v: unknown): v is Values => typeof v === 'object' && v !== null && !Array.isArray(v);

/** RFC 7396, as Scope applies it. */
function merge(target: unknown, patch: Values): Values {
  const out: Values = isObject(target) ? { ...target } : {};
  for (const [key, value] of Object.entries(patch)) {
    if (value === null) delete out[key];
    else out[key] = isObject(value) ? merge(out[key], value) : value;
  }
  return out;
}

/** Takes the place of Scope's bridge in a page without one. */
let pageValues: Values = {};
const pageListeners = new Set<(value: Values) => void>();
const pageBridge: WorkFortPreferencesBridge = {
  get: <T>() => pageValues as T,
  async patch(_namespace, partial) {
    pageValues = merge(pageValues, partial);
    for (const cb of [...pageListeners]) cb(pageValues);
  },
  subscribe(_namespace, cb) {
    pageListeners.add(cb);
    return () => void pageListeners.delete(cb);
  },
};

function bridge(): WorkFortPreferencesBridge {
  return (typeof window === 'undefined' ? undefined : window.__WORKFORT_PREFERENCES__) ?? pageBridge;
}

/** Whether the preferences outlive the page. */
export const hasHostPreferences = (): boolean => bridge() !== pageBridge;

/** The stored preferences; `{}` when there are none. */
export function readPreferences(): SharkfinPreferences {
  try {
    return bridge().get<SharkfinPreferences>(NAMESPACE) ?? {};
  } catch {
    return {};
  }
}

/** Stores preferences; null deletes one. */
export function patchPreferences(
  partial: { [K in keyof SharkfinPreferences]: NonNullable<unknown> | null },
  options?: { immediate?: boolean },
): void {
  try {
    bridge().patch(NAMESPACE, partial, options)?.catch(() => {});
  } catch {
    // A failing host must not break the setting: it applies until the page is closed.
  }
}

/** Follows changes of the preferences until the returned function is called. */
export function watchPreferences(cb: (value: SharkfinPreferences) => void): () => void {
  try {
    return bridge().subscribe(NAMESPACE, cb) ?? (() => {});
  } catch {
    return () => {};
  }
}

/** Follows one preference: not called when only others change, as they do with every key typed in a message. */
export function watchPreference(name: keyof SharkfinPreferences, cb: (value: unknown) => void): () => void {
  let last = JSON.stringify(readPreferences()[name]);
  return watchPreferences((all) => {
    const next = JSON.stringify(all[name]);
    if (next === last) return;
    last = next;
    cb(all[name]);
  });
}

const encoder = new TextEncoder();
/** The size of a value as Scope counts it. */
export const jsonBytes = (value: unknown): number => encoder.encode(JSON.stringify(value)).length;

/**
 * Scope keeps at most 16 KiB for all of Sharkfin's preferences and refuses what goes over it, whichever preference it
 * is. So each one that grows has a share of its own; the rest is for those that don't.
 */
export const MAX_BYTES = { drafts: 6 * 1024, collapsedChannels: 5 * 1024, openTeamSections: 3.5 * 1024 } as const;

/** A preference that holds a boolean for each of many things. */
export type FlagsPreference = 'collapsedChannels' | 'openTeamSections';

export function parseFlags(value: unknown): Map<string, boolean> {
  if (!isObject(value)) return new Map();
  return new Map(Object.entries(value).filter((e): e is [string, boolean] => typeof e[1] === 'boolean'));
}

/** Stores one flag (undefined: none), in place of others when they would take too much room. */
export function patchFlag(name: FlagsPreference, key: string, value: boolean | undefined): void {
  const flags = parseFlags(readPreferences()[name]);
  if (value === undefined) {
    if (flags.has(key)) patchPreferences({ [name]: { [key]: null } });
    return;
  }
  const change: Record<string, boolean | null> = { [key]: value };
  flags.delete(key);
  const others = [...flags.keys()];
  while (others.length > 0 && jsonBytes({ ...Object.fromEntries(flags), [key]: value }) > MAX_BYTES[name]) {
    const dropped = others.shift()!;
    flags.delete(dropped);
    change[dropped] = null;
  }
  patchPreferences({ [name]: change });
}

/** Forgets what a page without Scope has stored (tests). */
export function resetPagePreferences(): void {
  pageValues = {};
}
