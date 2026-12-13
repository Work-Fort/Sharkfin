// SPDX-License-Identifier: Apache-2.0

/**
 * Ref for a button inside a clickable list row. void-click stopPropagation does
 * not stop the native click, which the row would otherwise report as its own.
 */
export function stopNativeClick(el: HTMLElement): void {
  el.addEventListener('click', (e) => e.stopPropagation());
}
