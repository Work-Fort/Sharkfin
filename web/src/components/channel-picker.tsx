// SPDX-License-Identifier: Apache-2.0
import { For, Show, createMemo, createSignal } from 'solid-js';
import { voidEvents } from '../lib/void-events';

export interface ChannelChoice {
  uuid: string;
  label: string;
}

/** Only this many matches are drawn: a server can have thousands of channels. */
const SHOWN = 8;

/** Picks one channel by searching for its name. */
export function ChannelPicker(props: {
  label: string;
  choices: ChannelChoice[];
  value: ChannelChoice | null;
  onChange: (choice: ChannelChoice | null) => void;
}) {
  const [query, setQuery] = createSignal('');
  const found = createMemo(() => {
    const q = query().trim().replace(/^[#@]/, '').toLowerCase();
    return q ? props.choices.filter((c) => c.label.toLowerCase().includes(q)) : [];
  });
  return (
    <div class="sf-channel-picker">
      <Show
        when={props.value}
        fallback={
          <>
            <void-field label={props.label}>
              <void-input
                type="search"
                size="sm"
                aria-label={props.label}
                placeholder="Search channels"
                value={query()}
                ref={voidEvents('void-input', { 'void-input': (e) => setQuery(e.detail.value) })}
              />
            </void-field>
            <Show when={query().trim()}>
              <Show when={found().length > 0} fallback={<div class="sf-muted">No channels match.</div>}>
                <void-list class="sf-channel-picker__list" aria-label="Matching channels">
                  <For each={found().slice(0, SHOWN)} keyed={(c) => c.uuid}>
                    {(c) => (
                      <void-list-item
                        interactive
                        ref={voidEvents('void-list-item', {
                          'void-click': () => {
                            setQuery('');
                            props.onChange(c());
                          },
                        })}
                      >
                        {c().label}
                      </void-list-item>
                    )}
                  </For>
                </void-list>
                <Show when={found().length > SHOWN}>
                  <div class="sf-muted">{`${(found().length - SHOWN).toLocaleString()} more match. Type more of the name.`}</div>
                </Show>
              </Show>
            </Show>
          </>
        }
      >
        {(value) => (
          <div class="sf-channel-picker__value">
            <span class="sf-directory__name">{value().label}</span>
            <void-button
              size="sm"
              variant="ghost"
              aria-label={`${props.label}: clear ${value().label}`}
              ref={voidEvents('void-button', { 'void-click': () => props.onChange(null) })}
            >
              Clear
            </void-button>
          </div>
        )}
      </Show>
    </div>
  );
}
