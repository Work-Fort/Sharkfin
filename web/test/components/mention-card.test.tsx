// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, beforeAll, afterEach } from 'vitest';
import { createMemo, createRoot } from 'solid-js';
import { render } from '@solidjs/web';
import '@voidable/ui';
import type { Handle, Message as Msg, User } from '@workfort/sharkfin-client';
import { MessageArea } from '../../src/components/message-area';
import { createHandleStore } from '../../src/stores/handles';
import { createUserStore } from '../../src/stores/users';
import { createMockClient, flushPromises } from '../helpers';

const disposers: Array<() => void> = [];

const USERS: User[] = [
  { username: 'sender', type: 'agent', online: true, metadata: { model: 'sender-live' } },
  { username: 'pat', type: 'user', online: true, state: 'idle' },
  { username: 'helper', type: 'agent', online: true, state: 'working', workItem: 'wi_9', metadata: { model: 'model-a' } },
  { username: 'second', type: 'agent', online: false, metadata: { model: 'model-b' } },
];

/** Renders one message against the real stores, wired the way chat.tsx does it. */
async function setup(body: string, opts: { handles?: Handle[]; feedMode?: boolean } = {}) {
  let handles = opts.handles ?? [];
  const client = Object.assign(createMockClient(), { listHandles: async () => handles });
  client.users.mockResolvedValue(USERS);
  const message: Msg = {
    id: 1,
    channel: 'dev',
    from: 'sender',
    fromType: 'agent',
    body,
    sentAt: '2026-03-15T09:00:00Z',
    metadata: { sender_metadata: { model: 'sender-recorded' } },
  };
  const el = document.createElement('div');
  document.body.appendChild(el);
  disposers.push(() => el.remove());
  // The stores live in a root; the view is rendered outside it (render() flushes the first
  // effects synchronously, and their writes are not allowed inside the root's body).
  const { knownUsers, usersByName, handlesBySlug } = createRoot((dispose) => {
    disposers.push(dispose);
    const users = createUserStore(client);
    const store = createHandleStore(client);
    return {
      usersByName: createMemo(() => new Map(users.users().map((u) => [u.username, u]))),
      handlesBySlug: createMemo(
        () => new Map(store.handles().filter((h) => h.mode === 'exclusive').map((h) => [h.slug, h])),
      ),
      knownUsers: createMemo(
        () => new Set([...users.users().map((u) => u.username), ...store.handles().map((h) => h.slug)]),
      ),
    };
  });
  disposers.push(
    render(
      () => (
        <MessageArea
          channel="dev"
          feedMode={opts.feedMode}
          messages={[message]}
          knownUsers={knownUsers()}
          usersByName={usersByName()}
          handlesBySlug={handlesBySlug()}
        />
      ),
      el,
    ),
  );
  await flushPromises();
  const setHandles = async (next: Handle[]) => {
    handles = next;
    client._emit('handle.changed', {});
    await flushPromises();
  };
  return { el, client, setHandles };
}

const mention = (el: HTMLElement, name: string) =>
  [...el.querySelectorAll<HTMLElement>('.sf-mention')].find((m) => m.textContent === `@${name}`)!;

async function openCard(el: HTMLElement, name: string) {
  mention(el, name).focus();
  await flushPromises();
  return el.querySelector('.sf-user-card')!;
}

const held = (holder?: string): Handle => ({ slug: 'team', mode: 'exclusive', holder, holderOnline: Boolean(holder) });

beforeAll(() => {
  HTMLElement.prototype.showPopover ??= function () {};
  HTMLElement.prototype.hidePopover ??= function () {};
  globalThis.ResizeObserver ??= class {
    observe() {}
    unobserve() {}
    disconnect() {}
  } as any;
});

afterEach(() => {
  while (disposers.length > 0) disposers.pop()!();
});

