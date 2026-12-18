// SPDX-License-Identifier: Apache-2.0
// A question in chat: an A2UI card (the strict Voidable A2UI surface) built from the message's `a2ui_prompt`.
import { Show, createEffect, createMemo, createSignal, onCleanup, onSettled } from 'solid-js';
import { render, type JSX } from '@solidjs/web';
import { html } from 'lit';
import { keyed } from 'lit/directives/keyed.js';
import type { Attachment, Prompt, PromptResponse } from '@workfort/sharkfin-client';
import { formatFullTimestamp, formatTime } from '../lib/date';
import {
  ATTACHMENT_SCHEME,
  QUESTION_OPTIONS_ID,
  QUESTION_SURFACE_ID,
  answerFromAction,
  buildQuestionSurface,
  canAnswerQuestion,
  describeAnswer,
  type AnswerOutcome,
} from '../lib/question';
import { QuestionImage, createQuestionGallery, type RefreshLink, type ViewerSender } from './attachments';

type SurfaceModule = typeof import('@voidable/a2ui');
type SurfaceElement = HTMLElement & {
  payload: unknown;
  strict: boolean;
  allowPasswordFields: boolean;
  renderers?: Record<string, unknown>;
  updateComplete?: Promise<unknown>;
};

/** A resolved A2UI component node, as the surface hands it to a renderer. */
type ChildNode = { id: unknown; componentId: string; type: string };
const isChildNode = (v: unknown): v is ChildNode =>
  typeof v === 'object' && v !== null && typeof (v as ChildNode).componentId === 'string' && typeof (v as ChildNode).type === 'string';

let loading: Promise<SurfaceModule> | null = null;
/** Loads the A2UI surface the first time a question is on screen, so Chat doesn't open more slowly. */
export function loadQuestionSurface(): Promise<SurfaceModule> {
  loading ??= Promise.all([import('@voidable/a2ui'), import('@voidable/a2ui/styles.css')]).then(([m]) => m);
  loading.catch(() => {
    loading = null;
  });
  return loading;
}

export interface QuestionCardProps {
  messageId?: number;
  prompt: Prompt;
  responses?: PromptResponse[];
  currentUsername?: string;
  currentUserType?: string;
  attachments?: Attachment[];
  refreshLink?: RefreshLink;
  /** Lightbox group: the message's, so option pictures open with its other images. */
  group: string;
  sender?: ViewerSender;
  onAnswer?: (messageId: number, answer: { choices?: string[]; otherText?: string }) => Promise<AnswerOutcome>;
  /** The plain text, shown until the card has loaded, or if it can't be shown. */
  fallback: JSX.Element;
}

function errorText(err: unknown): string {
  const msg = err instanceof Error ? err.message : String(err ?? '');
  if (/already answered/i.test(msg)) return 'Someone else answered first.';
  return msg ? `Couldn't send your answer: ${msg}` : "Couldn't send your answer.";
}

