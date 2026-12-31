// SPDX-License-Identifier: Apache-2.0

const NEWEST_FIRST_KEY = 'sharkfin:decisions-newest-first';

/** Whether the Decisions page starts with the newest cards, which it does unless this device says otherwise. */
export function readDecisionsNewestFirst(): boolean {
  try {
    return localStorage.getItem(NEWEST_FIRST_KEY) !== 'off';
  } catch {
    return true;
  }
}

export function storeDecisionsNewestFirst(on: boolean): void {
  try {
    localStorage.setItem(NEWEST_FIRST_KEY, on ? 'on' : 'off');
  } catch {
    // Ignore storage access failures.
  }
}
