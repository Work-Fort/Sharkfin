// The cards of this build (agent, question, checklist) inside the Scope mount, on a host whose @voidable/ui is 0.48.0
// (what Scope ships now) while this build's @voidable/a2ui is 0.61.1: every card works once, nothing is missing
// and the console holds nothing but the known "does not satisfy the requirement" warning.
import { test, expect, type Page } from '@playwright/test';
import { getConfig, openScopeHost } from './scope-host';
import { request } from './files';

const tokens = () => getConfig().askTokens[test.info().project.name]!;
const user = (role: 'answerer' | 'asker') => `${role}-${test.info().project.name}`;
const CATALOG = 'https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json';

async function newChannel(): Promise<string> {
  const name = `scp-${Date.now().toString(36)}`;
  await request('channel_create', { name, public: true }, getConfig().adminToken);
  for (const t of Object.values(tokens())) await request('channel_join', { channel: name }, t);
  return name;
}

const KNOWN = /does not satisfy the requirement/;

function watchConsole(page: Page): string[] {
  const problems: string[] = [];
  page.on('console', (m) => {
    if ((m.type() === 'error' || m.type() === 'warning') && !KNOWN.test(m.text())) problems.push(`${m.type()}: ${m.text()}`);
  });
  return problems;
}

test('agent, question and checklist cards work in the Scope mount with @voidable/ui 0.48.0', async ({ page }) => {
  const channel = await newChannel();
  await request('send_message', {
    channel,
    body: 'agent link card',
    a2ui: [{
      version: '1.0',
      createSurface: {
        surfaceId: 'main',
        catalogId: CATALOG,
        components: [
          { id: 'root', component: 'Column', children: ['title', 'btn'] },
          { id: 'title', component: 'Text', text: 'A **card** an agent sent' },
          { id: 'btn', component: 'Button', child: 'label', action: { functionCall: { '@call': 'openUrl', args: { url: 'https://example.com/read' } } } },
          { id: 'label', component: 'Text', text: 'Read more' },
        ],
      },
    }],
  }, tokens().asker);
  await request('ask', { channel, question: 'Which one?', options: [{ label: 'Red' }, { label: 'Blue' }], for: [user('answerer')] }, tokens().asker);
  await request('ask', {
    channel, question: 'Release steps', options: [{ label: 'Tag' }, { label: 'Deploy' }], checklist: true, for: [user('answerer')],
  }, tokens().asker);

  const problems = watchConsole(page);
  const errors = await openScopeHost(page, { token: tokens().answerer, channel, scopeVoidable: true });

  // Agent card: the link prompt opens and cancels.
  const agent = page.locator('.sf-msg').filter({ has: page.locator('void-a2ui-surface') }).first();
  await expect(agent.locator('.sf-agent-card')).toHaveAttribute('data-agent-card-state', 'ready');
  await agent.locator('void-a2ui-surface').getByRole('button', { name: 'Read more' }).click();
  await expect(agent.getByTestId('agent-card-open-url')).toHaveText('https://example.com/read');
  await agent.locator('[data-action="cancel-open"]').click();
  await expect(agent.getByTestId('agent-card-open-url')).toHaveCount(0);

  // Question card: one answer.
  const question = page.locator('.sf-question').filter({ hasText: 'Which one?' });
  await question.getByRole('button', { name: 'B: Blue' }).click();
  await question.getByRole('button', { name: 'Send now' }).click();
  await expect(question).toHaveAttribute('data-question-state', 'answered');

  // Checklist card: both items.
  const list = page.locator('.sf-question--checklist');
  await list.locator('void-checkbox', { hasText: 'A: Tag' }).click();
  await expect(list.locator('[data-checklist-progress]')).toHaveText('1 / 2 completed');
  await list.locator('void-checkbox', { hasText: 'B: Deploy' }).click();
  await expect(list).toHaveAttribute('data-question-state', 'answered');

  // No element inside the cards is left undefined by the older library (a part such as void-card-body is styled by its parent element, which must be defined).
  const undefinedTags = await page.evaluate(() =>
    [...new Set([...document.querySelectorAll('.sf-agent-card *, .sf-question *, void-a2ui-surface *')].filter((e) => e.localName.includes('-') && !customElements.get(e.localName) && !customElements.get(e.localName.replace(/-[^-]+$/, ''))).map((e) => e.localName))],
  );
  expect(undefinedTags).toEqual([]);
  expect(errors).toEqual([]);
  expect(problems).toEqual([]);
});
