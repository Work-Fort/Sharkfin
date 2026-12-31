// SPDX-License-Identifier: Apache-2.0
import { For, Match, Show, Switch, createMemo } from 'solid-js';
import { Dynamic, type JSX } from '@solidjs/web';
import {
  mapLiterals,
  parseMarkdown,
  type BlockNode,
  type InlineNode,
  type ListItemNode,
} from '../lib/markdown';
import { parseInAppPermalink, type DeepLinkTarget } from '../lib/deeplink';
import { CodeBlock } from './code-block';
import { DiffBlock, isDiff } from './diff-block';
import { MermaidBlock } from './mermaid-block';
import { domEvent } from '../lib/void-events';

/** Draws a text run; `inLink` is set inside a link, which must hold no other link. */
export type RenderText = (text: string, ctx?: { inLink?: boolean }) => JSX.Element;
/** Draws an inline code span's text (never called inside a link or an inert control). */
export type RenderCode = (code: string) => JSX.Element;

export type RenderBlock = (block: BlockNode) => (() => JSX.Element) | undefined;

export interface MarkdownContentProps {
  content: string;
  renderText?: RenderText;
  renderCode?: RenderCode;
  onNavigateDeepLink?: (target: DeepLinkTarget) => void;
  /** Applied to code and link addresses, when `content` was changed before parsing. */
  literal?: (text: string) => string;
  class?: string;
  /** Draws a top-level block in place of the usual way; undefined leaves it as is. */
  renderBlock?: RenderBlock;
  /** The tighter spacing of a message; on by default. */
  compact?: boolean;
}

/** A fence whose info string is `mermaid` draws as a diagram. */
const isMermaid = (lang?: string) => /^mermaid$/i.test(lang?.trim() ?? '');

const HEADING_TAGS = ['h1', 'h2', 'h3', 'h4', 'h5', 'h6'] as const;

/**
 * Inline Markdown (code, bold, italic, strikethrough, links). `inert` draws links as plain text, for text
 * inside a control (an option button or checkbox), which must hold no other interactive element.
 */
export function InlineNodes(props: {
  nodes: InlineNode[];
  renderText?: RenderText;
  renderCode?: RenderCode;
  onNavigateDeepLink?: (target: DeepLinkTarget) => void;
  inert?: boolean;
  /** Inside a link: text and code draw no further links. */
  inLink?: boolean;
}) {
  return (
    <For each={props.nodes}>
      {(node) => (
        <Switch>
          <Match when={node.type === 'text' && node}>
            {(n) => (
              <>
                {props.renderText
                  ? props.inLink
                    ? props.renderText(n().value, { inLink: true })
                    : props.renderText(n().value)
                  : n().value}
              </>
            )}
          </Match>
          <Match when={node.type === 'break'}>
            <br />
          </Match>
          <Match when={node.type === 'code' && node}>
            {(n) => (props.renderCode && !props.inert && !props.inLink ? props.renderCode(n().value) : <code>{n().value}</code>)}
          </Match>
          <Match when={node.type === 'strong' && node}>
            {(n) => (
              <strong>
                <InlineNodes nodes={n().children} renderText={props.renderText} onNavigateDeepLink={props.onNavigateDeepLink} renderCode={props.renderCode} inert={props.inert} inLink={props.inLink} />
              </strong>
            )}
          </Match>
          <Match when={node.type === 'em' && node}>
            {(n) => (
              <em>
                <InlineNodes nodes={n().children} renderText={props.renderText} onNavigateDeepLink={props.onNavigateDeepLink} renderCode={props.renderCode} inert={props.inert} inLink={props.inLink} />
              </em>
            )}
          </Match>
          <Match when={node.type === 'strike' && node}>
            {(n) => (
              <del>
                <InlineNodes nodes={n().children} renderText={props.renderText} onNavigateDeepLink={props.onNavigateDeepLink} renderCode={props.renderCode} inert={props.inert} inLink={props.inLink} />
              </del>
            )}
          </Match>
          <Match when={node.type === 'link' && props.inert && node}>
            {(n) => (
              <span class="sf-md-inert-link">
                <InlineNodes nodes={n().children} renderText={props.renderText} inert inLink />
              </span>
            )}
          </Match>
          <Match when={node.type === 'link' && node}>
            {(n) => {
              const target = () => (props.onNavigateDeepLink ? parseInAppPermalink(n().href) : null);
              return (
                <Show
                  when={target()}
                  fallback={
                    <a
                      href={n().href}
                      target="_blank"
                      rel="noopener noreferrer"
                    >
                      <InlineNodes
                        inLink
                        nodes={n().children}
                        renderText={props.renderText}
                        onNavigateDeepLink={props.onNavigateDeepLink}
                      />
                    </a>
                  }
                >
                  <a
                    href={n().href}
                    // Native, as in 1.x: a non-Solid ancestor's listener sees the click after this one.
                    ref={domEvent('click', (e) => {
                      const dest = target();
                      if (!dest || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey || e.button !== 0) {
                        return;
                      }
                      e.preventDefault();
                      props.onNavigateDeepLink?.(dest);
                    })}
                  >
                    <InlineNodes
                      inLink
                      nodes={n().children}
                      renderText={props.renderText}
                      onNavigateDeepLink={props.onNavigateDeepLink}
                    />
                  </a>
                </Show>
              );
            }}
          </Match>
        </Switch>
      )}
    </For>
  );
}

