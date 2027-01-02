// SPDX-License-Identifier: Apache-2.0
// A question with a header, steps or option notes: the structured decision card, the same in Chat and in Decisions.
// Any app can send one. Its header, steps and outcome are plain text; only the question is Markdown.
import { For, Show, createEffect, createMemo, createSignal, onSettled } from 'solid-js';
import type { Attachment, PromptOption, PromptResponse, PromptStep } from '@workfort/sharkfin-client';
import { attachmentKind } from '../lib/attachments';
import { getEntityBridge } from '../lib/entities';
import {
  answerFromAction,
  canAnswerQuestion,
  decisionMediaIds,
  optionMediaId,
  otherLabel,
  safeActionUrl,
  takesNote,
  type AnswerInput,
} from '../lib/question';
import { MAX_NOTE_BYTES, NOTE_ROWS, clearNote, loadNote, noteLimit, saveNote } from '../lib/question-note';
import { guardTaps } from '../lib/tap-guard';
import { domEvent, voidEvents } from '../lib/void-events';
import { QuestionImage, QuestionVideo, createQuestionGallery } from './attachments';
import { DecisionIcon, isDecisionIcon } from './decision-icon';
import { MarkdownContent } from './markdown-content';
import { UNDO_MS, type QuestionCardProps } from './question-card';

const NOTE_MISSING = 'Say what should change';
const NOTE_HINT = 'Write a note, if you want';

const STEP_STATE: Record<PromptStep['state'], string> = { done: 'Done', current: 'Current', upcoming: 'Upcoming' };

/** The steps in a row. `void-stepper` numbers its steps and splits labels at commas, so this draws its own. */
function Steps(props: { steps: PromptStep[] }) {
  return (
    <ol class="sf-decision__steps" aria-label="Progress">
      <For each={props.steps}>
        {(step) => (
          <li class="sf-decision__step" data-state={step.state} aria-current={step.state === 'current' ? 'step' : undefined}>
            <span class="sf-decision__dot" aria-hidden="true">
              <Show when={step.state === 'done'}>
                <svg viewBox="0 0 12 12" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round">
                  <polyline points="2.5,6.25 5,8.75 9.5,3.5" />
                </svg>
              </Show>
            </span>
            <span class="sf-decision__step-label">{step.label}</span>
            <span class="sf-visually-hidden">{STEP_STATE[step.state]}</span>
          </li>
        )}
      </For>
    </ol>
  );
}

