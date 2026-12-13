// SPDX-License-Identifier: Apache-2.0
import { For, Match, Show, Switch, createEffect, createMemo, createSignal, onCleanup, onMount } from 'solid-js';
import type { Channel, Handle, User } from '@workfort/sharkfin-client';
import { initialsFor } from '../lib/date';
import { formatPastedPermalink } from '../lib/deeplink';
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
  insertRequest?: { text: string; seq: number } | null;
  onSend: (body: string) => void;
  users?: User[];
  /** Role handles (e.g. @sharkfin) offered in @-autocomplete. */
  handles?: Handle[];
  channels?: Channel[];
}

type AutocompleteItem =
  | { kind: '@'; label: string; value: string; user: User }
  | { kind: '@'; label: string; value: string; broadcast: true; description: string }
  | { kind: '@'; label: string; value: string; handle: Handle }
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

export function detectCompactViewport(): boolean {
  if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') return false;
  return Boolean(window.matchMedia('(max-width: 640px)')?.matches);
}

export function InputBar(props: InputBarProps) {
  let composeEl: HTMLElement & {
    value?: string;
    selectionStart?: number;
    selectionEnd?: number;
    replaceRange?: (
      start: number,
      end: number,
      text: string,
      selectMode?: 'select' | 'start' | 'end' | 'preserve',
    ) => void;
    clear?: () => void;
    requestUpdate?: () => void;
  };

  const [draft, setDraft] = createSignal('');
  const [trigger, setTrigger] = createSignal<AutocompleteTrigger | null>(null);
  const [dismissedKey, setDismissedKey] = createSignal('');
  let lastSelection: { start: number; end: number } | null = null;
  let lastHandledInsertSeq = 0;
  const [isTouchInput, setIsTouchInput] = createSignal(detectTouchPrimary());
  const [isNarrowViewport, setIsNarrowViewport] = createSignal(detectCompactViewport());
  const maxRows = () => (isTouchInput() || isNarrowViewport() ? 3 : 5);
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
      const handleItems: AutocompleteItem[] = (props.handles ?? [])
        .filter((h) => h.mode === 'exclusive' && (q === '' || h.slug.toLowerCase().includes(q)))
        .sort((a, b) => {
          const ap = a.slug.toLowerCase().startsWith(q) ? 0 : 1;
          const bp = b.slug.toLowerCase().startsWith(q) ? 0 : 1;
          return ap - bp || a.slug.localeCompare(b.slug);
        })
        .map((handle) => ({ kind: '@', label: handle.slug, value: handle.slug, handle }));
      const userItems: AutocompleteItem[] = [
        // Role handles first when they prefix-match (typing "@shark" offers @sharkfin before its agents).
        ...handleItems.filter((h) => h.label.toLowerCase().startsWith(q)),
        ...filterUsers(props.users ?? [], active.query).map((user) => ({
          kind: '@' as const,
          label: user.username,
          value: user.username,
          user,
        })),
        ...handleItems.filter((h) => !h.label.toLowerCase().startsWith(q)),
      ];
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
    lastSelection = null;
    setTrigger(null);
    setDismissedKey('');
    const saved = ch ? loadDraft(ch) : '';
    applyComposeValue(saved);
    queueMicrotask(() => {
      if (props.channel === ch && draft() === saved) {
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

  const insertTextAtCursor = (snippet: string, explicitRange?: { start: number; end: number }) => {
    const currentText = composeEl?.value ?? draft();
    const fallbackPos = currentText.length;
    const rawStart = explicitRange?.start ?? lastSelection?.start ?? fallbackPos;
    const rawEnd = explicitRange?.end ?? lastSelection?.end ?? rawStart;
    const start = Math.max(0, Math.min(rawStart, currentText.length));
    const end = Math.max(start, Math.min(rawEnd, currentText.length));

    const needsLeadingSpace = start > 0 && !/[\s(\[{"']/.test(currentText[start - 1]);
    const needsTrailingSpace = end >= currentText.length || !/^\s/.test(currentText[end]);
    const insertion = `${needsLeadingSpace ? ' ' : ''}${snippet}${needsTrailingSpace ? ' ' : ''}`;
    const nextText = `${currentText.slice(0, start)}${insertion}${currentText.slice(end)}`;
    const nextCaret = start + insertion.length;

    setTrigger(null);
    setDismissedKey('');
    setDraft(nextText);
    saveDraft(props.channel, nextText);
    lastSelection = { start: nextCaret, end: nextCaret };

    if (typeof composeEl?.replaceRange === 'function') {
      composeEl.replaceRange(start, end, insertion, 'end');
    } else {
      applyComposeValue(nextText);
    }

    const restoreFocusAndCaret = () => {
      focusComposer();
      const ta = getTextarea();
      if (ta) {
        ta.value = nextText;
        ta.setSelectionRange(nextCaret, nextCaret);
      }
    };
    restoreFocusAndCaret();
    if (typeof requestAnimationFrame === 'function') {
      requestAnimationFrame(restoreFocusAndCaret);
    }
  };

  createEffect(() => {
    const req = props.insertRequest;
    if (!req || req.seq <= 0 || req.seq === lastHandledInsertSeq || !req.text) return;
    lastHandledInsertSeq = req.seq;
    insertTextAtCursor(req.text);
  });

  const syncTrigger = (value: string, explicitCaret?: number) => {
    const ta = getTextarea();
    const caret = explicitCaret ?? ta?.selectionStart ?? value.length;
    const next = detectTrigger(value, caret);
    if (!next) {
      setDismissedKey('');
    } else if (`${next.kind}:${next.start}` !== dismissedKey() && dismissedKey() !== '') {
      setDismissedKey('');
    }
    setTrigger(next);
  };

  const selectSuggestion = (value: string) => {
    const active = trigger();
    if (!active || !value) return;
    const currentText = composeEl?.value ?? draft();
    const { text, caret } = applyCompletion(currentText, active, value);

    setTrigger(null);
    setDismissedKey('');
    setDraft(text);
    saveDraft(props.channel, text);

    if (typeof composeEl?.replaceRange === 'function') {
      const hasSpace = currentText.slice(active.end).startsWith(' ');
      composeEl.replaceRange(
        active.start,
        hasSpace ? active.end + 1 : active.end,
        `${active.kind}${value} `,
        'end',
      );
      return;
    }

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
    const mqlTouch =
      typeof window !== 'undefined' && typeof window.matchMedia === 'function'
        ? window.matchMedia('(hover: none) and (pointer: coarse)')
        : null;
    const mqlFine =
      typeof window !== 'undefined' && typeof window.matchMedia === 'function'
        ? window.matchMedia('(hover: hover) and (pointer: fine)')
        : null;
    const mqlNarrow =
      typeof window !== 'undefined' && typeof window.matchMedia === 'function'
        ? window.matchMedia('(max-width: 640px)')
        : null;
    const onPointerChange = () => setIsTouchInput(detectTouchPrimary());
    const onViewportChange = () => setIsNarrowViewport(detectCompactViewport());
    mqlTouch?.addEventListener?.('change', onPointerChange);
    mqlFine?.addEventListener?.('change', onPointerChange);
    mqlNarrow?.addEventListener?.('change', onViewportChange);
    const unsubscribeVoice = voiceApi?.subscribe((status) => {
      setVoiceStatus(status);
    });

    onCleanup(() => {
      mqlTouch?.removeEventListener?.('change', onPointerChange);
      mqlFine?.removeEventListener?.('change', onPointerChange);
      mqlNarrow?.removeEventListener?.('change', onViewportChange);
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
      data-wf-voice={voiceAvailable() ? 'custom' : undefined}
    >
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
          class="sf-compose"
          inline
          rows={1}
          attr:max-rows={maxRows()}
          prop:maxRows={maxRows()}
          aria-label={`Message ${props.displayTarget ?? `#${props.channel}`}`}
          placeholder={`Message ${props.displayTarget ?? `#${props.channel}`}`}
          attr:open={isOpen() ? '' : undefined}
          prop:open={isOpen()}
          enterkeyhint={isTouchInput() ? 'enter' : undefined}
          attr:data-wf-voice={voiceAvailable() ? 'custom' : undefined}
          attr:keys={isTouchInput() ? '{"send":[]}' : undefined}
          prop:keys={isTouchInput() ? { send: [] } : null}
          on:void-input={(e: CustomEvent<{ value: string; composing?: boolean }>) => {
            const val = e.detail.value ?? '';
            setDraft(val);
            saveDraft(props.channel, val);
            const ta = getTextarea();
            const caret =
              typeof composeEl?.selectionStart === 'number'
                ? composeEl.selectionStart
                : typeof ta?.selectionStart === 'number'
                  ? ta.selectionStart
                  : val.length;
            const selEnd =
              typeof composeEl?.selectionEnd === 'number'
                ? composeEl.selectionEnd
                : typeof ta?.selectionEnd === 'number'
                  ? ta.selectionEnd
                  : caret;
            lastSelection = { start: caret, end: selEnd };
            if (e.detail.composing) return;
            syncTrigger(val, caret);
          }}
          on:void-selection-change={(e: CustomEvent<{ selectionStart: number; selectionEnd: number }>) => {
            const val = composeEl?.value ?? draft();
            lastSelection = {
              start: e.detail.selectionStart,
              end: e.detail.selectionEnd ?? e.detail.selectionStart,
            };
            syncTrigger(val, e.detail.selectionStart);
          }}
          on:paste={(e: ClipboardEvent) => {
            const pasted = e.clipboardData?.getData('text/plain') ?? '';
            const shortRef = formatPastedPermalink(pasted);
            if (!shortRef) return;
            e.preventDefault();
            const ta = getTextarea();
            const currentText = composeEl?.value ?? draft();
            const start =
              typeof composeEl?.selectionStart === 'number'
                ? composeEl.selectionStart
                : typeof ta?.selectionStart === 'number'
                  ? ta.selectionStart
                  : lastSelection?.start ?? currentText.length;
            const end =
              typeof composeEl?.selectionEnd === 'number'
                ? composeEl.selectionEnd
                : typeof ta?.selectionEnd === 'number'
                  ? ta.selectionEnd
                  : lastSelection?.end ?? start;
            insertTextAtCursor(shortRef, { start, end });
          }}
          on:void-select={(e: CustomEvent<{ value: string }>) => {
            selectSuggestion(e.detail.value);
          }}
          on:void-close={(e: CustomEvent<{ reason: string }>) => {
            const reason = e.detail?.reason;
            if (reason === 'escape' || reason === 'outside') {
              const active = trigger();
              if (active) setDismissedKey(`${active.kind}:${active.start}`);
            } else if (reason === 'blur') {
              setTrigger(null);
            }
          }}
          on:void-submit={(e: CustomEvent<{ value: string }>) => {
            const text = e.detail.value.trim();
            lastSelection = null;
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
          <void-compose-input-suggestions
            aria-label={trigger()?.kind === '@' ? 'Mention person or agent' : 'Channels'}
          >
            <For each={suggestions()}>
              {(item) => (
                <void-option
                  value={item.value}
                  label={item.kind === '@' ? `@${item.label}` : `#${item.label}`}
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
                    <Match when={item.kind === '@' && 'handle' in item && item.handle}>
                      {(h) => (
                        <>
                          <void-avatar initials="@" alt={h().slug} size="sm" />
                          <span class="sf-autocomplete__name">{h().slug}</span>
                          <void-badge size="sm" variant="outline" color="info">handle</void-badge>
                          <void-spacer />
                          <span class="sf-autocomplete__desc">{h().holder ? `→ ${h().holder}` : 'unheld'}</span>
                          <void-status-dot status={h().holder && h().holderOnline ? 'online' : 'offline'} />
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
                          <span class="sf-autocomplete__desc">{b().description}</span>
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
                            <span class="sf-autocomplete__desc">joined</span>
                          </Show>
                        </>
                      )}
                    </Match>
                  </Switch>
                </void-option>
              )}
            </For>
          </void-compose-input-suggestions>
        </void-compose-input>
      </div>
    </div>
  );
}
