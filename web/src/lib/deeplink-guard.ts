// SPDX-License-Identifier: Apache-2.0

/**
 * The initial deep link (host route plus page URL) Chat has already acted on. Module-scoped
 * because a host shell such as Scope can unmount and remount Chat while its route or the page
 * URL still carries an earlier deep link: replaying it would move the reader back to that
 * channel and highlight a message they have already seen (#sharkfin#1564, #sharkfin#1565).
 */
let consumedKey: string | null = null;

/** Identifies an initial deep link: the host's service route and the page URL together. */
export function deepLinkKey(route: string | undefined, href?: string): string {
  const url = href ?? (typeof window !== 'undefined' ? window.location.href : '');
  return `${route ?? ''}\0${url}`;
}

export function isDeepLinkConsumed(key: string): boolean {
  return consumedKey === key;
}

export function markDeepLinkConsumed(key: string): void {
  consumedKey = key;
}

export function resetDeepLinkGuard(): void {
  consumedKey = null;
}
