// SPDX-License-Identifier: Apache-2.0
import {
  EndLiveDesignRequestSchema,
  LiveDesignChangedSchema,
  LiveDesignErrorSchema,
  LiveDesignSessionSchema,
  PublishLiveDesignRevisionRequestSchema,
  ReportLiveDesignErrorRequestSchema,
  StartLiveDesignRequestSchema,
  fromWireJson,
  toWireJson,
} from "@workfort/proto";
import { afterEach, describe, expect, it, vi } from "vitest";
import { WebSocket, WebSocketServer } from "ws";
import { SharkfinClient } from "../src/index.js";

const wire = {
  id: "ld_1", channel_id: "u-1", channel: "design", owner_identity_id: "idn_1", owner: "cad-dev", owner_type: "agent", title: "Bracket",
  kind: "artifact", status: "live", revision: "4", message_id: "4201", started_at: "2026-12-31T05:00:00Z", updated_at: "2026-12-31T05:04:00Z",
  attachment_id: "att_3",
};
const session = {
  id: "ld_1", channelId: "u-1", channel: "design", ownerIdentityId: "idn_1", owner: "cad-dev", ownerType: "agent", title: "Bracket",
  kind: "artifact", status: "live", revision: 4, messageId: 4201, startedAt: "2026-12-31T05:00:00Z", updatedAt: "2026-12-31T05:04:00Z",
  attachmentId: "att_3",
};

function answering(body: unknown, status = 200) {
  const fetch = vi.fn(async (_url: string, _init?: RequestInit) =>
    new Response(typeof body === "string" ? body : JSON.stringify(body), { status }));
  const client = new SharkfinClient("ws://host/ws", { fetch: fetch as unknown as typeof globalThis.fetch });
  const asked = () => {
    const [url, init] = fetch.mock.calls.at(-1)!;
    return { url, method: init?.method ?? "GET", body: init?.body ? JSON.parse(init.body as string) : undefined };
  };
  return { client, asked };
}

let server: WebSocketServer | undefined;
afterEach(() => server?.close());

describe("live designs", () => {
  it("sends what the contract defines and reads int64 as numbers", async () => {
    expect(toWireJson(LiveDesignSessionSchema, fromWireJson(LiveDesignSessionSchema, wire))).toEqual(wire);
    const { client, asked } = answering(wire);
    const base = "http://host/api/v1/live-designs";

    expect(await client.startLiveDesign("design", { title: "Bracket", kind: "artifact", attachmentId: "att_3", messageBody: "First" })).toEqual(session);
    expect(asked()).toEqual({ url: base, method: "POST", body: { channel: "design", title: "Bracket", kind: "artifact", attachment_id: "att_3", message_body: "First" } });
    fromWireJson(StartLiveDesignRequestSchema, asked().body);

    expect(await client.getLiveDesign("ld_1")).toEqual(session);
    expect(asked()).toEqual({ url: `${base}/ld_1`, method: "GET", body: undefined });

    const writable = { ...wire, can_write: true };
    expect(toWireJson(LiveDesignSessionSchema, fromWireJson(LiveDesignSessionSchema, writable))).toEqual(writable);
    expect(await answering(writable).client.getLiveDesign("ld_1")).toEqual({ ...session, canWrite: true });

    await client.publishLiveDesign("ld_1", { revision: 4, attachmentId: "att_3" });
    expect(asked()).toEqual({ url: `${base}/ld_1`, method: "PATCH", body: { revision: 4, attachment_id: "att_3" } });
    fromWireJson(PublishLiveDesignRevisionRequestSchema, asked().body);

    await client.endLiveDesign("ld_1", { endedSnapshotAttachmentId: "att_9" });
    expect(asked()).toEqual({ url: `${base}/ld_1/end`, method: "POST", body: { ended_snapshot_attachment_id: "att_9" } });
    fromWireJson(EndLiveDesignRequestSchema, asked().body);
  });

  it("lists, with or without the list", async () => {
    const { client, asked } = answering({ sessions: [wire] });
    expect(await client.listLiveDesigns("a b")).toEqual([session]);
    expect(asked().url).toBe("http://host/api/v1/channels/a%20b/live-designs");
    expect(await answering({}).client.listLiveDesigns("design")).toEqual([]);
  });

  it("reports an error, and says whether the owner got it", async () => {
    const { client, asked } = answering({ recorded: true }, 202);
    expect(await client.reportLiveDesignError("ld_1", { revision: 3, code: "model_unreadable", message: "No faces" })).toBe(true);
    expect(asked()).toEqual({ url: "http://host/api/v1/live-designs/ld_1/errors", method: "POST", body: { revision: 3, code: "model_unreadable", message: "No faces" } });
    fromWireJson(ReportLiveDesignErrorRequestSchema, asked().body);
    expect(await answering({}, 202).client.reportLiveDesignError("ld_1", { revision: 3, code: "x" })).toBe(false);
  });

  it("rejects a stale revision", async () => {
    const { client } = answering("the revision must be higher than the current one", 409);
    await expect(client.publishLiveDesign("ld_1", { revision: 1 })).rejects.toThrow("must be higher");
  });

  it("emits the typed events", async () => {
    server = new WebSocketServer({ port: 0 });
    const error = { session_id: "ld_1", revision: "3", code: "model_unreadable", message: "No faces" };
    fromWireJson(LiveDesignChangedSchema, { session: wire });
    fromWireJson(LiveDesignErrorSchema, error);
    server.on("connection", (ws) => {
      ws.on("message", () => {
        ws.send(JSON.stringify({ type: "live_design.changed", d: { session: wire } }));
        ws.send(JSON.stringify({ type: "live_design.error", d: error }));
      });
    });
    const client = new SharkfinClient(`ws://127.0.0.1:${(server.address() as { port: number }).port}`, { WebSocket: WebSocket as never });
    const changed = new Promise((resolve) => client.on("live_design.changed", resolve));
    const failed = new Promise((resolve) => client.on("live_design.error", resolve));
    await client.connect();
    void client.ping().catch(() => {});
    expect(await changed).toEqual({ session });
    expect(await failed).toEqual({ sessionId: "ld_1", revision: 3, code: "model_unreadable", message: "No faces" });
    client.close();
  });
});
