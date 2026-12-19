// SPDX-License-Identifier: Apache-2.0
import { onSettled } from 'solid-js';

let loading: Promise<unknown> | null = null;

/**
 * Loads <void-mermaid> and its styles once, on the first diagram; Mermaid itself loads when the element
 * draws. A failed load is forgotten so the next diagram tries again.
 */
export function loadMermaid(): Promise<unknown> {
  loading ??= Promise.all([import('@voidable/mermaid'), import('@voidable/mermaid/styles.css')]);
  loading.catch(() => {
    loading = null;
  });
  return loading;
}

export interface MermaidBlockProps {
  code: string;
}

/**
 * A fenced ```mermaid block as a <void-mermaid> diagram with its Source and Copy controls. Until the element
 * has loaded, or when the source can't be drawn, the source shows as code.
 */
export function MermaidBlock(props: MermaidBlockProps) {
  onSettled(() => {
    loadMermaid().catch(() => {});
  });
  // Only the code's text node is reactive: the nodes <void-mermaid> appends (diagram, problem, live region)
  // are left alone, and it redraws when it sees the text change.
  return (
    <void-mermaid class="void-md__mermaid">
      <void-mermaid-source-trigger>
        <button type="button">Source</button>
      </void-mermaid-source-trigger>
      <void-mermaid-copy>
        <button type="button" />
      </void-mermaid-copy>
      <pre>
        <code>{props.code}</code>
      </pre>
    </void-mermaid>
  );
}
