// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect } from 'vitest';
import type { User } from '@workfort/sharkfin-client';
import { userPresenceStatus } from '../../src/lib/dm';
import { formatPresence } from '@workfort/ui/profile';
import { sharedIdentityType } from '../../src/lib/identity-type';
import { runtimeDetails } from '../../src/lib/user-card';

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

  it('shows the requested model beside an alias, never as the one that ran', () => {
    const alias = { model: 'opus', requested_model: 'claude-opus-5-5', provider: 'provider-a' };
    expect(runtimeDetails(alias, undefined)?.rows).toEqual([
      { label: 'Model', value: 'opus' },
      { label: 'Requested', value: 'claude-opus-5-5' },
      { label: 'Provider', value: 'provider-a' },
    ]);
  });

  it('shows the resolved model in the Model row when the provider reported one', () => {
    const resolved = { model: 'opus', requested_model: 'claude-opus-5-5', resolved_model: 'claude-opus-5-5-20261201' };
    expect(runtimeDetails(resolved, undefined)?.rows).toEqual([
      { label: 'Model', value: 'claude-opus-5-5-20261201' },
      { label: 'Requested', value: 'claude-opus-5-5' },
    ]);
    expect(runtimeDetails({ resolved_model: 'claude-opus-5-5' }, undefined)?.rows).toEqual([
      { label: 'Model', value: 'claude-opus-5-5' },
    ]);
  });

  it('never promotes a requested model to the Model row when no model was reported', () => {
    expect(runtimeDetails({ requested_model: 'claude-opus-5-5' }, undefined)).toEqual({
      source: 'message',
      rows: [{ label: 'Requested', value: 'claude-opus-5-5' }],
    });
  });

  it('leaves out the Requested row when it matches the Model row', () => {
    expect(runtimeDetails({ model: 'claude-opus-5-5', requested_model: 'claude-opus-5-5' }, undefined)?.rows).toEqual([
      { label: 'Model', value: 'claude-opus-5-5' },
    ]);
    expect(
      runtimeDetails({ model: 'opus', requested_model: 'claude-opus-5-5', resolved_model: 'claude-opus-5-5' }, undefined)
        ?.rows,
    ).toEqual([{ label: 'Model', value: 'claude-opus-5-5' }]);
  });

  it('compares the live model by its effective value, and names a changed requested model', () => {
    const recorded = { model: 'opus', requested_model: 'claude-opus-5-5' };
    const same = runtimeDetails(recorded, { model: 'opus', requested_model: 'claude-opus-5-5' });
    expect(same?.currentModel).toBeUndefined();
    expect(same?.currentRequested).toBeUndefined();
    // The provider now reports the version the alias resolved to: that is the live model.
    const resolved = runtimeDetails(recorded, { ...recorded, resolved_model: 'claude-opus-5-6' });
    expect(resolved?.currentModel).toBe('claude-opus-5-6');
    expect(resolved?.currentRequested).toBeUndefined();
    // Same alias, different requested model.
    const requested = runtimeDetails(recorded, { model: 'opus', requested_model: 'claude-opus-5-6' });
    expect(requested?.currentModel).toBe('opus');
    expect(requested?.currentRequested).toBe('claude-opus-5-6');
    // A resolved recorded model equal to the live alias's effective value is no change.
    expect(
      runtimeDetails({ resolved_model: 'claude-opus-5-5', model: 'opus' }, { model: 'claude-opus-5-5' })?.currentModel,
    ).toBeUndefined();
  });

  it('shows the recorded account after the provider, but not the profile revision', () => {
    expect(runtimeDetails({ ...full, account: 'claude-work', profile_revision: '13' }, undefined)?.rows).toEqual([
      { label: 'Model', value: 'model-a' },
      { label: 'Provider', value: 'provider-a' },
      { label: 'Account', value: 'claude-work' },
      { label: 'Harness', value: 'harness-a 2.1.0' },
      { label: 'Runtime', value: 'adjutant-acp (Adjutant 0.9.0)' },
    ]);
  });

  it('never shows the live account, with or without a record on the message', () => {
    const live = { model: 'model-a', account: 'claude-home' };
    const model = [{ label: 'Model', value: 'model-a' }];
    expect(runtimeDetails({ model: 'model-a' }, live)).toEqual({ source: 'message', rows: model });
    for (const recorded of [undefined, {}, { label: 'x' }, { profile_revision: '13' }]) {
      expect(runtimeDetails(recorded, live)).toEqual({ source: 'current', rows: model });
      expect(runtimeDetails(recorded, { account: 'claude-home' })).toBeUndefined();
    }
  });

  it('ignores values that are not text', () => {
    expect(runtimeDetails({ model: { a: 1 }, provider: 3, harness: '  ', runtime: null }, undefined)).toBeUndefined();
    expect(runtimeDetails('nope', null)).toBeUndefined();
  });
});

describe('presence of agents and people', () => {
  const ROWS: [type: string, online: boolean, state: string | undefined, dot: string, label: string][] = [
    ['agent', true, 'working', 'online', 'Working'],
    ['agent', true, 'active', 'online', 'Working'],
    ['agent', true, 'idle', 'away', 'Idle'],
    ['agent', true, '', 'away', 'Idle'],
    ['agent', true, undefined, 'away', 'Idle'],
    ['agent', true, 'waking', 'away', 'Idle'],
    ['agent', false, 'waking', 'offline', 'Waking'],
    ['agent', false, undefined, 'offline', 'Offline'],
    ['agent', false, 'working', 'offline', 'Offline'],
    ['user', true, 'active', 'online', 'Online'],
    ['user', true, 'working', 'online', 'Online'],
    ['user', true, '', 'online', 'Online'],
    ['user', true, undefined, 'online', 'Online'],
    ['user', true, 'idle', 'away', 'Away'],
    ['user', false, undefined, 'offline', 'Offline'],
    ['user', false, 'idle', 'offline', 'Offline'],
    ['user', false, 'waking', 'offline', 'Offline'],
    ...['service', 'bot'].flatMap((type): typeof ROWS => [
      ...['active', 'working', 'idle', 'away', 'waking', '', undefined].map(
        (state): (typeof ROWS)[number] => [type, true, state, 'online', 'Online'],
      ),
      ...['idle', 'waking', undefined].map((state): (typeof ROWS)[number] => [type, false, state, 'offline', 'Offline']),
    ]),
  ];
  it.each(ROWS)('%s, online %s, state %s: %s dot, "%s"', (type, online, state, dot, label) => {
    const user: User = { username: 'a', type, online, state };
    expect(userPresenceStatus(user)).toBe(dot);
    expect(formatPresence({ type: sharedIdentityType(type), online, state })).toMatchObject({ label, tone: dot });
  });
});
