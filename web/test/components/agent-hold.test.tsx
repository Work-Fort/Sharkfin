// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, beforeAll, afterEach, vi } from 'vitest';
import { createRoot } from 'solid-js';
import { render } from '@solidjs/web';
import '@voidable/ui';
import { SharkfinError, type Hold, type Message as Msg } from '@workfort/sharkfin-client';
import { MessageArea } from '../../src/components/message-area';
import { AgentHoldDialog } from '../../src/components/agent-hold-dialog';
import { createHoldStore } from '../../src/stores/holds';
import { createMockClient, flushPromises } from '../helpers';

const disposers: Array<() => void> = [];
const TARGET = 'worker:wkr_wi_1';

function hold(over: Partial<Hold> = {}): Hold {
  return {
    holdId: 'hld_1',
    generation: 3,
    target: { kind: 'worker', id: 'wkr_wi_1' },
    state: 'holding',
    reason: 'looping on one command',
    actor: { username: 'kaz', kind: 'user' },
    delegate: { username: 'sharkfin', kind: 'service' },
    createdAt: '2026-12-23T09:00:00Z',
    updatedAt: '2026-12-23T09:00:01Z',
    runner: { status: 'unreachable', detail: 'no answer within 5s' },
    vm: { status: 'paused' },
    ...over,
  };
}

function message(id: number, target?: string): Msg {
  return {
    id, channel: 'dev', from: 'helper', fromType: 'agent', body: `m${id}`, sentAt: `2026-03-15T09:00:0${id}Z`,
    metadata: { sender_metadata: { model: 'model-a', ...(target ? { hold_target: target } : {}) } },
  };
}

interface Options {
  active?: Hold;
  perms?: string[];
  messages?: Msg[];
}

function setup({ active, perms = ['agent_control:hold', 'agent_control:release'], messages = [message(1, TARGET)] }: Options = {}) {
  const client = createMockClient();
  client.users.mockResolvedValue([]);
  client.agentHold.mockResolvedValue(active);
  const store = createRoot((dispose) => {
    disposers.push(dispose);
    return createHoldStore(client, (p) => perms.includes(p));
  });
  const el = document.createElement('div');
  document.body.appendChild(el);
  disposers.push(() => el.remove());
  disposers.push(
    render(
      () => (
        <>
          <MessageArea
            channel="dev"
            messages={messages}
            agentControl={store}
            usersByName={new Map([['helper', { username: 'helper', type: 'agent', online: true, state: 'working' }]])}
          />
          <AgentHoldDialog control={store} />
        </>
      ),
      el,
    ),
  );
  return { el, client, store };
}

async function open(el: HTMLElement, index = 0) {
  await flushPromises();
  el.querySelectorAll<HTMLElement>('.sf-msg__avatar')[index]!.focus();
  await flushPromises();
  await flushPromises();
  return el.querySelector<HTMLElement>('.sf-user-card')!;
}

const button = (root: Element, text: string) =>
  [...root.querySelectorAll<HTMLElement>('void-button')].find((b) => b.textContent?.trim() === text);

async function click(root: Element, text: string) {
  button(root, text)!.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
  await flushPromises();
}

const dialog = (el: Element) => el.querySelector<HTMLElement>('.sf-hold-dialog')!;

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

