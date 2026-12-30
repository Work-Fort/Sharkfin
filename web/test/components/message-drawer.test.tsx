// SPDX-License-Identifier: Apache-2.0
import { afterEach, describe, expect, it, vi } from 'vitest';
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
    return { el, onClose, labels, press };
  }

  it('has only the tabs and actions that are allowed', () => {
    const readOnly = show();
    expect(readOnly.labels('void-tabs-trigger')).toEqual(['Actions', 'Info']);
    expect(readOnly.el.querySelector('void-tabs')!.getAttribute('value')).toBe('actions');
    expect(readOnly.labels('.sf-msg-drawer__actions void-button')).toEqual(['Copy text', 'Copy link']);
    dispose!();

    const full = show({
      canReact: true,
      onToggleReaction: () => {},
      onInsertReference: () => {},
      onViewInChannel: () => {},
      message: { ...MESSAGE, metadata: { reply_to: ['bob'] } as Msg['metadata'] },
    });
    expect(full.labels('void-tabs-trigger')).toEqual(['React', 'Actions', 'Info']);
    expect(full.labels('.sf-msg-drawer__actions void-button')).toEqual([
      'Reply', 'Reply to @alice only', 'Copy text', 'Copy link', 'View in channel',
    ]);
  });

  it('reacts and closes', () => {
    const onToggleReaction = vi.fn();
    const { el, onClose } = show({ canReact: true, onToggleReaction });
    el.querySelector('void-emoji-picker')!.dispatchEvent(new CustomEvent('void-select', { detail: { value: '🎉' } }));
    expect(onToggleReaction).toHaveBeenCalledExactlyOnceWith(7, '🎉');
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
      'Copy text', 'Copy link',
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
