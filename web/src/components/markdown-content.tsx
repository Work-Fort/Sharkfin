// SPDX-License-Identifier: Apache-2.0
import { For, Match, Switch, createMemo, type JSX } from 'solid-js';
import { Dynamic } from 'solid-js/web';
import {
  parseMarkdown,
  type BlockNode,
  type InlineNode,
  type ListItemNode,
} from '../lib/markdown';
import { parseInAppPermalink, type DeepLinkTarget } from '../lib/deeplink';
import { CodeBlock } from './code-block';

export interface MarkdownContentProps {
  content: string;
  renderText?: (text: string) => JSX.Element;
  onNavigateDeepLink?: (target: DeepLinkTarget) => void;
  class?: string;
}

const HEADING_TAGS = ['h1', 'h2', 'h3', 'h4', 'h5', 'h6'] as const;

function InlineNodes(props: {
  nodes: InlineNode[];
  renderText?: (text: string) => JSX.Element;
  onNavigateDeepLink?: (target: DeepLinkTarget) => void;
}) {
  return (
    <For each={props.nodes}>
      {(node) => (
        <Switch>
          <Match when={node.type === 'text' && node}>
            {(n) => (props.renderText ? props.renderText(n().value) : n().value)}
          </Match>
          <Match when={node.type === 'break'}>
            <br />
          </Match>
          <Match when={node.type === 'code' && node}>
            {(n) => <code class="void-md__code">{n().value}</code>}
          </Match>
          <Match when={node.type === 'strong' && node}>
            {(n) => (
              <strong>
                <InlineNodes nodes={n().children} renderText={props.renderText} onNavigateDeepLink={props.onNavigateDeepLink} />
              </strong>
            )}
          </Match>
          <Match when={node.type === 'em' && node}>
            {(n) => (
              <em>
                <InlineNodes nodes={n().children} renderText={props.renderText} onNavigateDeepLink={props.onNavigateDeepLink} />
              </em>
            )}
          </Match>
          <Match when={node.type === 'strike' && node}>
            {(n) => (
              <del>
                <InlineNodes nodes={n().children} renderText={props.renderText} onNavigateDeepLink={props.onNavigateDeepLink} />
              </del>
            )}
          </Match>
          <Match when={node.type === 'link' && node}>
            {(n) => {
              const target = () => (props.onNavigateDeepLink ? parseInAppPermalink(n().href) : null);
              return target() ? (
                <a
                  class="void-md__link"
                  href={n().href}
                  on:click={(e) => {
                    const dest = target();
                    if (!dest || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey || e.button !== 0) {
                      return;
                    }
                    e.preventDefault();
                    props.onNavigateDeepLink!(dest);
                  }}
                >
                  <InlineNodes
                    nodes={n().children}
                    renderText={props.renderText}
                    onNavigateDeepLink={props.onNavigateDeepLink}
                  />
                </a>
              ) : (
                <a
                  class="void-md__link"
                  href={n().href}
                  target="_blank"
                  rel="noopener noreferrer"
                >
                  <InlineNodes
                    nodes={n().children}
                    renderText={props.renderText}
                    onNavigateDeepLink={props.onNavigateDeepLink}
                  />
                </a>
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
  renderText?: (text: string) => JSX.Element;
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
          <span class="void-md__list-content">
            <InlineNodes nodes={item.children} renderText={props.renderText} onNavigateDeepLink={props.onNavigateDeepLink} />
            {item.sublists && (
              <BlockList blocks={item.sublists} renderText={props.renderText} onNavigateDeepLink={props.onNavigateDeepLink} />
            )}
          </span>
        </li>
      )}
    </For>
  );
}

function BlockList(props: {
  blocks: BlockNode[];
  renderText?: (text: string) => JSX.Element;
  onNavigateDeepLink?: (target: DeepLinkTarget) => void;
}) {
  return (
    <For each={props.blocks}>
      {(block) => (
        <Switch>
          <Match when={block.type === 'paragraph' && block}>
            {(b) => (
              <p class="void-md__p">
                <InlineNodes nodes={b().children} renderText={props.renderText} onNavigateDeepLink={props.onNavigateDeepLink} />
              </p>
            )}
          </Match>
          <Match when={block.type === 'heading' && block}>
            {(b) => (
              <Dynamic
                component={HEADING_TAGS[b().level - 1]}
                class={`void-md__heading void-md__heading--${b().level}`}
              >
                <InlineNodes nodes={b().children} renderText={props.renderText} onNavigateDeepLink={props.onNavigateDeepLink} />
              </Dynamic>
            )}
          </Match>
          <Match when={block.type === 'code_block' && block}>
            {(b) => <CodeBlock code={b().code} language={b().lang} />}
          </Match>
          <Match when={block.type === 'blockquote' && block}>
            {(b) => (
              <blockquote class="void-md__quote">
                <BlockList blocks={b().children} renderText={props.renderText} onNavigateDeepLink={props.onNavigateDeepLink} />
              </blockquote>
            )}
          </Match>
          <Match when={block.type === 'list' && block}>
            {(b) =>
              b().ordered ? (
                <ol class="void-md__list void-md__list--ordered" start={b().start}>
                  <ListItems items={b().items} renderText={props.renderText} onNavigateDeepLink={props.onNavigateDeepLink} />
                </ol>
              ) : (
                <ul class="void-md__list">
                  <ListItems items={b().items} renderText={props.renderText} onNavigateDeepLink={props.onNavigateDeepLink} />
                </ul>
              )
            }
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
                              <InlineNodes nodes={cell} renderText={props.renderText} onNavigateDeepLink={props.onNavigateDeepLink} />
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
                                  <InlineNodes nodes={cell} renderText={props.renderText} onNavigateDeepLink={props.onNavigateDeepLink} />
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
  const blocks = createMemo(() => parseMarkdown(props.content));
  return (
    <div class={props.class ? `void-md ${props.class}` : 'void-md'}>
      <BlockList blocks={blocks()} renderText={props.renderText} onNavigateDeepLink={props.onNavigateDeepLink} />
    </div>
  );
}
