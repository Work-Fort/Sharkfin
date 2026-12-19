// SPDX-License-Identifier: Apache-2.0
// The question card's checkboxes (several answers): Voidable's basic CheckBox, with the label through the
// surface's markdownRenderer like Text, so an option's `code`, bold or link reads the same in a checkbox as
// in a button. Loaded with the surface, not with Chat.
import { html, nothing } from 'lit';
import { keyed } from 'lit/directives/keyed.js';
import { isWritable, ResolvedBinding } from '@a2ui/web_core';
import {
  isSafeMarkdownResult,
  readProps,
  unwrapBoolean,
  unwrapString,
  type A2uiComponentRenderer,
} from '@voidable/a2ui';

/**
 * The checkbox renderer; `isDisabled` makes a box read-only (a checklist item being saved, or a locked checklist).
 */
export function createMarkdownCheckBox(isDisabled?: (componentId: string) => boolean): A2uiComponentRenderer {
  return (node, ctx) => renderCheckBox(node, ctx, Boolean(isDisabled?.(node.componentId)));
}

export const markdownCheckBox: A2uiComponentRenderer = (node, ctx) => renderCheckBox(node, ctx, false);

function renderCheckBox(node: Parameters<A2uiComponentRenderer>[0], ctx: Parameters<A2uiComponentRenderer>[1], disabled: boolean) {
  const props = readProps(node);
  const label = unwrapString(props.label);
  const checked = unwrapBoolean(props.value, false);
  const errs = Array.isArray(props.validationErrors) ? props.validationErrors : [];
  const error = errs.find((m): m is string => typeof m === 'string' && m.length > 0) ?? '';
  let content: unknown = label;
  if (ctx.markdownRenderer) {
    const rendered = ctx.markdownRenderer(label, node);
    if (isSafeMarkdownResult(rendered)) {
      content = rendered;
    } else {
      ctx.reportError({
        code: 'UNSAFE_MARKDOWN_RESULT',
        message: 'markdownRenderer must return a DOM Node or Lit TemplateResult',
        surfaceId: ctx.surfaceId,
        componentId: node.componentId,
      });
    }
  }
  const onChange = (e: CustomEvent<{ checked?: boolean }>) => {
    const binding = props.value;
    if (binding instanceof ResolvedBinding && isWritable(binding)) binding.set(Boolean(e.detail?.checked));
  };
  return keyed(
    `${node.componentId}:cb`,
    html`<div class="void-a2ui-checkbox">
      <void-checkbox data-component-id=${node.componentId} ?checked=${checked} ?disabled=${disabled} @void-change=${onChange}>
        <span class="void-a2ui-label">${content}</span>
      </void-checkbox>
      ${error ? html`<span class="void-a2ui-error" role="alert">${error}</span>` : nothing}
    </div>`,
  );
}
