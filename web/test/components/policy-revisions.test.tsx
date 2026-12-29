import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createSignal } from 'solid-js';
import { render } from '@solidjs/web';
import type { PolicyRevision } from '@workfort/sharkfin-client';
import { createMockClient, flushPromises } from '../helpers';

let client: any;
vi.mock('../../src/client', () => ({ getClient: () => client, getApiBaseUrl: () => '' }));

import { PolicyRevisions } from '../../src/components/policy-revisions';

const revision = (n: number, note = ''): PolicyRevision => ({ revision: n, createdBy: 'kim', note, createdAt: '2026-12-28T10:00:00Z' });
let dispose: (() => void) | undefined;
let loaded: (n: number) => void;

async function show() {
  const el = document.createElement('div');
  dispose = render(() => {
    const [loads, setLoads] = createSignal(1);
    loaded = setLoads;
    return <PolicyRevisions policyLoads={loads()} />;
  }, el);
  await flushPromises();
  return el;
}
const rows = (el: Element) => [...el.querySelectorAll('[data-policy-revision]')];
const numbers = (el: Element) => rows(el).map((r) => Number(r.getAttribute('data-policy-revision')));
async function toggle(row: Element, open: boolean) {
  row.querySelector('void-collapsible')!.dispatchEvent(new CustomEvent(open ? 'void-open' : 'void-close', { detail: { reason: 'trigger' } }));
  await flushPromises();
}
const trigger = (row: Element) => row.querySelector('void-collapsible-trigger')!;

beforeEach(() => {
  client = Object.assign(createMockClient(), {
    listPolicyRevisions: vi.fn(async ({ before }: { before?: number }) =>
      before ? { revisions: [revision(1)] } : { revisions: [revision(3, 'add ops'), revision(2)], nextBefore: 2 },
    ),
    policyRevisionText: vi.fn(async (n: number) => (n === 3 ? '{"groups":{"ops":["kim"]}}' : '{\n  // by hand\n}')),
  });
});
afterEach(() => dispose?.());

describe('PolicyRevisions', () => {
  it('lists the revisions, and older ones on request', async () => {
    const el = await show();
    expect(numbers(el)).toEqual([3, 2]);
    expect(rows(el)[0]!.textContent).toMatch(/^Revision 3 · kim · .+add ops/);
    const more = [...el.querySelectorAll('void-button')].find((b) => b.textContent === 'Show more')!;
    more.dispatchEvent(new CustomEvent('void-click'));
    await flushPromises();
    expect(client.listPolicyRevisions).toHaveBeenLastCalledWith({ before: 2, limit: 20 });
    expect(numbers(el)).toEqual([3, 2, 1]);
    expect(el.querySelector('void-button')).toBeNull();
  });

  it('reads the policy of a revision when it is first shown', async () => {
    const el = await show();
    const [newest, older] = rows(el);
    expect(client.policyRevisionText).not.toHaveBeenCalled();
    expect(trigger(newest!).textContent).toBe('Show policy');
    await toggle(newest!, true);
    expect(trigger(newest!).textContent).toBe('Hide policy');
    expect(newest!.querySelector('code')!.textContent).toBe('{\n  "groups": {\n    "ops": [\n      "kim"\n    ]\n  }\n}');
    await toggle(newest!, false);
    expect(trigger(newest!).textContent).toBe('Show policy');
    await toggle(newest!, true);
    expect(client.policyRevisionText).toHaveBeenCalledTimes(1);
    // Comments and layout stay as they were written.
    await toggle(older!, true);
    expect(older!.querySelector('code')!.textContent).toBe('{\n  // by hand\n}');
  });

  it('says when a policy could not be read, and tries again when it is shown again', async () => {
    client.policyRevisionText.mockRejectedValueOnce(new Error('offline'));
    const el = await show();
    const row = rows(el)[0]!;
    await toggle(row, true);
    expect(row.querySelector('void-alert')!.textContent).toBe('Could not load policy revisions.');
    await toggle(row, false);
    await toggle(row, true);
    expect(row.querySelector('void-alert')).toBeNull();
    expect(row.querySelector('code')).toBeTruthy();
  });

  it('loads again when the policy was loaded again, and keeps what is open', async () => {
    const el = await show();
    await toggle(rows(el)[1]!, true);
    client.listPolicyRevisions.mockResolvedValue({ revisions: [revision(4), revision(3), revision(2)] });
    loaded(2);
    await flushPromises();
    expect(numbers(el)).toEqual([4, 3, 2]);
    expect(trigger(rows(el)[2]!).textContent).toBe('Hide policy');
  });

  it('says while it loads, that there are none, and that loading failed', async () => {
    let answer!: (page: { revisions: PolicyRevision[] }) => void;
    client.listPolicyRevisions.mockReturnValueOnce(new Promise((resolve) => (answer = resolve)));
    const el = await show();
    expect(el.textContent).toContain('Loading revisions…');
    answer({ revisions: [] });
    await flushPromises();
    expect(el.textContent).toContain('No saved revisions yet.');
    expect(el.textContent).not.toContain('Loading revisions…');
    client.listPolicyRevisions.mockRejectedValue(new Error('offline'));
    loaded(3);
    await flushPromises();
    expect(el.querySelector('void-alert')!.textContent).toBe('Could not load policy revisions.');
  });
});
