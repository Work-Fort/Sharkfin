// SPDX-License-Identifier: Apache-2.0
// Slash commands through Scope's command bridge: the command list, and the cards their results
// show as. Cards are only visible to you and kept in memory per channel (never sent to the server)
// until shared to the channel.
import { createSignal, type Accessor } from 'solid-js';
import {
  buildCommandCardMetadata,
  currentFortForCommands,
  getCommandBridge,
  isShareable,
  resolveCommand,
  shareBody,
  type CardResult,
  type CommandCardEnvelope,
  type SlashCommandDescriptor,
  type SlashCommandResult,
  type WorkFortCommandBridge,
} from '../lib/commands';

export interface CommandCardEntry {
  id: string;
  channel: string;
  /** The command's name as the bridge knows it (an alias resolved). */
  command: string;
  args: string;
  /** When the card was added (ms): its place among the channel's messages. */
  at: number;
  /** When its result came (ms). */
  resultAt?: number;
  loading: boolean;
  result?: SlashCommandResult;
  sharing?: boolean;
  shareError?: string;
}

export interface RunCommandRequest {
  channel: string;
  name: string;
  args: string;
  share?: boolean;
}

export type SendCard = (channel: string, body: string, metadata: CommandCardEnvelope) => Promise<unknown>;

export interface CommandStoreOptions {
  getBridge?: () => WorkFortCommandBridge | undefined;
  send?: SendCard;
  now?: () => number;
}

function errorMessage(err: unknown, fallback: string): string {
  return err instanceof Error && err.message ? err.message : fallback;
}

function failure(err: unknown): SlashCommandResult {
  return { ok: false, code: 'failed', message: errorMessage(err, 'The command failed.') };
}

const SHARE_FAILED = 'Could not share to the channel.';

