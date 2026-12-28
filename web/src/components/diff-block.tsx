// SPDX-License-Identifier: Apache-2.0
import { For, Show, createMemo, createSignal, onCleanup, onSettled } from 'solid-js';
import { parseDiff, type DiffFile } from '../lib/diff';
import { loadHighlight } from '../lib/highlight';
import { voidEvents } from '../lib/void-events';
import { CodeBlock } from './code-block';

/** A fence whose language is `diff` or `patch` draws as a diff. */
export const isDiff = (info?: string) => /^(diff|patch)$/i.test(info?.trim() ?? '');

/** Whether the page's <void-diff> has the header and scroller parts used here, which came with `collapsible`. */
const canDraw = () => 'collapsible' in (customElements.get('void-diff')?.prototype ?? {});

export interface DiffBlockProps {
  code: string;
  language?: string;
}

/**
 * A fenced ```diff block as one <void-diff> per file, its lines coloured in the language of the file name. Text
 * that is not a diff throughout, or a Scope host whose Voidable is too old, gets a code block instead.
 */
export function DiffBlock(props: DiffBlockProps) {
  const files = createMemo(() => (canDraw() ? parseDiff(props.code) : null));
  onSettled(() => {
    if (files()) loadHighlight().catch(() => {});
  });
  return (
    <Show when={files()} fallback={<CodeBlock code={props.code} language={props.language} />}>
      {(list) => (
        <For each={list()}>
          {(file, i) => (
            <FileDiff file={file} label={props.language} all={i() === 0 && list().length > 1 ? props.code : undefined} />
          )}
        </For>
      )}
    </Show>
  );
}

function FileDiff(props: { file: DiffFile; label?: string; /** The whole patch, for a button that copies it. */ all?: string }) {
  const numbered = () => props.file.hunks.length > 0 && props.file.hunks.every((h) => h.header);
  /** As wide as the longest number, so that a short file's numbers take little of a phone's screen. */
  const numberWidth = () => {
    const last = props.file.hunks.flatMap((h) => h.lines.slice(-2)).flatMap((l) => [l.old ?? 0, l.new ?? 0]);
    return `${String(Math.max(0, ...last)).length}ch`;
  };
  return (
    <void-diff class="void-md__diff" line-numbers={numbered()} style={{ '--void-diff-number-width': numberWidth() }}>
      <void-diff-title>{props.file.title ?? props.label}</void-diff-title>
      <void-diff-actions>
        <Show when={props.all}>{(all) => <CopyButton text={all()} label="Copy all" />}</Show>
        <CopyButton text={props.file.source} label="Copy" />
      </void-diff-actions>
      <void-diff-body>
        <Show when={props.file.notes.length > 0}>
          <void-diff-empty>{props.file.notes.join(' · ')}</void-diff-empty>
        </Show>
        <For each={props.file.hunks}>
          {(hunk) => (
            <void-diff-hunk>
              <Show when={hunk.header}>
                <void-diff-header>{hunk.header}</void-diff-header>
              </Show>
              <For each={hunk.lines}>
                {(line) => (
                  <void-diff-line kind={line.kind} old={line.old?.toString()} new={line.new?.toString()}>
                    {line.text}
                  </void-diff-line>
                )}
              </For>
            </void-diff-hunk>
          )}
        </For>
      </void-diff-body>
    </void-diff>
  );
}

/** Copies the patch as it was written, with the markers that a selection of the lines leaves out. */
function CopyButton(props: { text: string; label: string }) {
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

  return (
    <void-button size="sm" variant="ghost" ref={voidEvents('void-button', { 'void-click': () => void copy() })}>
      {copied() ? 'Copied' : props.label}
    </void-button>
  );
}
