// SPDX-License-Identifier: Apache-2.0
// The pointer is on a trigger before its tooltip or card is put around it. WebKit sends no event for that afterwards.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createSignal, flush } from 'solid-js';
import { render } from '@solidjs/web';
import '@voidable/ui';
import { LazyTooltip } from '../../src/components/lazy-tooltip';
import { UserHoverCard } from '../../src/components/user-card';

const KINDS = {
  'void-tooltip': (ready: () => boolean) => (
    <LazyTooltip ready={ready()} text="Full time">
      <time tabindex={0}>9:00</time>
    </LazyTooltip>
  ),
  'void-hover-card': (ready: () => boolean) => (
    <UserHoverCard ready={ready()} username="bob" trigger={() => <time tabindex={0}>bob</time>} />
  ),
};

function pointer(el: Element, type: string, pointerType: string) {
  const event = new MouseEvent(type, { bubbles: true });
  Object.defineProperty(event, 'pointerType', { value: pointerType });
  el.dispatchEvent(event);
}

describe.each(Object.entries(KINDS))('a hover that began before %s was mounted', (tag, view) => {
  let el: HTMLElement;
  let dispose: () => void;
  let mount: () => void;
  const trigger = () => el.querySelector('time')!;
  const isOpen = () => (el.querySelector(tag) as (HTMLElement & { open: boolean }) | null)?.open;

  beforeEach(() => {
    vi.useFakeTimers();
    el = document.createElement('div');
    document.body.append(el);
    const [ready, setReady] = createSignal(false);
    dispose = render(() => view(ready), el);
    mount = () => {
      setReady(true);
      flush();
    };
    expect(el.querySelector(tag)).toBeNull();
  });
  afterEach(() => {
    dispose();
    el.remove();
    vi.useRealTimers();
  });

  it('opens it without another pointer event', async () => {
    const before = trigger();
    pointer(before, 'pointerover', 'mouse');
    mount();
    await vi.advanceTimersByTimeAsync(400);
    expect(trigger()).toBe(before);
    expect(isOpen()).toBe(true);
  });

  it('closes it again when the pointer goes elsewhere, without a mouseout', async () => {
    pointer(trigger(), 'pointerover', 'mouse');
    mount();
    await vi.advanceTimersByTimeAsync(400);
    expect(isOpen()).toBe(true);
    pointer(document.body, 'pointermove', 'mouse');
    await vi.advanceTimersByTimeAsync(400);
    expect(isOpen()).toBe(false);
  });

  it('stays open while the pointer moves on it', async () => {
    pointer(trigger(), 'pointerover', 'mouse');
    mount();
    pointer(trigger(), 'pointermove', 'mouse');
    await vi.advanceTimersByTimeAsync(800);
    expect(isOpen()).toBe(true);
  });

  it.each([
    ['the pointer has left', ['pointerover', 'pointerout'], 'mouse'],
    ['the pointer was elsewhere', [], 'mouse'],
    ['it is a finger', ['pointerover'], 'touch'],
  ])('stays closed when %s', async (_, events, pointerType) => {
    for (const type of events) pointer(trigger(), type, pointerType);
    mount();
    await vi.advanceTimersByTimeAsync(400);
    expect(isOpen()).toBe(false);
  });
});
