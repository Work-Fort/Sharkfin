// SPDX-License-Identifier: Apache-2.0
// Whether messages show cards of their links. On unless the reader turns it off. It only changes what they see: the
// server reads the links of a message once, for everyone. Kept in Scope's preferences, never in the browser's storage,
// so without Scope it lasts until the page is closed.
import { createSignal } from 'solid-js';
import { patchPreferences, readPreferences, watchPreferences } from './preferences';

const parse = (raw: unknown): boolean => raw !== false;

const [showLinkPreviews, setRaw] = createSignal<boolean>(parse(readPreferences().linkPreviews));

export { showLinkPreviews };

export function setShowLinkPreviews(on: boolean): void {
  setRaw(on);
  patchPreferences({ linkPreviews: on });
}

// Changed in another window or on another device.
watchPreferences(({ linkPreviews }) => setRaw(parse(linkPreviews)));
