// SPDX-License-Identifier: Apache-2.0
/**
 * Refs that give a `void-button` the state it would write itself once it is in the page: `icon-only` for one icon,
 * `symbol-only` for a sign such as "+". For buttons in long lists: Voidable 0.95 has a `:has()` rule on these attributes,
 * and WebKit checks the whole page again for each button that gets one there, 14 seconds for 700 channel rows.
 */
export const iconOnly = (el: HTMLElement) => el.setAttribute('icon-only', '');
export const symbolOnly = (el: HTMLElement) => el.setAttribute('symbol-only', '');
