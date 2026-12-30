// SPDX-License-Identifier: Apache-2.0
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { render } from '@solidjs/web';
import { flush } from 'solid-js';
import type { User, WakeAgent } from '@workfort/sharkfin-client';
import { WakeAgentsDialog } from '../../src/components/wake-agents-dialog';
import { flushPromises } from '../helpers';

const client = vi.hoisted(() => ({ listWakeAgents: vi.fn(), addWakeAgent: vi.fn(), removeWakeAgent: vi.fn() }));
vi.mock('../../src/client', () => ({ getClient: () => client }));

const agent = (username: string, eligible = true): WakeAgent => ({
  identityId: `id-${username}`,
  username,
  eligible,
  createdAt: '2026-12-30T08:00:00Z',
});
// As many as a large server has.
const users: User[] = [
  { username: 'alice', type: 'user', online: true },
  ...Array.from({ length: 1000 }, (_, i) => ({ username: `agent-${i}`, type: 'agent', online: false })),
];

async function settle() {
  await flushPromises();
  flush();
}

async function open() {
  const el = document.createElement('div');
  render(() => <WakeAgentsDialog open={true} channel="u-ops" users={users} onClose={() => {}} />, el);
  await settle();
  const button = (label: string) =>
    Array.from(el.querySelectorAll('void-button')).find((b) => b.textContent?.trim() === label) as HTMLElement;
  return {
    el,
    click: async (label: string) => {
      button(label).dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
      await settle();
    },
    type: async (value: string) => {
      el.querySelector('void-input')!.dispatchEvent(new CustomEvent('void-input', { detail: { value }, bubbles: true }));
      await settle();
    },
    matches: () => Array.from(el.querySelectorAll('.sf-wake-agents__matches void-list-item')),
    rows: () => Array.from(el.querySelectorAll('.sf-wake-agents__row')).map((r) => r.textContent?.replace(/\s+/g, ' ').trim()),
  };
}

describe('WakeAgentsDialog', () => {
  beforeEach(() => {
    client.listWakeAgents.mockReset().mockResolvedValue({ agents: [] });
    client.addWakeAgent.mockReset().mockResolvedValue(agent('agent-7'));
    client.removeWakeAgent.mockReset().mockResolvedValue(undefined);
  });

  it('says when no agents wake', async () => {
    const { el } = await open();
    expect(el.querySelector('void-dialog-title')?.textContent).toBe('Wake agents');
    expect(el.textContent).toContain('Wake sleeping agents when a person posts here without mentioning them.');
    expect(el.textContent).toContain('No agents wake on messages here.');
  });

  it('lists every page, marks agents that are no longer eligible, and removes one', async () => {
    client.listWakeAgents
      .mockResolvedValueOnce({ agents: [agent('agent-1')], nextCursor: 'n' })
      .mockResolvedValueOnce({ agents: [agent('agent-2', false)] });
    const { rows, click } = await open();
    expect(client.listWakeAgents.mock.calls).toEqual([
      ['u-ops', { limit: 200, cursor: undefined }],
      ['u-ops', { limit: 200, cursor: 'n' }],
    ]);
    expect(rows()).toEqual(['agent-1 Remove', 'agent-2 No longer eligible Remove'].map((r) => expect.stringMatching(r.replace(/ /g, ' ?'))));
    await click('Remove');
    expect(client.removeWakeAgent).toHaveBeenCalledWith('u-ops', 'agent-1');
    expect(rows()).toEqual([]);
  });

  it('finds agents by name, a few at a time and no people, and adds the chosen one', async () => {
    const { el, type, click, matches } = await open();
    await click('Add');
    expect(el.textContent).toContain('Choose an agent first.');
    expect(client.addWakeAgent).not.toHaveBeenCalled();
    await type('ali');
    expect(matches()).toHaveLength(0);
    await type('agent');
    expect(matches()).toHaveLength(8);
    await type('NT-99');
    matches()[0]!.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
    await settle();
    client.listWakeAgents.mockResolvedValue({ agents: [agent('agent-99')] });
    await click('Add');
    expect(client.addWakeAgent).toHaveBeenCalledWith('u-ops', 'agent-99');
    expect(el.querySelector('.sf-wake-agents__row')?.textContent).toContain('agent-99');
  });

  it('says when loading or a change fails', async () => {
    client.listWakeAgents.mockRejectedValueOnce(new Error('internal text'));
    const { el, type, click } = await open();
    expect(el.textContent).toContain('Could not load wake agents.');
    client.addWakeAgent.mockRejectedValue(new Error('internal text'));
    await type('agent-7');
    await click('Add');
    expect(el.textContent).toContain('Could not update wake agents.');
    expect(el.textContent).not.toContain('internal text');
  });
});
