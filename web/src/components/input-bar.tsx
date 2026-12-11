// SPDX-License-Identifier: Apache-2.0
import { For, Show, createEffect, createMemo, createSignal, onCleanup, onMount } from 'solid-js';
import type { Channel, User } from '@workfort/sharkfin-client';
import { initialsFor } from '../lib/date';
import {
  applyCompletion,
  detectTrigger,
  filterChannels,
  filterUsers,
  type AutocompleteTrigger,
} from '../lib/mentions';

interface InputBarProps {
  channel: string;
  onSend: (body: string) => void;
  users?: User[];
  channels?: Channel[];
}

type AutocompleteItem =
  | { kind: '@'; label: string; value: string; user: User }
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
  let composeEl: HTMLElement & { value?: string; requestUpdate?: () => void };

  const [draft, setDraft] = createSignal('');
  const [trigger, setTrigger] = createSignal<AutocompleteTrigger | null>(null);
  const [selectedIndex, setSelectedIndex] = createSignal(0);
  const [dismissedKey, setDismissedKey] = createSignal('');
  const [isTouchInput, setIsTouchInput] = createSignal(detectTouchPrimary());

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
      return filterUsers(props.users ?? [], active.query).map((user) => ({
        kind: '@',
        label: user.username,
        value: user.username,
        user,
      }));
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

  // Reset trigger when switching channels.
  createEffect(() => {
    void props.channel;
    setTrigger(null);
    setDismissedKey('');
    setSelectedIndex(0);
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

    onCleanup(() => {
      containerEl.removeEventListener('keydown', onKeyDown, { capture: true });
      containerEl.removeEventListener('keyup', onCaretMove);
      containerEl.removeEventListener('click', onCaretMove);
      mqlTouch?.removeEventListener?.('change', onPointerChange);
      mqlFine?.removeEventListener?.('change', onPointerChange);
    });
  });

  createEffect(() => {
    const touch = isTouchInput();
    const syncHint = () => {
      const ta = getTextarea();
      if (!ta) return;
      if (touch) {
        ta.setAttribute('enterkeyhint', 'enter');
      } else {
        ta.removeAttribute('enterkeyhint');
      }
    };
    syncHint();
    queueMicrotask(syncHint);
  });

  const presenceStatusFor = (u: User): 'online' | 'away' | 'offline' => {
    if (!u.online) return 'offline';
    return u.state === 'idle' ? 'away' : 'online';
  };

  return (
    <div class="sf-input" ref={containerEl}>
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
                  <Show
                    when={item.kind === '@' ? item.user : undefined}
                    fallback={
                      <>
                        <span class="sf-channel__hash">#</span>
                        <span class="sf-autocomplete__name">{item.label}</span>
                        <Show when={item.kind === '#' && item.channel.member}>
                          <void-spacer />
                          <span class="sf-muted">joined</span>
                        </Show>
                      </>
                    }
                  >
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
                  </Show>
                </void-list-item>
              )}
            </For>
          </void-list>
        </div>
      </Show>
      <void-compose-input
        ref={(el: HTMLElement) => { composeEl = el as typeof composeEl; }}
        aria-label={`Message #${props.channel}`}
        placeholder={`Message #${props.channel}`}
        attr:keys={isTouchInput() ? '{"send":[]}' : undefined}
        prop:keys={isTouchInput() ? { send: [] } : null}
        on:void-input={(e: CustomEvent<{ value: string }>) => {
          const val = e.detail.value ?? '';
          setDraft(val);
          syncTrigger(val);
        }}
        on:void-submit={(e: CustomEvent<{ value: string }>) => {
          const text = e.detail.value.trim();
          setDraft('');
          setTrigger(null);
          setDismissedKey('');
          if (text) props.onSend(text);
        }}
      />
    </div>
  );
}
