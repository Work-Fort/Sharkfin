// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, vi, afterEach } from 'vitest';
import { createSignal, flush } from 'solid-js';
import { render } from '@solidjs/web';
import '@voidable/ui';

vi.mock('@voidable/a2ui/styles.css', () => ({}));
import type { Prompt, PromptResponse } from '@workfort/sharkfin-client';
import { resetDrafts } from '../../src/lib/drafts';
import { QuestionCard } from '../../src/components/question-card';

const prompt: Prompt = {
  kind: 'question',
  mode: 'single',
  question: 'Is this right?',
  options: [
    { id: 'A', label: 'Approve', allowNote: true },
    { id: 'B', label: 'Send back', allowNote: true, requiresNote: true },
  ],
  for: ['kazw'],
  header: { title: 'Errors below fields', subtitle: 'Workflows', icon: 'workflow', actionUrl: '/flow/items/1' },
  steps: [
    { label: 'Drawing', state: 'done' },
    { label: 'Decision', state: 'current' },
  ],
};
const answer: PromptResponse = { id: 3, messageId: 7, responder: 'kazw', choices: ['A'], respondedAt: '2026-12-16T12:00:00Z' };

let dispose: (() => void) | undefined;
afterEach(() => {
  dispose?.();
  document.body.innerHTML = '';
  resetDrafts();
});

async function mount(props: () => Partial<Parameters<typeof QuestionCard>[0]> = () => ({})) {
  const el = document.createElement('div');
  document.body.appendChild(el);
  dispose = render(
    () => (
      <QuestionCard
        messageId={7}
        prompt={prompt}
        currentUsername="kazw"
        currentUserType="user"
        group="message-7"
        displayNameOf={(u) => (u === 'kazw' ? 'Kaz' : u)}
        fallback={<p>plain</p>}
        {...props()}
      />
    ),
    el,
  );
  await settle();
  return el.querySelector<HTMLElement>('.sf-decision')!;
}
const settle = async () => {
  flush();
  await new Promise((r) => setTimeout(r, 20));
};
const press = async (card: HTMLElement, label: string) => {
  [...card.querySelectorAll<HTMLElement>('void-button')].find((b) => b.textContent!.trim() === label)!.click();
  await settle();
};
const write = async (card: HTMLElement, value: string) => {
  const field = card.querySelector('textarea')!;
  field.value = value;
  field.dispatchEvent(new Event('input', { bubbles: true }));
  await settle();
};

