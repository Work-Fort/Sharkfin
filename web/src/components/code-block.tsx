// SPDX-License-Identifier: Apache-2.0
import { Show, createSignal, onCleanup, onSettled } from 'solid-js';
import { loadHighlight } from '../lib/highlight';
import { voidEvents } from '../lib/void-events';

export interface CodeBlockProps {
  code: string;
  language?: string;
  maxHeight?: string;
}

/**
 * A fenced code block as a <void-code> with syntax colours, a copy button and a sideways scroller. The code is
 * plain until the highlighter has loaded. On a Scope host whose Voidable has no <void-code> it is a card.
 */
export function CodeBlock(props: CodeBlockProps) {
  // The host registers its elements before it mounts Sharkfin. The highlighter is not loaded without them: it
  // would define <void-code> itself, on a page with no styles for it.
  if (!customElements.get('void-code')) return <PlainCodeBlock {...props} />;
  onSettled(() => {
    loadHighlight().catch(() => {});
  });
  // Only the code's text node is reactive: the highlighter keeps it, and colours the new text when it changes.
  // `language` is set as a property, which the highlighter reads: the <void-code> of an older host has no attribute for it.
  return (
    <void-code class="void-md__code" prop:language={props.language}>
      <Show when={props.language}>
        <void-code-title>{props.language}</void-code-title>
      </Show>
      <void-code-copy>
        <button type="button" />
      </void-code-copy>
      <pre style={props.maxHeight ? { 'max-height': props.maxHeight, 'overflow-y': 'auto' } : undefined}>
        <code>{props.code}</code>
      </pre>
    </void-code>
  );
}

/** Voidable card-wrapped code block with horizontal scroll area and clipboard copy. */
function PlainCodeBlock(props: CodeBlockProps) {
  const [copied, setCopied] = createSignal(false);
  let copyTimer: ReturnType<typeof setTimeout> | undefined;

  onCleanup(() => clearTimeout(copyTimer));

  async function handleCopy() {
    try {
      await navigator.clipboard?.writeText(props.code);
      setCopied(true);
      clearTimeout(copyTimer);
      copyTimer = setTimeout(() => setCopied(false), 1500);
    } catch {
      // Ignore clipboard failures in restricted contexts.
    }
  }

  return (
    <void-card class="void-code-block" variant="bordered" padding="none">
      <void-card-header class="void-code-block__header">
        <void-card-title class="void-code-block__lang">{props.language || 'code'}</void-card-title>
        <void-spacer />
        <void-button
          class="void-code-block__copy"
          size="sm"
          variant="ghost"
          aria-label={copied() ? 'Copied' : 'Copy code'}
          ref={voidEvents('void-button', { 'void-click': () => void handleCopy() })}
        >
          {copied() ? 'Copied' : 'Copy'}
        </void-button>
      </void-card-header>
      <void-card-body>
        <void-scroll-area orientation="horizontal" max-height={props.maxHeight || undefined}>
          <pre class="void-code-block__pre">
            <code>{props.code}</code>
          </pre>
        </void-scroll-area>
      </void-card-body>
    </void-card>
  );
}
