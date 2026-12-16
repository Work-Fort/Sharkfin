// SPDX-License-Identifier: Apache-2.0
/**
 * Commands from outside the page for Chat's players: media keys, and desktop tools such as dictation apps that
 * pause media while recording and send "play" afterwards. They reach the page through the Media Session API.
 *
 * WebKitGTK offers Chat's clips to the desktop (MPRIS) once Chat shows them again after a channel switch, even a
 * clip nobody played, and reports them as playing. Without handlers of our own, a "play" from outside starts such a
 * clip. So while Chat shows a player, Chat handles the commands itself:
 * - "pause" and "stop" pause whatever plays.
 * - "play" only resumes a clip that the last "pause" from outside paused, if nobody touched it since. It never
 *   starts a clip that was never played, has ended, was paused by the person, or is no longer on the page.
 */

const ACTIONS = ['play', 'pause', 'stop'] as const;
const MODIFIERS = new Set(['Alt', 'AltGraph', 'Control', 'Shift', 'Meta', 'OS', 'Super', 'Hyper', 'Fn']);
type Action = (typeof ACTIONS)[number];

/** The players on the page, and whether a pause from outside paused each and nobody touched it since. */
const players = new Map<HTMLMediaElement, { resumable: boolean }>();

function session(): MediaSession | undefined {
  return typeof navigator !== 'undefined' ? navigator.mediaSession : undefined;
}

function setHandler(action: Action, handler: MediaSessionActionHandler | null): void {
  try {
    session()?.setActionHandler(action, handler);
  } catch {
    // The browser doesn't support this action.
  }
}

function updatePlaybackState(): void {
  const s = session();
  if (!s) return;
  const anyPlaying = [...players.keys()].some((m) => !m.paused && !m.ended);
  try {
    // Tells the browser which of play and pause a toggle from outside means.
    s.playbackState = players.size === 0 ? 'none' : anyPlaying ? 'playing' : 'paused';
  } catch {
    // Not supported.
  }
}

function pauseAll(resumable: boolean): void {
  for (const [media, state] of players) {
    // Leaves an earlier pause from outside resumable, so pausing twice and resuming once resumes.
    if (media.paused) {
      if (!resumable) state.resumable = false;
      continue;
    }
    media.pause();
    state.resumable = resumable;
  }
  updatePlaybackState();
}

const handlers: Record<Action, MediaSessionActionHandler> = {
  pause: () => pauseAll(true),
  stop: () => pauseAll(false),
  play: () => {
    for (const [media, state] of players) {
      if (!state.resumable) continue;
      state.resumable = false;
      if (media.isConnected && media.paused && !media.ended) media.play()?.catch(() => {});
    }
    updatePlaybackState();
  },
};

/**
 * Lets commands from outside the page control a player that Chat shows. Returns the function that lets go of it,
 * to call when the player leaves the page.
 */
export function trackPlayer(media: HTMLMediaElement): () => void {
  const state = { resumable: false };
  const touched = (e: Event) => {
    // A dictation key pressed while the player has the focus is no reason to keep the clip paused.
    if (e instanceof KeyboardEvent && MODIFIERS.has(e.key)) return;
    state.resumable = false;
  };
  // Anything the person does to the clip, and its end, means a later "play" from outside mustn't resume it.
  const events = ['play', 'seeking', 'ended', 'ratechange'] as const;
  for (const e of events) media.addEventListener(e, touched);
  const container = media.parentElement ?? media;
  for (const e of ['pointerdown', 'keydown'] as const) container.addEventListener(e, touched, true);
  media.addEventListener('playing', updatePlaybackState);
  media.addEventListener('pause', updatePlaybackState);
  media.addEventListener('ended', updatePlaybackState);

  if (players.size === 0) for (const action of ACTIONS) setHandler(action, handlers[action]);
  players.set(media, state);
  updatePlaybackState();

  return () => {
    for (const e of events) media.removeEventListener(e, touched);
    for (const e of ['pointerdown', 'keydown'] as const) container.removeEventListener(e, touched, true);
    media.removeEventListener('playing', updatePlaybackState);
    media.removeEventListener('pause', updatePlaybackState);
    media.removeEventListener('ended', updatePlaybackState);
    if (!players.delete(media)) return;
    // Chat runs next to other apps in Scope: without a player of ours, the commands are theirs.
    if (players.size === 0) for (const action of ACTIONS) setHandler(action, null);
    updatePlaybackState();
  };
}
