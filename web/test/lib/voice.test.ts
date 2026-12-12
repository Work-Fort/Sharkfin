// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, afterEach } from 'vitest';
import { formatElapsed, getWorkFortVoice } from '../../src/lib/voice';

describe('WorkFortVoice helper', () => {
  afterEach(() => {
    delete (window as { WorkFortVoice?: unknown }).WorkFortVoice;
  });

  it('returns null when WorkFortVoice is absent or unavailable', () => {
    expect(getWorkFortVoice()).toBeNull();

    (window as { WorkFortVoice?: unknown }).WorkFortVoice = {
      available: () => false,
    };
    expect(getWorkFortVoice()).toBeNull();
  });

  it('returns the API when WorkFortVoice.available() is true', () => {
    const api = {
      available: () => true,
      getStatus: () => null,
      subscribe: () => () => {},
      toggle: () => {},
    };
    (window as { WorkFortVoice?: unknown }).WorkFortVoice = api;
    expect(getWorkFortVoice()).toBe(api);
  });

  it('formats elapsed milliseconds as m:ss', () => {
    expect(formatElapsed(-500)).toBe('0:00');
    expect(formatElapsed(0)).toBe('0:00');
    expect(formatElapsed(4200)).toBe('0:04');
    expect(formatElapsed(65000)).toBe('1:05');
  });
});
