// SPDX-License-Identifier: Apache-2.0
import type { Prompt } from '@workfort/sharkfin-client';
import { describe, expect, it, vi } from 'vitest';
import {
  answerFromAction,
  buildQuestionSurface,
  optionLayout,
  splitOptionLabel,
  checkedItems,
  checklistItemId,
  checklistProgress,
  describeChecklistLock,
  isChecklist,
  sendChecklistToggle,
  withChecklistState,
  canAnswerQuestion,
  describeAnswer,
  parseQuestion,
  questionImageIds,
  questionMediaIds,
  QUESTION_OPTIONS_ID,
  sendAnswer,
  withPromptResponse,
} from '../../src/lib/question';

const meta = (prompt: Record<string, unknown>) => ({ a2ui: [{}], a2ui_prompt: prompt });
const single = {
  kind: 'question',
  mode: 'single',
  question: 'Which?',
  options: [
    { id: 'A', label: 'One' },
    { id: 'B', label: 'Two', image: 'att_b' },
  ],
  for: ['kazw'],
  other: true,
};

describe('parseQuestion', () => {
  it('reads a valid question', () => {
    const q = parseQuestion(meta(single) as never)!;
    expect(q.mode).toBe('single');
    expect(q.options.map((o) => o.id)).toEqual(['A', 'B']);
    expect(q.other).toBe(true);
  });
  it('refuses missing card, bad mode, duplicate ids', () => {
    expect(parseQuestion(undefined)).toBeNull();
    expect(parseQuestion({ a2ui_prompt: single } as never)).toBeNull();
    expect(parseQuestion(meta({ ...single, mode: 'x' }) as never)).toBeNull();
    expect(parseQuestion(meta({ ...single, options: [{ id: 'A', label: 'a' }, { id: 'A', label: 'b' }] }) as never)).toBeNull();
  });
});

describe('who may answer', () => {
  const q = parseQuestion(meta(single) as never)!;
  it('only people in for', () => {
    expect(canAnswerQuestion(q, 'kazw', 'user')).toBe(true);
    expect(canAnswerQuestion(q, 'other', 'user')).toBe(false);
  });
  it('any person when for is empty, never agents', () => {
    const open = { ...q, for: [] };
    expect(canAnswerQuestion(open, 'x', 'user')).toBe(true);
    expect(canAnswerQuestion(open, 'bot', 'agent')).toBe(false);
    expect(canAnswerQuestion(open, undefined, 'user')).toBe(false);
  });
});

describe('buildQuestionSurface', () => {
  const q = parseQuestion(meta(single) as never)!;
  const comps = (msgs: unknown[]) =>
    (msgs[1] as { updateComponents: { components: { id: string; component: string; disabled?: boolean }[] } })
      .updateComponents.components;
  it('pick one: a button per option, picture outside the button, other field', () => {
    const c = comps(buildQuestionSurface(q, { interactive: true, chosen: new Set() }));
    expect(c.filter((x) => x.component === 'Button' && x.id.endsWith('-pick'))).toHaveLength(2);
    expect(c.find((x) => x.id === 'opt-B-img')?.component).toBe('Image');
    expect(c.some((x) => x.component === 'TextField')).toBe(true);
    expect(c.some((x) => x.id === 'submit')).toBe(false);
  });
  it('several: checkboxes and Submit', () => {
    const c = comps(buildQuestionSurface({ ...q, mode: 'multi' }, { interactive: true, chosen: new Set() }));
    expect(c.filter((x) => x.component === 'CheckBox')).toHaveLength(2);
    expect(c.some((x) => x.id === 'submit')).toBe(true);
  });
  it('locked: no buttons, no fields, chosen marked', () => {
    const c = comps(buildQuestionSurface(q, { interactive: false, chosen: new Set(['B']) }));
    expect(c.some((x) => x.component === 'Button')).toBe(false);
    expect(c.some((x) => x.component === 'TextField')).toBe(false);
    expect(JSON.stringify(c)).toContain('B: Two (chosen)');
  });
});

