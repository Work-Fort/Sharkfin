// SPDX-License-Identifier: Apache-2.0
import { For, Show, createEffect, createSignal } from 'solid-js';
import { CHANNEL_NAME_RE } from '../lib/channel-name';
import { errorText } from '../lib/error-text';
import { voidEvents } from '../lib/void-events';

interface ChannelAliasesProps {
  open: boolean;
  channel: string;
  aliases: string[];
  onAdd: (alias: string) => Promise<void>;
  onRemove: (alias: string) => Promise<void>;
}

/** The other names that open a channel. Each change is saved at once. */
export function ChannelAliases(props: ChannelAliasesProps) {
  const [alias, setAlias] = createSignal('');
  const [saving, setSaving] = createSignal(false);
  const [error, setError] = createSignal('');

  createEffect(
    () => (props.open ? props.channel : undefined),
    (channel) => {
      if (channel === undefined) return;
      setAlias('');
      setError('');
      setSaving(false);
    },
  );

  const trimmed = () => alias().trim().replace(/^#/, '');
  const valid = () => CHANNEL_NAME_RE.test(trimmed());

  async function save(change: () => Promise<void>) {
    if (saving()) return;
    setSaving(true);
    setError('');
    try {
      await change();
    } catch (err) {
      setError(errorText(err, 'Failed to change the aliases.'));
    } finally {
      setSaving(false);
    }
  }

  const add = () => {
    if (!valid()) return;
    const name = trimmed();
    void save(async () => {
      await props.onAdd(name);
      setAlias('');
    });
  };

  return (
    <>
      <void-divider />
      <div class="sf-aliases__title">Aliases</div>
      <Show when={props.aliases.length > 0}>
        <void-list class="sf-aliases" aria-label="Aliases">
          <For each={props.aliases}>
            {(name) => (
              <void-list-item data-alias={name}>
                <span class="sf-picker__name">#{name}</span>
                <void-button
                  size="sm"
                  variant="ghost"
                  aria-label={`Remove alias #${name}`}
                  disabled={saving() || undefined}
                  ref={voidEvents('void-button', { 'void-click': () => void save(() => props.onRemove(name)) })}
                >
                  Remove
                </void-button>
              </void-list-item>
            )}
          </For>
        </void-list>
      </Show>
      <div class="sf-aliases__add">
        <void-field label="Add an alias">
          <void-input
            placeholder="other-name"
            value={alias()}
            ref={voidEvents('void-input', {
              'void-input': (e) => {
                setAlias(e.detail.value);
                if (error()) setError('');
              },
            })}
            onKeyDown={(e) => {
              if (e.key === 'Enter') add();
            }}
          />
        </void-field>
        <void-button
          variant="outline"
          disabled={!valid() || saving() || undefined}
          ref={voidEvents('void-button', { 'void-click': add })}
        >
          Add
        </void-button>
      </div>
      <Show when={error()}>
        <void-alert color="error">
          <void-alert-description>{error()}</void-alert-description>
        </void-alert>
      </Show>
      <div class="sf-muted">
        {trimmed() && !valid()
          ? 'Use 1–64 characters: letters, numbers, - or _.'
          : 'Links with an alias open this channel. They stop working when you remove it.'}
      </div>
    </>
  );
}
