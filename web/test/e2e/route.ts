import type { BrowserContext, Page, Request, Route } from '@playwright/test';

/** What page.close() makes the calls in flight fail with, sometimes before page.isClosed() says so. */
const TARGET_CLOSED = 'Target page, context or browser has been closed';

/**
 * page.route() or context.route() for handlers that may still be busy when the test ends. Closing the context makes
 * their route.fetch() and the like fail ("route.fetch: Test ended."), which belongs to no test and so fails the whole
 * run. Such errors are dropped once the page or context is closing; any error before that is still thrown.
 */
export async function routeUntilClosed(
  target: Page | BrowserContext,
  url: string | RegExp,
  handler: (route: Route, request: Request) => unknown,
): Promise<void> {
  // The context is marked as closed before anything in flight fails, the page only after.
  const closed = () => target.isClosed() || ('context' in target && target.context().isClosed());
  await target.route(url, async (route, request) => {
    try {
      await handler(route, request);
    } catch (err) {
      if (!closed() && !(err instanceof Error && err.message.includes(TARGET_CLOSED))) throw err;
    }
  });
}
