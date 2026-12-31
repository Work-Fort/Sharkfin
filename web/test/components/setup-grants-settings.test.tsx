import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { render } from '@solidjs/web';
import { SharkfinClient, type Channel } from '@workfort/sharkfin-client';
import { createMockClient, flushPromises } from '../helpers';
import { ARCHIVE, CREATE, OPS, PREVIEW, SetupGrantsServer } from '../setup-grants-server';

let client: any;
vi.mock('../../src/client', () => ({ getClient: () => client, getApiBaseUrl: () => '' }));

import { SettingsDialog } from '../../src/components/settings-dialog';
import { SetupGrantsSettings } from '../../src/components/setup-grants-settings';

const FLOW = 'service-flow';
let server: SetupGrantsServer;
let disposers: (() => void)[] = [];

beforeEach(() => {
  server = new SetupGrantsServer();
  const real = new SharkfinClient('ws://host/ws', {
    fetch: (async (url: string, init?: RequestInit) => {
      const { status, body } = server.answer(url, init?.body ? JSON.parse(init.body as string) : undefined);
      return new Response(JSON.stringify(body), { status });
    }) as unknown as typeof fetch,
  });
  client = createMockClient();
  for (const call of ['setupGrantRules', 'enableSetupGrants', 'disableSetupGrants', 'setupGrants', 'revokeSetupGrant', 'bulkRevokeSetupGrants'] as const) {
    client[call] = vi.fn((real[call] as any).bind(real));
  }
  client.getSettings = vi.fn().mockResolvedValue({});
  vi.stubGlobal('fetch', vi.fn(async () => new Response('{}')));
});
afterEach(() => {
  for (const dispose of disposers) dispose();
  disposers = [];
  vi.unstubAllGlobals();
});

async function settle() {
  for (let i = 0; i < 5; i++) await flushPromises();
}
async function mount(what: () => any) {
  const el = document.createElement('div');
  disposers.push(render(what, el));
  await settle();
  return el;
}
const channels = [{ name: 'a', public: true, member: true, team: { id: 'tm_1', slug: 'design', name: 'Design Guild' } }] as Channel[];
const show = (services = [FLOW]) => mount(() => <SetupGrantsSettings services={services} channels={channels} />);
async function send(target: Element | null | undefined, event: string, detail?: object) {
  target!.dispatchEvent(new CustomEvent(event, { bubbles: true, detail }));
  await settle();
}
const button = (el: Element, label: string) =>
  [...el.querySelectorAll('void-button')].find((b) => (b.getAttribute('aria-label') ?? b.textContent!.trim()) === label);
const click = (el: Element, label: string) => send(button(el, label), 'void-click');
const isDisabled = (b: any) => b.hasAttribute('disabled') || b.disabled === true;
const dialog = (el: Element) => el.querySelector('.sf-settings-confirm')!;
const badge = (el: Element, op: string) => el.querySelector(`[data-setup-rule="${op}"] void-badge`)!.textContent;
const listed = (el: Element) =>
  [...el.querySelectorAll('[data-setup-grant]')].map((r) => `${r.getAttribute('data-setup-grant')!.split('_').slice(1).join('_')} ${r.querySelector('void-badge')!.textContent}`);

