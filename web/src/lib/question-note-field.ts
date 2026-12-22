// SPDX-License-Identifier: Apache-2.0
// The question card's note field: Voidable's `longText` TextField with what the A2UI renderer has no property for,
// a textarea that grows with its text (`autosize`) and Enter that submits (Shift+Enter adds a line). Loaded with the
// surface, not with Chat.
import { html } from 'lit';
import { live } from 'lit/directives/live.js';
import { keyed } from 'lit/directives/keyed.js';
import { isWritable, ResolvedBinding } from '@a2ui/web_core';
import { readProps, unwrapString, type A2uiComponentRenderer } from '@voidable/a2ui';
import { NOTE_ROWS, isSendKey } from './question-note';

type TextArea = HTMLElement & { value: string };

export const noteField: A2uiComponentRenderer = (node, ctx) => {
  const props = readProps(node);
  const write = (text: string) => {
    const binding = props.value;
    if (binding instanceof ResolvedBinding && isWritable(binding)) binding.set(text);
  };
  const onValue = (e: CustomEvent<{ value?: string }>) => write(e.detail?.value ?? (e.currentTarget as TextArea).value);
  const onKeydown = (e: KeyboardEvent) => {
    if (e.defaultPrevented || !isSendKey(e)) return;
    // Enter never adds a line here, whether or not the answer is accepted.
    e.preventDefault();
    const text = (e.currentTarget as TextArea).value;
    write(text);
    ctx.emitSubmit(node.componentId, text);
  };
  return keyed(
    `${node.componentId}:note`,
    html`<void-field label=${unwrapString(props.label)}>
      <void-textarea
        autosize
        rows=${NOTE_ROWS.min}
        max-rows=${NOTE_ROWS.max}
        .value=${live(unwrapString(props.value))}
        @void-input=${onValue}
        @void-change=${onValue}
        @keydown=${onKeydown}
      ></void-textarea>
    </void-field>`,
  );
};
