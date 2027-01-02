// SPDX-License-Identifier: Apache-2.0
import { For, Match, Show, Switch, createEffect, createMemo, createSignal, onCleanup, onSettled, untrack } from 'solid-js';
import type { JSX } from '@solidjs/web';
import type { Channel, CustomMediaAsset, Handle, User } from '@workfort/sharkfin-client';
import { initialsFor } from '../lib/date';
import { formatPastedPermalink } from '../lib/deeplink';
import { clearDraft, draftsChanged, loadDraft, loadDraftEmojis, restoredDraft, saveDraft, saveDraftEmojis } from '../lib/drafts';
import { forgetCaret, recordedCaret, rememberCaret } from '../lib/caret-memory';
import {
  applyCompletion,
  detectTrigger,
  filterChannels,
  filterMentionCandidates,
  type AutocompleteTrigger,
  type MentionPresenceStatus,
} from '../lib/mentions';
import { tooLargeMessage, type UploadStore } from '../stores/uploads';
import type { MediaStore } from '../stores/media';
import { domEvent, voidEvents } from '../lib/void-events';
import { focusEmojiSearch } from '../lib/emoji-search';
import { shiftEdit, shiftPicked, spansToSend, type CustomSend, type PickedEmoji } from '../lib/custom-media';
import type { CustomMediaStore } from '../stores/custom-media';
import { ComposePicker, type PickedReaction } from './custom-picker';
import { formatMarkdown, formatShortcut, type FormatEdit, type FormatKind } from '../lib/markdown-format';
import {
  argHint,
  completionColor,
  detectCommandTrigger,
  filterCommands,
  getCommandBridge,
  parseSlashInput,
  resolveCommand,
  type CommandTrigger,
  type SlashCommandCompletion,
  type SlashCommandDescriptor,
  type SlashCommandResult,
} from '../lib/commands';
import { channelLabel } from '../lib/channel-tree';
import { CommandCardTile } from './command-card';
import { IdentityBadge } from './identity-badge';
import { UploadTray } from './upload-tray';
import { CameraDialog } from './camera-dialog';
import { createCameraAvailable } from '../lib/camera';
import { detectCompactViewport, detectTouchPrimary } from '../lib/device';

export { detectCompactViewport, detectTouchPrimary };

interface InputBarProps {
  channel: string;
  /** The channel this one is a sub-channel of. */
  parentChannel?: string;
  /** Slug of the channel's team. */
  teamSlug?: string;
  /** Who wrote in this chat, newest first, without the viewer: they come early in the @ list. */
  recentSenders?: readonly string[];
  displayTarget?: string;
  isDM?: boolean;
  focusTrigger?: number;
  insertRequest?: { text: string; seq: number } | null;
  /** `custom` only when there are custom emojis in the text. */
  onSend: (body: string, custom?: CustomSend) => void;
  /** Sends a sticker as a message of its own. */
  onSendSticker?: (sticker: CustomMediaAsset) => void;
  /** The custom emojis and stickers offered. */
  customMedia?: CustomMediaStore;
  users?: User[];
  /** Role handles (e.g. @sharkfin) offered in @-autocomplete. */
  handles?: Handle[];
  channels?: Channel[];
  /** Attached files. Without these there is no way to attach any. */
  uploads?: UploadStore;
  media?: Pick<MediaStore, 'canUpload' | 'maxUploadBytes'>;
  /** Slash commands from Scope's command bridge. Without onCommand, `/` is plain text. */
  commands?: readonly SlashCommandDescriptor[];
  onCommand?: (name: string, args: string, share: boolean) => Promise<SlashCommandResult | unknown> | void;
  completeCommand?: (
    name: string,
    query: string,
    ctx: { channel?: string; signal?: AbortSignal },
  ) => Promise<readonly SlashCommandCompletion[]>;
}

/** How long typing pauses before argument completions are fetched. */
export const COMPLETION_DEBOUNCE_MS = 150;

/** Files that couldn't be attached, grouped by reason. */
type Refusal = { message: string; names: string[] };

function formatNames(names: string[]): string {
  return names.length <= 3 ? names.join(', ') : `${names.slice(0, 3).join(', ')} and ${names.length - 3} more`;
}

type AutocompleteItem =
  | { kind: '@'; key: string; label: string; value: string; user: User; status: MentionPresenceStatus }
  | { kind: '@'; key: string; label: string; value: string; broadcast: true; description: string }
  | { kind: '@'; key: string; label: string; value: string; handle: Handle; status: MentionPresenceStatus }
  | { kind: '#'; label: string; value: string; displayName?: string; channel: Channel }
  | { kind: '/'; label: string; value: string; command: SlashCommandDescriptor; alias?: string }
  | { kind: 'arg'; label: string; value: string; completion: SlashCommandCompletion };

/**
 * Keeps the row of a name while its presence changes, and with it the marked entry. The key has the
 * typed text, so typing makes new rows and marks the first.
 */
const rowKey = (item: AutocompleteItem) => (item.kind === '@' ? item.key : item);
const ofKind = <K extends AutocompleteItem['kind']>(item: AutocompleteItem, kind: K) =>
  item.kind === kind ? (item as Extract<AutocompleteItem, { kind: K }>) : undefined;
