// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, beforeAll, afterEach } from 'vitest';
import { createRoot } from 'solid-js';
import { render } from '@solidjs/web';
import '@voidable/ui';
import type { Message as Msg, User } from '@workfort/sharkfin-client';
import { MessageArea } from '../../src/components/message-area';
import { createUserStore } from '../../src/stores/users';
import { createMockClient, flushPromises } from '../helpers';

const disposers: Array<() => void> = [];

const recorded = {
  model: 'model-a',
  provider: 'provider-a',
  harness: 'harness-a',
  harness_version: '2.1.0',
  runtime: 'adjutant-acp',
  adjutant_version: '0.9.0',
};

function message(over: Partial<Msg> = {}): Msg {
  return { id: 1, channel: 'dev', from: 'helper', fromType: 'agent', body: 'hi', sentAt: '2026-03-15T09:00:00Z', ...over };
}

/** Renders one message against a real users store, so client events drive the card. */
async function setup(user: Partial<User> | null, msg: Partial<Msg> = {}, feedMode = false) {
  const client = createMockClient();
  if (user) client.users.mockResolvedValue([{ username: 'helper', type: 'agent', online: true, ...user }]);
  const store = createRoot((dispose) => {
    disposers.push(dispose);
    return createUserStore(client);
  });
  await flushPromises();
  const el = document.createElement('div');
  document.body.appendChild(el);
  disposers.push(() => el.remove());
  disposers.push(
    render(
      () => (
        <MessageArea
          channel="dev"
          feedMode={feedMode}
          messages={[message(msg)]}
          usersByName={new Map(store.users().map((u) => [u.username, u]))}
        />
      ),
      el,
    ),
  );
  await flushPromises();
  return { el, client };
}

async function openFromAvatar(el: HTMLElement) {
  const avatar = el.querySelector<HTMLElement>('.sf-msg__avatar')!;
  avatar.focus();
  await flushPromises();
  return { avatar, card: el.querySelector('.sf-user-card')! };
}

const rows = (card: Element) =>
  Object.fromEntries(
    [...card.querySelectorAll('.sf-user-card__row')].map((r) => [
      r.querySelector('dt')!.textContent,
      r.querySelector('dd')!.textContent,
    ]),
  );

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

