// SPDX-License-Identifier: Apache-2.0
import { SharkfinError } from '@workfort/sharkfin-client';

/** What to tell the person about a failed request: the server's own words when it answered. */
export function errorText(err: unknown, fallback: string): string {
  if (err instanceof SharkfinError) return err.serverMessage.replace(/^HTTP \d+: /, '') || fallback;
  return err instanceof Error && err.message ? err.message : fallback;
}
