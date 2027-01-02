// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, vi, afterEach } from 'vitest';
import { createSignal, flush, onCleanup } from 'solid-js';
import { render } from '@solidjs/web';
import '@voidable/ui';

vi.mock('@voidable/a2ui/styles.css', () => ({}));
import type { Attachment, ChecklistItemState, Prompt, PromptResponse } from '@workfort/sharkfin-client';
import { QuestionCard, loadQuestionSurface } from '../../src/components/question-card';
import { readPreferences } from '../../src/lib/preferences';
import { clearNote } from '../../src/lib/question-note';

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

/** Opens an answered card again. */
async function details(el: HTMLElement) {
  flush();
  el.querySelector<HTMLElement>('void-button.sf-question__toggle')!.click();
  flush();
  await new Promise((r) => setTimeout(r, 20));
}

/** Skips the Undo time of a one-tap answer, from the card's Send now or the one in `scope`. */
function sendNow(el: HTMLElement, scope = '.sf-question > .sf-question__waiting') {
  flush();
  [...el.querySelectorAll<HTMLElement>(`${scope} void-button`)].find((b) => b.textContent!.trim() === 'Send now')!.click();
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
    expect(onAnswer).not.toHaveBeenCalled();
    sendNow(el);
    expect(onAnswer).toHaveBeenCalledTimes(1);
    expect(onAnswer).toHaveBeenCalledWith(7, { choices: ['A'] });
    expect(el.querySelector('.sf-question')?.getAttribute('data-question-state')).toBe('sending');
    resolve({ response: { messageId: 7, responder: 'kazw', choices: ['A'], respondedAt: '2026-12-16T12:00:00Z' } });
    await new Promise((r) => setTimeout(r, 0));
    expect(el.querySelector('.sf-question')?.getAttribute('data-question-state')).toBe('answered');
    expect(el.querySelector('[role="status"]')?.textContent).toMatch(/^You answered\s+A: Ship first$/);
  });

  it('sends once for two actions in the same task, before Solid has applied `sending`', async () => {
    const onAnswer = vi.fn(() => new Promise(() => {}));
    const el = await mount({ onAnswer: onAnswer as never });
    // Both actions fire from one listener, with no microtask checkpoint between them.
    const both = () => {
      act(el, 'choose', { choice: 'A' });
      act(el, 'choose', { choice: 'B' });
    };
    document.addEventListener('sf-test-both', both);
    try {
      document.dispatchEvent(new Event('sf-test-both'));
    } finally {
      document.removeEventListener('sf-test-both', both);
    }
    sendNow(el);
    expect(onAnswer).toHaveBeenCalledTimes(1);
    expect(onAnswer).toHaveBeenCalledWith(7, { choices: ['A'] });
  });

  it('shows why sending failed and allows a retry', async () => {
    const onAnswer = vi.fn().mockRejectedValueOnce(new Error('offline')).mockResolvedValueOnce({});
    const el = await mount({ onAnswer });
    act(el, 'choose', { choice: 'B' });
    sendNow(el);
    await new Promise((r) => setTimeout(r, 0));
    expect(el.querySelector('[role="alert"]')?.textContent).toContain('offline');
    act(el, 'choose', { choice: 'B' });
    sendNow(el);
    expect(onAnswer).toHaveBeenCalledTimes(2);
  });

  it('a conflict shows the answer that won', async () => {
    const won: PromptResponse = { messageId: 7, responder: 'ann', choices: ['B'], respondedAt: '2026-12-16T12:00:00Z' };
    const el = await mount({ onAnswer: vi.fn().mockResolvedValue({ response: won, conflict: true }) });
    act(el, 'choose', { choice: 'A' });
    sendNow(el);
    await new Promise((r) => setTimeout(r, 0));
    expect(el.textContent).toContain('Answered by @ann');
    expect(el.textContent).toContain('Someone else answered first.');
  });

  const withdrawal: PromptResponse = {
    messageId: 7, responder: 'ann', choices: [], respondedAt: '2026-12-16T12:00:00Z', withdrawn: true, reason: 'Wrong channel',
  };

  it('a withdrawn question locks with who and why, no option chosen', async () => {
    const onAnswer = vi.fn();
    const el = await mount({ responses: [withdrawal], onAnswer });
    expect(el.querySelector('.sf-question')?.getAttribute('data-question-state')).toBe('withdrawn');
    expect(el.querySelector('[role="status"]')?.textContent).toMatch(/^Withdrawn by @ann at .+: Wrong channel$/);
    expect(el.textContent).not.toContain('Answered');
    expect(JSON.stringify((el.querySelector('void-a2ui-surface') as unknown as { payload: unknown }).payload)).not.toContain('chosen');
    act(el, 'choose', { choice: 'A' });
    expect(onAnswer).not.toHaveBeenCalled();
  });

  it('a withdrawal without a reason ends after the time', async () => {
    const el = await mount({ responses: [{ ...withdrawal, reason: undefined }], onAnswer: vi.fn() });
    expect(el.querySelector('[role="status"]')?.textContent).not.toMatch(/: ?$/);
  });

  it('a withdrawn checklist says so', async () => {
    const el = await mount({ prompt: { ...prompt, kind: 'checklist', mode: 'checklist' }, responses: [withdrawal], onToggleChecklist: vi.fn() });
    expect(el.textContent).toContain('Withdrawn by @ann');
    expect(el.textContent).not.toContain('Resolved by');
  });

  it('a late answer to a withdrawn question shows the withdrawal', async () => {
    const el = await mount({ onAnswer: vi.fn().mockResolvedValue({ response: withdrawal, conflict: true }) });
    act(el, 'choose', { choice: 'A' });
    sendNow(el);
    await new Promise((r) => setTimeout(r, 0));
    expect(el.textContent).toContain('Withdrawn by @ann');
    expect(el.querySelector('[role="alert"]')?.textContent).toContain('This question was withdrawn');
    expect(el.textContent).not.toContain('Someone else answered first.');
  });

  it('a withdrawal drops an answer that waits to be sent', async () => {
    const onAnswer = vi.fn();
    const [responses, setResponses] = createSignal<PromptResponse[]>([]);
    const el = await mount({ onAnswer, get responses() { return responses(); } });
    const state = () => el.querySelector('.sf-question')?.getAttribute('data-question-state');
    vi.useFakeTimers();
    try {
      act(el, 'choose', { choice: 'A' });
      flush();
      expect(state()).toBe('waiting');
      setResponses([withdrawal]);
      flush();
      expect(state()).toBe('withdrawn');
      expect(el.querySelector('[data-question-waiting]')).toBeNull();
      await vi.advanceTimersByTimeAsync(6000);
      expect(onAnswer).not.toHaveBeenCalled();
    } finally {
      vi.useRealTimers();
    }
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
    flush();
    expect(el.querySelector('.sf-question')?.getAttribute('data-question-state')).toBe('answered');
    act(el, 'choose', { choice: 'A' });
    expect(onAnswer).not.toHaveBeenCalled();
    expect(el.textContent).toContain('B: Bundle');
  });
});

/** Enter in a single-line field: the surface's cancelable `void-a2ui-submit`. Returns the event. */
function submit(el: HTMLElement, sourceComponentId: string, value: unknown): CustomEvent {
  const e = new CustomEvent('void-a2ui-submit', {
    detail: { surfaceId: 'question', sourceComponentId, path: '/other', value },
    bubbles: true,
    composed: true,
    cancelable: true,
  });
  el.querySelector('void-a2ui-surface')!.dispatchEvent(e);
  return e;
}

describe('QuestionCard: after the answer', () => {
  const answered: PromptResponse = { messageId: 7, responder: 'kazw', choices: ['B'], note: 'after Friday', respondedAt: '2026-12-16T12:00:00Z' };

  it('closes to the question, the answer and its note, and opens again', async () => {
    const el = await mount({ responses: [answered], onAnswer: vi.fn() });
    const surface = el.querySelector('.sf-question__surface')!;
    const toggle = el.querySelector('void-button.sf-question__toggle')!;
    expect(surface.textContent).toContain('Which cadence?');
    expect(surface.textContent).not.toContain('Ship first');
    expect(el.querySelector('[role="status"]')!.textContent).toMatch(/^You answered\s+B: Bundle$/);
    expect(el.querySelector('.sf-decision__given')!.textContent).toBe('after Friday');
    expect(toggle.getAttribute('aria-expanded')).toBe('false');
    await details(el);
    expect(toggle.getAttribute('aria-expanded')).toBe('true');
    expect(surface.textContent).toContain('A: Ship first');
    expect(surface.textContent).toContain('B: Bundle (chosen)');
    await details(el);
    expect(surface.textContent).not.toContain('Ship first');
  });

  it("names who answered when it was someone else", async () => {
    const el = await mount({ responses: [{ ...answered, responder: 'ann' }], onAnswer: vi.fn() });
    expect(el.querySelector('[role="status"]')!.textContent).toMatch(/^Answered by @ann at .+: B: Bundle$/);
  });
});

