// SPDX-License-Identifier: Apache-2.0
// Questions in chat (A2UI): read a question message's metadata and build the card's A2UI surface.
import type {
  Attachment,
  ChecklistItemState,
  ChecklistUpdate,
  MessageMetadata,
  Prompt,
  PromptHeader,
  PromptOption,
  PromptStep,
  PromptResponse,
} from '@workfort/sharkfin-client';
import { safeLinkUrl } from './agent-card';
import { attachmentKind } from './attachments';
import { isSafeEntityRoute } from './entities';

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
/** The row of the message's other pictures, under the question's own. */
export const PROMPT_STRIP_ID = 'prompt-strip';
/** The free text answer's name when the question gives none. */
export const DEFAULT_OTHER_LABEL = 'Other';
export const ATTACHMENT_SCHEME = 'sharkfin-attachment:';

/** An answer to send. */
export interface AnswerInput {
  choices?: string[];
  otherText?: string;
  /** Goes with the chosen option, such as text left in the free text field; never an answer by itself. */
  note?: string;
}

/** Where a decision card's link goes: an https address, or a path in the Fort. Anything else is null. */
export function safeActionUrl(value: unknown): string | null {
  if (!isSafeEntityRoute(value)) return null;
  if (value.startsWith('/')) return value;
  const url = safeLinkUrl(value);
  return url?.startsWith('https:') ? url : null;
}

const str = (v: unknown): string => (typeof v === 'string' ? v : '');

/** The stored header (snake_case, or a client-built one in camelCase). */
function parseHeader(raw: unknown): PromptHeader | undefined {
  if (!raw || typeof raw !== 'object') return undefined;
  const h = raw as Record<string, unknown>;
  const title = str(h.title);
  if (!title) return undefined;
  const actionUrl = str(h.action_url ?? h.actionUrl);
  return {
    title,
    subtitle: str(h.subtitle),
    icon: str(h.icon),
    ...(actionUrl ? { actionUrl, actionLabel: str(h.action_label ?? h.actionLabel) } : {}),
  };
}

function parseSteps(raw: unknown): PromptStep[] {
  if (!Array.isArray(raw)) return [];
  return raw.filter(
    (s): s is PromptStep => Boolean(s) && typeof s.label === 'string' && (s.state === 'done' || s.state === 'current' || s.state === 'upcoming'),
  );
}

/** Whether an option's choice may come with a note. */
export const takesNote = (o: PromptOption): boolean => Boolean(o.allowNote || o.requiresNote);

/** Whether a question is drawn as the structured decision card. */
export function isDecisionCard(prompt: Prompt): boolean {
  return (
    prompt.kind === 'question' &&
    Boolean(prompt.header || prompt.steps?.length || prompt.options.some((o) => o.requiresNote || (o.allowNote && !prompt.other)))
  );
}

/**
 * The pictures and videos of a decision card, the large one first: the question's own, the options', then every
 * other picture of the message.
 */
export function decisionMediaIds(prompt: Prompt, attachments: readonly Attachment[] | undefined): string[] {
  const all = attachments ?? [];
  const named = [prompt.media, ...prompt.options.map(optionMediaId)].filter((id) => all.some((a) => a.id === id));
  return [...new Set([...named, ...all.filter((a) => !a.removal && attachmentKind(a) === 'image').map((a) => a.id)])] as string[];
}

