// SPDX-License-Identifier: Apache-2.0

/**
 * The initial deep links (host route plus page URL) Chat has already acted on. Module-scoped
 * because a host shell such as Scope can unmount and remount Chat while its route or the page
 * URL still carries an earlier deep link: replaying it would move the reader back to that
 * channel and highlight a message they have already seen (#sharkfin#1564, #sharkfin#1565).
 * A few are kept: under Scope the page URL is cleaned once the link is applied, so both the
 * key it was opened with and the cleaned one count as consumed (#scope#924).
 */
const MAX_KEYS = 8;
const consumed: string[] = [];

/** Identifies an initial deep link: the host's service route and the page URL together. */
export function deepLinkKey(route: string | undefined, href?: string): string {
  const url = href ?? (typeof window !== 'undefined' ? window.location.href : '');
  return `${route ?? ''}\0${url}`;
}

export function isDeepLinkConsumed(key: string): boolean {
  return consumed.includes(key);
}

export function markDeepLinkConsumed(key: string): void {
  const at = consumed.indexOf(key);
  if (at >= 0) consumed.splice(at, 1);
  consumed.push(key);
  if (consumed.length > MAX_KEYS) consumed.splice(0, consumed.length - MAX_KEYS);
}

export function resetDeepLinkGuard(): void {
  consumed.length = 0;
}
