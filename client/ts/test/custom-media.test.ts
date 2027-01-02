// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect } from "vitest";
import { SharkfinClient } from "../src/client.js";
import { customMediaErrorCode } from "../src/index.js";
import type { CustomMediaUpdated, ReactionEvent } from "../src/index.js";

const wireAsset = {
  id: "cm_1",
  kind: "CUSTOM_MEDIA_KIND_EMOJI",
  scope: "CUSTOM_MEDIA_SCOPE_FORT",
  name: "party",
  alt_text: "Party parrot",
  animated: true,
  width: 128,
  height: 128,
  bytes: "20480",
  media_url: "/api/v1/custom-media/cm_1/content",
  still_url: "/api/v1/custom-media/cm_1/still",
  created_at: "2026-12-27T10:00:00Z",
};
const asset = {
  id: "cm_1",
  kind: "emoji",
  scope: "fort",
  name: "party",
  altText: "Party parrot",
  animated: true,
  width: 128,
  height: 128,
  bytes: 20480,
  mediaUrl: "http://chat.test/api/v1/custom-media/cm_1/content",
  stillUrl: "http://chat.test/api/v1/custom-media/cm_1/still",
  retired: false,
  createdAt: "2026-12-27T10:00:00Z",
};
const { scope: _s, bytes: _b, created_at: _c, ...wireRef } = wireAsset;
const { scope: _s2, bytes: _b2, createdAt: _c2, ...ref } = { ...asset, redacted: false };

function http(...replies: { status: number; body: unknown }[]) {
  const calls: { method: string; url: string; body?: unknown }[] = [];
  const client = new SharkfinClient("ws://chat.test/ws", {
    fetch: (async (url: string, init?: RequestInit) => {
      calls.push({ method: init?.method ?? "GET", url, body: init?.body });
      const { status, body } = replies.shift()!;
      return new Response(typeof body === "string" ? body : JSON.stringify(body), { status });
    }) as typeof fetch,
  });
  return { client, calls };
}

/** A client on a fake socket that answers each request with the next reply. */
async function socket(...replies: { ok: boolean; d: unknown }[]) {
  const sent: { type: string; d: any }[] = [];
  let ws!: FakeSocket;
  class FakeSocket extends EventTarget {
    readyState = 1;
    constructor() {
      super();
      ws = this;
      queueMicrotask(() => this.dispatchEvent(new Event("open")));
    }
    push(frame: unknown) {
      this.dispatchEvent(new MessageEvent("message", { data: JSON.stringify(frame) }));
    }
    send(data: string) {
      const { type, d, ref } = JSON.parse(data);
      sent.push({ type, d });
      const r = replies.shift()!;
      queueMicrotask(() => this.push({ type: r.ok ? "reply" : "error", ref, ok: r.ok, d: r.d }));
    }
    close() {}
  }
  const client = new SharkfinClient("ws://chat.test/ws", { WebSocket: FakeSocket as unknown as typeof WebSocket });
  await client.connect();
  return { client, sent, push: (f: unknown) => ws.push(f) };
}

