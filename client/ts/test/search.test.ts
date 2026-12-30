// SPDX-License-Identifier: Apache-2.0
import { SearchMessagesResponseSchema, fromWireJson, toWireJson } from "@workfort/proto";
import { describe, expect, it, vi } from "vitest";
import { SharkfinClient } from "../src/index.js";

function answering(body: unknown) {
  const fetch = vi.fn(async (_url: string, _init?: RequestInit) => new Response(JSON.stringify(body)));
  return { client: new SharkfinClient("ws://host/ws", { fetch: fetch as unknown as typeof globalThis.fetch }), fetch };
}

describe("searchMessages", () => {
  it("reads a page, its int64 fields as numbers", async () => {
    const body = {
      results: [
        {
          message: { id: "4821", seq: "17", channel: "general", channel_type: "channel", from: "bob", from_type: "user", body: "Deploy <b>today</b>", sent_at: "2026-12-01T09:00:00Z" },
          channel_uuid: "u-1",
          channel_display_name: "General",
          snippet: "Deploy <b>today</b>",
        },
      ],
      next_cursor: "n",
    };
    // Fails when the body isn't exactly what the contract defines.
    expect(toWireJson(SearchMessagesResponseSchema, fromWireJson(SearchMessagesResponseSchema, body))).toEqual(body);
    const { client, fetch } = answering(body);
    const page = await client.searchMessages("deploy & today", {
      channel: "general", from: "bob", after: new Date("2026-12-01T08:00:00Z"), before: "2026-12-02T00:00:00Z", limit: 10, cursor: "a+b",
    });
    expect(fetch.mock.calls[0]![0]).toBe(
      "http://host/api/v1/messages/search?q=deploy+%26+today&channel=general&from=bob&after=2026-12-01T08%3A00%3A00.000Z&before=2026-12-02T00%3A00%3A00Z&limit=10&cursor=a%2Bb",
    );
    expect(page).toMatchObject({
      nextCursor: "n",
      results: [{ channelUuid: "u-1", channelDisplayName: "General", snippet: "Deploy <b>today</b>", message: { id: 4821, seq: 17, channel: "general", from: "bob" } }],
    });
  });

  it("reads an empty page, with or without the list", async () => {
    for (const body of [{ results: [] }, {}]) {
      const { client, fetch } = answering(body);
      expect(await client.searchMessages("x")).toEqual({ results: [] });
      expect(fetch.mock.calls[0]![0]).toBe("http://host/api/v1/messages/search?q=x");
    }
  });
});
