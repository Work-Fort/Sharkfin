// SPDX-License-Identifier: Apache-2.0
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { render } from '@solidjs/web';
import { createMockClient, flushPromises } from '../helpers';

let mockClient: ReturnType<typeof createMockClient>;
vi.mock('../../src/client', () => ({ getClient: () => mockClient, getApiBaseUrl: () => '' }));

import { SettingsDialog } from '../../src/components/settings-dialog';
import { autoAwayLabel } from '../../src/lib/auto-away';

describe('AutoAwaySettingsAndForegroundActivitySignal: settings', () => {
  const originalFetch = globalThis.fetch;
  let role: string;
  /** As the server stores it; like the server, answers leave out what is 0 or false. */
  let policy: { default_timeout_seconds?: number; locked?: boolean };
  let preference: number | undefined;
  let refuse: string;
  let puts: Array<[string, unknown]>;
  let dispose: (() => void) | undefined;
  let el: HTMLElement;

  beforeEach(() => {
    mockClient = createMockClient();
    (mockClient as any).getSettings = vi.fn().mockResolvedValue({});
    [role, policy, preference, refuse, puts] = ['user', { default_timeout_seconds: 300 }, undefined, '', []];
    globalThis.fetch = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const reply = (d: unknown) => new Response(JSON.stringify(d), { status: 200 });
      if (url === '/api/v1/auth/session') return reply({ identity: { username: 'me', role } });
      if (!url.endsWith('auto-away') && !url.endsWith('auto-away-policy')) return reply({});
      if (init?.method === 'PUT') {
        if (refuse) return new Response(refuse, { status: 403 });
        const body = JSON.parse(String(init.body));
        puts.push([url, body]);
        if (url.endsWith('policy')) policy = { default_timeout_seconds: body.default_timeout_seconds || undefined, locked: body.locked || undefined };
        else preference = body.timeout_seconds;
      }
      if (url.endsWith('policy')) return reply(policy);
      const effective = policy.locked || preference === undefined ? policy.default_timeout_seconds : preference;
      return reply({ policy, preference: { timeout_seconds: preference }, effective_timeout_seconds: effective || undefined });
    }) as typeof fetch;
  });
  afterEach(() => {
    dispose?.();
    globalThis.fetch = originalFetch;
  });

  async function open(canAdminister = false) {
    el = document.createElement('div');
    dispose = render(() => <SettingsDialog open={true} canAdminister={canAdminister} channels={[]} onClose={() => {}} />, el);
    await flushPromises();
    await flushPromises();
  }
  const row = () => el.querySelector('[data-testid="mark-me-away"]')!;
  const server = () => el.querySelector('[data-testid="auto-away-policy"]');
  const change = async (target: Element, detail: object) => {
    target.dispatchEvent(new CustomEvent('void-change', { bubbles: true, detail }));
    await flushPromises();
    await flushPromises();
  };
  const tab = (value: string) => change(el.querySelector('void-tabs')!, { value });
  const chosen = (within: Element) => within.querySelector('select')!.value;

  it('labels every time', () => {
    expect([300, 60, 3600, 7200, 2700, 90, 0].map(autoAwayLabel)).toEqual([
      'After 5 minutes', 'After 1 minute', 'After 1 hour', 'After 2 hours', 'After 45 minutes', 'After 90 seconds', 'Never',
    ]);
  });

  it('a user chooses a preset, their own minutes, and never', async () => {
    await open();
    expect(row().textContent).toContain('Counts from the last time you used Sharkfin.');
    expect(Array.from(row().querySelectorAll('option'), (o) => o.textContent)).toEqual([
      'After 5 minutes', 'After 10 minutes', 'After 15 minutes', 'After 30 minutes', 'After 1 hour', 'Custom…', 'Never',
    ]);
    expect(chosen(row())).toBe('300');
    const select = () => row().querySelector('void-select')!;
    await change(select(), { value: '900' });
    expect(chosen(row())).toBe('900');
    await change(select(), { value: 'custom' });
    expect(puts).toHaveLength(1); // nothing is saved until there is a number
    await change(row().querySelector('void-number-input')!, { value: 100_000 });
    expect(chosen(row())).toBe('custom');
    await change(select(), { value: '0' });
    expect(chosen(row())).toBe('0');
    expect(row().querySelector('void-number-input')).toBeNull();
    expect(puts).toEqual([900, 6_000_000, 0].map((s) => ['/api/v1/me/auto-away', { timeout_seconds: s }]));
  });

  it.each(['user', 'admin', 'super_admin'])('shows the locked time read-only to a %s', async (who) => {
    role = who;
    policy = { default_timeout_seconds: 1800, locked: true };
    preference = 300;
    await open(who !== 'user');
    expect(row().querySelector('void-select, select')).toBeNull();
    expect(row().querySelector('svg')).not.toBeNull();
    expect(row().textContent).toContain('After 30 minutes');
    expect(row().textContent).toContain("Set by your Fort's admin.");
  });

  it('a refused change says why and shows what applies now', async () => {
    await open();
    refuse = 'the auto-away timeout is locked by an admin';
    policy = { default_timeout_seconds: 600, locked: true };
    await change(row().querySelector('void-select')!, { value: '900' });
    expect(row().textContent).toContain(refuse);
    expect(row().textContent).toContain('After 10 minutes');
    expect(row().querySelector('select')).toBeNull();
  });

  it('an admin without other rights sets the policy, and Preferences follows at once', async () => {
    role = 'admin';
    await open();
    expect(Array.from(el.querySelectorAll('void-tabs-trigger'), (t) => t.textContent)).toEqual([
      'Preferences', 'Notifications', 'Groups', 'Handles', 'Webhooks', 'Server',
    ]);
    await tab('general');
    expect(server()!.textContent).toContain('Counts from the last time someone used Sharkfin.');
    expect(server()!.textContent).toContain('When this is off, everyone uses the time above.');
    expect(el.textContent).not.toContain('Runtime Overrides');
    expect(el.querySelector('void-dialog-actions')!.textContent).toBe('Close');
    expect((mockClient as any).getSettings).not.toHaveBeenCalled();
    await change(server()!.querySelector('void-select')!, { value: '3600' });
    await change(server()!.querySelector('void-switch')!, { checked: false });
    expect(puts.map(([, body]) => body)).toEqual([
      { default_timeout_seconds: 3600, locked: false },
      { default_timeout_seconds: 3600, locked: true },
    ]);
    await tab('preferences');
    expect(row().textContent).toContain('After 1 hour');
    expect(row().textContent).toContain("Set by your Fort's admin.");
  });

  it('a user has no Server tab, and an administrator keeps the other server settings', async () => {
    await open();
    expect(el.querySelector('void-tabs-trigger[value="general"]')).toBeNull();
    dispose!();
    role = 'super_admin';
    await open(true);
    await tab('general');
    expect(server()).not.toBeNull();
    expect(el.textContent).toContain('Runtime Overrides');
  });
});
