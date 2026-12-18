// SPDX-License-Identifier: Apache-2.0
// Questions in chat (A2UI): read a question message's metadata and build the card's A2UI surface.
import type { MessageMetadata, Prompt, PromptOption, PromptResponse } from '@workfort/sharkfin-client';

/** The basic catalog Voidable's surface renders (v0.9). */
export const QUESTION_CATALOG_ID = 'https://a2ui.org/specification/v0_9/catalogs/basic/catalog.json';
export const QUESTION_SURFACE_ID = 'question';
/** The component holding the options: a Row when they have pictures, which the card lays out as a grid. */
export const QUESTION_OPTIONS_ID = 'options';
/** URL scheme the card uses for a picture option; the surface's own Image refuses relative links. */
/** The Other answer's text field. */
export const OTHER_FIELD_ID = 'other';
/** The question's own video or picture, between the question and the options. */
export const PROMPT_MEDIA_ID = 'prompt-media';
/** The free text answer's name when the question gives none. */
export const DEFAULT_OTHER_LABEL = 'Other';
export const ATTACHMENT_SCHEME = 'sharkfin-attachment:';

/** The question of a message with a card (`metadata.a2ui` and a valid `metadata.a2ui_prompt`), or null. */
export function parseQuestion(metadata: MessageMetadata | undefined | null): Prompt | null {
  if (!metadata || typeof metadata !== 'object') return null;
  if (!Array.isArray(metadata.a2ui) || metadata.a2ui.length === 0) return null;
  const p = metadata.a2ui_prompt as Partial<Prompt> | undefined;
  if (!p || typeof p !== 'object' || p.kind !== 'question') return null;
  if (p.mode !== 'single' && p.mode !== 'multi') return null;
  if (typeof p.question !== 'string' || !Array.isArray(p.options) || p.options.length === 0) return null;
  const ids = new Set<string>();
  const options: PromptOption[] = [];
  for (const o of p.options as unknown[]) {
    if (!o || typeof o !== 'object') return null;
    const { id, label, image, media } = o as PromptOption;
    if (typeof id !== 'string' || id === '' || typeof label !== 'string' || ids.has(id)) return null;
    if (image !== undefined && typeof image !== 'string') return null;
    if (media !== undefined && typeof media !== 'string') return null;
    ids.add(id);
    options.push({ id, label, ...(image ? { image } : {}), ...(media ? { media } : {}) });
  }
  const forUsers = Array.isArray(p.for) ? p.for.filter((u): u is string => typeof u === 'string') : [];
  // The server stores snake_case (`other_label`); a client-built prompt has camelCase.
  const raw = p as Partial<Prompt> & { other_label?: unknown };
  const media = raw.media;
  if (media !== undefined && typeof media !== 'string') return null;
  const otherLabel = typeof raw.other_label === 'string' ? raw.other_label : typeof raw.otherLabel === 'string' ? raw.otherLabel : '';
  return {
    kind: 'question',
    mode: p.mode,
    question: p.question,
    options,
    for: forUsers,
    other: p.other === true,
    ...(media ? { media } : {}),
    ...(otherLabel.trim() ? { otherLabel: otherLabel.trim() } : {}),
  };
}

/** Whether `username` (of identity `type`) may answer: someone in `for`, or any person when `for` is empty. */
export function canAnswerQuestion(prompt: Prompt, username: string | undefined, type: string | undefined): boolean {
  if (!username) return false;
  if (prompt.for && prompt.for.length > 0) return prompt.for.includes(username);
  return type === undefined || type === 'user';
}

/** An option's picture or video: its media, else its image. */
export function optionMediaId(o: PromptOption): string | undefined {
  return o.media || o.image || undefined;
}

/**
 * Attachment IDs a question shows on its card (the question's own media, the options' pictures and videos), which
 * the message's file list doesn't show again.
 */
export function questionMediaIds(prompt: Prompt | null): Set<string> {
  const ids = new Set<string>();
  if (prompt?.media) ids.add(prompt.media);
  for (const o of prompt?.options ?? []) {
    const id = optionMediaId(o);
    if (id) ids.add(id);
  }
  return ids;
}

/** @deprecated The same as questionMediaIds: every attachment the card shows. */
export const questionImageIds = questionMediaIds;

/** The free text answer's name. */
export function otherLabel(prompt: Prompt): string {
  return prompt.otherLabel || DEFAULT_OTHER_LABEL;
}

