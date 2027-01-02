// SPDX-License-Identifier: Apache-2.0

/** The icons a decision card's header can name: `PromptIcons` in pkg/domain/decision_card.go. On a 24 by 24 grid. */
const PATHS: Record<string, string> = {
  calendar: 'M4 7a2 2 0 0 1 2 -2h12a2 2 0 0 1 2 2v12a2 2 0 0 1 -2 2h-12a2 2 0 0 1 -2 -2zM16 3v4M8 3v4M4 11h16',
  chat: 'M21 12a8 8 0 0 1 -8 8h-9l2 -3.5a8 8 0 1 1 15 -4.5z',
  code: 'M7 8l-4 4l4 4M17 8l4 4l-4 4M14 4l-4 16',
  document: 'M14 3v5h5M17 21h-10a2 2 0 0 1 -2 -2v-14a2 2 0 0 1 2 -2h7l5 5v11a2 2 0 0 1 -2 2zM9 13h6M9 17h6',
  image: 'M4 6a2 2 0 0 1 2 -2h12a2 2 0 0 1 2 2v12a2 2 0 0 1 -2 2h-12a2 2 0 0 1 -2 -2zM4 16l4 -4l8 8M14 14l2 -2l4 4M15 8h.01',
  mail: 'M3 7a2 2 0 0 1 2 -2h14a2 2 0 0 1 2 2v10a2 2 0 0 1 -2 2h-14a2 2 0 0 1 -2 -2zM3 7l9 6l9 -6',
  package: 'M12 3l8 4.5v9l-8 4.5l-8 -4.5v-9zM12 12l8 -4.5M12 12v9M12 12l-8 -4.5',
  server: 'M5 4h14a2 2 0 0 1 2 2v3a2 2 0 0 1 -2 2h-14a2 2 0 0 1 -2 -2v-3a2 2 0 0 1 2 -2zM5 13h14a2 2 0 0 1 2 2v3a2 2 0 0 1 -2 2h-14a2 2 0 0 1 -2 -2v-3a2 2 0 0 1 2 -2zM7 7.5h.01M7 16.5h.01',
  task: 'M4 6a2 2 0 0 1 2 -2h12a2 2 0 0 1 2 2v12a2 2 0 0 1 -2 2h-12a2 2 0 0 1 -2 -2zM9 12l2 2l4 -4',
  workflow: 'M4 6a2 2 0 1 0 4 0a2 2 0 1 0 -4 0M16 18a2 2 0 1 0 4 0a2 2 0 1 0 -4 0M6 8v6a4 4 0 0 0 4 4h6M9 6h5a3 3 0 0 1 3 3v2',
};

export const isDecisionIcon = (name: string | undefined): name is string => Boolean(name && Object.hasOwn(PATHS, name));

/** Decorative: the header's title says what it is about. */
export function DecisionIcon(props: { name: string }) {
  return (
    <span class="sf-decision__icon" data-icon={props.name} aria-hidden="true">
      <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round">
        <path d={PATHS[props.name]} />
      </svg>
    </span>
  );
}
