// SPDX-License-Identifier: Apache-2.0
// The question card's note field: Voidable's `longText` TextField with an Enter that submits (Shift+Enter
// adds a line). Its height is the surface's `longTextRows` and `longTextMaxRows`. Loaded with the surface, not with Chat.
import { html } from 'lit';
import { defaultRenderers, type A2uiComponentRenderer } from '@voidable/a2ui';
import { isSendKey } from './question-note';

export const noteField: A2uiComponentRenderer = (node, ctx, depth) => {
  const onKeydown = (e: KeyboardEvent) => {
    if (e.defaultPrevented || !isSendKey(e)) return;
    // Enter never adds a line here, whether or not the answer is accepted.
    e.preventDefault();
    ctx.emitSubmit(node.componentId, (e.target as HTMLTextAreaElement).value);
  };
  return html`<div style="display: contents" @keydown=${onKeydown}>${defaultRenderers.TextField!(node, ctx, depth)}</div>`;
};