describe('DecisionCard', () => {
  it('shows the header, the steps and one way forward', async () => {
    const card = await mount(() => ({ onAnswer: vi.fn() }));
    expect(card.querySelector('.sf-decision__title')!.textContent).toBe('Errors below fields');
    expect(card.querySelector('.sf-decision__open a')!.getAttribute('href')).toBe('/flow/items/1');
    expect([...card.querySelectorAll('.sf-decision__step')].map((s) => s.getAttribute('data-state'))).toEqual(['done', 'current']);
    expect([...card.querySelectorAll('[data-option]')].map((b) => [b.textContent!.trim(), b.getAttribute('variant')])).toEqual([
      ['Send back', 'outline'],
      ['Approve', 'outline'],
    ]);
  });

  it('does not link to an unsafe address', async () => {
    for (const actionUrl of ['javascript:alert(1)', '//x.example/', 'http://x.example/']) {
      const card = await mount(() => ({ prompt: { ...prompt, header: { ...prompt.header!, actionUrl } } }));
      expect(card.querySelector('a[href]'), actionUrl).toBeNull();
      dispose!();
    }
  });

  it('keeps the card open until a required note is written', async () => {
    const onAnswer = vi.fn(async () => ({ response: { ...answer, choices: ['B'], note: 'Name it' } }));
    const card = await mount(() => ({ onAnswer: onAnswer as never }));
    await write(card, '  ');
    await press(card, 'Send back');
    expect(card.textContent).toContain('Say what should change');
    expect(document.activeElement).toBe(card.querySelector('textarea'));
    expect(card.dataset.questionState).toBe('open');
    await write(card, ' Name it ');
    expect(card.textContent).not.toContain('Say what should change');
    await press(card, 'Send back');
    await press(card, 'Send now');
    expect(onAnswer.mock.calls).toEqual([[7, { choices: ['B'], note: 'Name it' }]]);
    expect(card.dataset.questionState).toBe('answered');
  });

  it('approves with and without a note', async () => {
    for (const note of ['', 'Nice']) {
      const onAnswer = vi.fn(async () => ({ response: answer }));
      const card = await mount(() => ({ onAnswer: onAnswer as never }));
      if (note) await write(card, note);
      await press(card, 'Approve');
      await press(card, 'Send now');
      expect(onAnswer.mock.calls).toEqual([[7, note ? { choices: ['A'], note } : { choices: ['A'] }]]);
      dispose!();
    }
  });

  it('keeps the note when sending fails', async () => {
    const card = await mount(() => ({ onAnswer: vi.fn(async () => Promise.reject(new Error('offline'))) as never }));
    await write(card, 'Nice');
    await press(card, 'Approve');
    await press(card, 'Send now');
    expect(card.querySelector('[role="alert"]')!.textContent).toContain('offline');
    expect(card.querySelector('textarea')!.value).toBe('Nice');
  });

  it('shows the note of an answer below the outcome, in full once opened', async () => {
    const card = await mount(() => ({ responses: [{ ...answer, note: 'Nice\nwork' }] }));
    const given = () => card.querySelector<HTMLElement>('.sf-decision__given')!;
    for (const clamped of ['true', undefined]) {
      expect(given().textContent).toBe('Nice\nwork');
      expect(given().previousElementSibling!.classList).toContain('sf-decision__outcome');
      expect(given().dataset.clamped).toBe(clamped);
      card.querySelector<HTMLButtonElement>('button.sf-decision__toggle')!.click();
      await settle();
    }
  });

  it('keeps the dots between the parts of the line below the title', async () => {
    const card = await mount(() => ({ prompt: { ...prompt, header: { ...prompt.header!, subtitle: 'Workflows · Design review · wi_1' } } }));
    expect(card.querySelector('.sf-decision__subtitle')!.textContent).toBe('Workflows · Design review · wi_1');
    expect([...card.querySelectorAll('.sf-decision__part')].map((p) => p.querySelector('.sf-decision__part-dot') !== null)).toEqual([false, true, true]);
  });

  it('only says who it waits for when somebody else decides', async () => {
    const card = await mount(() => ({ currentUsername: 'bob', onAnswer: vi.fn() }));
    expect(card.textContent).toContain('Waiting for Kaz');
    expect(card.querySelector('textarea, [data-option]')).toBeNull();
  });

  it('folds when answered, follows the outcome, and opens again', async () => {
    const [responses, setResponses] = createSignal<PromptResponse[]>([answer]);
    const [who, setWho] = createSignal('kazw');
    const card = await mount(() => ({ responses: responses(), currentUsername: who() }));
    const said = () => card.querySelector('.sf-decision__outcome')!.textContent!.trim();
    expect(said()).toBe('You answered Approve');
    setWho('bob');
    await settle();
    expect(said()).toBe('Answered by Kaz: Approve');
    setWho('kazw');
    expect(card.textContent).not.toContain('Is this right?');

    setResponses([{ ...answer, outcome: { verb: 'approved', detail: 'It moved to Build.', steps: [{ label: 'Build', state: 'current' }] } }]);
    await settle();
    expect(said()).toBe('You approved this. It moved to Build.');
    setResponses([{ ...answer, outcome: { verb: 'sent back' } }]);
    await settle();
    expect(said()).toBe('You sent this back');
    expect(card.querySelector('.sf-decision__outcome')!.getAttribute('data-tone')).toBe('success');
    setResponses([{ ...answer, outcome: { verb: 'approved', detail: 'It moved to Build.', steps: [{ label: 'Build', state: 'current' }] } }]);
    await settle();
    expect([...card.querySelectorAll('.sf-decision__step-label')].map((s) => s.textContent)).toEqual(['Build']);
    setWho('bob');
    await settle();
    expect(said()).toBe('Kaz approved this. It moved to Build.');

    const title = card.querySelector<HTMLButtonElement>('button.sf-decision__toggle')!;
    title.click();
    await settle();
    expect(title.getAttribute('aria-expanded')).toBe('true');
    expect(card.textContent).toContain('Is this right?');
    title.click();
    await settle();
    expect(card.textContent).not.toContain('Is this right?');
  });
});
