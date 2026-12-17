// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, vi } from 'vitest';
import { createSignal, flush } from 'solid-js';
import { render } from '@solidjs/web';
import type { Message } from '@workfort/sharkfin-client';
import { MessageInfoPanel } from '../../src/components/message-info-panel';
import { formatFullTimestamp } from '../../src/lib/date';

function renderInto(component: () => any) {
  const container = document.createElement('div');
  document.body.appendChild(container);
  const dispose = render(component, container);
  return { el: container, dispose };
}

const reactors = ['u1', 'u2', 'u3', 'u4', 'u5', 'kazw', 'u7'];
const baseMessage: Message = {
  id: 3027,
  channel: 'sharkfin',
  from: 'agent-x',
  fromType: 'agent',
  body: 'hello',
  sentAt: '2026-12-12T10:00:00Z',
  reactions: [
    { emoji: '🚀', count: reactors.length, users: reactors },
    { emoji: '👍', count: 1, users: ['u1'] },
  ],
};

describe('MessageInfoPanel', () => {
  it('shows sender, exact time, reference, and the full unclipped reaction list', () => {
    const { el, dispose } = renderInto(() => (
      <MessageInfoPanel channel="sharkfin" message={baseMessage} currentUsername="kazw" onClose={() => {}} />
    ));
    const aside = el.querySelector('aside.sf-msg-info');
    expect(aside?.getAttribute('aria-label')).toBe('Message info');
    expect(el.querySelector('.sf-msg-info__sender-name')?.textContent).toBe('agent-x');
    expect(el.querySelector('.sf-msg-info__sender void-badge')?.textContent).toBe('agent');
    expect(el.querySelector('time.sf-msg-info__time')?.textContent).toBe(formatFullTimestamp(baseMessage.sentAt));
    expect(el.querySelector('section[aria-label="Reference"] .sf-msg-info__mono')?.textContent).toBe('#sharkfin#3027');

    const { el: botEl, dispose: disposeBot } = renderInto(() => (
      <MessageInfoPanel channel="sharkfin" message={{ ...baseMessage, fromType: 'service' }} onClose={() => {}} />
    ));
    expect(botEl.querySelector('.sf-msg-info__sender void-badge')?.textContent).toBe('bot');
    disposeBot();

    const label = el.querySelector('section[aria-label="Reactions"] .sf-msg-info__label')?.textContent;
    expect(label).toContain('7 people');
    const groups = Array.from(el.querySelectorAll('.sf-msg-info__reaction'));
    expect(groups).toHaveLength(2);
    expect(groups[0].querySelector('.sf-msg-info__emoji')?.textContent).toBe('🚀');
    expect(groups[0].querySelector('.sf-msg-info__count')?.textContent).toBe('7');
    const names = Array.from(groups[0].querySelectorAll('.sf-msg-info__user')).map((li) => li.textContent);
    expect(names).toEqual(['u1', 'u2', 'u3', 'u4', 'u5', 'kazw (you)', 'u7']);
    dispose();
  });

  it('updates live, copies permalink, and closes via button or Escape', () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    const origClipboard = navigator.clipboard;
    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText } });
    const onClose = vi.fn();
    const [msg, setMsg] = createSignal<Message | undefined>({ ...baseMessage, reactions: [] });
    const { el, dispose } = renderInto(() => (
      <MessageInfoPanel channel="sharkfin" message={msg()} onClose={onClose} />
    ));
    try {
      expect(el.querySelector('.sf-msg-info__none')?.textContent).toBe('No reactions yet.');
      setMsg({ ...baseMessage, reactions: [{ emoji: '👀', count: 1, users: ['bob'] }] });
      flush();
      expect(el.querySelector('.sf-msg-info__user')?.textContent).toBe('bob');

      const copyLink = Array.from(el.querySelectorAll('section[aria-label="Reference"] void-button'))[0] as HTMLElement;
      copyLink.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
      expect(writeText).toHaveBeenCalledWith(expect.stringContaining('channel=sharkfin&message_id=3027'));
      expect(copyLink.textContent?.trim()).toBe('Copied');

      // Switching inspected message resets stale Copied feedback immediately.
      setMsg({ ...baseMessage, id: 3028, reactions: [] });
      flush();
      expect(copyLink.textContent?.trim()).toBe('Copy link');

      (el.querySelector('void-button[aria-label="Close message info"]') as HTMLElement)
        .dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
      expect(onClose).toHaveBeenCalledTimes(1);
      document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }));
      expect(onClose).toHaveBeenCalledTimes(2);

      setMsg(undefined);
      flush();
      expect(el.querySelector('.sf-msg-info__empty')?.textContent).toBe('This message is no longer loaded.');
    } finally {
      dispose();
      Object.defineProperty(navigator, 'clipboard', { configurable: true, value: origClipboard });
    }
  });

  it('shows #channel#seq with the global id as a muted detail, and copies seq links/refs', () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    const origClipboard = navigator.clipboard;
    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText } });
    const { el, dispose } = renderInto(() => (
      <MessageInfoPanel channel="sharkfin" message={{ ...baseMessage, seq: 41 }} onClose={() => {}} />
    ));
    try {
      const monos = Array.from(el.querySelectorAll('section[aria-label="Reference"] .sf-msg-info__mono'));
      expect(monos[0]?.textContent).toBe('#sharkfin#41');
      expect(monos[1]?.classList.contains('sf-muted')).toBe(true);
      expect(monos[1]?.textContent).toContain('3027');
      const [copyLink, copyRef] = Array.from(el.querySelectorAll('section[aria-label="Reference"] void-button')) as HTMLElement[];
      copyLink.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
      expect(writeText).toHaveBeenLastCalledWith(expect.stringContaining('channel=sharkfin&seq=41'));
      copyRef.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
      expect(writeText).toHaveBeenLastCalledWith('#sharkfin#41');
    } finally {
      dispose();
      Object.defineProperty(navigator, 'clipboard', { configurable: true, value: origClipboard });
    }
  });
});
