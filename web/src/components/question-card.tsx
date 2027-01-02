// SPDX-License-Identifier: Apache-2.0
// A question in chat: an A2UI card (the strict Voidable A2UI surface) built from the message's `a2ui_prompt`.
import { Show, createEffect, createMemo, createSignal, onCleanup, onSettled, untrack } from 'solid-js';
import { render, type JSX } from '@solidjs/web';
import { html } from 'lit';
import { keyed } from 'lit/directives/keyed.js';
import type { VoidA2uiSubmitDetail } from '@voidable/a2ui';
import type { Attachment, ChecklistItemState, Prompt, PromptOption, PromptResponse } from '@workfort/sharkfin-client';
import { formatFullTimestamp, formatTime } from '../lib/date';
import type { DeepLinkTarget } from '../lib/deeplink';
import { parseMarkdown } from '../lib/markdown';
import { attachmentKind } from '../lib/attachments';
import { MAX_NOTE_BYTES, NOTE_ROWS, clearNote, formatVideoTime, insertAtSelection, isSendKey, loadNote, noteLimit, saveNote } from '../lib/question-note';
import { guardTaps } from '../lib/tap-guard';
import { playbackTime } from '../lib/video-pool';
import {
  ATTACHMENT_SCHEME,
  OTHER_FIELD_ID,
  TIMESTAMP_ACTION,
  otherLabel,
  takesNote,
  PROMPT_MEDIA_ID,
  PROMPT_STRIP_ID,
  QUESTION_OPTIONS_ID,
  QUESTION_SURFACE_ID,
  CHECKLIST_ITEM_PREFIX,
  answerFromAction,
  buildQuestionSurface,
  canAnswerQuestion,
  checkedItems,
  checklistItemId,
  checklistProgress,
  describeAnswer,
  describeChecklistLock,
  isChecklist,
  isDecisionCard,
  optionLayout,
  optionMediaId,
  promptMedia,
  splitOptionLabel,
  type AnswerInput, type AnswerOutcome,
  type QuestionMediaKind,
} from '../lib/question';
import { MessageAttachments, QuestionImage, QuestionVideo, createQuestionGallery, type CaptionFold, type RefreshLink, type ViewerSender } from './attachments';
import { CardNote, CardOutcome } from './card-parts';
import { DecisionCard } from './decision-card';
import { inertRichText } from './inert-rich-text';
import { InlineNodes, MarkdownContent, type RenderCode, type RenderText } from './markdown-content';

type SurfaceModule = typeof import('@voidable/a2ui') & typeof import('../lib/question-checkbox') & typeof import('../lib/question-note-field') & typeof import('../lib/card-catalogs');
type SurfaceElement = HTMLElement & {
  payload: unknown;
  strict: boolean;
  allowPasswordFields: boolean;
  longTextRows?: number;
  longTextMaxRows?: number;
  renderers?: Record<string, unknown>;
  markdownRenderer?: (text: string, node: { componentId: string }) => Node;
  updateComplete?: Promise<unknown>;
  processPayload?: (messages: unknown) => void;
};

/** A resolved A2UI component node, as the surface hands it to a renderer. */
type ChildNode = { id: unknown; componentId: string; type: string };
const isChildNode = (v: unknown): v is ChildNode =>
  typeof v === 'object' && v !== null && typeof (v as ChildNode).componentId === 'string' && typeof (v as ChildNode).type === 'string';

let loading: Promise<SurfaceModule> | null = null;
/** Loads the A2UI surface the first time a question is on screen, so Chat doesn't open more slowly. */
export function loadQuestionSurface(): Promise<SurfaceModule> {
  loading ??= Promise.all([
    import('@voidable/a2ui'),
    import('../lib/question-checkbox'),
    import('../lib/question-note-field'),
    import('../lib/card-catalogs'),
    import('@voidable/a2ui/styles.css'),
  ]).then(([m, checkbox, note, catalogs]) => ({ ...m, ...checkbox, ...note, ...catalogs }));
  loading.catch(() => {
    loading = null;
  });
  return loading;
}

export interface QuestionCardProps {
  messageId?: number;
  prompt: Prompt;
  /** Who sent the card, at the top inside it, where nothing around it says so. */
  header?: JSX.Element;
  responses?: PromptResponse[];
  currentUsername?: string;
  currentUserType?: string;
  attachments?: Attachment[];
  refreshLink?: RefreshLink;
  /** Lightbox group: the message's, so the card's pictures and videos open with its other images. */
  group: string;
  sender?: ViewerSender;
  onAnswer?: (messageId: number, answer: AnswerInput) => Promise<AnswerOutcome>;
  /** Per-item state of a checklist card. */
  checklistState?: ChecklistItemState[];
  /** Ticks or unticks a checklist item; missing makes a checklist read-only. */
  onToggleChecklist?: (messageId: number, itemId: string, checked: boolean) => Promise<unknown>;
  /** The plain text, shown until the card has loaded, or if it can't be shown. */
  fallback: JSX.Element;
  /** Message's rich text (mentions, #channel refs, timestamps) for text runs of the question and locked options. */
  renderText?: RenderText;
  renderCode?: RenderCode;
  onNavigateDeepLink?: (target: DeepLinkTarget) => void;
  /** A user's display name, where the app knows one. */
  displayNameOf?: (username: string) => string | undefined;
}

/** The answer in the card's note, its options' Markdown formatted as on the card. */
function AnswerText(props: {
  text: string;
  renderText?: RenderText;
  renderCode?: RenderCode;
  onNavigateDeepLink?: (target: DeepLinkTarget) => void;
}) {
  const blocks = createMemo(() => parseMarkdown(props.text));
  return (
    <Show when={blocks().length === 1 && blocks()[0]!.type === 'paragraph' && blocks()[0]} fallback={<span class="sf-question__plain">{props.text}</span>}>
      {(b) => (
        <span class="sf-question__md">
          <InlineNodes
            nodes={(b() as Extract<ReturnType<typeof parseMarkdown>[number], { type: 'paragraph' }>).children}
            renderText={props.renderText}
            renderCode={props.renderCode}
            onNavigateDeepLink={props.onNavigateDeepLink}
          />
        </span>
      )}
    </Show>
  );
}

/** Component IDs whose text sits inside a control: a Button's child, a CheckBox's label. */
function controlTextIds(payload: unknown[]): Set<string> {
  const ids = new Set<string>();
  for (const m of payload as { updateComponents?: { components?: Record<string, unknown>[] } }[]) {
    for (const c of m.updateComponents?.components ?? []) {
      if (c.component === 'Button' && typeof c.child === 'string') ids.add(c.child);
      if (c.component === 'CheckBox' && typeof c.id === 'string') ids.add(c.id);
    }
  }
  return ids;
}

/** Keys of the texts a payload shows, to drop rendered text that is no longer on the card. */
function textKeys(payload: unknown[]): Set<string> {
  const inert = controlTextIds(payload);
  const keys = new Set<string>();
  for (const m of payload as { updateComponents?: { components?: Record<string, unknown>[] } }[]) {
    for (const c of m.updateComponents?.components ?? []) {
      const text = c.component === 'Text' ? c.text : c.component === 'CheckBox' ? c.label : undefined;
      if (typeof text === 'string') keys.add(textKey(c.id as string, text, inert.has(c.id as string)));
    }
  }
  return keys;
}
const textKey = (id: string, text: string, inert: boolean) => `${inert ? 'i' : 'r'}\u0000${id}\u0000${text}`;

