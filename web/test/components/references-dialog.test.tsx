// SPDX-License-Identifier: Apache-2.0
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { render } from '@solidjs/web';
import { createSignal, flush } from 'solid-js';
import type { MessageReferencesPage } from '@workfort/sharkfin-client';

const listMessageReferences = vi.hoisted(() => vi.fn());
vi.mock('../../src/client', () => ({ getClient: () => ({ listMessageReferences }) }));

import { ReferencesDialog, type ReferencesTarget } from '../../src/components/references-dialog';

const ref = (id: number, body: string, channel = 'dev') => ({
  channelUuid: `u-${channel}`,
  message: { id, seq: id + 100, channel, from: 'bob', body, sentAt: '2026-12-14T10:00:00Z' },
});
const page = (references: ReturnType<typeof ref>[], nextCursor?: string): MessageReferencesPage => ({
  targetChannelUuid: 'u-general', targetChannel: 'general', targetSeq: 12, references, ...(nextCursor ? { nextCursor } : {}),
});
function deferred<T>() {
  let resolve!: (v: T) => void;
  let reject!: (e: unknown) => void;
  const promise = new Promise<T>((res, rej) => ((resolve = res), (reject = rej)));
  return { promise, resolve, reject };
}
const settle = async () => {
  await new Promise((r) => setTimeout(r));
  flush();
};

let dispose: (() => void) | undefined;
let el: HTMLElement;

function show(target: ReferencesTarget | null = { channel: 'general', seq: 12 }) {
  const [current, setTarget] = createSignal<ReferencesTarget | null>(target);
  const onNavigateDeepLink = vi.fn();
  const onClose = vi.fn(() => setTarget(null));
  el = document.createElement('div');
  document.body.append(el);
  dispose = render(() => (
    <ReferencesDialog
      target={current()}
      channels={[{ name: 'dev', public: true, member: true }]}
      dms={[{ channel: 'dm-1', participant: 'cid', participants: ['cid'] }]}
      onNavigateDeepLink={onNavigateDeepLink}
      onClose={onClose}
    />
  ), el);
  flush();
  return { setTarget: (t: ReferencesTarget | null) => { setTarget(t); flush(); }, onNavigateDeepLink, onClose };
}
const rows = () => [...el.querySelectorAll('.sf-refs__item')];
const button = (text: string) => [...el.querySelectorAll('void-button')].find((b) => b.textContent?.trim() === text);
const click = (b: Element | undefined) => {
  b!.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
  flush();
};
const dialogOpen = () => el.querySelector('void-dialog')!.hasAttribute('open') || (el.querySelector('void-dialog') as { open?: boolean }).open === true;

describe('ReferencesDialog', () => {
  beforeEach(() => listMessageReferences.mockReset());
  afterEach(() => {
    dispose?.();
    dispose = undefined;
    el?.remove();
  });

  it('asks for nothing while closed', () => {
    show(null);
    expect(listMessageReferences).not.toHaveBeenCalled();
    expect(dialogOpen()).toBe(false);
  });

  it('says that it loads, then lists the messages with where they are', async () => {
    const first = deferred<MessageReferencesPage>();
    listMessageReferences.mockReturnValueOnce(first.promise);
    const { onNavigateDeepLink, onClose } = show();
    expect(dialogOpen()).toBe(true);
    expect(el.querySelector('void-dialog-title')!.textContent).toBe('References');
    expect(el.querySelector('h3')!.textContent).toBe('Referenced by');
    expect(el.querySelector('[role=status]')!.textContent).toBe('Loading…');
    expect(listMessageReferences).toHaveBeenCalledWith('general', 12, {});

    first.resolve(page([ref(1, 'see #general#12'), ref(2, 'in a DM', 'dm-1')]));
    await settle();
    expect(rows().map((r) => r.querySelector('.sf-refs__channel')!.textContent)).toEqual(['#dev', '@cid']);
    expect(rows()[0]!.textContent).toContain('see #general#12');
    expect(el.textContent).not.toContain('Loading…');
    expect(button('Load more')).toBeUndefined();

    click(button('View in channel'));
    expect(onClose).toHaveBeenCalled();
    expect(onNavigateDeepLink).toHaveBeenCalledWith({ channel: 'dev', seq: 101 });
  });

  it('says when nothing links to the message', async () => {
    listMessageReferences.mockResolvedValueOnce(page([]));
    show();
    await settle();
    expect(el.querySelector('.sf-refs__notice')!.textContent).toBe('No later messages link here.');
  });

  it('says when the list could not be loaded', async () => {
    listMessageReferences.mockRejectedValueOnce(new Error('gone'));
    show();
    await settle();
    expect(el.querySelector('[role=alert]')!.textContent).toBe('Could not load references.');
    expect(el.textContent).not.toContain('No later messages link here.');
  });

  it('loads more, each message once, and keeps the list when that fails', async () => {
    listMessageReferences.mockResolvedValueOnce(page([ref(1, 'one'), ref(2, 'two')], 'n1'));
    show();
    await settle();

    listMessageReferences.mockRejectedValueOnce(new Error('offline'));
    click(button('Load more'));
    expect(button('Loading…')!.hasAttribute('disabled') || (button('Loading…') as { disabled?: boolean } | undefined)?.disabled).toBe(true);
    await settle();
    expect(rows()).toHaveLength(2);
    expect(el.querySelector('[role=alert]')!.textContent).toBe('Could not load references.');

    listMessageReferences.mockResolvedValueOnce(page([ref(2, 'two'), ref(3, 'three')]));
    click(button('Load more'));
    await settle();
    // By UUID: the channel may have been renamed since.
    expect(listMessageReferences).toHaveBeenLastCalledWith('u-general', 12, { cursor: 'n1' });
    expect(rows().map((r) => r.querySelector('.sf-msg')!.getAttribute('data-message-id'))).toEqual(['1', '2', '3']);
    expect(el.querySelector('[role=alert]')).toBeNull();
    expect(button('Load more')).toBeUndefined();
  });

  it('drops an answer for another message or a closed dialog', async () => {
    const slow = deferred<MessageReferencesPage>();
    listMessageReferences.mockReturnValueOnce(slow.promise);
    const { setTarget } = show();
    listMessageReferences.mockResolvedValueOnce(page([ref(5, 'for the other one')]));
    setTarget({ channel: 'dev', seq: 3 });
    await settle();
    slow.resolve(page([ref(1, 'too late')], 'n'));
    await settle();
    expect(rows()).toHaveLength(1);
    expect(el.textContent).toContain('for the other one');
    expect(button('Load more')).toBeUndefined();

    const failing = deferred<MessageReferencesPage>();
    listMessageReferences.mockReturnValueOnce(failing.promise);
    setTarget({ channel: 'general', seq: 12 });
    setTarget(null);
    failing.reject(new Error('too late'));
    await settle();
    expect(el.querySelector('[role=alert]')).toBeNull();
    expect(dialogOpen()).toBe(false);
  });
});
