import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { render } from '@solidjs/web';
import { SharkfinError, type Webhook } from '@workfort/sharkfin-client';
import { createMockClient, flushPromises } from '../helpers';

let client: any;
vi.mock('../../src/client', () => ({ getClient: () => client, getApiBaseUrl: () => '' }));

import { WebhooksSettings } from '../../src/components/webhooks-settings';

let hooks: Webhook[];
let dispose: (() => void) | undefined;

async function show() {
  const el = document.createElement('div');
  dispose = render(() => <WebhooksSettings />, el);
  await flushPromises();
  return el;
}
async function click(target: Element | null | undefined) {
  target!.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
  await flushPromises();
}
async function type(el: Element, value: string) {
  el.querySelector('void-input[name="webhook_url"]')!.dispatchEvent(new CustomEvent('void-input', { bubbles: true, detail: { value } }));
  await flushPromises();
}
async function choose(select: Element, value: string) {
  select.dispatchEvent(new CustomEvent('void-change', { bubbles: true, detail: { value } }));
  await flushPromises();
}
const button = (el: Element, label: string) => [...el.querySelectorAll('void-button')].find((b) => b.textContent!.trim() === label);
const row = (el: Element, url: string) => el.querySelector(`[data-webhook="${url}"]`)!;
const prop = (el: Element, name: string) => el.getAttribute(name) ?? (el as any)[name];
const status = (el: Element) => el.querySelector('.sf-groups__status')!.textContent;
const urlError = (el: Element) => prop(el.querySelector('void-field')!, 'error') || '';

beforeEach(() => {
  hooks = [{ id: 'h1', url: 'https://a.test/1', format: 'legacy', active: true }];
  client = Object.assign(createMockClient(), {
    listWebhooks: vi.fn(async () => hooks),
    registerWebhook: vi.fn(async (url: string, format: string) => {
      const made = { id: `h${hooks.length + 1}`, url, format, active: true };
      hooks = [...hooks, made];
      return made;
    }),
    setWebhookFormat: vi.fn(async (id: string, format: string) => void (hooks = hooks.map((h) => (h.id === id ? { ...h, format } : h)))),
    deleteWebhook: vi.fn(async (id: string) => void (hooks = hooks.filter((h) => h.id !== id))),
  });
});
afterEach(() => dispose?.());

describe('WebhooksSettings', () => {
  it('says while it loads, that there are none, and that loading failed', async () => {
    let answer!: (list: Webhook[]) => void;
    client.listWebhooks.mockReturnValueOnce(new Promise((resolve) => (answer = resolve)));
    const el = await show();
    expect(el.textContent).toContain('Loading webhooks…');
    answer([]);
    await flushPromises();
    expect(el.textContent).not.toContain('Loading webhooks…');
    expect(el.textContent).toContain('No webhooks configured.');
    dispose!();
    client.listWebhooks.mockRejectedValue(new Error('offline'));
    const failed = await show();
    expect(failed.querySelector('void-alert')!.textContent).toBe('Could not load webhooks.');
    expect(failed.textContent).not.toContain('No webhooks configured.');
  });

  it('adds a webhook in the chosen format', async () => {
    const el = await show();
    await type(el, '  https://b.test/2 ');
    await click(button(el, 'Add webhook'));
    expect(client.registerWebhook).toHaveBeenLastCalledWith('https://b.test/2', 'proto');
    expect(status(el)).toBe('Webhook added.');
    expect(row(el, 'https://b.test/2')).toBeTruthy();
    expect(prop(el.querySelector('void-input')!, 'value')).toBe('');
    await choose(el.querySelector('void-select')!, 'legacy');
    await type(el, 'http://c.test');
    await click(button(el, 'Add webhook'));
    expect(client.registerWebhook).toHaveBeenLastCalledWith('http://c.test', 'legacy');
  });

  it.each(['', 'example.com/hook', 'ftp://a.test', 'http://', 'https:/a.test', 'javascript:alert(1)'])('refuses %j as a URL', async (bad) => {
    const el = await show();
    await type(el, bad);
    await click(button(el, 'Add webhook'));
    expect(urlError(el)).toBe('Enter a valid http:// or https:// URL.');
    expect(client.registerWebhook).not.toHaveBeenCalled();
    await type(el, 'https://ok.test');
    expect(urlError(el)).toBe('');
  });

  it("shows the server's reason for a refusal, and keeps the URL", async () => {
    client.registerWebhook.mockRejectedValue(new SharkfinError("HTTP 403: forbidden: outside users can't register webhooks", 403));
    const el = await show();
    await type(el, 'https://b.test');
    await click(button(el, 'Add webhook'));
    expect(el.querySelector('void-alert')!.textContent).toBe("Forbidden: outside users can't register webhooks.");
    expect(prop(el.querySelector('void-input')!, 'value')).toBe('https://b.test');
    expect(status(el)).toBe('');
  });

  it('changes the format, and puts it back when that fails', async () => {
    const el = await show();
    const select = row(el, 'https://a.test/1').querySelector('void-select') as HTMLElement & { value: string };
    client.setWebhookFormat.mockRejectedValueOnce(new SharkfinError('HTTP 404: webhook not found', 404));
    select.value = 'proto';
    await choose(select, 'proto');
    expect(select.value).toBe('legacy');
    expect(row(el, 'https://a.test/1').querySelector('void-alert')!.textContent).toBe('Webhook not found.');
    await choose(select, 'proto');
    expect(client.setWebhookFormat).toHaveBeenLastCalledWith('h1', 'proto');
    expect(status(el)).toBe('Webhook format updated.');
    expect(row(el, 'https://a.test/1').querySelector('void-alert')).toBeNull();
    // The same row, so that the focus stays.
    expect(row(el, 'https://a.test/1').querySelector('void-select')).toBe(select);
  });

  it('deletes after asking, and keeps the question open on an error', async () => {
    client.deleteWebhook.mockRejectedValueOnce(new SharkfinError('HTTP 500: delete webhook failed', 500));
    const el = await show();
    await click(button(row(el, 'https://a.test/1'), 'Delete'));
    const dialog = el.querySelector('.sf-settings-confirm')!;
    expect(dialog.querySelector('void-dialog-title')!.textContent).toBe('Delete webhook?');
    expect(dialog.textContent).toContain('Stop sending callbacks to https://a.test/1.');
    expect(client.deleteWebhook).not.toHaveBeenCalled();
    await click(button(dialog, 'Delete webhook'));
    expect(dialog.querySelector('void-alert')!.textContent).toBe('Delete webhook failed.');
    await click(button(dialog, 'Delete webhook'));
    expect(client.deleteWebhook).toHaveBeenLastCalledWith('h1');
    expect(dialog.hasAttribute('open')).toBe(false);
    expect(status(el)).toBe('Webhook deleted.');
    expect(el.textContent).toContain('No webhooks configured.');
  });
});