const userItem = (item: AutocompleteItem) => ('user' in item ? item : undefined);
const handleItem = (item: AutocompleteItem) => ('handle' in item ? item : undefined);
const broadcastItem = (item: AutocompleteItem) => ('broadcast' in item ? item : undefined);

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
    updateComplete?: Promise<unknown>;
    /** False until the element has rendered its textarea. */
    hasUpdated?: boolean;
  };

  // Not a signal: nothing renders it, and the handlers that read it often do so right after writing it.
  let draft = '';
  /** props.channel as of the last channel change, for effect callbacks (which don't track what they read). */
  let activeChannel = '';
  /** The text last taken from the saved draft: the message box has another once the reader typed in it. */
  let savedText = '';
  /** The custom emojis picked into the text, which `pickedIn` was when they were last placed. Typed `:names:` are only text. */
  let picked: PickedEmoji[] = [];
  let pickedIn = '';
  /** What earlier texts had, for undo and redo. */
  const pickedBefore = new Map<string, PickedEmoji[]>();
  /** Brings the picked emojis in line with the text of the message box. */
  const trackPicked = (value: string, undone = false) => {
    if (value === pickedIn) return;
    if (picked.length > 0) {
      pickedBefore.set(pickedIn, picked);
      if (pickedBefore.size > 50) pickedBefore.delete(pickedBefore.keys().next().value!);
    }
    picked = (undone && pickedBefore.get(value)) || shiftPicked(picked, pickedIn, value);
    pickedIn = value;
    saveDraftEmojis(activeChannel, value, picked);
  };
  /** The picked emojis of a draft shown in place of the text. */
  const loadPicked = (value: string) => {
    picked = loadDraftEmojis(activeChannel, value);
    pickedIn = value;
    pickedBefore.clear();
  };
  let lastInputType = '';
  const [trigger, setTrigger] = createSignal<AutocompleteTrigger | null>(null);
  const [cmdTrigger, setCmdTrigger] = createSignal<CommandTrigger | null>(null);
  /** Completions for one command and query (`key`), so stale ones never show for a newer query. */
  const [completions, setCompletions] = createSignal<{ key: string; items: readonly SlashCommandCompletion[] }>({
    key: '',
    items: [],
  });
  const commandsEnabled = () => Boolean(props.onCommand && getCommandBridge());
  const [dismissedKey, setDismissedKey] = createSignal('');
  let lastSelection: { start: number; end: number } | null = null;
  // The chat keeps the last request after it is handled. A composer mounted later (back from the Latest feed or a
  // channel without one) must not put it in again (#sharkfin#2499).
  let lastHandledInsertSeq = untrack(() => props.insertRequest?.seq ?? 0);
  /** isTouchInput() as of the last write, for imperative code (a signal read lags a write, and tracks). */
  let touchInput = detectTouchPrimary();
  const [isTouchInput, setIsTouchInput] = createSignal(touchInput);
  const [isNarrowViewport, setIsNarrowViewport] = createSignal(detectCompactViewport());
  const maxRows = () => (isTouchInput() || isNarrowViewport() ? 3 : 5);
  const [toolbarOpen, setToolbarOpen] = createSignal(false);
  const [emojiOpen, setEmojiOpen] = createSignal(false);
  let emojiPopover: (HTMLElement & { open?: boolean }) | undefined;
  /** Opens or closes the Aa bar; closing it also closes the emoji picker so no popover stays above a hidden bar. */
  const toggleToolbar = () => {
    const open = !toolbarOpen();
    if (!open) {
      if (emojiPopover?.open) emojiPopover.open = false;
      setEmojiOpen(false);
    }
    setToolbarOpen(open);
  };
  const emojiPopoverEvents = voidEvents('void-popover', {
    'void-open': (e) => {
      setEmojiOpen(true);
      focusEmojiSearch(e.currentTarget as HTMLElement);
    },
    'void-close': () => setEmojiOpen(false),
  });
  const canAttach = () => Boolean(props.uploads && props.media?.canUpload());
  const cameraAvailable = createCameraAvailable();
  const [attachMenuOpen, setAttachMenuOpen] = createSignal(false);
  const [cameraOpen, setCameraOpen] = createSignal(false);
  let dropzoneEl: (HTMLElement & { browse?: () => void }) | undefined;
  let attachMenuEl: HTMLElement | undefined;
  let attachByKeyboard = false;
  // The menu is only rendered while open, so the popover finds nothing to focus by itself.
  const handleAttachMenuOpen = () => {
    setAttachMenuOpen(true);
    // The first item is marked either way; the focus ring is for the keyboard.
    const options = { focusVisible: attachByKeyboard } as FocusOptions;
    requestAnimationFrame(() => attachMenuEl?.querySelector<HTMLElement>('void-menu-item')?.focus(options));
  };
  const attachFrom = (source: string | undefined) => {
    if (source === 'files') dropzoneEl?.browse?.();
    else if (source === 'camera') setCameraOpen(true);
  };
  const attachPhoto = (file: File) => {
    setCameraOpen(false);
    if (!props.uploads) return;
    refuse(props.uploads.add(props.channel, [file]).rejected);
    // Once the dialog is gone: it hands focus back as it closes.
    requestAnimationFrame(focusComposer);
  };
  const files = () => props.uploads?.items(props.channel) ?? [];
  const sendBlocker = () => props.uploads?.sendBlocker(props.channel);
  const canSendFilesOnly = () => props.uploads?.canSend(props.channel, '') ?? false;

  const [refusals, setRefusalsSignal] = createSignal<Refusal[]>([]);
  /** What refusals() will be once written: one drop can be refused twice before Solid flushes (void-reject, void-files). */
  let shownRefusals: Refusal[] = [];
  const setRefusals = (next: Refusal[]) => {
    shownRefusals = next;
    setRefusalsSignal(next);
  };
  let sameBatch = false;
  /** Says why files weren't attached. Replaces what earlier files left, but not the rest of one drop. */
  const refuse = (refused: { file: File; message: string }[]) => {
    const next = sameBatch ? shownRefusals.map((r) => ({ ...r, names: [...r.names] })) : [];
    for (const { file, message } of refused) {
      const same = next.find((r) => r.message === message);
      if (same) same.names.push(file.name);
      else next.push({ message, names: [file.name] });
    }
    setRefusals(next);
    sameBatch = true;
    queueMicrotask(() => {
      sameBatch = false;
    });
  };
  createEffect(
    () => props.channel,
    () => {
      setRefusals([]);
      // A photo never goes to another channel than the one it was started in.
      setAttachMenuOpen(false);
      setCameraOpen(false);
    },
    { defer: true },
  );

  // The upload queue counts the files: the dropzone would give places to files the queue then refuses.
  const refusalMessage = (reason: 'type' | 'size' | 'count') => {
    if (reason === 'size') return tooLargeMessage(props.media?.maxUploadBytes());
    // No file types are refused, so this can only be a folder.
    return "Folders can't be attached.";
  };

  const getTextarea = (): HTMLTextAreaElement | null => {
    if (!composeEl) return null;
    return (
      (composeEl.shadowRoot?.querySelector('textarea') as HTMLTextAreaElement | null) ??
      (composeEl.querySelector('textarea') as HTMLTextAreaElement | null)
    );
  };

  /** The command whose arguments are being typed, if it offers completions. */
  const argCommand = createMemo(() => {
    const t = cmdTrigger();
    if (!t || t.mode !== 'args' || !commandsEnabled()) return undefined;
    const cmd = resolveCommand(props.commands ?? [], t.name);
    return cmd?.hasCompletions && props.completeCommand ? cmd : undefined;
  });
  /** The command popover is showing (command names or a command's completions), not @ or #. */
  const commandMode = createMemo(() => {
    const t = cmdTrigger();
    if (!t || !commandsEnabled()) return false;
    return t.mode === 'command' || argCommand() !== undefined;
  });
  const cmdKey = () => {
    const t = cmdTrigger();
    return t ? `/:${t.mode}:${t.mode === 'args' ? t.name : ''}` : '';
  };
  const completionKey = (name: string, query: string) => `${name}\u0000${query}`;

  /** The @ being typed; empty without one. */
  const mentionKey = createMemo(() => {
    const t = trigger();
    return t?.kind === '@' ? `${props.channel}:${t.start}` : '';
  });
  // Read once per @: a message arriving while its list is open must not reorder it.
  const recentSenders = createMemo(() => (mentionKey() ? untrack(() => props.recentSenders ?? []) : []));

  const suggestions = createMemo<AutocompleteItem[]>(() => {
    if (commandMode()) {
      const t = cmdTrigger()!;
      if (dismissedKey() === cmdKey()) return [];
      if (t.mode === 'command') {
        return filterCommands(props.commands ?? [], t.query).map((m) => ({
          kind: '/',
          label: m.command.name,
          value: m.command.name,
          command: m.command,
          alias: m.alias,
        }));
      }
      const cmd = argCommand()!;
      const got = completions();
      // The last list for this command stays up while the next query loads (no flicker).
      if (!got.key.startsWith(completionKey(cmd.name, ''))) return [];
      return got.items
        .filter((c) => c && typeof c.id === 'string' && typeof c.label === 'string')
        .map((c) => ({ kind: 'arg', label: c.label, value: c.id, completion: c }));
    }
    const active = trigger();
    if (!active) return [];
    const key = `${active.kind}:${active.start}`;
    if (dismissedKey() === key) return [];

    if (active.kind === '@') {
      return filterMentionCandidates({
        users: props.users ?? [],
        handles: props.handles ?? [],
        query: active.query,
        activeChannel: props.isDM ? undefined : props.channel,
        parentChannel: props.isDM ? undefined : props.parentChannel,
        teamSlug: props.isDM ? undefined : props.teamSlug,
        recentSenders: recentSenders(),
        isDM: props.isDM,
      }).map((c): AutocompleteItem => {
        const row = { kind: '@', key: `${key}:${active.query}:${c.kind}:${c.value}`, label: c.label, value: c.value } as const;
        if (c.kind === 'handle') {
          return { ...row, handle: c.handle, status: c.status };
        }
        if (c.kind === 'broadcast') {
          return { ...row, broadcast: true, description: c.description };
        }
        return { ...row, user: c.user, status: c.status };
      });
    }
    return filterChannels(props.channels ?? [], active.query).map((channel) => ({
      kind: '#',
      label: channel.name,
      value: channel.name,
      displayName: channelLabel(channel) === channel.name ? undefined : channelLabel(channel),
      channel,
    }));
  });

  /** The list shows command names, not a command's completions. */
  const slashList = () => commandMode() && cmdTrigger()?.mode === 'command';

  /**
   * Marks the command under the mouse, so the pointer and the arrow keys move one highlight. Voidable has no
   * call for this: only its arrow keys move the mark, so they are sent to its textarea (not bubbling: they are
   * nobody else's). The list keeps its scroll position, as each step scrolls to the row it marks.
   */
  let pointerAt = '';
  const markHovered = (e: PointerEvent & { currentTarget: HTMLElement }) => {
    if (e.pointerType === 'touch' || !slashList()) return;
    // A list opening or scrolling under a resting mouse also sends this event. The mark stays then: Enter
    // must not run a command nobody pointed at.
    const at = `${e.clientX},${e.clientY}`;
    if (at === pointerAt || (!e.movementX && !e.movementY)) return;
    pointerAt = at;
    const row = (e.target as Element).closest('void-option');
    const ta = getTextarea();
    if (!row || !ta || row.hasAttribute('active')) return;
    const list = e.currentTarget;
    const rows = [...list.querySelectorAll('void-option')];
    const steps = rows.indexOf(row) - rows.findIndex((r) => r.hasAttribute('active'));
    const key = steps > 0 ? 'ArrowDown' : 'ArrowUp';
    const { scrollTop } = list;
    for (let i = Math.abs(steps); i > 0; i--) ta.dispatchEvent(new KeyboardEvent('keydown', { key, code: key, cancelable: true }));
    list.scrollTop = scrollTop;
  };

  const isOpen = () => (commandMode() || trigger() !== null) && suggestions().length > 0;

  // The command list lies above the composer at its full width. Voidable places lists at the caret, which moves
  // as the name is typed, so chat.css places this one by the composer's box, measured here.
  createEffect(
    () => slashList() && isOpen(),
    (open) => {
      const compose = composeEl;
      const list = compose?.querySelector<HTMLElement>('void-compose-input-suggestions');
      if (!open || !list) return;
      const viewport = window.visualViewport;
      const place = () => {
        const box = compose.getBoundingClientRect();
        list.style.setProperty('--sf-slash-left', `${box.left}px`);
        list.style.setProperty('--sf-slash-width', `${box.width}px`);
        list.style.setProperty('--sf-slash-above', `${box.top}px`);
        // A phone keyboard can scroll the visible part of the page down: the room above starts there.
        list.style.setProperty('--sf-slash-room', `${box.top - (viewport?.offsetTop ?? 0)}px`);
      };
      place();
      const resized = typeof ResizeObserver === 'function' ? new ResizeObserver(place) : undefined;
      resized?.observe(compose);
      window.addEventListener('resize', place);
      viewport?.addEventListener('resize', place);
      viewport?.addEventListener('scroll', place);
      return () => {
        resized?.disconnect();
        window.removeEventListener('resize', place);
        viewport?.removeEventListener('resize', place);
        viewport?.removeEventListener('scroll', place);
      };
    },
  );

  // Argument completions: fetched after a pause in typing; each keystroke, close or channel switch
  // aborts the one in flight.
  let completionTimer: ReturnType<typeof setTimeout> | undefined;
  let completionAbort: AbortController | undefined;
  const cancelCompletion = () => {
    clearTimeout(completionTimer);
    completionTimer = undefined;
    completionAbort?.abort();
    completionAbort = undefined;
  };
  onCleanup(cancelCompletion);
  createEffect(
    () => {
      const cmd = argCommand();
      const t = cmdTrigger();
      return cmd && t?.mode === 'args' ? completionKey(cmd.name, t.query) : '';
    },
    (key) => {
      cancelCompletion();
      if (!key) return;
      const [name, query] = key.split('\u0000');
      const channel = activeChannel;
      completionTimer = setTimeout(() => {
        completionTimer = undefined;
        const controller = new AbortController();
        completionAbort = controller;
        Promise.resolve(props.completeCommand?.(name, query, { channel, signal: controller.signal }))
          .then((items) => {
            if (controller.signal.aborted) return;
            setCompletions({ key, items: Array.isArray(items) ? items : [] });
          })
          .catch(() => {
            // AbortError, or the command has nothing to offer: no list.
          })
          .finally(() => {
            if (completionAbort === controller) completionAbort = undefined;
          });
      }, COMPLETION_DEBOUNCE_MS);
    },
  );

  /**
   * Puts text in the composer (a channel's draft, a failed send, nothing), only through the element's `value`
   * and clear(): they fill the textarea at once, and while it has focus Voidable (0.59.4) does so with one
   * native edit, which undo takes back. Never write the textarea's own `value`: that bypasses the native edit,
   * and undoing after it can crash WebKitGTK while a screen reader or dictation tool runs
   * (https://bugs.webkit.org/show_bug.cgi?id=279313).
   */
  const applyComposeValue = (value: string) => {
    draft = value;
    if (!composeEl) return;
    // Leave an unchanged composer alone: rewriting its value and render gains nothing and is one more
    // chance for the caret to land at the end (#sharkfin#1571).
    const current = getTextarea();
    if (composeEl.value === value && (!current || current.value === value)) return;
    if (!value && composeEl.clear) composeEl.clear();
    else composeEl.value = value;
  };

  const hasOpenModal = () =>
    typeof document !== 'undefined' &&
    Boolean(document.querySelector('void-dialog[open], void-drawer[open], dialog[open]'));

  const focusComposer = () => {
    if (touchInput || hasOpenModal()) return;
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
    // The element of a channel just opened has no textarea until it renders.
    if (composeEl && !getTextarea()) void composeEl.updateComplete?.then(focusNow);
  };

  /** applyComposeValue(), then the caret at `caret`: for an element without replaceRange(). */
  const applyComposeText = (text: string, caret: number) => {
    applyComposeValue(text);
    const ta = getTextarea();
    ta?.focus();
    ta?.setSelectionRange(caret, caret);
  };

  /** Records where the caret is, so a remount onto this channel and draft can put it back. */
  const recordCaret = (value: string, start: number, end: number) => {
    if (!activeChannel) return;
    rememberCaret({ channel: activeChannel, value, start, end });
  };

  /**
   * Puts back the caret recorded for this channel and draft (a host remount), once the element's
   * textarea exists: on a fresh mount it may only render after a frame. The caret is read before
   * the draft is written back, which itself reports a caret at the end.
   */
  const restoreRecordedCaret = (ch: string, saved: string, caret: { start: number; end: number } | null) => {
    if (!caret) return;
    const apply = () => {
      if (activeChannel !== ch || draft !== saved) return;
      const ta = getTextarea();
      if (!ta || ta.value !== saved) return;
      if (ta.selectionStart !== caret.start || ta.selectionEnd !== caret.end) {
        ta.setSelectionRange(caret.start, caret.end);
      }
      lastSelection = { ...caret };
    };
    apply();
    void Promise.resolve(composeEl?.updateComplete).then(apply);
    if (typeof requestAnimationFrame === 'function') requestAnimationFrame(apply);
  };

  createEffect(
    () => props.channel,
    (ch) => {
      // Only a real channel change resets the composer: never the same channel again.
      if (ch === activeChannel) return;
      const previous = activeChannel;
      activeChannel = ch;
      // A caret belongs to the draft it was recorded in: leaving the channel forgets it.
      if (previous) forgetCaret(previous);
      lastSelection = null;
      setTrigger(null);
      setCmdTrigger(null);
      cancelCompletion();
      setCompletions({ key: '', items: [] });
      setDismissedKey('');
      // The emoji picker was in the previous channel's element.
      setEmojiOpen(false);
      const saved = ch ? loadDraft(ch) : '';
      savedText = saved;
      const caret = ch ? recordedCaret(ch, saved) : null;
      loadPicked(saved);
      applyComposeValue(saved);
      queueMicrotask(() => {
        if (activeChannel === ch && draft === saved) {
          applyComposeValue(saved);
          focusComposer();
          restoreRecordedCaret(ch, saved, caret);
        }
      });
    },
  );

  // A failed send puts its text back in the saved draft: show it if that channel is open.
  createEffect(
    restoredDraft,
    (restored) => {
      if (!restored || restored.channel !== activeChannel) return;
      lastSelection = null;
      setTrigger(null);
      const text = loadDraft(activeChannel);
      loadPicked(text);
      applyComposeValue(text);
    },
    { defer: true },
  );

  // The draft was changed on another device: show that, unless the reader has typed here.
  createEffect(
    draftsChanged,
    () => {
      const text = activeChannel ? loadDraft(activeChannel) : '';
      if (text === draft || (draft !== '' && draft !== savedText)) return;
      savedText = text;
      lastSelection = null;
      setTrigger(null);
      loadPicked(text);
      applyComposeValue(text);
    },
    { defer: true },
  );

  createEffect(
    () => props.focusTrigger,
    (seq) => {
      if (seq != null && seq > 0) focusComposer();
    },
  );

  // The keys attribute too, as before (the typings only allow the property, an object): for a Voidable that reads it.
  // Each channel has its own element, so a channel change sets it again.
  createEffect(
    () => ({ touch: isTouchInput(), channel: props.channel }),
    ({ touch }) => {
      if (touch) composeEl?.setAttribute('keys', '{"send":[]}');
      else composeEl?.removeAttribute('keys');
    },
  );

  const insertTextAtCursor = (snippet: string, explicitRange?: { start: number; end: number }) => {
    const currentText = composeEl?.value ?? draft;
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
    draft = nextText;
    saveDraft(activeChannel, nextText);
    lastSelection = { start: nextCaret, end: nextCaret };
    recordCaret(nextText, nextCaret, nextCaret);

    // Right after a channel change the new element has no textarea yet, and replaceRange() would do nothing.
    if (typeof composeEl?.replaceRange === 'function' && composeEl.hasUpdated !== false) {
      composeEl.replaceRange(start, end, insertion, 'end');
    } else {
      applyComposeValue(nextText);
    }

    const restoreFocusAndCaret = () => {
      focusComposer();
      const ta = getTextarea();
      // Only the caret: the text is in already, and what was typed since stays.
      if (ta?.value === nextText) ta.setSelectionRange(nextCaret, nextCaret);
    };
    restoreFocusAndCaret();
    if (typeof requestAnimationFrame === 'function') {
      requestAnimationFrame(restoreFocusAndCaret);
    }
  };

  createEffect(
    () => props.insertRequest,
    (req) => {
      if (!req || req.seq <= 0 || req.seq === lastHandledInsertSeq || !req.text) return;
      lastHandledInsertSeq = req.seq;
      insertTextAtCursor(req.text);
    },
  );

  /** The draft and selection as the textarea has them now (the last known ones if it has none). */
  const currentSelection = () => {
    const value = composeEl?.value ?? draft;
    const ta = getTextarea();
    const start =
      typeof composeEl?.selectionStart === 'number'
        ? composeEl.selectionStart
        : typeof ta?.selectionStart === 'number'
          ? ta.selectionStart
          : lastSelection?.start ?? value.length;
    const end =
      typeof composeEl?.selectionEnd === 'number'
        ? composeEl.selectionEnd
        : typeof ta?.selectionEnd === 'number'
          ? ta.selectionEnd
          : lastSelection?.end ?? start;
    return { value, start: Math.min(start, end), end: Math.max(start, end) };
  };

  /**
   * Applies one edit through replaceRange(), which keeps it on the browser's undo stack and
   * returns focus to the text, then selects what the edit asks for and records draft and caret.
   */
  const applyComposerEdit = (edit: FormatEdit) => {
    const { value } = currentSelection();
    const nextText = `${value.slice(0, edit.start)}${edit.text}${value.slice(edit.end)}`;
    setTrigger(null);
    setDismissedKey('');
    if (typeof composeEl?.replaceRange === 'function') {
      composeEl.replaceRange(edit.start, edit.end, edit.text, 'end');
    } else {
      applyComposeValue(nextText);
    }
    const sel = { start: edit.selectionStart, end: edit.selectionEnd };
    const select = () => {
      const ta = getTextarea();
      if (!ta || ta.value !== nextText) return;
      if (typeof document !== 'undefined' && document.activeElement !== ta && !hasOpenModal()) {
        ta.focus({ preventScroll: true });
      }
      if (ta.selectionStart !== sel.start || ta.selectionEnd !== sel.end) ta.setSelectionRange(sel.start, sel.end);
    };
    select();
    draft = nextText;
    saveDraft(activeChannel, nextText);
    lastSelection = { ...sel };
    recordCaret(nextText, sel.start, sel.end);
    return select;
  };

  const applyFormat = (kind: FormatKind) => {
    applyComposerEdit(formatMarkdown(kind, currentSelection()));
  };

  const insertEmoji = (choice: PickedReaction) => {
    const emoji = 'asset' in choice ? `:${choice.asset.name}:` : choice.emoji;
    // The picker has focus, but the textarea keeps its selection while blurred.
    const { value, start, end } = currentSelection();
    const caret = start + emoji.length;
    trackPicked(value);
    // Placed before the text changes, whose events would bring the picked emojis in line with it.
    if ('asset' in choice) {
      const next = value.slice(0, start) + emoji + value.slice(end);
      const others = shiftEdit(picked, start, end, emoji.length);
      if (picked.length > 0) pickedBefore.set(value, picked);
      picked = [...others, { start, end: caret, assetId: choice.asset.id }].sort((a, b) => a.start - b.start);
      pickedIn = next;
      saveDraftEmojis(activeChannel, next, picked);
    }
    const select = applyComposerEdit({ start, end, text: emoji, selectionStart: caret, selectionEnd: caret });
    // The popover hands focus back to its trigger as it closes: take it back for the text.
    const refocus = () => {
      if (draft !== value.slice(0, start) + emoji + value.slice(end)) return;
      select();
    };
    queueMicrotask(refocus);
    if (typeof requestAnimationFrame === 'function') requestAnimationFrame(refocus);
  };

  const syncTrigger = (value: string, explicitCaret?: number) => {
    const ta = getTextarea();
    const caret = explicitCaret ?? ta?.selectionStart ?? value.length;
    const next = detectTrigger(value, caret);
    const nextCmd = commandsEnabled() ? detectCommandTrigger(value, caret) : null;
    const nextCmdKey = nextCmd ? `/:${nextCmd.mode}:${nextCmd.mode === 'args' ? nextCmd.name : ''}` : '';
    const keys = [next ? `${next.kind}:${next.start}` : '', nextCmdKey];
    if (dismissedKey() !== '' && !keys.includes(dismissedKey())) setDismissedKey('');
    setTrigger(next);
    setCmdTrigger(nextCmd);
  };

  /** Empties the composer after a command ran (its text is not a message). */
  const clearComposer = () => {
    cancelCompletion();
    setCompletions({ key: '', items: [] });
    setTrigger(null);
    setCmdTrigger(null);
    setDismissedKey('');
    lastSelection = null;
    draft = '';
    clearDraft(activeChannel);
    forgetCaret(activeChannel);
    loadPicked('');
    applyComposeValue('');
  };

  /** Runs a command typed or picked in the composer. */
  const runCommand = (name: string, args: string, share: boolean) => {
    clearComposer();
    setRefusals([]);
    void Promise.resolve(props.onCommand?.(name, args, share)).catch(() => {});
  };

  /** A picked command name: `/name ` in place of what was typed, or run it when it takes nothing. */
  const selectCommand = (name: string) => {
    const t = cmdTrigger();
    const cmd = resolveCommand(props.commands ?? [], name);
    if (!t || !cmd) return;
    const currentText = composeEl?.value ?? draft;
    const rest = currentText.slice(t.mode === 'command' ? t.end : 0).replace(/^\s+/, '');
    if (!rest && !cmd.hasCompletions && !cmd.argPlaceholder && !cmd.usage) {
      runCommand(cmd.name, '', false);
      return;
    }
    const insertion = `/${cmd.name} `;
    const text = `${insertion}${rest}`;
    const caret = insertion.length;
    setDismissedKey('');
    draft = text;
    saveDraft(activeChannel, text);
    lastSelection = { start: caret, end: caret };
    recordCaret(text, caret, caret);
    if (typeof composeEl?.replaceRange === 'function') {
      composeEl.replaceRange(0, currentText.length, text, 'preserve');
      const ta = getTextarea();
      ta?.setSelectionRange(caret, caret);
    } else {
      applyComposeText(text, caret);
    }
    // Straight into argument mode (a completing command fetches its recent items).
    syncTrigger(text, caret);
  };

  /** The composer's own event: those of the emoji picker, which sits inside it, bubble through it. */
  const isOwn = (e: Event) => e.target === e.currentTarget;

  const selectSuggestion = (value: string) => {
    if (commandMode()) {
      const t = cmdTrigger();
      if (!t || !value) return;
      if (t.mode === 'command') {
        selectCommand(value);
      } else {
        const cmd = argCommand();
        if (cmd) runCommand(cmd.name, value, false);
      }
      return;
    }
    const active = trigger();
    if (!active || !value) return;
    const currentText = composeEl?.value ?? draft;
    const { text, caret } = applyCompletion(currentText, active, value);

    setTrigger(null);
    setDismissedKey('');
    draft = text;
    saveDraft(props.channel, text);
    lastSelection = { start: caret, end: caret };
    recordCaret(text, caret, caret);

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

    applyComposeText(text, caret);
  };

  onSettled(() => {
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
    const onPointerChange = () => {
      touchInput = detectTouchPrimary();
      setIsTouchInput(touchInput);
    };
    const onViewportChange = () => setIsNarrowViewport(detectCompactViewport());
    mqlTouch?.addEventListener?.('change', onPointerChange);
    mqlFine?.addEventListener?.('change', onPointerChange);
    mqlNarrow?.addEventListener?.('change', onViewportChange);

    return () => {
      mqlTouch?.removeEventListener?.('change', onPointerChange);
      mqlFine?.removeEventListener?.('change', onPointerChange);
      mqlNarrow?.removeEventListener?.('change', onViewportChange);
    };
  });

  const formatTool = (kind: FormatKind, label: string, title: string, glyph: JSX.Element) => (
    <void-button
      class="sf-format-tool"
      variant="ghost"
      size="sm"
      aria-label={label}
      title={title}
      onMouseDown={(e: MouseEvent) => e.preventDefault()}
      ref={voidEvents('void-button', { 'void-click': () => applyFormat(kind) })}
    >
      {glyph}
    </void-button>
  );

  const attachButton = () => (
    <button
      type="button"
      class="sf-attach-btn"
      aria-label="Attach files"
      title="Attach files"
      onMouseDown={(e: MouseEvent) => e.preventDefault()}
      ref={domEvent('click', (e) => (attachByKeyboard = e.detail === 0), { capture: true })}
    >
      <svg class="sf-attach-btn__icon" viewBox="0 0 16 16" fill="none" aria-hidden="true">
        <path d="M13.25 7.5 8 12.75a3.25 3.25 0 0 1-4.6-4.6l5.5-5.5a2.15 2.15 0 0 1 3.05 3.05l-5.4 5.4a1.05 1.05 0 0 1-1.5-1.5L9.9 4.75" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" />
      </svg>
    </button>
  );

  return (
    <div class="sf-input">
      <Show when={refusals().length > 0}>
        <void-alert class="sf-upload-error" color="error">
          <void-alert-description>
            <For each={refusals()}>
              {(r) => (
                <div>
                  {formatNames(r.names)}: {r.message}
                </div>
              )}
            </For>
          </void-alert-description>
          <void-alert-close>
            <button type="button" aria-label="Dismiss" onClick={() => setRefusals([])}></button>
          </void-alert-close>
        </void-alert>
      </Show>
      <void-dropzone
        multiple
        paste
        disabled={!canAttach()}
        max-size={props.media?.maxUploadBytes() ?? 0}
        ref={[
          (el: HTMLElement) => {
            dropzoneEl = el;
          },
          voidEvents('void-dropzone', {
            'void-reject': (e) =>
              refuse(e.detail.rejected.map(({ file, reason }) => ({ file, message: refusalMessage(reason) }))),
            'void-files': (e) => {
              if (!canAttach()) return;
              refuse(props.uploads!.add(props.channel, e.detail.files).rejected);
              focusComposer();
            },
          }),
        ]}
      >
        <UploadTray
          items={files()}
          onRemove={(id) => props.uploads?.remove(props.channel, id)}
          onRetry={(id) => props.uploads?.retry(props.channel, id)}
        />
        <div class="sf-input__row">
          {/* A new element for each channel: browsers have no way to empty a textarea's undo history, so in one
              shared by all channels undo and redo bring back another channel's text. */}
          <For each={[props.channel]}>
            {() => (
              <void-compose-input
                ref={[
                  (el: HTMLElement) => {
                    composeEl = el as typeof composeEl;
                  },
                  voidEvents('void-compose-input', {
                    'void-input': (e) => {
                      if (!isOwn(e)) return;
                      const val = e.detail.value ?? '';
                      draft = val;
                      trackPicked(val, lastInputType.startsWith('history'));
                      lastInputType = '';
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
                      recordCaret(val, caret, selEnd);
                      if (e.detail.composing) return;
                      syncTrigger(val, caret);
                    },
                    'void-selection-change': (e) => {
                      if (!isOwn(e)) return;
                      const val = composeEl?.value ?? draft;
                      lastSelection = {
                        start: e.detail.selectionStart,
                        end: e.detail.selectionEnd ?? e.detail.selectionStart,
                      };
                      recordCaret(val, lastSelection.start, lastSelection.end);
                      syncTrigger(val, e.detail.selectionStart);
                    },
                    'void-select': (e) => {
                      if (!isOwn(e)) return;
                      selectSuggestion(e.detail.value);
                    },
                    'void-close': (e) => {
                      if (!isOwn(e)) return;
                      // Also fired for a list that isOpen() closed itself.
                      const reason = e.detail?.reason;
                      if (commandMode()) {
                        if (!isOpen() || reason === 'select') return;
                        cancelCompletion();
                        if (reason === 'escape') setDismissedKey(cmdKey());
                        else setCmdTrigger(null);
                        return;
                      }
                      const active = trigger();
                      // After "select", void-select still needs the trigger and clears it.
                      if (!active || !isOpen() || reason === 'select') return;
                      // Escape closes it for this word. Anything else (a click, a dialog, focus) closes it until
                      // the text changes; isOpen() has to follow, or it could never open the list again.
                      if (reason === 'escape') setDismissedKey(`${active.kind}:${active.start}`);
                      else setTrigger(null);
                    },
                    'void-submit': (e) => {
                      if (sendBlocker()) {
                        e.preventDefault();
                        return;
                      }
                      const text = e.detail.value.trim();
                      const slash = commandsEnabled() ? parseSlashInput(text) : null;
                      const known = slash ? resolveCommand(props.commands ?? [], slash.name) : undefined;
                      if (slash && known) {
                        runCommand(known.name, slash.args, slash.share);
                        return;
                      }
                      setRefusals([]);
                      trackPicked(e.detail.value);
                      const spans = spansToSend(e.detail.value, picked);
                      loadPicked('');
                      lastSelection = null;
                      draft = '';
                      clearDraft(props.channel);
                      forgetCaret(props.channel);
                      setTrigger(null);
                      setCmdTrigger(null);
                      cancelCompletion();
                      setDismissedKey('');
                      if (spans.length > 0) props.onSend(text, { customEmojiSpans: spans });
                      else if (text || canSendFilesOnly()) props.onSend(text);
                    },
                  }),
                  // Ahead of void-input, which doesn't tell an undo from typing.
                  domEvent('input', (e) => (lastInputType = (e as InputEvent).inputType ?? ''), { capture: true }),
                  domEvent('keydown', (e) => {
                    const kind = formatShortcut(e);
                    // Only in the text itself: not in the emoji picker's search box, which sits inside the composer.
                    if (!kind || e.composedPath()[0] !== getTextarea()) return;
                    e.preventDefault();
                    e.stopPropagation();
                    applyFormat(kind);
                  }),
                  // Native on the element, as before: ahead of the dropzone's own paste handling further up.
                  domEvent('paste', (e) => {
                    if ((e.target as Element).closest('void-compose-input-toolbar')) return;
                    const pasted = e.clipboardData?.getData('text/plain') ?? '';
                    const shortRef = formatPastedPermalink(pasted);
                    if (!shortRef) return;
                    e.preventDefault();
                    const ta = getTextarea();
                    const currentText = composeEl?.value ?? draft;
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
                  }),
                ]}
                class="sf-compose"
                inline
                rows={1}
                max-rows={maxRows()}
                prop:maxRows={maxRows()}
                aria-label={`Message ${props.displayTarget ?? `#${props.channel}`}`}
                placeholder={isNarrowViewport() ? 'Message' : `Message ${props.displayTarget ?? `#${props.channel}`}`}
                open={isOpen()}
                prop:open={isOpen()}
                enterkeyhint={isTouchInput() ? 'enter' : undefined}
                allow-empty={canSendFilesOnly()}
                prop:keys={isTouchInput() ? { send: [] } : null}
              >
                <void-compose-input-toolbar hidden={!toolbarOpen()}>
                  <void-toolbar label="Formatting" orientation="horizontal">
                    {formatTool('bold', 'Bold', 'Bold (Ctrl+B)', <span class="sf-format-tool__glyph sf-format-tool__glyph--bold">B</span>)}
                    {formatTool('italic', 'Italic', 'Italic (Ctrl+I)', <span class="sf-format-tool__glyph sf-format-tool__glyph--italic">I</span>)}
                    {formatTool(
                      'strike',
                      'Strikethrough',
                      'Strikethrough (Ctrl+Shift+X)',
                      <span class="sf-format-tool__glyph sf-format-tool__glyph--strike">S</span>,
                    )}
                    <void-divider orientation="vertical" />
                    {formatTool(
                      'link',
                      'Link',
                      'Link (Ctrl+Shift+U)',
                      <svg class="sf-format-tool__icon" viewBox="0 0 16 16" fill="none" aria-hidden="true">
                        <path d="M6.75 9.25a2.75 2.75 0 0 0 3.9 0l2.1-2.1a2.75 2.75 0 0 0-3.9-3.9l-.6.6M9.25 6.75a2.75 2.75 0 0 0-3.9 0l-2.1 2.1a2.75 2.75 0 0 0 3.9 3.9l.6-.6" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" />
                      </svg>,
                    )}
                    {formatTool(
                      'list',
                      'Bulleted list',
                      'Bulleted list',
                      <svg class="sf-format-tool__icon" viewBox="0 0 16 16" fill="none" aria-hidden="true">
                        <circle cx="2.75" cy="4" r="1" fill="currentColor" />
                        <circle cx="2.75" cy="8" r="1" fill="currentColor" />
                        <circle cx="2.75" cy="12" r="1" fill="currentColor" />
                        <path d="M6 4h8M6 8h8M6 12h8" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" />
                      </svg>,
                    )}
                    {formatTool(
                      'code',
                      'Code',
                      'Code',
                      <svg class="sf-format-tool__icon" viewBox="0 0 16 16" fill="none" aria-hidden="true">
                        <path d="M5.5 4 1.75 8l3.75 4M10.5 4l3.75 4-3.75 4" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" />
                      </svg>,
                    )}
                    <void-divider orientation="vertical" />
                    <void-popover
                      class="sf-format-emoji"
                      side="top"
                      align="start"
                      close-on-select
                      ref={(el: HTMLElement & { open?: boolean }) => {
                        emojiPopover = el;
                        emojiPopoverEvents(el as never);
                      }}
                    >
                      <void-popover-trigger>
                        <void-button
                          class="sf-format-tool"
                          variant="ghost"
                          size="sm"
                          aria-label="Emoji"
                          title="Emoji"
                          onMouseDown={(e: MouseEvent) => e.preventDefault()}
                        >
                          <svg class="sf-format-tool__icon" viewBox="0 0 16 16" fill="none" aria-hidden="true">
                            <circle cx="8" cy="8" r="6.25" stroke="currentColor" stroke-width="1.5" />
                            <circle cx="6" cy="6.75" r="0.9" fill="currentColor" />
                            <circle cx="10" cy="6.75" r="0.9" fill="currentColor" />
                            <path d="M5.5 9.75a3 3 0 0 0 5 0" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" />
                          </svg>
                        </void-button>
                      </void-popover-trigger>
                      <void-popover-content>
                        <Show when={emojiOpen()}>
                          <ComposePicker
                            customMedia={props.customMedia}
                            onEmoji={insertEmoji}
                            onSticker={props.onSendSticker}
                          />
                        </Show>
                      </void-popover-content>
                    </void-popover>
                  </void-toolbar>
                </void-compose-input-toolbar>
                <void-compose-input-actions>
                  <Show when={canAttach()}>
                    <Show when={cameraAvailable()} fallback={<void-dropzone-trigger>{attachButton()}</void-dropzone-trigger>}>
                      <void-popover
                        class="sf-attach-menu"
                        side="top"
                        align="center"
                        close-on-select
                        ref={[
                          (el: HTMLElement) => {
                            attachMenuEl = el;
                          },
                          voidEvents('void-popover', {
                            'void-open': handleAttachMenuOpen,
                            'void-close': () => setAttachMenuOpen(false),
                          }),
                        ]}
                      >
                        <void-popover-trigger>{attachButton()}</void-popover-trigger>
                        <void-popover-content>
                          <Show when={attachMenuOpen()}>
                            <void-menu
                              open
                              aria-label="Attach files"
                              ref={[
                                // Escape is left to the popover, which closes and returns focus to the button.
                                (el: HTMLElement) => el.setAttribute('keys', '{"close":[]}'),
                                voidEvents('void-menu', { 'void-select': (e) => attachFrom(e.detail?.value) }),
                              ]}
                            >
                              <void-menu-content>
                                <void-menu-item value="files">
                                  <void-menu-item-icon>
                                    <svg viewBox="0 0 16 16" fill="none" aria-hidden="true">
                                      <path d="M9 1.75H4.5A1.25 1.25 0 0 0 3.25 3v10a1.25 1.25 0 0 0 1.25 1.25h7A1.25 1.25 0 0 0 12.75 13V5.5zM9 1.75V5.5h3.75" stroke="currentColor" stroke-width="1.25" stroke-linecap="round" stroke-linejoin="round" />
                                    </svg>
                                  </void-menu-item-icon>
                                  Files
                                </void-menu-item>
                                <void-menu-item value="camera">
                                  <void-menu-item-icon>
                                    <svg viewBox="0 0 16 16" fill="none" aria-hidden="true">
                                      <path d="M6.25 2.75h3.5l1.25 2h2a1.25 1.25 0 0 1 1.25 1.25v6A1.25 1.25 0 0 1 13 13.25H3A1.25 1.25 0 0 1 1.75 12V6A1.25 1.25 0 0 1 3 4.75h2z" stroke="currentColor" stroke-width="1.25" stroke-linejoin="round" />
                                      <circle cx="8" cy="8.75" r="2.1" stroke="currentColor" stroke-width="1.25" />
                                    </svg>
                                  </void-menu-item-icon>
                                  Camera
                                </void-menu-item>
                              </void-menu-content>
                            </void-menu>
                          </Show>
                        </void-popover-content>
                      </void-popover>
                    </Show>
                  </Show>
                  <button
                    type="button"
                    class={`sf-attach-btn sf-format-btn${toolbarOpen() ? ' sf-format-btn--active' : ''}`}
                    aria-label="Toggle formatting toolbar"
                    title="Formatting"
                    aria-expanded={toolbarOpen() ? 'true' : 'false'}
                    aria-pressed={toolbarOpen() ? 'true' : 'false'}
                    onMouseDown={(e: MouseEvent) => e.preventDefault()}
                    onClick={toggleToolbar}
                  >
                    Aa
                  </button>
                  <void-button
                    type="submit"
                    variant="filled"
                    size="sm"
                    aria-label="Send message"
                    disabled={Boolean(sendBlocker())}
                    title={sendBlocker()}
                  >
                    Send
                  </void-button>
                </void-compose-input-actions>
                <void-compose-input-suggestions
                  class={slashList() ? 'sf-slash' : undefined}
                  onPointerMove={markHovered}
                  aria-label={
                    commandMode()
                      ? cmdTrigger()?.mode === 'command'
                        ? 'Slash commands'
                        : 'Command options'
                      : trigger()?.kind === '@'
                        ? 'Mention person or agent'
                        : 'Channels'
                  }
                >
                  <For each={suggestions()} keyed={rowKey}>
                    {(item) => (
                      <void-option
                        value={item().value}
                        label={
                          item().kind === '@'
                            ? `@${item().label}`
                            : item().kind === '#'
                              ? `#${item().label}`
                              : item().kind === '/'
                                ? `/${item().label}`
                                : item().label
                        }
                      >
                        <Switch>
                          <Match when={userItem(item())}>
                            {(uItem) => (
                              <>
                                <void-avatar color="auto" color-key={uItem().user.username} initials={initialsFor(uItem().user.username)} alt={uItem().user.username} size="sm" />
                                <span class="sf-autocomplete__name">{uItem().user.username}</span>
                                <IdentityBadge type={uItem().user.type} />
                                <void-spacer />
                                <void-status-dot status={uItem().status} />
                              </>
                            )}
                          </Match>
                          <Match when={handleItem(item())}>
                            {(hItem) => {
                              const h = () => hItem().handle;
                              const desc = () => (h().holder ? `→ ${h().holder}` : 'unheld');
                              return (
                                <>
                                  <void-avatar initials="@" alt={h().slug} size="sm" />
                                  <span class="sf-autocomplete__name">{h().slug}</span>
                                  <void-badge size="sm" variant="outline" color="info">handle</void-badge>
                                  <void-spacer />
                                  <span class="sf-autocomplete__desc" title={desc()}>{desc()}</span>
                                  <void-status-dot status={hItem().status} />
                                </>
                              );
                            }}
                          </Match>
                          <Match when={broadcastItem(item())}>
                            {(b) => (
                              <>
                                <void-avatar initials="@" alt={b().label} size="sm" />
                                <span class="sf-autocomplete__name">{b().label}</span>
                                <void-badge size="sm" variant="outline" color="warning">{b().value === 'all' ? 'channel' : 'group'}</void-badge>
                                <void-spacer />
                                <span class="sf-autocomplete__desc">{b().description}</span>
                              </>
                            )}
                          </Match>
                          <Match when={ofKind(item(), '/')}>
                            {(cItem) => {
                              const c = () => cItem().command;
                              const service = () => c().serviceLabel || c().service;
                              return (
                                <>
                                  <CommandCardTile icon={c().serviceIcon} name={service() || c().name} />
                                  <span class="sf-slash__command" title={[`/${c().name}`, argHint(c())].filter(Boolean).join(' ')}>
                                    <span class="sf-autocomplete__name">/{c().name}</span>
                                    <Show when={cItem().alias}>
                                      <span class="sf-slash__hint sf-autocomplete__alias">/{cItem().alias}</span>
                                    </Show>
                                    <Show when={argHint(c())}>
                                      {(hint) => <span class="sf-slash__hint sf-autocomplete__arg">{hint()}</span>}
                                    </Show>
                                  </span>
                                  <span class="sf-slash__desc" title={c().description}>{c().description}</span>
                                  <span class="sf-slash__app">{service()}</span>
                                </>
                              );
                            }}
                          </Match>
                          <Match when={ofKind(item(), 'arg')}>
                            {(aItem) => {
                              const c = () => aItem().completion;
                              return (
                                <>
                                  <span class="sf-autocomplete__name">{c().label}</span>
                                  <Show when={c().badge}>
                                    <void-badge size="sm" variant="outline" color={completionColor(c().tone)}>{c().badge}</void-badge>
                                  </Show>
                                  <void-spacer />
                                  <Show when={c().subtitle}>
                                    <span class="sf-autocomplete__desc" title={c().subtitle}>{c().subtitle}</span>
                                  </Show>
                                </>
                              );
                            }}
                          </Match>
                          <Match when={ofKind(item(), '#')}>
                            {(chItem) => (
                              <>
                                <span class="sf-channel__hash">#</span>
                                <span class="sf-autocomplete__name">{chItem().label}</span>
                                <Show when={chItem().displayName}>
                                  <span class="sf-autocomplete__desc">{chItem().displayName}</span>
                                </Show>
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
            )}
          </For>
        </div>
      </void-dropzone>
      <Show when={cameraOpen()}>
        <CameraDialog
          onPhoto={attachPhoto}
          onClose={() => setCameraOpen(false)}
          onChooseFile={() => {
            setCameraOpen(false);
            dropzoneEl?.browse?.();
          }}
        />
      </Show>
    </div>
  );
}
