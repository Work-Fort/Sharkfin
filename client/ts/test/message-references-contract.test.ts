// SPDX-License-Identifier: Apache-2.0
// Proto's contract vectors for message references. The npm package doesn't carry them, so this reads the server's copy.
import { ListMessageReferencesResponseSchema, fromWireJson, toWireJson } from "@workfort/proto";
import { readFileSync } from "node:fs";
import { describe, expect, it, vi } from "vitest";
import { SharkfinClient } from "../src/index.js";

const vectors: {
  requests: { id: string; target: string; body: { channel: string; seq: string; limit?: number; order?: "asc" | "desc"; cursor?: string } }[];
  responses: { id: string; body: any }[];
} = JSON.parse(readFileSync(new URL("../../../pkg/daemon/testdata/sharkfin_message_references.json", import.meta.url), "utf8"));

function answering(body: unknown) {
  const fetch = vi.fn(async (_url: string) => new Response(JSON.stringify(body)));
  return { client: new SharkfinClient("ws://host/ws", { fetch: fetch as unknown as typeof globalThis.fetch }), fetch };
}

describe("message references contract", () => {
  // A number in JavaScript can't hold the largest seq.
  it.each(vectors.requests.filter((r) => Number.isSafeInteger(Number(r.body.seq))))("sends the request $id", async ({ target, body }) => {
    const { client, fetch } = answering({});
    await client.listMessageReferences(body.channel, Number(body.seq), { limit: body.limit, order: body.order, cursor: body.cursor });
    const sent = new URL(fetch.mock.calls[0]![0]);
    const want = new URL(target, "http://host");
    expect(sent.pathname).toBe(want.pathname);
    // Defaults are left out.
    const query = Object.fromEntries([...want.searchParams].filter(([k, v]) => v !== "" && !(k === "limit" && v === "0")));
    expect(Object.fromEntries(sent.searchParams)).toEqual(query);
  });

  it.each(vectors.responses)("reads the response $id", async ({ body }) => {
    expect(toWireJson(ListMessageReferencesResponseSchema, fromWireJson(ListMessageReferencesResponseSchema, body))).toEqual(body);
    const page = await answering(body).client.listMessageReferences("general", 12);
    expect(page).toMatchObject({ targetChannelUuid: body.target_channel_uuid, targetChannel: body.target_channel, targetSeq: Number(body.target_seq) });
    expect(page.nextCursor).toBe(body.next_cursor);
    const want = body.references ?? [];
    expect(page.references.map((r) => [r.message.id, r.message.seq, r.message.channel, r.message.body, r.channelUuid, r.channelDisplayName])).toEqual(
      want.map((r: any) => [Number(r.message.id), Number(r.message.seq), r.message.channel, r.message.body, r.channel_uuid, r.channel_display_name]),
    );
  });
});
