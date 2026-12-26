// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect } from "vitest";
import { SharkfinClient } from "../src/client.js";

/** A client whose HTTP requests are answered from `replies`, in order. */
function clientWith(...replies: { status: number; body?: unknown }[]) {
  const calls: { method: string; url: string; body?: unknown }[] = [];
  const client = new SharkfinClient("ws://chat.test/ws", {
    fetch: (async (url: string, init?: RequestInit) => {
      calls.push({ method: init?.method ?? "GET", url, body: init?.body ? JSON.parse(String(init.body)) : undefined });
      const { status, body } = replies.shift()!;
      return new Response(body === undefined ? null : typeof body === "string" ? body : JSON.stringify(body), { status });
    }) as typeof fetch,
  });
  return { client, calls };
}

const wire = { token: "tok", url: "https://fort.example/s/tok", expires_at: "2027-01-01T00:00:00Z", created_at: "2026-12-24T00:00:00Z" };
const link = { token: "tok", url: "https://fort.example/s/tok", expiresAt: "2027-01-01T00:00:00Z", createdAt: "2026-12-24T00:00:00Z" };

describe("attachment share links", () => {
  it("reads the active link and whether the user may share", async () => {
    const { client, calls } = clientWith(
      { status: 200, body: { active: true, ...wire, can_share: false } },
      { status: 200, body: { active: false, can_share: true } },
    );
    expect(await client.getAttachmentShare("att_1")).toEqual({ canShare: false, link });
    expect(await client.getAttachmentShare("att_1")).toEqual({ canShare: true, link: null });
    expect(calls[0]).toEqual({ method: "GET", url: "http://chat.test/api/v1/attachments/att_1/share", body: undefined });
  });

  it("reads whether links can be made", async () => {
    const { client, calls } = clientWith({ status: 200, body: { configured: false, can_configure: true } });
    expect(await client.shareConfig()).toEqual({ configured: false, canConfigure: true });
    expect(calls[0]!.url).toBe("http://chat.test/api/v1/media/share-config");
  });

  it("reads an active link without an address", async () => {
    const { url: _, ...noURL } = wire;
    const { client } = clientWith({ status: 200, body: { active: true, ...noURL, can_share: true } });
    expect(await client.getAttachmentShare("att_1")).toEqual({ canShare: true, link: { ...link, url: "" } });
  });

  it("creates, replaces and revokes", async () => {
    const { client, calls } = clientWith({ status: 201, body: wire }, { status: 201, body: wire }, { status: 204 });
    expect(await client.createAttachmentShare("att_1", { ttlSeconds: 3600 })).toEqual({ created: true, link });
    await client.createAttachmentShare("att_1", { ttlSeconds: 300, replace: true });
    await client.revokeAttachmentShare("att_1");
    expect(calls.map((c) => [c.method, c.body])).toEqual([
      ["POST", { ttl_seconds: 3600 }],
      ["POST", { ttl_seconds: 300, replace: true }],
      ["DELETE", undefined],
    ]);
  });

  it("returns the link that is already there on a conflict, and throws the server's text otherwise", async () => {
    const { client } = clientWith(
      { status: 409, body: { error: "exists", active: true, ...wire } },
      { status: 403, body: "permission denied: share_media\n" },
    );
    expect(await client.createAttachmentShare("att_1", { ttlSeconds: 3600 })).toEqual({ created: false, link });
    await expect(client.createAttachmentShare("att_1", { ttlSeconds: 3600 })).rejects.toMatchObject({
      status: 403,
      serverMessage: expect.stringContaining("permission denied: share_media"),
    });
  });
});