describe('answers', () => {
  const q = parseQuestion(meta(single) as never)!;
  it('maps actions', () => {
    expect(answerFromAction(q, 'choose', { choice: 'A' })).toEqual({ choices: ['A'] });
    expect(answerFromAction(q, 'choose', { choice: 'Z' })).toHaveProperty('error');
    expect(answerFromAction(q, 'submit', { choices: { A: true, B: true } })).toEqual({ choices: ['A', 'B'] });
    expect(answerFromAction(q, 'submit', { choices: {} })).toHaveProperty('error');
    expect(answerFromAction(q, 'other', { other_text: ' later ' })).toEqual({ otherText: 'later' });
  });
  it('describes and lists picture ids', () => {
    expect(describeAnswer(q, { messageId: 1, responder: 'kazw', choices: ['B'], otherText: 'x', respondedAt: '' })).toBe(
      'B: Two, Other: x',
    );
    expect([...questionImageIds(q)]).toEqual(['att_b']);
  });
  it('withPromptResponse sets only that message', () => {
    const list = [{ id: 1 }, { id: 2 }];
    const r = { messageId: 2, responder: 'k', choices: ['A'], respondedAt: '' };
    const next = withPromptResponse(list, 2, r);
    expect(next[0]).toBe(list[0]);
    expect(next[1].promptResponses).toEqual([r]);
    expect(withPromptResponse(list, 9, r)).toBe(list);
  });
});

describe('sendAnswer', () => {
  const r = { messageId: 5, responder: 'kazw', choices: ['A'], respondedAt: '2026-12-16T12:00:00Z' };
  it('applies the stored answer', async () => {
    const apply = vi.fn();
    const client = { a2uiRespond: vi.fn().mockResolvedValue({ response: r }), history: vi.fn() };
    await expect(sendAnswer(client, 'c', 5, { choices: ['A'] }, apply)).resolves.toEqual({ response: r });
    expect(apply).toHaveBeenCalledWith(5, r);
  });
  it('a conflict fetches and returns the answer that won', async () => {
    const apply = vi.fn();
    const client = {
      a2uiRespond: vi.fn().mockRejectedValue(new Error('question already answered')),
      history: vi.fn().mockResolvedValue([{ id: 5, promptResponses: [r] }]),
    };
    await expect(sendAnswer(client, 'c', 5, { choices: ['B'] }, apply)).resolves.toEqual({ response: r, conflict: true });
    expect(client.history).toHaveBeenCalledWith('c', { before: 6, limit: 1 });
    expect(apply).toHaveBeenCalledWith(5, r);
  });
  it('other errors are thrown', async () => {
    const client = { a2uiRespond: vi.fn().mockRejectedValue(new Error('offline')), history: vi.fn() };
    await expect(sendAnswer(client, 'c', 5, { choices: ['A'] }, vi.fn())).rejects.toThrow('offline');
  });
});

