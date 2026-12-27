// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect } from 'vitest';
import type { Attachment, Message } from '@workfort/sharkfin-client';
import { withAttachmentUrls } from '../../src/lib/attachments';

const attachment = (id: string): Attachment => ({
  id,
  filename: `${id}.png`,
  contentType: 'image/png',
  sizeBytes: 10,
  inline: true,
  url: `http://h/media/${id}?n=0`,
  urlExpiresAt: '2026-01-01T00:00:00Z',
});
const message = (id: number, ...attachments: Attachment[]): Message => ({
  id,
  from: 'bob',
  body: '',
  sentAt: '2026-01-01T00:00:00Z',
  attachments,
});

describe('withAttachmentUrls', () => {
  it('changes only the attachment with a fresh link: the others on its message stay the same objects', () => {
    const [a, b, c] = [attachment('a'), attachment('b'), attachment('c')];
    const other = message(2, c);
    const fresh = { url: 'http://h/media/a?n=1', urlExpiresAt: '2026-01-01T01:00:00Z' };
    const next = withAttachmentUrls([message(1, a, b), other], { a: fresh });
    expect(next[0]!.attachments![0]).toEqual({ ...a, ...fresh });
    expect(next[0]!.attachments![1]).toBe(b);
    expect(next[1]).toBe(other);
  });

  it('returns the same list when no link differs', () => {
    const a = attachment('a');
    const list = [message(1, a)];
    expect(withAttachmentUrls(list, { a: { url: a.url!, urlExpiresAt: a.urlExpiresAt! } })).toBe(list);
  });
});