describe('hold state on the card', () => {
  for (const [state, label] of [
    ['accepted', 'Hold requested'],
    ['holding', 'Holding'],
    ['quiesced', 'Stopped'],
    ['partial', 'Partly stopped'],
    ['paused_unconfirmed', 'Paused, not confirmed'],
    ['released', 'Released'],
    ['draining_vm', 'draining_vm'],
  ] as const) {
    it(`shows ${state} as "${label}"`, async () => {
      const { el, client } = setup();
      const card = await open(el);
      client._emit('hold.changed', hold({ state }));
      expect(card.querySelector('.sf-hold__state')?.textContent).toBe(label);
      // The presence pill follows an open hold and goes back to presence after it.
      expect(card.querySelector('.sf-user-card__status')?.textContent).toContain(state === 'released' ? 'Working' : label);
      if (state === 'paused_unconfirmed') expect(card.textContent).not.toContain('Stopped');
    });
  }

  it('shows who holds it, why, since when and how delivery went', async () => {
    const { el, client } = setup({ active: hold() });
    const card = await open(el);
    expect(client.agentHold.mock.calls).toEqual([[1]]);
    const text = card.querySelector('.sf-hold')!.textContent!;
    expect(text).toContain('kaz via sharkfin');
    expect(text).toContain('looping on one command');
    expect(text).toContain('unreachable: no answer within 5s');
    expect(text).toContain('paused');
    expect(text).toContain(TARGET);
    expect(card.querySelector('.sf-hold time')?.getAttribute('datetime')).toBe('2026-12-23T09:00:00Z');
    expect(button(card, 'Release')).toBeTruthy();
    expect(button(card, 'Interrupt & hold')).toBeUndefined();
  });

  it('ignores events for other targets and events that arrive late', async () => {
    const { el, client } = setup({ active: hold() });
    const card = await open(el);
    const state = () => card.querySelector('.sf-hold__state')?.textContent;
    client._emit('hold.changed', hold({ target: { kind: 'worker', id: 'wkr_wi_2' }, state: 'quiesced', generation: 9 }));
    client._emit('hold.changed', hold({ state: 'accepted', updatedAt: '2026-12-23T09:00:00Z' }));
    client._emit('hold.changed', hold({ state: 'released', generation: 2, updatedAt: '2026-12-23T10:00:00Z' }));
    expect(state()).toBe('Holding');
    client._emit('hold.changed', hold({ state: 'released', updatedAt: '2026-12-23T09:01:00Z' }));
    client._emit('hold.changed', hold({ state: 'quiesced', updatedAt: '2026-12-23T09:02:00Z' }));
    expect(state()).toBe('Released');
    expect(button(card, 'Interrupt & hold')).toBeTruthy();
  });

  it('keeps an event that overtakes the answer to opening the card', async () => {
    const { el, client } = setup();
    let answer!: (h: Hold | undefined) => void;
    client.agentHold.mockReturnValue(new Promise((r) => (answer = r)));
    const card = await open(el);
    client._emit('hold.changed', hold({ state: 'accepted' }));
    answer(undefined);
    await flushPromises();
    expect(card.querySelector('.sf-hold__state')?.textContent).toBe('Hold requested');
  });

  it('reads the hold again after a reconnect', async () => {
    const { el, client } = setup({ active: hold() });
    const card = await open(el);
    client.agentHold.mockResolvedValue(undefined);
    client._emit('reconnect');
    await flushPromises();
    expect(card.querySelector('.sf-hold__state')).toBeNull();
  });
});

describe('who sees the buttons', () => {
  it('nobody without the permission, and nothing is asked', async () => {
    const { el, client } = setup({ perms: ['history'], active: hold() });
    const card = await open(el);
    expect(card.querySelector('.sf-hold')).toBeNull();
    expect(client.agentHold).not.toHaveBeenCalled();
  });

  it('each permission shows its own button', async () => {
    const holdOnly = setup({ perms: ['agent_control:hold'], active: hold() });
    expect(button(await open(holdOnly.el), 'Release')).toBeUndefined();
    const releaseOnly = setup({ perms: ['agent_control:release'] });
    expect(button(await open(releaseOnly.el), 'Interrupt & hold')).toBeUndefined();
  });

  it('no target on the message means no buttons, whatever the username', async () => {
    for (const target of [undefined, 'worker:*', 'vm:1']) {
      const { el, client } = setup({ messages: [message(1, target)] });
      expect((await open(el)).querySelector('.sf-hold')).toBeNull();
      expect(client.agentHold).not.toHaveBeenCalled();
    }
  });

  it('gives messages of two workers that share a name a card each', async () => {
    const { el, client } = setup({ messages: [message(1, TARGET), message(2, TARGET), message(3, 'worker:wkr_wi_2')] });
    await flushPromises();
    expect(el.querySelectorAll('.sf-msg__avatar')).toHaveLength(2);
    await open(el, 1);
    expect(client.agentHold.mock.calls).toEqual([[3]]);
  });
});

