// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, vi, afterEach } from 'vitest';
import { createSignal } from 'solid-js';
import { render } from 'solid-js/web';
import '@voidable/ui';

vi.mock('@voidable/a2ui/styles.css', () => ({}));
import type { Prompt, PromptResponse } from '@workfort/sharkfin-client';
import { QuestionCard, loadQuestionSurface } from '../../src/components/question-card';

const prompt: Prompt = {
  kind: 'question',
  mode: 'single',
  question: 'Which cadence?',
  options: [
    { id: 'A', label: 'Ship first' },
    { id: 'B', label: 'Bundle' },
  ],
  for: ['kazw'],
  other: true,
};

let dispose: (() => void) | undefined;
afterEach(() => {
  dispose?.();
  document.body.innerHTML = '';
});

async function mount(props: Partial<Parameters<typeof QuestionCard>[0]> = {}) {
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
        fallback={<p class="fallback">plain text</p>}
        {...props}
      />
    ),
    el,
  );
  await loadQuestionSurface();
  await new Promise((r) => setTimeout(r, 20));
  return el;
}

function act(el: HTMLElement, name: string, context: Record<string, unknown>) {
  el.querySelector('void-a2ui-surface')!.dispatchEvent(
    new CustomEvent('void-a2ui-action', { detail: { name, context }, bubbles: true }),
  );
}

describe('QuestionCard', () => {
  it('mounts a strict surface without password fields', async () => {
    const el = await mount({ onAnswer: vi.fn() });
    const surface = el.querySelector('void-a2ui-surface') as HTMLElement & { strict: boolean; allowPasswordFields: boolean };
    expect(surface).not.toBeNull();
    expect(surface.strict).toBe(true);
    expect(surface.allowPasswordFields).toBe(false);
    expect(el.querySelector('[role="group"]')?.getAttribute('aria-label')).toBe('Question: Which cadence?');
  });

  it('one click answers; a double click sends once', async () => {
    let resolve!: (v: unknown) => void;
    const onAnswer = vi.fn(() => new Promise((r) => (resolve = r)));
    const el = await mount({ onAnswer: onAnswer as never });
    act(el, 'choose', { choice: 'A' });
    act(el, 'choose', { choice: 'A' });
    expect(onAnswer).toHaveBeenCalledTimes(1);
    expect(onAnswer).toHaveBeenCalledWith(7, { choices: ['A'] });
    expect(el.querySelector('.sf-question')?.getAttribute('data-question-state')).toBe('sending');
    resolve({ response: { messageId: 7, responder: 'kazw', choices: ['A'], respondedAt: '2026-12-16T12:00:00Z' } });
    await new Promise((r) => setTimeout(r, 0));
    expect(el.querySelector('.sf-question')?.getAttribute('data-question-state')).toBe('answered');
    expect(el.textContent).toContain('Answered by @kazw');
  });

  it('shows why sending failed and allows a retry', async () => {
    const onAnswer = vi.fn().mockRejectedValueOnce(new Error('offline')).mockResolvedValueOnce({});
    const el = await mount({ onAnswer });
    act(el, 'choose', { choice: 'B' });
    await new Promise((r) => setTimeout(r, 0));
    expect(el.querySelector('[role="alert"]')?.textContent).toContain('offline');
    act(el, 'choose', { choice: 'B' });
    expect(onAnswer).toHaveBeenCalledTimes(2);
  });

  it('a conflict shows the answer that won', async () => {
    const won: PromptResponse = { messageId: 7, responder: 'ann', choices: ['B'], respondedAt: '2026-12-16T12:00:00Z' };
    const el = await mount({ onAnswer: vi.fn().mockResolvedValue({ response: won, conflict: true }) });
    act(el, 'choose', { choice: 'A' });
    await new Promise((r) => setTimeout(r, 0));
    expect(el.textContent).toContain('Answered by @ann');
    expect(el.textContent).toContain('Someone else answered first.');
  });

  it('is read-only with who it is for when the viewer may not answer', async () => {
    const onAnswer = vi.fn();
    const el = await mount({ currentUsername: 'bob', onAnswer });
    expect(el.textContent).toContain('For @kazw to answer.');
    act(el, 'choose', { choice: 'A' });
    expect(onAnswer).not.toHaveBeenCalled();
  });

  it('locks when an answer arrives (history or another window)', async () => {
    const [responses, setResponses] = createSignal<PromptResponse[] | undefined>();
    const onAnswer = vi.fn();
    const el = document.createElement('div');
    document.body.appendChild(el);
    dispose = render(
      () => (
        <QuestionCard messageId={7} prompt={prompt} responses={responses()} currentUsername="kazw" currentUserType="user"
          group="g" onAnswer={onAnswer} fallback={<p>plain</p>} />
      ),
      el,
    );
    await loadQuestionSurface();
    await new Promise((r) => setTimeout(r, 20));
    setResponses([{ messageId: 7, responder: 'kazw', choices: ['B'], respondedAt: '2026-12-16T12:00:00Z' }]);
    expect(el.querySelector('.sf-question')?.getAttribute('data-question-state')).toBe('answered');
    act(el, 'choose', { choice: 'A' });
    expect(onAnswer).not.toHaveBeenCalled();
    expect(el.textContent).toContain('B: Bundle');
  });
});
