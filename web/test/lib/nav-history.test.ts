// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, afterEach } from 'vitest';
import {
  NAV_STATE_KEY,
  isOwnNavPath,
  navEntryFromState,
  navEntryFromUrl,
  navUrl,
  writeNavEntry,
} from '../../src/lib/nav-history';

const at = (url: string) => {
  const u = new URL(url, 'http://host.test');
  return { pathname: u.pathname, search: u.search, hash: u.hash };
};

describe('nav-history (#sharkfin#1684)', () => {
  afterEach(() => window.history.replaceState(null, '', '/'));

  it('builds standalone URLs with the message, and Scope URLs without it', () => {
    expect(navUrl({ view: 'channel', channel: 'ch', seq: 3 }, at('/?channel=x'))).toBe('/?channel=ch&seq=3');
    expect(navUrl({ view: 'channel', channel: 'ch', messageId: 9 }, at('/ui/'))).toBe('/ui/?channel=ch&message_id=9');
    expect(navUrl({ view: 'feed' }, at('/c/ch/3'))).toBe('/?view=feed');
    expect(navUrl({ view: 'channel', channel: 'ch', seq: 3 }, at('/forts/home/chat/c/x/1?tab=1&seq=1#msg-4'))).toBe(
      '/forts/home/chat?tab=1&channel=ch',
    );
    expect(navUrl({ view: 'feed' }, at('/forts/home/chat?channel=x'))).toBe('/forts/home/chat?view=feed');
  });

  it('reads entries from state and URLs', () => {
    expect(navEntryFromState({ other: 1, [NAV_STATE_KEY]: { view: 'channel', channel: 'ch', seq: 2 } })).toEqual({
      view: 'channel',
      channel: 'ch',
      seq: 2,
    });
    expect(navEntryFromState({ [NAV_STATE_KEY]: { view: 'channel', channel: '' } })).toBeNull();
    expect(navEntryFromState(null)).toBeNull();
    expect(navEntryFromUrl(at('/?view=feed'))).toEqual({ view: 'feed' });
    expect(navEntryFromUrl(at('/forts/home/chat?channel=ch&seq=4'))).toEqual({ view: 'channel', channel: 'ch', seq: 4 });
    expect(navEntryFromUrl(at('/forts/home/chat'))).toBeNull();
  });

  it("pushes keeping the host's state, and never pushes a duplicate", () => {
    window.history.replaceState({ scope: 'k' }, '', '/forts/home/chat?channel=a');
    const start = window.history.length;
    writeNavEntry({ view: 'channel', channel: 'b', seq: 5 }, 'push');
    expect(window.location.search).toBe('?channel=b');
    expect(window.history.state).toEqual({ scope: 'k', [NAV_STATE_KEY]: { view: 'channel', channel: 'b', seq: 5 } });
    expect(window.history.length).toBe(start + 1);
    writeNavEntry({ view: 'channel', channel: 'b', seq: 5 }, 'push');
    expect(window.history.length).toBe(start + 1);
  });

  it('knows which paths belong to the mount', () => {
    expect(isOwnNavPath('/forts/home/chat', '/forts/home/chat')).toBe(true);
    expect(isOwnNavPath('/forts/home/files', '/forts/home/chat')).toBe(false);
    expect(isOwnNavPath('/forts/other/chat', '/forts/home/chat')).toBe(false);
    expect(isOwnNavPath('/ui/', null)).toBe(true);
    expect(isOwnNavPath('/', null)).toBe(true);
    expect(isOwnNavPath('/forts/home/chat', null)).toBe(false);
  });
});
