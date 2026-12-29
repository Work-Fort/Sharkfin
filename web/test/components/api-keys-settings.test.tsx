import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { render } from '@solidjs/web';
import { SharkfinError, type ApiKey } from '@workfort/sharkfin-client';
import { createMockClient, flushPromises } from '../helpers';

let client: any;
vi.mock('../../src/client', () => ({ getClient: () => client, getApiBaseUrl: () => '' }));

import { ApiKeysSettings } from '../../src/components/api-keys-settings';

const DAY = 24 * 3600 * 1000;
// Set once per test, so a clock tick between two keys can't change their order.
let baseNow: number;
const at = (days: number) => new Date(baseNow + days * DAY).toISOString();
const key = (id: string, more: Partial<ApiKey> = {}): ApiKey => ({
  id,
  name: `${id} key`,
  principal: 'kim',
  keyPrefix: `sfk_${id}`,
  scopes: ['agent-build'],
  createdAt: at(-10),
  ...more,
});

let keys: ApiKey[];
let dispose: (() => void) | undefined;

async function show() {
  const el = document.createElement('div');
  dispose = render(() => <ApiKeysSettings currentUsername="kim" />, el);
  await flushPromises();
  return el;
}
async function click(target: Element | null | undefined) {
  target!.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
  await flushPromises();
}
async function type(el: Element, name: string, value: string) {
  el.querySelector(`void-input[name="${name}"]`)!.dispatchEvent(new CustomEvent('void-input', { bubbles: true, detail: { value } }));
  await flushPromises();
}
const row = (el: Element, id: string) => el.querySelector(`[data-api-key="${id}"]`)!;
const button = (el: Element, label: string) => [...el.querySelectorAll('void-button')].find((b) => b.textContent!.trim() === label);
const dialog = (el: Element) => el.querySelector('.sf-settings-confirm')!;
const secret = (el: Element) => el.querySelector('void-input[name="api_key_secret"]') as (HTMLElement & { value?: string }) | null;
const secretText = (el: Element) => secret(el)?.getAttribute('value') ?? secret(el)?.value;

beforeEach(() => {
  baseNow = Date.now();
  keys = [
    key('old', { createdAt: at(-10), revokedAt: at(-1), expiresAt: at(-2) }),
    key('late', { createdAt: at(-11), expiresAt: at(-3) }),
    key('ci', { lastUsedAt: at(-1) }),
    key('new', { createdAt: at(-5), expiresAt: at(30) }),
  ];
  client = Object.assign(createMockClient(), {
    listApiKeys: vi.fn(async (who?: string) => keys.filter((k) => !who || k.principal === who)),
    createApiKey: vi.fn(async (o: any) => {
      const made = key('made', { name: o.name, principal: o.principal, scopes: o.scopes, createdAt: at(0), expiresAt: o.expiresAt?.toISOString() });
      keys = [...keys, made];
      return { ...made, key: 'made-up-secret' };
    }),
    revokeApiKey: vi.fn(async (id: string) => void (keys = keys.map((k) => (k.id === id ? { ...k, revokedAt: at(0) } : k)))),
  });
});
afterEach(() => {
  dispose?.();
  vi.unstubAllGlobals();
});

