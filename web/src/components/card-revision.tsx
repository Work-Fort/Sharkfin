// SPDX-License-Identifier: Apache-2.0
// The exact revision of a card a reply refers to, opened from the reply: anyone who can read the channel may open it.
// It is shown as it was, read only: nothing on it can be pressed.
import { Show, createSignal, onSettled } from 'solid-js';
import type { CardRevisionView } from '@workfort/sharkfin-client';
import { getClient } from '../client';
import { AgentCard } from './agent-card';
import { parseAgentCard } from '../lib/agent-card';
import { voidEvents } from '../lib/void-events';
import type { RenderCode, RenderText } from './markdown-content';
import type { RefreshLink } from './attachments';
import type { DeepLinkTarget } from '../lib/deeplink';

export interface CardRevisionProps {
  channel: string;
  seq: number;
  revision: number;
  /** Who is shown as having seen it. */
  person: string;
  onClose: () => void;
  refreshLink?: RefreshLink;
  renderText?: RenderText;
  renderCode?: RenderCode;
  onNavigateDeepLink?: (target: DeepLinkTarget) => void;
}

export function CardRevision(props: CardRevisionProps) {
  const [failed, setFailed] = createSignal('');
  const [view, setView] = createSignal<CardRevisionView | null>(null);
  onSettled(() => {
    getClient()
      .cardRevision({ channel: props.channel, seq: props.seq }, props.revision)
      .then(setView, (e: Error) => setFailed(e.message || 'The revision could not be loaded.'));
  });
  return (
    <div class="sf-card-revision" data-testid="card-revision" role="group" aria-label={`Card revision ${props.revision}`}>
      <div class="sf-card-revision__head">
        <span data-testid="card-revision-title">
          Revision {props.revision} of card #{props.channel}#{props.seq}, as {props.person} saw it (read only)
        </span>
        <void-button size="sm" variant="outline" data-action="close-revision" ref={voidEvents('void-button', { 'void-click': props.onClose })}>
          Close
        </void-button>
      </div>
      <Show when={!failed()} fallback={<div class="sf-agent-card__note" data-kind="error" role="alert">{failed()}</div>}>
        <Show when={view()} fallback={<div class="sf-agent-card__note">Loading…</div>}>
          {(v) => (
            <Show
              when={parseAgentCard({ a2ui_card: v().card })}
              fallback={<div class="sf-agent-card__note" data-kind="error">This revision cannot be shown.</div>}
            >
              {(card) => (
                <AgentCard
                  card={card()}
                  readOnly
                  attachments={v().attachments}
                  refreshLink={props.refreshLink}
                  // The card's sender isn't part of the revision: no name rather than the wrong one.
                  group={`revision-${props.channel}-${props.seq}-${props.revision}`}
                  fallback={<span />}
                  renderText={props.renderText}
                  renderCode={props.renderCode}
                  onNavigateDeepLink={props.onNavigateDeepLink}
                />
              )}
            </Show>
          )}
        </Show>
      </Show>
    </div>
  );
}