describe('questions with videos', () => {
  const review = parseQuestion(
    meta({
      kind: 'question',
      mode: 'single',
      question: 'Review this cut',
      options: [{ id: 'A', label: 'Approve' }],
      for: ['kazw'],
      other: true,
      other_label: 'Notes',
      media: 'att_cut',
    }) as never,
  )!;
  const gallery = parseQuestion(
    meta({
      kind: 'question',
      mode: 'single',
      question: 'Which intro?',
      options: [
        { id: 'A', label: 'Fast', media: 'att_a' },
        { id: 'B', label: 'Slow', media: 'att_b' },
        { id: 'C', label: 'Still', image: 'att_c' },
      ],
    }) as never,
  )!;
  const kinds = (id: string) => (id === 'att_c' || id === 'att_img' ? 'image' : 'video') as 'image' | 'video';
  type C = { id: string; component: string; children?: string[]; label?: string; [k: string]: unknown };
  const comps = (msgs: unknown[]) => (msgs[1] as { updateComponents: { components: C[] } }).updateComponents.components;

  it('parses media and the other label (snake or camel case)', () => {
    expect(review.media).toBe('att_cut');
    expect(review.otherLabel).toBe('Notes');
    expect(review.options).toHaveLength(1);
    expect(gallery.options[0].media).toBe('att_a');
    expect(parseQuestion(meta({ ...single, otherLabel: 'Why' }) as never)!.otherLabel).toBe('Why');
    expect(parseQuestion(meta({ ...single, media: 7 }) as never)).toBeNull();
    expect(parseQuestion(meta({ ...single, options: [{ id: 'A', label: 'a', media: 3 }] }) as never)).toBeNull();
  });

  it('lists every embedded attachment', () => {
    expect([...questionMediaIds(review)]).toEqual(['att_cut']);
    expect([...questionMediaIds(gallery)].sort()).toEqual(['att_a', 'att_b', 'att_c']);
    expect([...questionImageIds(gallery)].sort()).toEqual(['att_a', 'att_b', 'att_c']);
  });

  it("lists the message's other pictures, but no other files, removed pictures or ones without a link", () => {
    const file = (id: string, more: object = {}) => ({ id, filename: id, contentType: 'image/png', sizeBytes: 1, inline: true, url: `/${id}`, ...more }) as never;
    const files = [
      file('att_cut', { contentType: 'video/webm' }),
      file('one'),
      file('pdf', { contentType: 'application/pdf', inline: false }),
      file('gone', { removal: {} }),
      file('unlinked', { url: undefined }),
      file('two'),
    ];
    expect([...questionMediaIds(review, files)]).toEqual(['att_cut', 'one', 'two']);
    expect([...questionMediaIds(null, files)]).toEqual([]);
  });

  it('prompt-level video above the question, then the free text field and the button, strict Video props only', () => {
    const c = comps(buildQuestionSurface(review, { interactive: true, chosen: new Set() }, kinds));
    const video = c.find((x) => x.id === 'prompt-media')!;
    expect(video.component).toBe('Video');
    expect(video.url).toBe('sharkfin-attachment:att_cut');
    expect(Object.keys(video).sort()).toEqual(['accessibility', 'component', 'id', 'url']);
    expect(c.find((x) => x.id === 'body')!.children).toEqual(['prompt-media', 'question', 'other', QUESTION_OPTIONS_ID]);
    expect(c.find((x) => x.id === 'other')!.label).toBe('Notes');
    // Without pictures or videos on options the options stay a column.
    expect(c.find((x) => x.id === QUESTION_OPTIONS_ID)!.component).toBe('Column');
  });

  it('a prompt-level picture is an Image', () => {
    const c = comps(buildQuestionSurface({ ...review, media: 'att_img' }, { interactive: true, chosen: new Set() }, kinds));
    expect(c.find((x) => x.id === 'prompt-media')!.component).toBe('Image');
  });

  it('option videos and pictures in the grid row', () => {
    const c = comps(buildQuestionSurface(gallery, { interactive: true, chosen: new Set() }, kinds));
    expect(c.find((x) => x.id === 'opt-A-media')!.component).toBe('Video');
    expect(c.find((x) => x.id === 'opt-B-media')!.component).toBe('Video');
    expect(c.find((x) => x.id === 'opt-C-img')!.component).toBe('Image');
    expect(c.find((x) => x.id === QUESTION_OPTIONS_ID)!.component).toBe('Row');
    for (const v of c.filter((x) => x.component === 'Video')) {
      expect(Object.keys(v).every((k) => ['id', 'component', 'url', 'accessibility', 'weight'].includes(k))).toBe(true);
    }
    // The media sits above the option's button, outside it.
    expect(c.find((x) => x.id === 'opt-A')!.children).toEqual(['opt-A-media', 'opt-A-pick']);
  });

  it('describes a free text answer with the other label', () => {
    expect(describeAnswer(review, { messageId: 1, responder: 'kazw', choices: [], otherText: 'tighten', respondedAt: '' })).toBe(
      'Notes: tighten',
    );
  });
});

