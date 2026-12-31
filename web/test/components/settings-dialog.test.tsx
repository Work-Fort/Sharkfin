// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { createSignal, flush } from 'solid-js';
import { render } from '@solidjs/web';
import { SharkfinError } from '@workfort/sharkfin-client';
import { createMockClient, flushPromises } from '../helpers';

let mockClient: ReturnType<typeof createMockClient>;

vi.mock('../../src/client', () => ({
  getClient: () => mockClient,
  getApiBaseUrl: () => '',
}));

import {
  SettingsDialog,
  parseAutoJoinSetting,
  serializeAutoJoinSetting,
} from '../../src/components/settings-dialog';
import { imageSize, setImageSize } from '../../src/lib/image-size';

const disposers: Array<() => void> = [];

function renderInto(component: () => any) {
  const container = document.createElement('div');
  disposers.push(render(component, container));
  return container;
}

describe('auto-join setting helpers', () => {
  it('defaults to general:all when unset and empty list when explicitly empty', () => {
    expect(parseAutoJoinSetting(undefined)).toEqual([{ channel: 'general', level: 'all' }]);
    expect(parseAutoJoinSetting('')).toEqual([]);
    expect(parseAutoJoinSetting('  ')).toEqual([]);
    expect(parseAutoJoinSetting('general, #alerts:mentions, logs:none')).toEqual([
      { channel: 'general', level: 'all' },
      { channel: 'alerts', level: 'mentions' },
      { channel: 'logs', level: 'none' },
    ]);
    expect(
      serializeAutoJoinSetting([
        { channel: 'general', level: 'all' },
        { channel: 'alerts', level: 'mentions' },
      ]),
    ).toBe('general:all,alerts:mentions');
  });
});

