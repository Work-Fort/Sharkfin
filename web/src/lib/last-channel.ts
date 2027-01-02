// SPDX-License-Identifier: Apache-2.0
import { patchPreferences, readPreferences } from './preferences';

/**
 * The channel last open (its uuid, or its name), so that Chat opens it again without the page URL having to carry it.
 * Under Scope the URL stays clean (#scope#924).
 */
export function loadLastChannel(): string | null {
  const { lastChannel } = readPreferences();
  return typeof lastChannel === 'string' && lastChannel ? lastChannel : null;
}

export function saveLastChannel(ref: string): void {
  if (ref !== loadLastChannel()) patchPreferences({ lastChannel: ref });
}
