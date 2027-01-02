// SPDX-License-Identifier: Apache-2.0
// The note's renderer on a question card, given what an agent can set on an A2UI TextField.
import { describe, it, expect, vi, afterEach } from 'vitest';
import { render } from '@solidjs/web';
import '@voidable/ui';

vi.mock('@voidable/a2ui/styles.css', () => ({}));
import type { Prompt } from '@workfort/sharkfin-client';
import { QuestionCard, loadQuestionSurface } from '../../src/components/question-card';
import { QUESTION_CATALOG_ID, QUESTION_SURFACE_ID } from '../../src/lib/question';

const prompt: Prompt = { kind: 'question', mode: 'single', question: 'Notes?', options: [{ id: 'A', label: 'Approve' }], for: ['kazw'], other: true };
type Surface = HTMLElement & { payload: unknown; updateComplete: Promise<unknown> };

let dispose: (() => void) | undefined;
afterEach(() => {
  dispose?.();
  document.body.innerHTML = '';
});

/** A question card whose surface shows one long TextField with `extra` properties. */
async function field(extra: Record<string, unknown>) {
  const el = document.createElement('div');
  document.body.appendChild(el);
  dispose = render(
    () => <QuestionCard messageId={7} prompt={prompt} currentUsername="kazw" currentUserType="user" group="message-7" fallback={<p />} onAnswer={vi.fn()} />,
    el,
  );
  await loadQuestionSurface();
  await vi.waitFor(() => expect(el.querySelector('void-a2ui-surface textarea')).not.toBeNull());
  const surface = el.querySelector('void-a2ui-surface') as Surface;
  surface.payload = [
    { version: 'v0.9', deleteSurface: { surfaceId: QUESTION_SURFACE_ID } },
    { version: 'v0.9', createSurface: { surfaceId: 'agent', catalogId: QUESTION_CATALOG_ID } },
    {
      version: 'v0.9',
      updateComponents: {
        surfaceId: 'agent',
        components: [{ id: 'root', component: 'TextField', variant: 'longText', label: 'Notes', value: { path: '/note' }, ...extra }],
      },
    },
    { version: 'v0.9', updateDataModel: { surfaceId: 'agent', path: '/', value: { note: '' } } },
  ];
  await surface.updateComplete;
  await new Promise((r) => setTimeout(r, 30));
  return { surface, input: surface.querySelector('textarea')! };
}

describe('the note field', () => {
  it('says what it is for while it is empty, also after it is drawn again', async () => {
    const { surface, input } = await field({});
    expect(input.placeholder).toBe('Notes');
    (surface as unknown as { processPayload(p: unknown[]): void }).processPayload([
      { version: 'v0.9', updateDataModel: { surfaceId: 'agent', path: '/note', value: 'typed' } },
    ]);
    await surface.updateComplete;
    await new Promise((r) => setTimeout(r, 20));
    expect(surface.querySelector('textarea')!.placeholder).toBe('Notes');
  });

  it('exposes the accessibility label and description set on the TextField', async () => {
    const { input } = await field({ accessibility: { label: 'Notes on the cut', description: 'Enter sends it' } });
    expect(input.getAttribute('aria-label')).toBe('Notes on the cut');
    expect(input.getAttribute('aria-description')).toBe('Enter sends it');
  });

  it('shows the message of a failed check', async () => {
    const { surface } = await field({
      checks: [{ condition: { call: 'required', args: { value: { path: '/note' } } }, message: 'Write a note first.' }],
    });
    expect(surface.textContent).toContain('Write a note first.');
  });

  it('grows from 1 to 6 lines, also after it is drawn again', async () => {
    const { surface } = await field({});
    const rows = () => ['rows', 'max-rows'].map((a) => surface.querySelector('void-textarea')!.getAttribute(a));
    expect(rows()).toEqual(['1', '6']);
    (surface as unknown as { processPayload(p: unknown[]): void }).processPayload([
      { version: 'v0.9', updateDataModel: { surfaceId: 'agent', path: '/note', value: 'typed' } },
    ]);
    await surface.updateComplete;
    await vi.waitFor(() => expect(surface.querySelector('textarea')!.value).toBe('typed'));
    expect(rows()).toEqual(['1', '6']);
  });

  it('sends on Enter and with its arrow: not with Shift, and not the Enter that ends an IME composition', async () => {
    const { surface, input } = await field({});
    const sent: unknown[] = [];
    surface.addEventListener('void-a2ui-submit', (e) => sent.push((e as CustomEvent<{ value: string }>).detail.value));
    const press = (init: KeyboardEventInit) => {
      const e = new KeyboardEvent('keydown', { key: 'Enter', bubbles: true, composed: true, cancelable: true, ...init });
      input.dispatchEvent(e);
      return e.defaultPrevented;
    };
    input.value = 'one';
    expect(press({ shiftKey: true })).toBe(false);
    expect(press({ isComposing: true })).toBe(false);
    expect(sent).toEqual([]);
    expect(press({})).toBe(true);
    expect(sent).toEqual(['one']);
    input.value = 'two';
    surface.querySelector<HTMLElement>('[data-note-send]')!.dispatchEvent(new CustomEvent('void-click'));
    expect(sent).toEqual(['one', 'two']);
  });
});
