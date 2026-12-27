// SPDX-License-Identifier: Apache-2.0
import type { ReactionGroup, ReactionSelector } from '@workfort/sharkfin-client';

/** Offered above the full emoji picker, on the action bar and in the message drawer. */
export const QUICK_REACTIONS = ['👍', '👀', '🎉', '❤️', '🚀', '✅'];

/** Tells reactions apart: a custom emoji by its ID, never by its name. */
export const reactionKey = (selector: ReactionSelector): string =>
  typeof selector === 'string' ? selector : selector.customEmojiId;

/** What to toggle for a group, or undefined when the viewer may not know which emoji it is. */
export function groupSelector(group: ReactionGroup): ReactionSelector | undefined {
  if (group.customEmojiId) return { customEmojiId: group.customEmojiId };
  return group.customEmoji ? undefined : group.emoji;
}
