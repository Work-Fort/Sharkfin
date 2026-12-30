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

  it('gives the Stats page a path of its own, standalone and in Scope', () => {
    expect(navUrl({ view: 'stats' }, at('/?channel=x&seq=2'))).toBe('/stats');
    expect(navUrl({ view: 'stats' }, at('/ui/?channel=x'))).toBe('/ui/?view=stats');
    expect(navUrl({ view: 'stats' }, at('/forts/home/chat?tab=1&channel=x'))).toBe('/forts/home/chat/stats?tab=1');
    expect(navUrl({ view: 'channel', channel: 'ch' }, at('/stats'))).toBe('/?channel=ch');
    expect(navUrl({ view: 'channel', channel: 'ch' }, at('/forts/home/chat/stats'))).toBe('/forts/home/chat?channel=ch');
    for (const url of ['/stats', '/stats/', '/ui/?view=stats', '/forts/home/chat/stats', '/forts/home/chat?view=stats']) {
      expect(navEntryFromUrl(at(url)), url).toEqual({ view: 'stats' });
    }
    // A channel named "stats" keeps its own links.
    for (const url of ['/c/stats', '/channels/stats', '/?channel=stats', '/stats?channel=stats']) {
      expect(navEntryFromUrl(at(url)), url).toEqual({ view: 'channel', channel: 'stats' });
    }
    expect(navEntryFromState({ [NAV_STATE_KEY]: { view: 'stats' } })).toEqual({ view: 'stats' });
  });

  it('gives Decisions a path of its own, standalone and in Scope', () => {
    expect(navUrl({ view: 'decisions' }, at('/?channel=x&seq=2'))).toBe('/chat/decisions');
    expect(navUrl({ view: 'decisions' }, at('/ui/?channel=x'))).toBe('/ui/?view=decisions');
    expect(navUrl({ view: 'decisions' }, at('/forts/home/chat?tab=1&channel=x'))).toBe('/forts/home/chat/decisions?tab=1');
    for (const url of ['/chat/decisions', '/?view=decisions', '/forts/home/chat/decisions']) {
      expect(navEntryFromUrl(at(url)), url).toEqual({ view: 'decisions' });
    }
    for (const url of ['/c/decisions', '/?channel=decisions']) {
      expect(navEntryFromUrl(at(url)), url).toEqual({ view: 'channel', channel: 'decisions' });
    }
    expect(navEntryFromState({ [NAV_STATE_KEY]: { view: 'decisions' } })).toEqual({ view: 'decisions' });
  });

  it('gives the Storage page a path of its own, standalone and in Scope', () => {
    expect(navUrl({ view: 'storage' }, at('/?channel=x&seq=2'))).toBe('/chat/storage');
    expect(navUrl({ view: 'storage' }, at('/ui/?channel=x'))).toBe('/ui/?view=storage');
    expect(navUrl({ view: 'storage' }, at('/forts/home/chat?tab=1&channel=x'))).toBe('/forts/home/chat/storage?tab=1');
    expect(navUrl({ view: 'channel', channel: 'ch' }, at('/chat/storage'))).toBe('/?channel=ch');
    for (const url of ['/chat/storage', '/chat/storage/', '/ui/?view=storage', '/forts/home/chat/storage']) {
      expect(navEntryFromUrl(at(url)), url).toEqual({ view: 'storage' });
    }
    for (const url of ['/c/storage', '/channels/storage', '/?channel=storage', '/chat/storage?channel=storage']) {
      expect(navEntryFromUrl(at(url)), url).toEqual({ view: 'channel', channel: 'storage' });
    }
    expect(navEntryFromState({ [NAV_STATE_KEY]: { view: 'storage' } })).toEqual({ view: 'storage' });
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