/** What an attachment on the card is drawn as. */
export type QuestionMediaKind = 'image' | 'video';
/** Whether an attachment is a picture or a video; unknown attachments are treated by how they are linked. */
export type QuestionMediaKindOf = (id: string) => QuestionMediaKind | undefined;

/** Readable summary of an answer, e.g. "A: Ship it, Other: later". */
export function describeAnswer(prompt: Prompt, response: PromptResponse): string {
  const parts = response.choices.map((c) => {
    const o = prompt.options.find((x) => x.id === c);
    return o ? `${o.id}: ${o.label}` : c;
  });
  if (response.otherText) parts.push(`${otherLabel(prompt)}: ${response.otherText}`);
  return parts.join(', ');
}

export interface QuestionState {
  /** Buttons and fields answer; false when locked, read-only or sending. */
  interactive: boolean;
  /** Option IDs marked as chosen (the answer, once there is one). */
  chosen: ReadonlySet<string>;
}

type Component = Record<string, unknown> & { id: string; component: string };

/**
 * The card's A2UI messages: one button per option (pick one), checkboxes and Submit (several),
 * and a text field with its own Send button (other). A picture sits above its option's button,
 * outside it, so looking at it never chooses. A video is a strict v0.9 `Video` (url and accessibility only), which
 * the card draws as a player that opens in the question's gallery; `kindOf` tells videos from pictures.
 */
export function buildQuestionSurface(prompt: Prompt, state: QuestionState, kindOf?: QuestionMediaKindOf): unknown[] {
  const multi = prompt.mode === 'multi';
  const components: Component[] = [
    { id: 'root', component: 'Card', child: 'body' },
    { id: 'question', component: 'Text', text: prompt.question, variant: 'body' },
  ];
  /** A picture or a video of the card; an option's image is always a picture. */
  const mediaComponent = (id: string, attachment: string, label: string, picture: boolean): Component =>
    !picture && kindOf?.(attachment) !== 'image'
      ? { id, component: 'Video', url: ATTACHMENT_SCHEME + attachment, accessibility: { label } }
      : { id, component: 'Image', url: ATTACHMENT_SCHEME + attachment, description: label };
  if (prompt.media) components.push(mediaComponent(PROMPT_MEDIA_ID, prompt.media, prompt.question, false));
  const optionIds: string[] = [];
  for (const o of prompt.options) {
    const id = o.id!;
    const key = `opt-${id}`;
    const chosen = state.chosen.has(id);
    const text = `${id}: ${o.label}${chosen ? ' (chosen)' : ''}`;
    const parts: string[] = [];
    if (o.media) {
      components.push(mediaComponent(`${key}-media`, o.media, `${id}: ${o.label}`, false));
      parts.push(`${key}-media`);
    } else if (o.image) {
      components.push(mediaComponent(`${key}-img`, o.image, `${id}: ${o.label}`, true));
      parts.push(`${key}-img`);
    }
    if (multi && state.interactive) {
      components.push({ id: `${key}-pick`, component: 'CheckBox', label: text, value: { path: `/choices/${id}` } });
      parts.push(`${key}-pick`);
    } else if (state.interactive) {
      components.push({ id: `${key}-text`, component: 'Text', text });
      components.push({
        id: `${key}-pick`,
        component: 'Button',
        child: `${key}-text`,
        action: { event: { name: 'choose', context: { choice: id } } },
      });
      parts.push(`${key}-pick`);
    } else {
      // Locked or read-only: plain text (the basic catalog has no disabled buttons), the choice marked.
      components.push({ id: `${key}-pick`, component: 'Text', text });
      parts.push(`${key}-pick`);
    }
    components.push({ id: key, component: 'Column', children: parts });
    optionIds.push(key);
  }
  const hasMedia = prompt.options.some((o) => optionMediaId(o));
  components.push({
    id: QUESTION_OPTIONS_ID,
    component: hasMedia ? 'Row' : 'Column',
    children: optionIds,
  });
  const children = prompt.media ? ['question', PROMPT_MEDIA_ID, QUESTION_OPTIONS_ID] : ['question', QUESTION_OPTIONS_ID];
  if (multi && state.interactive) {
    components.push(
      { id: 'submit-text', component: 'Text', text: 'Submit' },
      {
        id: 'submit',
        component: 'Button',
        child: 'submit-text',
        variant: 'primary',
        action: { event: { name: 'submit', context: { choices: { path: '/choices' } } } },
      },
    );
    children.push('submit');
  }
  if (prompt.other && state.interactive) {
    components.push(
      { id: OTHER_FIELD_ID, component: 'TextField', label: otherLabel(prompt), value: { path: '/other' } },
      { id: 'other-send-text', component: 'Text', text: 'Send' },
      {
        id: 'other-send',
        component: 'Button',
        child: 'other-send-text',
        action: { event: { name: 'other', context: { other_text: { path: '/other' } } } },
      },
      { id: 'other-row', component: 'Row', children: [OTHER_FIELD_ID, 'other-send'], align: 'end' },
    );
    children.push('other-row');
  }
  components.push({ id: 'body', component: 'Column', children });
  const choices: Record<string, boolean> = {};
  for (const o of prompt.options) choices[o.id!] = false;
  return [
    { version: 'v0.9', createSurface: { surfaceId: QUESTION_SURFACE_ID, catalogId: QUESTION_CATALOG_ID } },
    { version: 'v0.9', updateComponents: { surfaceId: QUESTION_SURFACE_ID, components } },
    { version: 'v0.9', updateDataModel: { surfaceId: QUESTION_SURFACE_ID, path: '/', value: { choices, other: '' } } },
  ];
}

