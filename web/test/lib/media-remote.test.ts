// SPDX-License-Identifier: Apache-2.0
import { afterEach, describe, expect, it, vi } from 'vitest';
import { trackPlayer } from '../../src/lib/media-remote';

type Handler = MediaSessionActionHandler | null;

/** A player as Chat renders it, whose play and pause work without a media backend. */
function player(): HTMLMediaElement & { end(): void } {
  const wrap = document.createElement('void-player');
  const media = document.createElement('video') as HTMLMediaElement & { end(): void };
  let paused = true;
  let ended = false;
  Object.defineProperty(media, 'paused', { get: () => paused });
  Object.defineProperty(media, 'ended', { get: () => ended });
  media.play = vi.fn(async () => {
    paused = false;
    ended = false;
    media.dispatchEvent(new Event('play'));
    media.dispatchEvent(new Event('playing'));
  });
  media.end = () => {
    paused = true;
    ended = true;
    media.dispatchEvent(new Event('pause'));
    media.dispatchEvent(new Event('ended'));
  };
  media.pause = vi.fn(() => {
    paused = true;
    media.dispatchEvent(new Event('pause'));
  });
  wrap.append(media);
  document.body.append(wrap);
  return media;
}

function fakeSession() {
  const handlers: Record<string, Handler> = {};
  /** Every change the page makes to the session, in order. */
  const log: string[] = [];
  let playbackState = 'none';
  const setActionHandler = vi.fn((a: string, h: Handler) => {
    handlers[a] = h;
    log.push(`${a}:${h ? 'set' : 'null'}`);
  });
  const session = {
    get playbackState() {
      return playbackState;
    },
    set playbackState(v: string) {
      playbackState = v;
      log.push(`state:${v}`);
    },
    setActionHandler,
  };
  Object.defineProperty(navigator, 'mediaSession', { value: session, configurable: true });
  return { handlers, session, log, setActionHandler, call: (a: string) => handlers[a]?.({ action: a as MediaSessionAction }) };
}

const RELEASED = { play: null, pause: null, stop: null };

afterEach(() => {
  delete (navigator as { mediaSession?: unknown }).mediaSession;
  document.body.innerHTML = '';
});