describe("custom media catalog", () => {
  it("lists with filters", async () => {
    const { client, calls } = http({ status: 200, body: { assets: [wireAsset], next_cursor: "7" } }, { status: 200, body: {} });
    expect(await client.listCustomMedia({ kind: "emoji", q: "par", cursor: "9", limit: 5, includeRetired: true })).toEqual({
      assets: [asset],
      nextCursor: "7",
    });
    expect(calls[0]!.url).toBe(
      "http://chat.test/api/v1/custom-media?kind=CUSTOM_MEDIA_KIND_EMOJI&q=par&cursor=9&limit=5&include_retired=true",
    );
    expect(await client.listCustomMedia()).toEqual({ assets: [] });
  });

  it("uploads the text parts first and the file last", async () => {
    const { client, calls } = http({ status: 201, body: wireAsset });
    const file = new Blob(["webp"], { type: "" });
    expect(await client.uploadCustomMedia(file, { kind: "sticker", name: "party", altText: "Party parrot" })).toEqual(asset);
    const form = [...(calls[0]!.body as FormData).entries()];
    expect(calls[0]!.method).toBe("POST");
    expect(form.slice(0, -1)).toEqual([
      ["scope", "CUSTOM_MEDIA_SCOPE_FORT"],
      ["kind", "CUSTOM_MEDIA_KIND_STICKER"],
      ["name", "party"],
      ["alt_text", "Party parrot"],
    ]);
    expect(form.at(-1)![0]).toBe("file");
    expect((form.at(-1)![1] as File).type).toBe("image/webp");
  });

  it("lists and uploads for a team", async () => {
    const team = { ...wireAsset, scope: "CUSTOM_MEDIA_SCOPE_TEAM", team_id: "tm_1" };
    const { client, calls } = http({ body: { assets: [team] } }, { status: 201, body: team });
    const want = { ...asset, scope: "team", teamId: "tm_1" };
    expect(await client.listCustomMedia({ scope: "team", teamId: "tm_1", mine: true })).toEqual({ assets: [want] });
    expect(new URL(calls[0]!.url).search).toBe("?scope=CUSTOM_MEDIA_SCOPE_TEAM&team_id=tm_1&mine=true");
    expect(await client.uploadCustomMedia(new Blob(["webp"]), { kind: "emoji", name: "party", altText: "Party", teamId: "tm_1" })).toEqual(want);
    expect([...(calls[1]!.body as FormData).entries()].slice(0, 2)).toEqual([["scope", "CUSTOM_MEDIA_SCOPE_TEAM"], ["team_id", "tm_1"]]);
  });

  it("updates and retires", async () => {
    const { client, calls } = http(
      { status: 200, body: { ...wireAsset, name: "x2" } },
      { status: 200, body: { id: "cm_1", retired: true } },
    );
    expect((await client.updateCustomMedia("cm_1", { name: "x2" })).name).toBe("x2");
    await client.retireCustomMedia("cm_1");
    expect(calls.map((c) => [c.method, c.url, c.body])).toEqual([
      ["PATCH", "http://chat.test/api/v1/custom-media/cm_1", '{"name":"x2"}'],
      ["DELETE", "http://chat.test/api/v1/custom-media/cm_1", undefined],
    ]);
  });

  it("reads the audit list and the limits", async () => {
    const wireLimits = {
      emoji_max_bytes: "262144",
      emoji_max_dimension: 128,
      sticker_max_bytes: "2097152",
      sticker_max_dimension: 512,
      max_frames: 100,
      max_total_pixels: "16000000",
      max_assets: 1000,
    };
    const limits = {
      emojiMaxBytes: 262144,
      emojiMaxDimension: 128,
      stickerMaxBytes: 2097152,
      stickerMaxDimension: 512,
      maxFrames: 100,
      maxTotalPixels: 16000000,
      maxAssets: 1000,
    };
    const { client, calls } = http(
      {
        status: 200,
        body: { records: [{ asset: wireAsset, created_by: "mia", retired_by: "sam", retired_at: "2026-12-27T11:00:00Z" }] },
      },
      { status: 200, body: wireLimits },
      { status: 200, body: wireLimits },
    );
    expect(await client.listCustomMediaAudit({ limit: 1 })).toEqual({
      records: [{ asset, createdBy: "mia", retiredBy: "sam", retiredAt: "2026-12-27T11:00:00Z" }],
    });
    expect(await client.customMediaLimits()).toEqual(limits);
    expect(await client.setCustomMediaLimits(limits)).toEqual(limits);
    expect(JSON.parse(calls[2]!.body as string)).toEqual({ ...wireLimits, emoji_max_bytes: 262144, sticker_max_bytes: 2097152, max_total_pixels: 16000000 });
  });

  it("has the code of a refusal", async () => {
    const { client } = http(
      { status: 409, body: { code: "CUSTOM_MEDIA_ERROR_CODE_NAME_TAKEN", message: "the name is taken" } },
      { status: 503, body: "media is disabled" },
    );
    const err = await client.retireCustomMedia("cm_1").catch((e) => e);
    expect(err).toMatchObject({ status: 409, body: { message: "the name is taken" } });
    expect(customMediaErrorCode(err)).toBe("NAME_TAKEN");
    expect(customMediaErrorCode(await client.retireCustomMedia("cm_1").catch((e) => e))).toBeUndefined();
  });
});

