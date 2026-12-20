// SPDX-License-Identifier: Apache-2.0
// A card an agent sent: the strict Voidable A2UI surface of the message's `a2ui_card`, or its plain text if it can't
// be shown. A button that sends an event goes back to the agent as a reply under the person's name; what they typed
// (the data model) goes only to the agent and to whoever gets its replies, never into the channel.
import { Show, createEffect, createMemo, createSignal, onCleanup, onSettled } from 'solid-js';
import { render, type JSX } from '@solidjs/web';
import type { Attachment } from '@workfort/sharkfin-client';
import { attachmentKind } from '../lib/attachments';
import type { DeepLinkTarget } from '../lib/deeplink';
import { parseMarkdown } from '../lib/markdown';
import { AGENT_CARD_ATTACHMENT_SCHEME, agentCardMediaIds, type AgentCard } from '../lib/agent-card';
import { PlayerAttachment, QuestionImage, QuestionVideo, createQuestionGallery, type RefreshLink, type ViewerSender } from './attachments';
import { InlineNodes, MarkdownContent, type RenderCode, type RenderText } from './markdown-content';
import { loadQuestionSurface } from './question-card';
import { voidEvents } from '../lib/void-events';
import { safeLinkUrl } from '../lib/agent-card';
import { getClient } from '../client';
import { SharkfinError } from '@workfort/sharkfin-client';
import { actionText, cardHasEvents, cleanText, newClickId, readersNotice } from '../lib/card-action';
import { cardDataModel, fieldOrder, formatUpdatedAt, keepTypedText } from '../lib/card-update';
import { ErrorGate, INPUT_EVENTS, reportFromDetail, reportFromMessage, reportKey, type ErrorReport } from '../lib/card-errors';
import { formatFullTimestamp } from '../lib/date';

type SurfaceElement = HTMLElement & {
  payload: unknown;
  strict: boolean;
  allowPasswordFields: boolean;
  renderers?: Record<string, unknown>;
  markdownRenderer?: (text: string, node: { componentId: string }) => Node;
  updateComplete?: Promise<unknown>;
};
type Node1 = { componentId: string; properties?: Record<string, unknown> };

export interface AgentCardProps {
  card: AgentCard;
  attachments?: Attachment[];
  refreshLink?: RefreshLink;
  group: string;
  sender?: ViewerSender;
  /** The plain text, shown until the card has loaded or if it can't be shown. */
  fallback: JSX.Element;
  renderText?: RenderText;
  renderCode?: RenderCode;
  onNavigateDeepLink?: (target: DeepLinkTarget) => void;
  /** The channel and per-channel number of the message, which actions are sent to. */
  channel?: string;
  seq?: number;
  /** Who sent the card, who gets the replies to it (`reply_to`) and who may act on it (`for`; empty: anyone). */
  senderName?: string;
  /** The reply handles saved with the card as readers of its input; null for a card sent before they were saved. */
  readers?: string[] | null;
  forUsers?: string[];
  currentUsername?: string;
  /** When the latest revision was stored (a card never updated has none); shown as "Updated <time>". */
  updatedAt?: string | null;
  /** The agent closed the card: it shows its plain text and refuses actions. */
  closed?: boolean;
  /** An old revision opened from a reply: shown as it was, nothing on it can be pressed. */
  readOnly?: boolean;
  /** Told when the card can't be shown, so its files can be listed as ordinary attachments. */
  onFailedChange?: (failed: boolean) => void;
}

