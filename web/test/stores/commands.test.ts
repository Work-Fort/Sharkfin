// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it, vi } from 'vitest';
import { flush } from 'solid-js';
import { createCommandStore } from '../../src/stores/commands';
import type { SlashCommandResult, WorkFortCommandBridge } from '../../src/lib/commands';

const QUOTAS: SlashCommandResult = {
  ok: true, kind: 'quotas', title: 'LLM quotas', fetchedAt: '2026-12-18T10:00:00Z', data: { pools: [] },
};

function setup(results: SlashCommandResult[] | ((name: string, args: string) => SlashCommandResult)) {
  const queue = Array.isArray(results) ? [...results] : null;
  const execute = vi.fn(async (name: string, args: string) => (queue ? queue.shift()! : (results as any)(name, args)));
  let listener: (() => void) | undefined;
  const bridge: WorkFortCommandBridge = {
    list: vi.fn(async () => [{ name: 'quotas', description: 'q' }, { name: 'workitem', description: 'w', aliases: ['wi'] }]),
    subscribe: vi.fn((cb) => {
      listener = cb;
      return () => (listener = undefined);
    }),
    execute,
  };
  const send = vi.fn(async () => ({ id: 1 }));
  const store = createCommandStore({ getBridge: () => bridge, send });
  return { store, bridge, execute, send, fire: () => listener?.() };
}

