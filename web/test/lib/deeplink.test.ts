// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect } from 'vitest';
import { parseDeepLink } from '../../src/lib/deeplink';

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