export function DecisionCard(props: QuestionCardProps) {
  let root!: HTMLDivElement;
  let noteField: HTMLElement | undefined;
  const [sending, setSending] = createSignal(false);
  const [error, setError] = createSignal('');
  const [noteError, setNoteError] = createSignal('');
  const [live, setLive] = createSignal('');
  const [expanded, setExpanded] = createSignal(false);
  // A conflict's winning answer, until the push or history brings it.
  const [won, setWon] = createSignal<PromptResponse | null>(null);
  const [waiting, setWaiting] = createSignal<AnswerInput | null>(null);
  const [note, setNote] = createSignal(loadNote(props.messageId));
  const [other, setOther] = createSignal('');
  const [picks, setPicks] = createSignal<ReadonlySet<string>>(new Set<string>());

  const response = () => props.responses?.[0] ?? won() ?? null;
  const multi = () => props.prompt.mode === 'multi';
  const decides = () => props.messageId != null && Boolean(props.onAnswer) && canAnswerQuestion(props.prompt, props.currentUsername, props.currentUserType);
  const open = () => !response() && decides();
  const busy = () => sending() || waiting() !== null;
  const hasNote = () => props.prompt.options.some(takesNote);
  const limit = createMemo(() => noteLimit(note()));
  const nameOf = (username: string) => props.displayNameOf?.(username) || username;
  const steps = () => (response()?.outcome?.steps?.length ? response()!.outcome!.steps! : (props.prompt.steps ?? []));
  const link = createMemo(() => safeActionUrl(props.prompt.header?.actionUrl));
  const showOriginal = () => !response() || expanded();

  // Options that need a note stand first and have a plain border. The one that doesn't is the way forward: green.
  const ordered = createMemo(() => [...props.prompt.options.filter((o) => o.requiresNote), ...props.prompt.options.filter((o) => !o.requiresNote)]);
  const isPrimary = (o: PromptOption) => !o.requiresNote && props.prompt.options.length > 1 && props.prompt.options.filter((x) => !x.requiresNote).length === 1;

  const mediaIds = createMemo(() => decisionMediaIds(props.prompt, props.attachments), { equals: (a, b) => a.join() === b.join() });
  const gallery = createQuestionGallery(mediaIds, props.refreshLink, () => root.querySelector('dialog[open]') ?? root);
  function Media(p: { id: string }) {
    const attachment = (): Attachment | undefined => props.attachments?.find((a) => a.id === p.id);
    const caption = () => props.prompt.options.find((o) => optionMediaId(o) === p.id)?.label;
    return (
      <Show when={attachment()}>
        {(a) => (
          <Show
            when={attachmentKind(a()) === 'image'}
            fallback={<QuestionVideo attachment={a()} group={props.group} gallery={gallery} refreshLink={props.refreshLink} sender={props.sender} caption={caption()} />}
          >
            <QuestionImage attachment={a()} group={props.group} gallery={gallery} refreshLink={props.refreshLink} sender={props.sender} caption={caption()} />
          </Show>
        )}
      </Show>
    );
  }

  function changeNote(text: string): void {
    setNote(text);
    setNoteError('');
    saveNote(props.messageId, text);
  }
  const noteText = () => noteField?.querySelector('textarea')?.value ?? note();

  // Not reactive: a second press before the next flush must be refused too.
  let held: { answer: AnswerInput; timer: ReturnType<typeof setTimeout>; from: HTMLElement | null } | undefined;
  let answering = false;
  const focused = () => (root.getRootNode() as Document | ShadowRoot).activeElement as HTMLElement | null;

  /** What was pressed, with the note, or undefined when something is missing (and said so). */
  function prepare(action: string, context: Record<string, unknown>): AnswerInput | undefined {
    const req = answerFromAction(props.prompt, action, context);
    if ('error' in req) {
      setError(req.error);
      return undefined;
    }
    setError('');
    if (!req.choices?.length) return req;
    const chosen = props.prompt.options.filter((o) => req.choices!.includes(o.id!));
    const text = noteText().trim();
    const refuse = (why: string) => {
      setNoteError(why);
      noteField?.querySelector('textarea')?.focus();
      return undefined;
    };
    if (!text && chosen.some((o) => o.requiresNote)) return refuse(NOTE_MISSING);
    if (text && noteLimit(text).over) return refuse(`The note is ${-noteLimit(text).left} bytes over the ${MAX_NOTE_BYTES} byte limit. Shorten it to send; the text is kept.`);
    return text && chosen.some(takesNote) ? { ...req, note: text } : req;
  }

  const labels = (a: AnswerInput) => [...(a.choices ?? []).map((id) => props.prompt.options.find((o) => o.id === id)?.label ?? id), ...(a.otherText ? [a.otherText] : [])].join(', ');

  /** An option was pressed: held with Undo, as on every question, and sent when the time is up. */
  function choose(id: string): void {
    if (held || answering || !open()) return;
    const answer = prepare('choose', { choice: id });
    if (!answer) return;
    const timer = setTimeout(() => {
      // Still mounted but no longer shown: as if the reader had left.
      if (root.checkVisibility?.() === false) release();
      else sendNow();
    }, UNDO_MS);
    held = { answer, timer, from: focused()?.closest<HTMLElement>('void-button') ?? null };
    setWaiting(answer);
    setLive(`Answering: ${labels(answer)}. Undo within ${UNDO_MS / 1000} seconds.`);
  }
  function release(said = ''): typeof held {
    const was = held;
    if (!was) return undefined;
    clearTimeout(was.timer);
    held = undefined;
    setWaiting(null);
    setLive(said);
    return was;
  }
  /** Before a focused button goes, so that focus stays on the card. */
  function keepFocus(): void {
    if (!focused()?.closest('[data-decision-controls]') || !root.contains(focused())) return;
    root.tabIndex = -1;
    root.addEventListener('blur', () => root.removeAttribute('tabindex'), { once: true });
    root.focus({ preventScroll: true });
  }
  function sendNow(): void {
    const was = release();
    if (was) void send(was.answer);
  }
  function undo(): void {
    keepFocus();
    const was = release('Answer undone. Nothing was sent.');
    requestAnimationFrame(() => {
      if (!held && was?.from?.isConnected) was.from.focus({ preventScroll: true });
    });
  }
  async function send(answer: AnswerInput): Promise<void> {
    if (answering || held || !open() || props.messageId == null || !props.onAnswer) return;
    answering = true;
    keepFocus();
    setSending(true);
    setError('');
    try {
      const res = await props.onAnswer(props.messageId, answer);
      if (res?.response) setWon(res.response);
      if (res?.conflict) setError(res.response?.withdrawn ? 'This question was withdrawn, so your answer was not sent.' : 'Someone else answered first.');
      else if (res?.response) {
        setLive('Your answer was sent.');
        clearNote(props.messageId);
        setNote('');
      }
    } catch (err) {
      const why = err instanceof Error ? err.message : String(err ?? '');
      setError(why ? `Couldn't send your answer: ${why}` : "Couldn't send your answer.");
    } finally {
      answering = false;
      setSending(false);
    }
  }
  const sendPicked = (action: string, context: Record<string, unknown>) => {
    if (held || answering || !open()) return;
    const answer = prepare(action, context);
    if (answer) void send(answer);
  };

  createEffect(
    () => waiting(),
    (w) => {
      if (!w) return;
      const button = root.querySelector<HTMLElement & { updateComplete?: Promise<unknown> }>('[data-undo]');
      void Promise.resolve(button?.updateComplete).then(() => {
        if (held) button?.focus({ preventScroll: true });
      });
    },
  );
  // Answered elsewhere, or no longer this person's to answer: what was held is dropped.
  createEffect(
    () => open(),
    (is) => {
      if (is || !held) return;
      keepFocus();
      release('Your answer was not sent.');
    },
  );
  // Answered by this person in another tab: the note is no longer wanted.
  createEffect(
    () => response(),
    (r) => {
      if (!r || r.withdrawn || !props.currentUsername || r.responder !== props.currentUsername) return;
      clearNote(props.messageId);
      setNote('');
    },
  );
  onSettled(() => {
    const stopGuard = guardTaps(root, 'void-button:not([data-undo]), void-checkbox');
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

  /** The second click of a double click can land here once the buttons have changed. */
  const once = (fn: () => void) => (e: MouseEvent) => {
    if (e.detail <= 1) fn();
  };
  const unsent = () => (response() && note().trim() !== '' ? note() : '');
  const sentBack = () => Boolean(response()?.choices.some((c) => props.prompt.options.find((o) => o.id === c)?.requiresNote));
  /** "You approved this. The work moved to Build."; before anyone said what it led to, who chose what. */
  const outcome = () => {
    const r = response()!;
    const who = r.responder === props.currentUsername ? 'You' : nameOf(r.responder);
    if (r.withdrawn) return `Withdrawn by ${nameOf(r.responder)}${r.reason ? `: ${r.reason}` : ''}`;
    const first = r.outcome?.verb ? `${who} ${r.outcome.verb} this.` : `Answered by ${nameOf(r.responder)}: ${labels({ choices: r.choices, otherText: r.otherText })}`;
    return r.outcome?.detail ? `${first}${r.outcome.verb ? '' : '.'} ${r.outcome.detail}` : first;
  };

  const Title = () => (
    <>
      <Show when={isDecisionIcon(props.prompt.header!.icon)}>
        <DecisionIcon name={props.prompt.header!.icon!} />
      </Show>
      <span class="sf-decision__heading">
        <span class="sf-decision__title">{props.prompt.header!.title}</span>
        <Show when={props.prompt.header!.subtitle}>
          <span class="sf-decision__subtitle">
            <span class="sf-decision__parts">
              <For each={props.prompt.header!.subtitle!.split(' · ')}>
                {(part, i) => (
                  <span class="sf-decision__part">
                    <Show when={i() > 0}>
                      <span class="sf-decision__part-dot"> · </span>
                    </Show>
                    {part}
                  </span>
                )}
              </For>
            </span>
          </span>
        </Show>
      </span>
    </>
  );

  return (
    <div
      ref={root}
      class="sf-question sf-decision"
      role="group"
      aria-label={`Question: ${props.prompt.question}`}
      aria-busy={sending() ? 'true' : undefined}
      data-question-state={response() ? (response()!.withdrawn ? 'withdrawn' : 'answered') : !decides() ? 'readonly' : sending() ? 'sending' : waiting() ? 'waiting' : 'open'}
    >
      <Show
        when={props.prompt.header}
        fallback={
          // Without a header an answered card still opens its question again.
          <Show when={response()}>
            <button type="button" class="sf-decision__toggle" aria-expanded={expanded() ? 'true' : 'false'} onClick={() => setExpanded((v) => !v)}>
              <span class="sf-decision__title">{props.prompt.question}</span>
            </button>
          </Show>
        }
      >
        <div class="sf-decision__header">
          <Show when={response()} fallback={<div class="sf-decision__toggle"><Title /></div>}>
            <button type="button" class="sf-decision__toggle" aria-expanded={expanded() ? 'true' : 'false'} onClick={() => setExpanded((v) => !v)}>
              <Title />
            </button>
          </Show>
          <Show when={link()}>
            {(url) => (
              <void-button class="sf-decision__open" size="sm" variant="outline">
                <a
                  href={url()}
                  target={url().startsWith('/') ? undefined : '_blank'}
                  rel={url().startsWith('/') ? undefined : 'noopener noreferrer'}
                  ref={domEvent('click', (e) => {
                    const bridge = getEntityBridge();
                    if (!bridge || !url().startsWith('/') || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
                    e.preventDefault();
                    bridge.navigate(url());
                  })}
                >
                  {props.prompt.header!.actionLabel || 'Open'}
                </a>
              </void-button>
            )}
          </Show>
        </div>
      </Show>
      <Show when={showOriginal()}>
        <Show when={mediaIds().length > 0}>
          <div class="sf-decision__gallery">
            <div class="sf-decision__large">
              <Show when={mediaIds()[0]} keyed>
                {(id) => <Media id={id} />}
              </Show>
            </div>
            <Show when={mediaIds().length > 1}>
              <div class="sf-decision__thumbs">
                <For each={mediaIds().slice(1)}>{(id) => <Media id={id} />}</For>
              </div>
            </Show>
          </div>
        </Show>
        <div class="sf-decision__question sf-question__md">
          <MarkdownContent content={props.prompt.question} renderText={props.renderText} renderCode={props.renderCode} onNavigateDeepLink={props.onNavigateDeepLink} />
        </div>
      </Show>
      <Show when={steps().length > 0}>
        <Steps steps={steps()} />
      </Show>
      <Show when={open()}>
        <div class="sf-decision__controls" data-decision-controls>
          <Show when={multi()}>
            <div class="sf-decision__picks">
              <For each={props.prompt.options}>
                {(o) => (
                  <void-checkbox
                    checked={picks().has(o.id!)}
                    disabled={busy()}
                    ref={voidEvents('void-checkbox', {
                      'void-change': (e) => {
                        const next = new Set(picks());
                        if (e.detail.checked) next.add(o.id!);
                        else next.delete(o.id!);
                        setPicks(next);
                      },
                    })}
                  >
                    {o.label}
                  </void-checkbox>
                )}
              </For>
            </div>
          </Show>
          <Show when={hasNote()}>
            <void-textarea
              class="sf-decision__note"
              autosize
              rows={1}
              max-rows={NOTE_ROWS.max}
              aria-label={NOTE_HINT}
              placeholder={NOTE_HINT}
              value={note()}
              error={noteError()}
              disabled={busy()}
              ref={(el) => {
                noteField = el;
                el.addEventListener('void-input', (e) => changeNote((e as CustomEvent<{ value: string }>).detail.value));
              }}
            />
            <Show when={limit().show && !noteError()}>
              <p class="sf-question__note" role="status" data-note-counter data-over={limit().over ? 'true' : undefined}>
                {limit().over
                  ? `The note is ${-limit().left} bytes over the ${MAX_NOTE_BYTES} byte limit. Shorten it to send; the text is kept.`
                  : `${limit().left} bytes left in the note.`}
              </p>
            </Show>
          </Show>
          <Show
            when={waiting()}
            fallback={
              <Show
                when={multi()}
                fallback={
                  <div class="sf-decision__buttons">
                    <For each={ordered()}>
                      {(o) => (
                        <void-button
                          variant={isPrimary(o) ? 'filled' : 'outline'}
                          data-option={o.id}
                          disabled={sending()}
                          onClick={() => choose(o.id!)}
                        >
                          {o.label}
                        </void-button>
                      )}
                    </For>
                  </div>
                }
              >
                <div class="sf-decision__buttons">
                  <void-button
                    variant="filled"
                    disabled={sending() || picks().size === 0}
                    onClick={() => sendPicked('submit', { choices: Object.fromEntries([...picks()].map((id) => [id, true])) })}
                  >
                    Submit
                  </void-button>
                </div>
              </Show>
            }
          >
            {(w) => (
              <div
                class="sf-question__waiting"
                data-question-waiting
                // A key still held down from choosing must not press the button focus has moved to.
                onKeyDown={(e) => {
                  if (e.repeat && (e.key === 'Enter' || e.key === ' ')) e.preventDefault();
                }}
              >
                <span class="sf-question__note">Answering: {labels(w())}</span>
                <void-button data-undo variant="outline" onClick={once(undo)}>
                  Undo
                </void-button>
                <void-button variant="outline" onClick={once(sendNow)}>
                  Send now
                </void-button>
              </div>
            )}
          </Show>
          <Show when={props.prompt.other}>
            <div class="sf-decision__other">
              <void-textarea
                autosize
                rows={1}
                max-rows={NOTE_ROWS.max}
                aria-label={otherLabel(props.prompt)}
                placeholder={otherLabel(props.prompt)}
                value={other()}
                disabled={busy()}
                ref={(el) => el.addEventListener('void-input', (e) => setOther((e as CustomEvent<{ value: string }>).detail.value))}
              />
              <void-button variant="outline" disabled={busy() || noteLimit(other()).over} onClick={() => sendPicked('other', { other_text: other() })}>
                Send
              </void-button>
            </div>
          </Show>
        </div>
      </Show>
      <Show when={!response() && !decides()}>
        <p class="sf-decision__waiting-for">{props.prompt.for?.length ? `Waiting for ${props.prompt.for.map(nameOf).join(', ')}` : 'For any person to answer.'}</p>
      </Show>
      <Show when={response()}>
        <p class="sf-decision__outcome" role="status" data-tone={response()!.withdrawn || sentBack() ? 'neutral' : 'success'}>
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            <path d={response()!.withdrawn || sentBack() ? 'M9 14l-4 -4l4 -4M5 10h11a4 4 0 1 1 0 8h-1' : 'M3 12a9 9 0 1 0 18 0a9 9 0 0 0 -18 0M9 12l2 2l4 -4'} />
          </svg>
          <span>{outcome()}</span>
        </p>
        <Show when={response()!.note}>
          <p class="sf-decision__given" data-clamped={expanded() ? undefined : 'true'}>{response()!.note}</p>
        </Show>
      </Show>
      <Show when={unsent()}>
        <div class="sf-question__unsent" data-unsent-note>
          <span class="sf-question__note">Your note was not sent:</span>
          <textarea class="sf-question__unsent-text" readonly rows={3} aria-label="Your note was not sent" value={unsent()} />
        </div>
      </Show>
      <Show when={error()}>
        <p class="sf-question__error" role="alert">
          {error()}
        </p>
      </Show>
      <span class="sf-visually-hidden" aria-live="polite">
        {live()}
      </span>
    </div>
  );
}
