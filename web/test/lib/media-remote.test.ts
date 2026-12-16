// SPDX-License-Identifier: Apache-2.0
import { afterEach, describe, expect, it, vi } from 'vitest';
import { trackPlayer } from '../../src/lib/media-remote';

type Handler = MediaSessionActionHandler | null;

/** A player as Chat renders it, whose play and pause work without a media backend. */
function player(): HTMLMediaElement {
  const wrap = document.createElement('void-player');
  const media = document.createElement('video');
  let paused = true;
  Object.defineProperty(media, 'paused', { get: () => paused });
  Object.defineProperty(media, 'ended', { get: () => false });
  media.play = vi.fn(async () => {
    paused = false;
    media.dispatchEvent(new Event('play'));
  });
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
  const session = { playbackState: 'none', setActionHandler: (a: string, h: Handler) => (handlers[a] = h) };
  Object.defineProperty(navigator, 'mediaSession', { value: session, configurable: true });
  return { handlers, session, call: (a: string) => handlers[a]?.({ action: a as MediaSessionAction }) };
}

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

  it('handles commands only while a player is on the page', () => {
    const { handlers } = fakeSession();
    const untrackA = trackPlayer(player());
    const untrackB = trackPlayer(player());
    expect(Object.keys(handlers).sort()).toEqual(['pause', 'play', 'stop']);
    untrackA();
    expect(handlers.play).toBeTypeOf('function');
    untrackB();
    expect(handlers).toEqual({ play: null, pause: null, stop: null });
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
    expect(session.playbackState).toBe('paused');
    await media.play();
    media.dispatchEvent(new Event('playing'));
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
