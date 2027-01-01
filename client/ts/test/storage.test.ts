// SPDX-License-Identifier: Apache-2.0
import {
  ExecuteAttachmentPruneRequestSchema,
  GetAttachmentRetentionPolicyResponseSchema,
  ListAttachmentStorageResponseSchema,
  PreviewAttachmentPruneRequestSchema,
  PreviewAttachmentPruneResponseSchema,
  UpdateAttachmentRetentionPolicyRequestSchema,
  fromWireJson,
  toWireJson,
} from "@workfort/proto";
import { describe, expect, it, vi } from "vitest";
import { SharkfinClient, attachmentStorageErrorCode, type AttachmentStorageScope } from "../src/index.js";

const UUID = "11111111-1111-4111-8111-111111111111";
const CHANNEL: AttachmentStorageScope = { kind: "channel", channelUuid: UUID };
const WIRE_CHANNEL = { kind: "ATTACHMENT_STORAGE_SCOPE_KIND_CHANNEL", channel_uuid: UUID };

function answering(body: unknown, status = 200) {
  const fetch = vi.fn(async (_url: string, _init?: RequestInit) => new Response(JSON.stringify(body), { status }));
  const client = new SharkfinClient("ws://host/ws", { fetch: fetch as unknown as typeof globalThis.fetch });
  const sent = () => JSON.parse(fetch.mock.calls[0]![1]!.body as string);
  return { client, fetch, sent, url: () => fetch.mock.calls[0]![0] };
}

/** Fails when the body isn't exactly what the contract defines. */
function checked(schema: Parameters<typeof fromWireJson>[0], body: any) {
  expect(toWireJson(schema, fromWireJson(schema, body))).toEqual(body);
  return body;
}