describe('holding', () => {
  async function ask(el: HTMLElement, reason: string) {
    await click(await open(el), 'Interrupt & hold');
    dialog(el).querySelector('void-textarea')!.dispatchEvent(
      new CustomEvent('void-input', { detail: { value: reason }, bubbles: true }),
    );
    await flushPromises();
  }

  it('sends the typed reason for the target of this message', async () => {
    const { el, client } = setup();
    client.holdAgent.mockResolvedValue({ created: true, hold: hold({ state: 'accepted' }) });
    await ask(el, 'looping');
    expect(client.holdAgent).not.toHaveBeenCalled();
    expect(dialog(el).textContent).toContain(TARGET);
    await click(dialog(el), 'Interrupt & hold');
    expect(client.holdAgent.mock.calls).toEqual([[1, 'looping']]);
    expect(dialog(el).hasAttribute('open')).toBe(false);
  });

  it('confirms nothing until Flow has answered for the target', async () => {
    const { el, client } = setup();
    const card = await open(el);
    let answer!: (h: Hold | undefined) => void;
    client.agentHold.mockReturnValue(new Promise((r) => (answer = r)));
    await click(card, 'Interrupt & hold');
    expect(dialog(el).textContent).toContain('Asking Workflows…');
    expect(dialog(el).textContent).not.toContain(TARGET);
    expect(button(dialog(el), 'Interrupt & hold')?.hasAttribute('disabled')).toBe(true);
    answer(undefined);
    await flushPromises();
    expect(dialog(el).textContent).toContain(TARGET);
    expect(button(dialog(el), 'Interrupt & hold')?.hasAttribute('disabled')).toBe(false);
  });

  it('keeps Hold disabled when Flow cannot answer for the target', async () => {
    const { el, client } = setup();
    client.agentHold.mockRejectedValue(new SharkfinError('Workflows could not be reached or did not answer.', 502));
    const card = await open(el);
    expect(card.querySelector('[role="alert"]')?.textContent).toContain('Workflows could not be reached');
    expect(card.textContent).not.toContain(TARGET);
    await click(card, 'Interrupt & hold');
    await flushPromises();
    expect(dialog(el).textContent).toContain('Nothing can be held until Workflows answers.');
    expect(dialog(el).textContent).toContain('Workflows could not be reached');
    expect(dialog(el).textContent).not.toContain(TARGET);
    expect(button(dialog(el), 'Interrupt & hold')?.hasAttribute('disabled')).toBe(true);
    await click(dialog(el), 'Interrupt & hold');
    expect(client.holdAgent).not.toHaveBeenCalled();
    expect(client.agentHold).toHaveBeenCalledTimes(2); // the card and the dialog, once each
  });

  it('shows a hold that was opened since the card was', async () => {
    const { el, client } = setup();
    const card = await open(el);
    client.agentHold.mockResolvedValue(hold({ actor: { username: 'alex' } }));
    await click(card, 'Interrupt & hold');
    await flushPromises();
    expect(dialog(el).textContent).toContain('Already on hold by alex');
    expect(button(dialog(el), 'Interrupt & hold')).toBeUndefined();
  });

  it('shows the hold that was already open and who holds it', async () => {
    const { el, client } = setup();
    client.holdAgent.mockResolvedValue({ created: false, hold: hold({ actor: { username: 'alex' } }) });
    await ask(el, 'mine');
    await click(dialog(el), 'Interrupt & hold');
    expect(dialog(el).hasAttribute('open')).toBe(true);
    expect(dialog(el).textContent).toContain('Already on hold by alex');
    expect(button(dialog(el), 'Interrupt & hold')).toBeUndefined();
  });

  it('says when Chat itself cannot be reached', async () => {
    const { el, client } = setup();
    client.holdAgent.mockRejectedValue(new TypeError('Failed to fetch'));
    await ask(el, 'x');
    await click(dialog(el), 'Interrupt & hold');
    await flushPromises();
    expect(dialog(el).textContent).toContain('Chat could not be reached. Nothing was tried again.');
  });

  it('shows a failure and does not try again', async () => {
    const { el, client } = setup();
    client.holdAgent.mockRejectedValue(new SharkfinError('Workflows could not be reached or did not answer.', 502));
    await ask(el, 'x');
    await click(dialog(el), 'Interrupt & hold');
    await flushPromises();
    expect(dialog(el).textContent).toContain('Workflows could not be reached');
    expect(client.holdAgent).toHaveBeenCalledTimes(1);
    // What the person typed stays, to try again with.
    expect((dialog(el).querySelector('void-textarea') as HTMLElement & { value: string }).value).toBe('x');
  });
});

describe('releasing', () => {
  it('names the generation the card shows', async () => {
    const { el, client } = setup({ active: hold() });
    client.releaseAgent.mockResolvedValue(hold({ state: 'released', updatedAt: '2026-12-23T09:05:00Z' }));
    const card = await open(el);
    await click(card, 'Release');
    expect(client.releaseAgent.mock.calls).toEqual([[1, 'hld_1', 3]]);
    expect(card.querySelector('.sf-hold__state')?.textContent).toBe('Released');
  });

  it('says the hold changed and reloads the card from the answer', async () => {
    const { el, client } = setup({ active: hold() });
    client.releaseAgent.mockRejectedValue(
      new SharkfinError('conflict', 409, undefined, {
        code: 'stale_generation',
        hold: hold({ holdId: 'hld_2', generation: 4, state: 'quiesced', actor: { username: 'alex' } }),
      }),
    );
    const card = await open(el);
    await click(card, 'Release');
    expect(card.textContent).toContain('This hold changed');
    expect(card.querySelector('.sf-hold__state')?.textContent).toBe('Stopped');
    expect(card.textContent).toContain('alex');
    expect(client.releaseAgent).toHaveBeenCalledTimes(1);
    client.releaseAgent.mockResolvedValue(hold({ holdId: 'hld_2', generation: 4, state: 'released' }));
    await click(card, 'Release');
    expect(client.releaseAgent).toHaveBeenLastCalledWith(1, 'hld_2', 4);
    expect(card.textContent).not.toContain('This hold changed');
  });

  it('shows a failure and does not try again', async () => {
    const { el, client } = setup({ active: hold() });
    client.releaseAgent.mockRejectedValue(new SharkfinError('Workflows refused the request: forbidden', 403));
    const card = await open(el);
    await click(card, 'Release');
    expect(card.querySelector('[role="alert"]')?.textContent).toContain('Workflows refused the request: forbidden');
    expect(card.querySelector('.sf-hold__state')?.textContent).toBe('Holding');
    expect(client.releaseAgent).toHaveBeenCalledTimes(1);
  });
});
