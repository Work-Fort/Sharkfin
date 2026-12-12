// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect } from 'vitest';
import { parseDeepLink, buildMessagePermalink, buildLoginUrl } from '../../src/lib/deeplink';

describe('parseDeepLink', () => {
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
});

describe('buildMessagePermalink', () => {
  it('builds a deep-link permalink with channel and message_id', () => {
    expect(
      buildMessagePermalink('sharkfin', 42, {
        origin: 'https://chat.example.com',
        pathname: '/ui/',
      }),
    ).toBe('https://chat.example.com/ui/?channel=sharkfin&message_id=42');

    expect(
      buildMessagePermalink('dm_alice_bob', 9, {
        origin: 'https://chat.example.com',
        pathname: '/channels/dm_alice_bob',
      }),
    ).toBe('https://chat.example.com/?channel=dm_alice_bob&message_id=9');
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
