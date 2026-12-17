// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, vi, afterEach } from 'vitest';
import { createSignal, flush } from 'solid-js';
import { render } from '@solidjs/web';
import '@voidable/ui';

vi.mock('@voidable/a2ui/styles.css', () => ({}));
import type { Attachment, Prompt, PromptResponse } from '@workfort/sharkfin-client';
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
    expect(onAnswer).toHaveBeenCalledTimes(1);
    expect(onAnswer).toHaveBeenCalledWith(7, { choices: ['A'] });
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
    flush();
    expect(el.querySelector('.sf-question')?.getAttribute('data-question-state')).toBe('answered');
    act(el, 'choose', { choice: 'A' });
    expect(onAnswer).not.toHaveBeenCalled();
    expect(el.textContent).toContain('B: Bundle');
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
});