export function AgentCard(props: AgentCardProps) {
  let host!: HTMLDivElement;
  const [ready, setReady] = createSignal(false);
  const [failed, setFailedState] = createSignal(false);
  /** An address a button of the card wants to open, shown in full until the person agrees or cancels. */
  const [pendingUrl, setPendingUrl] = createSignal<string | null>(null);
  let prompt: HTMLDivElement | undefined;
  /** What a click wants to post under the person's name, shown in full until they agree or cancel. */
  /** `revision` is the one the person saw when they pressed: it is what is sent, also on a retry or after an update. */
  type PendingAction = { clickId: string; revision: number; message: unknown; dataModel: unknown; text: string; bound: boolean };
  const [pendingAction, setPendingAction] = createSignal<PendingAction | null>(null);
  /** The result of the last click, shown below the card. */
  const [notice, setNotice] = createSignal<{ kind: 'error' | 'ok'; text: string } | null>(null);
  /** A click whose answer is missing (timeout, connection lost): "Try again" sends the same click ID, so it counts once. */
  const [retry, setRetry] = createSignal<{ a: PendingAction; confirmed?: string } | null>(null);
  const [sending, setSending] = createSignal(false);
  /** Fields where the agent's update replaced what the person had typed. */
  const [replaced, setReplaced] = createSignal<string[]>([]);
  /** The card as drawn (an update may bring typed text back into it), the surface drawing it, and its module. */
  let shownCard: AgentCard = props.card;
  /** The agent's own card of the revision on screen (never the one with typed text put back in), to tell what was typed. */
  let agentCard: AgentCard = props.card;
  let shownClosed = !!props.closed;
  /**
   * Errors of the card as the agent sent it are told to the server (so the agent can repair it), but never after
   * this person entered or changed anything: a component can fail for one typed value only, and its ID would tell.
   */
  const gate = new ErrorGate();
  /** The revision on screen carries typed text over from the one before. */
  let carriedText = false;
  const reported = new Set<string>();
  function reportError(r: ErrorReport | null): void {
    if (!r || props.readOnly || props.closed || props.channel === undefined || props.seq === undefined) return;
    if (!gate.allow(agentCard, surface ? liveModel() : undefined, carriedText)) return;
    const revision = shownCard.revision;
    const key = reportKey(revision, r);
    if (reported.has(key)) return;
    reported.add(key);
    void getClient()
      .cardError({ channel: props.channel, seq: props.seq }, { revision, code: r.code, componentId: r.componentId, path: r.path })
      .catch(() => {}); // a report is a courtesy to the agent: it is never shown or retried
  }
  let surface: SurfaceElement | undefined;
  let surfaceMod: Awaited<ReturnType<typeof loadQuestionSurface>> | undefined;
  /** A button can change just as someone presses it: a click this soon after a live update is ignored. */
  let ignoreUntil = 0;
  const mayAct = () => !props.forUsers?.length || (!!props.currentUsername && props.forUsers.includes(props.currentUsername));
  const hasEvents = createMemo(() => cardHasEvents(props.card));
  /** What had the focus when the prompt opened (the button), so closing it puts the focus back there. */
  let opener: HTMLElement | null = null;
  const deepActive = (): HTMLElement | null => {
    let a: Element | null = document.activeElement;
    while (a?.shadowRoot?.activeElement) a = a.shadowRoot.activeElement;
    return a instanceof HTMLElement ? a : null;
  };
  const closePrompt = () => {
    setPendingUrl(null);
    const back = opener;
    opener = null;
    if (back?.isConnected) back.focus();
  };
  // Opening the prompt moves the focus to it, on Cancel (the safe choice).
  createEffect(pendingUrl, (url) => {
    if (!url) return;
    queueMicrotask(() => {
      const cancel = prompt?.querySelector<HTMLElement>('[data-action="cancel-open"]');
      cancel?.focus();
    });
  });
  const setFailed = (v: boolean) => {
    setFailedState(v);
    props.onFailedChange?.(v);
  };

  /** Sends the action and tells the person how it went. One click counts once: a retry sends the same click ID. */
  async function sendAction(a: PendingAction, confirmedText?: string): Promise<void> {
    if (sending() || props.channel === undefined || props.seq === undefined) return;
    setSending(true);
    setNotice(null);
    setRetry(null);
    try {
      const res = await getClient().cardAction(
        { channel: props.channel, seq: props.seq },
        { revision: a.revision, clickId: a.clickId, action: a.message, dataModel: a.dataModel, confirmedText },
      );
      setNotice({ kind: 'ok', text: res.repeat ? 'Already sent.' : 'Sent to the agent.' });
    } catch (e) {
      const err = e as SharkfinError;
      if (err.status === undefined && err.body?.error === 'confirmation_required') {
        // The server wants the person to see the text first (a text the card fixed, which the app had not worked out).
        if (a.revision !== props.card.revision) {
          // The card was updated since the press: what the person pressed on is gone, so nothing is shown to agree to.
          setNotice({ kind: 'error', text: 'The card was updated: look at it again before you act.' });
        } else {
          const text = typeof err.body.text === 'string' ? err.body.text : a.text;
          setPendingAction({ ...a, text });
        }
      } else if (err.body && err.body.latest_revision !== undefined) {
        setNotice({ kind: 'error', text: err.body.closed ? 'This card is closed.' : 'The card was updated: look at it again before you act.' });
      } else if (err instanceof SharkfinError) {
        setNotice({ kind: 'error', text: err.serverMessage });
      } else {
        // No answer: the server may have counted the click. The same click ID can be sent again.
        setRetry({ a, confirmed: confirmedText });
        setNotice({ kind: 'error', text: 'No answer from the server. It may have been sent: "Try again" counts the click once.' });
      }
    } finally {
      setSending(false);
    }
  }

  /** A click on a button: post at once when the text is the button's own label, else show the text first. */
  function onMessage(detail: { message?: Record<string, unknown>; dataModel?: unknown }): boolean {
    const act = detail.message?.action as Record<string, unknown> | undefined;
    if (!act) return false;
    if (props.readOnly) return true;
    if (props.closed) {
      setNotice({ kind: 'error', text: 'This card is closed.' });
      return true;
    }
    if (Date.now() < ignoreUntil) {
      setNotice({ kind: 'error', text: 'The card just changed: look at it and press again.' });
      return true;
    }
    if (!mayAct()) {
      setNotice({ kind: 'error', text: `This card is for ${props.forUsers!.map((u) => '@' + u).join(', ')}: you can't act on it.` });
      return true;
    }
    if (sending() || pendingAction()) return true; // a double click sends once
    setRetry(null);
    const decided = actionText(props.card, act);
    if (!decided) {
      setNotice({ kind: 'error', text: 'This button does nothing.' });
      return true;
    }
    const a: PendingAction = { clickId: newClickId(), revision: props.card.revision, message: detail.message, dataModel: detail.dataModel, text: decided.text, bound: decided.bound };
    if (decided.needsConfirm) {
      opener = deepActive();
      setPendingAction(a);
    } else void sendAction(a);
    return true;
  }
  createEffect(pendingAction, (a) => {
    if (!a) return;
    queueMicrotask(() => prompt?.querySelector<HTMLElement>('[data-action="cancel-post"]')?.focus());
  });
  const closeAction = () => {
    setPendingAction(null);
    const back = opener;
    opener = null;
    if (back?.isConnected) back.focus();
  };

  const mediaIds = createMemo(() =>
    [...agentCardMediaIds(props.card)].filter((id) => props.attachments?.some((a) => a.id === id)),
  );
  const gallery = createQuestionGallery(mediaIds, props.refreshLink, () => host);
  const media = new Map<string, { node: HTMLElement; dispose: () => void }>();
  const texts = new Set<() => void>();
  onCleanup(() => {
    for (const m of media.values()) m.dispose();
    for (const d of texts) d();
    media.clear();
    texts.clear();
  });

  /** The card's own file named by `attachment:<id>`, in a host that is kept so a re-render never reloads it. */
  function attached(kind: string, id: string, caption: string): HTMLElement | null {
    const key = `${kind}\u0000${id}`;
    const cached = media.get(key);
    if (cached) return cached.node;
    const attachment = props.attachments?.find((a) => a.id === id);
    if (!attachment) return null;
    const node = document.createElement('div');
    node.className = kind === 'image' ? 'sf-question__picture' : kind === 'video' ? 'sf-question__player' : 'sf-agent-card__audio';
    const dispose = render(() => {
      const a = () => props.attachments?.find((x) => x.id === id) ?? attachment;
      if (kind === 'image' && attachmentKind(a()) === 'image') {
        return <QuestionImage attachment={a()} group={props.group} gallery={gallery} refreshLink={props.refreshLink} sender={props.sender} caption={caption} />;
      }
      if (kind === 'audio') return <PlayerAttachment kind="audio" attachment={a()} refreshLink={props.refreshLink} caption={caption} />;
      return <QuestionVideo attachment={a()} group={props.group} gallery={gallery} refreshLink={props.refreshLink} sender={props.sender} caption={caption} />;
    }, node);
    media.set(key, { node, dispose });
    return node;
  }

  /** Text as Markdown drawn as in a message: mentions, #channel refs and links work. */
  function markdown(text: string): Node {
    const blocks = parseMarkdown(text);
    const inline = blocks.length === 0 || (blocks.length === 1 && blocks[0]!.type === 'paragraph');
    const el = document.createElement(inline ? 'span' : 'div');
    el.className = 'sf-question__md';
    const dispose = render(() => {
      if (inline) {
        const nodes = blocks[0]?.type === 'paragraph' ? blocks[0].children : [];
        return <InlineNodes nodes={nodes} renderText={props.renderText} renderCode={props.renderCode} onNavigateDeepLink={props.onNavigateDeepLink} />;
      }
      return <MarkdownContent content={text} renderText={props.renderText} renderCode={props.renderCode} onNavigateDeepLink={props.onNavigateDeepLink} />;
    }, el);
    texts.add(dispose);
    return el;
  }

  /** The data model on screen now, with what the person typed (the surface keeps it, apart from the card). */
  function liveModel(): unknown {
    // eslint-disable-next-line @typescript-eslint/no-explicit-any
    const el = surface as any;
    try {
      const m = el?._activeProcessor?.model?.surfacesMap?.get(shownCard.surfaceId)?.dataModel?.get('/');
      if (m !== undefined) return m;
    } catch {
      /* fall through to the public snapshot */
    }
    return el?.getDataModel?.()?.surfaces?.[shownCard.surfaceId];
  }

  function unmountSurface(): void {
    surface?.remove();
    surface = undefined;
  }

  /** Draws `card` as a new surface (its media stay in their kept hosts, so a pass never reloads them). */
  function mountSurface(card: AgentCard): void {
    const mod = surfaceMod;
    if (!mod) return;
    unmountSurface();
    setFailed(false); // a new revision may repair a card that failed to draw
    const el = document.createElement('void-a2ui-surface') as SurfaceElement;
    if (props.readOnly) el.inert = true; // an old revision: its fields take no text and its buttons do nothing
    el.strict = true;
    el.allowPasswordFields = false;
    const mediaRenderer = (kind: 'image' | 'video' | 'audio', caption: string) =>
      (node: Node1) => {
        const p = mod.readProps(node as never) as Record<string, unknown>;
        const url = mod.unwrapString(p.url);
        if (url.startsWith(AGENT_CARD_ATTACHMENT_SCHEME)) {
          return attached(kind, url.slice(AGENT_CARD_ATTACHMENT_SCHEME.length), caption === 'description' ? mod.unwrapString(p.description) : '') ?? '';
        }
        // Never load remote media: only the message's own attachments are shown.
        return '';
      };
    el.renderers = {
      Image: mediaRenderer('image', 'description'),
      Video: mediaRenderer('video', ''),
      AudioPlayer: mediaRenderer('audio', ''),
    };
    el.markdownRenderer = markdown;
    // Attached before the payload is set: without a listener the renderer opens a tab at once. Always
    // cancelled; the address is checked again here because it can come from the data model.
    el.addEventListener('void-a2ui-open-url', (e) => {
      e.preventDefault();
      if (props.readOnly || props.closed) return;
      if (Date.now() < ignoreUntil) {
        setNotice({ kind: 'error', text: 'The card just changed: look at it and press again.' });
        return;
      }
      const url = safeLinkUrl((e as CustomEvent<{ url?: unknown }>).detail?.url);
      if (url) {
        if (!pendingUrl()) opener = deepActive();
        setPendingUrl(url);
      }
    });
    // Every message for the agent in the spec's envelope. Typing sends nothing: edits go out with the next action.
    el.addEventListener('void-a2ui-message', (e) => {
      reportError(reportFromMessage((e as CustomEvent<{ message?: Record<string, unknown> }>).detail?.message));
      const handled = onMessage((e as CustomEvent<{ message?: Record<string, unknown>; dataModel?: unknown }>).detail);
      if (handled) e.preventDefault();
    });
    el.addEventListener('void-a2ui-error', (e) => {
      setFailed(true);
      reportError(reportFromDetail((e as CustomEvent<{ code?: unknown; componentId?: unknown }>).detail));
    });
    el.payload = card.messages;
    host.appendChild(el);
    surface = el;
    shownCard = card;
    void Promise.resolve(el.updateComplete).then(() => {
      if (surface === el) {
        setReady(true);
        restoreFocus(el, card);
      }
    });
  }

  /**
   * Where the person was typing when an update replaced the surface: the nth component of its tag, and the cursor.
   * The update draws a new surface (the old one cannot take a changed card without losing what was typed), so the
   * focus is put back into the same component of the new one.
   */
  let wantFocus: { id: string; type: string; start: number | null; end: number | null } | null = null;
  /** Every input of the surface in drawn order, through the shadow roots of the components. */
  function deepInputs(root: ParentNode): HTMLElement[] {
    const out: HTMLElement[] = [];
    const walk = (node: ParentNode): void => {
      for (const el of node.querySelectorAll<HTMLElement>('*')) {
        if (el.matches('input, textarea, select')) out.push(el);
        if (el.shadowRoot) walk(el.shadowRoot);
      }
    };
    walk(root);
    return out;
  }
  /**
   * Which field had the focus when an update replaced the surface, by its component ID: the surface has no IDs in
   * its DOM, so the ID comes from the field's place among the fields of the old card's tree. If that place isn't
   * certain, nothing is remembered: typing into the wrong field is worse than losing the focus.
   */
  function captureFocus(): void {
    wantFocus = null;
    if (!surface) return;
    const active = deepActive();
    if (!active || !active.matches('input, textarea, select')) return;
    const inputs = deepInputs(surface);
    const order = fieldOrder(agentCard);
    const at = inputs.indexOf(active);
    if (!order || at < 0 || order.length !== inputs.length) return;
    const field = order[at]!;
    const inner = active as HTMLInputElement | HTMLTextAreaElement;
    const start = typeof inner.selectionStart === 'number' ? inner.selectionStart : null;
    const end = typeof inner.selectionEnd === 'number' ? inner.selectionEnd : null;
    wantFocus = { id: field.id, type: field.type, start, end };
  }
  function restoreFocus(el: SurfaceElement, card: AgentCard): void {
    const want = wantFocus;
    wantFocus = null;
    if (!want) return;
    const order = fieldOrder(card);
    const at = order ? order.findIndex((f) => f.id === want.id && f.type === want.type) : -1;
    if (!order || at < 0) return; // gone, another type, or the place isn't certain
    let tries = 0;
    const attempt = () => {
      if (surface !== el) return;
      const inputs = deepInputs(el);
      if (inputs.length === order.length) {
        const target = inputs[at]!;
        target.focus();
        const field = target as HTMLInputElement | HTMLTextAreaElement;
        if (want.start !== null && want.end !== null && typeof field.setSelectionRange === 'function') {
          try {
            field.setSelectionRange(want.start, want.end);
          } catch {
            /* not a text input */
          }
        }
        return;
      }
      if (++tries < 20) requestAnimationFrame(attempt);
    };
    attempt();
  }

  onCleanup(unmountSurface);

  onSettled(() => {
    // Anything done inside the card may enter something: from the first of it on, no error is reported.
    for (const type of INPUT_EVENTS) host.addEventListener(type, () => gate.touch(), true);
    loadQuestionSurface().then(
      (mod) => {
        if (!host.isConnected && !host.parentNode) return;
        surfaceMod = mod;
        // A card closed before it was drawn is never drawn: its text stands in for it.
        if (!props.closed) mountSurface(props.card);
      },
      () => setFailed(true),
    );
  });

  /** An update or a close while a confirm step is open: what the person was about to agree to is no longer on the card. */
  function dropOpenConfirmations(closing: boolean): void {
    if (!pendingAction() && !pendingUrl()) return;
    setPendingAction(null);
    setPendingUrl(null);
    opener = null;
    setNotice({
      kind: 'error',
      text: closing
        ? 'The agent closed this card: nothing was posted. What you were about to agree to is gone.'
        : 'The agent updated this card: nothing was posted. Look at it again before you act.',
    });
  }

  // A live update (or a close) of the card the person is looking at.
  createEffect(
    () => ({ card: props.card, closed: !!props.closed }),
    ({ card, closed }) => {
      if (!surfaceMod) return; // not drawn yet: it will be drawn with the latest card
      if (card.revision === shownCard.revision && closed === shownClosed) return;
      ignoreUntil = Date.now() + 1000;
      dropOpenConfirmations(closed);
      if (closed) {
        shownClosed = true;
        shownCard = card;
        agentCard = card;
        unmountSurface();
        setReady(false);
        return;
      }
      const prev = agentCard;
      const live = surface ? liveModel() : undefined;
      if (surface) gate.allow(prev, live, false); // latches when something was entered
      const merged = keepTypedText(prev, card, live);
      // Text carried over counts as typed: this revision reports nothing.
      carriedText = JSON.stringify(cardDataModel(merged.card)) !== JSON.stringify(cardDataModel(card));
      if (carriedText) gate.touch();
      setReplaced(merged.replaced);
      shownClosed = false;
      captureFocus();
      agentCard = card;
      mountSurface(merged.card);
    },
  );

  return (
    <div class="sf-agent-card" data-agent-card-state={failed() ? 'failed' : ready() ? 'ready' : 'loading'}>
      <Show when={failed() || !ready()}>{props.fallback}</Show>
      <Show when={props.closed}>
        <div class="sf-agent-card__note" data-testid="agent-card-closed">The agent closed this card.</div>
      </Show>
      <Show when={props.card.revision > 1 && props.updatedAt && !props.closed}>
        <div class="sf-agent-card__note" data-testid="agent-card-updated">
          Updated{' '}
          <time datetime={props.updatedAt!} title={formatFullTimestamp(props.updatedAt!)}>
            {formatUpdatedAt(props.updatedAt!)}
          </time>
        </div>
      </Show>
      <Show when={replaced().length > 0 && !props.closed}>
        <div class="sf-agent-card__note" role="status" data-testid="agent-card-replaced">
          The agent&apos;s update replaced what you typed in {replaced().join(', ')}.
        </div>
      </Show>
      <Show when={hasEvents() && ready() && !failed() && !props.readOnly && !props.closed}>
        <Show
          when={mayAct()}
          fallback={<div class="sf-agent-card__note" data-testid="agent-card-for">This card is for {props.forUsers!.map((u) => '@' + u).join(', ')}.</div>}
        >
          <div class="sf-agent-card__note" data-testid="agent-card-readers">
            {readersNotice(props.senderName ?? 'the agent', props.readers ?? null)}
          </div>
        </Show>
      </Show>
      <div ref={host} class="sf-agent-card__surface" hidden={failed() || !ready()} data-sending={sending() ? 'true' : undefined} />
      <Show when={pendingAction()}>
        {(a) => (
          <div
            ref={prompt}
            class="sf-agent-card__open"
            role="group"
            aria-label="Post as you"
            data-testid="agent-card-confirm"
            onKeyDown={(e) => {
              if (e.key === 'Escape') {
                e.stopPropagation();
                closeAction();
              }
            }}
          >
            <span class="sf-agent-card__open-label">This will post, under your name:</span>
            <Show
              when={cleanText(a().text) !== ''}
              fallback={
                <span class="sf-agent-card__note" data-testid="agent-card-confirm-empty">
                  The text is empty: there is nothing to post.
                </span>
              }
            >
              <q class="sf-agent-card__open-url sf-agent-card__open-text" data-testid="agent-card-confirm-text">{cleanText(a().text)}</q>
            </Show>
            <div class="sf-agent-card__open-actions">
              <void-button size="sm" variant="outline" data-action="cancel-post" ref={voidEvents('void-button', { 'void-click': closeAction })}>
                Cancel
              </void-button>
              <Show when={cleanText(a().text) !== ''}>
                <void-button
                  size="sm"
                  variant="filled"
                  data-action="confirm-post"
                  disabled={sending()}
                  ref={voidEvents('void-button', {
                    'void-click': () => {
                      const cur = pendingAction();
                      closeAction();
                      if (cur) void sendAction(cur, cleanText(cur.text));
                    },
                  })}
                >
                  Post
                </void-button>
              </Show>
            </div>
          </div>
        )}
      </Show>
      <Show when={notice()}>
        {(n) => (
          <div class="sf-agent-card__note" role={n().kind === 'error' ? 'alert' : 'status'} data-testid="agent-card-notice" data-kind={n().kind}>
            {n().text}
            <Show when={retry()}>
              {(r) => (
                <void-button
                  size="sm"
                  variant="outline"
                  data-action="retry-action"
                  disabled={sending()}
                  ref={voidEvents('void-button', { 'void-click': () => void sendAction(r().a, r().confirmed) })}
                >
                  Try again
                </void-button>
              )}
            </Show>
          </div>
        )}
      </Show>
      <Show when={pendingUrl()}>
        {(url) => (
          <div
            ref={prompt}
            class="sf-agent-card__open"
            role="group"
            aria-label="Open link"
            onKeyDown={(e) => {
              if (e.key === 'Escape') {
                e.stopPropagation();
                closePrompt();
              }
            }}
          >
            <span class="sf-agent-card__open-label">This card wants to open:</span>
            <code class="sf-agent-card__open-url" data-testid="agent-card-open-url">{url()}</code>
            <div class="sf-agent-card__open-actions">
              <void-button size="sm" variant="outline" data-action="cancel-open" ref={voidEvents('void-button', { 'void-click': closePrompt })}>
                Cancel
              </void-button>
              <void-button
                size="sm"
                variant="filled"
                data-action="confirm-open"
                ref={voidEvents('void-button', {
                  'void-click': () => {
                    const u = safeLinkUrl(url());
                    closePrompt();
                    if (u) window.open(u, '_blank', 'noopener,noreferrer');
                  },
                })}
              >
                Open link
              </void-button>
            </div>
          </div>
        )}
      </Show>
    </div>
  );
}
