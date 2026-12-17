// SPDX-License-Identifier: Apache-2.0
import { createSignal, onCleanup } from 'solid-js';
import { voidEvents } from '../lib/void-events';

export interface CodeBlockProps {
  code: string;
  language?: string;
  maxHeight?: string;
}

/** Voidable card-wrapped code block with horizontal scroll area and clipboard copy. */
export function CodeBlock(props: CodeBlockProps) {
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
