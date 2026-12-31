// SPDX-License-Identifier: Apache-2.0
// Whether what a person types in a card's search field goes to the card's agent before they press Enter. Off unless
// they turn it on: in Scope's preferences, which follow them across devices, with a copy in localStorage.
import { createSignal } from 'solid-js';
import { patchPreferences, readPreferences, watchPreferences } from './preferences';

const LIVE_SEARCH_KEY = 'sharkfin:live-search';

function readStored(): boolean {
  try {
    return localStorage.getItem(LIVE_SEARCH_KEY) === 'on';
  } catch {
    return false;
  }
}

function store(on: boolean): void {
  try {
    localStorage.setItem(LIVE_SEARCH_KEY, on ? 'on' : 'off');
  } catch {
    // Ignore storage access failures.
  }
}

function readInitial(): boolean {
  const { liveSearch } = readPreferences();
  return typeof liveSearch === 'boolean' ? liveSearch : readStored();
}

const [liveSearch, setRawLiveSearch] = createSignal<boolean>(readInitial());

/** The setting for all cards. */
export { liveSearch };

export function setLiveSearch(on: boolean): void {
  setRawLiveSearch(on);
  patchPreferences({ liveSearch: on });
  store(on);
}

// Changed on another device.
watchPreferences(({ liveSearch: on }) => {
  if (typeof on === 'boolean') setRawLiveSearch(on);
});

if (typeof window !== 'undefined') {
  // Sent only to the other windows. Without a key, all of the storage was cleared.
  window.addEventListener('storage', (e) => {
    if (e.key === LIVE_SEARCH_KEY || e.key === null) setRawLiveSearch(readInitial());
  });
}
