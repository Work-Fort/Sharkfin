// SPDX-License-Identifier: Apache-2.0
import { ListMyDecisionsResponseSchema, fromWireJson, toWireJson } from "@workfort/proto";
import { describe, expect, it, vi } from "vitest";
import { SharkfinClient } from "../src/index.js";

function answering(body: unknown) {
  const fetch = vi.fn(async (_url: string, _init?: RequestInit) => new Response(JSON.stringify(body)));
  return { client: new SharkfinClient("ws://host/ws", { fetch: fetch as unknown as typeof globalThis.fetch }), fetch };
}

describe("listMyDecisions", () => {
  it("reads a page, its int64 fields as numbers", async () => {
    const metadata = '{"a2ui_prompt":{"kind":"checklist","for":["alice"]}}';
    const body = {
      decisions: [
        {
          message: {
            id: "4821",
            seq: "17",
            channel: "general",
            from: "bot",
            body: "Ship it?",
            metadata,
            attachments: [{ id: "att_1", filename: "a.png", content_type: "image/png", size_bytes: "2048", inline: true, url: "https://files.example.com/a" }],
            checklist_state: [{ item_id: "A", checked: true, checked_by: "alice", checked_at: "2026-12-01T09:30:00Z" }],
            sent_at: "2026-12-01T09:00:00Z",
          },
          channel_uuid: "u-1",
          channel_display_name: "General",
        },
      ],
      open_count: 3,
      next_cursor: "n",
    };
    // Fails when the body isn't exactly what the contract defines.
    expect(toWireJson(ListMyDecisionsResponseSchema, fromWireJson(ListMyDecisionsResponseSchema, body))).toEqual(body);
    const { client, fetch } = answering(body);
    const page = await client.listMyDecisions({ limit: 20, cursor: "a+b", scope: "untargeted" });
    expect(fetch.mock.calls[0]![0]).toBe("http://host/api/v1/me/decisions?limit=20&cursor=a%2Bb&scope=untargeted");
    expect(page).toMatchObject({
      openCount: 3,
      nextCursor: "n",
      decisions: [
        {
          channelUuid: "u-1",
          channelDisplayName: "General",
          message: { id: 4821, seq: 17, channel: "general", metadata: JSON.parse(metadata), attachments: [{ id: "att_1", sizeBytes: 2048 }], checklistState: [{ itemId: "A", checked: true }] },
        },
      ],
    });
  });

  it("lists what the caller sent", async () => {
    const { client, fetch } = answering({ open_count: 2 });
    expect(await client.listMyDecisions({ scope: "sent" })).toEqual({ decisions: [], openCount: 2 });
    expect(fetch.mock.calls[0]![0]).toBe("http://host/api/v1/me/decisions?scope=sent");
  });

  it("asks for an order", async () => {
    const { client, fetch } = answering({});
    await client.listMyDecisions({ cursor: "n", scope: "sent", order: "desc" });
    expect(fetch.mock.calls[0]![0]).toBe("http://host/api/v1/me/decisions?cursor=n&scope=sent&order=desc");
  });

  it("reads an empty page", async () => {
    const { client, fetch } = answering({});
    expect(await client.listMyDecisions()).toEqual({ decisions: [], openCount: 0 });
    expect(fetch.mock.calls[0]![0]).toBe("http://host/api/v1/me/decisions");
  });
});

describe("a2uiWithdraw", () => {
  it("closes the card without an answer", async () => {
    const { client, fetch } = answering({});
    await client.a2uiWithdraw(9);
    const [url, init] = fetch.mock.calls[0]!;
    expect(url).toBe("http://host/api/v1/messages/9/a2ui-resolve");
    expect(init?.method).toBe("POST");
    expect(JSON.parse(String(init?.body))).toEqual({ withdrawn: true });
    await client.a2uiWithdraw(9, { reason: "Asked again" });
    expect(JSON.parse(String(fetch.mock.calls[1]![1]?.body))).toEqual({ withdrawn: true, summary: "Asked again" });
  });

  it("throws the status of a refusal", async () => {
    const fetch = vi.fn(async () => new Response("already answered", { status: 409 }));
    const client = new SharkfinClient("ws://host/ws", { fetch: fetch as unknown as typeof globalThis.fetch });
    await expect(client.a2uiWithdraw(9)).rejects.toMatchObject({ status: 409 });
  });
});