describe('mention card', () => {
  for (const feedMode of [false, true]) {
    it(`opens for a person, and is built only then (feedMode=${feedMode})`, async () => {
      const { el } = await setup('hello @pat!', { feedMode });
      expect(mention(el, 'pat')).toBeTruthy();
      expect(el.querySelector('.sf-user-card')).toBeNull();

      const card = await openCard(el, 'pat');
      expect(card.querySelector('.sf-user-card__name')?.textContent).toBe('pat');
      expect(card.querySelector('void-badge')?.textContent).toBe('user');
      expect(card.querySelector('.sf-user-card__status')?.textContent).toContain('Away');
      expect(card.querySelector('.sf-user-card__runtime')).toBeNull();
      expect(document.getElementById(mention(el, 'pat').getAttribute('aria-describedby')!)?.contains(card)).toBe(true);
    });
  }

  it("shows an agent's current runtime, never the sender's", async () => {
    const { el } = await setup('ask @helper');
    const card = await openCard(el, 'helper');
    expect(card.querySelector('.sf-user-card__work-item')?.textContent).toBe('wi_9');
    expect(card.querySelector('.sf-user-card__runtime > .sf-muted')?.textContent).toBe('Current');
    expect([...card.querySelectorAll('dd')].map((d) => d.textContent)).toEqual(['model-a']);
    expect(card.textContent).not.toContain('sender');
    expect(card.textContent).not.toContain('this message');
  });

  it('does not show what the sender recorded when they mention themselves', async () => {
    const { el } = await setup('it is me, @sender');
    const card = await openCard(el, 'sender');
    expect([...card.querySelectorAll('dd')].map((d) => d.textContent)).toEqual(['sender-live']);
  });

  it('shows the holder of a role handle, and no title', async () => {
    const { el } = await setup('over to @team', { handles: [held('helper')] });
    expect(mention(el, 'team').hasAttribute('title')).toBe(false);
    const card = await openCard(el, 'team');
    expect(card.querySelector('.sf-user-card__name')?.textContent).toBe('helper');
    expect(card.querySelector('.sf-user-card__handle')?.textContent).toBe('Holds @team');
    expect(card.querySelector('.sf-user-card__status')?.textContent).toContain('Working');
  });

  it('says when nobody holds a role handle', async () => {
    const { el } = await setup('over to @team', { handles: [held()] });
    const card = await openCard(el, 'team');
    expect(card.querySelector('.sf-user-card__name')?.textContent).toBe('team');
    expect(card.textContent).toContain('Nobody holds this role right now');
    expect(card.querySelector('.sf-user-card__status, void-avatar, void-badge')).toBeNull();
  });

  it('shows only the name of a holder it knows nothing about', async () => {
    const { el } = await setup('over to @team', { handles: [held('stranger')] });
    const card = await openCard(el, 'team');
    expect(card.querySelector('.sf-user-card__name')?.textContent).toBe('stranger');
    expect(card.textContent).toContain('No details available');
    expect(card.querySelector('.sf-user-card__status, void-avatar, void-badge')).toBeNull();
  });

  it('stays open and follows presence, the holder and a release', async () => {
    const { el, client, setHandles } = await setup('over to @team', { handles: [held('helper')] });
    const trigger = mention(el, 'team');
    await openCard(el, 'team');
    const name = () => el.querySelector('.sf-user-card__name')?.textContent;

    client._emit('presence', { username: 'helper', status: 'online', state: 'idle' });
    expect(el.querySelector('.sf-user-card__status')?.textContent).toContain('Idle');

    await setHandles([held('second')]);
    expect(name()).toBe('second');
    expect(el.querySelector('.sf-user-card__status')?.textContent).toContain('Offline');

    await setHandles([held()]);
    expect(name()).toBe('team');

    await setHandles([held('helper')]);
    expect(name()).toBe('helper');
    expect(mention(el, 'team')).toBe(trigger);
    expect(document.activeElement).toBe(trigger);
  });

  it('closes on Escape', async () => {
    const { el } = await setup('hello @pat');
    expect(await openCard(el, 'pat')).toBeTruthy();
    mention(el, 'pat').dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }));
    await flushPromises();
    expect(el.querySelector('.sf-user-card')).toBeNull();
  });

  it('gives @all, broadcast groups and unknown names no card', async () => {
    const { el } = await setup('@all @crew @nobody', { handles: [{ slug: 'crew', mode: 'broadcast', members: ['pat'] }] });
    expect([...el.querySelectorAll('.sf-mention')].map((m) => m.textContent)).toEqual(['@all', '@crew']);
    expect(el.querySelector('.sf-msg__text void-hover-card')).toBeNull();
    expect(el.querySelector('.sf-mention[tabindex]')).toBeNull();
  });

  it('does not follow a link around the mention when the card is clicked', async () => {
    const { el } = await setup('[see @pat](https://example.com)');
    const card = await openCard(el, 'pat');
    const click = new MouseEvent('click', { bubbles: true, cancelable: true });
    card.dispatchEvent(click);
    expect(click.defaultPrevented).toBe(true);
  });
});
