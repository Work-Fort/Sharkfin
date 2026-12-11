// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, vi, afterEach } from 'vitest';
import { render } from 'solid-js/web';
import type { Channel, User } from '@workfort/sharkfin-client';
import { InputBar } from '../../src/components/input-bar';

const disposers: Array<() => void> = [];

function renderInto(component: () => any) {
  const container = document.createElement('div');
  disposers.push(render(component, container));
  return container;
}

describe('InputBar', () => {
  afterEach(() => {
    while (disposers.length > 0) {
      disposers.pop()?.();
    }
  });

  it('renders void-compose-input with placeholder', () => {
    const el = renderInto(() => <InputBar channel="general" onSend={() => {}} />);
    const compose = el.querySelector('void-compose-input') as any;
    expect(compose).toBeTruthy();
    expect(compose.placeholder ?? compose.getAttribute('placeholder')).toBe('Message #general');
  });

  it('wraps in sf-input div', () => {
    const el = renderInto(() => <InputBar channel="general" onSend={() => {}} />);
    expect(el.querySelector('.sf-input')).toBeTruthy();
    expect(el.querySelector('.sf-input void-compose-input')).toBeTruthy();
  });

  it('calls onSend when void-submit event fires', () => {
    const onSend = vi.fn();
    const el = renderInto(() => <InputBar channel="general" onSend={onSend} />);
    const compose = el.querySelector('void-compose-input') as HTMLElement;

    compose.dispatchEvent(new CustomEvent('void-submit', {
      bubbles: true,
      detail: { value: 'hello world' },
    }));

    expect(onSend).toHaveBeenCalledWith('hello world');
  });

  it('shows filtered @mention user list and completes on Enter or click without sending', () => {
    const onSend = vi.fn();
    const users: User[] = [
      { username: 'bob', online: true, type: 'user' },
      { username: 'alice', online: true, type: 'user' },
      { username: 'agent-ops', online: false, type: 'agent' },
    ];
    const el = renderInto(() => <InputBar channel="general" onSend={onSend} users={users} />);
    const compose = el.querySelector('void-compose-input') as HTMLElement & { value?: string };

    compose.value = 'hey @';
    compose.dispatchEvent(new CustomEvent('void-input', { bubbles: true, detail: { value: 'hey @' } }));
    expect(el.querySelector('.sf-autocomplete')).toBeTruthy();
    expect(el.querySelectorAll('.sf-autocomplete void-list-item')).toHaveLength(3);

    compose.value = 'hey @al';
    compose.dispatchEvent(new CustomEvent('void-input', { bubbles: true, detail: { value: 'hey @al' } }));
    const items = el.querySelectorAll('.sf-autocomplete void-list-item');
    expect(items).toHaveLength(1);
    expect(items[0].textContent).toContain('alice');

    // Pressing Enter completes @alice instead of submitting message.
    const sfInput = el.querySelector('.sf-input')!;
    sfInput.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true }));

    expect(onSend).not.toHaveBeenCalled();
    expect(compose.value).toBe('hey @alice ');
    expect(el.querySelector('.sf-autocomplete')).toBeFalsy();
  });

  it('shows filtered #channel list, navigates with ArrowDown, completes on Tab, and dismisses with Escape', () => {
    const onSend = vi.fn();
    const channels: Channel[] = [
      { name: 'general', public: true, member: true },
      { name: 'engineering', public: true, member: true },
      { name: 'alerts', public: true, member: false },
    ];
    const el = renderInto(() => <InputBar channel="general" onSend={onSend} channels={channels} />);
    const compose = el.querySelector('void-compose-input') as HTMLElement & { value?: string };
    const sfInput = el.querySelector('.sf-input')!;

    compose.value = 'see #';
    compose.dispatchEvent(new CustomEvent('void-input', { bubbles: true, detail: { value: 'see #' } }));
    expect(el.querySelectorAll('.sf-autocomplete void-list-item')).toHaveLength(3);

    // Filter down to engineering & general via 'en'
    compose.value = 'see #en';
    compose.dispatchEvent(new CustomEvent('void-input', { bubbles: true, detail: { value: 'see #en' } }));
    const filtered = el.querySelectorAll('.sf-autocomplete void-list-item');
    expect(filtered).toHaveLength(2);
    expect(filtered[0].textContent).toContain('engineering');
    expect(filtered[1].textContent).toContain('general');

    // ArrowDown highlights second item ('general'), Tab inserts it
    sfInput.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowDown', bubbles: true, cancelable: true }));
    sfInput.dispatchEvent(new KeyboardEvent('keydown', { key: 'Tab', bubbles: true, cancelable: true }));
    expect(compose.value).toBe('see #general ');
    expect(el.querySelector('.sf-autocomplete')).toBeFalsy();

    // Opening again and pressing Escape dismisses popup
    compose.value = 'see #general and #';
    compose.dispatchEvent(new CustomEvent('void-input', { bubbles: true, detail: { value: 'see #general and #' } }));
    expect(el.querySelector('.sf-autocomplete')).toBeTruthy();

    sfInput.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }));
    expect(el.querySelector('.sf-autocomplete')).toBeFalsy();
  });
});
