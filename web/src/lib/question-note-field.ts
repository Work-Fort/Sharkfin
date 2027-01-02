// SPDX-License-Identifier: Apache-2.0
// The question card's own-answer field: Voidable's `longText` TextField with a round arrow inside that sends it, as
// Enter does (Shift+Enter adds a line). Its height is the surface's `longTextRows` and `longTextMaxRows`. Loaded with
// the surface, not with Chat.
import { html } from 'lit';
import { ref } from 'lit/directives/ref.js';
import { defaultRenderers, readProps, unwrapString, type A2uiComponentRenderer } from '@voidable/a2ui';
import { isSendKey } from './question-note';

export const noteField: A2uiComponentRenderer = (node, ctx, depth) => {
  const onKeydown = (e: KeyboardEvent) => {
    if (e.defaultPrevented || !isSendKey(e) || !(e.target instanceof HTMLTextAreaElement)) return;
    // Enter never adds a line here, whether or not the answer is accepted.
    e.preventDefault();
    ctx.emitSubmit(node.componentId, e.target.value);
  };
  const onSend = (e: Event) => {
    const field = (e.currentTarget as Element).parentElement!.querySelector('textarea');
    ctx.emitSubmit(node.componentId, field?.value ?? '');
  };
  // The catalog's TextField has a label and no placeholder: what the empty field says is its label, which the card's
  // styles hide above it.
  const label = unwrapString(readProps(node).label);
  const hint = (el?: Element) => void Promise.resolve().then(() => el?.querySelector('void-textarea')?.setAttribute('placeholder', label));
  return html`<div class="sf-question__own" @keydown=${onKeydown} ${ref(hint)}>
    ${defaultRenderers.TextField!(node, ctx, depth)}
    <void-button class="sf-question__send" size="sm" aria-label="Send" data-note-send @void-click=${onSend}>
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
        <path d="M12 5v14M6 11l6 -6l6 6" />
      </svg>
    </void-button>
  </div>`;
};
