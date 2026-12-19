// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect } from 'vitest';
import {
  parseDeepLink,
  buildMessagePermalink,
  buildCanonicalHistoryUrl,
  parseInAppPermalink,
  formatMessageReference,
  formatReplyReference,
  parseReplyTo,
  formatPastedPermalink,
  buildLoginUrl,
} from '../../src/lib/deeplink';

describe('parseDeepLink', () => {
  it('parses the notification route /chat?channel=<uuid>&message_id=<id>', () => {
    expect(
      parseDeepLink('/chat?channel=7c1e2a9b-0d4f-4a8e-9b1c-2f3e4d5a6b7c&message_id=4669'),
    ).toEqual({ channel: '7c1e2a9b-0d4f-4a8e-9b1c-2f3e4d5a6b7c', messageId: 4669 });
    expect(parseDeepLink({ serviceRoute: '/chat?channel=dm-alice-bob&message_id=12' })).toEqual({
      channel: 'dm-alice-bob',
      messageId: 12,
    });
  });

  it('parses the notification route /chat?channel=<uuid>&seq=<seq>', () => {
    expect(parseDeepLink('/chat?channel=7c1e2a9b-0d4f-4a8e-9b1c-2f3e4d5a6b7c&seq=17')).toEqual({
      channel: '7c1e2a9b-0d4f-4a8e-9b1c-2f3e4d5a6b7c',
      seq: 17,
    });
    expect(parseDeepLink({ serviceRoute: '/chat?channel=dm-alice-bob&seq=3' })).toEqual({
      channel: 'dm-alice-bob',
      seq: 3,
    });
  });

  it('parses /forts/<fort>/chat route with channel and message_id', () => {
    expect(parseDeepLink('/forts/default/chat?channel=%23devops&message_id=42')).toEqual({
      channel: 'devops',
      messageId: 42,
    });
  });

  it('parses Scope workfort:deep-link detail payload fields', () => {
    expect(
      parseDeepLink({
        rawRoute: '/forts/kaz/chat?channel=uuid-sf&message_id=19',
        serviceRoute: '/chat?channel=uuid-sf&message_id=19',
        path: '/chat',
        search: '?channel=uuid-sf&message_id=19',
      }),
    ).toEqual({
      channel: 'uuid-sf',
      messageId: 19,
    });
  });

  it('prefers explicit channel and messageId fields on detail over fallback strings', () => {
    expect(
      parseDeepLink({
        rawRoute: '/forts/kaz/chat?channel=general&message_id=5',
        channel: 'sharkfin',
        messageId: 88,
      }),
    ).toEqual({
      channel: 'sharkfin',
      messageId: 88,
    });
  });

  it('supports /channels/<id> path and #msg-<id> hash fallback', () => {
    expect(parseDeepLink('/channels/uuid-123#msg-77')).toEqual({
      channel: 'uuid-123',
      messageId: 77,
    });
  });

  it('ignores non-channel routes without query params', () => {
    expect(parseDeepLink('/forts/default/chat')).toBeNull();
    expect(parseDeepLink('')).toBeNull();
    expect(parseDeepLink({ message_id: 'not-a-number' })).toBeNull();
  });

  it('parses ?channel=&seq= and /c/<channel>/<seq> routes', () => {
    expect(parseDeepLink('/?channel=general&seq=12')).toEqual({ channel: 'general', seq: 12 });
    expect(parseDeepLink('/forts/default/chat?channel=%23devops&seq=3')).toEqual({ channel: 'devops', seq: 3 });
    expect(parseDeepLink('/c/general/12')).toEqual({ channel: 'general', seq: 12 });
    expect(parseDeepLink('/c/general')).toEqual({ channel: 'general' });
    expect(parseDeepLink('https://chat.example.com/c/dm-alice-bob/5')).toEqual({ channel: 'dm-alice-bob', seq: 5 });
    expect(parseDeepLink('/forts/default/chat/c/sharkfin/99')).toEqual({ channel: 'sharkfin', seq: 99 });
    expect(parseDeepLink('/c/general/0')).toEqual({ channel: 'general' });
    expect(parseDeepLink({ channel: 'general', seq: '8' })).toEqual({ channel: 'general', seq: 8 });
  });

  it('keeps legacy message_id and #msg-<id> links as global ids', () => {
    expect(parseDeepLink('/?channel=general&message_id=4242')).toEqual({ channel: 'general', messageId: 4242 });
    expect(parseDeepLink('/forts/default/chat/sharkfin#msg-91')).toEqual({ channel: 'sharkfin', messageId: 91 });
  });

  it('takes the message reference from one source when detail fields and routes disagree', () => {
    expect(
      parseDeepLink({
        rawRoute: '/forts/kaz/chat?channel=general&seq=5',
        channel: 'sharkfin',
        messageId: 88,
      }),
    ).toEqual({ channel: 'sharkfin', messageId: 88 });
    expect(
      parseDeepLink({
        rawRoute: '/forts/kaz/chat?channel=general&message_id=5',
        search: '?channel=general&seq=6',
      }),
    ).toEqual({ channel: 'general', seq: 6 });
  });

  it('supports Scope /forts/<fort>/chat/<channel> path shorthand', () => {
    expect(parseDeepLink('/forts/default/chat/sharkfin')).toEqual({
      channel: 'sharkfin',
    });
    expect(parseDeepLink('/forts/default/chat/sharkfin#msg-91')).toEqual({
      channel: 'sharkfin',
      messageId: 91,
    });
  });
});

