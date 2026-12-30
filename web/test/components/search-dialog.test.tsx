// SPDX-License-Identifier: Apache-2.0
import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from '@solidjs/web';
import { flush } from 'solid-js';
import type { SearchHit, SearchPage } from '@workfort/sharkfin-client';
import { SearchDialog } from '../../src/components/search-dialog';

const hit = (id: number, over: Partial<SearchHit> = {}): SearchHit => ({
  channelUuid: 'u',
  snippet: `<b>deploy</b> **${id}**`,
  message: { id, seq: id, channel: 'dev', from: 'bob', body: 'x', sentAt: '2026-12-14T10:00:00Z' },
  ...over,
});

let dispose: (() => void) | undefined;
let container: HTMLElement;
const settle = async () => {
  await new Promise((r) => setTimeout(r));
  flush();
};

function show(searchMessages: (...args: any[]) => Promise<SearchPage>) {
  const onView = vi.fn();
  const onClose = vi.fn();
  container = document.createElement('div');
  document.body.append(container);
  dispose = render(() => (
    <SearchDialog
      open
      client={() => ({ searchMessages }) as any}
      channels={[{ name: 'dev', uuid: 'u-dev', displayName: 'Development', public: true, member: true }]}
      dms={[{ channel: 'dm-1', participants: ['alice', 'bob'] } as any]}
      currentUsername="alice"
      onView={onView}
      onClose={onClose}
    />
  ), container);
  flush();
  const button = (text: string) => [...container.querySelectorAll('void-button')].find((b) => b.textContent?.trim() === text);
  const type = (label: string, value: string) => {
    container.querySelector(`void-input[aria-label="${label}"]`)!.dispatchEvent(new CustomEvent('void-input', { detail: { value } }));
    flush();
  };
  const press = async (text: string) => {
    button(text)!.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
    flush();
    await settle();
  };
  return { onView, onClose, button, type, press };
}

describe('SearchDialog', () => {
  afterEach(() => {
    dispose?.();
    dispose = undefined;
    container?.remove();
  });

  it('searches with the filters, and shows snippets as plain text', async () => {
    const search = vi.fn(async () => ({ results: [hit(2), hit(1, { message: { ...hit(1).message, channel: 'dm-1' } })] }));
    const { type, press, button, onView, onClose } = show(search);
    expect(container.querySelector('void-dialog-title')!.textContent).toBe('Search messages');
    await press('Search');
    expect(search).not.toHaveBeenCalled(); // no words yet
    type('Search messages', ' deploy now ');
    type('From', '@bob');
    type('After', '2026-12-01T09:00');
    container.querySelector('void-combobox')!.dispatchEvent(new CustomEvent('void-change', { detail: { value: 'u-dev' } }));
    flush();
    await press('Search');
    expect(search).toHaveBeenCalledWith('deploy now', { channel: 'u-dev', from: 'bob', after: new Date('2026-12-01T09:00'), before: undefined });
    expect([...container.querySelectorAll('.sf-search__snippet')].map((e) => e.innerHTML)).toEqual(['&lt;b&gt;deploy&lt;/b&gt; **2**', '&lt;b&gt;deploy&lt;/b&gt; **1**']);
    expect([...container.querySelectorAll('.sf-search__place')].map((e) => e.textContent)).toEqual(['#dev', 'bob']);
    expect(button('Load older')).toBeUndefined();
    await press('View in channel');
    expect(onView).toHaveBeenCalledWith(expect.objectContaining({ message: expect.objectContaining({ id: 2 }) }));
    expect(onClose).toHaveBeenCalled();
  });

  it('loads older pages of the search that is shown', async () => {
    const search = vi.fn().mockResolvedValueOnce({ results: [hit(2)], nextCursor: 'n' }).mockRejectedValueOnce(new Error('offline')).mockResolvedValueOnce({ results: [hit(1)] });
    const { type, press, button } = show(search);
    type('Search messages', 'deploy');
    await press('Search');
    type('Search messages', 'something else');
    await press('Load older');
    expect(container.textContent).toContain('Could not search messages.');
    expect(container.querySelectorAll('.sf-search__hit')).toHaveLength(1);
    await press('Load older');
    expect(search).toHaveBeenLastCalledWith('deploy', expect.objectContaining({ cursor: 'n' }));
    expect(container.querySelectorAll('.sf-search__hit')).toHaveLength(2);
    expect(container.textContent).not.toContain('Could not search messages.');
    expect(button('Load older')).toBeUndefined();
  });

  it('says when nothing matches, and drops the answer to an earlier search', async () => {
    let answer!: (p: SearchPage) => void;
    const search = vi.fn().mockReturnValueOnce(new Promise<SearchPage>((r) => (answer = r))).mockResolvedValueOnce({ results: [] });
    const { type, press } = show(search);
    type('Search messages', 'first');
    await press('Search');
    expect(container.textContent).toContain('Loading…');
    type('Search messages', 'second');
    await press('Search');
    answer({ results: [hit(1)] });
    await settle();
    expect(container.textContent).toContain('No matching messages.');
    expect(container.querySelectorAll('.sf-search__hit')).toHaveLength(0);
  });
});
