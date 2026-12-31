// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, vi, afterEach } from 'vitest';
import { render } from '@solidjs/web';
import '@voidable/ui';

vi.mock('@voidable/a2ui/styles.css', () => ({}));
import { AgentCard } from '../../src/components/agent-card';
import { loadQuestionSurface } from '../../src/components/question-card';
import type { AgentCard as Card } from '../../src/lib/agent-card';

const card = (text: string, surfaceId = 'main'): Card => ({
  surfaceId,
  messages: [{ version: '1.0', createSurface: { surfaceId, catalogId: 'https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json', components: [{ id: 'root', component: 'Text', text }] } }],
});

let disposers: (() => void)[] = [];
afterEach(() => {
  disposers.forEach((d) => d());
  disposers = [];
  document.body.innerHTML = '';
});

async function mount(c: Card) {
  const el = document.createElement('div');
  document.body.appendChild(el);
  disposers.push(render(() => <AgentCard card={c} group="message-1" fallback={<p class="fallback">plain text</p>} />, el));
  await loadQuestionSurface();
  await new Promise((r) => setTimeout(r, 30));
  return el;
}

describe('AgentCard', () => {
  it('mounts a strict surface without password fields', async () => {
    const el = await mount(card('hello card'));
    const s = el.querySelector('void-a2ui-surface') as HTMLElement & { strict: boolean; allowPasswordFields: boolean };
    expect(s.strict).toBe(true);
    expect(s.allowPasswordFields).toBe(false);
    expect(el.textContent).toContain('hello card');
    expect(el.querySelector('.sf-agent-card')?.getAttribute('data-agent-card-state')).toBe('ready');
  });

  it('two messages with the same surfaceId do not affect each other', async () => {
    const a = await mount(card('first card'));
    const b = await mount(card('second card'));
    expect(a.textContent).toContain('first card');
    expect(a.textContent).not.toContain('second card');
    expect(b.textContent).toContain('second card');
  });

  it('shows the plain text when the card cannot be rendered', async () => {
    const bad: Card = { surfaceId: 'main', messages: [{ version: '1.0', createSurface: { surfaceId: 'main', components: [{ id: 'root', component: 'Nope' }] } }] };
    const el = await mount(bad);
    expect(el.querySelector('.fallback')).not.toBeNull();
  });
});

describe('AgentCard media', () => {
  it('never loads remote media, even when the server would have refused it', async () => {
    const url = 'https://tracker.example/pixel';
    const c: Card = {
      surfaceId: 'main',
      messages: [{
        version: '1.0',
        createSurface: {
          surfaceId: 'main',
          catalogId: 'https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json',
          components: [
            { id: 'root', component: 'Column', children: ['i', 'v', 'a'] },
            { id: 'i', component: 'Image', url },
            { id: 'v', component: 'Video', url },
            { id: 'a', component: 'AudioPlayer', url },
          ],
        },
      }],
    };
    const el = await mount(c);
    expect(el.querySelector('.sf-agent-card')?.getAttribute('data-agent-card-state')).toBe('ready');
    const walk = (root: ParentNode): Element[] => {
      const out: Element[] = [];
      for (const n of root.querySelectorAll('*')) {
        out.push(n);
        if (n.shadowRoot) out.push(...walk(n.shadowRoot));
      }
      return out;
    };
    const media = walk(el).filter((n) => ['IMG', 'VIDEO', 'AUDIO', 'SOURCE'].includes(n.tagName));
    for (const n of media) {
      expect(n.getAttribute('src') ?? '').not.toContain('tracker.example');
    }
    expect(el.innerHTML).not.toContain('tracker.example');
  });
});