describe('SettingsSetupGrantsOptionAFlow', () => {
  it('turns a rule on and off, and issued grants stay until they are revoked', async () => {
    const el = await show();
    expect(OPS.map((op) => badge(el, op))).toEqual(['Off', 'Off', 'Off']);
    expect(el.textContent).toContain('No automatic setup grants have been issued.');
    expect(el.textContent).not.toContain('Cutoff');
    expect(isDisabled(button(el, 'Revoke all'))).toBe(true);

    await click(el, 'Turn on: Channel create');
    expect(server.changes[0]).toMatchObject({ path: 'rules/enable', body: { service_principal: FLOW, operations: [CREATE], base_revision: '0' } });
    expect(OPS.map((op) => badge(el, op))).toEqual(['Off', 'Active', 'Off']);
    expect(el.querySelector(`[data-setup-rule="${CREATE}"]`)!.textContent).toContain('Cutoff 1200 · overseer · ');

    server.issue(FLOW, CREATE, 'tm_1');
    server.issue(FLOW, CREATE, 'tm_2');
    server.issue(FLOW, CREATE, 'tm_3');
    client._emit('reconnect');
    await settle();
    await click(el, 'Turn off: Channel create');
    expect(badge(el, CREATE)).toBe('Off');
    expect(listed(el)).toEqual(['create tm_1 Active', 'create tm_2 Active', 'create tm_3 Active']);

    await click(el, `Revoke: ${FLOW} · Channel create · Design Guild`);
    expect(server.active()).toHaveLength(3);
    expect(dialog(el).textContent).toContain(`${FLOW} · Channel create · Design Guild`);
    await send([...dialog(el).querySelectorAll('void-button')].at(-1), 'void-click');
    expect(listed(el)).toEqual(['create tm_1 Revoked', 'create tm_2 Active', 'create tm_3 Active']);

    await click(el, 'Revoke all');
    expect(dialog(el).textContent).toContain('Revoke matching automatic grants?');
    expect(dialog(el).textContent).toContain(
      'Manual grants are not affected. Turn the rule off first if you also want to stop grants for new teams.',
    );
    await send([...dialog(el).querySelectorAll('void-button')].at(-1), 'void-click');
    expect(server.changes.at(-1)).toEqual({ path: 'grants/bulk-revoke', body: { service_principal: FLOW, operations: OPS, all_teams: true } });
    expect(listed(el)).toEqual(['create tm_1 Revoked', 'create tm_2 Revoked', 'create tm_3 Revoked']);
    expect(isDisabled(button(el, 'Revoke all'))).toBe(true);
  });

  it('revokes exactly the selected grants, not every operation of their teams', async () => {
    server.rule(FLOW, CREATE, 'enabled');
    server.rule(FLOW, PREVIEW, 'enabled');
    for (const t of ['tm_1', 'tm_2']) for (const op of [CREATE, PREVIEW]) server.issue(FLOW, op, t);
    const el = await show();
    expect(isDisabled(button(el, 'Revoke selected'))).toBe(true);
    for (const row of [`${CREATE} tm_1`, `${PREVIEW} tm_2`]) {
      await send(el.querySelector(`[data-setup-grant="${row}"] void-checkbox`), 'void-change', { checked: true });
    }
    await click(el, 'Revoke selected');
    await send([...dialog(el).querySelectorAll('void-button')].at(-1), 'void-click');
    expect(server.active()).toEqual(['create tm_2', 'preview tm_1']);
    expect(isDisabled(button(el, 'Revoke selected'))).toBe(true);
  });

  it('revokes all by the filter only', async () => {
    server.rule(FLOW, CREATE, 'enabled');
    server.rule(FLOW, ARCHIVE, 'enabled');
    for (const t of ['tm_1', 'tm_2']) for (const op of [CREATE, ARCHIVE]) server.issue(FLOW, op, t);
    const el = await show();
    await send(el.querySelector('void-select[aria-label="Operation"]'), 'void-change', { value: ARCHIVE });
    await send(el.querySelector('void-combobox[name="setup_grant_team"]'), 'void-change', { value: 'tm_2' });
    expect(listed(el)).toEqual(['archive tm_2 Active']);
    await click(el, 'Revoke all');
    await send([...dialog(el).querySelectorAll('void-button')].at(-1), 'void-click');
    expect(server.active()).toEqual(['archive tm_1', 'create tm_1', 'create tm_2']);
  });

  it('warns about a suspended rule and turns it on again', async () => {
    server.rule('service-other', CREATE, 'enabled');
    server.rule(FLOW, CREATE, 'suspended');
    const warning = 'Automatic grants paused because team history changed. Review existing grants and turn the rule on again to resume.';
    const el = await show([]);
    expect(badge(el, CREATE)).toBe('Suspended');
    expect(el.textContent).toContain(warning);
    await click(el, 'Turn on: Channel create');
    expect(server.changes[0]!.body).toMatchObject({ service_principal: FLOW, base_revision: '2' });
    expect(badge(el, CREATE)).toBe('Active');
    expect(el.textContent).not.toContain(warning);
  });

  it('says so when someone else changed the rules, and loads them again', async () => {
    const el = await show();
    server.rule(FLOW, PREVIEW, 'enabled');
    await click(el, 'Turn on: Channel create');
    expect(el.querySelector('void-alert')!.textContent).toBe('The rules changed. Load them again.');
    expect(OPS.map((op) => badge(el, op))).toEqual(['Active', 'Off', 'Off']);
    await click(el, 'Turn on: Channel create');
    expect(badge(el, CREATE)).toBe('Active');
    expect(el.querySelector('void-alert')).toBeNull();
  });

  it('draws one page of a thousand teams at a time', async () => {
    server.rule(FLOW, CREATE, 'enabled');
    for (let i = 0; i < 1200; i++) server.issue(FLOW, CREATE, `tm_${String(i).padStart(4, '0')}`);
    const el = await show();
    expect(listed(el)).toHaveLength(50);
    await click(el, 'Show more');
    expect(listed(el)).toHaveLength(100);
    expect(new Set(listed(el)).size).toBe(100);
  });

  it('is a tab only for those the server lets read the rules', async () => {
    const tab = (el: Element) => el.querySelector('void-tabs-trigger[value="setup-grants"]');
    const open = (admin: boolean) => mount(() => <SettingsDialog open canAdminister={admin} channels={[]} onClose={() => {}} />);
    expect(tab(await open(true))!.textContent).toBe('Setup grants');
    client.setupGrantRules.mockClear();
    expect(tab(await open(false))).toBeNull();
    expect(client.setupGrantRules).not.toHaveBeenCalled();
    client.setupGrantRules.mockRejectedValue(new Error('403'));
    expect(tab(await open(true))).toBeNull();
  });
});
