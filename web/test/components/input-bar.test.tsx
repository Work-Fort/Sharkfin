// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, vi } from 'vitest';
import { render } from 'solid-js/web';
import { InputBar } from '../../src/components/input-bar';

function renderInto(component: () => any) {
  const container = document.createElement('div');
  render(component, container);
  return container;
}

describe('InputBar', () => {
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
});
