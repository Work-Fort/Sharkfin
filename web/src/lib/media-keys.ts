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
 * Focus that a key moved into the controls (Tab, Shift+Tab) stays where it is, until it leaves the clip: whoever
 * browses the controls with the keyboard keeps them.
 */

/** Set for the rest of the task of a key press: focus that moves meanwhile was moved by the keyboard. */
let keyed = false;
let listening = false;

function listenForKeys(): void {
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
}

/** Moves the focus from the clip's controls on to the clip after a click there. Returns the function that stops it. */
export function keepSeekKeys(media: HTMLMediaElement): () => void {
  listenForKeys();
  /** Whether the keyboard brought the focus into the clip, so its controls are left to it. */
  let byKeyboard = false;
  /** The focus is in the clip's controls rather than on the clip: the page sees both as the clip. */
  const inControls = () => media.matches(':focus-within') && !media.matches(':focus');
  const toClip = () => {
    if (byKeyboard || !inControls()) return;
    media.focus({ preventScroll: true });
  };
  // Only when the focus comes from outside the clip: moving within its controls fires nothing on the page.
  const onFocusIn = () => {
    byKeyboard = keyed;
    toClip();
  };
  // Likewise, only when it leaves the clip.
  const onFocusOut = () => {
    byKeyboard = false;
  };
  // What a later click on the controls does, the focus being in the clip already.
  const changes = ['play', 'pause', 'seeked', 'volumechange', 'ratechange'] as const;
  media.addEventListener('focusin', onFocusIn);
  media.addEventListener('focusout', onFocusOut);
  for (const e of changes) media.addEventListener(e, toClip);
  return () => {
    media.removeEventListener('focusin', onFocusIn);
    media.removeEventListener('focusout', onFocusOut);
    for (const e of changes) media.removeEventListener(e, toClip);
  };
}