describe('ApiKeysSettings', () => {
  it("lists the caller's own keys, those that work first, with their state", async () => {
    const el = await show();
    expect(client.listApiKeys).toHaveBeenCalledWith('kim');
    expect([...el.querySelectorAll('[data-api-key]')].map((r) => r.getAttribute('data-api-key'))).toEqual(['new', 'ci', 'old', 'late']);
    const states = ['new', 'ci', 'old', 'late'].map((id) => row(el, id).querySelector('void-badge')!.textContent);
    expect(states).toEqual(['Active', 'Active', 'Revoked', 'Expired']);
    expect(row(el, 'ci').textContent).toMatch(/sfk_ci….*Created.*Last used.*Never expires/);
    expect(row(el, 'new').textContent).toMatch(/Never used.*Expires /);
    expect(row(el, 'late').textContent).toContain('Expired ');
    expect(row(el, 'old').textContent).toContain('Revoked ');
    expect([...el.querySelectorAll('[data-api-key] void-button')].map((b) => b.getAttribute('aria-label'))).toEqual([
      'Revoke new key (sfk_new)',
      'Revoke ci key (sfk_ci)',
    ]);
  });

  it('shows a new key once, to copy, until Done', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    vi.stubGlobal('navigator', { clipboard: { writeText } });
    const el = await show();
    await type(el, 'api_key_name', ' laptop ');
    const before = Date.now();
    await click(button(el, 'Create API key'));
    const sent = client.createApiKey.mock.calls[0][0];
    expect(sent).toMatchObject({ name: 'laptop', principal: 'kim', scopes: ['agent-build'] });
    expect(Math.round((sent.expiresAt - before) / DAY)).toBe(90);
    expect(secretText(el)).toBe('made-up-secret');
    expect(el.textContent).toContain('only time the key is shown');
    expect(row(el, 'made').textContent).toContain('laptop');
    await click(button(el, 'Copy key'));
    expect(writeText).toHaveBeenCalledWith('made-up-secret');
    expect(button(el, 'Copied')).toBeTruthy();
    await click(button(el, 'Done'));
    expect(secret(el)).toBeNull();
    expect(button(el, 'Create API key')).toBeTruthy();
  });

  it('needs neither a name nor an expiry, and says when copying fails', async () => {
    vi.stubGlobal('navigator', {});
    const el = await show();
    el.querySelector('void-select')!.dispatchEvent(new CustomEvent('void-change', { bubbles: true, detail: { value: '0' } }));
    await flushPromises();
    await click(button(el, 'Create API key'));
    expect(client.createApiKey).toHaveBeenCalledWith({ name: 'API key', principal: 'kim', scopes: ['agent-build'], expiresAt: undefined });
    await click(button(el, 'Copy key'));
    expect(el.textContent).toContain("Couldn't copy the key.");
    expect(button(el, 'Copied')).toBeUndefined();
  });

  it('makes a key for someone else, with other scopes, and shows it among all keys', async () => {
    const el = await show();
    await type(el, 'api_key_principal', ' build-bot ');
    await type(el, 'api_key_scopes', 'agent-build, deploy,');
    await click(button(el, 'Create API key'));
    expect(client.createApiKey.mock.calls[0][0]).toMatchObject({ principal: 'build-bot', scopes: ['agent-build', 'deploy'] });
    expect(client.listApiKeys).toHaveBeenLastCalledWith(undefined);
    expect(row(el, 'made').textContent).toContain('build-bot · agent-build, deploy');
    expect(el.textContent).toContain('Copy API key for build-bot now');
    await click(button(el, 'Done'));
    expect(el.querySelector('void-input[name="api_key_principal"]')!.getAttribute('value') ?? (el.querySelector('void-input[name="api_key_principal"]') as any).value).toBe('kim');
  });

  it("switches to everyone's keys and searches them", async () => {
    keys.push(key('bot', { principal: 'build-bot', scopes: null }));
    const el = await show();
    expect(row(el, 'bot')).toBeNull();
    el.querySelector('void-segmented-control')!.dispatchEvent(new CustomEvent('void-change', { bubbles: true, detail: { value: 'all' } }));
    await flushPromises();
    expect(row(el, 'bot').textContent).toContain('build-bot');
    expect(row(el, 'ci').textContent).toContain('You · agent-build');
    await type(el, 'api_key_filter', 'BUILD-BOT');
    expect([...el.querySelectorAll('[data-api-key]')].map((r) => r.getAttribute('data-api-key'))).toEqual(['bot']);
    await type(el, 'api_key_filter', 'zzz');
    expect(el.textContent).toContain('No API keys match the search.');
  });

  it('gives the reason when a key could not be created, and keeps the name', async () => {
    client.createApiKey.mockRejectedValue(new SharkfinError('HTTP 403: forbidden: principal is deactivated', 403));
    const el = await show();
    await click(button(el, 'Create API key'));
    expect(el.querySelector('void-alert')!.textContent).toBe('The API key could not be created. Forbidden: principal is deactivated.');
    expect(secret(el)).toBeNull();
    expect(client.listApiKeys).toHaveBeenCalledTimes(2);
  });

  it('revokes a key after asking, and keeps the question open on an error', async () => {
    client.revokeApiKey.mockRejectedValueOnce(new SharkfinError('HTTP 500: revoke api key failed', 500));
    const el = await show();
    await click(row(el, 'ci').querySelector('void-button'));
    expect(client.revokeApiKey).not.toHaveBeenCalled();
    expect(dialog(el).textContent).toContain('sfk_ci…');
    const confirm = () => click(dialog(el).querySelector('void-button[color="error"]'));
    await confirm();
    expect(dialog(el).querySelector('void-alert')!.textContent).toContain('could not be revoked');
    await confirm();
    expect(client.revokeApiKey).toHaveBeenLastCalledWith('ci');
    expect(dialog(el).hasAttribute('open')).toBe(false);
    expect(row(el, 'ci').querySelector('void-badge')!.textContent).toBe('Revoked');
    expect(row(el, 'ci').querySelector('void-button')).toBeNull();
  });

  it('says when the keys could not be loaded', async () => {
    client.listApiKeys.mockRejectedValue(new Error('offline'));
    const el = await show();
    expect(el.textContent).toContain('The API keys could not be loaded. Please try again.');
    expect(el.querySelector('void-skeleton')).toBeNull();
  });
});
