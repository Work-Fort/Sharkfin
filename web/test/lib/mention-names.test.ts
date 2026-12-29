import { describe, expect, it } from 'vitest';
import { SharkfinError } from '@workfort/sharkfin-client';
import { bareName, changeFailure, groupNameProblem } from '../../src/lib/mention-names';

describe('mention names', () => {
  it('drops the @ and spaces around a typed name', () => {
    expect(bareName(' @design ')).toBe('design');
  });

  it('says why a group cannot have a name', () => {
    const taken = new Set(['alice']);
    expect(groupNameProblem('', taken)).toBe('');
    expect(groupNameProblem('design_2-a', taken)).toBe('');
    expect(groupNameProblem('two words', taken)).toContain('Only letters');
    expect(groupNameProblem('ALL', taken)).toContain('everyone');
    expect(groupNameProblem('alice', taken)).toContain('already');
  });

  it('passes on the reason of the server, not its internals', () => {
    expect(changeFailure(new SharkfinError('HTTP 409: handle is held\n', 409), 'No.')).toBe('No. Handle is held.');
    expect(changeFailure(new SharkfinError('create mention group: UNIQUE constraint failed: x'), 'No.')).toBe(
      'No. The name is already in use.',
    );
    expect(changeFailure(new TypeError('fetch failed'), 'No.')).toBe('No. Please try again.');
  });
});