describe('trackPlayer', () => {
  it('does nothing, and throws nothing, without the Media Session API', () => {
    expect(navigator.mediaSession).toBeUndefined();
    const untrack = trackPlayer(player());
    expect(() => untrack()).not.toThrow();
  });

  it('leaves the session alone while players are only shown', () => {
    const { session, setActionHandler, log } = fakeSession();
    const untrackA = trackPlayer(player());
    const untrackB = trackPlayer(player());
    untrackA();
    untrackB();
    expect(setActionHandler).not.toHaveBeenCalled();
    // Not even a playbackState of "none": an unclaimed session isn't Chat's to write.
    expect(log).toEqual([]);
    expect(session.playbackState).toBe('none');
  });

  it('writes nothing for a clip shown again after the session was released', async () => {
    const { log, call } = fakeSession();
    const media = player();
    const untrack = trackPlayer(media);
    await media.play();
    call('pause');
    log.length = 0;
    untrack();
    // Letting go clears every handler and says so explicitly with "none".
    expect(log).toEqual(['play:null', 'pause:null', 'stop:null', 'state:none']);

    log.length = 0;
    const again = player();
    const untrackAgain = trackPlayer(again);
    again.dispatchEvent(new Event('pause'));
    again.dispatchEvent(new Event('loadedmetadata'));
    untrackAgain();
    expect(log).toEqual([]);
  });

  it('claims the session once a clip plays', async () => {
    const { handlers, session } = fakeSession();
    const media = player();
    const untrack = trackPlayer(media);
    await media.play();
    expect(Object.keys(handlers).sort()).toEqual(['pause', 'play', 'stop']);
    expect(Object.values(handlers).every((h) => typeof h === 'function')).toBe(true);
    expect(session.playbackState).toBe('playing');
    untrack();
  });

  it.each([
    ['the person pauses it', (m: HTMLMediaElement) => m.pause()],
    ['it ends', (m: HTMLMediaElement & { end(): void }) => m.end()],
  ])('lets go of the session when %s', async (_, act) => {
    const { handlers, session } = fakeSession();
    const media = player();
    const untrack = trackPlayer(media);
    await media.play();
    act(media);
    expect(handlers).toEqual(RELEASED);
    expect(session.playbackState).toBe('none');
    untrack();
  });

  it('lets go of the session on a stop from outside, and when the playing clip leaves the page', async () => {
    const { handlers, session, call } = fakeSession();
    const media = player();
    const untrack = trackPlayer(media);
    await media.play();
    call('stop');
    expect(media.paused).toBe(true);
    expect(handlers).toEqual(RELEASED);
    expect(session.playbackState).toBe('none');

    await media.play();
    expect(session.playbackState).toBe('playing');
    untrack();
    expect(handlers).toEqual(RELEASED);
    expect(session.playbackState).toBe('none');
  });

  it('keeps the session through a pause from outside, without a flicker, and resumes', async () => {
    const { handlers, session, log, call } = fakeSession();
    const media = player();
    const untrack = trackPlayer(media);
    await media.play();
    log.length = 0;
    call('pause');
    expect(media.paused).toBe(true);
    expect(session.playbackState).toBe('paused');
    expect(log.filter((l) => l.endsWith(':null') || l === 'state:none')).toEqual([]);
    call('play');
    expect(media.paused).toBe(false);
    expect(session.playbackState).toBe('playing');
    expect(log.filter((l) => l.endsWith(':null') || l === 'state:none')).toEqual([]);
    expect(Object.values(handlers).every((h) => typeof h === 'function')).toBe(true);
    untrack();
  });

  it.each([
    ['a key', (m: HTMLMediaElement) => m.parentElement!.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowRight', bubbles: true }))],
    ['a pointer', (m: HTMLMediaElement) => m.parentElement!.dispatchEvent(new Event('pointerdown', { bubbles: true }))],
  ])('lets go of the session when the person touches a clip paused from outside with %s', async (_, touch) => {
    const { handlers, session, call } = fakeSession();
    const media = player();
    const untrack = trackPlayer(media);
    await media.play();
    call('pause');
    touch(media);
    expect(handlers).toEqual(RELEASED);
    expect(session.playbackState).toBe('none');
    untrack();
  });

  it('keeps the session after a dictation key pressed on a clip paused from outside', async () => {
    const { handlers, session, call } = fakeSession();
    const media = player();
    const untrack = trackPlayer(media);
    await media.play();
    call('pause');
    media.parentElement!.dispatchEvent(new KeyboardEvent('keydown', { key: 'Alt', bubbles: true }));
    expect(session.playbackState).toBe('paused');
    expect(handlers.play).toBeTypeOf('function');
    untrack();
  });

  it('keeps the session of a playing clip while another player comes and goes, and claims nothing for it', async () => {
    const { handlers, session, setActionHandler } = fakeSession();
    const idle = trackPlayer(player());
    idle();
    expect(setActionHandler).not.toHaveBeenCalled();

    const media = player();
    const untrack = trackPlayer(media);
    await media.play();
    const calls = setActionHandler.mock.calls.length;
    const untrackOther = trackPlayer(player());
    untrackOther();
    expect(setActionHandler.mock.calls.length).toBe(calls);
    expect(handlers.play).toBeTypeOf('function');
    expect(session.playbackState).toBe('playing');
    untrack();
    expect(handlers).toEqual(RELEASED);
  });

  it('keeps going when the browser refuses an action', () => {
    const session = { playbackState: 'none', setActionHandler: (a: string) => { if (a === 'stop') throw new TypeError('no'); } };
    Object.defineProperty(navigator, 'mediaSession', { value: session, configurable: true });
    expect(() => trackPlayer(player())()).not.toThrow();
  });

  it('tells the browser whether a clip plays, for a toggle from outside', async () => {
    const { session, call } = fakeSession();
    const media = player();
    const untrack = trackPlayer(media);
    expect(session.playbackState).toBe('none');
    await media.play();
    expect(session.playbackState).toBe('playing');
    call('pause');
    expect(session.playbackState).toBe('paused');
    untrack();
    expect(session.playbackState).toBe('none');
  });

  it('resumes after a dictation key pressed on the player, but not after any other key', async () => {
    const { call } = fakeSession();
    const media = player();
    const untrack = trackPlayer(media);
    await media.play();
    call('pause');
    media.parentElement!.dispatchEvent(new KeyboardEvent('keydown', { key: 'Alt', bubbles: true }));
    call('play');
    expect(media.paused).toBe(false);
    call('pause');
    media.parentElement!.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowRight', bubbles: true }));
    call('play');
    expect(media.paused).toBe(true);
    untrack();
  });

  it('never starts a clip that was never played', () => {
    const { call } = fakeSession();
    const media = player();
    const untrack = trackPlayer(media);
    call('pause');
    call('play');
    expect(media.play).not.toHaveBeenCalled();
    untrack();
  });
});

describe('one clip at a time', () => {
  it('starting a clip pauses the one that plays', async () => {
    fakeSession();
    const a = player();
    const b = player();
    const untrackA = trackPlayer(a);
    const untrackB = trackPlayer(b);
    await a.play();
    expect(a.paused).toBe(false);
    await b.play();
    expect(b.paused).toBe(false);
    expect(a.paused).toBe(true);
    untrackA();
    untrackB();
  });
});
