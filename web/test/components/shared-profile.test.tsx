// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import { mountMention, unmountMention } from '@workfort/ui/profile';
import { MENTION_CLASS } from '../../src/components/shared-profile';

describe('the shared mention pill', () => {
  // Chat draws the pill itself with the package's class and attribute, which are not part of its documented interface.
  it('still has the class and the mark of the reader that Chat uses', () => {
    const el = document.createElement('span');
    mountMention(el, { name: 'kaz', isSelf: true, profile: { kind: 'unknown', name: 'kaz' } });
    const shared = el.querySelector('[data-self]')!;
    expect(shared.textContent).toBe('@kaz');
    expect(MENTION_CLASS.split(' ')).toContain(shared.className);
    unmountMention(el);
  });

  it('has its styles in the page before any card was opened', () => {
    const rules = document.adoptedStyleSheets.flatMap((sheet) => [...sheet.cssRules].map((rule) => rule.cssText));
    expect(rules.some((rule) => rule.startsWith('.wf-mention[data-self]'))).toBe(true);
  });
});
