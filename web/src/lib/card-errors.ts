// SPDX-License-Identifier: Apache-2.0
// Telling the server that a card doesn't draw, without telling it anything a person typed. A card can be built so
// that one component fails only for certain input, so the component ID or path of such an error would tell the
// agent what was typed. Only errors of the card exactly as the agent sent it are reported: before this person has
// entered or changed anything on it. From the first input on, errors stay in the app for as long as the card is
// open, also when the input is undone, and a revision that carries typed text over reports nothing. If the app
// can't tell whether something was entered, it reports nothing.
import type { AgentCard } from './agent-card';
import { cardDataModel, leaves } from './card-update';

/** The spec's error codes the server accepts in a report. */
const SPEC_CODES = new Set([
  'VALIDATION_FAILED', 'UNALLOWED_PARENT', 'UNALLOWED_CHILD', 'INTEGRITY_ERROR', 'CATALOG_NOT_FOUND', 'CATALOG_ERROR',
  'EXPRESSION_ERROR', 'EXECUTION_ERROR', 'RECURSION_LIMIT_EXCEEDED', 'DATA_ERROR', 'INVALID_ACTION', 'INVALID_RESERVED_KEY',
]);

/** The code of a report for an error of the renderer, unchanged, when it is on the spec's list; otherwise null. */
export function reportCode(code: unknown): string | null {
  if (typeof code !== 'string') return null;
  if (SPEC_CODES.has(code)) return code;
  return null;
}

export interface ErrorReport {
  code: string;
  componentId?: string;
  path?: string;
}

/** A report for `void-a2ui-error`'s detail. Its text is never read. */
export function reportFromDetail(detail: { code?: unknown; componentId?: unknown } | undefined): ErrorReport | null {
  const code = reportCode(detail?.code);
  if (!code) return null;
  const r: ErrorReport = { code };
  if (typeof detail?.componentId === 'string' && detail.componentId) r.componentId = detail.componentId;
  return r;
}

/** A report for an `error` message of the renderer (the spec's envelope). Its text is never read. */
export function reportFromMessage(message: Record<string, unknown> | undefined): ErrorReport | null {
  const err = message?.error as { code?: unknown; componentId?: unknown; path?: unknown } | undefined;
  if (!err) return null;
  const code = reportCode(err.code);
  if (!code) return null;
  const r: ErrorReport = { code };
  if (typeof err.componentId === 'string' && err.componentId) r.componentId = err.componentId;
  if (typeof err.path === 'string' && err.path) r.path = err.path;
  return r;
}

/** One key per distinct report, so one failure is sent once per revision. */
export const reportKey = (revision: number, r: ErrorReport): string => JSON.stringify([revision, r.code, r.componentId ?? '', r.path ?? '']);

/**
 * Everything a person can do to a card that may enter or change something. Events from inside the surface's shadow
 * roots reach the host because they are composed. Any of them counts, trusted or not: if in doubt, it counts.
 */
export const INPUT_EVENTS = [
  'input', 'beforeinput', 'change', 'keydown', 'keyup', 'paste', 'cut', 'drop', 'compositionstart',
  'pointerdown', 'mousedown', 'touchstart', 'click', 'dblclick',
  'void-change', 'void-input', 'void-select', 'void-click', 'wf-change', 'wf-input', 'wf-select', 'wf-click',
] as const;

const INPUT_COMPONENTS = new Set(['TextField', 'CheckBox', 'Slider', 'DateTimeInput', 'ChoicePicker']);

/** Whether the card has any component a person can enter something into. */
export function cardHasInputs(card: AgentCard): boolean {
  const comps = (card.messages[0] as { createSurface?: { components?: unknown } } | undefined)?.createSurface?.components;
  if (!Array.isArray(comps)) return true; // can't tell
  return comps.some((c) => INPUT_COMPONENTS.has(String((c as { component?: unknown })?.component)));
}

/**
 * Whether the data model on screen (`live`) differs from the one the agent sent. Undefined (unreadable) counts as
 * different when the card has inputs: it can't be told whether something was entered.
 */
export function modelEdited(agent: AgentCard, live: unknown): boolean {
  if (live === undefined || live === null) return cardHasInputs(agent);
  const was = leaves(cardDataModel(agent));
  const now = leaves(live);
  for (const [path, value] of now) {
    if (!was.has(path)) {
      if (value === '' || value === undefined) continue; // a field the card binds but didn't fill
      return true;
    }
    if (JSON.stringify(was.get(path)) !== JSON.stringify(value)) return true;
  }
  for (const path of was.keys()) if (!now.has(path)) return true;
  return false;
}

/** The decision to report, kept for as long as a card is open. */
export class ErrorGate {
  private touched = false;

  /** Something may have been entered: no error of this card is reported from now on. */
  touch(): void {
    this.touched = true;
  }

  get entered(): boolean {
    return this.touched;
  }

  /**
   * Whether an error of the card `agent` (as the agent sent it) may be reported now. `live` is the data model on
   * screen. A revision that carries typed text over, or any sign of input, closes the gate for good.
   */
  allow(agent: AgentCard, live: unknown, carriedText: boolean): boolean {
    if (carriedText || modelEdited(agent, live)) this.touched = true;
    return !this.touched;
  }
}
