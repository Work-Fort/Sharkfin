// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect } from 'vitest';
import type { User } from '@workfort/sharkfin-client';
import { presenceLabel, runtimeDetails } from '../../src/lib/user-card';

const full = {
  model: 'model-a',
  provider: 'provider-a',
  harness: 'harness-a',
  harness_version: '2.1.0',
  runtime: 'adjutant-acp',
  adjutant_version: '0.9.0',
};

describe('runtimeDetails', () => {
  it('shows all recorded fields, versions beside their names', () => {
    expect(runtimeDetails(full, full)).toEqual({
      source: 'message',
      rows: [
        { label: 'Model', value: 'model-a' },
        { label: 'Provider', value: 'provider-a' },
        { label: 'Harness', value: 'harness-a 2.1.0' },
        { label: 'Runtime', value: 'adjutant-acp (Adjutant 0.9.0)' },
      ],
    });
  });

  it('never fills gaps in recorded metadata from live metadata', () => {
    expect(runtimeDetails({ model: 'model-a' }, full)).toEqual({
      source: 'message',
      rows: [{ label: 'Model', value: 'model-a' }],
    });
    expect(runtimeDetails({ model: 'model-a', adjutant_version: '1' }, undefined)?.rows[1]).toEqual({
      label: 'Runtime',
      value: 'Adjutant 1',
    });
  });

  it('reports the live model only when it differs', () => {
    expect(runtimeDetails(full, { model: 'model-b' })?.currentModel).toBe('model-b');
    expect(runtimeDetails(full, { model: 'model-a' })?.currentModel).toBeUndefined();
    expect(runtimeDetails(full, undefined)?.currentModel).toBeUndefined();
  });

  it('falls back to live metadata, marked as current', () => {
    const details = runtimeDetails(undefined, { model: 'model-b' });
    expect(details).toEqual({ source: 'current', rows: [{ label: 'Model', value: 'model-b' }] });
    expect(runtimeDetails({}, { model: 'model-b' })?.source).toBe('current');
  });

  it('ignores values that are not text', () => {
    expect(runtimeDetails({ model: { a: 1 }, provider: 3, harness: '  ', runtime: null }, undefined)).toBeUndefined();
    expect(runtimeDetails('nope', null)).toBeUndefined();
  });
});

describe('presenceLabel', () => {
  const user = (u: Partial<User>): User => ({ username: 'a', type: 'agent', online: true, ...u });
  it('names each state', () => {
    expect(presenceLabel(user({}))).toBe('Online');
    for (const [state, label] of [['active', 'Active'], ['working', 'Working'], ['idle', 'Idle']]) {
      expect(presenceLabel(user({ state }))).toBe(label);
    }
    expect(presenceLabel(user({ online: false }))).toBe('Offline');
    expect(presenceLabel(user({ online: false, state: 'waking' }))).toBe('Waking');
  });
});
