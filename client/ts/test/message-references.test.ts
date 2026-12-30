// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it, vi } from "vitest";
import { SharkfinClient } from "../src/index.js";

function answering(body: unknown, status = 200) {
  const fetch = vi.fn(async (_url: string, _init?: RequestInit) => new Response(typeof body === "string" ? body : JSON.stringify(body), { status }));
  return { client: new SharkfinClient("ws://host/ws", { fetch: fetch as unknown as typeof globalThis.fetch }), fetch };
}

describe("listMessageReferences", () => {
  it("reads a page, its int64 fields as numbers", async () => {
    const { client, fetch } = answering({
      target_channel_uuid: "u-1",
      target_channel: "general",
      target_seq: "12",
      references: [
        {
          message: { id: "4821", seq: "17", channel: "random", channel_type: "channel", from: "bob", body: "See #general#12", sent_at: "2026-12-01T09:00:00Z" },
          channel_uuid: "u-2",
          channel_display_name: "Random",
        },
        { message: { id: "4822", seq: "18", channel: "random", channel_type: "channel", from: "bob", body: "#general/12", sent_at: "2026-12-01T09:00:01Z" }, channel_uuid: "u-2" },
      ],
      next_cursor: "n",
    });
    const page = await client.listMessageReferences("general", 12);
    expect(fetch.mock.calls[0]![0]).toBe("http://host/api/v1/channels/general/messages/12/references");
    expect(page).toMatchObject({
      targetChannelUuid: "u-1",
      targetChannel: "general",
      targetSeq: 12,
      references: [
        { channelUuid: "u-2", channelDisplayName: "Random", message: { id: 4821, seq: 17, channel: "random", body: "See #general#12" } },
        { channelUuid: "u-2", message: { id: 4822, seq: 18 } },
      ],
      nextCursor: "n",
    });
    expect(page.references[1]).not.toHaveProperty("channelDisplayName");
  });

  it("sends the options and escapes the channel", async () => {
    const { client, fetch } = answering({});
    await client.listMessageReferences("a/b c", 3, { limit: 20, order: "desc", cursor: "a+b" });
    expect(fetch.mock.calls[0]![0]).toBe("http://host/api/v1/channels/a%2Fb%20c/messages/3/references?limit=20&order=desc&cursor=a%2Bb");
  });

  it("reads a page without references", async () => {
    const { client } = answering({ target_channel_uuid: "u-1", target_channel: "general", target_seq: "12" });
    expect(await client.listMessageReferences("general", 12)).toEqual({
      targetChannelUuid: "u-1", targetChannel: "general", targetSeq: 12, references: [],
    });
  });

  it("throws the status of a refusal", async () => {
    const { client } = answering("message not found", 404);
    await expect(client.listMessageReferences("general", 12)).rejects.toMatchObject({ status: 404 });
  });
});
