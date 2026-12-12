// SPDX-License-Identifier: Apache-2.0
import { For, Match, Show, Switch, createEffect, createMemo, createSignal, onCleanup, onMount } from 'solid-js';
import type { Channel, User } from '@workfort/sharkfin-client';
import { initialsFor } from '../lib/date';
import { clearDraft, loadDraft, saveDraft } from '../lib/drafts';
import {
  formatElapsed,
  getWorkFortVoice,
  type DictationStatus,
} from '../lib/voice';
import {
  applyCompletion,
  detectTrigger,
  filterChannels,
  filterUsers,
  type AutocompleteTrigger,
} from '../lib/mentions';

interface InputBarProps {
  channel: string;
  displayTarget?: string;
  isDM?: boolean;
  focusTrigger?: number;
  onSend: (body: string) => void;
  users?: User[];
  channels?: Channel[];
}

type AutocompleteItem =
  | { kind: '@'; label: string; value: string; user: User }
  | { kind: '@'; label: string; value: string; broadcast: true; description: string }
  | { kind: '#'; label: string; value: string; channel: Channel };

/**
 * Returns true on primary touch devices (phones/tablets with virtual keyboards)
 * while excluding desktop mice and docked setups with a fine pointer + hover.
 */
export function detectTouchPrimary(): boolean {
  if (typeof window === 'undefined') return false;
  const mm = typeof window.matchMedia === 'function' ? window.matchMedia.bind(window) : null;
  if (mm?.('(hover: hover) and (pointer: fine)')?.matches) return false;
  if (mm?.('(hover: none) and (pointer: coarse)')?.matches) return true;
  return Boolean((window as { WorkFortAndroid?: unknown }).WorkFortAndroid);
}

