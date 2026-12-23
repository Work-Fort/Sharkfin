// SPDX-License-Identifier: Apache-2.0
// The question card's note field: Voidable's `longText` TextField, with `NOTE_ROWS` for its height and Enter that
// submits (Shift+Enter adds a line). Loaded with the surface, not with Chat.
import { html } from 'lit';
import { ref } from 'lit/directives/ref.js';
import { defaultRenderers, type A2uiComponentRenderer } from '@voidable/a2ui';
import { NOTE_ROWS, isSendKey } from './question-note';

export const noteField: A2uiComponentRenderer = (node, ctx, depth) => {
  const onKeydown = (e: KeyboardEvent) => {
    if (e.defaultPrevented || !isSendKey(e)) return;
    // Enter never adds a line here, whether or not the answer is accepted.
    e.preventDefault();
    ctx.emitSubmit(node.componentId, (e.target as HTMLTextAreaElement).value);
  };
  // The catalog has no property for the rows, and the built-in template never writes its own again. The field is drawn
  // after this callback, hence the microtask (still before anything is painted).
  const setRows = (el?: Element) =>
    queueMicrotask(() => {
      const field = el?.querySelector('void-textarea');
      if (!field) return;
      field.setAttribute('rows', String(NOTE_ROWS.min));
      field.setAttribute('max-rows', String(NOTE_ROWS.max));
    });
  return html`<div style="display: contents" ${ref(setRows)} @keydown=${onKeydown}>${defaultRenderers.TextField!(node, ctx, depth)}</div>`;
};
