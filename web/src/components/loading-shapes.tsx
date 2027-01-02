// SPDX-License-Identifier: Apache-2.0
/**
 * Grey shapes where Chat's sidebar, messages and message box will be. Scope draws the same ones
 * while Chat's code loads (`web/shell/src/components/chat-shapes.tsx` there), so that nobody sees
 * Chat take over: change them here and there together. They are no `void-skeleton`, which is almost
 * invisible on a black page.
 */
import { For, Show, createSignal, onCleanup, onSettled } from 'solid-js';
import { voidEvents } from '../lib/void-events';

/** How long Chat may load before it says that it is still at it. */
const SLOW_AFTER_MS = 5_000;
const SLOW_TEXT = 'Still loading. This can take a moment on a slow connection.';

/** Widths of each message's name and text. A text is never wider than its column. */
const MESSAGES: readonly (readonly [name: number, text: number])[] = [
  [86, 537], [43, 182], [78, 356], [78, 458], [43, 364], [86, 135], [86, 316],
];
const PAGES = [111, 102, 84];
const CHANNELS = [93, 165, 102, 84, 102];
const FOOTER = [75, 93];

/** All shapes pulse together, also with those shown before them: each counts from the start of the page. */
function pulseTogether(): (el: HTMLElement) => void {
  let root: HTMLElement | undefined;
  onSettled(() => {
    for (const animation of root?.getAnimations?.({ subtree: true }) ?? []) animation.startTime = 0;
  });
  return (el) => {
    root = el;
  };
}

function Bar(props: { width: number }) {
  return <div class="sf-shapes__shape" style={{ height: '12px', 'max-width': '100%', width: `${props.width}px` }} />;
}

function Buttons() {
  return (
    <div class="sf-shapes__buttons">
      <span><div class="sf-shapes__shape" style={{ width: '16px', height: '16px' }} /></span>
      <span><div class="sf-shapes__shape" style={{ width: '16px', height: '16px' }} /></span>
    </div>
  );
}

function Rows(props: { widths: readonly number[] }) {
  return (
    <For each={props.widths}>
      {(width) => (
        <div class="sf-shapes__row">
          <div class="sf-shapes__shape" style={{ width: '15px', height: '15px' }} />
          <Bar width={width} />
        </div>
      )}
    </For>
  );
}

/** A conversation's messages, the newest at the bottom. */
export function MessageShapes() {
  return (
    <div class="sf-shapes__messages" aria-hidden="true" ref={pulseTogether()}>
      <For each={MESSAGES}>
        {([name, text]) => (
          <div class="sf-shapes__message">
            <div class="sf-shapes__shape sf-shapes__avatar" />
            <div class="sf-shapes__body">
              <div class="sf-shapes__name"><Bar width={name} /><Bar width={54} /></div>
              <div class="sf-shapes__text"><Bar width={text} /></div>
            </div>
          </div>
        )}
      </For>
    </div>
  );
}

/** The whole page: the channel's name, messages and the message box. */
export function ChatShapes() {
  return (
    <div class="sf-shapes" aria-hidden="true" ref={pulseTogether()}>
      <div class="sf-shapes__header">
        <Bar width={84} />
        <Buttons />
      </div>
      <void-divider />
      <MessageShapes />
      <div class="sf-shapes__composer"><div /></div>
    </div>
  );
}

export function SidebarShapes() {
  return (
    <div class="sf-sidebar-shapes" aria-hidden="true" ref={pulseTogether()}>
      <Buttons />
      <div class="sf-sidebar-shapes__filter" />
      <div class="sf-sidebar-shapes__pages"><Rows widths={PAGES} /></div>
      <div class="sf-sidebar-shapes__tabs">
        <div><Bar width={70} /></div>
        <div><Bar width={36} /></div>
      </div>
      <div class="sf-sidebar-shapes__channels"><Rows widths={CHANNELS} /></div>
      <div class="sf-sidebar-shapes__footer"><Rows widths={FOOTER} /></div>
    </div>
  );
}

/** Tells screen readers that Chat loads and, after a while, offers a reload on top of the shapes. */
export function LoadingNotice() {
  const [slow, setSlow] = createSignal(false);
  const timer = setTimeout(() => setSlow(true), SLOW_AFTER_MS);
  onCleanup(() => clearTimeout(timer));
  return (
    <div class="sf-loading-notice">
      {/* Read out as one: the box's own text is hidden from screen readers. */}
      <div class="sf-visually-hidden" role="status">
        <p>Loading Chat</p>
        <Show when={slow()}><p>{SLOW_TEXT}</p></Show>
      </div>
      <Show when={slow()}>
        <void-card variant="elevated" padding="md">
          <void-card-body>
            <p aria-hidden="true">{SLOW_TEXT}</p>
            <void-button
              variant="outline"
              size="lg"
              ref={voidEvents('void-button', { 'void-click': () => window.location.reload() })}
            >
              Reload
            </void-button>
          </void-card-body>
        </void-card>
      </Show>
    </div>
  );
}
