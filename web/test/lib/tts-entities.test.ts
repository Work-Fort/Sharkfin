// SPDX-License-Identifier: Apache-2.0
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { formatMessageForSpeech } from '../../src/lib/tts';
import { requestEntity, resetEntityCache } from '../../src/stores/entities';

const WI = 'wi_04063536';
const DOC = 'doc_5022e24a7566f03c';
const UNCACHED = 'wi_deadbeef';

describe('formatMessageForSpeech with entity titles', () => {
  let resolve: ReturnType<typeof vi.fn>;
  beforeEach(async () => {
    resetEntityCache();
    resolve = vi.fn(async (ids: string[]) =>
      Object.fromEntries(
        ids
          .filter((id) => id !== UNCACHED)
          .map((id) => [id, { id, kind: 'work_item', title: id === WI ? 'Entity pills' : 'Naming doc', route: `/x/${id}` }]),
      ),
    );
    window.__WORKFORT_ENTITIES__ = { resolve, navigate: vi.fn() };
    requestEntity(WI, '');
    requestEntity(DOC, '');
    await new Promise((r) => setTimeout(r, 60));
    resolve.mockClear();
  });
  afterEach(() => {
    delete window.__WORKFORT_ENTITIES__;
    resetEntityCache();
  });

  it('speaks cached titles for bare and single-token code IDs without fetching', async () => {
    expect(formatMessageForSpeech(`Shipped ${WI}, see \`${DOC}\`.`)).toBe('Shipped Entity pills, see Naming doc.');
    await new Promise((r) => setTimeout(r, 60));
    expect(resolve).not.toHaveBeenCalled();
  });

  it('leaves uncached IDs, multi-token code and fenced code alone', async () => {
    // As before: the formatter drops underscores from IDs it has no title for.
    expect(formatMessageForSpeech(`${UNCACHED} \`flow items get ${WI}\``)).toBe('wideadbeef flow items get wi04063536');
    expect(formatMessageForSpeech('```\n' + WI + '\n```')).toBe('code block');
    await new Promise((r) => setTimeout(r, 60));
    expect(resolve).not.toHaveBeenCalled();
  });
});
