// A request still being routed when its test ends must not fail the run, while an error on an open page still does.
import { test, expect, type Page } from '@playwright/test';
import { createServer, type Server } from 'http';
import type { AddressInfo } from 'net';
import { routeUntilClosed } from './route';

let server: Server;
let origin: string;
let asked: () => void;

test.beforeAll(async () => {
  // Answers everything but /slow, which stays in flight.
  server = createServer((req, res) => (req.url === '/slow' ? asked() : res.setHeader('Content-Type', 'text/html').end('<p>page</p>')));
  await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', resolve));
  origin = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
});
test.afterAll(async () => {
  server.closeAllConnections();
  await new Promise((resolve) => server.close(resolve));
});

// An error nobody caught fails the test that is running, so these need no expectation for it.
test('a fetch in flight when the context closes is dropped', async ({ browser }) => {
  const context = await browser.newContext();
  const page = await context.newPage();
  await routeUntilClosed(page, '**/slow', async (route) => {
    const response = await route.fetch();
    await route.fulfill({ response });
  });
  await page.goto(origin);
  const inFlight = new Promise<void>((resolve) => (asked = resolve));
  await page.evaluate(() => void fetch('/slow').catch(() => {}));
  await inFlight;
  await context.close({ reason: 'Test ended.' });
  await new Promise((resolve) => setTimeout(resolve, 100));
});

test('an error is thrown while the page is open, and dropped once its context is closing', async () => {
  let closing = false;
  let routed!: () => Promise<void>;
  const page = {
    isClosed: () => false,
    context: () => ({ isClosed: () => closing }),
    route: async (_url: string, handler: () => Promise<void>) => void (routed = handler),
  };
  await routeUntilClosed(page as unknown as Page, '**', () => Promise.reject(new Error('route.fetch: connect ECONNREFUSED')));
  await expect(routed()).rejects.toThrow('ECONNREFUSED');
  closing = true;
  await routed();
});