describe('QuestionCard: text left in the field when an option that takes a note is chosen', () => {
  afterEach(() => [7, 8, 9].forEach((id) => clearNote(id)));
  const type = (el: HTMLElement, value: string) => {
    el.querySelector('void-a2ui-surface void-textarea')!.dispatchEvent(new CustomEvent('void-input', { detail: { value }, bubbles: true }));
    flush();
  };
  const noted: Prompt = { ...prompt, options: [{ ...prompt.options[0]!, allowNote: true }, ...prompt.options.slice(1)] };

  it('goes along as a note, also with several answers', async () => {
    const onAnswer = vi.fn().mockResolvedValue({});
    const el = await mount({ prompt: noted, onAnswer });
    type(el, ' one word ');
    act(el, 'choose', { choice: 'A' });
    sendNow(el);
    expect(onAnswer).toHaveBeenLastCalledWith(7, { choices: ['A'], note: 'one word' });
    dispose?.();
    const several = await mount({ messageId: 8, prompt: { ...noted, mode: 'multi' }, onAnswer });
    type(several, 'both');
    act(several, 'submit', { choices: { A: true, B: true } });
    expect(onAnswer).toHaveBeenLastCalledWith(8, { choices: ['A', 'B'], note: 'both' });
  });

  it('is not sent twice when it is the answer itself', async () => {
    const onAnswer = vi.fn().mockResolvedValue({});
    const el = await mount({ messageId: 9, prompt: noted, onAnswer });
    type(el, 'Next week');
    submit(el, 'other', 'Next week');
    expect(onAnswer).toHaveBeenCalledWith(9, { otherText: 'Next week' });
  });

  it('is refused by an option beside it that takes none, and stays', async () => {
    const onAnswer = vi.fn();
    const el = await mount({ prompt: noted, onAnswer });
    type(el, 'Not yet');
    act(el, 'choose', { choice: 'B' });
    flush();
    expect(onAnswer).not.toHaveBeenCalled();
    expect(el.querySelector('[data-question-waiting]')).toBeNull();
    expect(el.querySelector('[role="alert"]')?.textContent).toContain('You typed text in Other.');
  });
});

describe('QuestionCard: Enter in Other', () => {
  it('sends the Other text and takes the Enter', async () => {
    const onAnswer = vi.fn().mockResolvedValue({});
    const el = await mount({ onAnswer });
    const e = submit(el, 'other', '  Next week ');
    expect(onAnswer).toHaveBeenCalledTimes(1);
    expect(onAnswer).toHaveBeenCalledWith(7, { otherText: 'Next week' });
    expect(e.defaultPrevented).toBe(true);
  });

  it('ignores Enter in any other field', async () => {
    const onAnswer = vi.fn().mockResolvedValue({});
    const el = await mount({ onAnswer });
    const e = submit(el, 'something-else', 'Next week');
    expect(onAnswer).not.toHaveBeenCalled();
    expect(e.defaultPrevented).toBe(false);
  });

  it('empty or blank text asks for an answer and sends nothing', async () => {
    const onAnswer = vi.fn().mockResolvedValue({});
    const el = await mount({ onAnswer });
    submit(el, 'other', '   ');
    flush();
    expect(onAnswer).not.toHaveBeenCalled();
    expect(el.querySelector('[role="alert"]')?.textContent).toContain('Write an answer first.');
    submit(el, 'other', '');
    expect(onAnswer).not.toHaveBeenCalled();
  });

  it('a second Enter while sending sends nothing more', async () => {
    const onAnswer = vi.fn(() => new Promise(() => {}));
    const el = await mount({ onAnswer: onAnswer as never });
    submit(el, 'other', 'Next week');
    submit(el, 'other', 'Next week');
    expect(onAnswer).toHaveBeenCalledTimes(1);
    expect(el.querySelector('.sf-question')?.getAttribute('data-question-state')).toBe('sending');
  });

  it('does nothing when read-only', async () => {
    const onAnswer = vi.fn();
    const el = await mount({ currentUsername: 'bob', onAnswer });
    submit(el, 'other', 'Next week');
    expect(onAnswer).not.toHaveBeenCalled();
  });

  it('does nothing once answered', async () => {
    const onAnswer = vi.fn();
    const el = await mount({
      onAnswer,
      responses: [{ messageId: 7, responder: 'kazw', choices: ['B'], respondedAt: '2026-12-16T12:00:00Z' }],
    });
    submit(el, 'other', 'Next week');
    expect(onAnswer).not.toHaveBeenCalled();
  });
});

const draft = () => JSON.stringify(readPreferences().drafts ?? {});
/** Types in the card's Other field, as the field reports it. */
function type(el: HTMLElement, value: string) {
  const field = el.querySelector('void-a2ui-surface void-textarea') as HTMLElement & { value: string };
  field.value = value;
  field.dispatchEvent(new CustomEvent('void-input', { detail: { value }, bubbles: true, composed: true }));
  flush();
}
const typedText = (el: HTMLElement) => (el.querySelector('void-a2ui-surface void-textarea') as HTMLElement & { value: string }).value;

const WARNING = 'You typed text in Other. Press Send to submit your note, or clear the field before picking an option.';

describe('QuestionCard: an option pressed with unsent text in Other', () => {
  const answered = (r: Partial<PromptResponse>): PromptResponse => ({ messageId: 7, responder: 'kazw', respondedAt: '2026-12-16T12:00:00Z', ...r }) as PromptResponse;
  const state = (el: HTMLElement) => el.querySelector('.sf-question')?.getAttribute('data-question-state');
  afterEach(() => clearNote(7));

  it('choose: sends nothing, starts no Undo time, keeps the text and says why', async () => {
    const onAnswer = vi.fn();
    const el = await mount({ onAnswer });
    type(el, 'Make the header smaller');
    act(el, 'choose', { choice: 'B' });
    flush();
    expect(el.querySelector('[role="alert"]')?.textContent).toBe(WARNING);
    expect(el.querySelector('[data-question-waiting]')).toBeNull();
    expect(state(el)).toBe('open');
    expect(onAnswer).not.toHaveBeenCalled();
    expect(typedText(el)).toBe('Make the header smaller');
    expect(draft()).toContain('Make the header smaller');

    // Cleared, the warning goes and the option answers.
    type(el, '');
    expect(el.querySelector('[role="alert"]')).toBeNull();
    act(el, 'choose', { choice: 'B' });
    sendNow(el);
    expect(onAnswer).toHaveBeenCalledWith(7, { choices: ['B'] });
  });

  it('names the field as the question does, and blank text does not block', async () => {
    const onAnswer = vi.fn();
    const el = await mount({ prompt: { ...prompt, otherLabel: 'Notes' }, onAnswer });
    type(el, 'Too long');
    act(el, 'choose', { choice: 'A' });
    flush();
    expect(el.querySelector('[role="alert"]')?.textContent).toContain('You typed text in Notes.');
    type(el, '  ');
    act(el, 'choose', { choice: 'A' });
    sendNow(el);
    expect(onAnswer).toHaveBeenCalledWith(7, { choices: ['A'] });
  });

  it('several answers: Submit is refused the same way', async () => {
    const onAnswer = vi.fn();
    const el = await mount({ prompt: { ...prompt, mode: 'multi' }, onAnswer });
    type(el, 'Only after the freeze');
    act(el, 'submit', { choices: { A: true } });
    flush();
    expect(onAnswer).not.toHaveBeenCalled();
    expect(el.querySelector('[role="alert"]')?.textContent).toBe(WARNING);
    expect(state(el)).toBe('open');
    expect(typedText(el)).toBe('Only after the freeze');
    expect(draft()).toContain('Only after the freeze');
  });

  it('Send sends the text and clears the draft', async () => {
    const onAnswer = vi.fn().mockResolvedValue({ response: answered({ choices: [], otherText: 'Next week' }) });
    const el = await mount({ onAnswer });
    type(el, 'Next week');
    act(el, 'choose', { choice: 'A' });
    act(el, 'other', { other_text: 'Next week' });
    expect(onAnswer).toHaveBeenCalledTimes(1);
    expect(onAnswer).toHaveBeenCalledWith(7, { otherText: 'Next week' });
    await new Promise((r) => setTimeout(r, 0));
    flush();
    expect(state(el)).toBe('answered');
    expect(el.querySelector('[role="alert"]')).toBeNull();
    expect(el.querySelector('[data-unsent-note]')).toBeNull();
    expect(draft()).not.toContain('Next week');
  });

  it('a failed Send shows its error, not the earlier warning', async () => {
    const el = await mount({ onAnswer: vi.fn().mockRejectedValue(new Error('offline')) });
    type(el, 'Next week');
    act(el, 'choose', { choice: 'A' });
    act(el, 'other', { other_text: 'Next week' });
    await new Promise((r) => setTimeout(r, 0));
    flush();
    expect(el.querySelector('[role="alert"]')?.textContent).toContain('offline');
    expect(draft()).toContain('Next week');
  });

  it('text typed while an option is being sent is kept as not sent', async () => {
    let resolve!: (v: unknown) => void;
    const onAnswer = vi.fn(() => new Promise((r) => (resolve = r)));
    const el = await mount({ onAnswer: onAnswer as never });
    act(el, 'choose', { choice: 'A' });
    sendNow(el);
    type(el, 'One more thing');
    resolve({ response: answered({ choices: ['A'] }) });
    await new Promise((r) => setTimeout(r, 0));
    flush();
    expect(state(el)).toBe('answered');
    expect(el.querySelector<HTMLTextAreaElement>('[data-unsent-note] textarea')?.value).toBe('One more thing');
    expect(draft()).toContain('One more thing');
  });

  it('their own pick in another tab keeps the text; the same note sent there clears it', async () => {
    for (const [response, kept] of [
      [answered({ choices: ['A'] }), true],
      [answered({ choices: [], otherText: 'Half a thought' }), false],
    ] as const) {
      const [responses, setResponses] = createSignal<PromptResponse[]>([]);
      const el = await mount({
        get responses() {
          return responses();
        },
        onAnswer: vi.fn(),
      });
      type(el, 'Half a thought');
      setResponses([response]);
      flush();
      expect(state(el)).toBe('answered');
      expect(Boolean(el.querySelector('[data-unsent-note]'))).toBe(kept);
      expect(draft().includes('Half a thought')).toBe(kept);
      dispose?.();
      el.remove();
      clearNote(7);
    }
  });
});

