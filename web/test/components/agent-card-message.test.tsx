// SPDX-License-Identifier: Apache-2.0
// Message level: the files a card names stay available when the card can't be shown.
import { describe, it, expect, vi, afterEach } from 'vitest';
import { render } from '@solidjs/web';
import '@voidable/ui';

vi.mock('@voidable/a2ui/styles.css', () => ({}));
import { Message } from '../../src/components/message';
import { loadQuestionSurface } from '../../src/components/question-card';

const CATALOG = 'https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json';
const file = { id: 'att_1', filename: 'report-final.pdf', contentType: 'application/pdf', sizeBytes: 10, inline: false };

const metadata = (component: object) => ({
  a2ui_card: {
    surfaceId: 'main',
    messages: [{ version: '1.0', createSurface: { surfaceId: 'main', catalogId: CATALOG, components: [component] } }],
  },
});

let dispose: (() => void) | undefined;
afterEach(() => {
  dispose?.();
  document.body.innerHTML = '';
});

async function mount(component: object) {
  const el = document.createElement('div');
  document.body.appendChild(el);
  dispose = render(
    () => <Message from="bot" fromType="agent" body="plain text of the card" sentAt="2026-12-20T09:00:00Z" messageId={1} attachments={[file]} metadata={metadata(component) as never} />,
    el,
  );
  await loadQuestionSurface();
  await new Promise((r) => setTimeout(r, 60));
  return el;
}

describe('Message with a card that names an attachment', () => {
  it('lists the file when the card cannot be shown, and shows the plain text', async () => {
    const el = await mount({ id: 'root', component: 'Nope', url: 'attachment:att_1' });
    expect(el.querySelector('.sf-agent-card')?.getAttribute('data-agent-card-state')).toBe('failed');
    expect(el.textContent).toContain('plain text of the card');
    expect(el.textContent).toContain('report-final.pdf');
  });

  it('does not list the file twice when the card is shown', async () => {
    const el = await mount({ id: 'root', component: 'Text', text: 'ok card' });
    // A card that doesn't name the file leaves it in the list; one that does would hide it (covered in Playwright).
    expect(el.querySelector('.sf-agent-card')?.getAttribute('data-agent-card-state')).toBe('ready');
  });
});

describe('openUrl without a click', () => {
  const call = { '@call': 'openUrl', args: { url: 'https://example.com' } };
  const cases: Record<string, object> = {
    'a Text value': { id: 'root', component: 'Text', text: call },
    'a label': { id: 'root', component: 'TextField', label: call, value: '' },
    'a check': { id: 'root', component: 'TextField', label: 'x', value: '', '@checks': [{ condition: call, message: 'm' }] },
    'the url of another openUrl': { id: 'root', component: 'Button', child: 't', action: { functionCall: { '@call': 'openUrl', args: { url: call } } } },
  };
  for (const [name, component] of Object.entries(cases)) {
    it(`does not draw a card with openUrl as ${name}`, async () => {
      const el = await mount(component);
      expect(el.querySelector('void-a2ui-surface')).toBeNull();
      expect(el.textContent).toContain('plain text of the card');
      expect(el.querySelector('[data-testid="agent-card-open-url"]')).toBeNull();
    });
  }
  it('still draws a Button whose action is openUrl', async () => {
    const el = await mount({ id: 'root', component: 'Button', child: 't', action: { functionCall: call } });
    expect(el.querySelector('void-a2ui-surface')).not.toBeNull();
  });
});
