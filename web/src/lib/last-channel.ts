// SPDX-License-Identifier: Apache-2.0

/**
 * The channel last open in this tab (its uuid, or its name), so a full page reload opens it again
 * without the page URL having to carry it. Under Scope the URL stays clean (#scope#924).
 */
const LAST_CHANNEL_KEY = 'sharkfin:last-channel';

export function loadLastChannel(): string | null {
  try {
    return typeof sessionStorage === 'undefined' ? null : sessionStorage.getItem(LAST_CHANNEL_KEY);
  } catch {
    return null;
  }
}

export function saveLastChannel(ref: string): void {
  try {
    if (typeof sessionStorage !== 'undefined') sessionStorage.setItem(LAST_CHANNEL_KEY, ref);
  } catch {
    // Ignore storage failures.
  }
}