describe('sender card', () => {
  for (const feedMode of [false, true]) {
    it(`opens on focus with recorded metadata and presence (feedMode=${feedMode})`, async () => {
      const { el } = await setup(
        { state: 'working', workItem: 'wi_123', lastSeen: '2026-03-15T09:00:00Z', metadata: recorded },
        { metadata: { sender_metadata: recorded } },
        feedMode,
      );
      expect(el.querySelector('.sf-user-card')).toBeNull();

      const { avatar, card } = await openFromAvatar(el);
      expect(card.querySelector('.sf-user-card__name')?.textContent).toBe('helper');
      expect(card.querySelector('void-badge')?.textContent).toBe('agent');
      expect(card.querySelector('.sf-user-card__status')?.textContent).toContain('Working');
      expect(card.querySelector('.sf-user-card__work-item')?.textContent).toBe('wi_123');
      expect(card.querySelector('time')?.getAttribute('datetime')).toBe('2026-03-15T09:00:00Z');
      expect(card.textContent).toContain('When this message was sent');
      expect(card.textContent).not.toContain('Currently:');
      expect(rows(card)).toEqual({
        Model: 'model-a',
        Provider: 'provider-a',
        Harness: 'harness-a 2.1.0',
        Runtime: 'adjutant-acp (Adjutant 0.9.0)',
      });
      expect(document.getElementById(avatar.getAttribute('aria-describedby')!)?.contains(card)).toBe(true);
      // The agent pill stays beside the author name.
      expect(el.querySelector('.sf-msg__header > void-badge')?.textContent).toBe('agent');
    });
  }

  it('closes on Escape', async () => {
    const { el } = await setup({}, {});
    await openFromAvatar(el);
    document.activeElement!.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }));
    await flushPromises();
    expect(el.querySelector('.sf-user-card')).toBeNull();
  });

  it('shows only the published rows', async () => {
    const { el } = await setup({}, { metadata: { sender_metadata: { model: 'model-a' } } });
    expect(rows((await openFromAvatar(el)).card)).toEqual({ Model: 'model-a' });
  });

  it('shows identity and presence alone without metadata', async () => {
    const { el } = await setup({ online: false });
    const { card } = await openFromAvatar(el);
    expect(card.textContent).toContain('Offline');
    expect(card.querySelector('.sf-user-card__runtime')).toBeNull();
  });

  it('matches the dot to the label, in agent or person words', async () => {
    for (const [user, dot, label] of [
      [{ type: 'agent', state: undefined }, 'away', 'Idle'],
      [{ type: 'agent', state: 'working' }, 'online', 'Working'],
      [{ type: 'agent', online: false, state: 'waking' }, 'offline', 'Waking'],
      [{ type: 'user', state: 'idle' }, 'away', 'Away'],
      [{ type: 'user', state: 'active' }, 'online', 'Online'],
      [{ type: 'service', state: 'idle' }, 'online', 'Online'],
      [{ type: 'bot', state: 'idle' }, 'online', 'Online'],
    ] as const) {
      const { el } = await setup(user);
      const status = (await openFromAvatar(el)).card.querySelector('.sf-user-card__status')!;
      const dotEl = status.querySelector('void-status-dot') as any;
      expect(dotEl.status ?? dotEl.getAttribute('status')).toBe(dot);
      expect(status.querySelector('span')?.textContent).toBe(label);
    }
  });

  it('labels live metadata as current when the message has none', async () => {
    const { el } = await setup({ metadata: { model: 'model-b' } });
    const { card } = await openFromAvatar(el);
    expect(rows(card)).toEqual({ Model: 'model-b' });
    expect(card.textContent).toContain('Current, not recorded for this message');
    expect(card.textContent).not.toContain('When this message was sent');
  });

  it('omits presence for a sender missing from the users store', async () => {
    const { el } = await setup(null, { metadata: { sender_metadata: recorded } });
    const { card } = await openFromAvatar(el);
    expect(card.querySelector('.sf-user-card__presence')).toBeNull();
    expect(rows(card).Model).toBe('model-a');
  });

  it('shows the requested model under an alias model, and a changed live requested model', async () => {
    const alias = { model: 'opus', requested_model: 'claude-opus-5-5', provider: 'provider-a' };
    const { el, client } = await setup({ metadata: alias }, { metadata: { sender_metadata: alias } });
    const { card } = await openFromAvatar(el);
    expect(rows(card)).toEqual({ Model: 'opus', Requested: 'claude-opus-5-5', Provider: 'provider-a' });
    expect(Object.keys(rows(card))).toEqual(['Model', 'Requested', 'Provider']);
    expect(card.textContent).not.toContain('Currently:');

    client._emit('user.updated', { username: 'helper', metadata: { model: 'opus', requested_model: 'claude-opus-5-6' } });
    expect(card.querySelector('.sf-user-card__current')?.textContent?.trim()).toBe(
      'Currently: opus, requested claude-opus-5-6',
    );
  });

  it('shows the account recorded on the message, never the live one', async () => {
    const live = { ...recorded, account: 'claude-home', profile_revision: '14' };
    const own = { ...recorded, account: 'claude-work', profile_revision: '13' };
    const { el } = await setup({ metadata: live }, { metadata: { sender_metadata: own } });
    const { card } = await openFromAvatar(el);
    expect(Object.keys(rows(card))).toEqual(['Model', 'Provider', 'Account', 'Harness', 'Runtime']);
    expect(rows(card).Account).toBe('claude-work');

    for (const metadata of [{ sender_metadata: recorded }, undefined]) {
      const older = await setup({ metadata: live }, { metadata });
      const { card: olderCard } = await openFromAvatar(older.el);
      expect(Object.keys(rows(olderCard))).toEqual(['Model', 'Provider', 'Harness', 'Runtime']);
      expect(olderCard.textContent).not.toContain('claude-home');
    }
  });

  it('updates while open on user.updated and presence events', async () => {
    const { el, client } = await setup({ metadata: recorded }, { metadata: { sender_metadata: recorded } });
    const { card } = await openFromAvatar(el);
    expect(card.textContent).not.toContain('Currently:');

    client._emit('user.updated', { username: 'helper', metadata: { model: 'model-b' } });
    client._emit('presence', { username: 'helper', status: 'online', state: 'idle' });
    expect(card.querySelector('.sf-user-card__current')?.textContent).toBe('Currently: model-b');
    expect(rows(card).Model).toBe('model-a');
    expect(card.querySelector('.sf-user-card__status')?.textContent).toContain('Idle');

    client._emit('user.updated', { username: 'helper', metadata: null });
    expect(card.querySelector('.sf-user-card__current')).toBeNull();
  });

  it('renders values as plain text', async () => {
    const markup = '<img src=x onerror=alert(1)> **bold**';
    const { el } = await setup({}, { metadata: { sender_metadata: { model: markup } } });
    const { card } = await openFromAvatar(el);
    expect(rows(card).Model).toBe(markup);
    expect(card.querySelector('img, strong')).toBeNull();
  });
});
