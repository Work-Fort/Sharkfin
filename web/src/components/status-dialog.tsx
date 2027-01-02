// SPDX-License-Identifier: Apache-2.0
import { For, Show, createEffect, createSignal } from 'solid-js';
import type { MyStatus, SharkfinClient, UserStatus } from '@workfort/sharkfin-client';
import type { CustomMediaStore } from '../stores/custom-media';
import { atLocalTime, formatTime, localDate } from '../lib/date';
import { focusEmojiSearch } from '../lib/emoji-search';
import { errorText } from '../lib/error-text';
import {
  MAX_STATUS_LENGTH,
  STATUS_SUGGESTIONS,
  SUGGESTED_TIMES,
  clearAfterChoices,
  clearAt,
  parseTimeOfDay,
  type ClearAfter,
} from '../lib/user-status';
import { domEvent, voidEvents } from '../lib/void-events';
import { EmojiPicker } from './custom-picker';
import { StatusGlyph } from './status-emoji';

interface StatusDialogProps {
  open: boolean;
  client: Pick<SharkfinClient, 'myStatus' | 'setMyStatus' | 'clearMyStatus'>;
  customMedia?: CustomMediaStore;
  onSaved: (status: MyStatus) => void;
  onClose: () => void;
}

type Emoji = Pick<UserStatus, 'emoji' | 'customEmojiId' | 'customEmojiUrl' | 'customEmojiStillUrl'>;

const PAST = "Pick a time that hasn't passed yet.";

