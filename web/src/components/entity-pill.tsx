// SPDX-License-Identifier: Apache-2.0
import { Show } from 'solid-js';
import type { JSX } from '@solidjs/web';
import {
  activePrefixes,
  entityTone,
  getEntityBridge,
  matchEntityCode,
  splitEntities,
  type ResolvedEntity,
} from '../lib/entities';
import { useEntity } from '../stores/entities';
import { domEvent } from '../lib/void-events';

/** A resolved entity as a link pill, with its title, ID, status and subtitle in a tooltip. */
export function EntityPill(props: { entity: ResolvedEntity }) {
  const details = () => [props.entity.status, props.entity.subtitle].filter((s): s is string => Boolean(s?.trim()));
  return (
    <void-tooltip side="top" align="center" class="sf-entity-tooltip">
      <void-tooltip-trigger>
        <a
          class={`sf-entity-pill sf-entity-pill--${entityTone(props.entity.tone)}`}
          href={props.entity.route}
          data-entity-id={props.entity.id}
          data-entity-kind={props.entity.kind}
          // Native, as for in-app links in markdown-content: a non-Solid ancestor's listener sees the click after this one.
          ref={domEvent('click', (e) => {
            const bridge = getEntityBridge();
            if (!bridge || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
            e.preventDefault();
            bridge.navigate(props.entity.route);
          })}
        >
          <span class="sf-entity-pill__title">{props.entity.title}</span>
        </a>
      </void-tooltip-trigger>
      <void-tooltip-content>
        <span class="sf-entity-tooltip__title">{props.entity.title}</span>
        <span class="sf-entity-tooltip__id">{props.entity.id}</span>
        <Show when={details().length > 0}>
          <span class="sf-entity-tooltip__meta">{details().join(' · ')}</span>
        </Show>
      </void-tooltip-content>
    </void-tooltip>
  );
}

/**
 * An entity ID written in a message: a pill once Scope resolves it, otherwise the ID as written
 * (in `<code>` when it was inline code).
 */
export function EntityRef(props: { id: string; code?: boolean }): JSX.Element {
  const entity = useEntity(props.id);
  return (
    <Show when={entity()} fallback={props.code ? <code>{props.id}</code> : <>{props.id}</>}>
      {(e) => <EntityPill entity={e()} />}
    </Show>
  );
}

/** Prose with its entity IDs as pills; the text as is without Scope's bridge. */
export function renderEntityText(text: string): JSX.Element {
  const bridge = getEntityBridge();
  if (!bridge) return <>{text}</>;
  const segments = splitEntities(text, activePrefixes(bridge));
  if (segments.length === 1 && segments[0]!.type === 'text') return <>{text}</>;
  return segments.map((s) => (s.type === 'entity' ? <EntityRef id={s.id} /> : s.value)) as unknown as JSX.Element;
}

/** Inline code that is exactly one entity ID, as a pill; any other code as `<code>`. */
export function renderEntityCode(code: string): JSX.Element {
  const bridge = getEntityBridge();
  const id = bridge ? matchEntityCode(code, activePrefixes(bridge)) : null;
  return id ? <EntityRef id={id} code /> : <code>{code}</code>;
}
