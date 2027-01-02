// SPDX-License-Identifier: Apache-2.0
import { Show } from 'solid-js';
import type { JSX } from '@solidjs/web';
import { carryHover } from '../lib/carry-hover';

interface LazyTooltipProps {
  /** Mounts the tooltip, around the same trigger element. Until then only the trigger is in the page. */
  ready: boolean;
  /** Empty: no tooltip. */
  text: string;
  /** A second line. */
  detail?: string;
  class?: string;
  /** The one element the tooltip is for. */
  children: JSX.Element;
}

/** A tooltip for a list with hundreds of them: its three elements are made once someone can open it. */
export function LazyTooltip(props: LazyTooltipProps) {
  // Read once: the tooltip goes around the element already in the page.
  const trigger = props.children;
  const hover = carryHover();
  return (
    <Show when={props.ready && props.text} fallback={<span class="sf-lazy-trigger" ref={hover.bare}>{trigger}</span>}>
      <void-tooltip side="top" align="center" class={props.class} ref={hover.mounted}>
        <void-tooltip-trigger>{trigger}</void-tooltip-trigger>
        <void-tooltip-content>
          {props.text}
          <Show when={props.detail}>
            <div class="sf-tooltip__detail">{props.detail}</div>
          </Show>
        </void-tooltip-content>
      </void-tooltip>
    </Show>
  );
}
