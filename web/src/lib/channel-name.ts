// SPDX-License-Identifier: Apache-2.0

/** What the server accepts as a channel's name or alias. */
export const CHANNEL_NAME_RE = /^[a-zA-Z0-9_-]{1,64}$/;

/** A display name has at most 64 characters; an empty one means none. */
export const isValidDisplayName = (text: string): boolean => [...text.trim()].length <= 64;