describe("attachment storage", () => {
  it("lists channels with their kinds", async () => {
    const at = { oldest_attached_at: "2026-01-01T00:00:00Z", newest_attached_at: "2026-06-01T00:00:00Z" };
    const { client, url } = answering(
      checked(ListAttachmentStorageResponseSchema, {
        channels: [
          {
            channel_uuid: UUID,
            channel: "general",
            channel_type: "channel",
            attachment_count: "4",
            live_bytes: "0",
            ...at,
            media_kinds: [{ media_kind: "ATTACHMENT_MEDIA_KIND_ARCHIVE", attachment_count: "4", live_bytes: "0", ...at }],
            can_prune: true,
            effective_retention: {
              mode: "ATTACHMENT_RETENTION_MODE_TTL",
              ttl_seconds: "86400",
              source: "ATTACHMENT_STORAGE_SCOPE_KIND_CHANNEL",
            },
          },
        ],
        next_page_token: "n",
        total_attachment_count: "9",
        total_live_bytes: "0",
        total_media_kinds: [{ media_kind: "ATTACHMENT_MEDIA_KIND_VIDEO", attachment_count: "9", live_bytes: "0", ...at }],
        can_prune_fort: true,
        fort_effective_retention: { mode: "ATTACHMENT_RETENTION_MODE_DISABLED", source: "ATTACHMENT_STORAGE_SCOPE_KIND_FORT" },
      }),
    );
    const times = { oldestAttachedAt: at.oldest_attached_at, newestAttachedAt: at.newest_attached_at };
    expect(await client.attachmentStorage({ mediaKinds: ["archive", "video"], pageSize: 5, pageToken: "p" })).toEqual({
      channels: [
        {
          channelUuid: UUID,
          channel: "general",
          channelType: "channel",
          attachmentCount: 4,
          liveBytes: 0,
          ...times,
          mediaKinds: [{ mediaKind: "archive", attachmentCount: 4, liveBytes: 0, ...times }],
          canPrune: true,
          effectiveRetention: { mode: "ttl", ttlSeconds: 86400, source: "channel" },
        },
      ],
      nextPageToken: "n",
      totalAttachmentCount: 9,
      totalLiveBytes: 0,
      totalMediaKinds: [{ mediaKind: "video", attachmentCount: 9, liveBytes: 0, ...times }],
      canPruneFort: true,
      fortEffectiveRetention: { mode: "disabled", source: "fort" },
    });
    expect(url()).toBe(
      "http://host/api/v1/storage/attachments?media_kinds=ATTACHMENT_MEDIA_KIND_ARCHIVE&media_kinds=ATTACHMENT_MEDIA_KIND_VIDEO&page_size=5&page_token=p",
    );
  });

  it("grants and claims nothing when an older server sends no totals", async () => {
    const { client } = answering({});
    expect(await client.attachmentStorage()).toEqual({ channels: [], totalAttachmentCount: 0, totalMediaKinds: [], canPruneFort: false });
  });

  it("tells unknown and withheld sizes from zero", async () => {
    const { client, url } = answering({
      fort_totals: { live_bytes: "5", estimated_reclaimable_bytes: "0" },
      visible_live_bytes: "3",
      buckets: [{ kind: "channel", id: UUID, name: "general", live_bytes: "3" }],
    });
    expect(await client.storageUsage({ pageSize: 2 })).toEqual({
      incomplete: false,
      fortTotals: { liveBytes: 5, estimatedReclaimableBytes: 0 },
      visibleLiveBytes: 3,
      buckets: [{ kind: "channel", id: UUID, name: "general", liveBytes: 3 }],
    });
    expect(url()).toBe("http://host/v1/storage/usage?page_size=2");
  });

  it("previews with an explicit scope, and keeps a missing estimate missing", async () => {
    const filter = { older_than: "2026-06-01T00:00:00Z", min_size_bytes: "10", media_kinds: ["ATTACHMENT_MEDIA_KIND_VIDEO"] };
    const answer = checked(PreviewAttachmentPruneResponseSchema, {
      scope: WIRE_CHANNEL,
      filter,
      matching_count: "2",
      excluded_count: "1",
      limited: true,
      preview_token: "t",
      expires_at: "2026-12-29T07:00:00Z",
    });
    const { client, sent } = answering(answer);
    const asked = { olderThan: filter.older_than, minSizeBytes: 10, mediaKinds: ["video" as const] };
    const preview = await client.previewAttachmentPrune(CHANNEL, asked);
    expect(preview).toEqual({
      scope: CHANNEL,
      filter: asked,
      matchingCount: 2,
      excludedCount: 1,
      limited: true,
      previewToken: "t",
      expiresAt: "2026-12-29T07:00:00Z",
    });
    expect(sent()).toEqual({ scope: WIRE_CHANNEL, filter });
    checked(PreviewAttachmentPruneRequestSchema, sent());

    const zero = answering({ scope: { kind: "ATTACHMENT_STORAGE_SCOPE_KIND_FORT" }, estimated_reclaimable_bytes: "0" });
    expect((await zero.client.previewAttachmentPrune({ kind: "fort" })).estimatedReclaimableBytes).toBe(0);
    expect(zero.sent()).toEqual({ scope: { kind: "ATTACHMENT_STORAGE_SCOPE_KIND_FORT" } });
  });

  it("executes with a confirmation and the caller's key", async () => {
    const { client, sent } = answering({ removed_count: "2", removed_at: "2026-12-29T06:00:00Z" });
    expect(await client.pruneAttachments("t", "key")).toEqual({ removedCount: 2, removedAt: "2026-12-29T06:00:00Z" });
    expect(sent()).toEqual({ preview_token: "t", confirm: true, idempotency_key: "key" });
    checked(ExecuteAttachmentPruneRequestSchema, sent());
  });

  it("says why a call was refused", async () => {
    const { client } = answering({ code: "ATTACHMENT_STORAGE_ERROR_CODE_PREVIEW_STALE", message: "gone" }, 409);
    const err = await client.pruneAttachments("t", "key").catch((e: unknown) => e);
    expect(attachmentStorageErrorCode(err)).toBe("PREVIEW_STALE");
    expect(attachmentStorageErrorCode(new Error("x"))).toBeUndefined();
  });

  it("reads and writes retention with its revisions", async () => {
    const answer = checked(GetAttachmentRetentionPolicyResponseSchema, {
      policy: { scope: WIRE_CHANNEL, mode: "ATTACHMENT_RETENTION_MODE_INHERIT", revision: "0" },
      effective: { mode: "ATTACHMENT_RETENTION_MODE_TTL", ttl_seconds: "86400", source: "ATTACHMENT_STORAGE_SCOPE_KIND_FORT" },
      fort_policy: {
        scope: { kind: "ATTACHMENT_STORAGE_SCOPE_KIND_FORT" },
        mode: "ATTACHMENT_RETENTION_MODE_TTL",
        ttl_seconds: "86400",
        revision: "3",
      },
    });
    const read = answering(answer);
    expect(await read.client.attachmentRetention(CHANNEL)).toEqual({
      policy: { mode: "inherit", revision: 0 },
      effective: { mode: "ttl", ttlSeconds: 86400, source: "fort" },
      fortPolicy: { mode: "ttl", ttlSeconds: 86400, revision: 3 },
    });
    expect(read.url()).toBe(
      `http://host/api/v1/admin/storage/retention?scope_kind=ATTACHMENT_STORAGE_SCOPE_KIND_CHANNEL&channel_uuid=${UUID}`,
    );

    const inherit = answering(answer);
    await inherit.client.setAttachmentRetention(CHANNEL, { mode: "inherit", expectedRevision: 0, expectedFortRevision: 0 });
    // Both revisions are sent, also when 0.
    expect(inherit.sent()).toEqual({
      scope: WIRE_CHANNEL,
      mode: "ATTACHMENT_RETENTION_MODE_INHERIT",
      expected_revision: "0",
      expected_fort_revision: "0",
    });
    checked(UpdateAttachmentRetentionPolicyRequestSchema, inherit.sent());

    const ttl = answering(answer);
    await ttl.client.setAttachmentRetention({ kind: "fort" }, { mode: "ttl", ttlSeconds: 60, expectedRevision: 2 });
    checked(UpdateAttachmentRetentionPolicyRequestSchema, ttl.sent());
    expect(ttl.sent()).toMatchObject({ ttl_seconds: "60", expected_revision: "2" });
  });

  it("doesn't take an unknown mode for a known one", async () => {
    const { client } = answering({ policy: { mode: "ATTACHMENT_RETENTION_MODE_FUTURE", revision: "1" }, effective: {} });
    expect((await client.attachmentRetention({ kind: "fort" })).policy.mode).toBe("unspecified");
  });
});

describe("removed attachments", () => {
  it("keep their place, and never a URL", async () => {
    const file = { content_type: "image/png", size_bytes: 1 };
    const { client } = answering({
      id: 1,
      channel: "dev",
      attachments: [
        { id: "a1", filename: "a.png", ...file, inline: true, url: "/media/a1" },
        {
          id: "a2",
          filename: "b.png",
          ...file,
          inline: true,
          url: "/media/a2",
          url_expires_at: "2026-12-29T07:00:00Z",
          removal: { removed_at: "2026-12-29T06:00:00Z", reason: "ATTACHMENT_REMOVAL_REASON_PRUNE" },
        },
        { id: "a3", filename: "c.png", ...file, inline: false, removal: {} },
      ],
    });
    const [a1, a2, a3] = (await client.getMessageBySeq("dev", 1)).attachments!;
    expect(a1!.url).toBe("http://host/media/a1");
    expect(a1!.removal).toBeUndefined();
    expect(a2).toEqual({
      id: "a2",
      filename: "b.png",
      contentType: "image/png",
      sizeBytes: 1,
      inline: false,
      removal: { removedAt: "2026-12-29T06:00:00Z", reason: "prune" },
    });
    expect(a3!.removal).toEqual({ reason: "unspecified" });
  });
});