describe('SettingsDialog', () => {
  const originalFetch = globalThis.fetch;

  beforeEach(() => {
    mockClient = createMockClient();
    (mockClient as any).getSettings = vi.fn().mockResolvedValue({
      auto_join_channels: 'general:all',
      session_ttl: '24h',
      presence_timeout: '20s',
      alertmanager_channel: 'alerts',
    });
    (mockClient as any).setSetting = vi.fn().mockResolvedValue(undefined);
    globalThis.fetch = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.endsWith('/api/v1/admin/policy')) {
        return new Response(
          JSON.stringify({
            source: 'db',
            version: 3,
            policy_raw: '{"groups":{"admin":["alice"]}}',
            note: 'initial DB import',
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      if (url.endsWith('/api/v1/admin/roles')) {
        return new Response(
          JSON.stringify({
            roles: [
              { name: 'super_admin', built_in: true, permissions: ['manage_roles', 'send'] },
              { name: 'user', built_in: true, permissions: ['send'] },
            ],
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      return new Response('{}', { status: 200 });
    }) as typeof fetch;
  });

  afterEach(() => {
    globalThis.fetch = originalFetch;
    while (disposers.length > 0) {
      disposers.pop()?.();
    }
  });

  it('has no title row and is named Settings', () => {
    const el = renderInto(() => <SettingsDialog open={true} channels={[]} onClose={() => {}} />);
    const dialog = el.querySelector('void-dialog')!;
    expect(dialog.querySelector('void-dialog-title')).toBeNull();
    expect(dialog.getAttribute('aria-label')).toBe('Settings');
    // hide-close would make it a forced choice: Escape and the backdrop would stop closing it.
    expect(dialog.hasAttribute('hide-close')).toBe(false);
    expect(dialog.firstElementChild?.localName).toBe('void-dialog-body');
  });

  it('is only named while it is open', () => {
    const [open, setOpen] = createSignal(false);
    const el = renderInto(() => <SettingsDialog open={open()} channels={[]} onClose={() => {}} />);
    const dialog = el.querySelector('void-dialog')!;
    expect(dialog.hasAttribute('aria-label')).toBe(false);
    setOpen(true);
    flush();
    expect(dialog.getAttribute('aria-label')).toBe('Settings');
  });

  it('shows only the tabs everyone has without admin rights, and loads nothing', async () => {
    const [canAdminister, setCanAdminister] = createSignal(false);
    const el = renderInto(() => (
      <SettingsDialog open={true} canAdminister={canAdminister()} channels={[]} onClose={() => {}} />
    ));
    await flushPromises();
    const tabs = () => Array.from(el.querySelectorAll('void-tabs-trigger'), (t) => t.textContent);
    expect(tabs()).toEqual(['Preferences', 'Notifications', 'Groups', 'Handles', 'Webhooks']);
    expect(el.querySelectorAll('void-tabs-content')).toHaveLength(5);
    expect(el.querySelector('void-dialog-actions')?.textContent).toBe('Close');
    expect((mockClient as any).getSettings).not.toHaveBeenCalled();
    // Only the caller's own preferences and role are loaded.
    const fetched = vi.mocked(globalThis.fetch).mock.calls.map(([u]) => String(u));
    expect(fetched.sort()).toEqual(['/api/v1/auth/session', '/api/v1/me/auto-away', '/api/v1/me/notification-preferences']);

    // The permissions can arrive after the dialog opened.
    setCanAdminister(true);
    await flushPromises();
    expect(tabs()).toEqual(['Preferences', 'Notifications', 'Groups', 'Handles', 'Webhooks', 'API Keys', 'Server', 'Archived', 'Users', 'Policy', 'Roles']);
    expect((mockClient as any).getSettings).toHaveBeenCalledOnce();
  });

  it('sets the image size at once', async () => {
    const el = renderInto(() => <SettingsDialog open={true} channels={[]} onClose={() => {}} />);
    const control = el.querySelector('void-segmented-control') as HTMLElement & { value?: string };
    expect(imageSize()).toBe('medium');
    control.dispatchEvent(new CustomEvent('void-change', { bubbles: true, detail: { value: 'large' } }));
    expect(imageSize()).toBe('large');
    expect(control.getAttribute('value') ?? control.value).toBe('large');
    setImageSize('medium');
  });

  it('loads settings, adds and edits auto-join channel levels, removes, and saves', async () => {
    const onClose = vi.fn();
    const channels = [
      { name: 'general', public: true, member: true },
      { name: 'alerts', public: true, member: false },
      { name: 'private-ops', public: false, member: true },
    ];

    const el = renderInto(() => (
      <SettingsDialog open={true} canAdminister channels={channels} onClose={onClose} />
    ));
    await flushPromises();

    expect((mockClient as any).getSettings).toHaveBeenCalledOnce();
    expect(el.querySelectorAll('.sf-settings__row')).toHaveLength(1);
    expect(el.querySelector('.sf-settings__channel')?.textContent).toBe('#general');

    // Only remaining public channel ('alerts') is offered in the add dropdown.
    const addSelect = el.querySelector('.sf-settings__add void-select') as HTMLElement;
    expect(addSelect.textContent).toContain('#alerts');
    expect(addSelect.textContent).not.toContain('#private-ops');

    // Change new-channel level to 'mentions' and click Add.
    const addLevelSelect = el.querySelector('.sf-settings__add void-select[aria-label="Initial watch level"]') as HTMLElement;
    addLevelSelect.dispatchEvent(new CustomEvent('void-change', { bubbles: true, detail: { value: 'mentions' } }));
    const addBtn = el.querySelector('.sf-settings__add void-button') as HTMLElement;
    addBtn.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));

    expect(el.querySelectorAll('.sf-settings__row')).toHaveLength(2);

    // Edit session_ttl runtime override.
    const ttlInput = el.querySelector('void-input[name="session_ttl"]') as HTMLElement;
    ttlInput.dispatchEvent(new CustomEvent('void-input', { bubbles: true, detail: { value: '48h' } }));

    // Click Save -> persists canonical setting string + modified runtime override and closes.
    el.querySelector('void-tabs')!.dispatchEvent(new CustomEvent('void-change', { detail: { value: 'general' } }));
    const buttons = el.querySelectorAll('void-dialog-actions void-button');
    const saveBtn = buttons[1] as HTMLElement;
    saveBtn.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
    await flushPromises();

    expect((mockClient as any).setSetting).toHaveBeenCalledWith(
      'auto_join_channels',
      'general:all,alerts:mentions',
    );
    expect((mockClient as any).setSetting).toHaveBeenCalledWith('session_ttl', '48h');
    expect((mockClient as any).setSetting).not.toHaveBeenCalledWith('media_max_upload', expect.anything());
    expect(onClose).toHaveBeenCalledOnce();
  });

  it('validates and saves DB-managed policy and displays protected super_admin role', async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const method = init?.method ?? 'GET';
      if (url.endsWith('/api/v1/admin/policy') && method === 'GET') {
        return new Response(
          JSON.stringify({
            source: 'db',
            version: 2,
            policy_raw: '{"groups":{"admin":["alice"]}}',
          }),
          { status: 200 },
        );
      }
      if (url.endsWith('/api/v1/admin/policy/validate') && method === 'POST') {
        return new Response(JSON.stringify({ valid: true }), { status: 200 });
      }
      if (url.endsWith('/api/v1/admin/policy') && method === 'PUT') {
        return new Response(JSON.stringify({ source: 'db', version: 3 }), { status: 200 });
      }
      if (url.endsWith('/api/v1/admin/roles')) {
        return new Response(
          JSON.stringify({
            roles: [
              { name: 'super_admin', built_in: true, permissions: ['manage_roles', 'send'] },
            ],
          }),
          { status: 200 },
        );
      }
      return new Response('{}', { status: 200 });
    });
    globalThis.fetch = fetchMock as typeof fetch;

    const el = renderInto(() => (
      <SettingsDialog open={true} canAdminister channels={[]} onClose={() => {}} />
    ));
    await flushPromises();

    // Roles tab renders super_admin with Protected badge.
    expect(el.textContent).toContain('super_admin');
    expect(el.textContent).toContain('Protected');

    // Policy tab Validate & Save Policy actions hit admin policy endpoints.
    const policyTab = el.querySelector('void-tabs-content[value="policy"]') as HTMLElement;
    expect(policyTab.textContent).toContain('DB-managed (v2)');

    const textarea = policyTab.querySelector('void-textarea[name="policy_raw"]') as HTMLElement;
    textarea.dispatchEvent(
      new CustomEvent('void-input', { bubbles: true, detail: { value: '{"groups":{"admin":["bob"]}}' } }),
    );

    const action = (label: string) =>
      Array.from(policyTab.querySelectorAll('void-actions void-button')).find((b) => b.textContent?.trim() === label)!;
    action('Validate').dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
    await flushPromises();
    expect(policyTab.textContent).toContain('Policy syntax and structure are valid.');

    action('Save Policy').dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
    await flushPromises();
    expect(fetchMock).toHaveBeenCalledWith(
      '/api/v1/admin/policy',
      expect.objectContaining({ method: 'PUT' }),
    );
  });

  it('shows read-only banner and Import button when policy is file-backed', async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const method = init?.method ?? 'GET';
      if (url.endsWith('/api/v1/admin/policy') && method === 'GET') {
        return new Response(
          JSON.stringify({
            source: 'file',
            path: '/etc/sharkfin/policy.hujson',
            version: 0,
            policy_raw: '{}',
          }),
          { status: 200 },
        );
      }
      if (url.endsWith('/api/v1/admin/policy/import') && method === 'POST') {
        return new Response(JSON.stringify({ version: 1, active_in_memory: false }), { status: 201 });
      }
      if (url.endsWith('/api/v1/admin/roles')) {
        return new Response(JSON.stringify({ roles: [] }), { status: 200 });
      }
      return new Response('{}', { status: 200 });
    });
    globalThis.fetch = fetchMock as typeof fetch;

    const el = renderInto(() => (
      <SettingsDialog open={true} canAdminister channels={[]} onClose={() => {}} />
    ));
    await flushPromises();

    const policyTab = el.querySelector('void-tabs-content[value="policy"]') as HTMLElement;
    expect(policyTab.textContent).toContain('File-backed (read-only)');
    expect(policyTab.textContent).toContain('/etc/sharkfin/policy.hujson');

    const btns = Array.from(policyTab.querySelectorAll('void-actions void-button'));
    const importBtn = btns.find((b) => b.textContent?.includes('Import file to DB')) as HTMLElement;
    expect(importBtn).toBeTruthy();

    importBtn.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
    await flushPromises();

    expect(fetchMock).toHaveBeenCalledWith(
      '/api/v1/admin/policy/import',
      expect.objectContaining({ method: 'POST' }),
    );
    expect(policyTab.textContent).toContain('Imported policy revision v1 into DB');
  });

  it('lists archived channels (View/Unarchive) and deactivated users (Deactivate/Reactivate)', async () => {
    const onViewArchivedChannel = vi.fn();
    const onUsersChanged = vi.fn();
    const onChannelsChanged = vi.fn();
    let deactivated = false;

    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const method = init?.method ?? 'GET';
      if (url.includes('/api/v1/channels?include_archived=true')) {
        return new Response(
          JSON.stringify([
            { uuid: 'u1', name: 'general', public: true, member: true, archived: false },
            { uuid: 'u2', name: 'ops-retired', public: true, member: false, archived: true, archived_by: 'owner' },
          ]),
          { status: 200 },
        );
      }
      if (url.endsWith('/api/v1/channels/u2/unarchive') && method === 'POST') {
        return new Response(JSON.stringify({ uuid: 'u2', name: 'ops-retired', archived: false }), { status: 200 });
      }
      if (url.endsWith('/api/v1/admin/identities') && method === 'GET') {
        return new Response(
          JSON.stringify({
            identities: [
              { id: 'id-1', username: 'agent-infra-claude', type: 'agent', role: 'agent', deactivated },
            ],
          }),
          { status: 200 },
        );
      }
      if (url.endsWith('/api/v1/admin/identities/agent-infra-claude/deactivate') && method === 'POST') {
        deactivated = true;
        return new Response(JSON.stringify({ username: 'agent-infra-claude', deactivated: true }), { status: 200 });
      }
      if (url.endsWith('/api/v1/admin/identities/agent-infra-claude/reactivate') && method === 'POST') {
        deactivated = false;
        return new Response(JSON.stringify({ username: 'agent-infra-claude', deactivated: false }), { status: 200 });
      }
      return new Response('{}', { status: 200 });
    });
    globalThis.fetch = fetchMock as typeof fetch;

    const el = renderInto(() => (
      <SettingsDialog
        open={true}
        canAdminister
        channels={[]}
        onViewArchivedChannel={onViewArchivedChannel}
        onUsersChanged={onUsersChanged}
        onChannelsChanged={onChannelsChanged}
        onClose={() => {}}
      />
    ));
    await flushPromises();

    // Archived tab lists only archived channel with View + Unarchive.
    const archRows = el.querySelectorAll('.sf-archived__row');
    expect(archRows).toHaveLength(1);
    expect(archRows[0].textContent).toContain('#ops-retired');
    const archBtns = Array.from(archRows[0].querySelectorAll('void-button')) as HTMLElement[];
    archBtns.find((b) => b.textContent?.trim() === 'View')?.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
    expect(onViewArchivedChannel).toHaveBeenCalledWith(expect.objectContaining({ name: 'ops-retired', archived: true }));

    archBtns.find((b) => b.textContent?.trim() === 'Unarchive')?.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
    await flushPromises();
    expect(fetchMock).toHaveBeenCalledWith('/api/v1/channels/u2/unarchive', expect.objectContaining({ method: 'POST' }));
    expect(onChannelsChanged).toHaveBeenCalledOnce();

    // Users tab toggles Deactivate -> Deactivated badge -> Reactivate.
    const userRow = el.querySelector('.sf-users__row') as HTMLElement;
    expect(userRow.textContent).toContain('agent-infra-claude');
    const toggleBtn = userRow.querySelector('void-button') as HTMLElement;
    expect(toggleBtn.textContent?.trim()).toBe('Deactivate');
    toggleBtn.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
    await flushPromises();
    expect(fetchMock).toHaveBeenCalledWith(
      '/api/v1/admin/identities/agent-infra-claude/deactivate',
      expect.objectContaining({ method: 'POST' }),
    );
    expect(onUsersChanged).toHaveBeenCalledOnce();
    expect(el.querySelector('.sf-users__row')?.textContent).toContain('Deactivated');
    expect(el.querySelector('.sf-users__row void-button')?.textContent?.trim()).toBe('Reactivate');
  });

  describe('Users tab roles', () => {
    let reject = false;
    let fetchMock: ReturnType<typeof vi.fn>;

    beforeEach(() => {
      reject = false;
      fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input);
        if (url.endsWith('/api/v1/admin/roles')) {
          return new Response(
            JSON.stringify({
              roles: [
                { name: 'admin', built_in: true, permissions: [] },
                { name: 'user', built_in: true, permissions: [] },
              ],
            }),
          );
        }
        if (url.endsWith('/api/v1/admin/identities')) {
          return new Response(
            JSON.stringify({
              identities: [
                { id: '1', username: 'kaz', display_name: 'Kaz W', type: 'user', role: 'user', deactivated: false },
                { id: '2', username: 'bot', type: 'agent', role: 'agent', deactivated: false },
              ],
            }),
          );
        }
        if (init?.method === 'PUT') {
          return reject
            ? new Response('cannot modify super_admin\n', { status: 403 })
            : new Response('{}');
        }
        return new Response('{}');
      });
      globalThis.fetch = fetchMock as typeof fetch;
    });

    async function open(onUsersChanged = vi.fn()) {
      const el = renderInto(() => (
        <SettingsDialog open={true} canAdminister channels={[]} onClose={vi.fn()} onUsersChanged={onUsersChanged} />
      ));
      await flushPromises();
      return el;
    }

    const roleSelect = (el: Element, name: string) =>
      el.querySelector(`void-select[aria-label="Role for ${name}"]`) as HTMLElement & { value?: string };

    function choose(select: HTMLElement & { value?: string }, value: string) {
      select.value = value;
      select.dispatchEvent(new CustomEvent('void-change', { bubbles: true, detail: { value } }));
    }

    it('revokes sessions after asking, with the result in the row', async () => {
      const revoke = vi.fn().mockRejectedValueOnce(new SharkfinError('HTTP 403: forbidden: only super_admin can modify an administrator', 403));
      (mockClient as any).revokeUserSessions = revoke.mockResolvedValue(undefined);
      const el = await open();
      el.querySelector('void-tabs')!.dispatchEvent(new CustomEvent('void-change', { detail: { value: 'users' } }));
      await flushPromises();
      const row = [...el.querySelectorAll('.sf-users__row')].find((r) => r.textContent!.includes('bot'))!;
      const press = async (target: Element | null) => {
        target!.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
        await flushPromises();
      };
      await press(row.querySelector('void-button[aria-label="Revoke sessions of bot"]'));
      const question = el.querySelector('.sf-settings-confirm')!;
      expect(question.textContent).toContain('all their API keys stop working');
      expect(revoke).not.toHaveBeenCalled();

      await press(question.querySelector('void-button[color="error"]'));
      expect(question.querySelector('void-alert')!.textContent).toContain('only super_admin can modify an administrator');
      expect(row.querySelector('[role="status"]')!.textContent).toBe('');

      await press(question.querySelector('void-button[color="error"]'));
      expect(revoke).toHaveBeenLastCalledWith('bot');
      expect(question.hasAttribute('open')).toBe(false);
      expect(row.querySelector('[role="status"]')!.textContent).toBe('Revoked all sessions and API keys of bot.');
    });

    it('saves a new role without switching tabs', async () => {
      const onUsersChanged = vi.fn();
      const el = await open(onUsersChanged);
      const tabs = el.querySelector('void-tabs') as HTMLElement & { value?: string };
      tabs.dispatchEvent(new CustomEvent('void-change', { detail: { value: 'users' } }));
      const select = roleSelect(el, 'kaz');

      choose(select, 'admin');
      await flushPromises();

      expect(fetchMock).toHaveBeenCalledWith(
        '/api/v1/admin/identities/kaz/role',
        expect.objectContaining({ method: 'PUT', body: JSON.stringify({ role: 'admin' }) }),
      );
      expect(el.textContent).toContain('Changed the role of kaz to admin.');
      expect(onUsersChanged).toHaveBeenCalledOnce();
      expect(roleSelect(el, 'kaz')).toBe(select);
      expect(select.value).toBe('admin');
      expect(tabs.getAttribute('value') ?? tabs.value).toBe('users');
    });

    it('reverts the select and shows the reason when the server rejects', async () => {
      reject = true;
      const onUsersChanged = vi.fn();
      const el = await open(onUsersChanged);
      const select = roleSelect(el, 'kaz');

      choose(select, 'admin');
      await flushPromises();

      expect(select.value).toBe('user');
      expect(el.textContent).toContain('Could not change the role of kaz: cannot modify super_admin');
      expect(onUsersChanged).not.toHaveBeenCalled();
    });

    it('offers a role that is missing from the role list', async () => {
      const el = await open();
      const values = [...roleSelect(el, 'bot').querySelectorAll('option')].map((o) => o.value);
      expect(values).toEqual(['agent', 'admin', 'user']);
    });

    it('filters by username, display name, role and type, and points to the tab from Roles', async () => {
      const el = await open();
      const input = el.querySelector('void-input[name="user_filter"]')!;
      const rows = () =>
        [...el.querySelectorAll('.sf-users__row void-select')].map((s) => s.getAttribute('aria-label'));
      const filter = (value: string) =>
        input.dispatchEvent(new CustomEvent('void-input', { detail: { value } }));

      for (const [query, expected] of [
        ['KA', ['Role for kaz']],
        ['kaz w', ['Role for kaz']],
        ['agent', ['Role for bot']],
        ['user', ['Role for kaz']],
        ['', ['Role for kaz', 'Role for bot']],
        ['nobody', []],
      ] as const) {
        filter(query);
        expect(rows()).toEqual(expected);
      }
      expect(el.textContent).toContain('No users match the filter.');
      expect(el.textContent).toContain('use the Users tab');
    });
  });
});

