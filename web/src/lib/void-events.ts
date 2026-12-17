// SPDX-License-Identifier: Apache-2.0
import { getOwner, onCleanup } from 'solid-js';
import type { VoidElementEvents, VoidElementTagNameMap } from '@voidable/ui/types/elements';

type VoidTag = keyof VoidElementEvents & keyof VoidElementTagNameMap;

/** Handlers for the custom events a Voidable element emits, keyed by event name. */
export type VoidEventHandlers<T extends VoidTag> = {
  [K in keyof VoidElementEvents[T]]?: (event: VoidElementEvents[T][K]) => void;
};

/**
 * Returns a ref callback that attaches typed listeners for a Voidable element's custom
 * events (Solid 2 has no `on:` namespace). Listeners are removed when the owning
 * component is disposed:
 *
 *   <void-button ref={voidEvents('void-button', { 'void-click': save })}>Save</void-button>
 *
 * Handlers are read when the event fires, so a handler map may close over reactive state.
 */
export function voidEvents<T extends VoidTag>(
  _tag: T,
  handlers: VoidEventHandlers<T>,
): (el: VoidElementTagNameMap[T]) => void {
  const attached: Array<[Element, string, EventListener]> = [];
  if (getOwner()) {
    onCleanup(() => {
      for (const [el, type, listener] of attached) el.removeEventListener(type, listener);
      attached.length = 0;
    });
  }
  return (el) => {
    for (const type of Object.keys(handlers) as Array<keyof VoidEventHandlers<T> & string>) {
      const listener: EventListener = (event) => {
        (handlers[type] as ((e: Event) => void) | undefined)?.(event);
      };
      el.addEventListener(type, listener);
      attached.push([el, type, listener]);
    }
  };
}

/**
 * Returns a ref callback that attaches a native DOM listener (with options such as
 * `capture` or `passive`) and removes it when the owning component is disposed.
 */
export function domEvent<K extends keyof HTMLElementEventMap>(
  type: K,
  handler: (event: HTMLElementEventMap[K]) => void,
  options?: AddEventListenerOptions,
): (el: HTMLElement) => void {
  const attached: HTMLElement[] = [];
  const listener = (event: Event) => handler(event as HTMLElementEventMap[K]);
  if (getOwner()) {
    onCleanup(() => {
      for (const el of attached) el.removeEventListener(type, listener, options);
      attached.length = 0;
    });
  }
  return (el) => {
    el.addEventListener(type, listener, options);
    attached.push(el);
  };
}
