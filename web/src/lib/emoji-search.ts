// SPDX-License-Identifier: Apache-2.0

/**
 * Puts the focus in the search field of a popover's emoji picker, on `void-open`. The picker is only rendered while
 * the popover is open, so the popover finds nothing to focus by itself and takes the focus (and its ring).
 */
export function focusEmojiSearch(popover: HTMLElement): void {
  requestAnimationFrame(() => {
    popover.querySelector<HTMLElement>('void-emoji-picker input[type="search"]')?.focus({ preventScroll: true });
  });
}