describe('SettingsDialog notification preferences', () => {
  const originalFetch = globalThis.fetch;
  let stored: Record<string, string>;
  let failPut: boolean;
  let resolvePut: (() => void) | null;
  let fetchMock: ReturnType<typeof vi.fn>;

  const json = (body: unknown, status = 200) =>
    new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });

  beforeEach(() => {
    mockClient = createMockClient();
    (mockClient as any).getSettings = vi.fn().mockResolvedValue({});
    stored = { desktop_mode: 'all', mobile_mode: 'starred_mentions' };
    failPut = false;
    resolvePut = null;
    fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url.endsWith('/api/v1/me/notification-preferences')) {
        if (init?.method === 'PUT') {
          if (resolvePut === null) {
            await new Promise<void>((r) => {
              resolvePut = r;
            });
          }
          if (failPut) return new Response('boom', { status: 500 });
          stored = { ...stored, ...JSON.parse(String(init.body)) };
          return json(stored);
        }
        return json(stored);
      }
      if (url.endsWith('/api/v1/admin/roles')) return json({ roles: [] });
      return json({});
    });
    globalThis.fetch = fetchMock as unknown as typeof fetch;
  });

  afterEach(() => {
    globalThis.fetch = originalFetch;
    while (disposers.length > 0) {
      disposers.pop()?.();
    }
  });

  const selectFor = (el: HTMLElement, label: string) =>
    el.querySelector(`void-select[aria-label="${label}"]`) as (HTMLElement & { value?: string }) | null;
  const valueOf = (sel: HTMLElement & { value?: string }) => sel.getAttribute('value') ?? sel.value;
  const isDisabled = (sel: HTMLElement) => sel.querySelector('select')!.disabled;

  for (const admin of [false, true]) {
    it(`renders both selects with the stored modes for ${admin ? 'admins' : 'non-admins'}`, async () => {
      stored = { desktop_mode: 'mentions', mobile_mode: 'none' };
      const el = renderInto(() => (
        <SettingsDialog open={true} canAdminister={admin} channels={[]} onClose={() => {}} />
      ));
      await flushPromises();
      const desktop = selectFor(el, 'Desktop notifications')!;
      const mobile = selectFor(el, 'Mobile notifications')!;
      expect(desktop).not.toBeNull();
      expect(mobile).not.toBeNull();
      expect(valueOf(desktop)).toBe('mentions');
      expect(valueOf(mobile)).toBe('none');
      const options = Array.from(desktop.querySelectorAll('option'), (o) => [o.value, o.textContent]);
      expect(options).toEqual([
        ['all', 'All messages'],
        ['starred_mentions', 'Starred channels, DMs & @mentions'],
        ['mentions', 'DMs & @mentions only'],
        ['none', 'Nothing (paused)'],
      ]);
      expect(el.querySelector('void-tabs-content[value="notifications"]')!.contains(desktop)).toBe(true);
    });
  }

  it('reloads the preferences each time the dialog opens', async () => {
    const [open, setOpen] = createSignal(false);
    renderInto(() => <SettingsDialog open={open()} channels={[]} onClose={() => {}} />);
    await flushPromises();
    const loads = () =>
      fetchMock.mock.calls.filter(([u, init]) => String(u).endsWith('/notification-preferences') && !init?.method).length;
    expect(loads()).toBe(0);
    setOpen(true);
    await flushPromises();
    expect(loads()).toBe(1);
    setOpen(false);
    await flushPromises();
    setOpen(true);
    await flushPromises();
    expect(loads()).toBe(2);
  });

  it('saves a change at once with PUT, disabling the selects while in flight', async () => {
    const el = renderInto(() => <SettingsDialog open={true} channels={[]} onClose={() => {}} />);
    await flushPromises();
    const mobile = selectFor(el, 'Mobile notifications')!;
    const desktop = selectFor(el, 'Desktop notifications')!;
    expect(isDisabled(mobile)).toBe(false);

    mobile.dispatchEvent(new CustomEvent('void-change', { bubbles: true, detail: { value: 'mentions' } }));
    await flushPromises();
    expect(isDisabled(mobile)).toBe(true);
    expect(isDisabled(desktop)).toBe(true);
    expect(valueOf(mobile)).toBe('mentions');

    resolvePut!();
    await flushPromises();
    const put = fetchMock.mock.calls.find(([, init]) => init?.method === 'PUT')!;
    expect(String(put[0])).toBe('/api/v1/me/notification-preferences');
    expect(JSON.parse(String(put[1]!.body))).toEqual({ mobile_mode: 'mentions' });
    expect(isDisabled(mobile)).toBe(false);
    expect(valueOf(mobile)).toBe('mentions');
    expect(el.querySelector('void-alert[color="error"]')).toBeNull();
  });

  it('offers the level for new channels, mentions unless the server says otherwise', async () => {
    const show = async () => {
      const el = renderInto(() => <SettingsDialog open={true} channels={[]} onClose={() => {}} />);
      await flushPromises();
      return selectFor(el, 'Default for new channels')!;
    };
    // A server that doesn't know the setting yet.
    const select = await show();
    expect(valueOf(select)).toBe('mentions');
    expect(Array.from(select.querySelectorAll('option'), (o) => [o.value, o.textContent])).toEqual([
      ['mentions', 'Mentions only'],
      ['all', 'All messages'],
      ['none', 'Muted'],
    ]);
    const field = select.closest('void-field')!;
    expect(field.querySelector('void-field-helper')!.textContent).toBe(
      'Applied when you join a new channel. Existing channels are not changed.',
    );
    stored = { ...stored, default_channel_notify_level: 'none' };
    expect(valueOf(await show())).toBe('none');
  });

  it('saves the level for new channels on its own and rolls it back on failure', async () => {
    resolvePut = () => {};
    const el = renderInto(() => <SettingsDialog open={true} channels={[]} onClose={() => {}} />);
    await flushPromises();
    const select = selectFor(el, 'Default for new channels')!;
    const choose = async (value: string) => {
      select.dispatchEvent(new CustomEvent('void-change', { bubbles: true, detail: { value } }));
      await flushPromises();
    };
    const puts = () =>
      fetchMock.mock.calls.filter(([, init]) => init?.method === 'PUT').map(([, init]) => JSON.parse(String(init!.body)));
    await choose('all');
    expect(puts()).toEqual([{ default_channel_notify_level: 'all' }]);
    expect(valueOf(select)).toBe('all');

    // A device mode is no channel level.
    await choose('starred_mentions');
    expect(puts()).toHaveLength(1);

    failPut = true;
    await choose('none');
    expect(puts()).toHaveLength(2);
    expect(valueOf(select)).toBe('all');
    expect(isDisabled(select)).toBe(false);
    expect(el.querySelector('void-tabs-content[value="notifications"] void-alert[color="error"]')?.textContent).toContain('boom');
  });

  it('rolls back and shows an error when saving fails', async () => {
    failPut = true;
    resolvePut = () => {};
    const el = renderInto(() => <SettingsDialog open={true} channels={[]} onClose={() => {}} />);
    await flushPromises();
    const desktop = selectFor(el, 'Desktop notifications')!;
    desktop.dispatchEvent(new CustomEvent('void-change', { bubbles: true, detail: { value: 'none' } }));
    await flushPromises();
    expect(valueOf(desktop)).toBe('all');
    expect(isDisabled(desktop)).toBe(false);
    const alert = el.querySelector('void-tabs-content[value="notifications"] void-alert[color="error"]');
    expect(alert?.textContent).toContain('boom');
  });
});

