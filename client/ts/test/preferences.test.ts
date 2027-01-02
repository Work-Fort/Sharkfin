// SPDX-License-Identifier: Apache-2.0
// fixtures/sharkfin_user_preferences.json is a copy of contract-tests/ in Proto, which the npm package doesn't carry;
// pkg/daemon/user_preferences_test.go fails when it differs from the version in go.mod.
import { SharkfinUpdateUserPreferencesRequestSchema, fromWireJson, toWireJson } from "@workfort/proto";
import { readFileSync } from "node:fs";
import { afterEach, describe, expect, it, vi } from "vitest";
import { WebSocket, WebSocketServer } from "ws";
import { SharkfinClient } from "../src/index.js";

const vectors: any = JSON.parse(readFileSync(new URL("./fixtures/sharkfin_user_preferences.json", import.meta.url), "utf8"));

function setup(status: number, body?: unknown) {
  const fetch = vi.fn(
    async (_url: string, _init?: RequestInit) => new Response(status === 200 ? JSON.stringify(body) : "refused", { status }),
  );
  return { fetch, client: new SharkfinClient("http://host", { fetch: fetch as unknown as typeof globalThis.fetch }) };
}

describe("preferences", () => {
  it.each(vectors.preferences as any[])("reads $id", async ({ body, decisions_newest_first }) => {
    const { fetch, client } = setup(200, body);
    expect(await client.myPreferences()).toEqual({ decisionsNewestFirst: decisions_newest_first });
    expect(fetch.mock.calls[0]![0]).toBe("http://host/api/v1/me/preferences");
    expect(fetch.mock.calls[0]![1]?.method ?? "GET").toBe("GET");
  });

  it.each(vectors.updates as any[])("writes $id", async ({ body, after }) => {
    const { fetch, client } = setup(200, after);
    const patch = "decisions_newest_first" in body ? { decisionsNewestFirst: body.decisions_newest_first } : {};
    expect(await client.updateMyPreferences(patch)).toEqual({ decisionsNewestFirst: after.decisions_newest_first });
    const [url, init] = fetch.mock.calls[0]!;
    expect(url).toBe("http://host/api/v1/me/preferences");
    expect(init!.method).toBe("PATCH");
    const sent = JSON.parse(String(init!.body));
    expect(sent).toEqual(body);
    expect(toWireJson(SharkfinUpdateUserPreferencesRequestSchema, fromWireJson(SharkfinUpdateUserPreferencesRequestSchema, sent))).toEqual(body);
  });

  it("rejects when the server refuses", async () => {
    const { client } = setup(500);
    await expect(client.myPreferences()).rejects.toMatchObject({ status: 500 });
    await expect(client.updateMyPreferences({ decisionsNewestFirst: false })).rejects.toMatchObject({ status: 500 });
  });
});

describe("user_preferences.updated", () => {
  let server: WebSocketServer | undefined;
  let client: SharkfinClient | undefined;
  afterEach(() => {
    client?.close();
    server?.close();
  });

  it("is emitted with all preferences", async () => {
    const events = (vectors.updates as any[]).filter((u) => u.event).map((u) => u.event);
    server = new WebSocketServer({ port: 0, host: "127.0.0.1" });
    await new Promise((resolve) => server!.once("listening", resolve));
    server.on("connection", (ws) => {
      ws.on("message", () => events.forEach((d) => ws.send(JSON.stringify({ type: "user_preferences.updated", d }))));
    });
    client = new SharkfinClient(`ws://127.0.0.1:${(server.address() as { port: number }).port}`, {
      WebSocket: WebSocket as unknown as typeof globalThis.WebSocket,
    });
    await client.connect();
    const got: unknown[] = [];
    client.on("user_preferences.updated", (e) => got.push(e));
    client.channels().catch(() => {}); // anything that makes the server send
    await vi.waitFor(() => expect(got).toHaveLength(events.length));
    expect(got).toEqual(events.map((e) => ({ preferences: { decisionsNewestFirst: e.preferences.decisions_newest_first } })));
  });
});