describe('QuestionCard pictures', () => {
  const later = () => new Date(Date.now() + 600_000).toISOString();
  const pic = (id: string, filename: string): Attachment => ({
    id,
    filename,
    contentType: 'image/png',
    sizeBytes: 10,
    width: 40,
    height: 30,
    inline: true,
    url: `http://h/media/${id}?n=0`,
    urlExpiresAt: later(),
  });
  const pictured: Prompt = {
    kind: 'question',
    mode: 'single',
    question: 'Which cover?',
    options: [
      { id: 'A', label: 'Red', image: 'p1' },
      { id: 'B', label: 'Blue', image: 'p2' },
    ],
    for: ['kazw'],
  };

  it('lays picture options out in a card grid; the free text field stands under it', async () => {
    const el = await mount({
      prompt: { ...pictured, other: true },
      attachments: [pic('p1', 'red.png'), pic('p2', 'blue.png')],
      onAnswer: vi.fn(),
    });
    await vi.waitFor(() => expect(el.querySelectorAll('void-image')).toHaveLength(2));
    const grid = el.querySelector('void-a2ui-surface void-card-grid.sf-question__options')!;
    expect(grid).not.toBeNull();
    // One grid cell per option, each its option's column (picture, then button), in option order.
    const cells = [...grid.children];
    expect(cells).toHaveLength(2);
    expect(cells.every((c) => c.classList.contains('void-a2ui-column'))).toBe(true);
    expect(cells.map((c) => c.querySelector('.sf-question__picture void-image img')?.getAttribute('alt'))).toEqual(['red.png', 'blue.png']);
    // The option's own button, not the gallery's Select in the picture's viewer caption.
    const own = (c: Element) => [...c.querySelectorAll('void-button')].find((b) => !b.closest('.sf-gallery-actions'));
    expect(cells.map((c) => own(c)?.textContent?.trim())).toEqual(['A: Red', 'B: Blue']);
    const other = el.querySelector('void-a2ui-surface .sf-question__own')!;
    expect(other.closest('void-card-grid')).toBeNull();
    expect(grid.compareDocumentPosition(other) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(other.querySelector('void-button')!.getAttribute('aria-label')).toBe('Send');
    expect(el.querySelectorAll('void-a2ui-surface void-card-grid')).toHaveLength(1);
  });

  describe("the message's other pictures", () => {
    const four = ['p1', 'p2', 'p3', 'p4'].map((id) => pic(id, `${id}.png`));
    const plain: Prompt = { ...prompt, other: false };
    const alts = (el: Element, scope = '') => [...el.querySelectorAll(`${scope} void-image > img`)].map((i) => i.getAttribute('alt'));

    it.each([
      ['its own picture first', { ...plain, media: 'p2' }, 'p2.png', ['p1.png', 'p3.png', 'p4.png']],
      ['the first picture when it names none', plain, 'p1.png', ['p2.png', 'p3.png', 'p4.png']],
    ] as const)('one large, the others in a row under it, above the options: %s', async (_, p, large, small) => {
      const el = await mount({ prompt: p as Prompt, attachments: four, onAnswer: vi.fn() });
      await vi.waitFor(() => expect(el.querySelectorAll('.sf-question void-image')).toHaveLength(4));
      expect(alts(el)).toEqual([large, ...small]);
      const strip = el.querySelector('.sf-question__strip')!;
      expect(alts(strip)).toEqual([...small]);
      const option = [...el.querySelectorAll('void-button')].find((b) => b.textContent!.trim() === 'A: Ship first')!;
      expect(strip.compareDocumentPosition(option) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
      expect([...el.querySelectorAll('void-image')].every((i) => i.getAttribute('lightbox-group') === 'message-7')).toBe(true);
    });

    it('stay small, above the options, when the options have pictures', async () => {
      const el = await mount({ prompt: pictured, attachments: four, onAnswer: vi.fn() });
      await vi.waitFor(() => expect(el.querySelectorAll('.sf-question void-image')).toHaveLength(4));
      expect(alts(el, '.sf-question__strip')).toEqual(['p3.png', 'p4.png']);
      expect(alts(el, '.sf-question__options')).toEqual(['p1.png', 'p2.png']);
    });

    it('stand above the items of a checklist too', async () => {
      const el = await mount({ prompt: { ...plain, kind: 'checklist', mode: 'checklist' }, attachments: four, onToggleChecklist: vi.fn() });
      await vi.waitFor(() => expect(el.querySelectorAll('.sf-question void-image')).toHaveLength(4));
      expect(alts(el, '.sf-question__strip')).toEqual(['p2.png', 'p3.png', 'p4.png']);
    });

    it('are listed as files when the card cannot be shown', async () => {
      const el = await mount({ prompt: plain, attachments: four, onAnswer: vi.fn() });
      el.querySelector('void-a2ui-surface')!.dispatchEvent(new CustomEvent('void-a2ui-error'));
      await vi.waitFor(() => expect(alts(el, '.sf-msg__files')).toEqual(['p1.png', 'p2.png', 'p3.png', 'p4.png']));
      expect(el.querySelector('.fallback')).not.toBeNull();
    });
  });

  it('options without pictures stay a column, with no grid', async () => {
    const el = await mount({ onAnswer: vi.fn() });
    await vi.waitFor(() => expect(el.querySelectorAll('void-a2ui-surface void-button')).not.toHaveLength(0));
    expect(el.querySelector('void-card-grid')).toBeNull();
  });

  it("browsing to the second picture downloads that picture, inside the open viewer", async () => {
    let n = 0;
    const refreshLink = vi.fn(async (id: string, disposition?: string) => ({
      url: `http://h/media/${id}?disp=${disposition}&n=${++n}`,
      urlExpiresAt: later(),
    }));
    const el = await mount({
      prompt: pictured,
      attachments: [pic('p1', 'red.png'), pic('p2', 'blue.png')],
      refreshLink,
      onAnswer: vi.fn(),
    });
    await vi.waitFor(() => expect(el.querySelectorAll('void-image')).toHaveLength(2));
    const [first, second] = [...el.querySelectorAll('void-image')];
    // The viewer opens on the first picture; Next shows the second in the same dialog.
    first!.dispatchEvent(new CustomEvent('void-open', { detail: { reason: 'trigger' } }));
    const dialog = document.createElement('dialog');
    dialog.setAttribute('open', '');
    first!.appendChild(dialog);
    await vi.waitFor(() => expect(second!.getAttribute('download-src')).toMatch(/^http:\/\/h\/media\/p2\?disp=attachment/));

    const saved: Array<{ href: string | null; download: string | null; target: string | null; inDialog: boolean }> = [];
    document.addEventListener('click', function grab(e) {
      const a = (e.target as Element).closest?.('a[download]');
      if (!a) return;
      e.preventDefault();
      saved.push({ href: a.getAttribute('href'), download: a.getAttribute('download'), target: a.getAttribute('target'), inDialog: dialog.contains(a) });
      document.removeEventListener('click', grab, true);
    }, true);
    const download = new CustomEvent('void-download', { detail: { href: second!.getAttribute('download-src') }, cancelable: true });
    second!.dispatchEvent(download);
    expect(download.defaultPrevented).toBe(true);
    await vi.waitFor(() => expect(saved).toHaveLength(1));
    expect(saved[0]).toMatchObject({ download: 'blue.png', target: null, inDialog: true });
    expect(saved[0]!.href).toMatch(/^http:\/\/h\/media\/p2\?disp=attachment/);
  });

  /** Counts writes to the surface's payload, still passing them through to the element. */
  function countPayloadWrites(el: HTMLElement) {
    const surface = el.querySelector('void-a2ui-surface') as HTMLElement & { payload: unknown };
    let proto: object | null = Object.getPrototypeOf(surface);
    let desc: PropertyDescriptor | undefined;
    while (proto && !(desc = Object.getOwnPropertyDescriptor(proto, 'payload'))) proto = Object.getPrototypeOf(proto);
    const writes: unknown[] = [];
    Object.defineProperty(surface, 'payload', {
      configurable: true,
      get() {
        return desc!.get!.call(this);
      },
      set(v) {
        writes.push(v);
        desc!.set!.call(this, v);
      },
    });
    return writes;
  }

  it('live updates with equal values do not rebuild the surface (no picture remount)', async () => {
    const [users, setUsers] = createSignal<Record<string, { type: string; state?: string }>>({ kazw: { type: 'user' } });
    const [row, setRow] = createSignal({ prompt: structuredClone(pictured), responses: undefined as PromptResponse[] | undefined });
    const el = document.createElement('div');
    document.body.appendChild(el);
    dispose = render(
      () => (
        <QuestionCard messageId={7} prompt={row().prompt} responses={row().responses} currentUsername="kazw"
          currentUserType={users().kazw?.type} attachments={[pic('p1', 'red.png'), pic('p2', 'blue.png')]}
          group="g" onAnswer={vi.fn()} fallback={<p>plain</p>} />
      ),
      el,
    );
    await loadQuestionSurface();
    await vi.waitFor(() => expect(el.querySelectorAll('.sf-question__picture')).toHaveLength(2));
    const writes = countPayloadWrites(el);
    const removed: Node[] = [];
    const mo = new MutationObserver((recs) => recs.forEach((r) => r.removedNodes.forEach((n) => removed.push(n))));
    mo.observe(el, { childList: true, subtree: true });

    // Presence (set_state) replaces the users map; a reaction or history merge replaces the row.
    setUsers({ kazw: { type: 'user', state: 'away' } });
    flush();
    setRow({ prompt: structuredClone(pictured), responses: undefined });
    flush();
    setRow({ prompt: structuredClone(pictured), responses: [] });
    flush();
    await new Promise((r) => setTimeout(r, 20));
    mo.disconnect();
    expect(writes).toHaveLength(0);
    expect(removed.filter((n) => n instanceof Element && n.matches('.sf-question__picture'))).toHaveLength(0);
  });

  it('defers a real change while the picture viewer is open, and applies it once closed', async () => {
    const [responses, setResponses] = createSignal<PromptResponse[] | undefined>();
    const el = document.createElement('div');
    document.body.appendChild(el);
    dispose = render(
      () => (
        <QuestionCard messageId={7} prompt={pictured} responses={responses()} currentUsername="kazw" currentUserType="user"
          attachments={[pic('p1', 'red.png'), pic('p2', 'blue.png')]} group="g" onAnswer={vi.fn()} fallback={<p>plain</p>} />
      ),
      el,
    );
    await loadQuestionSurface();
    await vi.waitFor(() => expect(el.querySelectorAll('void-image')).toHaveLength(2));
    const writes = countPayloadWrites(el);
    const first = el.querySelector('void-image')!;
    first.dispatchEvent(new CustomEvent('void-open', { detail: { reason: 'trigger' } }));
    flush();

    // Answered (in another window) while the viewer is open: the card does not rebuild under it.
    setResponses([{ messageId: 7, responder: 'kazw', choices: ['B'], respondedAt: '2026-12-16T12:00:00Z' }]);
    flush();
    expect(writes).toHaveLength(0);
    expect(el.querySelector('.sf-question')?.getAttribute('data-question-state')).toBe('answered');

    first.dispatchEvent(new CustomEvent('void-close', { detail: { reason: 'escape' } }));
    flush();
    expect(writes).toHaveLength(1);
    expect(JSON.stringify(writes[0])).toContain('deleteSurface');
    // Closing again (nothing new) writes nothing more.
    first.dispatchEvent(new CustomEvent('void-open', { detail: { reason: 'trigger' } }));
    flush();
    first.dispatchEvent(new CustomEvent('void-close', { detail: { reason: 'escape' } }));
    flush();
    expect(writes).toHaveLength(1);
  });
});

describe('QuestionCard videos', () => {
  const later = () => new Date(Date.now() + 600_000).toISOString();
  const clip = (id: string, filename: string, width = 1920, height = 1080): Attachment => ({
    id,
    filename,
    contentType: 'video/mp4',
    sizeBytes: 10,
    width,
    height,
    inline: true,
    url: `http://h/media/${id}?n=0`,
    urlExpiresAt: later(),
  });
  const pic = (id: string, filename: string): Attachment => ({ ...clip(id, filename, 40, 30), contentType: 'image/png' });
  const review: Prompt = {
    kind: 'question',
    mode: 'single',
    question: 'Review this cut',
    options: [{ id: 'A', label: 'Approve' }],
    for: ['kazw'],
    other: true,
    otherLabel: 'Notes',
    media: 'cut',
  };
  const choose: Prompt = {
    kind: 'question',
    mode: 'single',
    question: 'Which intro?',
    options: [
      { id: 'A', label: 'Fast', media: 'v1' },
      { id: 'B', label: 'Slow', media: 'v2' },
      { id: 'C', label: 'Still', image: 'p1' },
    ],
    for: ['kazw'],
  };

  it('single-cut review: the video between the question and Approve, and a Notes field', async () => {
    const onAnswer = vi.fn(async () => ({}));
    const el = await mount({ prompt: review, attachments: [clip('cut', 'cut.mp4', 1080, 1920)], onAnswer: onAnswer as never });
    await vi.waitFor(() => expect(el.querySelectorAll('void-player')).toHaveLength(1));
    const player = el.querySelector('.sf-question__player void-player')!;
    expect(player.getAttribute('lightbox-group')).toBe('message-7');
    expect(player.getAttribute('label')).toBe('Review this cut');
    expect(player.closest('.sf-question__video')?.getAttribute('data-orientation')).toBe('portrait');
    const video = player.querySelector('video')!;
    expect(video.getAttribute('src')).toBe('http://h/media/cut?n=0');
    expect(video.getAttribute('playsinline')).not.toBeNull();
    expect(player.querySelector('void-player-caption')?.textContent).toContain('Review this cut');
    // Order in the card: question, video, then the option.
    const surfaceText = el.querySelector('void-a2ui-surface')!;
    const order = [surfaceText.querySelector('.sf-question__player'), surfaceText.querySelector('void-button')];
    expect(order[0]!.compareDocumentPosition(order[1]!) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(el.querySelector('void-a2ui-surface')!.textContent).toContain('Notes');
    act(el, 'other', { other_text: ' trim the intro ' });
    expect(onAnswer).toHaveBeenCalledWith(7, { otherText: 'trim the intro' });
  });

  it('option videos and a picture in one grid and one gallery; Download saves inside the open viewer', async () => {
    let n = 0;
    const refreshLink = vi.fn(async (id: string, disposition?: string) => ({
      url: `http://h/media/${id}?disp=${disposition}&n=${++n}`,
      urlExpiresAt: later(),
    }));
    const el = await mount({
      prompt: choose,
      attachments: [clip('v1', 'fast.mp4'), clip('v2', 'slow.mp4'), pic('p1', 'still.png')],
      refreshLink,
      onAnswer: vi.fn(),
    });
    await vi.waitFor(() => expect(el.querySelectorAll('void-player')).toHaveLength(2));
    const grid = el.querySelector('void-a2ui-surface void-card-grid.sf-question__options')!;
    expect(grid).not.toBeNull();
    const cells = [...grid.children];
    expect(cells).toHaveLength(3);
    expect(cells.map((c) => (c.querySelector('void-player, void-image') as HTMLElement | null)?.tagName.toLowerCase())).toEqual([
      'void-player',
      'void-player',
      'void-image',
    ]);
    const [first, second] = [...el.querySelectorAll('void-player')];
    expect([first, second, el.querySelector('void-image')].map((x) => x!.getAttribute('lightbox-group'))).toEqual(['message-7', 'message-7', 'message-7']);
    expect(second!.querySelector('void-player-caption')?.textContent).toContain('B: Slow');

    first!.dispatchEvent(new CustomEvent('void-open', { detail: { reason: 'trigger' } }));
    const dialog = document.createElement('dialog');
    dialog.setAttribute('open', '');
    first!.appendChild(dialog);
    // While the viewer is open every item of the gallery has a download link.
    await vi.waitFor(() => expect(second!.getAttribute('download-src')).toMatch(/^http:\/\/h\/media\/v2\?disp=attachment/));
    await vi.waitFor(() => expect(el.querySelector('void-image')!.getAttribute('download-src')).toMatch(/p1\?disp=attachment/));
    const saved: Array<{ download: string | null; inDialog: boolean }> = [];
    document.addEventListener('click', function grab(e) {
      const a = (e.target as Element).closest?.('a[download]');
      if (!a) return;
      e.preventDefault();
      saved.push({ download: a.getAttribute('download'), inDialog: dialog.contains(a) });
      document.removeEventListener('click', grab, true);
    }, true);
    const download = new CustomEvent('void-download', { detail: { href: '' }, cancelable: true });
    second!.dispatchEvent(download);
    expect(download.defaultPrevented).toBe(true);
    await vi.waitFor(() => expect(saved).toHaveLength(1));
    expect(saved[0]).toEqual({ download: 'slow.mp4', inDialog: true });
  });

  it('defers a rebuild while a video viewer is open, and keeps the same player afterwards', async () => {
    const [responses, setResponses] = createSignal<PromptResponse[] | undefined>();
    const el = document.createElement('div');
    document.body.appendChild(el);
    dispose = render(
      () => (
        <QuestionCard messageId={7} prompt={choose} responses={responses()} currentUsername="kazw" currentUserType="user"
          attachments={[clip('v1', 'fast.mp4'), clip('v2', 'slow.mp4'), pic('p1', 'still.png')]} group="g" onAnswer={vi.fn()} fallback={<p>plain</p>} />
      ),
      el,
    );
    await loadQuestionSurface();
    await vi.waitFor(() => expect(el.querySelectorAll('void-player')).toHaveLength(2));
    const player = el.querySelector('void-player')!;
    const video = player.querySelector('video')!;
    player.dispatchEvent(new CustomEvent('void-open', { detail: { reason: 'trigger' } }));
    flush();
    setResponses([{ messageId: 7, responder: 'kazw', choices: ['B'], respondedAt: '2026-12-16T12:00:00Z' }]);
    flush();
    await new Promise((r) => setTimeout(r, 20));
    expect(el.querySelector('void-a2ui-surface')!.textContent).not.toContain('(chosen)');
    player.dispatchEvent(new CustomEvent('void-close', { detail: { reason: 'escape' } }));
    flush();
    await vi.waitFor(() => expect(el.querySelector('void-a2ui-surface')!.textContent).toContain('B: Slow (chosen)'));
    // The rebuilt card shows the same player and video element: nothing reloaded.
    expect(el.querySelector('void-player')).toBe(player);
    expect(player.querySelector('video')).toBe(video);
  });
});

// Markdown in questions and options (#sharkfin#1460): formatted like messages, not raw backticks.
describe('QuestionCard Markdown', () => {
  const md: Prompt = {
    kind: 'question',
    mode: 'single',
    question: 'Ship `@workfort/proto` **now** or _later_? See [notes](https://example.com/notes), #general#12 and @ann.',
    options: [
      { id: 'A', label: 'Ship `@workfort/proto` **first**' },
      { id: 'B', label: 'Read [the notes](https://example.com/x) in #general' },
    ],
    for: ['kazw'],
  };
  const settle = () => new Promise((r) => setTimeout(r, 20));
  const question = (el: HTMLElement) => el.querySelector('.sf-question__surface p.void-a2ui-text')!;
  const optionButton = (el: HTMLElement, id: string) =>
    [...el.querySelectorAll('void-button')].find((b) => b.textContent?.trim().startsWith(`${id}:`))!;
  /** A stand-in for Message's rich text: wraps each text run so the test can see where it is used. */
  const renderText = (text: string) => <span class="rich">{text}</span>;

  it('renders the question with inline code, bold, italic and safe links (interactive single choice)', async () => {
    const el = await mount({ prompt: md, onAnswer: vi.fn(), renderText });
    await vi.waitFor(() => expect(question(el)?.querySelector('code')).not.toBeNull());
    const q = question(el);
    expect(q.querySelector('code')!.textContent).toBe('@workfort/proto');
    expect(q.querySelector('strong')!.textContent).toBe('now');
    expect(q.querySelector('em')!.textContent).toBe('later');
    const a = q.querySelector('a')!;
    expect(a.getAttribute('href')).toBe('https://example.com/notes');
    expect(a.getAttribute('rel')).toBe('noopener noreferrer');
    expect(q.textContent).not.toContain('`');
    expect(q.textContent).not.toContain('**');
    // Message's rich text (mentions, #channel refs, timestamps) runs on the question's text.
    expect(q.querySelector('.rich')).not.toBeNull();
  });

  it('formats option labels inside buttons without nested links or buttons, and a click still chooses', async () => {
    const onAnswer = vi.fn().mockResolvedValue({});
    const el = await mount({ prompt: md, onAnswer, renderText });
    await vi.waitFor(() => expect(optionButton(el, 'A')?.querySelector('code')).toBeTruthy());
    const a = optionButton(el, 'A');
    expect(a.querySelector('code')!.textContent).toBe('@workfort/proto');
    expect(a.querySelector('strong')!.textContent).toBe('first');
    expect(a.textContent).not.toContain('`');
    const b = optionButton(el, 'B');
    expect(b.textContent).toContain('the notes');
    expect(b.textContent).not.toContain('](');
    for (const btn of [a, b]) expect(btn.querySelector('a, button, [tabindex], .rich')).toBeNull();
    expect(b.querySelector('.sf-channel-ref')?.textContent).toBe('#general');
    // Clicking the formatted text inside the button chooses the option.
    (a.querySelector('code') as HTMLElement).click();
    sendNow(el);
    await vi.waitFor(() => expect(onAnswer).toHaveBeenCalledWith(7, { choices: ['A'] }));
  });

  it('formats checkbox labels (several)', async () => {
    const el = await mount({ prompt: { ...md, mode: 'multi' }, onAnswer: vi.fn(), renderText });
    await vi.waitFor(() => expect(el.querySelector('void-checkbox code')).not.toBeNull());
    const boxes = [...el.querySelectorAll('void-checkbox')];
    expect(boxes[0]!.querySelector('code')!.textContent).toBe('@workfort/proto');
    expect(boxes[0]!.textContent).not.toContain('`');
    for (const box of boxes) expect(box.querySelector('a, button')).toBeNull();
  });

  it('formats read-only and answered options', async () => {
    const el = await mount({
      prompt: md,
      onAnswer: vi.fn(),
      renderText,
      responses: [{ messageId: 7, responder: 'kazw', choices: ['A'], respondedAt: '2026-12-16T12:00:00Z' }],
    });
    await details(el);
    await vi.waitFor(() => expect(el.querySelectorAll('.sf-question__surface code').length).toBeGreaterThanOrEqual(2));
    const surface = el.querySelector('.sf-question__surface')!;
    expect(surface.textContent).toContain('(chosen)');
    expect(surface.textContent).not.toContain('`');
    expect(surface.querySelector('void-button')).toBeNull();
    // The note under the card shows the chosen option formatted too.
    expect(el.querySelector('[role="status"] code')?.textContent).toBe('@workfort/proto');
    expect(el.querySelector('[role="status"]')!.textContent).not.toContain('`');
    const ro = await (async () => {
      dispose?.();
      document.body.innerHTML = '';
      return mount({ prompt: md, currentUsername: 'bob', onAnswer: vi.fn(), renderText });
    })();
    await vi.waitFor(() => expect(ro.querySelectorAll('.sf-question__surface code').length).toBeGreaterThanOrEqual(2));
    expect(ro.querySelector('.sf-question__surface')!.textContent).not.toContain('`');
  });

  it('keeps unsafe links and raw HTML inert', async () => {
    const xss: Prompt = {
      ...md,
      question: 'Click [me](javascript:alert(1)) <img src=x onerror="window.__xss=1"> <script>window.__xss=2</script>',
      options: [
        { id: 'A', label: '[data](data:text/html,<script>alert(1)</script>) <img src=x onerror="window.__xss=3">' },
        { id: 'B', label: 'Fine' },
      ],
    };
    const el = await mount({ prompt: xss, onAnswer: vi.fn(), renderText });
    await vi.waitFor(() => expect(question(el)?.textContent).toContain('Click'));
    await settle();
    const surface = el.querySelector('.sf-question__surface')!;
    expect(surface.querySelector('img, script')).toBeNull();
    for (const a of surface.querySelectorAll('a')) expect(a.getAttribute('href') ?? '').not.toMatch(/^(javascript|data):/i);
    expect((window as unknown as { __xss?: number }).__xss).toBeUndefined();
  });

  it('disposes the rendered text when the card goes away', async () => {
    let live = 0;
    const counting = (text: string) => {
      live++;
      onCleanup(() => live--);
      return <span>{text}</span>;
    };
    const el = await mount({ prompt: md, onAnswer: vi.fn(), renderText: counting });
    await vi.waitFor(() => expect(question(el)?.querySelector('code')).not.toBeNull());
    expect(live).toBeGreaterThan(0);
    dispose?.();
    dispose = undefined;
    expect(live).toBe(0);
  });
});

describe('QuestionCard gallery actions', () => {
  const later = () => new Date(Date.now() + 600_000).toISOString();
  const file = (id: string, filename: string, contentType = 'image/png'): Attachment => ({
    id,
    filename,
    contentType,
    sizeBytes: 10,
    width: 40,
    height: 30,
    inline: true,
    url: `http://h/media/${id}?n=0`,
    urlExpiresAt: later(),
  });
  const files = [file('p1', 'red.png'), file('p2', 'blue.png'), file('p3', 'green.png')];
  const single: Prompt = {
    kind: 'question',
    mode: 'single',
    question: 'Which cover?',
    options: [
      { id: 'A', label: 'Red', image: 'p1' },
      { id: 'B', label: 'Blue', image: 'p2' },
    ],
    for: ['kazw'],
  };
  const multi: Prompt = {
    ...single,
    mode: 'multi',
    options: [...single.options, { id: 'C', label: 'Green', image: 'p3' }],
  };

  /** The viewer bar of the option whose picture is `id`: what the gallery shows below that slide. */
  const bar = (el: HTMLElement, id: string) =>
    el.querySelector(`[data-attachment="${id}"] > void-image-caption, [data-attachment="${id}"] > void-player-caption`) as HTMLElement;
  const button = (scope: Element, name: string | RegExp) =>
    [...scope.querySelectorAll('void-button')].find((b) =>
      typeof name === 'string' ? b.textContent!.trim() === name : name.test(b.textContent!.trim()),
    ) as HTMLElement | undefined;
  const tick = () => new Promise((r) => setTimeout(r, 0));

  it('single: each option slide has Select <ID>; a click answers; the bar then shows a locked badge', async () => {
    let resolve!: (v: unknown) => void;
    const onAnswer = vi.fn(() => new Promise((r) => (resolve = r)));
    const el = await mount({ prompt: single, attachments: files, onAnswer: onAnswer as never });
    await vi.waitFor(() => expect(bar(el, 'p1')).not.toBeNull());
    expect(bar(el, 'p1').textContent).toContain('A: Red');
    const select = button(bar(el, 'p1'), 'Select A')!;
    expect(select).toBeDefined();
    expect(select.getAttribute('variant')).toBe('filled');
    expect(select.getAttribute('size')).toBe('sm');
    expect(button(bar(el, 'p2'), 'Select B')).toBeDefined();
    select.click();
    select.click();
    expect(onAnswer).not.toHaveBeenCalled();
    sendNow(el, '[data-attachment="p1"]');
    expect(onAnswer).toHaveBeenCalledTimes(1);
    expect(onAnswer).toHaveBeenCalledWith(7, { choices: ['A'] });
    flush();
    expect(button(bar(el, 'p1'), 'Select A')!.hasAttribute('disabled')).toBe(true);
    resolve({ response: { messageId: 7, responder: 'kazw', choices: ['A'], respondedAt: '2026-12-16T12:00:00Z' } });
    await tick();
    await details(el);
    expect(bar(el, 'p1').querySelector('void-button')).toBeNull();
    expect(bar(el, 'p1').querySelector('void-badge')?.textContent).toBe('Answered: A');
    expect(bar(el, 'p2').querySelector('void-badge')?.textContent).toBe('Answered');
  });

  it("a phone's fold: a video's note has a button that opens and closes it; a short picture caption has none", async () => {
    const prompt: Prompt = {
      ...single,
      other: true,
      otherLabel: 'Notes',
      options: [{ id: 'A', label: 'Clip', media: 'v1' }, single.options[1]!],
    };
    const el = await mount({ prompt, attachments: [file('v1', 'cut.webm', 'video/webm'), files[1]!], onAnswer: vi.fn() });
    await vi.waitFor(() => expect(bar(el, 'v1')).not.toBeNull());
    const row = bar(el, 'v1').querySelector('.sf-viewer-caption__row')!;
    const fold = button(row, 'Notes')!;
    expect(fold.getAttribute('aria-expanded')).toBe('false');
    expect(row.hasAttribute('data-open')).toBe(false);
    fold.click();
    flush();
    expect(fold.getAttribute('aria-expanded')).toBe('true');
    expect(row.getAttribute('data-open')).toBe('true');
    fold.click();
    flush();
    expect(row.hasAttribute('data-open')).toBe(false);
    expect(bar(el, 'p2').querySelector('.sf-gallery-fold')).toBeNull();
  });

  it("formats the Markdown of a question's and an option's caption, as on the card", async () => {
    const prompt: Prompt = {
      ...single,
      question: 'Which **cover**?',
      media: 'p3',
      options: [{ id: 'A', label: 'The *red* one', image: 'p1' }, single.options[1]!],
    };
    const el = await mount({ prompt, attachments: files });
    await vi.waitFor(() => expect(bar(el, 'p1')).not.toBeNull());
    const caption = (id: string) => bar(el, id).querySelector('.sf-viewer-caption__text')!;
    expect(caption('p1').textContent).toBe('A: The red one');
    expect(caption('p1').querySelector('em')!.textContent).toBe('red');
    expect(caption('p3').textContent).toBe('Which cover?');
    expect(caption('p3').querySelector('strong')!.textContent).toBe('cover');
  });

  it('answering from the open viewer moves focus to its Close before the focused button goes', async () => {
    const onAnswer = vi.fn().mockResolvedValue({
      response: { messageId: 7, responder: 'kazw', choices: ['A'], respondedAt: '2026-12-16T12:00:00Z' },
    });
    const el = await mount({ prompt: single, attachments: files, onAnswer });
    await vi.waitFor(() => expect(button(bar(el, 'p1'), 'Select A')).toBeDefined());
    // What Voidable does on open: the caption moves into the viewer dialog, next to its Close.
    const dlg = document.createElement('dialog');
    dlg.className = 'void-lightbox-viewer';
    dlg.setAttribute('open', '');
    const close = document.createElement('button');
    close.className = 'void-lightbox-viewer-close';
    dlg.append(close, bar(el, 'p1'));
    // Inside the card, as Voidable's viewer is (inside the option's <void-image>).
    el.querySelector('.sf-question')!.append(dlg);
    try {
      const select = button(dlg, 'Select A')!;
      select.tabIndex = 0;
      select.focus();
      expect(document.activeElement).toBe(select);
      select.click();
      flush();
      await tick();
      // Undo has focus while the answer waits, inside the viewer.
      expect(document.activeElement?.textContent?.trim()).toBe('Undo');
      sendNow(el, 'dialog');
      expect(onAnswer).toHaveBeenCalledTimes(1);
      expect(document.activeElement).toBe(close);
      await tick();
      flush();
      expect(dlg.querySelector('void-badge')?.textContent).toBe('Answered: A');
      expect(document.activeElement).toBe(close);
    } finally {
      dlg.remove();
    }
  });

  it('single: a failed or conflicting answer shows why in the bar', async () => {
    const won: PromptResponse = { messageId: 7, responder: 'ann', choices: ['B'], respondedAt: '2026-12-16T12:00:00Z' };
    const onAnswer = vi.fn().mockRejectedValueOnce(new Error('offline')).mockResolvedValueOnce({ response: won, conflict: true });
    const el = await mount({ prompt: single, attachments: files, onAnswer });
    await vi.waitFor(() => expect(button(bar(el, 'p1'), 'Select A')).toBeDefined());
    button(bar(el, 'p1'), 'Select A')!.click();
    sendNow(el, '[data-attachment="p1"]');
    await tick();
    flush();
    expect(bar(el, 'p1').querySelector('[role="alert"]')?.textContent).toContain('offline');
    button(bar(el, 'p1'), 'Select A')!.click();
    sendNow(el, '[data-attachment="p1"]');
    await tick();
    flush();
    expect(bar(el, 'p1').querySelector('[role="alert"]')?.textContent).toBe('Someone else answered first.');
    expect(bar(el, 'p2').querySelector('void-badge')?.textContent).toBe('Answered: B');
  });

  it('multi: toggles and Submit (N) in the bar, synced both ways with the card checkboxes', async () => {
    const onAnswer = vi.fn(async () => ({}));
    const el = await mount({ prompt: multi, attachments: files, onAnswer: onAnswer as never });
    await vi.waitFor(() => expect(el.querySelectorAll('void-checkbox')).toHaveLength(3));
    const toggle = (id: string) => bar(el, id).querySelector('void-button[aria-pressed]') as HTMLElement;
    const submit = (id: string) => button(bar(el, id), /^Submit/)!;
    expect(toggle('p1').textContent!.trim()).toBe('Select A');
    expect(toggle('p1').getAttribute('aria-pressed')).toBe('false');
    expect(submit('p1').textContent!.trim()).toBe('Submit (0)');
    expect(submit('p1').hasAttribute('disabled')).toBe(true);

    // Gallery -> card.
    toggle('p1').click();
    flush();
    expect(toggle('p1').getAttribute('aria-pressed')).toBe('true');
    expect(toggle('p1').textContent!.trim()).toBe('Selected');
    expect(toggle('p1').querySelector('svg.sf-gallery-actions__check[aria-hidden="true"]')).not.toBeNull();
    expect(submit('p2').textContent!.trim()).toBe('Submit (1)');
    expect(submit('p2').hasAttribute('disabled')).toBe(false);
    const boxes = () => [...el.querySelectorAll('void-checkbox')] as (HTMLElement & { checked: boolean })[];
    await vi.waitFor(() => expect(boxes().map((b) => b.checked)).toEqual([true, false, false]));

    // Card -> gallery.
    boxes()[2]!.dispatchEvent(new CustomEvent('void-change', { detail: { checked: true }, bubbles: true, composed: true }));
    flush();
    expect(toggle('p3').getAttribute('aria-pressed')).toBe('true');
    expect(submit('p1').textContent!.trim()).toBe('Submit (2)');

    // Untoggle in the gallery.
    toggle('p1').click();
    flush();
    await vi.waitFor(() => expect(boxes().map((b) => b.checked)).toEqual([false, false, true]));
    toggle('p2').click();
    flush();
    submit('p2').click();
    expect(onAnswer).toHaveBeenCalledWith(7, { choices: ['B', 'C'] });
  });

  it('unsent text in Other: Select and Submit in the bar send nothing and say why there', async () => {
    for (const prompt of [single, multi]) {
      const onAnswer = vi.fn();
      const el = await mount({ prompt: { ...prompt, other: true }, attachments: files, onAnswer });
      await vi.waitFor(() => expect(button(bar(el, 'p1'), 'Select A')).toBeDefined());
      type(el, 'Neither is right');
      button(bar(el, 'p1'), 'Select A')!.click();
      flush();
      if (prompt === multi) {
        button(bar(el, 'p1'), /^Submit/)!.click();
        flush();
      }
      expect(onAnswer).not.toHaveBeenCalled();
      expect(el.querySelector('[data-question-waiting]')).toBeNull();
      expect(bar(el, 'p1').querySelector('[role="alert"]')?.textContent).toBe(WARNING);
      expect(typedText(el)).toBe('Neither is right');
      expect(draft()).toContain('Neither is right');
      dispose?.();
      el.remove();
      clearNote(7);
    }
  });

  it('multi: picks survive a rebuild of the card (closing the gallery after a failed send)', async () => {
    const onAnswer = vi.fn().mockRejectedValueOnce(new Error('offline'));
    const el = await mount({ prompt: multi, attachments: files, onAnswer });
    await vi.waitFor(() => expect(el.querySelectorAll('void-checkbox')).toHaveLength(3));
    (bar(el, 'p2').querySelector('void-button[aria-pressed]') as HTMLElement).click();
    flush();
    button(bar(el, 'p2'), /^Submit/)!.click();
    await tick();
    flush();
    await vi.waitFor(() => expect(el.querySelectorAll('void-checkbox')).toHaveLength(3));
    const boxes = () => [...el.querySelectorAll('void-checkbox')] as (HTMLElement & { checked: boolean })[];
    await vi.waitFor(() => expect(boxes().map((b) => b.checked)).toEqual([false, true, false]));
    expect(bar(el, 'p2').querySelector('void-button[aria-pressed]')!.getAttribute('aria-pressed')).toBe('true');
  });

  it('read-only: no action controls in the bar, only the caption', async () => {
    const el = await mount({ prompt: single, attachments: files, currentUsername: 'ann', onAnswer: vi.fn() });
    await vi.waitFor(() => expect(bar(el, 'p1')).not.toBeNull());
    expect(bar(el, 'p1').textContent).toContain('A: Red');
    expect(bar(el, 'p1').querySelector('void-button')).toBeNull();
    expect(bar(el, 'p1').querySelector('void-badge')).toBeNull();
  });

  it('answered elsewhere: the bar shows whether this option was chosen, with no buttons', async () => {
    const responses: PromptResponse[] = [{ messageId: 7, responder: 'kazw', choices: ['A', 'C'], respondedAt: '2026-12-16T12:00:00Z' }];
    const el = await mount({ prompt: multi, attachments: files, responses, onAnswer: vi.fn() });
    await details(el);
    await vi.waitFor(() => expect(bar(el, 'p1')).not.toBeNull());
    expect(bar(el, 'p1').querySelector('void-badge')?.textContent).toBe('Answered: A');
    expect(bar(el, 'p2').querySelector('void-badge')?.textContent).toBe('Answered');
    expect(el.querySelector('void-image-caption void-button')).toBeNull();
  });

  it("the question's own video with one option (Approve + Notes): the option's label answers from the bar", async () => {
    const onAnswer = vi.fn(async () => ({}));
    const review: Prompt = { kind: 'question', mode: 'single', question: 'Review this cut', options: [{ id: 'A', label: 'Approve' }], for: ['kazw'], other: true, otherLabel: 'Notes', media: 'cut' };
    const el = await mount({ prompt: review, attachments: [file('cut', 'cut.mp4', 'video/mp4')], onAnswer: onAnswer as never });
    await vi.waitFor(() => expect(bar(el, 'cut')).not.toBeNull());
    expect(bar(el, 'cut').textContent).toContain('Review this cut');
    button(bar(el, 'cut'), 'Approve')!.click();
    sendNow(el, '[data-attachment="cut"]');
    expect(onAnswer).toHaveBeenCalledWith(7, { choices: ['A'] });
  });

  it("the question's own picture with several options: caption only", async () => {
    const el = await mount({ prompt: { ...single, media: 'p3' }, attachments: files, onAnswer: vi.fn() });
    await vi.waitFor(() => expect(bar(el, 'p3')).not.toBeNull());
    expect(bar(el, 'p3').querySelector('void-button')).toBeNull();
    expect(button(bar(el, 'p1'), 'Select A')).toBeDefined();
  });

  it('option video slides have the same controls', async () => {
    const onAnswer = vi.fn(async () => ({}));
    const prompt: Prompt = { ...single, options: [{ id: 'A', label: 'Fast', media: 'v1' }, { id: 'B', label: 'Still', image: 'p1' }] };
    const el = await mount({ prompt, attachments: [file('v1', 'fast.mp4', 'video/mp4'), files[0]!], onAnswer: onAnswer as never });
    await vi.waitFor(() => expect(bar(el, 'v1')).not.toBeNull());
    expect(bar(el, 'v1').tagName.toLowerCase()).toBe('void-player-caption');
    button(bar(el, 'v1'), 'Select A')!.click();
    sendNow(el, '[data-attachment="v1"]');
    expect(onAnswer).toHaveBeenCalledWith(7, { choices: ['A'] });
  });
});

describe('QuestionCard checklist', () => {
  const checklist: Prompt = {
    kind: 'checklist',
    mode: 'checklist',
    question: 'Release steps',
    options: [
      { id: 'A', label: 'Tag' },
      { id: 'B', label: 'Build image' },
      { id: 'C', label: 'Deploy' },
    ],
    for: ['kazw'],
    other: true,
    otherLabel: 'Notes',
  };
  type Box = HTMLElement & { checked: boolean; disabled: boolean };
  const boxes = (el: HTMLElement) => [...el.querySelectorAll('void-checkbox')] as Box[];
  const tickBox = (box: HTMLElement, checked: boolean) =>
    box.dispatchEvent(new CustomEvent('void-change', { detail: { checked }, bubbles: true, composed: true }));
  const state = (...ids: string[]): ChecklistItemState[] =>
    ids.map((itemId) => ({ itemId, checked: true, checkedBy: 'kazw', checkedAt: '2026-12-19T10:00:00Z' }));

  it('shows the stored ticks and progress; a tick saves that item, disabled while in flight', async () => {
    const [items, setItems] = createSignal<ChecklistItemState[] | undefined>(state('A'));
    let resolve!: (v: unknown) => void;
    const onToggleChecklist = vi.fn(() => new Promise((r) => (resolve = r)));
    const el = document.createElement('div');
    document.body.appendChild(el);
    dispose = render(
      () => (
        <QuestionCard messageId={7} prompt={checklist} checklistState={items()} currentUsername="kazw" currentUserType="user"
          group="g" onAnswer={vi.fn()} onToggleChecklist={onToggleChecklist as never} fallback={<p>plain</p>} />
      ),
      el,
    );
    await loadQuestionSurface();
    await vi.waitFor(() => expect(boxes(el)).toHaveLength(3));
    expect(el.querySelector('[role="group"]')?.getAttribute('aria-label')).toBe('Checklist: Release steps');
    await vi.waitFor(() => expect(boxes(el).map((b) => b.checked)).toEqual([true, false, false]));
    expect(el.querySelector('[data-checklist-progress]')?.textContent).toBe('1 / 3 completed');
    expect(boxes(el).some((b) => b.disabled)).toBe(false);

    tickBox(boxes(el)[1]!, true);
    flush();
    expect(onToggleChecklist).toHaveBeenCalledWith(7, 'B', true);
    await vi.waitFor(() => expect(boxes(el).map((b) => b.disabled)).toEqual([false, true, false]));
    // A second click on the item in flight sends nothing more.
    tickBox(boxes(el)[1]!, false);
    expect(onToggleChecklist).toHaveBeenCalledTimes(1);

    resolve({});
    setItems(state('A', 'B'));
    flush();
    await vi.waitFor(() => expect(boxes(el).map((b) => b.checked)).toEqual([true, true, false]));
    await vi.waitFor(() => expect(boxes(el).map((b) => b.disabled)).toEqual([false, false, false]));
    expect(el.querySelector('[data-checklist-progress]')?.textContent).toBe('2 / 3 completed');
  });

  it('follows ticks made on another device (live state)', async () => {
    const [items, setItems] = createSignal<ChecklistItemState[] | undefined>();
    const el = document.createElement('div');
    document.body.appendChild(el);
    dispose = render(
      () => (
        <QuestionCard messageId={7} prompt={checklist} checklistState={items()} currentUsername="kazw" currentUserType="user"
          group="g" onToggleChecklist={vi.fn()} fallback={<p>plain</p>} />
      ),
      el,
    );
    await loadQuestionSurface();
    await vi.waitFor(() => expect(boxes(el)).toHaveLength(3));
    setItems(state('C'));
    flush();
    await vi.waitFor(() => expect(boxes(el).map((b) => b.checked)).toEqual([false, false, true]));
    expect(el.querySelector('[data-checklist-progress]')?.textContent).toBe('1 / 3 completed');
  });

  it('a failed tick shows why and puts the box back', async () => {
    const onToggleChecklist = vi.fn().mockRejectedValue(new Error('offline'));
    const el = await mount({ prompt: checklist, onToggleChecklist });
    await vi.waitFor(() => expect(boxes(el)).toHaveLength(3));
    tickBox(boxes(el)[0]!, true);
    await vi.waitFor(() => expect(el.querySelector('[role="alert"]')?.textContent).toContain('offline'));
    await vi.waitFor(() => expect(boxes(el)[0]!.checked).toBe(false));
    expect(boxes(el)[0]!.disabled).toBe(false);
  });

  it('a note is sent without locking, and the field is cleared', async () => {
    const onAnswer = vi.fn(async () => ({}));
    const onToggleChecklist = vi.fn(async () => ({}));
    const el = await mount({ prompt: checklist, onAnswer: onAnswer as never, onToggleChecklist });
    await vi.waitFor(() => expect(boxes(el)).toHaveLength(3));
    const surface = el.querySelector('void-a2ui-surface') as HTMLElement & { processPayload: (m: unknown) => void };
    const processed = vi.spyOn(surface, 'processPayload');
    act(el, 'other', { other_text: ' slow build ' });
    expect(onAnswer).toHaveBeenCalledWith(7, { otherText: 'slow build' });
    await new Promise((r) => setTimeout(r, 0));
    flush();
    expect(processed).toHaveBeenCalledWith([
      { version: 'v0.9', updateDataModel: { surfaceId: 'question', path: '/other', value: '' } },
    ]);
    expect(el.querySelector('.sf-question')?.getAttribute('data-question-state')).toBe('open');
    expect(el.querySelector('void-a2ui-surface')).not.toBeNull();
    tickBox(boxes(el)[2]!, true);
    expect(onToggleChecklist).toHaveBeenCalledWith(7, 'C', true);
  });

  it('locks with read-only checked boxes and the completed summary', async () => {
    const response: PromptResponse = {
      messageId: 7, responder: 'kazw', choices: ['A', 'B', 'C'],
      otherText: 'Completed checklist (3/3): A - Tag, B - Build image, C - Deploy', respondedAt: '2026-12-19T10:05:00Z',
    };
    const onToggleChecklist = vi.fn();
    const el = await mount({ prompt: checklist, checklistState: state('A', 'B', 'C'), responses: [response], onToggleChecklist });
    await vi.waitFor(() => expect(boxes(el)).toHaveLength(3));
    await vi.waitFor(() => expect(boxes(el).map((b) => [b.checked, b.disabled])).toEqual([[true, true], [true, true], [true, true]]));
    expect(el.querySelector('.sf-question')?.getAttribute('data-question-state')).toBe('answered');
    expect(el.textContent).toContain('Completed by @kazw');
    expect(el.textContent).toContain('A: Tag, B: Build image, C: Deploy');
    expect(el.querySelector('[data-checklist-progress]')).toBeNull();
    expect(el.querySelector('void-text-field, [data-component-id="other"]')).toBeNull();
    tickBox(boxes(el)[0]!, false);
    expect(onToggleChecklist).not.toHaveBeenCalled();
  });

  it('is read-only for people outside for', async () => {
    const onToggleChecklist = vi.fn();
    const el = await mount({ prompt: checklist, currentUsername: 'bob', onToggleChecklist });
    await vi.waitFor(() => expect(boxes(el)).toHaveLength(3));
    expect(el.textContent).toContain('For @kazw to tick.');
    await vi.waitFor(() => expect(boxes(el).every((b) => b.disabled)).toBe(true));
    tickBox(boxes(el)[0]!, true);
    expect(onToggleChecklist).not.toHaveBeenCalled();
  });
});