describe('command store', () => {
  it('loads the list and refetches on subscribe callbacks', async () => {
    const { store, bridge, fire } = setup([]);
    const stop = store.watchCommands();
    await vi.waitFor(() => expect(store.commands().map((c) => c.name)).toEqual(['quotas', 'workitem']));
    fire();
    await vi.waitFor(() => expect(bridge.list).toHaveBeenCalledTimes(2));
    stop();
  });

  it('shows results as a card only in its channel, and dismisses it', async () => {
    const { store, send } = setup([QUOTAS]);
    await store.runCommand({ channel: 'dev', name: 'quotas', args: '' });
    expect(store.cardsFor('dev')).toHaveLength(1);
    expect(store.cardsFor('other')).toHaveLength(0);
    expect(store.cardsFor('dev')[0]).toMatchObject({ loading: false, result: QUOTAS, command: 'quotas' });
    expect(send).not.toHaveBeenCalled();
    store.dismissCard(store.cardsFor('dev')[0].id);
    flush();
    expect(store.cardsFor('dev')).toHaveLength(0);
  });

  it('resolves aliases before executing', async () => {
    const { store, execute } = setup([{ ok: true, kind: 'navigate', route: '/x' }]);
    store.watchCommands();
    await vi.waitFor(() => expect(store.commands()).toHaveLength(2));
    await store.runCommand({ channel: 'dev', name: 'wi', args: 'wi_1' });
    expect(execute).toHaveBeenCalledWith('workitem', 'wi_1', expect.objectContaining({ channel: 'dev' }));
    expect(store.cardsFor('dev')).toHaveLength(0);
  });

  it('--share posts shareable results with command_card metadata and no card', async () => {
    const { store, send } = setup([QUOTAS]);
    await store.runCommand({ channel: 'dev', name: 'quotas', args: '', share: true });
    expect(store.cardsFor('dev')).toHaveLength(0);
    expect(send).toHaveBeenCalledTimes(1);
    const [channel, body, meta] = send.mock.calls[0] as unknown as [string, string, any];
    expect(channel).toBe('dev');
    expect(body).toContain('LLM quotas');
    expect(meta.command_card).toMatchObject({ version: 1, command: 'quotas', kind: 'quotas', fetched_at: '2026-12-18T10:00:00Z' });
  });

  it('--share with shareable: false shows the card only', async () => {
    const { store, send } = setup([{ ...QUOTAS, shareable: false } as SlashCommandResult]);
    await store.runCommand({ channel: 'dev', name: 'quotas', args: '', share: true });
    expect(send).not.toHaveBeenCalled();
    expect(store.cardsFor('dev')).toHaveLength(1);
  });

  it('errors (returned or thrown) show as a card and never post', async () => {
    const { store, send } = setup((_n, args) => {
      if (args === 'throw') throw new Error('boom');
      return { ok: false, code: 'forbidden', message: 'No access' };
    });
    await store.runCommand({ channel: 'dev', name: 'quotas', args: '', share: true });
    await store.runCommand({ channel: 'dev', name: 'quotas', args: 'throw', share: true });
    expect(send).not.toHaveBeenCalled();
    expect(store.cardsFor('dev').map((c) => c.result)).toEqual([
      { ok: false, code: 'forbidden', message: 'No access' },
      { ok: false, code: 'failed', message: 'boom' },
    ]);
  });

  it('refresh re-runs in place; share posts and removes the card', async () => {
    const second = { ...QUOTAS, fetchedAt: '2026-12-18T11:00:00Z' } as SlashCommandResult;
    const { store, execute, send } = setup([QUOTAS, second]);
    await store.runCommand({ channel: 'dev', name: 'quotas', args: '' });
    const id = store.cardsFor('dev')[0].id;
    await store.refreshCard(id);
    expect(execute).toHaveBeenCalledTimes(2);
    expect(store.cardsFor('dev')).toHaveLength(1);
    expect(store.cardsFor('dev')[0].id).toBe(id);
    expect(store.cardsFor('dev')[0].result).toEqual(second);
    await store.shareCard(id);
    expect(send).toHaveBeenCalledTimes(1);
    expect(store.cardsFor('dev')).toHaveLength(0);
  });

  it('keeps the card with an error when sharing fails', async () => {
    const { store, send } = setup([QUOTAS]);
    send.mockRejectedValueOnce(new Error('offline'));
    await store.runCommand({ channel: 'dev', name: 'quotas', args: '' });
    const id = store.cardsFor('dev')[0].id;
    await store.shareCard(id);
    expect(store.cardsFor('dev')[0]).toMatchObject({ sharing: false, shareError: 'offline' });
  });
  it('refresh with an args override re-runs with the new args and keeps them on the card', async () => {
    const armory = (query: string, status: 'installed' | 'available') => ({
      ok: true, kind: 'armory', query, categories: [], storeRoute: '/forts/home/armory',
      apps: [{ id: 'allot', name: 'allot', version: '1.0.0', tagline: 't', category: 'Ops', author: 'a', license: 'MIT', status, compatible: true, installRoute: '/i' }],
    }) as SlashCommandResult;
    const { store, execute } = setup((_n, args) => armory(args, args === 'allot' ? 'installed' : 'available'));
    await store.runCommand({ channel: 'dev', name: 'armory', args: 'quota' });
    const id = store.cardsFor('dev')[0].id;
    await store.refreshCard(id, 'allot');
    expect(execute).toHaveBeenLastCalledWith('armory', 'allot', expect.objectContaining({ channel: 'dev' }));
    expect(store.cardsFor('dev')[0]).toMatchObject({ args: 'allot', loading: false });
    expect((store.cardsFor('dev')[0].result as any).apps[0].status).toBe('installed');
    // No override: the card's current args.
    await store.refreshCard(id);
    expect(execute).toHaveBeenLastCalledWith('armory', 'allot', expect.anything());
    // An empty override clears them.
    await store.refreshCard(id, '');
    expect(execute).toHaveBeenLastCalledWith('armory', '', expect.anything());
    expect(store.cardsFor('dev')[0].args).toBe('');
  });

  it('/armory --share never posts', async () => {
    const { store, send } = setup([{ ok: true, kind: 'armory', query: '', categories: [], storeRoute: '/a', apps: [], shareable: true } as unknown as SlashCommandResult]);
    await store.runCommand({ channel: 'dev', name: 'armory', args: '', share: true });
    expect(send).not.toHaveBeenCalled();
    expect(store.cardsFor('dev')).toHaveLength(1);
    await store.shareCard(store.cardsFor('dev')[0].id);
    expect(send).not.toHaveBeenCalled();
  });
});
