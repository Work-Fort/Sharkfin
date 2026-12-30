// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, vi, beforeAll, afterEach } from 'vitest';
import { render } from '@solidjs/web';
import { createSignal, flush } from 'solid-js';
import '@voidable/ui';
import { QuickSwitcher } from '../../src/components/quick-switcher';

function renderInto(component: () => any) {
  const container = document.createElement('div');
  render(component, container);
  return container;
}

describe('QuickSwitcher', () => {
  const channels = [
    { name: 'general', public: true, member: true },
    { name: 'sharkfin', public: true, member: true },
    { name: 'infrastructure', public: true, member: true },
  ];
  const dms = [
    { channel: 'dm_alice_kazw', participants: ['alice', 'kazw'] },
  ];
  const unreads = [
    { channel: 'infrastructure', type: 'channel', unreadCount: 2, mentionCount: 1 },
  ];
  const users = [
    { username: 'alice', online: true, type: 'user', state: 'active' },
  ];

  it('prioritizes mentions/unread channels and filters across channels and DMs', () => {
    const onSelect = vi.fn();
    const onClose = vi.fn();
    const el = renderInto(() => (
      <QuickSwitcher
        open={true}
        channels={channels}
        dms={dms}
        unreads={unreads}
        users={users}
        activeChannel="general"
        currentUsername="kazw"
        onSelect={onSelect}
        onClose={onClose}
      />
    ));

    const listItems = () => Array.from(el.querySelectorAll('void-list-item'));
    expect(listItems()[0]?.textContent).toContain('infrastructure');

    const input = el.querySelector('void-input') as HTMLElement;
    input.dispatchEvent(new CustomEvent('void-input', { detail: { value: 'ali' }, bubbles: true }));
    expect(listItems()).toHaveLength(1);
    expect(listItems()[0]?.textContent).toContain('alice');

    listItems()[0].dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
    expect(onSelect).toHaveBeenCalledWith('dm_alice_kazw');
    expect(onClose).toHaveBeenCalledOnce();
  });

  it('shows a display name with the address and star, and matches both', () => {
    const onSelect = vi.fn();
    const el = renderInto(() => (
      <QuickSwitcher
        open={true}
        channels={[...channels, { name: 'tangledcubed', displayName: 'Tangled³', public: true, member: true, starred: true }]}
        dms={[]}
        unreads={[]}
        users={[]}
        activeChannel="general"
        currentUsername="kazw"
        onSelect={onSelect}
        onClose={() => {}}
      />
    ));
    const input = el.querySelector('void-input') as HTMLElement;
    for (const value of ['tangled³', 'cubed']) {
      input.dispatchEvent(new CustomEvent('void-input', { detail: { value }, bubbles: true }));
      const items = el.querySelectorAll('void-list-item');
      expect(items).toHaveLength(1);
      expect(items[0].querySelector('.sf-picker__name')?.textContent).toBe('Tangled³');
      expect(items[0].textContent).toContain('#tangledcubed');
      expect(items[0].querySelectorAll('svg.sf-star--on')).toHaveLength(1);
    }
    el.querySelector('void-list-item')!.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
    expect(onSelect).toHaveBeenCalledWith('tangledcubed');
  });

  it('supports keyboard ArrowDown and Enter selection', () => {
    const onSelect = vi.fn();
    const onClose = vi.fn();
    const el = renderInto(() => (
      <QuickSwitcher
        open={true}
        channels={channels}
        dms={dms}
        unreads={[]}
        users={users}
        activeChannel="general"
        currentUsername="kazw"
        onSelect={onSelect}
        onClose={onClose}
      />
    ));

    const stack = el.querySelector('void-stack') as HTMLElement;
    stack.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowDown', bubbles: true }));
    stack.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }));
    expect(onSelect).toHaveBeenCalledOnce();
    expect(onClose).toHaveBeenCalledOnce();
  });

  it('keeps the selection on the last row when the list shrinks below it', () => {
    const onSelect = vi.fn();
    const [list, setList] = createSignal(channels);
    const el = renderInto(() => (
      <QuickSwitcher
        open={true}
        channels={list()}
        dms={[]}
        unreads={[]}
        users={users}
        activeChannel="general"
        currentUsername="kazw"
        onSelect={onSelect}
        onClose={() => {}}
      />
    ));
    const stack = el.querySelector('void-stack') as HTMLElement;
    stack.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowDown', bubbles: true }));
    stack.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowDown', bubbles: true }));
    expect(el.querySelectorAll('void-list-item')[2].hasAttribute('selected')).toBe(true);

    setList(channels.filter((c) => c.name !== 'sharkfin'));
    flush();
    const rows = el.querySelectorAll('void-list-item');
    expect(rows).toHaveLength(2);
    expect(rows[1].hasAttribute('selected')).toBe(true);
    stack.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }));
    expect(onSelect).toHaveBeenCalledWith('infrastructure');
  });

  it('ranks mentions, starred, unread, joined, then unjoined when the query is empty', () => {
    const el = renderInto(() => (
      <QuickSwitcher
        open={true}
        channels={[
          { name: 'a-unjoined', public: true, member: false },
          { name: 'b-joined', public: true, member: true },
          { name: 'c-unread', public: true, member: true },
          { name: 'd-starred', public: true, member: true, starred: true },
          { name: 'e-mention', public: true, member: true },
        ]}
        dms={[]}
        unreads={[
          { channel: 'c-unread', type: 'channel', unreadCount: 1, mentionCount: 0 },
          { channel: 'e-mention', type: 'channel', unreadCount: 1, mentionCount: 1 },
        ]}
        users={[]}
        activeChannel="b-joined"
        currentUsername="kazw"
        onSelect={() => {}}
        onClose={() => {}}
      />
    ));
    const names = Array.from(el.querySelectorAll('.sf-picker__name')).map((n) => n.textContent);
    expect(names).toEqual(['e-mention', 'd-starred', 'c-unread', 'b-joined', 'a-unjoined']);
    const stars = el.querySelectorAll('.sf-star--on');
    expect(stars).toHaveLength(1);
    // The sidebar's drawn star, not a text glyph.
    expect(stars[0].tagName.toLowerCase()).toBe('svg');
    expect(stars[0].closest('void-list-item')!.textContent).not.toContain('★');
    expect(stars[0].getAttribute('aria-hidden')).toBe('true');
    expect(stars[0].hasAttribute('role')).toBe(false);
    const labels = Array.from(el.querySelectorAll('.sf-visually-hidden'));
    expect(labels.map((n) => n.textContent)).toEqual(['Starred']);
    expect(labels[0].closest('void-list-item')).toBe(stars[0].closest('void-list-item'));
  });

  it('moves the selected row with the arrow keys and wraps', () => {
    const el = renderInto(() => (
      <QuickSwitcher
        open={true}
        channels={channels}
        dms={[]}
        unreads={[]}
        users={[]}
        activeChannel="general"
        currentUsername="kazw"
        onSelect={() => {}}
        onClose={() => {}}
      />
    ));
    const stack = el.querySelector('void-stack') as HTMLElement;
    const press = (key: string) => stack.dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true }));
    // `selected` may be set as a property (upgraded element) or an attribute.
    const selected = () =>
      Array.from(el.querySelectorAll<HTMLElement & { selected?: boolean }>('void-list-item'))
        .filter((row) => row.selected ?? row.hasAttribute('selected'))
        .map((row) => row.querySelector('.sf-picker__name')?.textContent);

    expect(selected()).toEqual(['general']);
    press('ArrowDown');
    expect(selected()).toEqual(['infrastructure']);
    press('ArrowUp');
    press('ArrowUp');
    expect(selected()).toEqual(['sharkfin']);
  });

  it('opens a focused row once with Enter', async () => {
    const onSelect = vi.fn();
    const onClose = vi.fn();
    const el = renderInto(() => (
      <QuickSwitcher
        open={true}
        channels={channels}
        dms={[]}
        unreads={[]}
        users={[]}
        activeChannel="general"
        currentUsername="kazw"
        onSelect={onSelect}
        onClose={onClose}
      />
    ));
    document.body.append(el);
    try {
      const row = el.querySelectorAll<HTMLElement & { updateComplete: Promise<unknown> }>('void-list-item')[1];
      await row.updateComplete;
      expect(row.getAttribute('role')).toBe('button');
      row.dispatchEvent(new FocusEvent('focusin', { bubbles: true }));
      await row.updateComplete;
      expect(row.getAttribute('aria-current')).toBe('true');
      row.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true }));
      expect(onSelect.mock.calls).toEqual([['infrastructure']]);
      expect(onClose).toHaveBeenCalledTimes(1);
    } finally {
      el.remove();
    }
  });

  it('scrolls the selected row into view for arrow keys only', () => {
    const scrolled: Array<[string | null | undefined, unknown]> = [];
    const original = Element.prototype.scrollIntoView;
    Element.prototype.scrollIntoView = function (this: Element, options) {
      scrolled.push([this.querySelector('.sf-picker__name')?.textContent, options]);
    };
    try {
      const el = renderInto(() => (
        <QuickSwitcher
          open={true}
          channels={channels}
          dms={[]}
          unreads={[]}
          users={[]}
          activeChannel="general"
          currentUsername="kazw"
          onSelect={() => {}}
          onClose={() => {}}
        />
      ));
      const row = el.querySelectorAll('void-list-item')[1];
      row.dispatchEvent(new MouseEvent('mouseover', { bubbles: true }));
      row.dispatchEvent(new MouseEvent('mousemove', { bubbles: true }));
      expect(scrolled).toEqual([]);

      const stack = el.querySelector('void-stack') as HTMLElement;
      const press = (key: string) => stack.dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true }));
      press('ArrowDown');
      press('ArrowUp');
      press('ArrowUp');
      press('ArrowDown');
      const nearest = { block: 'nearest' };
      expect(scrolled).toEqual([
        ['infrastructure', nearest],
        ['general', nearest],
        ['sharkfin', nearest],
        ['general', nearest],
      ]);
    } finally {
      Element.prototype.scrollIntoView = original;
    }
  });

  describe('dialog chrome', () => {
    let cleanup: (() => void) | undefined;

    beforeAll(() => {
      // jsdom has no modal dialog support.
      HTMLDialogElement.prototype.showModal ??= function (this: HTMLDialogElement) { this.open = true; };
      HTMLDialogElement.prototype.close ??= function (this: HTMLDialogElement) { this.open = false; };
    });

    afterEach(() => {
      cleanup?.();
      cleanup = undefined;
    });

    async function mountOpen(onClose: () => void) {
      const container = document.createElement('div');
      document.body.appendChild(container);
      const dispose = render(() => (
        <QuickSwitcher
          open={true}
          channels={channels}
          dms={dms}
          unreads={unreads}
          users={users}
          activeChannel="general"
          currentUsername="kazw"
          onSelect={() => {}}
          onClose={onClose}
        />
      ), container);
      cleanup = () => { dispose(); container.remove(); };
      const dialog = container.querySelector('void-dialog') as HTMLElement & { updateComplete: Promise<unknown> };
      await dialog.updateComplete;
      return dialog;
    }

    it('has no list dividers and no redundant Close button', async () => {
      const dialog = await mountOpen(() => {});
      const list = dialog.querySelector('.sf-quick-switcher__list') as HTMLElement;
      expect(list).toBeTruthy();
      expect(list.hasAttribute('dividers')).toBe(false);
      expect(dialog.querySelector('void-dialog-actions')).toBeNull();
      expect(dialog.querySelector('void-button')).toBeNull();
    });

    it('closes from the × button', async () => {
      const onClose = vi.fn();
      const dialog = await mountOpen(onClose);
      (dialog.shadowRoot!.querySelector('button[part="close"]') as HTMLButtonElement).click();
      await dialog.updateComplete;
      expect(onClose).toHaveBeenCalledOnce();
    });

    it('closes on Escape', async () => {
      const onClose = vi.fn();
      const dialog = await mountOpen(onClose);
      dialog.querySelector('void-input')!.dispatchEvent(
        new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true, composed: true }),
      );
      await dialog.updateComplete;
      expect(onClose).toHaveBeenCalledOnce();
    });
  });
});