export function QuestionCard(props: QuestionCardProps) {
  let host!: HTMLDivElement;
  const [ready, setReady] = createSignal(false);
  const [failed, setFailed] = createSignal(false);
  const [sending, setSending] = createSignal(false);
  const [error, setError] = createSignal('');
  // A conflict's winning answer, until the push or history brings it.
  const [won, setWon] = createSignal<PromptResponse | null>(null);

  const response = () => props.responses?.[0] ?? won() ?? null;
  const allowed = () =>
    props.messageId != null && Boolean(props.onAnswer) &&
    canAnswerQuestion(props.prompt, props.currentUsername, props.currentUserType);
  const interactive = () => allowed() && !response() && !sending();
  // Value equality: a live event that replaces the message row, the users map or the prompt object with
  // equal data (presence, a reaction, a history merge) must not rebuild the surface, which moves the
  // option pictures and replays an open viewer's fade-in.
  const chosen = createMemo(() => new Set(response()?.choices ?? []), {
    equals: (a, b) => a.size === b.size && [...a].every((id) => b.has(id)),
  });
  const payload = createMemo(() => buildQuestionSurface(props.prompt, { interactive: interactive(), chosen: chosen() }), {
    equals: (a, b) => JSON.stringify(a) === JSON.stringify(b),
  });

  // Option pictures: Solid image components in hosts the surface's Image renderer hands back, kept per attachment.
  const pictures = new Map<string, { node: HTMLElement; dispose: () => void }>();
  // One viewer for all of them: Next from the first picture shows the second in the first one's dialog.
  const pictureIds = createMemo(() =>
    props.prompt.options.map((o) => o.image).filter((id): id is string => Boolean(id && props.attachments?.some((a) => a.id === id))),
  );
  const gallery = createQuestionGallery(pictureIds, props.refreshLink, () => {
    for (const p of pictures.values()) {
      const open = p.node.querySelector('dialog[open]');
      if (open) return open;
    }
    return host;
  });
  onCleanup(() => {
    for (const p of pictures.values()) p.dispose();
    pictures.clear();
  });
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
        />
      ),
      node,
    );
    pictures.set(id, { node, dispose });
    return node;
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
        el.renderers = {
          Image: (node: { componentId: string; properties?: Record<string, unknown> }, ctx: unknown, depth: number) => {
            const props = mod.readProps(node as never) as Record<string, unknown>;
            const url = mod.unwrapString(props.url);
            if (url.startsWith(ATTACHMENT_SCHEME)) {
              return picture(url.slice(ATTACHMENT_SCHEME.length), mod.unwrapString(props.description)) ?? '';
            }
            return mod.defaultRenderers.Image(node as never, ctx as never, depth);
          },
          // Picture options in shared grid tracks, so their columns line up across rows (#voidable#506);
          // every other row (Other and its Send button) as the surface draws it.
          Row: (node: { componentId: string }, ctx: { renderNode: (n: unknown, depth?: number) => unknown }, depth: number) => {
            if (node.componentId !== QUESTION_OPTIONS_ID) return mod.defaultRenderers.Row(node as never, ctx as never, depth);
            const children = mod.unwrapValue<unknown[]>(mod.readProps(node as never).children);
            const nodes = Array.isArray(children) ? children.filter(isChildNode) : [];
            return html`<void-card-grid class="sf-question__options">
              ${nodes.map((child) => keyed(child.id, ctx.renderNode(child, depth + 1)))}
            </void-card-grid>`;
          },
        };
        el.addEventListener('void-a2ui-error', () => setFailed(true));
        el.addEventListener('void-a2ui-action', (e) => {
          const detail = (e as CustomEvent<{ name: string; context?: Record<string, unknown> }>).detail;
          void answer(detail.name, detail.context ?? {});
        });
        surface = el;
        applied = payload();
        el.payload = applied;
        host.appendChild(el);
        void Promise.resolve(el.updateComplete).then(() => setReady(true));
      },
      () => setFailed(true),
    );
  });
  createEffect(
    () => ({ p: payload(), open: gallery.open() }),
    ({ p, open }) => {
      // Not while a picture's viewer is open: the rebuild would move its dialog and replay its fade-in.
      // A change that came meanwhile is applied when the viewer closes.
      if (!surface || open || p === applied) return;
      applied = p;
      // Rebuild the surface: strict mode refuses components a state change leaves unreachable.
      surface.payload = [{ version: 'v0.9', deleteSurface: { surfaceId: QUESTION_SURFACE_ID } }, ...p];
    },
  );

  // Not reactive state: setSending(true) is only seen after the next flush, and a second
  // action dispatched before then (a double click) must still be refused.
  let answering = false;

  async function answer(name: string, context: Record<string, unknown>): Promise<void> {
    // Checked and set before anything waits: a double click sends once.
    if (answering || !interactive() || props.messageId == null || !props.onAnswer) return;
    const req = answerFromAction(props.prompt, name, context);
    if ('error' in req) {
      setError(req.error);
      return;
    }
    answering = true;
    setSending(true);
    setError('');
    try {
      const res = await props.onAnswer(props.messageId, req);
      if (res?.response) setWon(res.response);
      if (res?.conflict) setError('Someone else answered first.');
    } catch (err) {
      setError(errorText(err));
    } finally {
      answering = false;
      setSending(false);
    }
  }

  const forText = () => (props.prompt.for?.length ? props.prompt.for.map((u) => `@${u}`).join(', ') : 'any person');

  return (
    <div
      class={[
        'sf-question',
        {
          'sf-question--locked': Boolean(response()),
          'sf-question--readonly': !allowed(),
          'sf-question--pictures': props.prompt.options.some((o) => o.image),
        },
      ]}
      data-question-state={response() ? 'answered' : allowed() ? (sending() ? 'sending' : 'open') : 'readonly'}
      aria-busy={sending() ? 'true' : undefined}
    >
      <Show when={!ready() || failed()}>{props.fallback}</Show>
      <div ref={host} class="sf-question__surface" hidden={!ready() || failed()} role="group" aria-label={`Question: ${props.prompt.question}`} />
      <Show when={ready() && !failed()}>
        <Show
          when={response()}
          fallback={
            <Show when={!allowed()}>
              <p class="sf-question__note">For {forText()} to answer.</p>
            </Show>
          }
        >
          {(r) => (
            <p class="sf-question__note" role="status">
              Answered by <strong>@{r().responder}</strong>
              <Show when={r().respondedAt}>
                {' '}
                <time datetime={r().respondedAt} title={formatFullTimestamp(r().respondedAt)}>
                  at {formatTime(r().respondedAt)}
                </time>
              </Show>
              : {describeAnswer(props.prompt, r())}
            </p>
          )}
        </Show>
        <Show when={error()}>
          <p class="sf-question__error" role="alert">
            {error()}
          </p>
        </Show>
      </Show>
    </div>
  );
}