export function StatusDialog(props: StatusDialogProps) {
  const [emoji, setEmoji] = createSignal<Emoji>({});
  /** The text the field was given, and what is in it while the person types. */
  const [text, setText] = createSignal('');
  const [typed, setTyped] = createSignal('');
  const [clearAfter, setClearAfter] = createSignal<ClearAfter>('');
  const [date, setDate] = createSignal('');
  const [time, setTime] = createSignal('');
  const [offline, setOffline] = createSignal(false);
  const [existing, setExisting] = createSignal(false);
  const [ready, setReady] = createSignal(false);
  const [saving, setSaving] = createSignal(false);
  const [pickerOpen, setPickerOpen] = createSignal(false);
  const [error, setError] = createSignal('');
  const [timeError, setTimeError] = createSignal('');
  const [now, setNow] = createSignal(new Date());
  let pickerEl: (HTMLElement & { open: boolean }) | undefined;
  let load = 0;

  /** A moment in the two fields, the time as the person's clock writes it. */
  function setMoment(at: Date) {
    setDate(localDate(at));
    setTime(formatTime(at.toISOString()));
  }

  function fill(mine: MyStatus) {
    const s = mine.status;
    setEmoji(s ? { emoji: s.emoji, customEmojiId: s.customEmojiId, customEmojiUrl: s.customEmojiUrl, customEmojiStillUrl: s.customEmojiStillUrl } : {});
    setText(s?.text ?? '');
    setTyped(s?.text ?? '');
    setClearAfter(s?.expiresAt ? 'date' : '');
    if (s?.expiresAt) setMoment(new Date(s.expiresAt));
    setOffline(mine.appearOffline);
    setExisting(Boolean(s));
  }

  createEffect(
    () => props.open,
    (open) => {
      const mine = ++load;
      if (!open) return;
      setNow(new Date());
      setError('');
      setTimeError('');
      setSaving(false);
      setReady(false);
      fill({ appearOffline: false });
      props.client.myStatus().then(
        (status) => {
          if (mine !== load) return;
          fill(status);
          setReady(true);
        },
        // Saving now could make someone who appears offline visible again.
        (err) => mine === load && setError(errorText(err, 'Your status could not be loaded.')),
      );
    },
  );

  function onText(value: string) {
    setText(value);
    setTyped(value);
    setError('');
    const suggestion = STATUS_SUGGESTIONS.find((s) => s.text === value);
    if (!suggestion) return;
    setEmoji({ emoji: suggestion.emoji });
    setClearAfter(suggestion.clearAfter);
    setTimeError('');
  }

  function onClearAfter(value: ClearAfter) {
    setClearAfter(value);
    setTimeError('');
    // An hour from now, to start from.
    if (value === 'date') setMoment(new Date(Date.now() + 3_600_000));
  }

  /** When to clear the status, or what is wrong with the date and time. */
  function expiry(): { at?: Date; problem?: string } {
    const choice = clearAfter();
    if (choice !== 'date') return { at: clearAt(choice, new Date()) };
    const clock = parseTimeOfDay(time());
    if (!clock) return { problem: `Enter a time such as ${formatTime(atLocalTime(localDate(new Date()), '09:00').toISOString())}.` };
    if (!date()) return { problem: 'Pick a date.' };
    const at = atLocalTime(date(), clock);
    return at.getTime() > Date.now() ? { at } : { problem: PAST };
  }

  function checkTime() {
    const { at, problem } = expiry();
    setTimeError(problem ?? '');
    // "845 pm" is written back as the clock shows it.
    if (at) setTime(formatTime(at.toISOString()));
  }

  const tooLong = () => [...typed().trim()].length > MAX_STATUS_LENGTH;
  const canSave = () => ready() && !saving() && !tooLong();

  async function run(action: () => Promise<MyStatus>) {
    setSaving(true);
    setError('');
    try {
      props.onSaved(await action());
      props.onClose();
    } catch (err) {
      setError(errorText(err, 'Your status could not be saved.'));
    } finally {
      setSaving(false);
    }
  }

  function save() {
    if (!canSave()) return;
    const e = emoji();
    const hasStatus = Boolean(typed().trim() || e.emoji || e.customEmojiId);
    const { at, problem } = hasStatus ? expiry() : {};
    if (problem) {
      setTimeError(problem);
      return;
    }
    void run(() =>
      props.client.setMyStatus({
        text: typed().trim(),
        emoji: e.emoji,
        customEmojiId: e.customEmojiId,
        expiresAt: at,
        appearOffline: offline(),
      }),
    );
  }

  return (
    <void-dialog
      size="sm"
      class="sf-status-dialog"
      open={props.open || undefined}
      ref={voidEvents('void-dialog', {
        'void-close': (e) => {
          // The lists and pickers inside send it too.
          if (e.target === e.currentTarget) props.onClose();
        },
      })}
    >
      <void-dialog-title>Set a status</void-dialog-title>
      <void-dialog-body>
        <div class="sf-status">
          <void-combobox
            class="sf-status__text"
            aria-label="Status"
            allow-custom
            placeholder="What's your status?"
            value={text()}
            error={tooLong() ? `Use at most ${MAX_STATUS_LENGTH} characters.` : ''}
            ref={voidEvents('void-combobox', {
              'void-input': (e) => {
                if (e.target === e.currentTarget) setTyped(e.detail.value);
              },
              'void-change': (e) => {
                if (e.target === e.currentTarget) onText(e.detail.value);
              },
            })}
          >
            <void-combobox-start>
              <void-popover
                side="bottom"
                align="start"
                close-on-select
                ref={[
                  (el: HTMLElement & { open: boolean }) => (pickerEl = el),
                  voidEvents('void-popover', {
                    'void-open': (e) => {
                      if (e.target !== e.currentTarget) return;
                      setPickerOpen(true);
                      focusEmojiSearch(e.currentTarget as HTMLElement);
                    },
                    'void-close': (e) => {
                      if (e.target === e.currentTarget) setPickerOpen(false);
                    },
                  }),
                ]}
              >
                <void-popover-trigger>
                  <void-button type="button" variant="ghost" class="sf-status__emoji" aria-label="Choose an emoji">
                    <Show
                      when={emoji().emoji || emoji().customEmojiUrl}
                      fallback={
                        <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                          <circle cx="12" cy="12" r="9" />
                          <path d="M8.5 14.5a4.5 4.5 0 0 0 7 0M9 9.5v.01M15 9.5v.01" />
                        </svg>
                      }
                    >
                      <span class="sf-status__glyph">
                        <StatusGlyph status={emoji()} />
                      </span>
                    </Show>
                  </void-button>
                </void-popover-trigger>
                {/* The keys of the picker are not for the field around it. */}
                <void-popover-content ref={domEvent('keydown', (e) => e.key !== 'Escape' && e.stopPropagation())}>
                  <Show when={pickerOpen()}>
                    <EmojiPicker
                      size="sm"
                      customMedia={props.customMedia}
                      onSelect={(picked) => {
                        setEmoji(
                          'asset' in picked
                            ? { customEmojiId: picked.asset.id, customEmojiUrl: picked.asset.mediaUrl, customEmojiStillUrl: picked.asset.stillUrl }
                            : { emoji: picked.emoji },
                        );
                        if (pickerEl) pickerEl.open = false;
                      }}
                    />
                  </Show>
                </void-popover-content>
              </void-popover>
            </void-combobox-start>
            <void-combobox-content>
              <For each={STATUS_SUGGESTIONS}>
                {(s) => (
                  <void-option value={s.text}>
                    <void-option-start>{s.emoji}</void-option-start>
                    {s.text}
                    <void-option-description>{SUGGESTED_TIMES[s.clearAfter] ?? "Don't clear"}</void-option-description>
                  </void-option>
                )}
              </For>
            </void-combobox-content>
          </void-combobox>

          <div class="sf-status__clear">
            <void-field label="Clear after">
              <void-combobox
                class="sf-status__clear-after"
                select-only
                clearable
                placeholder="Don't clear"
                value={clearAfter()}
                ref={voidEvents('void-combobox', { 'void-change': (e) => onClearAfter(e.detail.value as ClearAfter) })}
              >
                <void-combobox-content>
                  <For each={clearAfterChoices(now())}>
                    {(c) => (
                      <void-option value={c.value}>
                        {c.label}
                        <Show when={c.detail}>
                          <void-option-description>{c.detail}</void-option-description>
                        </Show>
                      </void-option>
                    )}
                  </For>
                  <void-combobox-separator />
                  <void-option value="date">Pick a date and time</void-option>
                  {/* Named in the field when a suggestion brings them, but not offered. */}
                  <void-option class="sf-status__unlisted" value="1h" disabled>{SUGGESTED_TIMES['1h']}</void-option>
                  <void-option class="sf-status__unlisted" value="24h" disabled>{SUGGESTED_TIMES['24h']}</void-option>
                </void-combobox-content>
              </void-combobox>
            </void-field>
            <Show when={clearAfter() === 'date'}>
              <div class="sf-status__moment">
                <void-date-picker
                  aria-label="Date"
                  format="long"
                  min={localDate(now())}
                  value={date()}
                  ref={voidEvents('void-date-picker', {
                    'void-change': (e) => {
                      setDate(e.detail.value);
                      checkTime();
                    },
                  })}
                />
                <void-input
                  class="sf-status__time"
                  aria-label="Time"
                  autocomplete="off"
                  value={time()}
                  ref={voidEvents('void-input', {
                    'void-input': (e) => {
                      setTime(e.detail.value);
                      setTimeError('');
                    },
                    'void-change': checkTime,
                  })}
                />
              </div>
              <Show when={timeError()}>
                <div class="sf-status__error" role="alert">{timeError()}</div>
              </Show>
            </Show>
          </div>

          <void-switch
            block
            checked={offline() || undefined}
            disabled={!ready() || undefined}
            ref={voidEvents('void-switch', { 'void-change': (e) => setOffline(e.detail.checked) })}
          >
            Show me as offline
          </void-switch>
          <Show when={error()}>
            <div class="sf-status__error" role="alert">{error()}</div>
          </Show>
        </div>
      </void-dialog-body>
      <void-dialog-actions class="sf-dialog-split">
        <Show when={existing()}>
          <void-button
            variant="outline"
            disabled={saving() || undefined}
            ref={voidEvents('void-button', { 'void-click': () => void run(() => props.client.clearMyStatus()) })}
          >
            Clear status
          </void-button>
        </Show>
        <void-button class="sf-dialog-split__end" variant="outline" disabled={saving() || undefined} ref={voidEvents('void-button', { 'void-click': () => props.onClose() })}>
          Cancel
        </void-button>
        <void-button variant="filled" disabled={!canSave() || undefined} ref={voidEvents('void-button', { 'void-click': save })}>
          Save
        </void-button>
      </void-dialog-actions>
    </void-dialog>
  );
}