describe("custom media in messages", () => {
  const spans = [{ start: 3, end: 10, asset_id: "cm_1", fallback_name: "party" }];

  it("sends spans and stickers", async () => {
    const { client, sent } = await socket(
      { ok: true, d: { id: 1, seq: 1, custom_emoji_spans: spans, custom_emojis: [wireRef] } },
      { ok: true, d: { id: 2, seq: 2, sticker: { ...wireRef, kind: "CUSTOM_MEDIA_KIND_STICKER" } } },
    );
    expect(await client.sendMessageResult("general", "Hi :party:", { customEmojiSpans: [{ start: 3, end: 10, assetId: "cm_1" }] })).toEqual({
      id: 1,
      seq: 1,
      customEmojiSpans: [{ start: 3, end: 10, assetId: "cm_1", fallbackName: "party" }],
      customEmojis: [ref],
    });
    expect((await client.sendMessageResult("general", ":party:", { stickerId: "cm_1" })).sticker).toEqual({ ...ref, kind: "sticker" });
    expect(sent.map((s) => s.d)).toEqual([
      { channel: "general", body: "Hi :party:", custom_emoji_spans: [{ start: 3, end: 10, asset_id: "cm_1" }] },
      { channel: "general", body: ":party:", sticker_id: "cm_1" },
    ]);
  });

  it("reads messages, also redacted ones", async () => {
    const hidden = { kind: "CUSTOM_MEDIA_KIND_EMOJI", redacted: true };
    const { client } = await socket({
      ok: true,
      d: {
        messages: [
          { id: 1, from: "a", body: "Hi :party:", custom_emoji_spans: spans, custom_emojis: [wireRef],
            reactions: [{ emoji: ":party:", count: 1, users: ["a"], custom_emoji_id: "cm_1", custom_emoji: wireRef }] },
          { id: 2, from: "a", body: ":emoji:", custom_emoji_spans: [{ end: 7 }], custom_emojis: [hidden] },
        ],
      },
    });
    const [m, r] = await client.history("general");
    expect(m!.customEmojis).toEqual([ref]);
    expect(m!.reactions).toEqual([{ emoji: ":party:", count: 1, users: ["a"], customEmojiId: "cm_1", customEmoji: ref }]);
    expect(r!.customEmojiSpans).toEqual([{ start: 0, end: 7, assetId: "", fallbackName: "" }]);
    expect(r!.customEmojis![0]).toMatchObject({ id: "", kind: "emoji", redacted: true });
    expect(r!.customEmojis![0]!.mediaUrl).toBeUndefined();
  });

  it("reacts with a custom emoji", async () => {
    const answer = { message_id: 1, channel: "general", emoji: ":party:", added: true, changed: true, custom_emoji_id: "cm_1", custom_emoji: wireRef,
      reactions: [{ emoji: ":party:", count: 1, users: ["a"], custom_emoji_id: "cm_1", custom_emoji: wireRef }] };
    const { client, sent, push } = await socket(
      { ok: true, d: answer },
      { ok: true, d: answer },
      { ok: false, d: { message: "retired", custom_media: { code: "CUSTOM_MEDIA_ERROR_CODE_ASSET_RETIRED", message: "retired" } } },
    );
    const res = await client.addReaction(1, { customEmojiId: "cm_1" });
    expect(res.customEmoji).toEqual(ref);
    expect(res.reactions[0]!.customEmojiId).toBe("cm_1");
    await client.removeReaction(1, "👍");
    const err = await client.toggleReaction({ channel: "general", seq: 4 }, { customEmojiId: "cm_1" }).catch((e) => e);
    expect(customMediaErrorCode(err)).toBe("ASSET_RETIRED");
    expect(sent.map((s) => s.d)).toEqual([
      { message_id: 1, custom_emoji_id: "cm_1" },
      { message_id: 1, emoji: "👍" },
      { channel: "general", seq: 4, custom_emoji_id: "cm_1" },
    ]);

    const events: unknown[] = [];
    client.on("reaction.added", (e: ReactionEvent) => events.push(e.reactions[0]!.customEmoji));
    client.on("custom_media.updated", (e: CustomMediaUpdated) => events.push(e));
    push({ type: "reaction.added", d: answer });
    push({ type: "custom_media.updated", d: { action: "created", asset: wireAsset } });
    expect(events).toEqual([ref, { action: "created", asset }]);
  });

  it("lists the reactions to several messages", async () => {
    const { client, calls } = http(
      { status: 200, body: { messages: [
        { message_id: 1, seq: 4, channel: "general", channel_uuid: "u-1",
          reactions: [{ emoji: ":party:", count: 1, users: ["a"], custom_emoji_id: "cm_1", custom_emoji: wireRef }] },
        { message_id: 2, seq: 5, channel: "general", channel_uuid: "u-1", reactions: [] },
      ] } },
      { status: 200, body: { messages: [] } },
      { status: 403, body: "permission denied: history" },
    );
    expect(await client.batchListReactions([1, 2, 3])).toEqual([
      { messageId: 1, seq: 4, channel: "general", channelUuid: "u-1",
        reactions: [{ emoji: ":party:", count: 1, users: ["a"], customEmojiId: "cm_1", customEmoji: ref }] },
      { messageId: 2, seq: 5, channel: "general", channelUuid: "u-1", reactions: [] },
    ]);
    expect(await client.batchListReactions([])).toEqual([]);
    await expect(client.batchListReactions([1])).rejects.toThrow("permission denied: history");
    expect(calls.map((c) => [c.method, c.url, c.body])).toEqual([
      ["POST", "http://chat.test/api/v1/messages/reactions/batch", '{"message_ids":[1,2,3]}'],
      ["POST", "http://chat.test/api/v1/messages/reactions/batch", '{"message_ids":[]}'],
      ["POST", "http://chat.test/api/v1/messages/reactions/batch", '{"message_ids":[1]}'],
    ]);
  });
});
