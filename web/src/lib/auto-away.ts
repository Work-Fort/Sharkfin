// SPDX-License-Identifier: Apache-2.0
import { getApiBaseUrl } from '../client';

/** The Fort's rule for marking people as away. Times are in seconds; 0 is never. */
export interface AutoAwayPolicy {
  timeout: number;
  /** Everyone has the Fort's time, administrators too. */
  locked: boolean;
}

export interface MyAutoAway {
  policy: AutoAwayPolicy;
  /** The time that applies to the caller. */
  timeout: number;
}

/** The most minutes the server can store (seconds in 32 bits). */
export const MAX_MINUTES = Math.floor(0xffffffff / 60);

export const AUTO_AWAY_PRESETS: readonly number[] = [300, 600, 900, 1800, 3600];

/** "After 5 minutes", "After 1 hour" or "Never". */
export function autoAwayLabel(seconds: number): string {
  if (seconds === 0) return 'Never';
  const [n, unit] = seconds % 3600 === 0 ? [seconds / 3600, 'hour'] : seconds % 60 === 0 ? [seconds / 60, 'minute'] : [seconds, 'second'];
  return `After ${n} ${unit}${n === 1 ? '' : 's'}`;
}

// The server leaves out what is 0 or false.
const seconds = (v: unknown) => (typeof v === 'number' ? v : 0);

function parsePolicy(raw: unknown): AutoAwayPolicy {
  const r = (raw ?? {}) as { default_timeout_seconds?: unknown; locked?: unknown };
  return { timeout: seconds(r.default_timeout_seconds), locked: r.locked === true };
}

function parseMine(raw: unknown): MyAutoAway {
  const r = (raw ?? {}) as { policy?: unknown; effective_timeout_seconds?: unknown };
  return { policy: parsePolicy(r.policy), timeout: seconds(r.effective_timeout_seconds) };
}

async function request(path: string, body?: object): Promise<unknown> {
  const res = await fetch(`${getApiBaseUrl()}/api/v1/${path}`, {
    credentials: 'same-origin',
    ...(body && { method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) }),
  });
  if (!res.ok) throw new Error((await res.text()).trim() || `HTTP ${res.status}`);
  return res.json();
}

let lastWrite: Promise<unknown> = Promise.resolve();

/** Waits for the write before it, so that what is read or written next is never older. */
function call(path: string, body?: object): Promise<unknown> {
  const answer = lastWrite.then(() => request(path, body));
  if (body) lastWrite = answer.catch(() => {});
  return answer;
}

export const getMyAutoAway = async () => parseMine(await call('me/auto-away'));
export const getAutoAwayPolicy = async () => parsePolicy(await call('auto-away-policy'));
export const setMyAutoAway = async (timeout: number) => parseMine(await call('me/auto-away', { timeout_seconds: timeout }));
export const setAutoAwayPolicy = async (p: AutoAwayPolicy) =>
  parsePolicy(await call('auto-away-policy', { default_timeout_seconds: p.timeout, locked: p.locked }));

/** Whether the caller is an administrator of the Fort, who may change the policy also without other rights. */
export async function isFortAdmin(): Promise<boolean> {
  const { identity } = (await request('auth/session')) as { identity?: { role?: string } };
  return identity?.role === 'admin' || identity?.role === 'super_admin';
}
