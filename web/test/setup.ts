// SPDX-License-Identifier: Apache-2.0
import { flush } from 'solid-js';
import { afterEach } from 'vitest';
import { installStorageTrap, takeStorageUses } from './storage-trap';

installStorageTrap();
afterEach(() => {
  const uses = takeStorageUses();
  if (uses.length > 0) throw new Error(`Browser storage was used:\n${uses.join('\n')}`);
});

// Solid 2 applies writes on the next microtask. A browser runs that microtask
// checkpoint as soon as a user-initiated event's listeners return, before anything
// else can read the page; a script calling dispatchEvent()/click() gets no such
// checkpoint until it yields. Tests stand in for the user, so give their
// outermost dispatches the same checkpoint. Dispatches made by the code under
// test (nested inside a listener) are left alone, so code that reads state it
// has just written still fails here as it would in a browser.
let depth = 0;

function checkpoint(): void {
  try {
    flush();
  } catch (err) {
    // A dispatch from inside onSettled runs while Solid is already flushing.
    if (err instanceof Error && /not reentrant/.test(err.message)) return;
    throw err;
  }
}

function withCheckpoint<A extends unknown[], R>(fn: (this: unknown, ...args: A) => R) {
  return function (this: unknown, ...args: A): R {
    depth++;
    try {
      return fn.apply(this, args);
    } finally {
      depth--;
      if (depth === 0) checkpoint();
    }
  };
}

EventTarget.prototype.dispatchEvent = withCheckpoint(EventTarget.prototype.dispatchEvent);
// jsdom gives window its own dispatchEvent.
window.dispatchEvent = withCheckpoint(window.dispatchEvent.bind(window));
HTMLElement.prototype.click = withCheckpoint(HTMLElement.prototype.click);
HTMLElement.prototype.focus = withCheckpoint(HTMLElement.prototype.focus);
HTMLElement.prototype.blur = withCheckpoint(HTMLElement.prototype.blur);
