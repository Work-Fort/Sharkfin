// SPDX-License-Identifier: Apache-2.0
import { For, Show, createSignal, onSettled } from 'solid-js';
import {
  AUTO_AWAY_PRESETS,
  MAX_MINUTES,
  autoAwayLabel,
  getAutoAwayPolicy,
  getMyAutoAway,
  setAutoAwayPolicy,
  setMyAutoAway,
  type AutoAwayPolicy,
  type MyAutoAway,
} from '../lib/auto-away';
import { voidEvents } from '../lib/void-events';
import { LockIcon } from './lock-icon';

/** A value of the server that is loaded once and saved with each change. */
function createSaved<T>(load: () => Promise<T>) {
  const [value, setValue] = createSignal<T | undefined>(undefined);
  const [busy, setBusy] = createSignal(false);
  const [error, setError] = createSignal('');
  const fail = (err: unknown) => setError(err instanceof Error ? err.message : String(err));

  async function save(change: () => Promise<T>): Promise<boolean> {
    setBusy(true);
    setError('');
    try {
      const saved = await change();
      setValue(() => saved);
      return true;
    } catch (err) {
      fail(err);
      // What was refused may have changed meanwhile: an admin may just have locked it.
      await load().then((now) => setValue(() => now), () => {});
      return false;
    } finally {
      setBusy(false);
    }
  }

  onSettled(() => {
    load().then((now) => setValue(() => now), fail);
  });
  return { value, busy, error, save };
}

/** The times to choose from, with a field for the minutes of another one. */
function TimeSelect(props: { label: string; timeout: number; busy: boolean; onChoose: (seconds: number) => Promise<boolean> }) {
  const [custom, setCustom] = createSignal(false);
  const choice = () =>
    custom() || (props.timeout !== 0 && !AUTO_AWAY_PRESETS.includes(props.timeout)) ? 'custom' : String(props.timeout);

  async function choose(select: HTMLElement & { value: string }, value: string) {
    if (value === choice()) return;
    if (value === 'custom') {
      setCustom(true);
      return;
    }
    if (Number(value) === props.timeout || (await props.onChoose(Number(value)))) setCustom(false);
    // The select already shows a choice that was refused.
    else select.value = choice();
  }

  return (
    <div class="sf-away__time">
      <Show when={choice() === 'custom'}>
        <void-number-input
          controls="none"
          aria-label={props.label}
          unit="minutes"
          min={1}
          max={MAX_MINUTES}
          precision={0}
          value={props.timeout === 0 ? null : props.timeout / 60}
          disabled={props.busy || undefined}
          ref={voidEvents('void-number-input', {
            'void-change': (e) => {
              const minutes = e.detail.value;
              if (minutes === null || minutes < 1 || minutes * 60 === props.timeout) return;
              setCustom(true); // stays open when the minutes are those of a preset
              void props.onChoose(Math.round(minutes * 60));
            },
          })}
        />
      </Show>
      <void-select
        aria-label={props.label}
        value={choice()}
        ref={voidEvents('void-select', {
          'void-change': (e) => void choose(e.currentTarget as HTMLElement & { value: string }, e.detail.value),
        })}
      >
        <select value={choice()} disabled={props.busy}>
          <For each={AUTO_AWAY_PRESETS}>{(s) => <option value={String(s)}>{autoAwayLabel(s)}</option>}</For>
          <option value="custom">Custom…</option>
          <option value="0">{autoAwayLabel(0)}</option>
        </select>
      </void-select>
    </div>
  );
}

function Problem(props: { text: string }) {
  return (
    <Show when={props.text}>
      <span data-void-type="caption" class="sf-away__error" role="alert">{props.text}</span>
    </Show>
  );
}

/** Settings, Preferences: when the caller is marked as away. Read-only for everyone while the Fort's time is locked. */
export function MarkMeAwayRow() {
  const mine = createSaved<MyAutoAway>(getMyAutoAway);
  return (
    <void-row data-testid="mark-me-away">
      <void-row-text>
        <span>Mark me as away</span>
        <span data-void-type="caption">Counts from the last time you used Sharkfin.</span>
        <Show when={mine.value()?.policy.locked}>
          <span data-void-type="caption">Set by your Fort's admin.</span>
        </Show>
        <Problem text={mine.error()} />
      </void-row-text>
      <Show when={mine.value()}>
        {(v) => (
          <Show
            when={!v().policy.locked}
            fallback={
              <span class="sf-away__locked">
                <LockIcon class="sf-away__lock" />
                {autoAwayLabel(v().timeout)}
              </span>
            }
          >
            <TimeSelect
              label="Mark me as away"
              timeout={v().timeout}
              busy={mine.busy()}
              onChoose={(s) => mine.save(() => setMyAutoAway(s))}
            />
          </Show>
        )}
      </Show>
    </void-row>
  );
}

/** Settings, Server: the Fort's time, and whether people may choose their own. */
export function AutoAwayPolicyRows() {
  const policy = createSaved<AutoAwayPolicy>(getAutoAwayPolicy);
  let toggle: (HTMLElement & { checked: boolean }) | undefined;

  async function allowOwn(allowed: boolean, current: AutoAwayPolicy) {
    const saved = await policy.save(() => setAutoAwayPolicy({ ...current, locked: !allowed }));
    // The switch already shows a choice that was refused.
    if (!saved && toggle) toggle.checked = !(policy.value() ?? current).locked;
  }

  return (
    <void-rows class="sf-settings__rows" data-testid="auto-away-policy">
      <void-row>
        <void-row-text>
          <span>Mark people as away</span>
          <span data-void-type="caption">Counts from the last time someone used Sharkfin.</span>
          <Problem text={policy.error()} />
        </void-row-text>
        <Show when={policy.value()}>
          {(p) => (
            <TimeSelect
              label="Mark people as away"
              timeout={p().timeout}
              busy={policy.busy()}
              onChoose={(timeout) => policy.save(() => setAutoAwayPolicy({ ...p(), timeout }))}
            />
          )}
        </Show>
      </void-row>
      <void-row>
        <void-row-text>
          <span>People can choose their own time</span>
          <span data-void-type="caption">When this is off, everyone uses the time above.</span>
        </void-row-text>
        <Show when={policy.value()}>
          {(p) => (
            <void-switch
              aria-label="People can choose their own time"
              checked={!p().locked || undefined}
              disabled={policy.busy() || undefined}
              ref={[
                (el: HTMLElement & { checked: boolean }) => (toggle = el),
                voidEvents('void-switch', { 'void-change': (e) => void allowOwn(e.detail.checked, p()) }),
              ]}
            />
          )}
        </Show>
      </void-row>
    </void-rows>
  );
}
