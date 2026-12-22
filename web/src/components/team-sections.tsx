// SPDX-License-Identifier: Apache-2.0
import { createEffect, createMemo, createSignal, For, Show } from 'solid-js';
import type { JSX } from '@solidjs/web';
import type { Channel, ChannelTeam } from '@workfort/sharkfin-client';
import { rankChannelTree, unstarredChannelTree, type UnreadLookup } from '../lib/channel-rank';
import type { ChannelTreeNode } from '../lib/channel-tree';
import { stopNativeClick } from '../lib/stop-click';
import {
  defaultChannels,
  orderTeams,
  reuseNodes,
  sumCounts,
  teamSections,
  type Counts,
  type TeamOrder,
} from '../lib/team-sections';
import { domEvent, voidEvents } from '../lib/void-events';
import { isSectionOpen, recentTeams, setSectionOpen } from '../stores/team-sections';

export function Chevron(props: { expanded: boolean; label: string; onToggle: () => void }) {
  return (
    <void-button
      size="sm"
      variant="ghost"
      class="sf-channel__chevron"
      aria-expanded={props.expanded ? 'true' : 'false'}
      aria-label={`${props.expanded ? 'Collapse' : 'Expand'} ${props.label}`}
      ref={[
        stopNativeClick,
        voidEvents('void-button', {
          'void-click': (e) => {
            e.stopPropagation();
            props.onToggle();
          },
        }),
      ]}
    >
      {/* Drawn rather than '▾'/'▸', which some UI fonts lack (an empty box). */}
      <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
        <path d={props.expanded ? 'M6 9l6 6 6-6' : 'M9 6l6 6-6 6'} />
      </svg>
    </void-button>
  );
}

/** What is unread in something collapsed: its mentions, or else its unread messages. */
export function CountBadges(props: { counts: Counts; where: string }) {
  return (
    <>
      <Show when={props.counts.mentionCount > 0}>
        <void-badge size="sm" color="error" variant="outline" role="status" title={`Mentions ${props.where}`}>
          @{props.counts.mentionCount}
        </void-badge>
      </Show>
      <Show when={props.counts.mentionCount === 0 && props.counts.unreadCount > 0}>
        <void-badge size="sm" color="info" variant="outline" role="status" title={`Unread ${props.where}`}>
          {props.counts.unreadCount}
        </void-badge>
      </Show>
    </>
  );
}

interface TeamSectionsProps {
  channels: Channel[];
  myTeams: ChannelTeam[];
  unreads: UnreadLookup;
  activeChannel: string;
  searchTerm: string;
  renderNode: (node: ChannelTreeNode) => JSX.Element;
}

const sameItems = <T,>(a: readonly T[], b: readonly T[]) => a.length === b.length && a.every((v, i) => v === b[i]);

