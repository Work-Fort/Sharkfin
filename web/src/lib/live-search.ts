// SPDX-License-Identifier: Apache-2.0
// Whether what a person types in a card's search field goes to the card's agent before they press Enter. Off unless
// they turn it on, in their preferences, which follow them across devices.
import { createSignal } from 'solid-js';
import { patchPreferences, readPreferences, watchPreferences } from './preferences';

const [liveSearch, setRawLiveSearch] = createSignal<boolean>(readPreferences().liveSearch === true);

/** The setting for all cards. */
export { liveSearch };

export function setLiveSearch(on: boolean): void {
  setRawLiveSearch(on);
  patchPreferences({ liveSearch: on });
}

// Changed on another device.
watchPreferences(({ liveSearch: on }) => {
  if (typeof on === 'boolean') setRawLiveSearch(on);
});
