// SPDX-License-Identifier: Apache-2.0
import { For } from 'solid-js';
import type { ChannelTeam } from '@workfort/sharkfin-client';
import { voidEvents } from '../lib/void-events';

/** Picks the team a channel is grouped under, by slug; "" is none. */
export function TeamSelect(props: { teams: ChannelTeam[]; value: string; onChange: (slug: string) => void }) {
  return (
    <void-field label="Team">
      <void-select
        aria-label="Team"
        value={props.value}
        ref={voidEvents('void-select', { 'void-change': (e) => props.onChange(e.detail.value) })}
      >
        <select value={props.value}>
          <option value="">No team (Other channels)</option>
          <For each={props.teams}>{(team) => <option value={team.slug}>{team.name}</option>}</For>
        </select>
      </void-select>
    </void-field>
  );
}
