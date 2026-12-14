// SPDX-License-Identifier: Apache-2.0
import type { BroadcastMessage, Channel, SharkfinClient } from '@workfort/sharkfin-client';
import { getClient } from '../client';
import { currentUsername, getStores } from '../stores';
import { sessionUsername } from './session-identity';
import { initSoundUnlock, playNotificationSound, shouldPlayMessageSound } from './sound';

/**
 * One notification-sound listener shared by every Sharkfin root.
 *
 * Inside Scope the chat (`mount`) and the sidebar (`mountSidebar`) are separate
 * roots, and the chat unmounts when Kaz switches to another Scope app while the
 * sidebar stays. Each root (and `SharkfinChat`, for standalone mode) calls
 * `acquireSoundListener()` and runs the returned release on cleanup. The first
 * acquire attaches the gesture unlock and the client `message` handler; the
 * last release detaches them. So chimes keep playing while any root is mounted
 * and never play twice.
 */

let refCount = 0;
let generation = 0;
let teardown: (() => void) | null = null;

function channelsSnapshot(): Channel[] {
  try {
    return getStores().channels.channels();
  } catch {
    // Stores not initialised yet: fall back to message-only classification.
    return [];
  }
}

/** The signed-in username, from the store or Sharkfin's own session. */
function resolveUsername(): string {
  return currentUsername() || sessionUsername() || '';
}

function start(): () => void {
  const client: SharkfinClient = getClient();
  const stopUnlock = initSoundUnlock();
  const onMessage = (raw: unknown) => {
    const msg = raw as BroadcastMessage;
    const chObj = channelsSnapshot().find((c) => c.name === msg.channel);
    const kind = shouldPlayMessageSound(msg, {
      currentUsername: resolveUsername(),
      member: chObj?.member ?? (msg.channelType === 'dm'),
      notifyLevel: chObj?.notifyLevel,
    });
    if (kind) playNotificationSound(kind);
  };
  client.on?.('message', onMessage);
  return () => {
    stopUnlock();
    client.off?.('message', onMessage);
  };
}

/** Registers interest in notification sounds; returns an idempotent release. */
export function acquireSoundListener(): () => void {
  const gen = generation;
  refCount++;
  if (refCount === 1) teardown = start();
  let released = false;
  return () => {
    if (released || gen !== generation) return;
    released = true;
    refCount--;
    if (refCount === 0) {
      teardown?.();
      teardown = null;
    }
  };
}

/** Detaches the shared listener and invalidates outstanding releases (store reset, tests). */
export function resetSoundListener(): void {
  generation++;
  refCount = 0;
  teardown?.();
  teardown = null;
}

/** Current reference count (tests). */
export function soundListenerRefCount(): number {
  return refCount;
}