describe('checklists', () => {
  const checklist = {
    kind: 'checklist',
    mode: 'checklist',
    question: 'Steps',
    options: [
      { id: 'A', label: 'Tag' },
      { id: 'B', label: 'Deploy' },
    ],
    for: ['kazw'],
    other: true,
    other_label: 'Notes',
  };
  const st = (itemId: string, checked = true) => ({ itemId, checked, checkedBy: 'kazw', checkedAt: '2026-12-19T10:00:00Z' });

  it('parses a checklist and refuses a bad mode', () => {
    const p = parseQuestion(meta(checklist))!;
    expect(p.kind).toBe('checklist');
    expect(isChecklist(p)).toBe(true);
    expect(p.otherLabel).toBe('Notes');
    expect(parseQuestion(meta({ ...checklist, mode: 'multi' }))).toBeNull();
    expect(parseQuestion(meta({ ...single, mode: 'checklist' }))).toBeNull();
  });

  it('builds one CheckBox per item bound to /items, with the stored ticks', () => {
    const p = parseQuestion(meta(checklist))!;
    const msgs = buildQuestionSurface(p, { interactive: true, chosen: new Set(['B']) }) as Record<string, any>[];
    const components = msgs[1].updateComponents.components as Record<string, unknown>[];
    expect(components.filter((c) => c.component === 'CheckBox')).toEqual([
      { id: 'item-A', component: 'CheckBox', label: 'A: Tag', value: { path: '/items/A' } },
      { id: 'item-B', component: 'CheckBox', label: 'B: Deploy', value: { path: '/items/B' } },
    ]);
    expect(components.some((c) => c.id === 'other')).toBe(true);
    expect(components.some((c) => c.id === 'submit')).toBe(false);
    expect(msgs[2].updateDataModel.value).toEqual({ items: { A: false, B: true }, other: '' });
    // Locked: no notes field.
    const locked = buildQuestionSurface(p, { interactive: false, chosen: new Set(['A', 'B']) }) as Record<string, any>[];
    expect((locked[1].updateComponents.components as Record<string, unknown>[]).some((c) => c.id === 'other')).toBe(false);
  });

  it('reads item IDs, checked items and progress', () => {
    const p = parseQuestion(meta(checklist))!;
    expect(checklistItemId(p, 'item-B')).toBe('B');
    expect(checklistItemId(p, 'item-Z')).toBeUndefined();
    expect(checklistItemId(p, 'opt-A-pick')).toBeUndefined();
    const checked = checkedItems(p, [st('A'), st('B', false), st('Z')]);
    expect([...checked]).toEqual(['A']);
    expect(checklistProgress(p, checked)).toBe('1 / 2 completed');
  });

  it('describes a completed and a resolved lock', () => {
    const p = parseQuestion(meta(checklist))!;
    const base = { messageId: 1, responder: 'kazw', respondedAt: '2026-12-19T10:00:00Z' };
    expect(describeChecklistLock(p, { ...base, choices: ['A', 'B'], otherText: 'Completed checklist (2/2): A - Tag, B - Deploy' }))
      .toEqual({ verb: 'Completed', text: 'A: Tag, B: Deploy' });
    expect(describeChecklistLock(p, { ...base, choices: [], otherText: 'Done in Flow' })).toEqual({ verb: 'Resolved', text: 'Done in Flow' });
  });

  it('withChecklistState and sendChecklistToggle update only that message', async () => {
    const list = [{ id: 1 }, { id: 2 }];
    expect(withChecklistState(list, 2, [st('A')])).toEqual([{ id: 1 }, { id: 2, checklistState: [st('A')] }]);
    expect(withChecklistState(list, 9, [st('A')])).toBe(list);

    const response = { messageId: 2, responder: 'kazw', choices: ['A', 'B'], respondedAt: 'x' };
    const client = { a2uiChecklistToggle: vi.fn().mockResolvedValue({ checklistState: [st('A'), st('B')], response }) };
    const applyState = vi.fn();
    const applyResponse = vi.fn();
    await sendChecklistToggle(client as never, 2, 'B', true, applyState, applyResponse);
    expect(client.a2uiChecklistToggle).toHaveBeenCalledWith(2, 'B', true);
    expect(applyState).toHaveBeenCalledWith(2, [st('A'), st('B')]);
    expect(applyResponse).toHaveBeenCalledWith(2, response);

    client.a2uiChecklistToggle.mockRejectedValueOnce(new Error('question already answered'));
    await expect(sendChecklistToggle(client as never, 2, 'A', false, applyState, applyResponse)).rejects.toThrow('already answered');
  });
});

