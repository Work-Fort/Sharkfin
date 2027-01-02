// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, afterEach } from "vitest";
import { createServer, type Server } from "node:http";
import { WebSocketServer, type WebSocket as WSType } from "ws";
import { SharkfinClient } from "../src/client.js";
import type { UserMetadata } from "../src/types.js";
import wire from "../../../pkg/daemon/testdata/sender_metadata_wire.json";

let wss: WebSocketServer | undefined;
let httpServer: Server | undefined;
let client: SharkfinClient | undefined;

const WS = async () => (await import("ws")).WebSocket as unknown as typeof globalThis.WebSocket;

type WireReq = { type: string; ref: string; d?: Record<string, unknown> };

function startServer(
  onReq: (req: WireReq, ws: WSType) => unknown,
  onHTTP: (req: import("node:http").IncomingMessage, res: import("node:http").ServerResponse) => void = (_req, res) => {
    res.statusCode = 404;
    res.end();
  },
): Promise<string> {
  return new Promise((resolve) => {
    httpServer = createServer((req, res) => {
      req.resume();
      req.on("end", () => onHTTP(req, res));
    });
    wss = new WebSocketServer({ server: httpServer, path: "/ws" });
    wss.on("connection", (ws) => {
      ws.on("message", (data) => {
        const req = JSON.parse(data.toString()) as WireReq;
        const d = onReq(req, ws);
        ws.send(JSON.stringify({ type: "reply", ref: req.ref, ok: true, d }));
      });
    });
    httpServer.listen(0, () => {
      const port = (httpServer!.address() as { port: number }).port;
      resolve(`ws://localhost:${port}/ws`);
    });
  });
}

async function connect(url: string): Promise<SharkfinClient> {
  client = new SharkfinClient(url, { WebSocket: await WS() });
  await client.connect();
  return client;
}

afterEach(async () => {
  client?.close();
  client = undefined;
  wss?.close();
  wss = undefined;
  await new Promise<void>((r) => (httpServer ? httpServer.close(() => r()) : r()));
  httpServer = undefined;
});

const SNAPSHOT = { sender_metadata: { model: "m1", harness_version: "2" }, other: 1 };

describe("metadata", () => {
  it("decodes message metadata on every read and drops non-objects", async () => {
    const messages = [JSON.stringify(SNAPSHOT), "not json", "[1]", "null", undefined].map((metadata, i) => ({
      id: i + 1, channel: "dev", from: "a", body: "x", sent_at: "2026-12-14T10:00:00Z", metadata,
    }));
    const url = await startServer(() => ({ messages, has_more: false }));
    const c = await connect(url);
    const results = [await c.history("dev"), await c.unreadMessages("dev"), (await c.feed()).messages];
    for (const got of results) {
      expect(got.map((m) => m.metadata)).toEqual([SNAPSHOT, undefined, undefined, undefined, undefined]);
    }
  });

  it("keeps the account and profile revision of the shared wire fixture", async () => {
    const messages = [wire.with_account, wire.without_account].map((metadata, i) => ({
      id: i + 1, channel: "dev", from: "a", body: "x", sent_at: "2026-12-14T10:00:00Z", metadata: JSON.stringify(metadata),
    }));
    const c = await connect(await startServer(() => ({ messages, has_more: false })));
    const [withAccount, without] = (await c.history("dev")).map((m) => m.metadata?.sender_metadata);
    const known: Pick<UserMetadata, "account" | "profile_revision"> = withAccount!;
    expect([known.account, known.profile_revision]).toEqual(["claude-work", "13"]);
    expect(without).toEqual(wire.without_account.sender_metadata);
    expect(without).not.toHaveProperty("account");
  });

  it("exposes metadata on message.new, user_list and user.updated", async () => {
    const url = await startServer((req, ws) => {
      const push = (type: string, d: unknown) => ws.send(JSON.stringify({ type, d }));
      push("message.new", { id: 1, channel: "dev", from: "a", body: "x", metadata: JSON.stringify(SNAPSHOT) });
      push("user.updated", { username: "a", metadata: { harness_version: "3" } });
      push("user.updated", { username: "a", metadata: null });
      return { users: [{ username: "a", online: true, type: "agent", metadata: { harness_version: "2" }, autocomplete_hidden: true }] };
    });
    const c = await connect(url);
    const messages: any[] = [];
    const updates: any[] = [];
    c.on("message", (m) => messages.push(m));
    c.on("user.updated", (u) => updates.push(u));
    const [user] = await c.users();
    expect(user?.metadata).toEqual({ harness_version: "2" });
    expect(user?.autocompleteHidden).toBe(true);
    expect(messages[0].metadata).toEqual(SNAPSHOT);
    expect(updates).toEqual([
      { username: "a", metadata: { harness_version: "3" } },
      { username: "a", metadata: null },
    ]);
  });

  it("says where avatars are, on user_list and user_profile.updated", async () => {
    const url = await startServer((_req, ws) => {
      const push = (d: unknown) => ws.send(JSON.stringify({ type: "user_profile.updated", d }));
      push({ username: "a", avatar_ref: "av 2" });
      push({ username: "a" });
      return { users: [{ username: "a", online: true, type: "service", avatar_ref: "av_1" }, { username: "b", online: true, type: "user" }] };
    });
    const c = await connect(url);
    const updates: unknown[] = [];
    c.on("user_profile.updated", (u) => updates.push(u));
    const base = url.replace("ws:", "http:").replace("/ws", "");
    const [a, b] = await c.users();
    expect(a).toMatchObject({ avatarRef: "av_1", avatarUrl: `${base}/api/v1/avatars/av_1` });
    expect(b).not.toHaveProperty("avatarUrl");
    expect(updates).toEqual([
      { username: "a", avatarRef: "av 2", avatarUrl: `${base}/api/v1/avatars/av%202` },
      { username: "a" },
    ]);
  });

  it("sends metadata on send_message as a JSON string (object or string input)", async () => {
    const seen: unknown[] = [];
    const url = await startServer((req) => {
      if (req.type === "send_message") seen.push(req.d?.metadata);
      return { id: 7, seq: 3 };
    });
    const c = await connect(url);
    const card = { command_card: { version: 1, command: "quotas", kind: "quotas", data: { pools: [] } } };
    expect(await c.sendMessageResult("dev", "hi", { metadata: card })).toEqual({ id: 7, seq: 3 });
    await c.sendMessageResult("dev", "hi", { metadata: '{"a":1}' });
    await c.sendMessageResult("dev", "hi");
    expect(seen).toEqual([JSON.stringify(card), '{"a":1}', undefined]);
  });
});
