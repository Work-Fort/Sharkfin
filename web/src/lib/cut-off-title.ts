// SPDX-License-Identifier: Apache-2.0

/**
 * Pointer-enter handler for a sidebar row: gives the row a tooltip with the
 * full name only while the visible name is cut off with "…".
 */
export function titleWhenCutOff(e: Event, fullName: string): void {
  const row = e.currentTarget as HTMLElement;
  const name = row.querySelector('.sf-channel__name, .sf-dm__name');
  if (!name) return;
  // Measured as a range: scrollWidth is rounded and misses a cut of under a pixel.
  const text = document.createRange();
  text.selectNodeContents(name);
  if (text.getBoundingClientRect().width > name.getBoundingClientRect().width) {
    row.setAttribute('title', fullName);
  } else {
    row.removeAttribute('title');
  }
}
