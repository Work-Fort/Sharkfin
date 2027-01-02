// SPDX-License-Identifier: Apache-2.0
import { afterEach, describe, expect, it, vi } from 'vitest';
import { createSignal, flush } from 'solid-js';
import { render } from '@solidjs/web';
import type { Message as Msg } from '@workfort/sharkfin-client';
import { MessageDrawer } from '../../src/components/message-drawer';

const MESSAGE: Msg = { id: 7, seq: 3, from: 'alice', body: 'hello', sentAt: '2026-03-15T09:00:00Z' };

describe('MessageDrawer', () => {
  let dispose: (() => void) | undefined;
  afterEach(() => {
    dispose?.();
    vi.useRealTimers();
  });

  function show(props: Partial<Parameters<typeof MessageDrawer>[0]> = {}) {
    const el = document.createElement('div');
    const onClose = vi.fn();
    dispose = render(() => <MessageDrawer open message={MESSAGE} channel="ops" onClose={onClose} {...props} />, el);
    const labels = (selector: string) => [...el.querySelectorAll(selector)].map((n) => n.textContent);
    const press = (label: string) =>
      [...el.querySelectorAll('.sf-msg-drawer__actions void-button')]
        .find((b) => b.textContent === label)!
        .dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
    const click = (selector: string) => {
      el.querySelector(selector)!.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
      flush();
    };
    const title = () => el.querySelector('void-drawer-title')!.textContent;
    return { el, onClose, labels, press, click, title };
  }

  it('has only the reactions and actions that are allowed, and no tabs', () => {
    const readOnly = show();
    expect(readOnly.el.querySelector('void-tabs')).toBeNull();
    expect(readOnly.el.querySelector('.sf-msg-drawer__quick')).toBeNull();
    expect(readOnly.labels('.sf-msg-drawer__actions void-button')).toEqual(['Copy text', 'Copy link', 'Message info']);
    dispose!();

    const full = show({
      canReact: true,
      onToggleReaction: () => {},
      onInsertReference: () => {},
      onShowReferences: () => {},
      onViewInChannel: () => {},
      message: { ...MESSAGE, metadata: { reply_to: ['bob'] } as Msg['metadata'] },
    });
    expect(full.labels('.sf-msg-drawer__quick void-reaction')).toEqual(['👍', '👀', '🎉', '❤️', '🚀', '✅']);
    expect(full.el.querySelector('.sf-msg-drawer__quick void-button')!.getAttribute('aria-label')).toBe('Add reaction');
    expect(full.labels('.sf-msg-drawer__actions void-button')).toEqual([
      'Reply', 'Reply to @alice only', 'Copy text', 'Copy link', 'References', 'View in channel', 'Message info',
    ]);
    const icons = [...full.el.querySelectorAll('.sf-msg-drawer__actions void-button')].map((b) =>
      [...b.querySelectorAll('svg')].map((i) => i.getAttribute('data-icon')),
    );
    expect(icons).toEqual([
      ['arrow-back-up'], ['arrow-back-up'], ['copy'], ['link'],
      ['messages', 'chevron-right'], ['arrow-up-right', 'chevron-right'], ['info-circle', 'chevron-right'],
    ]);
  });

  it('shows who wrote the message, and its text without Markdown or its files', () => {
    const text = show({ message: { ...MESSAGE, body: '**Ship** it\n\n- see `notes`' } });
    expect(text.el.querySelector('.sf-msg-drawer__from')!.textContent).toBe('alice');
    expect(text.el.querySelector('.sf-msg-drawer__preview time')!.getAttribute('datetime')).toBe(MESSAGE.sentAt);
    expect(text.el.querySelector('.sf-msg-drawer__line')!.textContent).toBe('Ship it • see notes');
    dispose!();
    const files = show({ message: { ...MESSAGE, body: '', attachments: [{ filename: 'plan.pdf' }, { filename: 'b.png' }] as Msg['attachments'] } });
    expect(files.el.querySelector('.sf-msg-drawer__line')!.textContent).toBe('plan.pdf and 1 more file');
    expect(files.labels('.sf-msg-drawer__actions void-button')).toEqual(['Copy link', 'Message info']);
  });

  it('marks the reactions of the reader, and toggles and closes', () => {
    const onToggleReaction = vi.fn();
    const { el, onClose } = show({
      canReact: true,
      onToggleReaction,
      currentUsername: 'me',
      message: {
        ...MESSAGE,
        reactions: [{ emoji: '👍', count: 2, users: ['bob', 'me'] }, { emoji: '🎉', count: 1, users: ['bob'] }],
      },
    });
    const pressed = [...el.querySelectorAll('.sf-msg-drawer__quick void-reaction[pressed]')];
    expect(pressed.map((r) => r.textContent)).toEqual(['👍']);
    const change = new CustomEvent('void-change', { bubbles: true, cancelable: true });
    pressed[0]!.dispatchEvent(change);
    expect(change.defaultPrevented).toBe(true);
    expect(onToggleReaction).toHaveBeenCalledExactlyOnceWith(7, '👍');
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('reacts from the picker in a view of its own, with a way back', () => {
    const onToggleReaction = vi.fn();
    const { el, onClose, click, title } = show({ canReact: true, onToggleReaction });
    expect(title()).toBe('Message from alice');
    expect(el.querySelector('void-emoji-picker')).toBeNull();
    expect(el.querySelector('.sf-msg-drawer__back')).toBeNull();
    click('.sf-msg-drawer__more');
    expect(title()).toBe('Add a reaction');
    expect(el.querySelector('.sf-msg-drawer__actions')).toBeNull();
    click('.sf-msg-drawer__back');
    expect(title()).toBe('Message from alice');
    expect(el.querySelector('.sf-msg-drawer__actions')).toBeTruthy();
    click('.sf-msg-drawer__more');
    el.querySelector('void-emoji-picker')!.dispatchEvent(new CustomEvent('void-select', { detail: { value: '🎉' } }));
    expect(onToggleReaction).toHaveBeenCalledExactlyOnceWith(7, '🎉');
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('shows Message info in a view of its own, and starts at the panel when opened again', () => {
    const [open, setOpen] = createSignal(true);
    const el = document.createElement('div');
    dispose = render(() => <MessageDrawer open={open()} message={MESSAGE} channel="ops" onClose={() => {}} />, el);
    el.querySelector('[data-opens="info"]')!.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
    flush();
    expect(el.querySelector('void-drawer-title')!.textContent).toBe('Message info');
    expect(el.querySelector('.sf-msg-info__body')).toBeTruthy();
    setOpen(false);
    flush();
    // Nothing changes under the reader while it slides out.
    expect(el.querySelector('.sf-msg-info__body')).toBeTruthy();
    setOpen(true);
    flush();
    expect(el.querySelector('.sf-msg-info__body')).toBeNull();
    expect(el.querySelector('.sf-msg-drawer__actions')).toBeTruthy();
  });

  it('says "Copied" in the row for a moment before it closes', () => {
    vi.useFakeTimers();
    const { onClose, labels, press } = show();
    press('Copy link');
    flush();
    expect(labels('.sf-msg-drawer__actions void-button')).toEqual(['Copy text', 'Copied', 'Message info']);
    vi.advanceTimersByTime(699);
    expect(onClose).not.toHaveBeenCalled();
    vi.advanceTimersByTime(1);
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('closes before it replies, so the message box keeps the focus', () => {
    vi.useFakeTimers();
    const onInsertReference = vi.fn();
    const { onClose, press } = show({ onInsertReference });
    press('Reply');
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(onInsertReference).not.toHaveBeenCalled();
    vi.runAllTimers();
    expect(onInsertReference).toHaveBeenCalledExactlyOnceWith('@alice #ops#3');
  });

  it('lists the references once it has closed, for a message that has a number', () => {
    vi.useFakeTimers();
    const onShowReferences = vi.fn();
    const { onClose, press } = show({ onShowReferences });
    press('References');
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(onShowReferences).not.toHaveBeenCalled();
    vi.runAllTimers();
    expect(onShowReferences).toHaveBeenCalledExactlyOnceWith(7);
    dispose!();
    expect(show({ onShowReferences, message: { ...MESSAGE, seq: undefined } }).labels('.sf-msg-drawer__actions void-button')).toEqual([
      'Copy text', 'Copy link', 'Message info',
    ]);
  });

  it('opens a feed message in its channel', () => {
    vi.useFakeTimers();
    const onViewInChannel = vi.fn();
    show({ onViewInChannel }).press('View in channel');
    vi.runAllTimers();
    expect(onViewInChannel).toHaveBeenCalledExactlyOnceWith({ channel: 'ops', seq: 3, messageId: undefined });
  });
});
