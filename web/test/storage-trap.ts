// SPDX-License-Identifier: Apache-2.0
// Chat puts nothing in browser storage. While the unit tests run, every access throws and is recorded: setup.ts fails
// the test it happened in, also when the code caught the error.

/** Properties of the window. */
export const WINDOW_STORAGE = ['localStorage', 'sessionStorage', 'indexedDB', 'caches', 'cookieStore', 'openDatabase'] as const;

// On the window, because vi.resetModules() makes a new copy of this module.
const w = window as unknown as { __storageUses?: string[] };
const uses = (w.__storageUses ??= []);

function trap(target: object, owner: string, name: string): void {
  const fail = (): never => {
    const error = new Error(`${owner}${name}: Chat must not use browser storage. Use lib/preferences.ts.`);
    uses.push(error.stack ?? error.message);
    throw error;
  };
  Object.defineProperty(target, name, { configurable: true, enumerable: false, get: fail, set: fail });
}

export function installStorageTrap(): void {
  for (const name of WINDOW_STORAGE) trap(window, 'window.', name);
  trap(document, 'document.', 'cookie');
}

/** The accesses since the last call. */
export const takeStorageUses = (): string[] => uses.splice(0);
