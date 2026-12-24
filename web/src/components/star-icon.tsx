// SPDX-License-Identifier: Apache-2.0

interface StarIconProps {
  filled: boolean;
  class?: string;
}

/** The star of a starred conversation. Decorative: the label is the caller's. */
export function StarIcon(props: StarIconProps) {
  return (
    <svg class={props.class} width="14" height="14" viewBox="0 0 24 24" fill={props.filled ? 'currentColor' : 'none'} stroke="currentColor" stroke-width="2" stroke-linejoin="round" aria-hidden="true">
      <path d="M12 2.5l2.9 5.9 6.6 1-4.8 4.6 1.1 6.5L12 17.4l-5.8 3.1 1.1-6.5-4.8-4.6 6.6-1z" />
    </svg>
  );
}
