// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, afterEach } from "vitest";
import { WebSocketServer, type WebSocket as WSType } from "ws";
import { SharkfinClient } from "../src/client.js";
import { SharkfinError } from "../src/errors.js";

let wss: WebSocketServer;
let client: SharkfinClient;

function startServer(handler: (ws: WSType) => void): Promise<string> {
  return new Promise((resolve) => {
    wss = new WebSocketServer({ port: 0 }, () => {
      const port = (wss.address() as { port: number }).port;
      resolve(`ws://localhost:${port}`);
    });
    wss.on("connection", handler);
  });
}

function readReqAndReply(ws: WSType, response: unknown) {
  return new Promise<void>((resolve) => {
    ws.once("message", (data) => {
      const req = JSON.parse(data.toString());
      ws.send(
        JSON.stringify({
          type: "reply",
          ref: req.ref,
          ok: true,
          d: response,
        }),
      );
      resolve();
    });
  });
}

function readReqAndError(ws: WSType, message: string) {
  return new Promise<void>((resolve) => {
    ws.once("message", (data) => {
      const req = JSON.parse(data.toString());
      ws.send(
        JSON.stringify({
          type: "reply",
          ref: req.ref,
          ok: false,
          d: { message },
        }),
      );
      resolve();
    });
  });
}

afterEach(() => {
  client?.close();
  wss?.close();
});

