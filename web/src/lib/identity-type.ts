// SPDX-License-Identifier: Apache-2.0
import type { IdentityType } from '@workfort/ui/profile';

/** Whether an identity is an integration ("service" on the server, "bot" in the UI). */
export function isBotType(type?: string): boolean {
  return type === 'service' || type === 'bot';
}

/** Pill text for non-human identities; undefined for people (user, id-token). */
export function identityTypeLabel(type?: string): string | undefined {
  if (isBotType(type)) return 'bot';
  return type === 'agent' ? 'agent' : undefined;
}

/** The type as `@workfort/ui/profile` names it. Everyone who is no agent or bot is a person. */
export function sharedIdentityType(type?: string): IdentityType {
  if (isBotType(type)) return 'service';
  return type === 'agent' ? 'agent' : 'user';
}