describe('buildCanonicalHistoryUrl and parseInAppPermalink', () => {
  it('builds canonical history URL preserving Scope mount without /chat/<channel>', () => {
    expect(
      buildCanonicalHistoryUrl(
        { channel: 'sharkfin', messageId: 42 },
        { pathname: '/forts/default/chat/general' },
      ),
    ).toBe('/forts/default/chat?channel=sharkfin&message_id=42');

    expect(
      buildCanonicalHistoryUrl({ channel: 'general' }, { pathname: '/ui/' }),
    ).toBe('/ui/?channel=general');
  });

  it('emits seq in canonical history URLs, preferring it over a legacy id', () => {
    expect(
      buildCanonicalHistoryUrl({ channel: 'sharkfin', seq: 7 }, { pathname: '/forts/default/chat/c/general/3' }),
    ).toBe('/forts/default/chat?channel=sharkfin&seq=7');
    expect(
      buildCanonicalHistoryUrl({ channel: 'sharkfin', seq: 7, messageId: 900 }, { pathname: '/c/general/3' }),
    ).toBe('/?channel=sharkfin&seq=7');
  });

  it('parses seq permalinks (query and /c/<channel>/<seq> paths)', () => {
    const loc = { origin: 'https://chat.example.com', pathname: '/forts/main/chat' };
    expect(parseInAppPermalink('?channel=sharkfin&seq=42', loc)).toEqual({ channel: 'sharkfin', seq: 42 });
    expect(parseInAppPermalink('https://chat.example.com/c/sharkfin/42', loc)).toEqual({ channel: 'sharkfin', seq: 42 });
    expect(parseInAppPermalink('/forts/main/chat/c/sharkfin/42', loc)).toEqual({ channel: 'sharkfin', seq: 42 });
    expect(parseInAppPermalink('https://evil.example.com/c/sharkfin/42', loc)).toBeNull();
  });

  it('parses same-origin and relative Sharkfin/Scope permalinks while rejecting external or unrelated URLs', () => {
    const loc = { origin: 'https://chat.example.com', pathname: '/forts/main/chat' };
    expect(
      parseInAppPermalink('https://chat.example.com/forts/main/chat?channel=sharkfin&message_id=42', loc),
    ).toEqual({ channel: 'sharkfin', messageId: 42 });
    expect(parseInAppPermalink('?channel=sharkfin&message_id=42', loc)).toEqual({
      channel: 'sharkfin',
      messageId: 42,
    });
    expect(parseInAppPermalink('/channels/sharkfin#msg-77', loc)).toEqual({
      channel: 'sharkfin',
      messageId: 77,
    });
    expect(parseInAppPermalink('https://evil.example.com/?channel=sharkfin&message_id=42', loc)).toBeNull();
    expect(parseInAppPermalink('https://chat.example.com/forts/main/nexus', loc)).toBeNull();
  });
});

describe('buildMessagePermalink', () => {
  it('builds a deep-link permalink with channel and seq', () => {
    expect(
      buildMessagePermalink('sharkfin', { seq: 42, id: 9001 }, {
        origin: 'https://chat.example.com',
        pathname: '/ui/',
      }),
    ).toBe('https://chat.example.com/ui/?channel=sharkfin&seq=42');

    expect(
      buildMessagePermalink('dm_alice_bob', { seq: 9 }, {
        origin: 'https://chat.example.com',
        pathname: '/channels/dm_alice_bob',
      }),
    ).toBe('https://chat.example.com/?channel=dm_alice_bob&seq=9');

    expect(
      buildMessagePermalink('sharkfin', { seq: 42 }, {
        origin: 'https://chat.example.com',
        pathname: '/forts/main/chat/general',
      }),
    ).toBe('https://chat.example.com/forts/main/chat?channel=sharkfin&seq=42');

    expect(
      buildMessagePermalink('sharkfin', { seq: 42 }, {
        origin: 'https://chat.example.com',
        pathname: '/forts/main/chat/c/general/7',
      }),
    ).toBe('https://chat.example.com/forts/main/chat?channel=sharkfin&seq=42');

    expect(
      buildMessagePermalink('sharkfin', { seq: 42 }, {
        origin: 'https://chat.example.com',
        pathname: '/c/general/7',
      }),
    ).toBe('https://chat.example.com/?channel=sharkfin&seq=42');
  });

  it('falls back to the legacy message_id when the message has no seq', () => {
    expect(
      buildMessagePermalink('sharkfin', { id: 42 }, { origin: 'https://chat.example.com', pathname: '/ui/' }),
    ).toBe('https://chat.example.com/ui/?channel=sharkfin&message_id=42');
    expect(
      buildMessagePermalink('sharkfin', { seq: 0, id: 42 }, { origin: 'https://chat.example.com', pathname: '/' }),
    ).toBe('https://chat.example.com/?channel=sharkfin&message_id=42');
  });
});

