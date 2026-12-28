// SPDX-License-Identifier: Apache-2.0

let loading: Promise<unknown> | null = null;

/**
 * Loads the syntax highlighter and its colours once, on the first code or diff block; each language's grammar
 * loads when it is first used. A failed load is forgotten so the next block tries again.
 */
export function loadHighlight(): Promise<unknown> {
  loading ??= Promise.all([import('@voidable/highlight'), import('@voidable/highlight/styles.css')]);
  loading.catch(() => {
    loading = null;
  });
  return loading;
}
