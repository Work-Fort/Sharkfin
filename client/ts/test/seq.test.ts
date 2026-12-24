// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, afterEach } from "vitest";
import { createServer, type Server } from "node:http";
import { WebSocketServer, type WebSocket as WSType } from "ws";
import { SharkfinClient } from "../src/client.js";
import { SharkfinError } from "../src/errors.js";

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

describe("per-channel message seq", () => {
  it("sendMessageResult returns id and seq; sendMessage still returns id", async () => {
    const url = await startServer(() => ({ id: 901, seq: 7 }));
    const c = await connect(url);
    await expect(c.sendMessageResult("general", "hi")).resolves.toEqual({ id: 901, seq: 7 });
    await expect(c.sendMessage("general", "hi")).resolves.toBe(901);
  });

  it("sendMessageResult omits seq when an older server does not send it", async () => {
    const url = await startServer(() => ({ id: 5 }));
    const c = await connect(url);
    const res = await c.sendMessageResult("general", "hi");
    expect(res).toEqual({ id: 5 });
    expect(res.seq).toBeUndefined();
  });

  it("sendMessageResult returns the mentioned names that can't read the channel", async () => {
    const url = await startServer(() => ({ id: 9, seq: 2, unreadable_mentions: ["sharkfin"] }));
    const c = await connect(url);
    await expect(c.sendMessageResult("alerts", "@sharkfin hi")).resolves.toEqual({
      id: 9,
      seq: 2,
      unreadableMentions: ["sharkfin"],
    });
  });

  it("sendMessageResult sends idempotency_key only when given", async () => {
    const seen: Record<string, unknown>[] = [];
    const url = await startServer((req) => (seen.push(req.d ?? {}), { id: 9, seq: 2 }));
    const c = await connect(url);
    await expect(c.sendMessageResult("general", "hi", { idempotencyKey: "k1" })).resolves.toEqual({ id: 9, seq: 2 });
    await c.sendMessage("general", "hi", { idempotencyKey: "k2" });
    await c.sendMessage("general", "hi");
    expect(seen).toEqual([
      { channel: "general", body: "hi", idempotency_key: "k1" },
      { channel: "general", body: "hi", idempotency_key: "k2" },
      { channel: "general", body: "hi" },
    ]);
  });

  it("history sends before_seq / after_seq and surfaces seq on messages", async () => {
    const seen: Record<string, unknown>[] = [];
    const url = await startServer((req) => {
      seen.push(req.d ?? {});
      return {
        channel: "general",
        messages: [{ id: 100, seq: 3, from: "alice", body: "x", sent_at: "2026-01-01T00:00:00Z" }],
      };
    });
    const c = await connect(url);
    const msgs = await c.history("general", { beforeSeq: 10, limit: 5 });
    await c.history("general", { afterSeq: 2 });
    await c.history("general", { before: 50 });
    expect(seen[0]).toEqual({ channel: "general", before_seq: 10, limit: 5 });
    expect(seen[1]).toEqual({ channel: "general", after_seq: 2 });
    expect(seen[2]).toEqual({ channel: "general", before: 50 });
    expect(msgs[0].seq).toBe(3);
    expect(msgs[0].id).toBe(100);
  });

  it("message.new and reaction events carry seq", async () => {
    const url = await startServer((req, ws) => {
      if (req.type === "ping") {
        ws.send(JSON.stringify({
          type: "message.new",
          d: { id: 44, seq: 9, channel: "general", channel_type: "channel", from: "bob", body: "yo", sent_at: "t" },
        }));
        ws.send(JSON.stringify({
          type: "reaction.added",
          d: { channel: "general", channel_type: "channel", message_id: 44, seq: 9, emoji: "👍", username: "bob", reactions: [] },
        }));
      }
      return {};
    });
    const c = await connect(url);
    const got: { msg?: any; reaction?: any } = {};
    c.on("message", (m: unknown) => (got.msg = m));
    c.on("reaction.added", (e: unknown) => (got.reaction = e));
    await c.ping();
    await new Promise((r) => setTimeout(r, 20));
    expect(got.msg).toMatchObject({ id: 44, seq: 9, channel: "general" });
    expect(got.reaction).toMatchObject({ messageId: 44, seq: 9, channel: "general" });
  });

  it("reaction RPCs accept a { channel, seq } target", async () => {
    const seen: WireReq[] = [];
    const url = await startServer((req) => {
      seen.push(req);
      if (req.type === "reaction_list") return { reactions: [{ emoji: "🎉", count: 1, users: ["a"] }] };
      return { message_id: 44, seq: 9, channel: "general", emoji: "🎉", added: true, changed: true, reactions: [] };
    });
    const c = await connect(url);
    const added = await c.addReaction({ channel: "general", seq: 9 }, "🎉");
    await c.removeReaction({ channel: "general", seq: 9 }, "🎉");
    await c.toggleReaction({ channel: "general", seq: 9 }, "🎉");
    const list = await c.listReactions({ channel: "general", seq: 9 });
    await c.addReaction(44, "🎉");
    expect(seen.map((r) => [r.type, r.d])).toEqual([
      ["reaction_add", { channel: "general", seq: 9, emoji: "🎉" }],
      ["reaction_remove", { channel: "general", seq: 9, emoji: "🎉" }],
      ["reaction_toggle", { channel: "general", seq: 9, emoji: "🎉" }],
      ["reaction_list", { channel: "general", seq: 9 }],
      ["reaction_add", { message_id: 44, emoji: "🎉" }],
    ]);
    expect(added).toMatchObject({ messageId: 44, seq: 9 });
    expect(list).toHaveLength(1);
  });

  it("getMessageBySeq fetches GET /api/v1/channels/{channel}/messages/{seq}", async () => {
    const paths: string[] = [];
    const url = await startServer(
      () => ({}),
      (req, res) => {
        paths.push(`${req.method} ${req.url}`);
        if (req.url === "/api/v1/channels/my%20chan/messages/12") {
          res.setHeader("Content-Type", "application/json");
          res.end(JSON.stringify({
            id: 300,
            seq: 12,
            from: "alice",
            from_type: "user",
            body: "hello",
            thread_id: 290,
            sent_at: "2026-01-01T00:00:00Z",
            attachments: [{ id: "a1", filename: "x.png", content_type: "image/png", size_bytes: 1, inline: true, url: "/media/a1" }],
          }));
          return;
        }
        res.statusCode = 404;
        res.end("message not found");
      },
    );
    const c = await connect(url);
    const m = await c.getMessageBySeq("my chan", 12);
    expect(m).toMatchObject({ id: 300, seq: 12, from: "alice", fromType: "user", threadId: 290, sentAt: "2026-01-01T00:00:00Z", channel: "my chan" });
    expect(m.attachments?.[0].url).toBe(`${c.baseUrl}/media/a1`);
    const err = await c.getMessageBySeq("my chan", 13).catch((e) => e);
    expect(err).toBeInstanceOf(SharkfinError);
    expect((err as SharkfinError).status).toBe(404);
    expect(paths).toEqual(["GET /api/v1/channels/my%20chan/messages/12", "GET /api/v1/channels/my%20chan/messages/13"]);
  });
});

describe("connecting", () => {
  it("fails when the socket closes before it opens, without an error event", async () => {
    class ClosingSocket extends EventTarget {
      constructor() {
        super();
        queueMicrotask(() => this.dispatchEvent(new Event("close")));
      }
      close() {}
    }
    client = new SharkfinClient("ws://nowhere/ws", { WebSocket: ClosingSocket as unknown as typeof WebSocket });
    await expect(client.connect()).rejects.toThrow("Failed to connect");
  }, 1000);
});
