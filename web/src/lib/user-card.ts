// SPDX-License-Identifier: Apache-2.0
import type { User, UserMetadata } from '@workfort/sharkfin-client';

export interface RuntimeRow {
  label: string;
  value: string;
}

export interface RuntimeDetails {
  /** `message`: recorded when the message was sent. `current`: the sender's live metadata. */
  source: 'message' | 'current';
  rows: RuntimeRow[];
  /** The sender's live model, set only when it differs from the recorded one. */
  currentModel?: string;
}

/** Reads a published value. Message metadata is free-form JSON, so anything but text is ignored. */
function text(metadata: unknown, key: keyof UserMetadata): string {
  if (typeof metadata !== 'object' || metadata === null) return '';
  const value = (metadata as Record<string, unknown>)[key];
  return typeof value === 'string' ? value.trim() : '';
}

function runtimeRows(metadata: unknown): RuntimeRow[] {
  const harness = text(metadata, 'harness');
  const harnessVersion = text(metadata, 'harness_version');
  const runtime = text(metadata, 'runtime');
  const adjutantVersion = text(metadata, 'adjutant_version');
  const adjutant = adjutantVersion && `Adjutant ${adjutantVersion}`;
  return [
    { label: 'Model', value: text(metadata, 'model') },
    { label: 'Provider', value: text(metadata, 'provider') },
    { label: 'Harness', value: harness && harnessVersion ? `${harness} ${harnessVersion}` : harness },
    { label: 'Runtime', value: runtime && adjutant ? `${runtime} (${adjutant})` : runtime || adjutant },
  ].filter((row) => row.value);
}

/**
 * What to show about the software behind a message: the metadata recorded on
 * the message, or the sender's live metadata when nothing was recorded. The two
 * are never mixed. Undefined when neither has anything to show.
 */
export function runtimeDetails(recorded: unknown, live: unknown): RuntimeDetails | undefined {
  const rows = runtimeRows(recorded);
  if (rows.length === 0) {
    const current = runtimeRows(live);
    return current.length > 0 ? { source: 'current', rows: current } : undefined;
  }
  const liveModel = text(live, 'model');
  return {
    source: 'message',
    rows,
    ...(liveModel && liveModel !== text(recorded, 'model') ? { currentModel: liveModel } : {}),
  };
}

/** Presence in words. An offline user can still be "waking"; other states only apply online. */
export function presenceLabel(user: User): string {
  if (user.state === 'waking') return 'Waking';
  if (!user.online) return 'Offline';
  const state = user.state?.trim();
  return state ? state.charAt(0).toUpperCase() + state.slice(1) : 'Online';
}