export function createCommandStore(opts: CommandStoreOptions = {}) {
  const bridgeOf = opts.getBridge ?? getCommandBridge;
  const now = opts.now ?? Date.now;
  let send: SendCard | undefined = opts.send;
  const [commands, setCommands] = createSignal<readonly SlashCommandDescriptor[]>([]);
  const [cards, setCardsSignal] = createSignal<CommandCardEntry[]>([]);
  /** What cards() will be once written: a signal read lags its write until Solid flushes. */
  let current: CommandCardEntry[] = [];
  const setCards = (fn: (list: CommandCardEntry[]) => CommandCardEntry[]) => {
    current = fn(current);
    setCardsSignal(current);
  };
  let listGen = 0;
  let seq = 0;

  async function refreshCommands(): Promise<void> {
    const bridge = bridgeOf();
    const gen = ++listGen;
    if (!bridge) {
      setCommands([]);
      return;
    }
    try {
      const list = await bridge.list({ fort: currentFortForCommands() });
      if (gen !== listGen) return;
      setCommands(Array.isArray(list) ? list.filter((c) => c && typeof c.name === 'string' && c.name) : []);
    } catch {
      if (gen === listGen) setCommands([]);
    }
  }

  /** Loads the list and follows the bridge's changes. Returns the unsubscribe. */
  function watchCommands(): () => void {
    const bridge = bridgeOf();
    void refreshCommands();
    if (!bridge || typeof bridge.subscribe !== 'function') return () => {};
    let unsub: (() => void) | undefined;
    try {
      unsub = bridge.subscribe(() => void refreshCommands());
    } catch {
      unsub = undefined;
    }
    return () => {
      listGen++;
      try {
        unsub?.();
      } catch {
        /* ignore */
      }
    };
  }

  const update = (id: string, patch: Partial<CommandCardEntry>) =>
    setCards((list) => list.map((c) => (c.id === id ? { ...c, ...patch } : c)));
  const remove = (id: string) => setCards((list) => list.filter((c) => c.id !== id));
  const find = (id: string) => current.find((c) => c.id === id);

  async function execute(name: string, args: string, channel: string): Promise<SlashCommandResult> {
    const bridge = bridgeOf();
    if (!bridge) return { ok: false, code: 'unavailable', message: 'Commands are only available in WorkFort.' };
    try {
      const result = await bridge.execute(name, args, { fort: currentFortForCommands(), channel });
      return result && typeof result === 'object' ? result : failure(null);
    } catch (err) {
      return failure(err);
    }
  }

  async function postCard(channel: string, command: string, result: CardResult): Promise<void> {
    if (!send) throw new Error('Sharing is not available.');
    const body = shareBody(result);
    await send(channel, body, buildCommandCardMetadata(command, result, body, resolveCommand(commands(), command)));
  }

  /**
   * Runs a command. A navigation leaves no card; `share` posts a shareable result to the channel;
   * everything else (errors included) shows as a card only visible to you.
   */
  async function runCommand(req: RunCommandRequest): Promise<SlashCommandResult> {
    const known = resolveCommand(commands(), req.name);
    const command = known?.name ?? req.name;
    const id = `cmd-${now()}-${++seq}`;
    setCards((list) => [
      ...list,
      { id, channel: req.channel, command, args: req.args, at: now(), loading: true },
    ]);
    const result = await execute(command, req.args, req.channel);
    if (result.ok && result.kind === 'navigate') {
      remove(id);
      return result;
    }
    if (req.share && isShareable(result)) {
      try {
        await postCard(req.channel, command, result);
        remove(id);
        return result;
      } catch (err) {
        update(id, { loading: false, result, resultAt: now(), shareError: errorMessage(err, SHARE_FAILED) });
        return result;
      }
    }
    update(id, { loading: false, result, resultAt: now() });
    return result;
  }

  /**
   * Runs a card's command again and shows the new result in its place. `argsOverride` replaces the
   * card's args (/armory refreshes with the search typed in the card).
   */
  async function refreshCard(id: string, argsOverride?: string): Promise<void> {
    const card = find(id);
    if (!card || card.loading) return;
    const args = argsOverride ?? card.args;
    update(id, { loading: true, shareError: undefined, args });
    const result = await execute(card.command, args, card.channel);
    if (!find(id)) return;
    if (result.ok && result.kind === 'navigate') {
      remove(id);
      return;
    }
    update(id, { loading: false, result, resultAt: now() });
  }

  /** Posts a card's result to its channel; the card goes once posted. */
  async function shareCard(id: string): Promise<void> {
    const card = find(id);
    if (!card || card.sharing || !card.result || !isShareable(card.result)) return;
    update(id, { sharing: true, shareError: undefined });
    try {
      await postCard(card.channel, card.command, card.result);
      remove(id);
    } catch (err) {
      update(id, { sharing: false, shareError: errorMessage(err, SHARE_FAILED) });
    }
  }

  const cardsFor = (channel: string): CommandCardEntry[] => cards().filter((c) => c.channel === channel);

  return {
    commands: commands as Accessor<readonly SlashCommandDescriptor[]>,
    cards: cards as Accessor<CommandCardEntry[]>,
    cardsFor,
    refreshCommands,
    watchCommands,
    runCommand,
    refreshCard,
    shareCard,
    dismissCard: remove,
    setSender(fn: SendCard | undefined) {
      send = fn;
    },
    /** The bridge's completions for a command's argument. */
    complete(name: string, query: string, ctx: { channel?: string; signal?: AbortSignal }) {
      const bridge = bridgeOf();
      if (!bridge?.complete) return Promise.resolve([]);
      return bridge.complete(name, query, { fort: currentFortForCommands(), ...ctx });
    },
  };
}

export type CommandStore = ReturnType<typeof createCommandStore>;

let shared: CommandStore | null = null;
/** The app's command store (module level, so it outlives Chat remounts like the other stores). */
export function getCommandStore(): CommandStore {
  shared ??= createCommandStore();
  return shared;
}