describe('formatMessageReference and formatPastedPermalink', () => {
  it('formats #channel#seq references, falling back to the global id', () => {
    expect(formatMessageReference('sharkfin', { seq: 42, id: 9001 })).toBe('#sharkfin#42');
    expect(formatMessageReference('sharkfin', { id: 9001 })).toBe('#sharkfin#9001');
    expect(formatMessageReference('sharkfin', {})).toBe('#sharkfin');
    expect(formatReplyReference('agent-infrastructure-antigravity', 'human-needed', { seq: 2483, id: 1 })).toBe(
      '@agent-infrastructure-antigravity #human-needed#2483',
    );
    expect(formatReplyReference('@alice', 'general', { seq: 10 })).toBe('@alice #general#10');
    expect(formatReplyReference('', 'general', { id: 10 })).toBe('#general#10');
  });

  it('converts local seq permalinks to short references', () => {
    const loc = { origin: 'https://chat.example.com', pathname: '/forts/comms/chat' };
    expect(
      formatPastedPermalink('https://chat.example.com/?channel=sharkfin&seq=2469', loc),
    ).toBe('#sharkfin#2469');
    expect(
      formatPastedPermalink('  https://chat.example.com/forts/comms/chat?channel=general&seq=12  ', loc),
    ).toBe('#general#12');
    expect(formatPastedPermalink('https://chat.example.com/c/general/12', loc)).toBe('#general#12');
    expect(formatPastedPermalink('https://chat.example.com/forts/comms/chat/c/general/12', loc)).toBe('#general#12');
    expect(
      formatPastedPermalink('https://chat.example.com/channels/sharkfin', loc),
    ).toBe('#sharkfin');
    // Legacy global-id permalinks are not valid #channel#seq references: keep the link.
    expect(
      formatPastedPermalink('https://chat.example.com/?channel=sharkfin&message_id=2469', loc),
    ).toBeNull();
    expect(
      formatPastedPermalink('https://external.example.com/?channel=sharkfin&seq=42', loc),
    ).toBeNull();
    expect(
      formatPastedPermalink('see https://chat.example.com/?channel=sharkfin&seq=42', loc),
    ).toBeNull();
    expect(formatPastedPermalink('not a link', loc)).toBeNull();
  });
});

describe('buildLoginUrl', () => {
  it('preserves path, query params, and hash across SSO login redirects', () => {
    expect(
      buildLoginUrl({
        pathname: '/ui/',
        search: '?channel=sharkfin&message_id=42',
        hash: '',
      }),
    ).toBe('/auth/login?return_to=%2Fui%2F%3Fchannel%3Dsharkfin%26message_id%3D42');

    expect(
      buildLoginUrl({
        pathname: '//evil.example.com',
        search: '',
        hash: '',
      }),
    ).toBe('/auth/login?return_to=%2F');
  });
});

describe('reply_to routing', () => {
  it('parseReplyTo reads valid, deduplicated targets from metadata (string or object)', () => {
    expect(parseReplyTo(undefined)).toEqual([]);
    expect(parseReplyTo('')).toEqual([]);
    expect(parseReplyTo('not json')).toEqual([]);
    expect(parseReplyTo('{"reply_to":"flow"}')).toEqual([]);
    expect(parseReplyTo('{"reply_to":["@flow"," kazw","FLOW","bad target","a\\nb",3,"@"]}')).toEqual([
      'flow',
      'kazw',
    ]);
    expect(parseReplyTo({ reply_to: ['sharkfin', '@kazw'] })).toEqual(['sharkfin', 'kazw']);
    const many = Array.from({ length: 12 }, (_, i) => `u${i}`);
    expect(parseReplyTo({ reply_to: many })).toHaveLength(10);
  });

  it('formatReplyReference mentions reply_to targets instead of the sender', () => {
    expect(formatReplyReference('alice', 'general', { seq: 7 }, ['flow', 'kazw'])).toBe('@flow @kazw #general#7');
    expect(formatReplyReference('alice', 'general', { seq: 7 }, [])).toBe('@alice #general#7');
    expect(formatReplyReference('alice', 'general', { seq: 7 }, ['bad target'])).toBe('@alice #general#7');
    expect(formatReplyReference('alice', 'general', { seq: 7 })).toBe('@alice #general#7');
  });
});