export function InputBar(props: InputBarProps) {
  let containerEl!: HTMLDivElement;
  let composeEl: HTMLElement & { value?: string; clear?: () => void; requestUpdate?: () => void };

  const [draft, setDraft] = createSignal('');
  const [trigger, setTrigger] = createSignal<AutocompleteTrigger | null>(null);
  const [selectedIndex, setSelectedIndex] = createSignal(0);
  const [dismissedKey, setDismissedKey] = createSignal('');
  const [isTouchInput, setIsTouchInput] = createSignal(detectTouchPrimary());
  const voiceApi = getWorkFortVoice();
  const [voiceAvailable] = createSignal(Boolean(voiceApi));
  const [voiceStatus, setVoiceStatus] = createSignal<DictationStatus | null>(
    voiceApi ? voiceApi.getStatus() : null,
  );

  const isListening = () => voiceStatus()?.state === 'listening';
  const isBusy = () => {
    const state = voiceStatus()?.state;
    return state === 'downloading' || state === 'loading' || state === 'transcribing';
  };
  const voiceButtonLabel = () => {
    switch (voiceStatus()?.state) {
      case 'listening':
        return 'Stop dictation';
      case 'downloading':
        return `Downloading voice model (${Math.round(voiceStatus()?.progress ?? 0)}%)`;
      case 'loading':
        return 'Loading voice model';
      case 'transcribing':
        return 'Transcribing dictation';
      default:
        return 'Start voice dictation';
    }
  };

  const getTextarea = (): HTMLTextAreaElement | null => {
    if (!composeEl) return null;
    return (
      (composeEl.shadowRoot?.querySelector('textarea') as HTMLTextAreaElement | null) ??
      (composeEl.querySelector('textarea') as HTMLTextAreaElement | null)
    );
  };

  const suggestions = createMemo<AutocompleteItem[]>(() => {
    const active = trigger();
    if (!active) return [];
    const key = `${active.kind}:${active.start}`;
    if (dismissedKey() === key) return [];

    if (active.kind === '@') {
      const q = active.query.trim().toLowerCase();
      const userItems: AutocompleteItem[] = filterUsers(props.users ?? [], active.query).map((user) => ({
        kind: '@',
        label: user.username,
        value: user.username,
        user,
      }));
      if (!props.isDM && (q === '' || 'all'.startsWith(q))) {
        const allItem: AutocompleteItem = {
          kind: '@',
          label: 'all',
          value: 'all',
          broadcast: true,
          description: 'Notify everyone in channel',
        };
        if (q === 'all') {
          return [allItem, ...userItems].slice(0, 10);
        }
        return [...userItems.slice(0, 9), allItem];
      }
      return userItems;
    }
    return filterChannels(props.channels ?? [], active.query).map((channel) => ({
      kind: '#',
      label: channel.name,
      value: channel.name,
      channel,
    }));
  });

  const isOpen = () => trigger() !== null && suggestions().length > 0;

  // Keep selectedIndex within bounds when filtered items shrink.
  createEffect(() => {
    const len = suggestions().length;
    if (len === 0) {
      setSelectedIndex(0);
    } else if (selectedIndex() >= len) {
      setSelectedIndex(len - 1);
    }
  });

  // Sync saved draft and focus composer when switching channels or when focusTrigger updates.
  const applyComposeValue = (value: string) => {
    setDraft(value);
    if (composeEl) {
      if (!value && composeEl.clear) {
        composeEl.clear();
      } else {
        composeEl.value = value;
      }
      if (value) {
        composeEl.setAttribute('value', value);
      } else {
        composeEl.removeAttribute('value');
      }
      composeEl.requestUpdate?.();
    }
    const ta = getTextarea();
    if (ta && ta.value !== value) {
      ta.value = value;
    }
  };

  const hasOpenModal = () =>
    typeof document !== 'undefined' &&
    Boolean(document.querySelector('void-dialog[open], void-drawer[open], dialog[open]'));

  const focusComposer = () => {
    if (isTouchInput() || hasOpenModal()) return;
    const focusNow = () => {
      if (hasOpenModal()) return;
      const ta = getTextarea();
      if (ta) {
        ta.focus();
      } else {
        composeEl?.focus?.();
      }
    };
    focusNow();
    queueMicrotask(focusNow);
  };

  createEffect(() => {
    const ch = props.channel;
    setTrigger(null);
    setDismissedKey('');
    setSelectedIndex(0);
    const saved = ch ? loadDraft(ch) : '';
    applyComposeValue(saved);
    queueMicrotask(() => {
      if (props.channel === ch) {
        applyComposeValue(saved);
        focusComposer();
      }
    });
  });

  createEffect(() => {
    const seq = props.focusTrigger;
    if (seq != null && seq > 0) {
      focusComposer();
    }
  });

  const syncTrigger = (value: string, explicitCaret?: number) => {
    const ta = getTextarea();
    const caret = explicitCaret ?? ta?.selectionStart ?? value.length;
    const prev = trigger();
    const next = detectTrigger(value, caret);
    if (!next) {
      setDismissedKey('');
    } else if (`${next.kind}:${next.start}` !== dismissedKey() && dismissedKey() !== '') {
      setDismissedKey('');
    }
    if (!prev || !next || prev.kind !== next.kind || prev.start !== next.start || prev.query !== next.query) {
      setSelectedIndex(0);
    }
    setTrigger(next);
  };

  const selectSuggestion = (item: AutocompleteItem) => {
    const active = trigger();
    if (!active) return;
    const currentText = composeEl?.value ?? draft();
    const { text, caret } = applyCompletion(currentText, active, item.value);

    setDraft(text);
    saveDraft(props.channel, text);
    setTrigger(null);
    setDismissedKey('');
    setSelectedIndex(0);

    if (composeEl) {
      composeEl.value = text;
      composeEl.setAttribute('value', text);
      composeEl.requestUpdate?.();
    }
    const ta = getTextarea();
    if (ta) {
      ta.value = text;
      ta.focus();
      ta.setSelectionRange(caret, caret);
    }
    queueMicrotask(() => {
      const nextTa = getTextarea();
      if (nextTa) {
        nextTa.value = text;
        nextTa.focus();
        nextTa.setSelectionRange(caret, caret);
      }
    });
  };

  onMount(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (!isOpen()) return;
      const items = suggestions();
      switch (e.key) {
        case 'ArrowDown':
          e.preventDefault();
          e.stopPropagation();
          setSelectedIndex((i) => (i + 1) % items.length);
          break;
        case 'ArrowUp':
          e.preventDefault();
          e.stopPropagation();
          setSelectedIndex((i) => (i - 1 + items.length) % items.length);
          break;
        case 'Enter':
          if (e.shiftKey) return;
          e.preventDefault();
          e.stopPropagation();
          selectSuggestion(items[selectedIndex()] ?? items[0]);
          break;
        case 'Tab':
          e.preventDefault();
          e.stopPropagation();
          selectSuggestion(items[selectedIndex()] ?? items[0]);
          break;
        case 'Escape': {
          e.preventDefault();
          e.stopPropagation();
          const active = trigger();
          if (active) setDismissedKey(`${active.kind}:${active.start}`);
          break;
        }
      }
    };

    const onCaretMove = () => {
      const ta = getTextarea();
      if (!ta) return;
      const text = composeEl?.value ?? ta.value ?? draft();
      syncTrigger(text, ta.selectionStart ?? text.length);
    };

    containerEl.addEventListener('keydown', onKeyDown, { capture: true });
    containerEl.addEventListener('keyup', onCaretMove);
    containerEl.addEventListener('click', onCaretMove);

    const mqlTouch =
      typeof window !== 'undefined' && typeof window.matchMedia === 'function'
        ? window.matchMedia('(hover: none) and (pointer: coarse)')
        : null;
    const mqlFine =
      typeof window !== 'undefined' && typeof window.matchMedia === 'function'
        ? window.matchMedia('(hover: hover) and (pointer: fine)')
        : null;
    const onPointerChange = () => setIsTouchInput(detectTouchPrimary());
    mqlTouch?.addEventListener?.('change', onPointerChange);
    mqlFine?.addEventListener?.('change', onPointerChange);
    const unsubscribeVoice = voiceApi?.subscribe((status) => {
      setVoiceStatus(status);
    });

    onCleanup(() => {
      containerEl.removeEventListener('keydown', onKeyDown, { capture: true });
      containerEl.removeEventListener('keyup', onCaretMove);
      containerEl.removeEventListener('click', onCaretMove);
      mqlTouch?.removeEventListener?.('change', onPointerChange);
      mqlFine?.removeEventListener?.('change', onPointerChange);
      unsubscribeVoice?.();
    });
  });

  const presenceStatusFor = (u: User): 'online' | 'away' | 'offline' => {
    if (!u.online) return 'offline';
    return u.state === 'idle' ? 'away' : 'online';
  };

  return (
    <div
      class="sf-input"
      ref={containerEl}
      data-wf-voice={voiceAvailable() ? 'custom' : undefined}
    >
      <Show when={isOpen()}>
        <div
          class="sf-autocomplete"
          role="listbox"
          aria-label={trigger()?.kind === '@' ? 'Mention someone' : 'Reference a channel'}
          onMouseDown={(e) => e.preventDefault()}
        >
          <div class="sf-autocomplete__head">
            {trigger()?.kind === '@' ? 'Mention person or agent' : 'Channels'}
          </div>
          <void-list>
            <For each={suggestions()}>
              {(item, idx) => (
                <void-list-item
                  interactive
                  selected={idx() === selectedIndex() || undefined}
                  on:void-click={() => selectSuggestion(item)}
                >
                  <Switch>
                    <Match when={item.kind === '@' && 'user' in item && item.user}>
                      {(u) => (
                        <>
                          <void-avatar initials={initialsFor(u().username)} alt={u().username} size="sm" />
                          <span class="sf-autocomplete__name">{u().username}</span>
                          <Show when={u().type && u().type !== 'user'}>
                            <void-badge size="sm" variant="outline" color="info">{u().type}</void-badge>
                          </Show>
                          <void-spacer />
                          <void-status-dot status={presenceStatusFor(u())} />
                        </>
                      )}
                    </Match>
                    <Match when={item.kind === '@' && 'broadcast' in item && item}>
                      {(b) => (
                        <>
                          <void-avatar initials="@" alt={b().label} size="sm" />
                          <span class="sf-autocomplete__name">{b().label}</span>
                          <void-badge size="sm" variant="outline" color="warning">channel</void-badge>
                          <void-spacer />
                          <span class="sf-muted">{b().description}</span>
                        </>
                      )}
                    </Match>
                    <Match when={item.kind === '#' && item}>
                      {(chItem) => (
                        <>
                          <span class="sf-channel__hash">#</span>
                          <span class="sf-autocomplete__name">{chItem().label}</span>
                          <Show when={chItem().channel.member}>
                            <void-spacer />
                            <span class="sf-muted">joined</span>
                          </Show>
                        </>
                      )}
                    </Match>
                  </Switch>
                </void-list-item>
              )}
            </For>
          </void-list>
        </div>
      </Show>
      <Show when={voiceAvailable() && voiceStatus() && voiceStatus()!.state !== 'idle'}>
        {(() => {
          const st = () => voiceStatus()!;
          return (
            <div
              class={`sf-voice-status${st().state === 'error' ? ' sf-voice-status--error' : ''}`}
              role="status"
              aria-live="polite"
            >
              <Show when={st().state === 'downloading'}>
                <span>Downloading voice model… {Math.round(st().progress)}%</span>
              </Show>
              <Show when={st().state === 'loading'}>
                <span>Loading voice model…</span>
              </Show>
              <Show when={st().state === 'listening'}>
                <span class="sf-voice-dot" aria-hidden="true" />
                <span>Listening · {formatElapsed(st().elapsedMs)}</span>
                <div class="sf-voice-meter" aria-hidden="true">
                  <div
                    class="sf-voice-meter__fill"
                    style={{ '--sf-voice-level': String(Math.max(0, Math.min(1, st().level))) }}
                  />
                </div>
                <Show when={voiceApi?.cancel}>
                  <void-spacer />
                  <void-button
                    size="sm"
                    variant="ghost"
                    onMouseDown={(e: MouseEvent) => e.preventDefault()}
                    on:void-click={() => voiceApi?.cancel?.()}
                  >
                    Cancel
                  </void-button>
                </Show>
              </Show>
              <Show when={st().state === 'transcribing'}>
                <span>Transcribing…</span>
              </Show>
              <Show when={st().state === 'error'}>
                <span>{st().error || 'Dictation error'}</span>
              </Show>
            </div>
          );
        })()}
      </Show>
      <div class="sf-input__row">
        <void-compose-input
          ref={(el: HTMLElement) => { composeEl = el as typeof composeEl; }}
          aria-label={`Message ${props.displayTarget ?? `#${props.channel}`}`}
          placeholder={`Message ${props.displayTarget ?? `#${props.channel}`}`}
          enterkeyhint={isTouchInput() ? 'enter' : undefined}
          attr:data-wf-voice={voiceAvailable() ? 'custom' : undefined}
          attr:keys={isTouchInput() ? '{"send":[]}' : undefined}
          prop:keys={isTouchInput() ? { send: [] } : null}
          on:void-input={(e: CustomEvent<{ value: string }>) => {
            const val = e.detail.value ?? '';
            setDraft(val);
            saveDraft(props.channel, val);
            syncTrigger(val);
          }}
          on:void-submit={(e: CustomEvent<{ value: string }>) => {
            const text = e.detail.value.trim();
            setDraft('');
            clearDraft(props.channel);
            setTrigger(null);
            setDismissedKey('');
            if (text) props.onSend(text);
          }}
        >
          <void-compose-input-actions>
            <Show when={voiceAvailable()}>
              <button
                type="button"
                class={`sf-voice-btn${
                  isListening()
                    ? ' sf-voice-btn--listening'
                    : isBusy()
                      ? ' sf-voice-btn--busy'
                      : voiceStatus()?.state === 'error'
                        ? ' sf-voice-btn--error'
                        : ''
                }`}
                aria-label={voiceButtonLabel()}
                aria-pressed={isListening() ? 'true' : 'false'}
                disabled={isBusy()}
                onMouseDown={(e: MouseEvent) => e.preventDefault()}
                on:click={() => voiceApi?.toggle({ target: composeEl })}
              >
                <Show
                  when={isListening()}
                  fallback={
                    <Show
                      when={isBusy()}
                      fallback={
                        <svg class="sf-voice-btn__icon" viewBox="0 0 16 16" fill="none" aria-hidden="true">
                          <rect x="5.5" y="1.5" width="5" height="8" rx="2.5" stroke="currentColor" stroke-width="1.5" />
                          <path d="M3.25 7.5a4.75 4.75 0 0 0 9.5 0M8 12.25v2.25M5.5 14.5h5" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" />
                        </svg>
                      }
                    >
                      <svg class="sf-voice-btn__icon" viewBox="0 0 16 16" fill="none" aria-hidden="true">
                        <circle cx="4" cy="8" r="1.25" fill="currentColor" />
                        <circle cx="8" cy="8" r="1.25" fill="currentColor" />
                        <circle cx="12" cy="8" r="1.25" fill="currentColor" />
                      </svg>
                    </Show>
                  }
                >
                  <svg class="sf-voice-btn__icon" viewBox="0 0 16 16" fill="none" aria-hidden="true">
                    <rect x="4" y="4" width="8" height="8" rx="1.5" fill="currentColor" />
                  </svg>
                </Show>
              </button>
            </Show>
            <void-button
              type="submit"
              variant="filled"
              color="success"
              size="sm"
              aria-label="Send message"
            >
              Send
            </void-button>
          </void-compose-input-actions>
        </void-compose-input>
      </div>
    </div>
  );
}
