// SPDX-License-Identifier: Apache-2.0
import { Show, onSettled } from 'solid-js';
import type { Hold } from '@workfort/sharkfin-client';
import { formatFullTimestamp, formatLocalizedTimestamp } from '../lib/date';
import { describeActor, describeDelivery, holdStateLabel, isOpenHold } from '../lib/holds';
import { voidEvents } from '../lib/void-events';
import type { HoldStore } from '../stores/holds';

/** A hold: its state, who holds it and why, and how far its delivery got. */
export function HoldDetails(props: { hold: Hold }) {
  const row = (label: string, value: () => string | undefined) => (
    <Show when={value()}>
      {(text) => (
        <div class="sf-user-card__row">
          <dt>{label}</dt>
          <dd>{text()}</dd>
        </div>
      )}
    </Show>
  );
  return (
    <dl class="sf-user-card__rows">
      <div class="sf-user-card__row">
        <dt>Target</dt>
        <dd>
          {props.hold.target.kind}:{props.hold.target.id}
        </dd>
      </div>
      <div class="sf-user-card__row">
        <dt>State</dt>
        <dd class="sf-hold__state">{holdStateLabel(props.hold.state)}</dd>
      </div>
      {row('Held by', () => describeActor(props.hold.actor, props.hold.delegate))}
      {row('Released by', () => (props.hold.releasedBy ? describeActor(props.hold.releasedBy) : undefined))}
      {row('Reason', () => props.hold.reason)}
      <Show when={formatLocalizedTimestamp(props.hold.createdAt ?? '')}>
        {(since) => (
          <div class="sf-user-card__row">
            <dt>Since</dt>
            <dd>
              <time datetime={props.hold.createdAt} title={formatFullTimestamp(props.hold.createdAt!)}>
                {since()}
              </time>
            </dd>
          </div>
        )}
      </Show>
      {row('Runner', () => props.hold.runner && describeDelivery(props.hold.runner))}
      {row('VM', () => props.hold.vm && describeDelivery(props.hold.vm))}
    </dl>
  );
}

interface AgentHoldProps {
  control: HoldStore;
  /** `sender_metadata.hold_target` of the message whose card this is. */
  target: string;
  /** That message: the server reads the target from it again. */
  messageId: number;
  username: string;
}

/** The hold section of an agent's card: the state, and the buttons this person may use. */
export function AgentHold(props: AgentHoldProps) {
  onSettled(() => props.control.open(props.target, props.messageId));
  const view = () => props.control.view(props.target);
  const hold = () => view()?.hold;
  const held = () => {
    const h = hold();
    return h !== undefined && isOpenHold(h);
  };

  return (
    <div class="sf-hold">
      {/* Without a hold Flow names nothing itself, so say what it was asked about, once it answered. */}
      <Show when={view()?.resolved && !hold()}>
        <div class="sf-muted">{props.target}</div>
      </Show>
      <Show when={hold()}>{(h) => <HoldDetails hold={h()} />}</Show>
      <Show when={view()?.changed}>
        <div class="sf-hold__notice" role="alert">
          This hold changed. Check it before you release it.
        </div>
      </Show>
      <Show when={view()?.error}>
        {(error) => (
          <div class="sf-hold__error" role="alert">
            {error()}
          </div>
        )}
      </Show>
      <Show
        when={held()}
        fallback={
          <Show when={props.control.canHold()}>
            <void-button
              size="sm"
              variant="outline"
              color="error"
              disabled={view()?.loading || undefined}
              ref={voidEvents('void-button', {
                'void-click': () => props.control.ask({ messageId: props.messageId, target: props.target, username: props.username }),
              })}
            >
              Interrupt &amp; hold
            </void-button>
          </Show>
        }
      >
        <Show when={props.control.canRelease()}>
          <void-button
            size="sm"
            variant="outline"
            disabled={view()?.releasing || undefined}
            ref={voidEvents('void-button', { 'void-click': () => void props.control.release(props.target, props.messageId) })}
          >
            {view()?.releasing ? 'Releasing…' : 'Release'}
          </void-button>
        </Show>
      </Show>
    </div>
  );
}