describe("SharkfinClient", () => {
  it("connects without hello handshake", async () => {
    const url = await startServer(() => {
      // No hello sent — connection is ready immediately.
    });

    client = new SharkfinClient(url, { WebSocket: (await import("ws")).WebSocket as unknown as typeof globalThis.WebSocket });
    await client.connect();
  });

  it("supports role handle RPCs (list, claim, release)", async () => {
    const url = await startServer((ws) => {
      ws.on("message", (data) => {
        const req = JSON.parse(data.toString());
        const reply = (d: unknown) => ws.send(JSON.stringify({ type: "reply", ref: req.ref, ok: true, d }));
        switch (req.type) {
          case "handle_list":
            reply({
              handles: req.d?.all
                ? [{ slug: "team", mode: "broadcast", members: ["a"] }]
                : [{ slug: "sharkfin", mode: "exclusive", holder: "agent-sharkfin-claude", holder_online: true }],
            });
            break;
          case "handle_claim":
            expect(req.d).toEqual({ handle: "sharkfin" });
            reply({ slug: "sharkfin", holder: "agent-sharkfin-claude", previous_holder: "agent-sharkfin-antigravity", changed: true });
            break;
          case "handle_release":
            reply({ slug: "sharkfin", previous_holder: "agent-sharkfin-claude", changed: true });
            break;
        }
      });
    });
    client = new SharkfinClient(url, { WebSocket: (await import("ws")).WebSocket as unknown as typeof globalThis.WebSocket });
    await client.connect();

    expect(await client.listHandles()).toEqual([
      { slug: "sharkfin", mode: "exclusive", holder: "agent-sharkfin-claude", holderOnline: true },
    ]);
    expect(await client.listHandles(true)).toEqual([{ slug: "team", mode: "broadcast", members: ["a"] }]);
    expect(await client.claimHandle("sharkfin")).toEqual({
      slug: "sharkfin",
      holder: "agent-sharkfin-claude",
      previousHolder: "agent-sharkfin-antigravity",
      changed: true,
    });
    expect((await client.releaseHandle("sharkfin")).previousHolder).toBe("agent-sharkfin-claude");
  });

  it("deletes a role handle over REST and passes on a refusal", async () => {
    const calls: [string, string | undefined][] = [];
    const replies = [
      new Response(null, { status: 204 }),
      new Response("handle is held: its holder or an admin must release it first\n", { status: 409 }),
    ];
    client = new SharkfinClient("ws://chat.test/ws", {
      fetch: (async (url: string, init?: RequestInit) => {
        calls.push([url, init?.method]);
        return replies.shift()!;
      }) as unknown as typeof fetch,
    });
    await expect(client.deleteHandle("old desk")).resolves.toBeUndefined();
    await expect(client.deleteHandle("desk")).rejects.toMatchObject({ status: 409 });
    expect(calls).toEqual([
      ["http://chat.test/api/v1/handles/old%20desk", "DELETE"],
      ["http://chat.test/api/v1/handles/desk", "DELETE"],
    ]);
  });

  it("lists, creates and revokes API keys, and revokes sessions, over REST", async () => {
    const calls: [string, string | undefined, unknown][] = [];
    const key = { id: "k1", name: "ci", principal: "a b", key_prefix: "sfk_ab", scopes: ["agent-build"], created_at: "2026-12-29T00:00:00Z" };
    const replies = [
      Response.json([key]),
      Response.json({ ...key, key: "made-up", expires_at: "2027-01-01T00:00:00Z" }, { status: 201 }),
      new Response(null, { status: 204 }),
      new Response(null, { status: 204 }),
    ];
    client = new SharkfinClient("ws://chat.test/ws", {
      fetch: (async (url: string, init?: RequestInit) => {
        calls.push([url, init?.method, init?.body ? JSON.parse(String(init.body)) : undefined]);
        return replies.shift()!;
      }) as unknown as typeof fetch,
    });
    const listed = await client.listApiKeys("a b");
    expect(listed).toMatchObject([{ id: "k1", keyPrefix: "sfk_ab", createdAt: "2026-12-29T00:00:00Z" }]);
    expect(listed[0]!.lastUsedAt).toBeUndefined();
    const expiresAt = new Date("2027-01-01T00:00:00Z");
    const made = await client.createApiKey({ name: "ci", principal: "a b", scopes: ["agent-build"], expiresAt });
    expect(made).toMatchObject({ key: "made-up", expiresAt: "2027-01-01T00:00:00Z" });
    await client.revokeApiKey("k/1");
    await client.revokeUserSessions("a b");
    expect(calls).toEqual([
      ["http://chat.test/api/v1/api-keys?principal=a%20b", undefined, undefined],
      ["http://chat.test/api/v1/api-keys", "POST", { name: "ci", principal: "a b", scopes: ["agent-build"], expires_at: "2027-01-01T00:00:00.000Z" }],
      ["http://chat.test/api/v1/api-keys/k%2F1", "DELETE", undefined],
      ["http://chat.test/api/v1/admin/identities/a%20b/sessions", "DELETE", undefined],
    ]);
  });

  it("lists policy revisions by page, and reads one, over REST", async () => {
    const calls: string[] = [];
    const replies = [
      { revisions: [{ revision: "7", sha256: "x", created_by: "kim", note: "add ops", created_at: "2026-12-29T00:00:00Z" }, { revision: "6" }], next_before: "6" },
      {},
      { snapshot: { hujson: "{} // empty" } },
    ];
    client = new SharkfinClient("ws://chat.test/ws", {
      fetch: (async (url: string) => {
        calls.push(url);
        return Response.json(replies.shift());
      }) as unknown as typeof fetch,
    });
    expect(await client.listPolicyRevisions()).toEqual({
      revisions: [
        { revision: 7, createdBy: "kim", note: "add ops", createdAt: "2026-12-29T00:00:00Z" },
        { revision: 6, createdBy: "", note: "", createdAt: "" },
      ],
      nextBefore: 6,
    });
    expect(await client.listPolicyRevisions({ before: 6, limit: 2 })).toEqual({ revisions: [], nextBefore: undefined });
    expect(await client.policyRevisionText(7)).toBe("{} // empty");
    expect(calls).toEqual([
      "http://chat.test/api/v1/policy/shared/revisions",
      "http://chat.test/api/v1/policy/shared/revisions?before=6&limit=2",
      "http://chat.test/api/v1/policy/shared/revisions/7",
    ]);
  });

  it("lists, registers, changes and deletes webhooks over REST", async () => {
    const calls: [string, string | undefined, unknown][] = [];
    const hook = { id: "h1", url: "https://a.test/1", format: "proto", active: true };
    const replies = [Response.json([hook]), Response.json(hook, { status: 201 }), Response.json({ ...hook, format: "legacy" }), new Response(null, { status: 204 })];
    client = new SharkfinClient("ws://chat.test/ws", {
      fetch: (async (url: string, init?: RequestInit) => {
        calls.push([url, init?.method, init?.body ? JSON.parse(String(init.body)) : undefined]);
        return replies.shift()!;
      }) as unknown as typeof fetch,
    });
    expect(await client.listWebhooks()).toEqual([hook]);
    expect(await client.registerWebhook("https://a.test/1", "proto")).toEqual(hook);
    expect(await client.setWebhookFormat("h/1", "legacy")).toEqual({ ...hook, format: "legacy" });
    await client.deleteWebhook("h/1");
    expect(calls).toEqual([
      ["http://chat.test/api/v1/webhooks", undefined, undefined],
      ["http://chat.test/api/v1/webhooks", "POST", { url: "https://a.test/1", format: "proto" }],
      ["http://chat.test/api/v1/webhooks/h%2F1", "PATCH", { format: "legacy" }],
      ["http://chat.test/api/v1/webhooks/h%2F1", "DELETE", undefined],
    ]);
  });

  it("server error throws SharkfinError", async () => {
    const url = await startServer((ws) => {
      readReqAndError(ws, "not authorized");
    });

    client = new SharkfinClient(url, { WebSocket: (await import("ws")).WebSocket as unknown as typeof globalThis.WebSocket });
    await client.connect();

    try {
      await client.ping();
      expect.unreachable("should have thrown");
    } catch (err) {
      expect(err).toBeInstanceOf(SharkfinError);
      expect((err as SharkfinError).serverMessage).toBe("not authorized");
    }
  });

  it("receives message.new event", async () => {
    const url = await startServer((ws) => {
      setTimeout(() => {
        ws.send(
          JSON.stringify({
            type: "message.new",
            d: {
              id: 1,
              channel: "general",
              channel_type: "channel",
              from: "alice",
              from_type: "agent",
              body: "hello",
              sent_at: "2026-03-11T00:00:00Z",
            },
          }),
        );
      }, 50);
    });

    client = new SharkfinClient(url, { WebSocket: (await import("ws")).WebSocket as unknown as typeof globalThis.WebSocket });
    await client.connect();

    const msg = await new Promise<any>((resolve) => {
      client.on("message", resolve);
    });

    expect(msg.from).toBe("alice");
    expect(msg.fromType).toBe("agent");
    expect(msg.channel).toBe("general");
    expect(msg.channelType).toBe("channel"); // snake_case -> camelCase
  });

  it("receives presence event", async () => {
    const url = await startServer((ws) => {
      setTimeout(() => {
        ws.send(
          JSON.stringify({
            type: "presence",
            d: { username: "bob", status: "offline" },
          }),
        );
      }, 50);
    });

    client = new SharkfinClient(url, { WebSocket: (await import("ws")).WebSocket as unknown as typeof globalThis.WebSocket });
    await client.connect();

    const p = await new Promise<any>((resolve) => {
      client.on("presence", resolve);
    });

    expect(p.username).toBe("bob");
    expect(p.status).toBe("offline");
  });

  it("users returns user list", async () => {
    const url = await startServer((ws) => {
      readReqAndReply(ws, {
        users: [
          { username: "alice", online: true, type: "human", state: "active" },
          { username: "bob", online: false, type: "human" },
        ],
      });
    });

    client = new SharkfinClient(url, { WebSocket: (await import("ws")).WebSocket as unknown as typeof globalThis.WebSocket });
    await client.connect();

    const users = await client.users();
    expect(users).toHaveLength(2);
    expect(users[0].username).toBe("alice");
    expect(users[0].online).toBe(true);
  });

  it("uiActivity sends a bare event, and nothing while not connected", async () => {
    let got!: (frame: string) => void;
    const frame = new Promise<string>((resolve) => (got = resolve));
    const url = await startServer((ws) => ws.on("message", (data) => got(data.toString())));
    client = new SharkfinClient(url, { WebSocket: (await import("ws")).WebSocket as unknown as typeof globalThis.WebSocket });
    expect(client.uiActivity()).toBe(false);
    await client.connect();
    expect(client.uiActivity()).toBe(true);
    expect(JSON.parse(await frame)).toEqual({ type: "ui_activity" });
    client.close();
    expect(client.uiActivity()).toBe(false);
  });

  it("setState sends state and optional work_item; users and presence carry workItem/lastSeen", async () => {
    const seen: unknown[] = [];
    const url = await startServer((ws) => {
      ws.on("message", (data) => {
        const req = JSON.parse(data.toString());
        const reply = (d: unknown) => ws.send(JSON.stringify({ type: "reply", ref: req.ref, ok: true, d }));
        if (req.type === "set_state") {
          seen.push(req.d);
          reply(null);
          ws.send(
            JSON.stringify({
              type: "presence",
              d: { username: "bob", status: "online", state: req.d.state, work_item: req.d.work_item },
            }),
          );
        } else if (req.type === "user_list") {
          reply({
            users: [
              {
                username: "bob",
                online: true,
                type: "agent",
                state: "working",
                work_item: "wi_e15decb7",
                last_seen: "2026-12-14T05:00:00Z",
              },
            ],
          });
        }
      });
    });

    client = new SharkfinClient(url, { WebSocket: (await import("ws")).WebSocket as unknown as typeof globalThis.WebSocket });
    await client.connect();

    const presence = new Promise<any>((resolve) => client.on("presence", resolve));
    await client.setState("working", "wi_e15decb7");
    await client.setState("idle");
    expect(seen).toEqual([{ state: "working", work_item: "wi_e15decb7" }, { state: "idle" }]);
    const p = await presence;
    expect(p.workItem).toBe("wi_e15decb7");
    expect(p.state).toBe("working");

    const users = await client.users();
    expect(users[0].workItem).toBe("wi_e15decb7");
    expect(users[0].lastSeen).toBe("2026-12-14T05:00:00Z");
  });

  it("sendMessage returns id", async () => {
    const url = await startServer((ws) => {
      readReqAndReply(ws, { id: 42 });
    });

    client = new SharkfinClient(url, { WebSocket: (await import("ws")).WebSocket as unknown as typeof globalThis.WebSocket });
    await client.connect();

    const id = await client.sendMessage("general", "hello");
    expect(id).toBe(42);
  });

  it("history returns messages with camelCase keys", async () => {
    const url = await startServer((ws) => {
      readReqAndReply(ws, {
        channel: "general",
        messages: [
          { id: 1, from: "alice", body: "hi", sent_at: "2026-03-11T00:00:00Z" },
        ],
      });
    });

    client = new SharkfinClient(url, { WebSocket: (await import("ws")).WebSocket as unknown as typeof globalThis.WebSocket });
    await client.connect();

    const msgs = await client.history("general");
    expect(msgs).toHaveLength(1);
    expect(msgs[0].from).toBe("alice");
    expect(msgs[0].sentAt).toBe("2026-03-11T00:00:00Z"); // snake -> camel
  });

  it("feed sends before_id/limit/mentions_only and maps has_more", async () => {
    let received: { type: string; d: Record<string, unknown> } | undefined;
    const url = await startServer((ws) => {
      ws.once("message", (data) => {
        const req = JSON.parse(data.toString());
        received = req;
        ws.send(JSON.stringify({
          type: "reply", ref: req.ref, ok: true,
          d: {
            messages: [{ id: 7, seq: 3, channel: "dev", from: "alice", body: "hi", sent_at: "2026-03-11T00:00:00Z" }],
            has_more: true,
          },
        }));
      });
    });

    client = new SharkfinClient(url, { WebSocket: (await import("ws")).WebSocket as unknown as typeof globalThis.WebSocket });
    await client.connect();

    const res = await client.feed({ beforeId: 10, limit: 25, mentionsOnly: true });
    expect(received?.type).toBe("feed");
    expect(received?.d).toEqual({ before_id: 10, limit: 25, mentions_only: true });
    expect(res.hasMore).toBe(true);
    expect(res.messages).toHaveLength(1);
    expect(res.messages[0].channel).toBe("dev");
    expect(res.messages[0].seq).toBe(3);
    expect(res.messages[0].sentAt).toBe("2026-03-11T00:00:00Z");
  });

  it("feed tolerates missing fields", async () => {
    const url = await startServer((ws) => {
      void readReqAndReply(ws, {});
    });
    client = new SharkfinClient(url, { WebSocket: (await import("ws")).WebSocket as unknown as typeof globalThis.WebSocket });
    await client.connect();
    await expect(client.feed()).resolves.toEqual({ messages: [], hasMore: false });
  });

  it("channels returns channel list", async () => {
    const url = await startServer((ws) => {
      readReqAndReply(ws, {
        channels: [{ name: "general", public: true, member: true }],
      });
    });

    client = new SharkfinClient(url, { WebSocket: (await import("ws")).WebSocket as unknown as typeof globalThis.WebSocket });
    await client.connect();

    const channels = await client.channels();
    expect(channels).toHaveLength(1);
    expect(channels[0].name).toBe("general");
    expect(channels[0].public).toBe(true);
  });

  it("sets channel stars and emits channel.starred pushes", async () => {
    const url = await startServer((ws) => {
      ws.on("message", (data) => {
        const req = JSON.parse(data.toString());
        expect(req.type).toBe("channel_star");
        expect(req.d).toEqual({ channel: "general", starred: true });
        const star = { channel: "general", uuid: "u1", type: "channel", starred: true };
        ws.send(JSON.stringify({ type: "channel.starred", d: star }));
        ws.send(JSON.stringify({ type: "reply", ref: req.ref, ok: true, d: star }));
      });
    });

    client = new SharkfinClient(url, { WebSocket: (await import("ws")).WebSocket as unknown as typeof globalThis.WebSocket });
    await client.connect();
    const pushed: unknown[] = [];
    client.on("channel.starred", (ev) => pushed.push(ev));

    const res = await client.setChannelStarred("general", true);
    expect(res.starred).toBe(true);
    expect(pushed).toEqual([{ channel: "general", uuid: "u1", type: "channel", starred: true }]);
  });

  it("dmOpen returns result", async () => {
    const url = await startServer((ws) => {
      readReqAndReply(ws, {
        channel: "dm_alice_bob",
        participant: "bob",
        created: true,
      });
    });

    client = new SharkfinClient(url, { WebSocket: (await import("ws")).WebSocket as unknown as typeof globalThis.WebSocket });
    await client.connect();

    const result = await client.dmOpen("bob");
    expect(result.channel).toBe("dm_alice_bob");
    expect(result.created).toBe(true);
  });

  it("unreadCounts returns counts with camelCase keys", async () => {
    const url = await startServer((ws) => {
      readReqAndReply(ws, {
        counts: [
          { channel: "general", type: "channel", unread_count: 5, mention_count: 1 },
        ],
      });
    });

    client = new SharkfinClient(url, { WebSocket: (await import("ws")).WebSocket as unknown as typeof globalThis.WebSocket });
    await client.connect();

    const counts = await client.unreadCounts();
    expect(counts).toHaveLength(1);
    expect(counts[0].unreadCount).toBe(5); // snake -> camel
    expect(counts[0].mentionCount).toBe(1);
  });

  it("interleaved broadcasts don't break requests", async () => {
    const url = await startServer((ws) => {
      ws.once("message", (data) => {
        const req = JSON.parse(data.toString());
        // Send broadcast before reply.
        ws.send(JSON.stringify({
          type: "presence",
          d: { username: "bob", status: "online", state: "active" },
        }));
        // Then reply.
        ws.send(JSON.stringify({
          type: "reply", ref: req.ref, ok: true, d: null,
        }));
      });
    });

    client = new SharkfinClient(url, { WebSocket: (await import("ws")).WebSocket as unknown as typeof globalThis.WebSocket });
    await client.connect();

    await client.ping();
    // Should not throw despite interleaved broadcast.
  });

  it("renameChannel sends channel_rename and emits channel.renamed push", async () => {
    const url = await startServer((ws) => {
      ws.once("message", (data) => {
        const req = JSON.parse(data.toString());
        expect(req.type).toBe("channel_rename");
        expect(req.d).toEqual({ channel: "agent-ops", name: "ops" });
        ws.send(JSON.stringify({
          type: "channel.renamed",
          d: { id: 4, uuid: "550e8400-e29b-41d4-a716-446655440000", old_name: "agent-ops", new_name: "ops" },
        }));
        ws.send(JSON.stringify({
          type: "reply",
          ref: req.ref,
          ok: true,
          d: { id: 4, uuid: "550e8400-e29b-41d4-a716-446655440000", old_name: "agent-ops", new_name: "ops" },
        }));
      });
    });

    client = new SharkfinClient(url, { WebSocket: (await import("ws")).WebSocket as unknown as typeof globalThis.WebSocket });
    await client.connect();

    const events: unknown[] = [];
    client.on("channel.renamed", (ev) => events.push(ev));

    await client.renameChannel("agent-ops", "ops");
    expect(events).toEqual([
      { id: 4, uuid: "550e8400-e29b-41d4-a716-446655440000", oldName: "agent-ops", newName: "ops" },
    ]);
  });

  it("creates a channel with a display name, and sets it", async () => {
    const seen: unknown[] = [];
    const url = await startServer((ws) => {
      ws.on("message", (data) => {
        const req = JSON.parse(data.toString());
        seen.push([req.type, req.d]);
        ws.send(JSON.stringify({ type: "reply", ref: req.ref, ok: true, d: { id: 4, uuid: "u", name: "tangledcubed", display_name: req.d.display_name } }));
      });
    });
    client = new SharkfinClient(url, { WebSocket: (await import("ws")).WebSocket as unknown as typeof globalThis.WebSocket });
    await client.connect();

    const created = await client.createChannel("tangledcubed", true, { displayName: "Tangled³" });
    expect(created.displayName).toBe("Tangled³");
    expect((await client.setChannelDisplayName("tangledcubed", "")).displayName).toBe("");
    expect(seen).toEqual([
      ["channel_create", { name: "tangledcubed", public: true, display_name: "Tangled³" }],
      ["channel_rename", { channel: "tangledcubed", display_name: "" }],
    ]);
  });

  it("setChannelPublic sends channel_set_visibility and emits channel.updated push", async () => {
    const updated = { id: 4, uuid: "550e8400-e29b-41d4-a716-446655440000", name: "ops", public: true };
    const url = await startServer((ws) => {
      ws.once("message", (data) => {
        const req = JSON.parse(data.toString());
        expect(req.type).toBe("channel_set_visibility");
        expect(req.d).toEqual({ channel: "ops", public: true });
        ws.send(JSON.stringify({ type: "channel.updated", d: updated }));
        ws.send(JSON.stringify({ type: "reply", ref: req.ref, ok: true, d: updated }));
      });
    });

    client = new SharkfinClient(url, { WebSocket: (await import("ws")).WebSocket as unknown as typeof globalThis.WebSocket });
    await client.connect();
    const events: unknown[] = [];
    client.on("channel.updated", (ev) => events.push(ev));

    expect(await client.setChannelPublic("ops", true)).toEqual(updated);
    expect(events).toEqual([updated]);
  });

  it("createChannel sends the team", async () => {
    const url = await startServer((ws) => {
      ws.once("message", (data) => {
        const req = JSON.parse(data.toString());
        expect(req.d).toEqual({ name: "ops", public: true, team: "core", display_name: "Operations" });
        ws.send(JSON.stringify({ type: "reply", ref: req.ref, ok: true, d: { id: 4, name: "ops" } }));
      });
    });
    client = new SharkfinClient(url, { WebSocket: (await import("ws")).WebSocket as unknown as typeof globalThis.WebSocket });
    await client.connect();
    const created = await client.createChannel("ops", true, { team: "core", displayName: "Operations" });
    expect(created.name).toBe("ops");
  });

  it("lists, adds and removes channel aliases over REST", async () => {
    const wire = { alias: "old", channel_id: 4, channel_uuid: "u-4", channel_name: "ops", created_at: "2026-12-29T00:00:00Z" };
    const alias = { alias: "old", channelId: 4, channelUuid: "u-4", channelName: "ops", createdAt: "2026-12-29T00:00:00Z" };
    const seen: unknown[] = [];
    client = new SharkfinClient("ws://host/ws", {
      fetch: (async (url: string, init: RequestInit) => {
        seen.push([init.method ?? "GET", url, init.body]);
        if (init.method === "DELETE") return new Response(null, { status: 204 });
        return init.method === "POST"
          ? new Response(JSON.stringify(wire), { status: 201 })
          : new Response(JSON.stringify([wire]));
      }) as unknown as typeof fetch,
    });
    expect(await client.listChannelAliases("u-4")).toEqual([alias]);
    expect(await client.addChannelAlias("u-4", "old")).toEqual(alias);
    await client.removeChannelAlias("old");
    expect(seen).toEqual([
      ["GET", "http://host/api/v1/channel-aliases?channel=u-4", undefined],
      ["POST", "http://host/api/v1/channels/u-4/aliases", JSON.stringify({ alias: "old" })],
      ["DELETE", "http://host/api/v1/channel-aliases/old", undefined],
    ]);
  });

  it("moveChannel sends channel_move and emits channel.updated push", async () => {
    const reply = { id: 4, uuid: "u-4", name: "show-writers", display_name: "writers", public: true, parent_id: 2, parent_uuid: "u-2", parent_name: "show" };
    const moved = { id: 4, uuid: "u-4", name: "show-writers", displayName: "writers", public: true, parentId: 2, parentUuid: "u-2", parentName: "show" };
    const url = await startServer((ws) => {
      ws.once("message", (data) => {
        const req = JSON.parse(data.toString());
        expect(req.type).toBe("channel_move");
        expect(req.d).toEqual({ channel: "show-writers", parent: "show" });
        ws.send(JSON.stringify({ type: "channel.updated", d: reply }));
        ws.send(JSON.stringify({ type: "reply", ref: req.ref, ok: true, d: reply }));
      });
    });

    client = new SharkfinClient(url, { WebSocket: (await import("ws")).WebSocket as unknown as typeof globalThis.WebSocket });
    await client.connect();
    const events: unknown[] = [];
    client.on("channel.updated", (ev) => events.push(ev));

    expect(await client.moveChannel("show-writers", "show")).toEqual(moved);
    expect(events).toEqual([moved]);
  });

  it("setChannelDefault sends channel_set_default", async () => {
    const result = { id: 4, uuid: "u-4", name: "ops", default: false };
    const url = await startServer((ws) => {
      ws.once("message", (data) => {
        const req = JSON.parse(data.toString());
        expect(req.type).toBe("channel_set_default");
        expect(req.d).toEqual({ channel: "ops", default: false });
        ws.send(JSON.stringify({ type: "reply", ref: req.ref, ok: true, d: result }));
      });
    });
    client = new SharkfinClient(url, { WebSocket: (await import("ws")).WebSocket as unknown as typeof globalThis.WebSocket });
    await client.connect();
    expect(await client.setChannelDefault("ops", false)).toEqual(result);
  });

  it("setChannelTeam sends channel_set_team and myTeams reads capabilities", async () => {
    const team = { id: "tm_1", slug: "core", name: "Core Team" };
    const seen: unknown[] = [];
    const url = await startServer((ws) => {
      ws.on("message", (data) => {
        const req = JSON.parse(data.toString());
        seen.push([req.type, req.d]);
        const d =
          req.type === "capabilities"
            ? { permissions: ["history"], teams: [team] }
            : { id: 4, uuid: "u-4", name: "ops", ...(req.d.team ? { team } : {}) };
        ws.send(JSON.stringify({ type: "reply", ref: req.ref, ok: true, d }));
      });
    });

    client = new SharkfinClient(url, { WebSocket: (await import("ws")).WebSocket as unknown as typeof globalThis.WebSocket });
    await client.connect();

    expect(await client.setChannelTeam("ops", "core")).toEqual({ id: 4, uuid: "u-4", name: "ops", team });
    expect(await client.setChannelTeam("ops", "")).toEqual({ id: 4, uuid: "u-4", name: "ops" });
    expect(await client.myTeams()).toEqual([team]);
    expect(seen.slice(0, 2)).toEqual([
      ["channel_set_team", { channel: "ops", team: "core" }],
      ["channel_set_team", { channel: "ops", team: "" }],
    ]);
  });

  it("channels carries aliases and channel.aliases push is emitted camelCased", async () => {
    const url = await startServer((ws) => {
      ws.once("message", (data) => {
        const req = JSON.parse(data.toString());
        expect(req.type).toBe("channel_list");
        ws.send(JSON.stringify({
          type: "channel.aliases",
          d: { id: 4, uuid: "u-4", name: "ops", aliases: ["agent-ops"] },
        }));
        ws.send(JSON.stringify({
          type: "reply",
          ref: req.ref,
          ok: true,
          d: { channels: [{ uuid: "u-4", name: "ops", public: true, member: true, aliases: ["agent-ops"] }] },
        }));
      });
    });
    client = new SharkfinClient(url, { WebSocket: (await import("ws")).WebSocket as unknown as typeof globalThis.WebSocket });
    await client.connect();
    const events: unknown[] = [];
    client.on("channel.aliases", (ev) => events.push(ev));
    const chs = await client.channels();
    expect(chs[0].aliases).toEqual(["agent-ops"]);
    expect(events).toEqual([{ id: 4, uuid: "u-4", name: "ops", aliases: ["agent-ops"] }]);
  });

  it("readCursors converts nested cursor fields and emits read_cursor.updated", async () => {
    const url = await startServer((ws) => {
      ws.once("message", (data) => {
        const req = JSON.parse(data.toString());
        expect(req.type).toBe("read_cursors");
        expect(req.d).toEqual({ channel: "sharkfin" });
        ws.send(JSON.stringify({
          type: "reply",
          ref: req.ref,
          ok: true,
          d: {
            channel: "sharkfin",
            channel_uuid: "uuid-sf",
            latest_message_id: 12,
            cursors: [
              {
                username: "kazw",
                type: "user",
                last_read_message_id: 10,
                updated_at: "2026-12-12T00:00:00Z",
              },
            ],
          },
        }));
        ws.send(JSON.stringify({
          type: "read_cursor.updated",
          d: {
            channel: "sharkfin",
            channel_uuid: "uuid-sf",
            username: "kazw",
            type: "user",
            last_read_message_id: 12,
            updated_at: "2026-12-12T00:05:00Z",
          },
        }));
      });
    });

    client = new SharkfinClient(url, { WebSocket: (await import("ws")).WebSocket as unknown as typeof globalThis.WebSocket });
    await client.connect();

    const pushed: unknown[] = [];
    client.on("read_cursor.updated", (ev) => pushed.push(ev));

    const res = await client.readCursors("sharkfin");
    expect(res).toEqual({
      channel: "sharkfin",
      channelUuid: "uuid-sf",
      latestMessageId: 12,
      cursors: [
        {
          username: "kazw",
          type: "user",
          lastReadMessageId: 10,
          updatedAt: "2026-12-12T00:00:00Z",
        },
      ],
    });
    await new Promise((r) => setTimeout(r, 20));
    expect(pushed).toEqual([
      {
        channel: "sharkfin",
        channelUuid: "uuid-sf",
        username: "kazw",
        type: "user",
        lastReadMessageId: 12,
        updatedAt: "2026-12-12T00:05:00Z",
      },
    ]);
  });

  it("setChannelNotify sends channel_notify and converts response keys", async () => {
    const url = await startServer((ws) => {
      ws.once("message", (data) => {
        const req = JSON.parse(data.toString());
        expect(req.type).toBe("channel_notify");
        expect(req.d).toEqual({ channel: "general", level: "mentions" });
        ws.send(
          JSON.stringify({
            type: "reply",
            ref: req.ref,
            ok: true,
            d: { channel: "general", notify_level: "mentions" },
          }),
        );
      });
    });

    client = new SharkfinClient(url, { WebSocket: (await import("ws")).WebSocket as unknown as typeof globalThis.WebSocket });
    await client.connect();

    const res = await client.setChannelNotify("general", "mentions");
    expect(res).toEqual({ channel: "general", notifyLevel: "mentions" });
  });

  it("setChannelNotify sends notify_critical with or without a level", async () => {
    const sent: unknown[] = [];
    const url = await startServer((ws) => {
      ws.on("message", (data) => {
        const req = JSON.parse(data.toString());
        sent.push(req.d);
        ws.send(
          JSON.stringify({
            type: "reply",
            ref: req.ref,
            ok: true,
            d: { channel: "ops", notify_level: "all", notify_critical: true },
          }),
        );
      });
    });
    client = new SharkfinClient(url, { WebSocket: (await import("ws")).WebSocket as unknown as typeof globalThis.WebSocket });
    await client.connect();

    const res = await client.setChannelNotify("ops", undefined, { notifyCritical: true });
    expect(res).toEqual({ channel: "ops", notifyLevel: "all", notifyCritical: true });
    await client.setChannelNotify("ops", "all", { notifyCritical: false });
    expect(sent).toEqual([
      { channel: "ops", notify_critical: true },
      { channel: "ops", level: "all", notify_critical: false },
    ]);
  });

  it("dmList normalizes single participant field into participants array", async () => {
    const url = await startServer((ws) => {
      readReqAndReply(ws, {
        dms: [
          { channel: "dm_alice_bob", participant: "bob" },
          { channel: "dm_alice_carol", participants: ["alice", "carol"] },
        ],
      });
    });

    client = new SharkfinClient(url, { WebSocket: (await import("ws")).WebSocket as unknown as typeof globalThis.WebSocket });
    await client.connect();

    const dms = await client.dmList();
    expect(dms).toEqual([
      { channel: "dm_alice_bob", participant: "bob", participants: ["bob"] },
      { channel: "dm_alice_carol", participants: ["alice", "carol"] },
    ]);
  });

  it("createChannel supports parent option and channels converts sub-channel keys", async () => {
    const url = await startServer((ws) => {
      ws.on("message", (data) => {
        const req = JSON.parse(data.toString());
        if (req.type === "channel_create") {
          expect(req.d).toEqual({ name: "debug", public: true, parent: "sharkfin" });
          ws.send(
            JSON.stringify({
              type: "reply",
              ref: req.ref,
              ok: true,
              d: {
                id: 9,
                uuid: "uuid-sub",
                name: "sharkfin-debug",
                display_name: "debug",
                public: true,
                parent_id: 2,
                parent_uuid: "uuid-parent",
                parent_name: "sharkfin",
              },
            }),
          );
          return;
        }
        ws.send(
          JSON.stringify({
            type: "reply",
            ref: req.ref,
            ok: true,
            d: {
              channels: [
                {
                  uuid: "uuid-sub",
                  name: "sharkfin-debug",
                  display_name: "debug",
                  parent_id: 2,
                  parent_uuid: "uuid-parent",
                  parent_name: "sharkfin",
                  public: true,
                  member: true,
                },
              ],
            },
          }),
        );
      });
    });

    client = new SharkfinClient(url, { WebSocket: (await import("ws")).WebSocket as unknown as typeof globalThis.WebSocket });
    await client.connect();

    const created = await client.createChannel("debug", true, { parent: "sharkfin" });
    expect(created).toEqual({
      id: 9,
      uuid: "uuid-sub",
      name: "sharkfin-debug",
      displayName: "debug",
      public: true,
      parentId: 2,
      parentUuid: "uuid-parent",
      parentName: "sharkfin",
    });

    const list = await client.channels();
    expect(list[0].parentName).toBe("sharkfin");
    expect(list[0].displayName).toBe("debug");
  });

  it("supports reaction RPCs, history reactions, and reaction.added / reaction.removed pushes", async () => {
    const url = await startServer((ws) => {
      ws.on("message", (data) => {
        const req = JSON.parse(data.toString());
        switch (req.type) {
          case "reaction_add":
            expect(req.d).toEqual({ message_id: 77, emoji: "👍" });
            ws.send(JSON.stringify({
              type: "reaction.added",
              d: {
                channel: "sharkfin",
                channel_uuid: "uuid-sf",
                channel_type: "channel",
                message_id: 77,
                emoji: "👍",
                username: "alice",
                reactions: [{ emoji: "👍", count: 1, users: ["alice"] }],
              },
            }));
            ws.send(JSON.stringify({
              type: "reply",
              ref: req.ref,
              ok: true,
              d: {
                message_id: 77,
                channel: "sharkfin",
                channel_uuid: "uuid-sf",
                emoji: "👍",
                added: true,
                changed: true,
                reactions: [{ emoji: "👍", count: 1, users: ["alice"] }],
              },
            }));
            break;
          case "reaction_toggle":
            expect(req.d).toEqual({ message_id: 77, emoji: "👍" });
            ws.send(JSON.stringify({
              type: "reaction.removed",
              d: {
                channel: "sharkfin",
                channel_uuid: "uuid-sf",
                channel_type: "channel",
                message_id: 77,
                emoji: "👍",
                username: "alice",
                reactions: [],
              },
            }));
            ws.send(JSON.stringify({
              type: "reply",
              ref: req.ref,
              ok: true,
              d: {
                message_id: 77,
                channel: "sharkfin",
                emoji: "👍",
                added: false,
                changed: true,
                reactions: [],
              },
            }));
            break;
          case "reaction_list":
            expect(req.d).toEqual({ message_id: 77 });
            ws.send(JSON.stringify({
              type: "reply",
              ref: req.ref,
              ok: true,
              d: {
                message_id: 77,
                channel: "sharkfin",
                reactions: [{ emoji: "🚀", count: 2, users: ["alice", "bob"] }],
              },
            }));
            break;
          case "reaction_remove":
            expect(req.d).toEqual({ message_id: 77, emoji: "🚀" });
            ws.send(JSON.stringify({
              type: "reply",
              ref: req.ref,
              ok: true,
              d: {
                message_id: 77,
                channel: "sharkfin",
                emoji: "🚀",
                added: false,
                changed: true,
                reactions: [{ emoji: "🚀", count: 1, users: ["bob"] }],
              },
            }));
            break;
          case "history":
            ws.send(JSON.stringify({
              type: "reply",
              ref: req.ref,
              ok: true,
              d: {
                messages: [
                  {
                    id: 77,
                    from: "bob",
                    body: "hello",
                    sent_at: "2026-12-12T00:00:00Z",
                    reactions: [{ emoji: "🚀", count: 1, users: ["bob"] }],
                  },
                ],
              },
            }));
            break;
        }
      });
    });

    client = new SharkfinClient(url, { WebSocket: (await import("ws")).WebSocket as unknown as typeof globalThis.WebSocket });
    await client.connect();

    const addedEvents: unknown[] = [];
    const removedEvents: unknown[] = [];
    client.on("reaction.added", (ev) => addedEvents.push(ev));
    client.on("reaction.removed", (ev) => removedEvents.push(ev));

    const addRes = await client.addReaction(77, "👍");
    expect(addRes.messageId).toBe(77);
    expect(addRes.added).toBe(true);
    expect(addRes.reactions).toEqual([{ emoji: "👍", count: 1, users: ["alice"] }]);
    expect(addedEvents).toEqual([
      {
        channel: "sharkfin",
        channelUuid: "uuid-sf",
        channelType: "channel",
        messageId: 77,
        emoji: "👍",
        username: "alice",
        reactions: [{ emoji: "👍", count: 1, users: ["alice"] }],
      },
    ]);

    const toggleRes = await client.toggleReaction(77, "👍");
    expect(toggleRes.added).toBe(false);
    expect(removedEvents).toHaveLength(1);

    const listed = await client.listReactions(77);
    expect(listed).toEqual([{ emoji: "🚀", count: 2, users: ["alice", "bob"] }]);

    const rmRes = await client.removeReaction(77, "🚀");
    expect(rmRes.added).toBe(false);
    expect(rmRes.reactions).toEqual([{ emoji: "🚀", count: 1, users: ["bob"] }]);

    const msgs = await client.history("sharkfin");
    expect(msgs[0].reactions).toEqual([{ emoji: "🚀", count: 1, users: ["bob"] }]);
  });
});

describe("null list fields from older daemons (#sharkfin#4072)", () => {
  for (const [name, call] of [
    ["users", (c: SharkfinClient) => c.users()],
    ["channels", (c: SharkfinClient) => c.channels()],
    ["history", (c: SharkfinClient) => c.history("general", { after: 1 })],
    ["unreadMessages", (c: SharkfinClient) => c.unreadMessages()],
    ["unreadCounts", (c: SharkfinClient) => c.unreadCounts()],
    ["dmList", (c: SharkfinClient) => c.dmList()],
    ["mentionGroups", (c: SharkfinClient) => c.listMentionGroups()],
  ] as const) {
    for (const [label, reply] of [
      ["null", { users: null, channels: null, messages: null, counts: null, dms: null, groups: null }],
      ["missing", {}],
    ] as const) {
      it(`${name} returns [] when the field is ${label}`, async () => {
        const url = await startServer((ws) => {
          void readReqAndReply(ws, reply);
        });
        client = new SharkfinClient(url, { WebSocket: (await import("ws")).WebSocket as unknown as typeof globalThis.WebSocket });
        await client.connect();
        await expect(call(client)).resolves.toEqual([]);
      });
    }
  }
});
