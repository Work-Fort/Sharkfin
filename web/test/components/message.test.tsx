// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect } from 'vitest';
import { render } from 'solid-js/web';
import { Message } from '../../src/components/message';

function renderInto(component: () => any) {
  const container = document.createElement('div');
  render(component, container);
  return container;
}

describe('Message', () => {
  it('renders author, time, and body', () => {
    const el = renderInto(() => (
      <Message from="alice" body="hello world" sentAt="2026-03-15T09:14:00Z" />
    ));
    expect(el.querySelector('.sf-msg__author')?.textContent).toBe('alice');
    expect(el.querySelector('.sf-msg__text')?.textContent).toBe('hello world');
    expect(el.querySelector('.sf-msg__time')?.textContent).toBeTruthy();
  });

  it('renders void-avatar initials from username', () => {
    const el = renderInto(() => (
      <Message from="alice-chen" body="hi" sentAt="2026-03-15T09:14:00Z" />
    ));
    const avatar = el.querySelector('.sf-msg__avatar') as any;
    expect(avatar?.tagName.toLowerCase()).toBe('void-avatar');
    expect(avatar?.initials ?? avatar?.getAttribute('initials')).toBe('AC');
    expect(avatar?.alt ?? avatar?.getAttribute('alt')).toBe('alice-chen');
  });

  it('shows badge when fromType is agent or bot', () => {
    const el = renderInto(() => (
      <Message from="helper" fromType="agent" body="ready" sentAt="2026-03-15T09:14:00Z" />
    ));
    expect(el.querySelector('void-badge')?.textContent).toBe('agent');
  });

  it('hides avatar and header for continuation messages', () => {
    const el = renderInto(() => (
      <Message from="alice" body="continued" sentAt="2026-03-15T09:14:00Z" continuation />
    ));
    expect(el.querySelector('.sf-msg--cont')).toBeTruthy();
    expect(el.querySelector('.sf-msg__avatar--hidden')).toBeTruthy();
    expect(el.querySelector('.sf-msg__header')).toBeFalsy();
  });
});