/** The question of a message with a card (`metadata.a2ui` and a valid `metadata.a2ui_prompt`), or null. */
export function parseQuestion(metadata: MessageMetadata | undefined | null): Prompt | null {
  if (!metadata || typeof metadata !== 'object') return null;
  if (!Array.isArray(metadata.a2ui) || metadata.a2ui.length === 0) return null;
  const p = metadata.a2ui_prompt as Partial<Prompt> | undefined;
  if (!p || typeof p !== 'object') return null;
  if (p.kind === 'question') {
    if (p.mode !== 'single' && p.mode !== 'multi') return null;
  } else if (p.kind === 'checklist') {
    if (p.mode !== 'checklist') return null;
  } else {
    return null;
  }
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
    const wire = o as { allow_note?: unknown; requires_note?: unknown; allowNote?: unknown; requiresNote?: unknown };
    const requiresNote = (wire.requires_note ?? wire.requiresNote) === true;
    const allowNote = requiresNote || (wire.allow_note ?? wire.allowNote) === true;
    options.push({
      id,
      label,
      ...(image ? { image } : {}),
      ...(media ? { media } : {}),
      ...(allowNote ? { allowNote } : {}),
      ...(requiresNote ? { requiresNote } : {}),
    });
  }
  const forUsers = Array.isArray(p.for) ? p.for.filter((u): u is string => typeof u === 'string') : [];
  // The server stores snake_case (`other_label`); a client-built prompt has camelCase.
  const raw = p as Partial<Prompt> & { other_label?: unknown };
  const media = raw.media;
  if (media !== undefined && typeof media !== 'string') return null;
  const otherLabel = typeof raw.other_label === 'string' ? raw.other_label : typeof raw.otherLabel === 'string' ? raw.otherLabel : '';
  const header = parseHeader(raw.header);
  const steps = parseSteps(raw.steps);
  return {
    kind: p.kind,
    mode: p.mode,
    question: p.question,
    options,
    for: forUsers,
    other: p.other === true,
    ...(media ? { media } : {}),
    ...(otherLabel.trim() ? { otherLabel: otherLabel.trim() } : {}),
    ...(header ? { header } : {}),
    ...(steps.length > 0 ? { steps } : {}),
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

/** A question's own pictures: the large one (or video), and the small ones in a row under it. */
export interface PromptMedia {
  primary?: string;
  strip: string[];
}

/**
 * The pictures a question shows above its options: its own media, then every other picture of the message that no
 * option shows. Without media of its own the first of them is the large one, unless the options have pictures: those
 * are what is compared, so the others stay small. A removed picture, or one without a link, stays in the file list.
 */
export function promptMedia(prompt: Prompt, attachments: readonly Attachment[] | undefined): PromptMedia {
  const named = new Set([prompt.media, ...prompt.options.map(optionMediaId)]);
  const others = (attachments ?? [])
    .filter((a) => a.url && !a.removal && attachmentKind(a) === 'image' && !named.has(a.id))
    .map((a) => a.id);
  if (prompt.media) return { primary: prompt.media, strip: others };
  if (prompt.options.some(optionMediaId)) return { strip: others };
  return { primary: others[0], strip: others.slice(1) };
}

/**
 * Attachment IDs a question shows on its card (its own media, the message's other pictures, the options' pictures and
 * videos), which the message's file list doesn't show again. A decision card has a gallery of its own.
 */
export function questionMediaIds(prompt: Prompt | null, attachments?: readonly Attachment[]): Set<string> {
  if (!prompt) return new Set();
  if (isDecisionCard(prompt)) return new Set(decisionMediaIds(prompt, attachments));
  const { primary, strip } = promptMedia(prompt, attachments);
  return new Set([primary, ...strip, ...prompt.options.map(optionMediaId)].filter((id): id is string => Boolean(id)));
}

/** @deprecated The same as questionMediaIds: every attachment the card shows. */
export const questionImageIds = questionMediaIds;

/** The free text answer's name. */
export function otherLabel(prompt: Prompt): string {
  return prompt.otherLabel || DEFAULT_OTHER_LABEL;
}

/** What the free text field of a card says while it is empty. */
export function ownAnswerHint(prompt: Prompt): string {
  return prompt.otherLabel || (isChecklist(prompt) ? DEFAULT_OTHER_LABEL : 'Or write your own answer');
}

/**
 * An option's label as a title and a line of detail, when it has both: "Title. Detail", "Title — detail" or
 * "Title - detail". Markdown that would be cut in two, and short forms such as "e.g. ", keep it whole. `sep` is what
 * stood between them.
 */
export function splitOptionLabel(label: string): { title: string; sep: string; detail: string } {
  const whole = { title: label, sep: '', detail: '' };
  for (const m of label.matchAll(/([.!?]) +(?=[\p{Lu}\d`*_[])| +[\u2014\u2013-] +/gu)) {
    const title = label.slice(0, m.index) + (m[1] && m[1] !== '.' ? m[1] : '');
    const detail = label.slice(m.index + m[0].length);
    if (m[1] === '.' && /(^|[\s(])(\p{L}|\p{L}\.\p{L}|vs|etc|approx|incl|no)$/iu.test(title)) continue;
    const even = (c: string) => title.split(c).length % 2 === 1;
    const closed = even('`') && even('**') && even('*') && even('_') && title.split('[').length === title.split(']').length && title.split('(').length === title.split(')').length;
    if (title.trim() && detail.trim() && closed) return { title, sep: m[1] && m[1] !== '.' ? ' ' : m[0], detail };
  }
  return whole;
}

/** The most characters of a label that fits a button in a row of up to three. */
const SHORT_LABEL = 24;

/**
 * How a question's options are laid out: `grid` under the pictures to compare, `buttons` in one row under a large
 * picture when they are few and short, else `list`, one under the other with their IDs.
 */
export type OptionLayout = 'grid' | 'buttons' | 'list';
export function optionLayout(prompt: Prompt, media: PromptMedia): OptionLayout {
  if (prompt.options.some(optionMediaId)) return 'grid';
  const short = prompt.options.length <= 3 && prompt.options.every((o) => o.label.length <= SHORT_LABEL);
  return media.primary && short && prompt.mode === 'single' ? 'buttons' : 'list';
}

/** What an attachment on the card is drawn as. */
export type QuestionMediaKind = 'image' | 'video';
/** Whether an attachment is a picture or a video; unknown attachments are treated by how they are linked. */
export type QuestionMediaKindOf = (id: string) => QuestionMediaKind | undefined;

/** Readable summary of an answer, e.g. "A: Ship it, Other: later"; `brief` leaves out the options' lines of detail. */
export function describeAnswer(prompt: Prompt, response: PromptResponse, brief = false): string {
  const parts = response.choices.map((c) => {
    const o = prompt.options.find((x) => x.id === c);
    return o ? `${o.id}: ${brief ? splitOptionLabel(o.label).title : o.label}` : c;
  });
  if (response.otherText) parts.push(`${otherLabel(prompt)}: ${response.otherText}`);
  return parts.join(', ');
}

export interface QuestionState {
  /** Buttons and fields answer; false when locked, read-only or sending. */
  interactive: boolean;
  /** Option IDs marked as chosen (the answer, once there is one). */
  chosen: ReadonlySet<string>;
  /** Offer "Insert timestamp" beside Send: the card has a video (a question with a note, not a checklist). */
  timestamp?: boolean;
  /** Only the question: an answered card that is closed. */
  compact?: boolean;
}

/** The "Insert timestamp" button's component ID and action name. */
export const TIMESTAMP_BUTTON_ID = 'other-timestamp';
export const TIMESTAMP_ACTION = 'timestamp';

type Component = Record<string, unknown> & { id: string; component: string };

/** The free text answer: a field as wide as the card, whose renderer draws its send button, and a row under it for Insert timestamp. */
function noteComponents(prompt: Prompt, timestamp: boolean): Component[] {
  const out: Component[] = [
    { id: OTHER_FIELD_ID, component: 'TextField', variant: 'longText', label: ownAnswerHint(prompt), value: { path: '/other' } },
  ];
  if (timestamp) {
    out.push(
      { id: 'other-timestamp-text', component: 'Text', text: 'Insert timestamp' },
      {
        id: TIMESTAMP_BUTTON_ID,
        component: 'Button',
        child: 'other-timestamp-text',
        action: { event: { name: TIMESTAMP_ACTION, context: {} } },
      },
      { id: 'other-row', component: 'Row', children: [TIMESTAMP_BUTTON_ID], justify: 'end' },
    );
  }
  return out;
}

/** The question's large picture or video, and the row of its other pictures. */
function promptMediaComponents(prompt: Prompt, media: PromptMedia, kindOf?: QuestionMediaKindOf): { components: Component[]; children: string[] } {
  const components: Component[] = [];
  const children: string[] = [];
  const picture = (id: string, attachment: string): Component => ({
    id,
    component: 'Image',
    url: ATTACHMENT_SCHEME + attachment,
    description: prompt.question,
  });
  if (media.primary) {
    components.push(
      kindOf?.(media.primary) === 'image'
        ? picture(PROMPT_MEDIA_ID, media.primary)
        : { id: PROMPT_MEDIA_ID, component: 'Video', url: ATTACHMENT_SCHEME + media.primary, accessibility: { label: prompt.question } },
    );
    children.push(PROMPT_MEDIA_ID);
  }
  if (media.strip.length > 0) {
    const thumbs = media.strip.map((attachment, i) => picture(`${PROMPT_STRIP_ID}-${i}`, attachment));
    components.push(...thumbs, { id: PROMPT_STRIP_ID, component: 'Row', children: thumbs.map((t) => t.id) });
    children.push(PROMPT_STRIP_ID);
  }
  return { components, children };
}

/**
 * The card's A2UI messages: one button per option (pick one), checkboxes and Submit (several),
 * and a field for an answer of one's own (other). A large picture stands above the question; with a row of buttons
 * under it, the field comes before them. A picture sits above its option's button,
 * outside it, so looking at it never chooses. A video is a strict v0.9 `Video` (url and accessibility only), which
 * the card draws as a player that opens in the question's gallery; `kindOf` tells videos from pictures. `media` is
 * what stands above the options (see `promptMedia`).
 */
export function buildQuestionSurface(
  prompt: Prompt,
  state: QuestionState,
  kindOf?: QuestionMediaKindOf,
  media: PromptMedia = promptMedia(prompt, undefined),
): unknown[] {
  if (isChecklist(prompt)) return buildChecklistSurface(prompt, state, kindOf, media);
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
  if (state.compact) return surfaceMessages([...components, { id: 'body', component: 'Column', children: ['question'] }], {});
  const shown = promptMediaComponents(prompt, media, kindOf);
  components.push(...shown.components);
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
  const children = media.primary ? [...shown.children, 'question'] : ['question', ...shown.children];
  const own: string[] = [];
  if (prompt.other && state.interactive) {
    components.push(...noteComponents(prompt, Boolean(state.timestamp)));
    own.push(OTHER_FIELD_ID, ...(state.timestamp ? ['other-row'] : []));
  }
  const ownFirst = optionLayout(prompt, media) === 'buttons';
  if (ownFirst) children.push(...own);
  children.push(QUESTION_OPTIONS_ID);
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
  if (!ownFirst) children.push(...own);
  components.push({ id: 'body', component: 'Column', children });
  const choices: Record<string, boolean> = {};
  for (const o of prompt.options) choices[o.id!] = false;
  return surfaceMessages(components, { choices });
}

/** A new surface with these components and this data, and an empty free text answer. */
function surfaceMessages(components: Component[], value: Record<string, unknown>): unknown[] {
  return [
    { version: 'v0.9', createSurface: { surfaceId: QUESTION_SURFACE_ID, catalogId: QUESTION_CATALOG_ID } },
    { version: 'v0.9', updateComponents: { surfaceId: QUESTION_SURFACE_ID, components } },
    { version: 'v0.9', updateDataModel: { surfaceId: QUESTION_SURFACE_ID, path: '/', value: { ...value, other: '' } } },
  ];
}

/** The answer an action asks for, or an error to show. */
export function answerFromAction(
  prompt: Prompt,
  name: string,
  context: Record<string, unknown>,
): AnswerInput | { error: string } {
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
  a2uiRespond(target: number, answer: AnswerInput): Promise<{ response?: PromptResponse }>;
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
  answer: AnswerInput,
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
  // The reply to an answer can arrive after the push that says what it led to.
  const known = list[idx]!.promptResponses?.[0];
  const outcome = response.outcome ?? (known?.id !== undefined && known.id === response.id ? known.outcome : undefined);
  next[idx] = { ...list[idx], promptResponses: [outcome ? { ...response, outcome } : response] };
  return next;
}

// --- Checklists (`sharkfin ask --checklist`) ---

/** Prefix of a checklist item's CheckBox component ID (`item-<id>`). */
export const CHECKLIST_ITEM_PREFIX = 'item-';

/** Whether a question is a stateful checklist card. */
export function isChecklist(prompt: Prompt | null | undefined): boolean {
  return prompt?.kind === 'checklist';
}

/** The item ID of a checklist CheckBox component ID, or undefined. */
export function checklistItemId(prompt: Prompt, componentId: string | null | undefined): string | undefined {
  if (!componentId?.startsWith(CHECKLIST_ITEM_PREFIX)) return undefined;
  const id = componentId.slice(CHECKLIST_ITEM_PREFIX.length);
  return prompt.options.some((o) => o.id === id) ? id : undefined;
}

/** The checked item IDs of a checklist's stored state (items of the card only). */
export function checkedItems(prompt: Prompt, state: readonly ChecklistItemState[] | undefined): Set<string> {
  const valid = new Set(prompt.options.map((o) => o.id!));
  return new Set((state ?? []).filter((s) => s.checked && valid.has(s.itemId)).map((s) => s.itemId));
}

/** Progress line of a checklist, e.g. "1 / 3 completed". */
export function checklistProgress(prompt: Prompt, checked: ReadonlySet<string>): string {
  return `${checked.size} / ${prompt.options.length} completed`;
}

/**
 * The checklist card: one CheckBox per item bound to `/items/<id>` (read-only once the checklist is locked; the card
 * disables them), and the notes field with its Send button while it is open.
 */
function buildChecklistSurface(prompt: Prompt, state: QuestionState, kindOf: QuestionMediaKindOf | undefined, media: PromptMedia): unknown[] {
  const components: Component[] = [
    { id: 'root', component: 'Card', child: 'body' },
    { id: 'question', component: 'Text', text: prompt.question, variant: 'body' },
  ];
  const shown = promptMediaComponents(prompt, media, kindOf);
  components.push(...shown.components);
  const children = ['question', ...shown.children];
  const items: Record<string, boolean> = {};
  const itemIds: string[] = [];
  for (const o of prompt.options) {
    const id = o.id!;
    items[id] = state.chosen.has(id);
    const box = CHECKLIST_ITEM_PREFIX + id;
    const label = `${id}: ${o.label}`;
    components.push({ id: box, component: 'CheckBox', label, value: { path: `/items/${id}` } });
    // An item's picture or video sits above its box, as on a question.
    if (o.media || o.image) {
      const key = `opt-${id}`;
      components.push(
        o.media && kindOf?.(o.media) !== 'image'
          ? { id: `${key}-media`, component: 'Video', url: ATTACHMENT_SCHEME + o.media, accessibility: { label } }
          : { id: o.media ? `${key}-media` : `${key}-img`, component: 'Image', url: ATTACHMENT_SCHEME + (o.media || o.image), description: label },
      );
      components.push({ id: key, component: 'Column', children: [o.media ? `${key}-media` : `${key}-img`, box] });
      itemIds.push(key);
    } else {
      itemIds.push(box);
    }
  }
  const hasMedia = prompt.options.some((o) => optionMediaId(o));
  components.push({ id: QUESTION_OPTIONS_ID, component: hasMedia ? 'Row' : 'Column', children: itemIds });
  children.push(QUESTION_OPTIONS_ID);
  if (prompt.other && state.interactive) {
    components.push(...noteComponents(prompt, false));
    children.push(OTHER_FIELD_ID);
  }
  components.push({ id: 'body', component: 'Column', children });
  return surfaceMessages(components, { items });
}

/** The locked note of a checklist: "Completed" with the items, or the resolution's summary. */
export function describeChecklistLock(prompt: Prompt, response: PromptResponse): { verb: string; text: string } {
  const complete = /^Completed checklist \(/.test(response.otherText ?? '');
  const items = response.choices.map((c) => {
    const o = prompt.options.find((x) => x.id === c);
    return o ? `${o.id}: ${o.label}` : c;
  });
  if (complete) return { verb: 'Completed', text: items.join(', ') };
  return { verb: 'Resolved', text: response.otherText || items.join(', ') };
}

/** Store helper: sets a message's checklist state, keeping every other message as it is. */
export function withChecklistState<T extends { id?: number; checklistState?: ChecklistItemState[] }>(
  list: T[],
  messageId: number,
  state: ChecklistItemState[],
): T[] {
  const idx = list.findIndex((m) => m.id === messageId);
  if (idx === -1) return list;
  const next = list.slice();
  next[idx] = { ...list[idx], checklistState: state };
  return next;
}

interface ChecklistClient {
  a2uiChecklistToggle(target: number, itemId: string, checked: boolean): Promise<ChecklistUpdate>;
}

/** Ticks or unticks a checklist item and applies the stored state (and the lock, on the last tick). */
export async function sendChecklistToggle(
  client: ChecklistClient,
  messageId: number,
  itemId: string,
  checked: boolean,
  applyState: (messageId: number, state: ChecklistItemState[]) => void,
  applyResponse: (messageId: number, response: PromptResponse) => void,
): Promise<ChecklistUpdate> {
  const res = await client.a2uiChecklistToggle(messageId, itemId, checked);
  if (Array.isArray(res?.checklistState)) applyState(messageId, res.checklistState);
  if (res?.response) applyResponse(messageId, res.response);
  return res;
}