/** The answer an action asks for, or an error to show. */
export function answerFromAction(
  prompt: Prompt,
  name: string,
  context: Record<string, unknown>,
): { choices?: string[]; otherText?: string } | { error: string } {
  if (name === 'choose') {
    const choice = context.choice;
    if (typeof choice !== 'string' || !prompt.options.some((o) => o.id === choice)) return { error: 'Unknown option.' };
    return { choices: [choice] };
  }
  if (name === 'submit') {
    const picked = context.choices && typeof context.choices === 'object' ? (context.choices as Record<string, unknown>) : {};
    const choices = prompt.options.map((o) => o.id!).filter((id) => picked[id] === true);
    if (choices.length === 0) return { error: 'Pick at least one option.' };
    return { choices };
  }
  if (name === 'other') {
    const text = typeof context.other_text === 'string' ? context.other_text.trim() : '';
    if (!text) return { error: 'Write an answer first.' };
    return { otherText: text };
  }
  return { error: 'Unknown action.' };
}

/** What the card gets back from sending an answer. */
export interface AnswerOutcome {
  /** The stored answer: yours, or on a conflict the one that won. */
  response?: PromptResponse;
  /** Someone else answered first. */
  conflict?: boolean;
}

interface AnswerClient {
  a2uiRespond(target: number, answer: { choices?: string[]; otherText?: string }): Promise<{ response?: PromptResponse }>;
  history(channel: string, opts?: { before?: number; limit?: number }): Promise<{ id?: number; promptResponses?: PromptResponse[] }[]>;
}

/**
 * Sends an answer and hands the stored one to `apply`. A conflict fetches the question again
 * and returns the answer that won; other errors are thrown for the card to show.
 */
export async function sendAnswer(
  client: AnswerClient,
  channel: string | undefined,
  messageId: number,
  answer: { choices?: string[]; otherText?: string },
  apply: (messageId: number, response: PromptResponse) => void,
): Promise<AnswerOutcome> {
  try {
    const res = await client.a2uiRespond(messageId, answer);
    if (res?.response) apply(messageId, res.response);
    return { response: res?.response };
  } catch (err) {
    const msg = err instanceof Error ? err.message : String(err ?? '');
    if (!/already answered/i.test(msg)) throw err;
    let won: PromptResponse | undefined;
    if (channel) {
      try {
        const [m] = await client.history(channel, { before: messageId + 1, limit: 1 });
        if (m?.id === messageId) won = m.promptResponses?.[0];
      } catch {
        // The a2ui.responded push still brings it.
      }
    }
    if (won) apply(messageId, won);
    return { response: won, conflict: true };
  }
}

/** Store helper: sets a message's answer, keeping every other message as it is. */
export function withPromptResponse<T extends { id?: number; promptResponses?: PromptResponse[] }>(
  list: T[],
  messageId: number,
  response: PromptResponse,
): T[] {
  const idx = list.findIndex((m) => m.id === messageId);
  if (idx === -1) return list;
  const next = list.slice();
  next[idx] = { ...list[idx], promptResponses: [response] };
  return next;
}