describe('Policy activation', () => {
  const originalFetch = globalThis.fetch;
  const SHA_A = 'a'.repeat(64);
  const SHA_B = 'b'.repeat(64);

  const difference = { username: 'dana', type: 'user', role: 'admin', new_role: 'user', gained: ['channel:create'], lost: ['roles:assign'] };
  const databaseOnly = { username: 'erin', type: 'agent', role: 'admin', rights: ['policy:admin'] };

  /** What the daemon would answer; tests change it between requests. */
  let report: Record<string, unknown>;
  let reportStatus: { status: number; text: string } | undefined;
  let refuse: { status: number; text: string } | undefined;
  let policyLoads: number;
  let reportLoads: number;
  let posted: unknown[];
  let deleted: number;

  beforeEach(() => {
    mockClient = createMockClient();
    (mockClient as any).getSettings = vi.fn().mockResolvedValue({});
    report = {
      active: false,
      can_activate: true,
      revision: 7,
      report_sha256: SHA_A,
      proposed_rules: [],
      identities_compared: 42,
      differences: [difference],
      database_only: [databaseOnly],
    };
    reportStatus = undefined;
    refuse = undefined;
    policyLoads = 0;
    reportLoads = 0;
    posted = [];
    deleted = 0;
    globalThis.fetch = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const method = init?.method ?? 'GET';
      if (url.endsWith('/api/v1/admin/policy/activation')) {
        if (method === 'GET') {
          reportLoads++;
          if (reportStatus) return new Response(`${reportStatus.text}\n`, { status: reportStatus.status });
          return new Response(JSON.stringify(report), { status: 200 });
        }
        if (method === 'POST') posted.push(JSON.parse(String(init!.body)));
        else deleted++;
        if (refuse) return new Response(`${refuse.text}\n`, { status: refuse.status });
        const active = method === 'POST';
        report = { ...report, active, can_activate: !active, blocked: active ? 'the policy is already active' : undefined };
        return new Response(JSON.stringify({ active, revision: 8 }), { status: 200 });
      }
      if (url.endsWith('/api/v1/admin/policy')) {
        if (method === 'GET') policyLoads++;
        return new Response(JSON.stringify({ source: 'db', version: 7, policy_raw: '{}' }), { status: 200 });
      }
      if (url.endsWith('/api/v1/admin/roles')) return new Response(JSON.stringify({ roles: [] }), { status: 200 });
      return new Response('{}', { status: 200 });
    }) as typeof fetch;
  });

  afterEach(() => {
    globalThis.fetch = originalFetch;
    while (disposers.length > 0) disposers.pop()?.();
  });

  async function open() {
    const el = renderInto(() => <SettingsDialog open={true} canAdminister channels={[]} onClose={() => {}} />);
    await flushPromises();
    await flushPromises();
    const tab = el.querySelector('void-tabs-content[value="policy"]') as HTMLElement;
    const section = tab.querySelector('.sf-policy-activation') as HTMLElement;
    expect(section).toBeTruthy();
    const button = (label: string) =>
      Array.from(tab.querySelectorAll<HTMLElement>('void-button')).find((b) => b.textContent?.trim() === label);
    const click = async (label: string) => {
      expect(button(label), label).toBeTruthy();
      button(label)!.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
      await flushPromises();
      await flushPromises();
    };
    const checkbox = () => section.querySelector('void-checkbox') as HTMLElement | null;
    const accept = async (checked = true) => {
      checkbox()!.dispatchEvent(new CustomEvent('void-change', { bubbles: true, detail: { checked } }));
      await flushPromises();
    };
    return { tab, section, button, click, checkbox, accept };
  }

  const isDisabled = (el?: HTMLElement | null) => Boolean((el as any)?.disabled) || el?.hasAttribute('disabled');
  const isChecked = (el?: HTMLElement | null) => Boolean((el as any)?.checked) || el?.hasAttribute('checked');

  it('shows the report above the policy editor', async () => {
    const { tab, section } = await open();
    const badge = section.querySelector('void-badge')!;
    expect(badge.textContent).toBe('Unified policy inactive');
    expect(badge.getAttribute('color')).toBe('warning');
    expect(section.querySelector('.sf-policy-activation__sha')?.textContent).toBe(SHA_A);
    const facts = Array.from(section.querySelectorAll('.sf-policy-activation__facts > div'), (d) =>
      Array.from(d.children, (c) => c.textContent).join('='),
    );
    expect(facts).toEqual([
      'Policy revision=v7',
      'Identities compared=42',
      'Rights differences=1',
      'Database-only rights=1',
      `Report checksum=${SHA_A}`,
    ]);

    const differences = section.querySelector('[aria-label="Rights differences"]')!;
    expect(differences.textContent).toContain('dana');
    expect(differences.textContent).toContain('admin → user');
    expect(differences.textContent).toContain('channel:create');
    expect(differences.textContent).toContain('roles:assign');
    const only = section.querySelector('void-alert[color="warning"] [aria-label="Database-only rights"]')!;
    expect(only.textContent).toContain('erin');
    expect(only.textContent).toContain('policy:admin');

    const editor = tab.querySelector('void-textarea')!;
    expect(section.compareDocumentPosition(editor) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  it('says why activation is blocked and keeps it disabled', async () => {
    report = { ...report, can_activate: false, blocked: 'policy is managed by --policy-file', differences: [], database_only: [] };
    const { section, button, checkbox } = await open();
    expect(section.querySelector('void-alert[color="info"]')?.textContent).toContain('policy is managed by --policy-file');
    expect(checkbox()).toBeNull();
    expect(isDisabled(button('Activate Policy'))).toBe(true);
  });

  it('needs no acknowledgment when nobody is affected', async () => {
    report = { ...report, differences: [], database_only: [] };
    const { button, checkbox, click } = await open();
    expect(checkbox()).toBeNull();
    expect(isDisabled(button('Activate Policy'))).toBe(false);
    await click('Activate Policy');
    expect(posted).toEqual([{ base_revision: 7, report_sha256: SHA_A, accept_differences: false }]);
  });

  it('needs the acknowledgment when only database-only rights exist', async () => {
    report = { ...report, differences: [] };
    const { button, accept } = await open();
    expect(isDisabled(button('Activate Policy'))).toBe(true);
    await accept();
    expect(isDisabled(button('Activate Policy'))).toBe(false);
  });

  it('enables activation once the differences are accepted, and asks again when the report changes', async () => {
    const { section, button, click, checkbox, accept } = await open();
    expect(checkbox()!.textContent).toContain('Accept rights differences and activate');
    expect(isDisabled(button('Activate Policy'))).toBe(true);
    await accept();
    expect(isDisabled(button('Activate Policy'))).toBe(false);

    // The same report again: still accepted.
    await click('Refresh preview');
    expect(isChecked(checkbox())).toBe(true);

    report = { ...report, report_sha256: SHA_B };
    await click('Refresh preview');
    expect(section.textContent).toContain(SHA_B);
    expect(isChecked(checkbox())).toBe(false);
    expect(isDisabled(button('Activate Policy'))).toBe(true);
    // Refreshing the preview leaves the policy editor, and what is typed there, alone.
    expect(policyLoads).toBe(1);
  });

  it('posts the shown report and shows the policy as active', async () => {
    const { section, button, click, checkbox, accept } = await open();
    await accept();
    await click('Activate Policy');
    expect(posted).toEqual([{ base_revision: 7, report_sha256: SHA_A, accept_differences: true }]);
    expect(section.querySelector('void-badge')?.textContent).toBe('Unified policy active');
    expect(section.querySelector('void-badge')?.getAttribute('color')).toBe('success');
    expect(section.querySelector('void-alert[color="success"]')?.textContent).toContain('v8');
    expect(section.querySelector('void-alert[color="info"]')).toBeNull();
    expect(checkbox()).toBeNull();
    expect(button('Activate Policy')).toBeUndefined();
    expect(policyLoads).toBe(2);
    expect(reportLoads).toBe(2);
  });

  it.each([
    { status: 403, text: 'only a super admin can activate the policy' },
    { status: 409, text: 'the report has changed since: review it again' },
  ])('shows why activation was refused ($status) and loads the report again', async (refusal) => {
    const { section, click, checkbox, accept } = await open();
    await accept();
    refuse = refusal;
    report = { ...report, report_sha256: SHA_B };
    await click('Activate Policy');
    const alerts = section.querySelectorAll('void-alert[color="error"]');
    expect(alerts).toHaveLength(1);
    expect(alerts[0].textContent?.trim()).toBe(refusal.text);
    expect(section.querySelector('void-badge')?.textContent).toBe('Unified policy inactive');
    expect(section.textContent).toContain(SHA_B);
    expect(isChecked(checkbox())).toBe(false);
    expect(policyLoads).toBe(1);
  });

  it('offers no activation without a report', async () => {
    reportStatus = { status: 409, text: 'no policy is saved yet: save one before activating it' };
    const { section, button, click } = await open();
    expect(section.querySelector('void-alert')?.textContent).toContain('no policy is saved yet');
    expect(button('Activate Policy')).toBeUndefined();

    reportStatus = undefined;
    await click('Save Policy');
    expect(section.textContent).not.toContain('no policy is saved yet');
    expect(button('Activate Policy')).toBeTruthy();
  });

  it('deactivates only after a second click', async () => {
    report = { ...report, active: true, can_activate: false, blocked: 'the policy is already active' };
    const { section, button, click } = await open();
    await click('Deactivate Policy');
    expect(deleted).toBe(0);
    await click('Cancel');
    expect(deleted).toBe(0);
    expect(button('Confirm Deactivate')).toBeUndefined();

    await click('Deactivate Policy');
    await click('Confirm Deactivate');
    expect(deleted).toBe(1);
    expect(section.querySelector('void-badge')?.textContent).toBe('Unified policy inactive');
    expect(button('Confirm Deactivate')).toBeUndefined();
    expect(button('Activate Policy')).toBeTruthy();
    expect(policyLoads).toBe(2);
  });
});
