// SPDX-License-Identifier: Apache-2.0
/**
 * Keeps ArrowLeft and ArrowRight (5 s back and on, Voidable's `<void-player>`) working after a click on a clip's own
 * controls.
 *
 * Chromium's media controls keep the keys and pointer presses made on them to themselves: once a click on the play
 * button, the timeline or the mute button has put the focus there, no keydown reaches the page, so `<void-player>`
 * never sees the arrows. A click that leaves the focus in the controls therefore moves it on to the clip itself,
 * which passes its keys on as usual. The page sees no such click, only its effects: the focus coming into the clip,
 * and the clip playing, pausing, seeking or changing its volume or rate.
 *
 * The focus moves once the click is over, never while the pointer is still down: the focus comes into the controls
 * on the press, and taking it away from a control there can keep that control from acting on the release (WebKit's
 * play button), or break off a drag along the timeline.
 *
 * Focus that a key moved into the controls (Tab, Shift+Tab) stays where it is, until it leaves the clip: whoever
 * browses the controls with the keyboard keeps them.
 */

/** Set for the rest of the task of a key press: focus that moves meanwhile was moved by the keyboard. */
let keyed = false;
/** The pointers pressed down anywhere on the page. */
const pressed = new Set<number>();
/** What waits for the last pointer to come up. */
const onRelease = new Set<() => void>();
let listening = false;

function released(): void {
  pressed.clear();
  for (const fn of [...onRelease]) {
    onRelease.delete(fn);
    fn();
  }
}

function listen(): void {
  if (listening || typeof window === 'undefined') return;
  listening = true;
  window.addEventListener(
    'keydown',
    () => {
      keyed = true;
      setTimeout(() => {
        keyed = false;
      });
    },
    true,
  );
  // Capturing, so a control that keeps the press to itself still lets the page know of it.
  window.addEventListener('pointerdown', (e) => pressed.add(e.pointerId ?? 0), true);
  const up = (e: Event) => {
    pressed.delete((e as PointerEvent).pointerId ?? 0);
    if (!pressed.size) released();
  };
  window.addEventListener('pointerup', up, true);
  window.addEventListener('pointercancel', up, true);
  // A release outside the window may never reach the page.
  window.addEventListener('blur', released);
}

/** Moves the focus from the clip's controls on to the clip after a click there. Returns the function that stops it. */
export function keepSeekKeys(media: HTMLMediaElement): () => void {
  listen();
  /** Whether the keyboard brought the focus into the clip, so its controls are left to it. */
  let byKeyboard = false;
  let timer: ReturnType<typeof setTimeout> | undefined;
  /** The focus is in the clip's controls rather than on the clip: the page sees both as the clip. */
  const inControls = () => media.matches(':focus-within') && !media.matches(':focus');
  const toClip = () => {
    timer = undefined;
    if (byKeyboard || !inControls()) return;
    media.focus({ preventScroll: true });
  };
  /** Moves the focus once the pointer is up and the click it ends has reached the control. */
  const later = () => {
    if (pressed.size) {
      onRelease.add(later);
      return;
    }
    if (timer === undefined) timer = setTimeout(toClip);
  };
  const cancel = () => {
    onRelease.delete(later);
    clearTimeout(timer);
    timer = undefined;
  };
  // Only when the focus comes from outside the clip: moving within its controls fires nothing on the page.
  const onFocusIn = () => {
    byKeyboard = keyed;
    if (!byKeyboard) later();
  };
  // Likewise, only when it leaves the clip.
  const onFocusOut = () => {
    byKeyboard = false;
    cancel();
  };
  // What a later click on the controls does, the focus being in the clip already.
  const changes = ['play', 'pause', 'seeked', 'volumechange', 'ratechange'] as const;
  const onChange = () => {
    if (!byKeyboard && inControls()) later();
  };
  media.addEventListener('focusin', onFocusIn);
  media.addEventListener('focusout', onFocusOut);
  for (const e of changes) media.addEventListener(e, onChange);
  return () => {
    cancel();
    media.removeEventListener('focusin', onFocusIn);
    media.removeEventListener('focusout', onFocusOut);
    for (const e of changes) media.removeEventListener(e, onChange);
  };
}