describe('buildQuestionSurface: Insert timestamp', () => {
  const q = parseQuestion({
    a2ui: [{}],
    a2ui_prompt: { kind: 'question', mode: 'single', question: 'Q?', options: [{ id: 'A', label: 'Yes' }], other: true },
  })!;
  const ids = (m: unknown[]) =>
    ((m[1] as { updateComponents: { components: { id: string; children?: string[] }[] } }).updateComponents.components);
  it('puts a multi-line field across the card, with a row for its button only when asked', () => {
    const on = ids(buildQuestionSurface(q, { interactive: true, chosen: new Set(), timestamp: true }));
    expect(on.find((c) => c.id === 'other-row')!.children).toEqual(['other-timestamp']);
    expect(on.find((c) => c.id === 'body')!.children!.slice(-2)).toEqual(['other', 'other-row']);
    expect(on.find((c) => c.id === 'other')).toMatchObject({ component: 'TextField', variant: 'longText' });
    const off = ids(buildQuestionSurface(q, { interactive: true, chosen: new Set() }));
    expect(off.find((c) => c.id === 'other-timestamp')).toBeUndefined();
    expect(off.find((c) => c.id === 'other-row')).toBeUndefined();
    expect(off.find((c) => c.id === 'body')!.children!.slice(-1)).toEqual(['other']);
  });
});

describe('option layout', () => {
  const ask = (labels: string[], more: Partial<Prompt> = {}): Prompt => ({
    kind: 'question', mode: 'single', question: 'Q?', options: labels.map((label, i) => ({ id: 'ABCDE'[i]!, label })), ...more,
  });
  it('one row of buttons under a picture when few and short, else a list; a grid with pictures to compare', () => {
    const picture = { primary: 'p', strip: [] };
    expect(optionLayout(ask(['Send back', 'Approve']), picture)).toBe('buttons');
    expect(optionLayout(ask(['Send back', 'Approve']), { strip: [] })).toBe('list');
    expect(optionLayout(ask(['One', 'Two', 'Three', 'Four']), picture)).toBe('list');
    expect(optionLayout(ask(['Approve it, but only after the release']), picture)).toBe('list');
    expect(optionLayout(ask(['One', 'Two'], { mode: 'multi' }), picture)).toBe('list');
    expect(optionLayout({ ...ask([]), options: [{ id: 'A', label: 'Red', image: 'p1' }, { id: 'B', label: 'Blue' }] }, { strip: [] })).toBe('grid');
  });

  it.each([
    ['Your own account. Works right away.', 'Your own account', 'Works right away.'],
    ['Yes \u2014 automate both', 'Yes', 'automate both'],
    ['Later - after the release', 'Later', 'after the release'],
    ['Wait? Ask Ann first', 'Wait?', 'Ask Ann first'],
    ['Ship first', 'Ship first', ''],
    ['Bundle with 0.23', 'Bundle with 0.23', ''],
    ['Use a tool, e.g. Make', 'Use a tool, e.g. Make', ''],
    ['Run `a - b` now', 'Run `a - b` now', ''],
    ['Keep **this. That** too', 'Keep **this. That** too', ''],
    ['Well-known name', 'Well-known name', ''],
  ])('splits %j', (label, title, detail) => {
    const s = splitOptionLabel(label);
    expect([s.title, s.detail]).toEqual([title, detail]);
    // Nothing is lost for who reads it aloud or copies it.
    expect(s.title + s.sep + s.detail).toBe(label);
  });

  it('a closed answered card has only the question', () => {
    const c = (buildQuestionSurface(ask(['Yes'], { other: true }), { interactive: false, chosen: new Set(['A']), compact: true })[1] as {
      updateComponents: { components: { id: string }[] };
    }).updateComponents.components;
    expect(c.map((x) => x.id)).toEqual(['root', 'question', 'body']);
  });
});