/** The Channels tab as one collapsible section per team, then the channels without a team. */
export function TeamSections(props: TeamSectionsProps) {
  let listEl: HTMLElement | undefined;
  const [inUse, setInUse] = createSignal(false);
  const [allTeams, setAllTeams] = createSignal(false);
  /** Sections showing every channel ("Show N more channels" was used). */
  const [full, setFull] = createSignal<ReadonlySet<string>>(new Set());
  const searching = () => props.searchTerm.trim() !== '';
  // A search opens every section; one closed meanwhile stays closed until the search changes.
  const [closedInSearch, setClosedInSearch] = createSignal<{ term: string; keys: ReadonlySet<string> }>({
    term: '',
    keys: new Set(),
  });

  let pointerInside = false;
  const updateInUse = () => setInUse(pointerInside || Boolean(listEl?.matches(':focus-within')));
  const pointer = (inside: boolean) => () => {
    pointerInside = inside;
    updateInUse();
  };

  // While the pointer or the focus is in the list, its order stays as it was: nothing moves just as it is clicked.
  // The counts shown are always the current ones.
  const order = createMemo<TeamOrder>((held?: TeamOrder) =>
    inUse() && held ? held : { unreads: props.unreads, recent: recentTeams(), active: props.activeChannel },
  );

  const sections = createMemo(() =>
    teamSections(
      props.channels.filter((c) => !c.starred),
      props.searchTerm,
    ),
  );
  const myTeamIds = createMemo(() => new Set(props.myTeams.map((t) => t.id)));
  const teams = createMemo(() => {
    const { listed, more } = orderTeams(sections(), order(), myTeamIds(), searching() || allTeams());
    // A channel opened from elsewhere while the order is held still has to be listed.
    const current = more.find((key) => sections().get(key)!.channels.some((c) => c.name === props.activeChannel));
    if (!current) return { listed, more };
    const at = listed.findIndex((key) => !sections().get(key)!.team);
    return {
      listed: listed.toSpliced(at < 0 ? listed.length : at, 0, current),
      more: more.filter((key) => key !== current),
    };
  });
  // Rows may go without a focusout, as when the channels are fetched again.
  createEffect(
    () => [sections(), teams()],
    () => {
      updateInUse();
    },
  );

  const renderSection = (key: string) => {
    // The section's last state while it is being removed.
    const section = createMemo((last?: ReturnType<typeof read>) => read() ?? last!);
    function read() {
      return sections().get(key);
    }
    const name = () => section().team?.name ?? 'Other channels';
    const isOpen = createMemo(() => {
      if (!searching()) return isSectionOpen(key);
      const closed = closedInSearch();
      return closed.term !== props.searchTerm || !closed.keys.has(key);
    });
    const toggle = () => {
      if (!searching()) {
        setSectionOpen(key, !isOpen());
        return;
      }
      const wasOpen = isOpen();
      setClosedInSearch((prev) => {
        const keys = new Set(prev.term === props.searchTerm ? prev.keys : []);
        if (wasOpen) keys.add(key);
        else keys.delete(key);
        return { term: props.searchTerm, keys };
      });
    };
    const shown = createMemo(
      () => {
        const { channels } = section();
        if (searching() || full().has(key)) return channels;
        const names = new Set(defaultChannels(channels, order()).map((c) => c.name));
        // Also one opened from elsewhere while the order is held.
        const current = channels.find((c) => c.name === props.activeChannel);
        if (current) {
          names.add(current.name);
          if (current.parentName) names.add(current.parentName);
        }
        return channels.filter((c) => names.has(c.name));
      },
      { equals: sameItems },
    );
    const nodes = createMemo((last?: ChannelTreeNode[]) =>
      reuseNodes(
        last,
        unstarredChannelTree(shown()).map((n) => ({ ...n, autoExpand: searching() && n.children.length > 0 })),
      ),
    );
    const ranked = createMemo(() => rankChannelTree(nodes(), order().unreads));
    const counts = createMemo(() => sumCounts(section().channels, props.unreads));
    const hidden = createMemo(() => {
      const names = new Set(shown().map((c) => c.name));
      return section().channels.filter((c) => !names.has(c.name));
    });
    let sectionEl: HTMLElement | undefined;
    const showAll = () => {
      const added = new Set(hidden().map((c) => c.name));
      setFull((prev) => new Set(prev).add(key));
      // The button is gone now: keep the keyboard in the list, at the first new channel.
      requestAnimationFrame(() => {
        const rows = [...(sectionEl?.querySelectorAll<HTMLElement>('[data-channel]') ?? [])];
        const target = rows.find((el) => added.has(el.dataset.channel!)) ?? rows[0];
        if (!target) return;
        // Rows are not tab stops; Tab goes on from this one.
        target.tabIndex = -1;
        target.focus();
      });
    };

    return (
      <div ref={(el) => (sectionEl = el)} class="sf-sidebar__section sf-team" data-team={key}>
        <div class="sf-sidebar__section-head sf-team__head" ref={domEvent('click', toggle)}>
          <Chevron expanded={isOpen()} label={section().team ? `team ${name()}` : 'other channels'} onToggle={toggle} />
          <h3 title={name()}>{name()}</h3>
          <void-spacer />
          <Show when={!isOpen()}>
            <CountBadges counts={counts()} where={section().team ? 'in this team' : 'in other channels'} />
          </Show>
        </div>
        <Show when={isOpen()}>
          <void-list aria-label={section().team ? `${name()} channels` : 'Other channels'}>
            <For each={ranked()}>{props.renderNode}</For>
          </void-list>
          <Show when={hidden().length > 0}>
            <MoreButton
              label={`Show ${hidden().length} more channel${hidden().length === 1 ? '' : 's'}`}
              counts={sumCounts(hidden(), props.unreads)}
              onShow={showAll}
            />
          </Show>
        </Show>
      </div>
    );
  };

  const showAllTeams = () => {
    const first = teams().more[0];
    setAllTeams(true);
    requestAnimationFrame(() => {
      const added = [...(listEl?.querySelectorAll<HTMLElement>('[data-team]') ?? [])].find((el) => el.dataset.team === first);
      added?.querySelector<HTMLElement>('.sf-channel__chevron')?.focus();
    });
  };

  return (
    <div
      class="sf-teams"
      data-section="teams"
      ref={[
        (el: HTMLElement) => (listEl = el),
        domEvent('pointerenter', pointer(true)),
        domEvent('pointerleave', pointer(false)),
        domEvent('pointercancel', pointer(false)),
        domEvent('focusin', updateInUse),
        // The focus is nowhere yet when it moves within the list.
        domEvent('focusout', () => queueMicrotask(updateInUse)),
      ]}
    >
      <For each={teams().listed}>{renderSection}</For>
      <Show when={teams().more.length > 0}>
        <MoreButton
          label={`Show ${teams().more.length} more team${teams().more.length === 1 ? '' : 's'}`}
          counts={sumCounts(
            teams().more.flatMap((key) => sections().get(key)?.channels ?? []),
            props.unreads,
          )}
          onShow={showAllTeams}
        />
      </Show>
    </div>
  );
}

function MoreButton(props: { label: string; counts: Counts; onShow: () => void }) {
  return (
    <void-button
      size="sm"
      variant="ghost"
      class="sf-sidebar__new-btn sf-teams__more"
      ref={voidEvents('void-button', { 'void-click': () => props.onShow() })}
    >
      {props.label}
      <CountBadges counts={props.counts} where="in these" />
    </void-button>
  );
}