function errorText(err: unknown, checklist = false): string {
  const msg = err instanceof Error ? err.message : String(err ?? '');
  if (/already answered/i.test(msg)) return checklist ? 'This checklist is already closed.' : 'Someone else answered first.';
  if (checklist) return msg ? `Couldn't save: ${msg}` : "Couldn't save.";
  return msg ? `Couldn't send your answer: ${msg}` : "Couldn't send your answer.";
}

/** How long a one-tap answer can be undone before it is sent. */
export const UNDO_MS = 5000;
/** What marks the chosen option of an answered card (see buildQuestionSurface). */
const CHOSEN = ' (chosen)';
/** The controls that answer; Undo is not one, so it always works. */
const ANSWER_CONTROLS = 'void-button:not([data-undo]), void-checkbox';

/** A question's card: the structured decision card when it has a header, steps or option notes, else the A2UI surface. */
export function QuestionCard(props: QuestionCardProps) {
  return (
    <Show when={isDecisionCard(props.prompt)} fallback={<SurfaceCard {...props} />}>
      <DecisionCard {...props} />
    </Show>
  );
}

function SurfaceCard(props: QuestionCardProps) {
  let root!: HTMLDivElement;
  let host!: HTMLDivElement;
  const [ready, setReady] = createSignal(false);
  const [failed, setFailed] = createSignal(false);
  const [sending, setSending] = createSignal(false);
  const [error, setError] = createSignal('');
  // A conflict's winning answer, until the push or history brings it.
  const [won, setWon] = createSignal<PromptResponse | null>(null);

  const response = () => props.responses?.[0] ?? won() ?? null;
  const withdrawn = () => Boolean(response()?.withdrawn);
  const lockedState = () => (withdrawn() ? 'withdrawn' : 'answered');
  const checklist = () => isChecklist(props.prompt);
  const allowed = () =>
    props.messageId != null && Boolean(checklist() ? props.onToggleChecklist : props.onAnswer) &&
    canAnswerQuestion(props.prompt, props.currentUsername, props.currentUserType);
  // A checklist stays open while a note or a tick is saving: only the item being saved is disabled.
  const interactive = () => allowed() && !response() && (checklist() || !sending());
  // The option of a one-tap answer that waits for its Undo time, and what the live regions say about it.
  const [waiting, setWaiting] = createSignal<string | null>(null);
  const [live, setLive] = createSignal('');
  const busy = () => sending() || waiting() !== null;
  // Checklist items being saved, with the value they are being set to.
  const [pending, setPending] = createSignal<ReadonlyMap<string, boolean>>(new Map());
  // Value equality: a live event that replaces the message row, the users map or the prompt object with
  // equal data (presence, a reaction, a history merge) must not rebuild the surface, which moves the
  // option pictures and replays an open viewer's fade-in.
  const chosen = createMemo(
    () =>
      checklist()
        ? new Set([...checkedItems(props.prompt, props.checklistState), ...(response()?.choices ?? [])])
        : new Set(response()?.choices ?? []),
    {
      equals: (a, b) => a.size === b.size && [...a].every((id) => b.has(id)),
    },
  );
  /** Whether an attachment of the card is a picture or a video (anything else plays as a video, or offers the file). */
  const kindOf = (id: string): QuestionMediaKind | undefined => {
    const a = props.attachments?.find((x) => x.id === id);
    return a ? (attachmentKind(a) === 'image' ? 'image' : 'video') : undefined;
  };
  // What stands above the options: the large picture or video, and the message's other pictures in a row under it.
  const media = createMemo(() => promptMedia(props.prompt, props.attachments));
  // One viewer for all of them, in the card's order: Next from the first shows the second in the first one's dialog.
  const mediaIds = createMemo(() =>
    [media().primary, ...media().strip, ...props.prompt.options.map(optionMediaId)].filter(
      (id): id is string => Boolean(id && props.attachments?.some((a) => a.id === id && !a.removal)),
    ),
  );
  // The unsent note (the free text answer), shared by the card's field and the viewer's: kept per message.
  const [note, setNote] = createSignal(loadNote(props.messageId));
  const hasNote = () => !checklist() && Boolean(props.prompt.other);
  // How much of the limit the note uses: counted from 90%, and Send is off over it (the text is kept).
  const limit = createMemo(() => noteLimit(note()));
  const limitText = () =>
    limit().over
      ? `The note is ${-limit().left} bytes over the ${MAX_NOTE_BYTES} byte limit. Shorten it to send; the text is kept.`
      : `${limit().left} bytes left in the note.`;
  // An option that takes no note was pressed while the field holds text: its answer can't carry it, so nothing is sent.
  const [noteBlocks, setNoteBlocks] = createSignal(false);
  /** Text left in the free text field when these options are chosen: it goes along as a note. Undefined when there is none, or none takes it. */
  const along = (choices: readonly string[] = []) =>
    hasNote() && note().trim() && props.prompt.options.some((o) => choices.includes(o.id!) && takesNote(o)) ? note().trim() : undefined;
  /** Refuses an option's answer that would leave unsent text behind, and says so. */
  function blockedByNote(choices: readonly string[] = []): boolean {
    const blocked = hasNote() && note().trim() !== '' && along(choices) === undefined;
    setNoteBlocks(blocked);
    if (blocked) setError('');
    return blocked;
  }
  /** What the card and the gallery show as the alert; the note's goes once the card is no longer this person's to answer. */
  const alertText = () =>
    noteBlocks() && interactive()
      ? `You typed text in ${otherLabel(props.prompt)}. Press Send to submit your note, or clear the field before picking an option.`
      : error();
  // The card's pictures and videos: Solid components in hosts the surface's Image and Video renderers hand back, kept
  // per attachment, so a rebuild of the surface never reloads them or closes their viewer.
  const pictures = new Map<string, { node: HTMLElement; dispose: () => void }>();
  const videos = new Map<string, { node: HTMLElement; dispose: () => void }>();
  const gallery = createQuestionGallery(mediaIds, props.refreshLink, () => {
    for (const p of [...pictures.values(), ...videos.values()]) {
      const open = p.node.querySelector('dialog[open]');
      if (open) return open;
    }
    return host;
  });

  const layout = createMemo(() => optionLayout(props.prompt, media()));
  // An answered question closes to the question and its answer, and opens again with its button. Not while someone
  // looks at it: a clip that plays or an open viewer keeps the card open until they close it.
  const [toggled, setToggled] = createSignal<boolean | null>(null);
  let inUse: boolean | undefined;
  const expanded = createMemo(() => {
    if (!response()) {
      inUse = undefined;
      return false;
    }
    inUse ??=
      untrack(gallery.open) ||
      [...videos.values()].some((v) => {
        const clip = v.node.querySelector('video');
        return Boolean(clip && !clip.paused && !clip.ended);
      });
    return toggled() ?? inUse;
  });
  const compact = () => Boolean(response()) && !checklist() && !expanded();
  const payload = createMemo(() => buildQuestionSurface(props.prompt, { interactive: interactive(), chosen: chosen(), timestamp: hasNote() && videoIds().length > 0, compact: compact() }, kindOf, media()), {
    equals: (a, b) => JSON.stringify(a) === JSON.stringify(b),
  });

  // Several answers: the options ticked so far, the same picks as the card's checkboxes (`/choices/<id>` in the
  // surface's data model) and the gallery's Select buttons, kept in step both ways.
  const [picks, setPicks] = createSignal<ReadonlySet<string>>(new Set(), {
    equals: (a, b) => a.size === b.size && [...a].every((id) => b.has(id)),
  });
  /** The picks as the data model holds them, every option present. */
  const picksModel = (set: ReadonlySet<string>): Record<string, boolean> =>
    Object.fromEntries(props.prompt.options.map((o) => [o.id!, set.has(o.id!)]));
  /** Follows a card checkbox (`opt-<id>-pick`) that was ticked or unticked. */
  function cardPick(componentId: string | null | undefined, checked: boolean): void {
    const id = /^opt-(.+)-pick$/.exec(componentId ?? '')?.[1];
    if (!id || !props.prompt.options.some((o) => o.id === id)) return;
    const next = new Set(picks());
    if (checked) next.add(id);
    else next.delete(id);
    setPicks(next);
  }
  /** Ticks or unticks an option from the gallery, and its checkbox on the card with it. */
  function togglePick(id: string): void {
    if (!interactive()) return;
    const next = new Set(picks());
    if (next.has(id)) next.delete(id);
    else next.add(id);
    setPicks(next);
    surface?.processPayload?.([
      { version: 'v0.9', updateDataModel: { surfaceId: QUESTION_SURFACE_ID, path: `/choices/${id}`, value: next.has(id) } },
    ]);
  }
  /** The option a picture or video of the card answers from the gallery: its own, or the only one for the question's. */
  function galleryOption(attachmentId: string): PromptOption | undefined {
    const own = props.prompt.options.find((o) => optionMediaId(o) === attachmentId);
    if (own) return own;
    const ofQuestion = attachmentId === media().primary || media().strip.includes(attachmentId);
    return ofQuestion && props.prompt.options.length === 1 ? props.prompt.options[0] : undefined;
  }

  /** A one-tap answer before it is sent, with Undo and Send now: below the card, and in the gallery. */
  function WaitingAnswer(p: { size?: 'sm' }) {
    // The second click of a double click on an option can land here once the row has moved the card.
    const once = (fn: () => void) => (e: MouseEvent) => {
      if (e.detail <= 1) fn();
    };
    return (
      <div
        class="sf-question__waiting"
        data-question-waiting
        // A key still held down from choosing must not press the button focus has moved to.
        onKeyDown={(e) => {
          if (e.repeat && (e.key === 'Enter' || e.key === ' ')) e.preventDefault();
        }}
      >
        <span class="sf-question__note">
          Answering: <AnswerText text={waitingText()} renderText={inertRichText} />
        </span>
        <void-button size={p.size} data-undo onClick={once(undo)}>
          Undo
        </void-button>
        <void-button size={p.size} onClick={once(sendNow)}>
          Send now
        </void-button>
      </div>
    );
  }

  /**
   * The controls below a picture or video in the open gallery (inside its `<void-*-caption>`, which Voidable moves into
   * the viewer): Select for one answer, a toggle and Submit (N) for several, and once answered a locked badge. A video
   * that takes a note has its field above them, and one bar of buttons: the note's at the start, the answer's at the end.
   * On a phone the note and the rest of a long caption wait behind one more button. Answering keeps the gallery open; the card itself is rebuilt when it closes.
   */
  function GalleryActions(p: { attachmentId: string; fold: CaptionFold }) {
    const option = () => galleryOption(p.attachmentId);
    // A video of a question that takes a note: the note is written beside it, as on the card.
    const noteHere = () => hasNote() && allowed() && !response() && kindOf(p.attachmentId) === 'video';
    let noteField: HTMLElement | undefined;
    let noteFocused = false;
    const fieldValue = () => nativeInput(noteField)?.value ?? note();
    const multi = () => props.prompt.mode === 'multi';
    const isChosen = () => {
      const o = option();
      return Boolean(o && chosen().has(o.id!));
    };
    return (
      <Show when={!checklist() && (response() || (allowed() && (option() || noteHere())))}>
        <div class="sf-gallery-actions" data-question-state={response() ? lockedState() : sending() ? 'sending' : waiting() ? 'waiting' : 'open'}>
          <Show when={!response() && noteHere()}>
            <div class="sf-gallery-note">
              <void-textarea
                class="sf-gallery-note__field"
                size="sm"
                autosize
                rows={NOTE_ROWS.min}
                max-rows={NOTE_ROWS.max}
                aria-label={otherLabel(props.prompt)}
                placeholder={otherLabel(props.prompt)}
                value={note()}
                disabled={busy()}
                ref={(el) => {
                  noteField = el;
                  el.addEventListener('void-input', (e) => changeNote((e as CustomEvent<{ value: string }>).detail.value, true));
                  el.addEventListener('focusin', () => (noteFocused = true));
                  // Typing is text, not the viewer's keys (play, seek, browse); Escape still closes it.
                  el.addEventListener('keydown', (e) => {
                    if (e.key === 'Escape') return;
                    e.stopPropagation();
                    if (isSendKey(e)) {
                      e.preventDefault();
                      void answer('other', { other_text: fieldValue() });
                    }
                  });
                }}
              />
              <Show when={limit().show}>
                <span class="sf-gallery-note__limit" role="status" data-note-counter data-over={limit().over ? 'true' : undefined}>
                  {limitText()}
                </span>
              </Show>
            </div>
          </Show>
          <div class="sf-gallery-bar">
            <Show when={!response() && noteHere()}>
              <div class="sf-gallery-bar__note">
                <void-button size="sm" disabled={busy()} onClick={() => insertTimestamp(nativeInput(noteField), noteFocused, p.attachmentId)}>
                  Insert timestamp
                </void-button>
                <void-button size="sm" disabled={busy() || limit().over} aria-busy={sending() ? 'true' : undefined} onClick={() => void answer('other', { other_text: fieldValue() })}>
                  Send
                </void-button>
              </div>
            </Show>
            <div class="sf-gallery-bar__answer">
              <Show
                when={!response()}
                fallback={
                  <void-badge size="sm" color={isChosen() ? 'success' : 'default'}>
                    {withdrawn() ? 'Withdrawn' : isChosen() ? `Answered: ${option()!.id}` : 'Answered'}
                  </void-badge>
                }
              >
                <Show when={waiting()}>
                  <WaitingAnswer size="sm" />
                </Show>
                <Show when={!waiting() && option()}>
                  {(o) => (
                    <Show
                      when={multi()}
                      fallback={
                        <void-button
                          variant="filled"
                          size="sm"
                          disabled={sending()}
                          aria-busy={sending() ? 'true' : undefined}
                          onClick={() => choose({ choice: o().id })}
                        >
                          {props.prompt.options.length === 1 ? o().label : `Select ${o().id}`}
                        </void-button>
                      }
                    >
                      <void-button
                        size="sm"
                        color={picks().has(o().id!) ? 'success' : 'default'}
                        aria-pressed={picks().has(o().id!) ? 'true' : 'false'}
                        disabled={sending()}
                        onClick={() => togglePick(o().id!)}
                      >
                        <Show when={picks().has(o().id!)} fallback={`Select ${o().id}`}>
                          Selected
                          <svg class="sf-gallery-actions__check" viewBox="0 0 16 16" fill="none" aria-hidden="true">
                            <path d="M3 8.5l3.25 3.25L13 5" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" />
                          </svg>
                        </Show>
                      </void-button>
                      <void-button
                        variant="filled"
                        size="sm"
                        disabled={picks().size === 0 || sending()}
                        aria-busy={sending() ? 'true' : undefined}
                        onClick={() => void answer('submit', { choices: picksModel(picks()) })}
                      >
                        {`Submit (${picks().size})`}
                      </void-button>
                    </Show>
                  )}
                </Show>
              </Show>
              {/* Shown on a phone only (chat.css). */}
              <Show when={(!response() && noteHere()) || p.fold.cut() || p.fold.open()}>
                <void-button class="sf-gallery-fold" size="sm" aria-expanded={p.fold.open() ? 'true' : 'false'} onClick={p.fold.toggle}>
                  <span class="sf-gallery-fold__label">{!response() && noteHere() ? otherLabel(props.prompt) : 'Details'}</span>
                  <svg class="sf-gallery-fold__icon" viewBox="0 0 16 16" fill="none" aria-hidden="true">
                    <path d="M3.5 10L8 5.5l4.5 4.5" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" />
                  </svg>
                </void-button>
              </Show>
            </div>
          </div>
          <span class="sf-visually-hidden" aria-live="polite">
            {live()}
          </span>
          <Show when={allowed() && alertText()}>
            <span class="sf-gallery-actions__error" role="alert">
              {alertText()}
            </span>
          </Show>
        </div>
      </Show>
    );
  }

  onCleanup(() => {
    for (const p of [...pictures.values(), ...videos.values()]) p.dispose();
    pictures.clear();
    videos.clear();
  });
  /** The card's videos in its order. */
  function videoIds(): string[] {
    return mediaIds().filter((id) => kindOf(id) === 'video');
  }
  const noteModel = (text = note()) => ({ version: 'v0.9', updateDataModel: { surfaceId: QUESTION_SURFACE_ID, path: '/other', value: text } });
  /** The text field the card shows, and the native textarea inside it. */
  // The surface's own note field (not the viewer's, which can sit inside the surface's element too).
  const cardField = () =>
    [...(surface?.querySelectorAll<HTMLElement>('void-textarea') ?? []), ...(surface?.shadowRoot?.querySelectorAll<HTMLElement>('void-textarea') ?? [])].find(
      (f) => !f.closest('.sf-gallery-note'),
    ) ?? null;
  const nativeInput = (field: Element | null | undefined): HTMLTextAreaElement | null =>
    !field ? null : field instanceof HTMLTextAreaElement ? field : (field.shadowRoot?.querySelector('textarea') ?? field.querySelector('textarea'));
  /** The card's text field an event came from (through the surface's shadow root, if it has one). */
  const fieldIn = (e: Event): HTMLElement | undefined =>
    e.composedPath().find((n): n is HTMLElement => n instanceof HTMLElement && n.tagName === 'VOID-TEXTAREA');
  // Whether the card's field was ever focused (a caret to insert at), and the clip played or sought last.
  let fieldTouched = false;
  // The note's caret as a mouse or touch press on Insert timestamp began; only for the insertion that press makes.
  let cardSel: [number, number] | null = null;
  let lastVideo: string | undefined;
  /** The note changed (typed, or inserted): kept for a reload, and shown in the card's field. */
  function changeNote(text: string, toCard: boolean): void {
    setNote(text);
    saveNote(props.messageId, text);
    if (text.trim() === '') setNoteBlocks(false);
    if (toCard) surface?.processPayload?.([noteModel(text)]);
  }
  /** The attachment whose time goes into the note, and the option ID to prefix it with, if any. */
  function timestampSource(preferred?: string): { id: string; prefix: string } | undefined {
    const ids = videoIds();
    if (ids.length === 0) return undefined;
    const id = preferred && ids.includes(preferred)
      ? preferred
      : ids.includes(props.prompt.media ?? '')
        ? props.prompt.media!
        : lastVideo && ids.includes(lastVideo)
          ? lastVideo
          : ids[0]!;
    const option = props.prompt.options.find((o) => optionMediaId(o) === id);
    return { id, prefix: ids.length > 1 && option && id !== props.prompt.media ? `${option.id} ` : '' };
  }
  /**
   * Puts the time of a video at the caret of a field (the card's, or the viewer's), replacing the selection; at the end
   * when the field was never focused. Leaves the field focused with the caret after it. Doesn't touch playback.
   */
  function insertTimestamp(input: HTMLTextAreaElement | null, focused: boolean, preferred?: string, sel?: [number, number] | null): void {
    const source = timestampSource(preferred);
    const node = source ? videos.get(source.id)?.node.querySelector('video') : null;
    if (!source || !node || !interactive()) return;
    const stamp = source.prefix + formatVideoTime(playbackTime(node));
    const text = input?.value ?? note();
    // The caret as Insert timestamp was pressed (the press blurs the field, and its value sync can move the caret).
    const at = sel && focused ? sel : focused && input ? [input.selectionStart ?? text.length, input.selectionEnd ?? text.length] : [text.length, text.length];
    const next = insertAtSelection(text, at[0]!, at[1]!, stamp);
    if (input) input.value = next.text;
    // The field elements keep their own value in step with the model.
    for (const f of [cardField(), input?.getRootNode() instanceof ShadowRoot ? (input.getRootNode() as ShadowRoot).host : null]) {
      if (f && 'value' in f) (f as HTMLInputElement).value = next.text;
    }
    changeNote(next.text, true);
    fieldTouched = true;
    if (!input?.isConnected) return;
    // Only now, never again on a later frame: by then the person may have selected something else or left the field.
    input.focus();
    input.setSelectionRange(next.caret, next.caret);
  }
  /** The caption of a card video: the question for its own, "A: label" for an option's. */
  function mediaCaption(componentId: string): string {
    if (componentId === PROMPT_MEDIA_ID) return props.prompt.question;
    const o = props.prompt.options.find((x) => componentId === `opt-${x.id}-media`);
    return o ? `${o.id}: ${o.label}` : '';
  }
  function video(id: string, caption: string): HTMLElement | null {
    const cached = videos.get(id);
    if (cached) return cached.node;
    const attachment = props.attachments?.find((a) => a.id === id);
    if (!attachment) return null;
    const node = document.createElement('div');
    node.className = 'sf-question__player';
    const dispose = render(
      () => (
        <QuestionVideo
          attachment={props.attachments?.find((a) => a.id === id) ?? attachment}
          group={props.group}
          gallery={gallery}
          refreshLink={props.refreshLink}
          sender={props.sender}
          caption={caption}
          actions={(fold) => <GalleryActions attachmentId={id} fold={fold} />}
        />
      ),
      node,
    );
    videos.set(id, { node, dispose });
    return node;
  }
  function picture(id: string, description: string): HTMLElement | null {
    const cached = pictures.get(id);
    if (cached) return cached.node;
    const attachment = props.attachments?.find((a) => a.id === id);
    if (!attachment) return null;
    const node = document.createElement('div');
    node.className = 'sf-question__picture';
    const dispose = render(
      () => (
        <QuestionImage
          attachment={props.attachments?.find((a) => a.id === id) ?? attachment}
          group={props.group}
          gallery={gallery}
          refreshLink={props.refreshLink}
          sender={props.sender}
          caption={description}
          actions={(fold) => <GalleryActions attachmentId={id} fold={fold} />}
        />
      ),
      node,
    );
    pictures.set(id, { node, dispose });
    return node;
  }

  // Markdown of the question and options: Solid roots in hosts the surface's markdownRenderer hands back,
  // kept per component and text so a re-render reuses them, disposed once their text leaves the card.
  const texts = new Map<string, { node: HTMLElement; dispose: () => void }>();
  onCleanup(() => {
    for (const t of texts.values()) t.dispose();
    texts.clear();
  });
  let inertIds = new Set<string>();
  /** The option whose button or line this text is; a checkbox has its label as it is. */
  const optionOfText = (componentId: string): PromptOption | undefined =>
    props.prompt.mode === 'single' ? props.prompt.options.find((o) => componentId === `opt-${o.id}-text` || componentId === `opt-${o.id}-pick`) : undefined;
  /**
   * An option of a list: its ID in a square, its title, and its detail on a line of its own. In a row of buttons only
   * the label shows. What is left out is still read and copied: the text is "A: label" everywhere.
   */
  function optionText(o: PromptOption, inert: boolean, suffix: string): JSX.Element {
    const inline = (text: string) => {
      const [b, ...more] = parseMarkdown(text);
      if (b?.type !== 'paragraph' || more.length > 0) return text;
      return inert ? (
        <InlineNodes nodes={b.children} renderText={inertRichText} inert />
      ) : (
        <InlineNodes nodes={b.children} renderText={props.renderText} renderCode={props.renderCode} onNavigateDeepLink={props.onNavigateDeepLink} />
      );
    };
    if (layout() === 'buttons') {
      return (
        <>
          <span class="sf-option__sep">{o.id}: </span>
          {inline(o.label)}
          {suffix}
        </>
      );
    }
    const { title, sep, detail } = splitOptionLabel(o.label);
    return (
      <span class="sf-option">
        <span class="sf-option__id">
          {o.id}
          <span class="sf-option__sep">: </span>
        </span>
        <span class="sf-option__text">
          <span class="sf-option__title">
            {inline(title)}
            {suffix}
            <span class="sf-option__sep">{sep}</span>
          </span>
          <Show when={detail}>
            <span class="sf-option__detail">{inline(detail)}</span>
          </Show>
        </span>
      </span>
    );
  }
  function markdown(text: string, node: { componentId: string }): Node {
    const inert = inertIds.has(node.componentId);
    const key = textKey(node.componentId, text, inert);
    const cached = texts.get(key);
    if (cached) return cached.node;
    const blocks = parseMarkdown(text);
    const inline = blocks.length === 0 || (blocks.length === 1 && blocks[0]!.type === 'paragraph');
    const host = document.createElement(inline || inert ? 'span' : 'div');
    host.className = 'sf-question__md';
    const option = optionOfText(node.componentId);
    const plain = () => {
      if (inline) {
        const nodes = blocks[0]?.type === 'paragraph' ? blocks[0].children : [];
        return inert ? (
          <InlineNodes nodes={nodes} renderText={inertRichText} inert />
        ) : (
          <InlineNodes nodes={nodes} renderText={props.renderText} renderCode={props.renderCode} onNavigateDeepLink={props.onNavigateDeepLink} />
        );
      }
      // Inside a control only a line fits: anything more stays as written.
      if (inert) return text;
      return <MarkdownContent content={text} renderText={props.renderText} renderCode={props.renderCode} onNavigateDeepLink={props.onNavigateDeepLink} />;
    };
    // The layout can change while the text stays: a picture of the message that arrives, or is removed.
    const dispose = render(() => <>{option && layout() !== 'grid' ? optionText(option, inert, text.endsWith(CHOSEN) ? CHOSEN : '') : plain()}</>, host);
    texts.set(key, { node: host, dispose });
    return host;
  }
  /** Disposes rendered text the shown payload no longer has. */
  function pruneTexts(p: unknown[]): void {
    const keep = textKeys(p);
    for (const [key, t] of texts) {
      if (keep.has(key)) continue;
      t.dispose();
      texts.delete(key);
    }
  }

  let surface: SurfaceElement | undefined;
  // The payload the surface shows now.
  let applied: unknown[] | undefined;
  onSettled(() => {
    loadQuestionSurface().then(
      (mod) => {
        if (!host.isConnected && !host.parentNode) return;
        const el = document.createElement('void-a2ui-surface') as SurfaceElement;
        el.strict = true;
        el.allowPasswordFields = false;
        el.longTextRows = 1;
        el.longTextMaxRows = NOTE_ROWS.max;
        el.renderers = {
          Image: (node: { componentId: string; properties?: Record<string, unknown> }, ctx: unknown, depth: number) => {
            const props = mod.readProps(node as never) as Record<string, unknown>;
            const url = mod.unwrapString(props.url);
            if (url.startsWith(ATTACHMENT_SCHEME)) {
              return picture(url.slice(ATTACHMENT_SCHEME.length), mod.unwrapString(props.description)) ?? '';
            }
            return mod.defaultRenderers.Image(node as never, ctx as never, depth);
          },
          Video: (node: { componentId: string; properties?: Record<string, unknown> }, ctx: unknown, depth: number) => {
            const props = mod.readProps(node as never) as Record<string, unknown>;
            const url = mod.unwrapString(props.url);
            if (url.startsWith(ATTACHMENT_SCHEME)) {
              return video(url.slice(ATTACHMENT_SCHEME.length), mediaCaption(node.componentId)) ?? '';
            }
            return mod.defaultRenderers.Video(node as never, ctx as never, depth);
          },
          // The message's other pictures: a row of small ones. Picture options in shared grid tracks, so their columns line up across rows (#voidable#506);
          // every other row (Other and its Send button) as the surface draws it.
          Row: (node: { componentId: string }, ctx: { renderNode: (n: unknown, depth?: number) => unknown }, depth: number) => {
            const strip = node.componentId === PROMPT_STRIP_ID;
            if (!strip && node.componentId !== QUESTION_OPTIONS_ID) return mod.defaultRenderers.Row(node as never, ctx as never, depth);
            const children = mod.unwrapValue<unknown[]>(mod.readProps(node as never).children);
            const nodes = Array.isArray(children) ? children.filter(isChildNode) : [];
            const cells = nodes.map((child) => keyed(child.id, ctx.renderNode(child, depth + 1)));
            return strip
              ? html`<div class="sf-question__strip">${cells}</div>`
              : html`<void-card-grid class="sf-question__options">${cells}</void-card-grid>`;
          },
          // The card draws its own frame, around its header and its answer too.
          Card: (node: { componentId: string }, ctx: { renderNode: (n: unknown, depth?: number) => unknown }, depth: number) =>
            ctx.renderNode(mod.unwrapValue(mod.readProps(node as never).child), depth + 1),
          Column: (node: { componentId: string }, ctx: unknown, depth: number) => {
            const column = mod.defaultRenderers.Column(node as never, ctx as never, depth);
            return node.componentId === QUESTION_OPTIONS_ID && !checklist() ? html`<div class=${`sf-question__${layout()}`}>${column}</div>` : column;
          },
          // The surface's only TextField is the note.
          TextField: mod.noteField,
          CheckBox: checklist()
            ? mod.createMarkdownCheckBox((componentId) => itemDisabled(checklistItemId(props.prompt, componentId)))
            : mod.markdownCheckBox,
        };
        el.markdownRenderer = markdown;
        el.addEventListener('void-a2ui-error', () => setFailed(true));
        // A card checkbox changed: the gallery's toggles follow.
        el.addEventListener('void-change', (e) => {
          const box = (e.target as Element | null)?.closest?.('void-checkbox[data-component-id]');
          if (!box) return;
          const checked = Boolean((e as CustomEvent<{ checked?: boolean }>).detail?.checked);
          if (checklist()) {
            const item = checklistItemId(props.prompt, box.getAttribute('data-component-id'));
            if (item) void toggleItem(item, checked);
            return;
          }
          cardPick(box.getAttribute('data-component-id'), checked);
        });
        el.addEventListener('void-a2ui-action', (e) => {
          const detail = (e as CustomEvent<{ name: string; context?: Record<string, unknown> }>).detail;
          if (detail.name === TIMESTAMP_ACTION) {
            const sel = cardSel;
            cardSel = null;
            insertTimestamp(nativeInput(cardField()), fieldTouched, undefined, sel);
            return;
          }
          if (detail.name === 'choose') choose(detail.context ?? {});
          else void answer(detail.name, detail.context ?? {});
        });
        // Typing in the note: kept as a draft, and what the viewer's field shows.
        const typed = (e: Event) => {
          const t = fieldIn(e);
          if (!t) return;
          const value = (e as CustomEvent<{ value?: string }>).detail?.value ?? (t as HTMLInputElement).value ?? '';
          if (value !== note()) changeNote(value, false);
        };
        el.addEventListener('void-input', typed);
        el.addEventListener('void-change', typed);
        // The caret as Insert timestamp is pressed, before the press blurs the note.
        for (const type of ['pointerdown', 'mousedown']) {
          el.addEventListener(
            type,
            (e) => {
              const b = e.composedPath().find((n): n is HTMLElement => n instanceof HTMLElement && n.tagName === 'VOID-BUTTON');
              const i = b?.textContent?.trim() === 'Insert timestamp' ? nativeInput(cardField()) : null;
              if (i && i.selectionStart !== null) cardSel = [i.selectionStart, i.selectionEnd ?? i.selectionStart];
            },
            true,
          );
        }
        // A key (Enter or Space on the button) uses the note's caret of now, also after a press let go off the button.
        el.addEventListener('keydown', () => (cardSel = null), true);
        el.addEventListener('focusin', (e) => {
          if (fieldIn(e)) fieldTouched = true;
        });
        // The clip played or sought last, for a note on options with videos.
        for (const type of ['play', 'seeked']) {
          host.addEventListener(
            type,
            (e) => {
              const id = [...videos].find(([, v]) => v.node.contains(e.target as Node))?.[0];
              if (id) lastVideo = id;
            },
            true,
          );
        }
        // Enter in the Other field sends it, as its Send button does (same guards and validation).
        el.addEventListener('void-a2ui-submit', (e) => {
          const detail = (e as CustomEvent<VoidA2uiSubmitDetail>).detail;
          if (detail?.sourceComponentId !== OTHER_FIELD_ID) return;
          e.preventDefault();
          void answer('other', { other_text: detail.value });
        });
        surface = el;
        applied = payload();
        inertIds = controlTextIds(applied);
        el.payload = note() ? [...applied, noteModel()] : applied;
        host.appendChild(el);
        void Promise.resolve(el.updateComplete).then(() => {
          setReady(true);
          syncDisabled();
        });
      },
      () => setFailed(true),
    );
  });
  createEffect(
    () => ({ p: payload(), open: gallery.open() }),
    ({ p, open }) => {
      // Not while a picture's or video's viewer is open: the rebuild would move its dialog and replay its fade-in.
      // A change that came meanwhile is applied when the viewer closes.
      if (!surface || open || p === applied) return;
      applied = p;
      inertIds = controlTextIds(p);
      // Rebuild the surface: strict mode refuses components a state change leaves unreachable. The rebuild moves the
      // card's videos, and a video taken out of the page pauses: those that were playing go on afterwards.
      const playing = [...videos.values()]
        .map((v) => v.node.querySelector('video'))
        .filter((v): v is HTMLVideoElement => Boolean(v && !v.paused && !v.ended));
      // The rebuild resets the data model: the options ticked so far (on the card or in the gallery) stay ticked.
      // A checklist's items being saved keep the value they are being set to.
      const kept = props.prompt.mode === 'multi' && picks().size > 0
        ? [{ version: 'v0.9', updateDataModel: { surfaceId: QUESTION_SURFACE_ID, path: '/choices', value: picksModel(picks()) } }]
        : [...pending()].map(([id, value]) => ({
            version: 'v0.9',
            updateDataModel: { surfaceId: QUESTION_SURFACE_ID, path: `/items/${id}`, value },
          }));
      surface.payload = [{ version: 'v0.9', deleteSurface: { surfaceId: QUESTION_SURFACE_ID } }, ...p, ...kept, ...(note() ? [noteModel()] : [])];
      fieldTouched = false;
      cardSel = null;
      const shown = surface;
      void Promise.resolve(shown.updateComplete).then(() => {
        for (const v of playing) if (v.isConnected && v.paused) void Promise.resolve(v.play()).catch(() => {});
        if (surface === shown && applied === p) pruneTexts(p);
        syncDisabled();
      });
    },
  );

  // This person's answer has the text, as the answer or as its note (sent here or in another tab): the draft is done.
  // Any other answer, also their own pick of an option without it, leaves the unsent note, shown on the locked card.
  createEffect(
    () => response(),
    (r) => {
      if (!r || r.withdrawn || !props.currentUsername || r.responder !== props.currentUsername) return;
      if ((r.otherText || r.note || '').trim() !== note().trim()) return;
      clearNote(props.messageId);
      setNote('');
    },
  );
  // The note of a card answered without it: kept, shown and copyable, labelled as not sent.
  const unsent = () => (response() && note().trim() !== '' ? note() : '');

  // Not reactive state: setSending(true) is only seen after the next flush, and a second
  // action dispatched before then (a double click) must still be refused.
  let answering = false;

  // A one-tap answer (an option's button) is held for UNDO_MS first: nothing is sent if it is undone, or if the card
  // goes away. Not reactive, for the same reason as `answering`.
  let held: { context: Record<string, unknown>; timer: ReturnType<typeof setTimeout>; from: HTMLElement | null } | undefined;
  const waitingText = () => {
    const id = waiting();
    return id === null ? '' : describeAnswer(props.prompt, { choices: [id] } as PromptResponse);
  };
  const focused = () => (root.getRootNode() as Document | ShadowRoot).activeElement as HTMLElement | null;
  const openViewer = () => root.querySelector<HTMLDialogElement>('dialog.void-lightbox-viewer[open]');

  /** An option was pressed: shows it with Undo, and sends it when the time is up. */
  function choose(context: Record<string, unknown>): void {
    if (held || answering || !interactive() || checklist() || props.messageId == null || !props.onAnswer) return;
    const req = answerFromAction(props.prompt, 'choose', context);
    if ('error' in req) {
      setError(req.error);
      return;
    }
    if (blockedByNote(req.choices)) return;
    if (along(req.choices) && limit().over) {
      setError(limitText());
      return;
    }
    setError('');
    const timer = setTimeout(() => {
      // Still mounted but no longer shown: as if the reader had left.
      if (root.checkVisibility?.() === false) release();
      else sendNow();
    }, UNDO_MS);
    held = { context, timer, from: focused()?.closest<HTMLElement>('void-button') ?? null };
    setWaiting(req.choices![0]!);
    setLive(`Answering: ${describeAnswer(props.prompt, { choices: req.choices } as PromptResponse)}. Undo within ${UNDO_MS / 1000} seconds.`);
  }
  /** Ends the wait without sending; returns what was held. */
  function release(said = ''): typeof held {
    const was = held;
    if (!was) return undefined;
    clearTimeout(was.timer);
    held = undefined;
    setWaiting(null);
    setLive(said);
    return was;
  }
  function sendNow(): void {
    keepCardFocus();
    const was = release();
    if (was) void answer('choose', was.context);
  }
  function undo(): void {
    keepCardFocus();
    const was = release('Answer undone. Nothing was sent.');
    // Back to the option it came from, once its button is enabled again.
    requestAnimationFrame(() => {
      if (held || !root.isConnected) return;
      const back = was?.from?.isConnected ? was.from : openViewer()?.querySelector<HTMLElement>('.sf-gallery-bar__answer void-button');
      back?.focus({ preventScroll: true });
    });
  }
  /** Before the focused Undo or Send now goes: focus stays in the viewer, or on the card. */
  function keepCardFocus(): void {
    if (keepViewerFocus(true) || !focused()?.closest('[data-question-waiting]')) return;
    // Only while it holds focus: a press on the card's text must not focus it.
    root.tabIndex = -1;
    root.addEventListener('blur', () => root.removeAttribute('tabindex'), { once: true });
    root.focus({ preventScroll: true });
  }
  createEffect(
    () => waiting(),
    (id) => {
      if (id === null) return;
      const undoButton = (openViewer() ?? root.querySelector(':scope > [data-question-waiting]'))?.querySelector<SurfaceElement>('[data-undo]');
      void Promise.resolve(undoButton?.updateComplete).then(() => {
        if (held) undoButton?.focus({ preventScroll: true });
      });
    },
  );
  // Answered elsewhere, or no longer this person's to answer: the held answer is dropped.
  createEffect(
    () => interactive(),
    (open) => {
      if (open || !held) return;
      keepCardFocus();
      release('Your answer was not sent.');
    },
  );
  onSettled(() => {
    const stopGuard = guardTaps(root, ANSWER_CONTROLS);
    const left = () => {
      if (document.visibilityState === 'hidden') release();
    };
    const gone = () => void release();
    document.addEventListener('visibilitychange', left);
    window.addEventListener('pagehide', gone);
    return () => {
      stopGuard();
      document.removeEventListener('visibilitychange', left);
      window.removeEventListener('pagehide', gone);
      if (held) clearTimeout(held.timer);
      held = undefined;
    };
  });

  async function answer(name: string, context: Record<string, unknown>): Promise<void> {
    // Checked and set before anything waits: a double click sends once.
    if (answering || held || !interactive() || props.messageId == null || !props.onAnswer) return;
    if (checklist() && name !== 'other') return;
    const req = answerFromAction(props.prompt, name, context);
    if ('error' in req) {
      setError(req.error);
      return;
    }
    if (name === 'other') setNoteBlocks(false);
    else if (blockedByNote(req.choices)) return;
    const withNote = name === 'other' ? undefined : along(req.choices);
    if (noteLimit((name === 'other' ? req.otherText : withNote) ?? '').over) {
      setError(limitText());
      return;
    }
    answering = true;
    // Answered from the open gallery: its button is about to be disabled and then swapped for the badge. Not every
    // viewer keeps focus when a focused child goes (a video's, a caption lent to another picture's viewer), so focus
    // moves to the viewer's Close first, and its keys keep browsing.
    const viewer = keepViewerFocus(true);
    setSending(true);
    setError('');
    try {
      const res = await props.onAnswer(props.messageId, withNote ? { ...req, note: withNote } : req);
      if (checklist()) {
        if (res?.conflict) {
          // Not accepted: the note stays in the field.
          setError(withdrawn() ? 'This checklist was withdrawn.' : 'This checklist is already closed.');
        } else {
          // A note leaves the checklist open: clear the field and its draft for the next one.
          clearNote(props.messageId);
          setNote('');
          surface?.processPayload?.([noteModel('')]);
          // Sent with Enter, the field still has focus, and the surface doesn't write to a focused field.
          const field = cardField() as (HTMLElement & { value: string }) | null;
          if (field) field.value = '';
        }
      } else {
        if (res?.response) setWon(res.response);
        if (name === 'choose' && !res?.conflict) setLive('Your answer was sent.');
        if (res?.conflict) setError(res.response?.withdrawn ? 'This question was withdrawn, so your answer was not sent.' : 'Someone else answered first.');
        // Only an accepted answer that took the text clears it; after a conflict, or typed since, it stays, shown as not sent.
        if ((name === 'other' || note().trim() === (withNote ?? '')) && res?.response && !res.conflict) {
          clearNote(props.messageId);
          setNote('');
        }
      }
    } catch (err) {
      setError(errorText(err, checklist()));
    } finally {
      answering = false;
      setSending(false);
      if (viewer) requestAnimationFrame(() => keepViewerFocus(false, viewer));
    }
  }

  /**
   * Keeps focus inside the open gallery viewer while answering from it: moves it to the viewer's Close (or the dialog)
   * when it is on the gallery's controls (`fromControls`) or has fallen out of the viewer. Returns the viewer, if any.
   */
  function keepViewerFocus(fromControls: boolean, viewer?: HTMLDialogElement): HTMLDialogElement | undefined {
    const active = document.activeElement;
    const dlg = viewer ?? active?.closest<HTMLDialogElement>('dialog.void-lightbox-viewer[open]') ?? undefined;
    if (!dlg?.open) return undefined;
    const onControls = Boolean(active?.closest('.sf-gallery-actions'));
    if ((fromControls && onControls) || !active || !dlg.contains(active)) {
      (dlg.querySelector<HTMLElement>('.void-lightbox-viewer-close') ?? dlg).focus();
    }
    return dlg;
  }

  /** Whether a checklist item's box is read-only: the checklist is locked or read-only, or the item is saving. */
  function itemDisabled(item: string | undefined): boolean {
    return !interactive() || (item !== undefined && pending().has(item));
  }
  /** Sets the boxes' disabled state, which a payload rebuild alone doesn't change (e.g. on lock). */
  function syncDisabled(): void {
    if (!surface) return;
    const roots: ParentNode[] = [surface, ...(surface.shadowRoot ? [surface.shadowRoot] : [])];
    // The note's Send is off while the note is over the limit (the text is kept).
    for (const root of roots) {
      const send = root.querySelector<HTMLElement & { disabled: boolean }>('[data-note-send]');
      if (send) send.disabled = limit().over || waiting() !== null;
      // While an answer waits for its Undo time, nothing else on the card answers.
      if (props.prompt.mode === 'multi' || checklist()) continue;
      for (const c of root.querySelectorAll<HTMLElement & { disabled: boolean }>('void-button, void-textarea')) {
        if (c !== send && !c.closest('[data-attachment]')) c.disabled = waiting() !== null;
      }
    }
    if (!checklist()) return;
    for (const root of roots) {
      for (const box of root.querySelectorAll<HTMLElement & { disabled: boolean }>(`void-checkbox[data-component-id^="${CHECKLIST_ITEM_PREFIX}"]`)) {
        box.disabled = itemDisabled(checklistItemId(props.prompt, box.getAttribute('data-component-id')));
      }
    }
  }
  createEffect(
    () => ({ i: interactive(), p: pending(), o: limit().over, w: waiting() }),
    () => syncDisabled(),
  );
  /** Puts a box back to the stored state (a refused or failed tick). */
  function resetItem(item: string): void {
    surface?.processPayload?.([
      { version: 'v0.9', updateDataModel: { surfaceId: QUESTION_SURFACE_ID, path: `/items/${item}`, value: chosen().has(item) } },
    ]);
  }
  /** Ticks or unticks a checklist item: disabled while saving, the stored state shown once saved. */
  async function toggleItem(item: string, checked: boolean): Promise<void> {
    if (!interactive() || pending().has(item) || props.messageId == null || !props.onToggleChecklist) {
      resetItem(item);
      return;
    }
    if (chosen().has(item) === checked) return;
    setPending((prev) => new Map(prev).set(item, checked));
    setError('');
    try {
      await props.onToggleChecklist(props.messageId, item, checked);
    } catch (err) {
      setError(errorText(err, true));
      setPending((prev) => {
        const next = new Map(prev);
        next.delete(item);
        return next;
      });
      resetItem(item);
      return;
    }
    setPending((prev) => {
      const next = new Map(prev);
      next.delete(item);
      return next;
    });
  }

  const fallbackFiles = () => (props.attachments ?? []).filter((a) => mediaIds().includes(a.id));
  const forText = () => (props.prompt.for?.length ? props.prompt.for.map((u) => `@${u}`).join(', ') : 'any person');

  return (
    <div
      ref={root}
      class={[
        'sf-question sf-question--card',
        {
          'sf-question--compact': compact(),
          'sf-question--locked': Boolean(response()),
          'sf-question--readonly': !allowed(),
          'sf-question--pictures': props.prompt.options.some((o) => optionMediaId(o)),
          'sf-question--media': Boolean(media().primary),
          'sf-question--checklist': checklist(),
        },
      ]}
      data-question-state={response() ? lockedState() : allowed() ? (sending() ? 'sending' : waiting() ? 'waiting' : 'open') : 'readonly'}
      aria-busy={sending() ? 'true' : undefined}
    >
      {props.header}
      <Show when={!ready() || failed()}>{props.fallback}</Show>
      {/* The message's file list leaves the card's files out: without the card they are listed here. */}
      <Show when={failed() && fallbackFiles().length > 0}>
        <MessageAttachments attachments={fallbackFiles()} group={props.group} refreshLink={props.refreshLink} sender={props.sender} />
      </Show>
      <div ref={host} class="sf-question__surface" hidden={!ready() || failed()} role="group" aria-label={`${checklist() ? 'Checklist' : 'Question'}: ${props.prompt.question}`} />
      <Show when={waiting() && !response()}>
        <WaitingAnswer />
      </Show>
      <span class="sf-visually-hidden" aria-live="polite" data-question-live>
        {live()}
      </span>
      <Show when={ready() && !failed()}>
        <Show when={checklist() && !response()}>
          <p class="sf-question__note sf-question__progress" role="status" data-checklist-progress>
            {checklistProgress(props.prompt, chosen())}
          </p>
        </Show>
        <Show when={checklist() && !withdrawn() && response()}>
          {(r) => (
            <p class="sf-question__note" role="status">
              {describeChecklistLock(props.prompt, r()).verb} by <strong>@{r().responder}</strong>
              <Show when={r().respondedAt}>
                {' '}
                <time datetime={r().respondedAt} title={formatFullTimestamp(r().respondedAt)}>
                  at {formatTime(r().respondedAt)}
                </time>
              </Show>
              : <AnswerText text={describeChecklistLock(props.prompt, r()).text} renderText={props.renderText} renderCode={props.renderCode} onNavigateDeepLink={props.onNavigateDeepLink} />
            </p>
          )}
        </Show>
        <Show when={(withdrawn() || !checklist()) && response()}>
          {(r) => (
            <>
              <div class="sf-question__ended">
                <CardOutcome tone={withdrawn() ? 'neutral' : 'success'}>
                  <Show
                    when={!withdrawn() && r().responder === props.currentUsername}
                    fallback={
                      <>
                        {withdrawn() ? 'Withdrawn by ' : 'Answered by '}
                        <strong>@{r().responder}</strong>
                        <Show when={r().respondedAt}>
                          {' '}
                          <time datetime={r().respondedAt} title={formatFullTimestamp(r().respondedAt)}>
                            at {formatTime(r().respondedAt)}
                          </time>
                        </Show>
                        {withdrawn() && !r().reason ? '' : ': '}
                      </>
                    }
                  >
                    You answered{' '}
                  </Show>
                  <AnswerText text={withdrawn() ? (r().reason ?? '') : describeAnswer(props.prompt, r(), !checklist())} renderText={props.renderText} renderCode={props.renderCode} onNavigateDeepLink={props.onNavigateDeepLink} />
                </CardOutcome>
                <Show when={!checklist()}>
                  <void-button
                    class="sf-question__toggle"
                    size="sm"
                    variant="ghost"
                    aria-label="Details"
                    aria-expanded={expanded() ? 'true' : 'false'}
                    onClick={() => setToggled(!expanded())}
                  >
                    <svg viewBox="0 0 16 16" fill="none" aria-hidden="true">
                      <path d="M3.5 6L8 10.5 12.5 6" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" />
                    </svg>
                  </void-button>
                </Show>
              </div>
              <CardNote note={r().note} open={expanded()} />
            </>
          )}
        </Show>
        <Show when={!allowed() && !response()}>
          <p class="sf-question__note">For {forText()} to {checklist() ? 'tick' : 'answer'}.</p>
        </Show>
        <Show when={props.prompt.other && interactive() && limit().show}>
          <p class="sf-question__note" role="status" data-note-counter data-over={limit().over ? 'true' : undefined}>
            {limitText()}
          </p>
        </Show>
        <Show when={unsent()}>
          <div class="sf-question__unsent" data-unsent-note>
            <span class="sf-question__note">Your note was not sent:</span>
            <textarea class="sf-question__unsent-text" readonly rows={3} aria-label="Your note was not sent" value={unsent()} />
          </div>
        </Show>
        <Show when={alertText()}>
          <p class="sf-question__error" role="alert">
            {alertText()}
          </p>
        </Show>
      </Show>
    </div>
  );
}
