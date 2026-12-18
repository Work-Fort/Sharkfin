// SPDX-License-Identifier: Apache-2.0
// The composer's caret stays where the writer put it: live updates never move it to the end, and a
// host remount onto the same channel and draft puts it back (#sharkfin#1571).
import { describe, it, expect, beforeAll, afterEach } from 'vitest';
import { render } from '@solidjs/web';
import { createSignal } from 'solid-js';
import '@voidable/ui';
import type { Channel, Handle, User } from '@workfort/sharkfin-client';
import { InputBar } from '../../src/components/input-bar';
import { clearDraft } from '../../src/lib/drafts';
import { resetCaretMemory } from '../../src/lib/caret-memory';

const disposers: Array<() => void> = [];

function mountInto(component: () => any): { el: HTMLElement; dispose: () => void } {
  const el = document.createElement('div');
  document.body.appendChild(el);
  const disposeRender = render(component, el);
  let disposed = false;
  const dispose = () => {
    if (disposed) return;
    disposed = true;
    disposeRender();
    el.remove();
  };
  disposers.push(dispose);
  return { el, dispose };
}

const frame = () => new Promise((r) => setTimeout(r, 20));

async function settle(compose: any) {
  await compose?.updateComplete;
  await Promise.resolve();
  await compose?.updateComplete;
  await frame();
  await frame();
}

const textareaOf = (el: HTMLElement) => el.querySelector('void-compose-input textarea') as HTMLTextAreaElement;

/** Types a draft and puts the caret at `caret`, as a click in the middle of the text would. */
async function typeAndPlaceCaret(el: HTMLElement, text: string, caret: number) {
  const compose = el.querySelector('void-compose-input') as any;
  await settle(compose);
  const ta = textareaOf(el);
  ta.focus();
  ta.value = text;
  ta.dispatchEvent(new InputEvent('input', { bubbles: true, data: text.slice(-1) }));
  await settle(compose);
  ta.setSelectionRange(caret, caret);
  ta.dispatchEvent(new PointerEvent('pointerup', { bubbles: true }));
  ta.dispatchEvent(new KeyboardEvent('keyup', { bubbles: true, key: 'ArrowLeft' }));
  await settle(compose);
  return ta;
}

/** Types `ch` at the caret, as the browser does. */
function typeAtCaret(ta: HTMLTextAreaElement, ch: string) {
  const start = ta.selectionStart;
  const end = ta.selectionEnd;
  ta.setRangeText(ch, start, end, 'end');
  ta.dispatchEvent(new InputEvent('input', { bubbles: true, data: ch }));
}

