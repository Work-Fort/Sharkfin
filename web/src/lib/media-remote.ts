// SPDX-License-Identifier: Apache-2.0
/**
 * Commands from outside the page for Chat's players: media keys, and desktop tools such as dictation apps that
 * pause media while recording and send "play" afterwards. They reach the page through the Media Session API.
 *
 * Chat claims the Media Session only while it has something to control: while a clip plays, or while a clip that a
 * "pause" from outside paused waits for the "play" that resumes it. A player that is merely shown, never played,
 * paused by the person, or ended leaves the Media Session alone, so the page offers nothing to the desktop (MPRIS)
 * and Chat leaves the commands to the other apps next to it in Scope. While claimed:
 * - "pause" and "stop" pause whatever plays.
 * - "play" only resumes a clip that the last "pause" from outside paused, if nobody touched it since. It never
 *   starts a clip that was never played, has ended, was paused by the person, or is no longer on the page.
 * Chat lets go of the Media Session as soon as nothing plays and nothing waits to be resumed.
 *
 * One clip plays at a time: a clip that starts pauses every other player of the page (decoders are scarce, and two
 * soundtracks at once are noise).
 */

const ACTIONS = ['play', 'pause', 'stop'] as const;
const MODIFIERS = new Set(['Alt', 'AltGraph', 'Control', 'Shift', 'Meta', 'OS', 'Super', 'Hyper', 'Fn']);
type Action = (typeof ACTIONS)[number];

/** The players on the page, and whether a pause from outside paused each and nobody touched it since. */
const players = new Map<HTMLMediaElement, { resumable: boolean }>();
/** Whether Chat's handlers are registered with the Media Session. */
let claimed = false;
/** Set while a command from outside works through the players, so their events don't release in between. */
let busy = false;

function session(): MediaSession | undefined {
  return typeof navigator !== 'undefined' ? navigator.mediaSession : undefined;
}

function setHandler(s: MediaSession, action: Action, handler: MediaSessionActionHandler | null): void {
  try {
    s.setActionHandler(action, handler);
  } catch {
    // The browser doesn't support this action.
  }
}

function setPlaybackState(s: MediaSession, state: MediaSessionPlaybackState): void {
  try {
    // Tells the browser which of play and pause a toggle from outside means.
    s.playbackState = state;
  } catch {
    // Not supported.
  }
}

/** Claims the Media Session while a clip plays or waits to be resumed, and lets go of it otherwise. */
function syncSession(): void {
  if (busy) return;
  const s = session();
  if (!s) return;
  const states = [...players];
  const anyPlaying = states.some(([m]) => !m.paused && !m.ended);
  const anyResumable = states.some(([, state]) => state.resumable);
  if (!anyPlaying && !anyResumable) {
    if (!claimed) return;
    // Chat runs next to other apps in Scope: with nothing of ours to control, the commands are theirs.
    for (const action of ACTIONS) setHandler(s, action, null);
    setPlaybackState(s, 'none');
    claimed = false;
    return;
  }
  if (!claimed) {
    for (const action of ACTIONS) setHandler(s, action, handlers[action]);
    claimed = true;
  }
  setPlaybackState(s, anyPlaying ? 'playing' : 'paused');
}

function pauseAll(resumable: boolean): void {
  busy = true;
  try {
    for (const [media, state] of players) {
      // Leaves an earlier pause from outside resumable, so pausing twice and resuming once resumes.
      if (media.paused) {
        if (!resumable) state.resumable = false;
        continue;
      }
      // Before the pause, so its event finds the clip resumable.
      state.resumable = resumable;
      media.pause();
    }
  } finally {
    busy = false;
  }
  syncSession();
}

const handlers: Record<Action, MediaSessionActionHandler> = {
  pause: () => pauseAll(true),
  stop: () => pauseAll(false),
  play: () => {
    busy = true;
    try {
      for (const [media, state] of players) {
        if (!state.resumable) continue;
        state.resumable = false;
        if (media.isConnected && media.paused && !media.ended) {
          media.play()?.catch(() => syncSession());
        }
      }
    } finally {
      busy = false;
    }
    syncSession();
  },
};

/** A clip started: every other player that plays pauses, as the person paused it (not resumable from outside). */
function soloPlay(e: Event): void {
  const started = e.currentTarget as HTMLMediaElement;
  for (const [media, state] of players) {
    if (media === started || media.paused) continue;
    state.resumable = false;
    media.pause();
  }
}

/**
 * Lets commands from outside the page control a player that Chat shows. Returns the function that lets go of it,
 * to call when the player leaves the page.
 */
export function trackPlayer(media: HTMLMediaElement): () => void {
  const state = { resumable: false };
  const touched = (e: Event) => {
    // A dictation key pressed while the player has the focus is no reason to keep the clip paused.
    if (e instanceof KeyboardEvent && MODIFIERS.has(e.key)) return;
    if (!state.resumable) return;
    state.resumable = false;
    syncSession();
  };
  // Anything the person does to the clip, and its end, means a later "play" from outside mustn't resume it.
  const events = ['play', 'seeking', 'ended', 'ratechange'] as const;
  for (const e of events) media.addEventListener(e, touched);
  const container = media.parentElement ?? media;
  for (const e of ['pointerdown', 'keydown'] as const) container.addEventListener(e, touched, true);
  const changes = ['play', 'playing', 'pause', 'ended'] as const;
  for (const e of changes) media.addEventListener(e, syncSession);
  media.addEventListener('play', soloPlay);

  players.set(media, state);
  // A clip that already plays when it is shown claims at once; any other leaves the Media Session alone.
  syncSession();

  return () => {
    for (const e of events) media.removeEventListener(e, touched);
    for (const e of ['pointerdown', 'keydown'] as const) container.removeEventListener(e, touched, true);
    for (const e of changes) media.removeEventListener(e, syncSession);
    media.removeEventListener('play', soloPlay);
    if (!players.delete(media)) return;
    syncSession();
  };
}