describe('AgentCard openUrl', () => {
  const link = (url: unknown): Card => ({
    surfaceId: 'main',
    messages: [{ version: '1.0', createSurface: { surfaceId: 'main', catalogId: 'https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json', components: [
      { id: 'root', component: 'Button', child: 't', action: { functionCall: { '@call': 'openUrl', args: { url } } } },
      { id: 't', component: 'Text', text: 'Go' },
    ] } }],
  });
  const surface = (el: HTMLElement) => el.querySelector('void-a2ui-surface') as HTMLElement;
  const fire = (el: HTMLElement, url: unknown) => {
    const ev = new CustomEvent('void-a2ui-open-url', { detail: { url, surfaceId: 'main' }, bubbles: true, composed: true, cancelable: true });
    surface(el).dispatchEvent(ev);
    return ev;
  };

  it('shows the address, cancels without opening, and opens once on agreement', async () => {
    const open = vi.spyOn(window, 'open').mockReturnValue(null);
    const el = await mount(link('https://example.com/a'));
    expect(fire(el, 'https://example.com/a').defaultPrevented).toBe(true);
    await new Promise((r) => setTimeout(r, 10));
    expect(el.querySelector('[data-testid="agent-card-open-url"]')?.textContent).toBe('https://example.com/a');
    (el.querySelector('[data-action="cancel-open"]') as HTMLElement).dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
    await new Promise((r) => setTimeout(r, 10));
    expect(el.querySelector('[data-testid="agent-card-open-url"]')).toBeNull();
    expect(open).not.toHaveBeenCalled();
    fire(el, 'https://example.com/a');
    await new Promise((r) => setTimeout(r, 10));
    (el.querySelector('[data-action="confirm-open"]') as HTMLElement).dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
    expect(open).toHaveBeenCalledTimes(1);
    expect(open).toHaveBeenCalledWith('https://example.com/a', '_blank', 'noopener,noreferrer');
    open.mockRestore();
  });

  it.each(['javascript:alert(1)', 'data:text/html,x', 'file:///etc/passwd', 'mailto:a@b.example', '/relative', 5, undefined])('never offers %s', async (bad) => {
    const open = vi.spyOn(window, 'open').mockReturnValue(null);
    const el = await mount(link('https://example.com/'));
    expect(fire(el, bad).defaultPrevented).toBe(true);
    await new Promise((r) => setTimeout(r, 10));
    expect(el.querySelector('[data-testid="agent-card-open-url"]')).toBeNull();
    expect(open).not.toHaveBeenCalled();
    open.mockRestore();
  });

  it('sends nothing to the agent for an action or a void-a2ui-message', async () => {
    const fetchSpy = vi.spyOn(globalThis, 'fetch');
    const c: Card = { surfaceId: 'main', messages: [{ version: '1.0', createSurface: { surfaceId: 'main', components: [
      { id: 'root', component: 'Button', child: 't', action: { event: { name: 'go' } } },
      { id: 't', component: 'Text', text: 'Go' },
    ] } }] };
    const el = await mount(c);
    surface(el)?.dispatchEvent(new CustomEvent('void-a2ui-message', { detail: { message: { version: '1.0', action: { name: 'go' } } }, bubbles: true, composed: true }));
    surface(el)?.querySelector('void-button')?.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
    await new Promise((r) => setTimeout(r, 20));
    expect(fetchSpy).not.toHaveBeenCalled();
    fetchSpy.mockRestore();
  });
});

describe('AgentCard lookups', () => {
  it("draws a card that names a catalog of its agent", async () => {
    const errors: unknown[] = [];
    const seen = (e: Event) => errors.push((e as CustomEvent).detail);
    document.addEventListener('void-a2ui-error', seen);
    const call = { '@call': 'lookupCustomer', catalogId: 'https://agents.example.com/orders.json', args: { query: { '@path': '/q' } } };
    const el = await mount({
      surfaceId: 'main',
      messages: [{ version: '1.0', createSurface: { surfaceId: 'main', catalogId: 'https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json', dataModel: { q: '' }, components: [
        { id: 'root', component: 'Column', children: ['q', 'found', 'look'] },
        { id: 'q', component: 'TextField', label: 'Customer', value: { '@path': '/q' } },
        { id: 'found', component: 'Text', text: call },
        { id: 'look', component: 'Button', child: 't', action: { functionCall: call } },
        { id: 't', component: 'Text', text: 'Look up' },
      ] } }],
    } as never);
    document.removeEventListener('void-a2ui-error', seen);
    expect(errors).toEqual([]);
    expect(el.querySelector('.sf-agent-card')?.getAttribute('data-agent-card-state')).toBe('ready');
    expect(el.textContent).toContain('Look up');
  });
});
