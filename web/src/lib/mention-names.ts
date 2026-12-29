// SPDX-License-Identifier: Apache-2.0
import { SharkfinError } from '@workfort/sharkfin-client';

/** What the server takes as the name of a mention group. */
const NAME = /^[a-zA-Z0-9_-]+$/;

/** A name as it was typed, without the @ people put before it. */
export const bareName = (typed: string) => typed.trim().replace(/^@/, '');

/** Why a new mention group can't have this name, or '' when it can (also while nothing is typed). */
export function groupNameProblem(name: string, taken: ReadonlySet<string>): string {
  if (!name) return '';
  if (!NAME.test(name)) return 'Only letters, digits, _ and -.';
  if (name.toLowerCase() === 'all') return '@all already mentions everyone.';
  if (taken.has(name)) return `@${name} is already a user, group or handle.`;
  return '';
}

/** What to tell people when a change to a group or handle failed: the server's reason, if it gave one. */
export function changeFailure(err: unknown, what: string): string {
  if (!(err instanceof SharkfinError)) return `${what} Please try again.`;
  const reason = err.serverMessage.replace(/^HTTP \d+:\s*/, '').trim();
  // The database's own words for a name that is in use.
  if (/unique|duplicate key/i.test(reason)) return `${what} The name is already in use.`;
  if (!reason) return `${what} Please try again.`;
  return `${what} ${reason[0]!.toUpperCase()}${reason.slice(1)}${/[.!?]$/.test(reason) ? '' : '.'}`;
}
