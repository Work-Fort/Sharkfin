// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, vi } from 'vitest';
import { render } from 'solid-js/web';
import { SoundToggleButton } from '../../src/components/sound-toggle';

function renderInto(component: () => any) {
  const container = document.createElement('div');
  render(component, container);
  return container;
}

describe('SoundToggleButton', () => {
  it('renders sound state and emits onToggle on void-click', () => {
    const onToggle = vi.fn();
    const enabledEl = renderInto(() => (
      <SoundToggleButton enabled={true} showLabel={true} onToggle={onToggle} />
    ));
    const btn = enabledEl.querySelector('void-button.sf-sound-toggle') as HTMLElement;
    expect(btn).toBeTruthy();
    expect(btn.getAttribute('aria-pressed')).toBe('true');
    expect(btn.textContent).toContain('Sound');

    btn.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
    expect(onToggle).toHaveBeenCalledOnce();

    const mutedEl = renderInto(() => (
      <SoundToggleButton enabled={false} showLabel={true} onToggle={onToggle} />
    ));
    const mutedBtn = mutedEl.querySelector('void-button.sf-sound-toggle') as HTMLElement;
    expect(mutedBtn.getAttribute('aria-pressed')).toBe('false');
    expect(mutedBtn.textContent).toContain('Muted');
  });
});
