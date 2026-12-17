// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, vi, beforeAll, afterEach } from 'vitest';
import { render } from '@solidjs/web';
import '@voidable/ui';
import type { Channel, User } from '@workfort/sharkfin-client';
import { InputBar } from '../../src/components/input-bar';

const disposers: Array<() => void> = [];

function renderInto(component: () => any) {
  const container = document.createElement('div');
  document.body.appendChild(container);
  disposers.push(() => {
    container.remove();
  });
  disposers.push(render(component, container));
  return container;
}

async function flush(el: any) {
  await el?.updateComplete;
  await Promise.resolve();
  await el?.updateComplete;
}

async function typeIntoCompose(compose: any, value: string, cursor = value.length) {
  await flush(compose);
  const textarea = compose.querySelector('textarea') as HTMLTextAreaElement;
  expect(textarea).toBeTruthy();
  textarea.focus();
  textarea.value = value;
  textarea.setSelectionRange(cursor, cursor);
  textarea.dispatchEvent(new InputEvent('input', { bubbles: true, data: value.slice(-1) }));
  await flush(compose);
  return textarea;
}

describe('InputBar with real @voidable/ui custom elements', () => {
  beforeAll(() => {
    if (!HTMLElement.prototype.showPopover) {
      HTMLElement.prototype.showPopover = function () {};
    }
    if (!HTMLElement.prototype.hidePopover) {
      HTMLElement.prototype.hidePopover = function () {};
    }
    if (!HTMLElement.prototype.scrollIntoView) {
      HTMLElement.prototype.scrollIntoView = function () {};
    }
    if (!globalThis.ResizeObserver) {
      globalThis.ResizeObserver = class ResizeObserver {
        observe() {}
        unobserve() {}
        disconnect() {}
      } as any;
    }
  });

  afterEach(() => {
    while (disposers.length > 0) {
      disposers.pop()?.();
    }
  });

  const users: User[] = [
    { username: 'alice', online: true, type: 'user' },
    { username: 'bob', online: true, type: 'user' },
  ];
  const channels: Channel[] = [
    { name: 'general', type: 'public' } as Channel,
    { name: 'sharkfin', type: 'public' } as Channel,
  ];

  it('completes @mention with Tab when VoidComposeInput fires void-close(select) before void-select', async () => {
    const onSend = vi.fn();
    const el = renderInto(() => (
      <InputBar channel="general" onSend={onSend} users={users} channels={channels} />
    ));
    const compose = el.querySelector('void-compose-input') as any;
    const textarea = await typeIntoCompose(compose, '@a');

    expect(compose.open).toBe(true);
    const options = compose.querySelectorAll('void-compose-input-suggestions void-option');
    expect(options).toHaveLength(2);

    textarea.dispatchEvent(new KeyboardEvent('keydown', { key: 'Tab', bubbles: true, cancelable: true }));
    await flush(compose);

    expect(onSend).not.toHaveBeenCalled();
    expect(compose.value).toBe('@alice ');
    expect(textarea.value).toBe('@alice ');
    expect(compose.open).toBe(false);
    expect(compose.hasAttribute('open')).toBe(false);
  });

  it('navigates with ArrowDown and completes with Enter without submitting', async () => {
    const onSend = vi.fn();
    const el = renderInto(() => (
      <InputBar channel="general" onSend={onSend} users={users} channels={channels} />
    ));
    const compose = el.querySelector('void-compose-input') as any;
    const textarea = await typeIntoCompose(compose, '@');

    textarea.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowDown', bubbles: true, cancelable: true }));
    await flush(compose);
    textarea.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true }));
    await flush(compose);

    expect(onSend).not.toHaveBeenCalled();
    expect(compose.value).toBe('@bob ');
    expect(compose.open).toBe(false);
    expect(compose.hasAttribute('open')).toBe(false);
  });

  it('completes #channel with Tab after an @mention', async () => {
    const onSend = vi.fn();
    const el = renderInto(() => (
      <InputBar channel="general" onSend={onSend} users={users} channels={channels} />
    ));
    const compose = el.querySelector('void-compose-input') as any;
    const textarea = await typeIntoCompose(compose, '@alice #g');

    expect(compose.open).toBe(true);
    textarea.dispatchEvent(new KeyboardEvent('keydown', { key: 'Tab', bubbles: true, cancelable: true }));
    await flush(compose);

    expect(onSend).not.toHaveBeenCalled();
    expect(compose.value).toBe('@alice #general ');
    expect(compose.open).toBe(false);
    expect(compose.hasAttribute('open')).toBe(false);
  });

  it('completes option on mousedown and dismisses on Escape', async () => {
    const onSend = vi.fn();
    const el = renderInto(() => (
      <InputBar channel="general" onSend={onSend} users={users} channels={channels} />
    ));
    const compose = el.querySelector('void-compose-input') as any;
    const textarea = await typeIntoCompose(compose, '@b');

    const bobOption = compose.querySelector('void-compose-input-suggestions void-option[value="bob"]') as HTMLElement;
    expect(bobOption).toBeTruthy();
    bobOption.dispatchEvent(new MouseEvent('mousedown', { bubbles: true, cancelable: true }));
    await flush(compose);

    expect(onSend).not.toHaveBeenCalled();
    expect(compose.value).toBe('@bob ');
    expect(compose.open).toBe(false);
    expect(compose.hasAttribute('open')).toBe(false);

    // Escape dismisses, and continuing to type a different query re-opens.
    await typeIntoCompose(compose, '@bob @a');
    expect(compose.open).toBe(true);
    textarea.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }));
    await flush(compose);
    expect(compose.open).toBe(false);
    expect(compose.hasAttribute('open')).toBe(false);
  });
});
