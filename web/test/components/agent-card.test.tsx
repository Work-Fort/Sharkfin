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
