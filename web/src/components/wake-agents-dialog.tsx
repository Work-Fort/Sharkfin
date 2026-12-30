// SPDX-License-Identifier: Apache-2.0
import { For, Show, createEffect, createMemo, createSignal, onCleanup } from 'solid-js';
import type { User, WakeAgent } from '@workfort/sharkfin-client';
import { getClient } from '../client';
import { voidEvents } from '../lib/void-events';
import { Problem } from './settings-parts';

/** Only this many matches are drawn: a server can have thousands of agents. */
const SHOWN = 8;

interface WakeAgentsDialogProps {
  open: boolean;
  /** UUID, or name while the UUID isn't known. */
  channel: string;
  users: User[];
  onClose: () => void;
}

/** Which agents a person's post in the channel wakes while they are offline. For operators. */
export function WakeAgentsDialog(props: WakeAgentsDialogProps) {
  const [agents, setAgents] = createSignal<WakeAgent[] | null>(null);
  const [query, setQuery] = createSignal('');
  const [busy, setBusy] = createSignal(false);
  const [error, setError] = createSignal('');

  // Counts openings and changes of channel: the answer to an earlier one is dropped.
  let session = 0;
  onCleanup(() => {
    session = -1;
  });

  async function load(channel: string, mine: number) {
    try {
      const all: WakeAgent[] = [];
      let cursor: string | undefined;
      do {
        const page = await getClient().listWakeAgents(channel, { limit: 200, cursor });
        if (mine !== session) return;
        all.push(...page.agents);
        cursor = page.nextCursor;
      } while (cursor);
      setAgents(all);
    } catch {
      if (mine === session) setError('Could not load wake agents.');
    }
  }

  createEffect(
    () => (props.open ? props.channel : ''),
    (channel) => {
      const mine = ++session;
      setAgents(null);
      setQuery('');
      setError('');
      setBusy(false);
      if (channel) void load(channel, mine);
    },
  );

  const typed = () => query().trim().replace(/^@/, '').toLowerCase();
  const choices = createMemo(() => {
    const listed = new Set((agents() ?? []).map((a) => a.username));
    return props.users.filter((u) => u.type === 'agent' && !listed.has(u.username));
  });
  const chosen = createMemo(() => choices().find((u) => u.username.toLowerCase() === typed()));
  const found = createMemo(() =>
    typed() && !chosen() ? choices().filter((u) => u.username.toLowerCase().includes(typed())).slice(0, SHOWN) : [],
  );

  async function change(run: (channel: string) => Promise<unknown>, done?: () => void) {
    if (busy()) return;
    const mine = session;
    const channel = props.channel;
    setBusy(true);
    setError('');
    try {
      await run(channel);
      if (mine !== session) return;
      done?.();
      await load(channel, mine);
    } catch {
      if (mine === session) setError('Could not update wake agents.');
    } finally {
      if (mine === session) setBusy(false);
    }
  }

  function add() {
    const agent = chosen();
    if (!agent) {
      setError('Choose an agent first.');
      return;
    }
    void change((channel) => getClient().addWakeAgent(channel, agent.username), () => setQuery(''));
  }

  return (
    <void-dialog
      size="sm"
      class="sf-wake-agents"
      open={props.open || undefined}
      ref={voidEvents('void-dialog', { 'void-close': () => props.onClose() })}
    >
      <void-dialog-title>Wake agents</void-dialog-title>
      <void-dialog-body>
        <void-stack gap="inside">
          <div class="sf-settings__desc">Wake sleeping agents when a person posts here without mentioning them.</div>
          <Problem text={error()} />
          <div class="sf-wake-agents__add">
            <void-field label="Agent">
              <void-input
                type="search"
                size="sm"
                aria-label="Agent"
                placeholder="Choose an agent"
                value={query()}
                ref={voidEvents('void-input', { 'void-input': (e) => setQuery(e.detail.value) })}
              />
            </void-field>
            <void-button
              size="sm"
              variant="filled"
              disabled={busy() || undefined}
              ref={voidEvents('void-button', { 'void-click': add })}
            >
              Add
            </void-button>
          </div>
          <Show when={found().length > 0}>
            <void-list class="sf-wake-agents__matches" aria-label="Agent">
              <For each={found()} keyed={(u) => u.username}>
                {(u) => (
                  <void-list-item
                    interactive
                    ref={voidEvents('void-list-item', { 'void-click': () => setQuery(u().username) })}
                  >
                    {u().username}
                  </void-list-item>
                )}
              </For>
            </void-list>
          </Show>
          <Show when={agents()}>
            {(list) => (
              <Show when={list().length > 0} fallback={<div class="sf-muted">No agents wake on messages here.</div>}>
                <void-list class="sf-wake-agents__list" dividers aria-label="Wake agents">
                  <For each={list()} keyed={(a) => a.identityId}>
                    {(a) => (
                      <void-list-item>
                        <span class="sf-wake-agents__row">
                          <span class="sf-directory__name">{a().username}</span>
                          <Show when={!a().eligible}>
                            <void-badge size="sm" variant="outline" color="warning">No longer eligible</void-badge>
                          </Show>
                          <void-button
                            size="sm"
                            variant="ghost"
                            aria-label={`Remove ${a().username}`}
                            disabled={busy() || undefined}
                            ref={voidEvents('void-button', {
                              'void-click': () =>
                                void change((channel) => getClient().removeWakeAgent(channel, a().username)),
                            })}
                          >
                            Remove
                          </void-button>
                        </span>
                      </void-list-item>
                    )}
                  </For>
                </void-list>
              </Show>
            )}
          </Show>
        </void-stack>
      </void-dialog-body>
      <void-dialog-actions>
        <void-button variant="ghost" ref={voidEvents('void-button', { 'void-click': () => props.onClose() })}>
          Close
        </void-button>
      </void-dialog-actions>
    </void-dialog>
  );
}