describe('InputBar caret (#sharkfin#1571)', () => {
  beforeAll(() => {
    if (!HTMLElement.prototype.showPopover) HTMLElement.prototype.showPopover = function () {};
    if (!HTMLElement.prototype.hidePopover) HTMLElement.prototype.hidePopover = function () {};
    if (!HTMLElement.prototype.scrollIntoView) HTMLElement.prototype.scrollIntoView = function () {};
    if (!globalThis.ResizeObserver) {
      globalThis.ResizeObserver = class {
        observe() {}
        unobserve() {}
        disconnect() {}
      } as any;
    }
  });

  afterEach(() => {
    while (disposers.length > 0) disposers.pop()?.();
    clearDraft('general');
    clearDraft('sharkfin');
    resetCaretMemory();
  });

  const draft = 'hello brave new world';

  it('keeps a mid-text caret across live updates of users, handles, channels and the channel itself', async () => {
    const [users, setUsers] = createSignal<User[]>([{ username: 'alice', online: true, type: 'user' }]);
    const [handles, setHandles] = createSignal<Handle[]>([]);
    const [channels, setChannels] = createSignal<Channel[]>([{ name: 'general' } as Channel]);
    const [channel, setChannel] = createSignal('general');
    const [focusTrigger] = createSignal(0);
    const { el } = mountInto(() => (
      <InputBar
        channel={channel()}
        displayTarget={`#${channel()}`}
        focusTrigger={focusTrigger()}
        onSend={() => {}}
        users={users()}
        handles={handles()}
        channels={channels()}
      />
    ));
    const ta = await typeAndPlaceCaret(el, draft, 5);
    const compose = el.querySelector('void-compose-input') as any;

    // What a message.new, a presence or unread change and refreshAll() hand the composer: equal data, new objects.
    setUsers([{ username: 'alice', online: false, type: 'user' }, { username: 'bob', online: true, type: 'user' }]);
    setHandles([]);
    setChannels([{ name: 'general' } as Channel, { name: 'sharkfin' } as Channel]);
    setChannel('general');
    await settle(compose);

    expect(ta.isConnected).toBe(true);
    expect(textareaOf(el)).toBe(ta);
    expect(ta.value).toBe(draft);
    expect([ta.selectionStart, ta.selectionEnd]).toEqual([5, 5]);
    typeAtCaret(ta, ',');
    await settle(compose);
    expect(ta.value).toBe('hello, brave new world');
    expect([ta.selectionStart, ta.selectionEnd]).toEqual([6, 6]);
  });

  it('puts a mid-text caret back when the host remounts the composer on the same channel and draft', async () => {
    const first = mountInto(() => <InputBar channel="general" onSend={() => {}} />);
    await typeAndPlaceCaret(first.el, draft, 5);
    first.dispose();

    const second = mountInto(() => <InputBar channel="general" onSend={() => {}} />);
    const compose = second.el.querySelector('void-compose-input') as any;
    await settle(compose);
    const ta = textareaOf(second.el);
    expect(ta.value).toBe(draft);
    expect([ta.selectionStart, ta.selectionEnd]).toEqual([5, 5]);
  });

  it('puts a selected range back after a remount', async () => {
    const first = mountInto(() => <InputBar channel="general" onSend={() => {}} />);
    const ta1 = await typeAndPlaceCaret(first.el, draft, 6);
    ta1.setSelectionRange(6, 11);
    ta1.dispatchEvent(new KeyboardEvent('keyup', { bubbles: true, key: 'Shift' }));
    await settle(first.el.querySelector('void-compose-input'));
    first.dispose();

    const second = mountInto(() => <InputBar channel="general" onSend={() => {}} />);
    await settle(second.el.querySelector('void-compose-input'));
    const ta = textareaOf(second.el);
    expect([ta.selectionStart, ta.selectionEnd]).toEqual([6, 11]);
  });

  it('forgets the caret on a channel switch', async () => {
    const [channel, setChannel] = createSignal('general');
    const first = mountInto(() => <InputBar channel={channel()} onSend={() => {}} />);
    await typeAndPlaceCaret(first.el, draft, 5);
    setChannel('sharkfin');
    await settle(first.el.querySelector('void-compose-input'));
    setChannel('general');
    await settle(first.el.querySelector('void-compose-input'));
    first.dispose();

    const second = mountInto(() => <InputBar channel="general" onSend={() => {}} />);
    await settle(second.el.querySelector('void-compose-input'));
    const ta = textareaOf(second.el);
    expect(ta.value).toBe(draft);
    expect(ta.selectionStart).toBe(draft.length);
  });

  it('does not restore a caret recorded for a different draft', async () => {
    const first = mountInto(() => <InputBar channel="general" onSend={() => {}} />);
    await typeAndPlaceCaret(first.el, draft, 5);
    first.dispose();
    // The draft changed elsewhere (another tab, a restored failed send).
    clearDraft('general');

    const second = mountInto(() => <InputBar channel="general" onSend={() => {}} />);
    await settle(second.el.querySelector('void-compose-input'));
    expect(textareaOf(second.el).value).toBe('');
  });

  it('resetCaretMemory() forgets the caret', async () => {
    const first = mountInto(() => <InputBar channel="general" onSend={() => {}} />);
    await typeAndPlaceCaret(first.el, draft, 5);
    first.dispose();
    resetCaretMemory();

    const second = mountInto(() => <InputBar channel="general" onSend={() => {}} />);
    await settle(second.el.querySelector('void-compose-input'));
    const ta = textareaOf(second.el);
    expect(ta.value).toBe(draft);
    expect(ta.selectionStart).toBe(draft.length);
  });
});
