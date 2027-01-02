// SPDX-License-Identifier: Apache-2.0
import { Show, createSignal, onCleanup } from 'solid-js';
import { voidEvents } from '../lib/void-events';

/** The copy and tick outlines that <void-code> and <void-mermaid> draw in their copy buttons. */
const COPY =
  'M7 5.5h5a1.5 1.5 0 0 1 1.5 1.5v5a1.5 1.5 0 0 1-1.5 1.5h-5a1.5 1.5 0 0 1-1.5-1.5v-5a1.5 1.5 0 0 1 1.5-1.5zM10.5 3.5v-.5a1 1 0 0 0-1-1h-6.5a1 1 0 0 0-1 1v6.5a1 1 0 0 0 1 1h.5';
const TICK = 'M3 8.5l3.5 3.5 6.5-7.5';

export interface CopyButtonProps {
  text: string;
  label: string;
  /** Shows the label instead of the icon, for a second copy button beside the usual one. */
  words?: boolean;
}

/** Copies `text`, for the blocks whose element has no copy part. It looks like the copy button of a <void-code>. */
export function CopyButton(props: CopyButtonProps) {
  const [copied, setCopied] = createSignal(false);
  let timer: ReturnType<typeof setTimeout> | undefined;
  onCleanup(() => clearTimeout(timer));

  async function copy() {
    try {
      await navigator.clipboard.writeText(props.text);
      setCopied(true);
      clearTimeout(timer);
      timer = setTimeout(() => setCopied(false), 1500);
    } catch {
      // Ignore clipboard failures in restricted contexts.
    }
  }

  const label = () => (copied() ? 'Copied' : props.label);
  return (
    <void-button
      class="sf-copy-button"
      size="sm"
      variant="ghost"
      aria-label={label()}
      ref={voidEvents('void-button', { 'void-click': () => void copy() })}
    >
      <Show when={!props.words} fallback={label()}>
        <svg
          width="16"
          height="16"
          viewBox="0 0 16 16"
          fill="none"
          stroke="currentColor"
          stroke-width="1.5"
          stroke-linecap="round"
          stroke-linejoin="round"
          aria-hidden="true"
        >
          <path d={copied() ? TICK : COPY} />
        </svg>
      </Show>
    </void-button>
  );
}
