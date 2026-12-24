// SPDX-License-Identifier: Apache-2.0
import type { Hold, HoldActor, HoldDelivery } from '@workfort/sharkfin-client';

export const PERM_HOLD = 'agent_control:hold';
export const PERM_RELEASE = 'agent_control:release';

const HOLD_TARGET_RE = /^(agent|worker):[A-Za-z0-9._-]{1,128}$/;

const STATE_LABELS: ReadonlyMap<string, string> = new Map([
  ['accepted', 'Hold requested'],
  ['holding', 'Holding'],
  ['quiesced', 'Stopped'],
  ['partial', 'Partly stopped'],
  ['paused_unconfirmed', 'Paused, not confirmed'],
  ['released', 'Released'],
]);

/** What to hold to pause a message's sender: `sender_metadata.hold_target`, when it is well-formed. */
export function holdTargetOf(senderMetadata: unknown): string | undefined {
  if (typeof senderMetadata !== 'object' || senderMetadata === null) return undefined;
  const target = (senderMetadata as Record<string, unknown>).hold_target;
  return typeof target === 'string' && HOLD_TARGET_RE.test(target) ? target : undefined;
}

/** The state in words. A state this version does not know shows as it is. */
export function holdStateLabel(state: string): string {
  return STATE_LABELS.get(state) ?? state;
}

export function isOpenHold(hold: Hold): boolean {
  return hold.state !== 'released';
}

const actorName = (actor?: HoldActor) => actor?.username || actor?.id || '';

/** "kaz via sharkfin": who acted, and the service that passed it on. */
export function describeActor(actor?: HoldActor, delegate?: HoldActor): string {
  const who = actorName(actor) || 'unknown';
  const via = actorName(delegate);
  return via ? `${who} via ${via}` : who;
}

export function describeDelivery(delivery: HoldDelivery): string {
  return delivery.detail ? `${delivery.status}: ${delivery.detail}` : delivery.status;
}

/** Whether `next` may replace `current`: events can arrive late or twice, and a released hold stays released. */
export function supersedes(next: Hold, current: Hold | undefined): boolean {
  if (!current) return true;
  if (next.generation !== current.generation) return next.generation > current.generation;
  if (!isOpenHold(current)) return !isOpenHold(next);
  const [a, b] = [Date.parse(next.updatedAt ?? ''), Date.parse(current.updatedAt ?? '')];
  return Number.isNaN(a) || Number.isNaN(b) || a >= b;
}