function ListItems(props: {
  items: ListItemNode[];
  renderText?: RenderText;
  renderCode?: RenderCode;
  onNavigateDeepLink?: (target: DeepLinkTarget) => void;
}) {
  return (
    <For each={props.items}>
      {(item) => (
        <li class={item.checked != null ? 'void-md__task-item' : undefined}>
          {item.checked != null && (
            <void-checkbox
              class="void-md__task-check"
              size="sm"
              checked={item.checked || undefined}
              disabled
              aria-label={item.checked ? 'Completed task' : 'Incomplete task'}
            />
          )}
          <InlineNodes nodes={item.children} renderText={props.renderText} onNavigateDeepLink={props.onNavigateDeepLink} renderCode={props.renderCode} />
          {item.sublists && (
            <BlockList blocks={item.sublists} renderText={props.renderText} onNavigateDeepLink={props.onNavigateDeepLink} renderCode={props.renderCode} />
          )}
        </li>
      )}
    </For>
  );
}

function BlockList(props: {
  blocks: readonly BlockNode[];
  renderText?: RenderText;
  renderCode?: RenderCode;
  onNavigateDeepLink?: (target: DeepLinkTarget) => void;
  renderBlock?: RenderBlock;
}) {
  return (
    <For each={props.blocks}>
      {(block) => (
        <Switch>
          <Match when={props.renderBlock?.(block)}>{(draw) => draw()()}</Match>
          <Match when={block.type === 'paragraph' && block}>
            {(b) => (
              <p>
                <InlineNodes nodes={b().children} renderText={props.renderText} onNavigateDeepLink={props.onNavigateDeepLink} renderCode={props.renderCode} />
              </p>
            )}
          </Match>
          <Match when={block.type === 'heading' && block}>
            {(b) => (
              <Dynamic component={HEADING_TAGS[b().level - 1]}>
                <InlineNodes nodes={b().children} renderText={props.renderText} onNavigateDeepLink={props.onNavigateDeepLink} renderCode={props.renderCode} />
              </Dynamic>
            )}
          </Match>
          <Match when={block.type === 'code_block' && block}>
            {(b) => (
              <Switch fallback={<CodeBlock code={b().code} language={b().lang} />}>
                <Match when={isMermaid(b().lang)}>
                  <MermaidBlock code={b().code} />
                </Match>
                <Match when={isDiff(b().lang)}>
                  <DiffBlock code={b().code} language={b().lang} />
                </Match>
              </Switch>
            )}
          </Match>
          <Match when={block.type === 'blockquote' && block}>
            {(b) => (
              <blockquote>
                <BlockList blocks={b().children} renderText={props.renderText} onNavigateDeepLink={props.onNavigateDeepLink} renderCode={props.renderCode} />
              </blockquote>
            )}
          </Match>
          <Match when={block.type === 'list' && block}>
            {(b) => (
              <Show
                when={b().ordered}
                fallback={
                  <ul>
                    <ListItems items={b().items} renderText={props.renderText} onNavigateDeepLink={props.onNavigateDeepLink} renderCode={props.renderCode} />
                  </ul>
                }
              >
                <ol start={b().start}>
                  <ListItems items={b().items} renderText={props.renderText} onNavigateDeepLink={props.onNavigateDeepLink} renderCode={props.renderCode} />
                </ol>
              </Show>
            )}
          </Match>
          <Match when={block.type === 'table' && block}>
            {(b) => (
              <void-table class="void-md__table" bordered compact scrollable aria-label="Formatted table">
                <table>
                  <thead>
                    <tr>
                      <For each={b().headers}>
                        {(cell, idx) => {
                          const align = () => b().alignments[idx()];
                          return (
                            <th
                              data-align={align() === 'right' ? 'end' : undefined}
                              style={align() ? { 'text-align': align()! } : undefined}
                            >
                              <InlineNodes nodes={cell} renderText={props.renderText} onNavigateDeepLink={props.onNavigateDeepLink} renderCode={props.renderCode} />
                            </th>
                          );
                        }}
                      </For>
                    </tr>
                  </thead>
                  <tbody>
                    <For each={b().rows}>
                      {(row) => (
                        <tr>
                          <For each={row}>
                            {(cell, idx) => {
                              const align = () => b().alignments[idx()];
                              return (
                                <td
                                  style={align() ? { 'text-align': align()! } : undefined}
                                >
                                  <InlineNodes nodes={cell} renderText={props.renderText} onNavigateDeepLink={props.onNavigateDeepLink} renderCode={props.renderCode} />
                                </td>
                              );
                            }}
                          </For>
                        </tr>
                      )}
                    </For>
                  </tbody>
                </table>
              </void-table>
            )}
          </Match>
          <Match when={block.type === 'hr'}>
            <void-divider class="void-md__hr" />
          </Match>
        </Switch>
      )}
    </For>
  );
}

/** Generic Voidable-styled GFM Markdown content renderer. */
export function MarkdownContent(props: MarkdownContentProps) {
  // The string and the function first: a replaced message row with the same body must not re-parse, which would remount
  // every block (and close an open mention or author hover card).
  const content = createMemo(() => props.content);
  const literal = createMemo(() => props.literal);
  const blocks = createMemo(() => {
    const parsed = parseMarkdown(content());
    const toLiteral = literal();
    return toLiteral ? mapLiterals(parsed, toLiteral) : parsed;
  });
  // compact is set once, as an attribute: void-prose is plain CSS, with no property to set.
  const plain = (el: HTMLElement) => props.compact === false && el.removeAttribute('compact');
  return (
    <void-prose compact width="full" class={props.class} ref={plain}>
      <BlockList blocks={blocks()} renderBlock={props.renderBlock} renderText={props.renderText} onNavigateDeepLink={props.onNavigateDeepLink} renderCode={props.renderCode} />
    </void-prose>
  );
}
