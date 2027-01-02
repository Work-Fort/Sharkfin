// SPDX-License-Identifier: Apache-2.0
import { mountProfileCard, unmountProfileCard } from '@workfort/ui/profile';

/** The look of a mention comes with the card's styles, which the package adds when it first mounts something. */
function addMentionStyles(): void {
  const el = document.createElement('div');
  mountProfileCard(el, { kind: 'unknown', name: '' });
  unmountProfileCard(el);
}
addMentionStyles();

/**
 * Classes of a mention: `wf-mention` is the shared pill (`data-self` for the reader). Chat draws the element itself
 * instead of calling `mountMention`, which makes new elements: a mention keeps its element, and with it the focus and
 * the pointer, when its card is put around it, and can be copied as text. Some sit in buttons, and some have no card.
 */
export const MENTION_CLASS = 'sf-mention wf-mention';
