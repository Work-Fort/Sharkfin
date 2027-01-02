// Avatars and statuses: what the client sends, and how it reads the answers.
import { describe, expect, it } from "vitest";
import { SharkfinClient } from "../src/index.js";

function clientWith(answer: unknown, status = 200) {
  const calls: { url: string; init: RequestInit }[] = [];
  const fetch = (async (url: string, init: RequestInit) => {
    calls.push({ url, init });
    return new Response(status === 204 ? null : JSON.stringify(answer), { status });
  }) as typeof globalThis.fetch;
  const client = new SharkfinClient("ws://chat.test/ws", { baseUrl: "http://chat.test", fetch });
  return { client, calls };
}

describe("avatar", () => {
  it("is uploaded as the only part of a form, and removed", async () => {
    const put = clientWith({ avatar_ref: "av 1" });
    const avatar = await put.client.setMyAvatar(new Blob(["x"], { type: "image/png" }));
    expect(avatar).toEqual({ avatarRef: "av 1", avatarUrl: "http://chat.test/api/v1/avatars/av%201" });
    expect(put.calls[0]!.url).toBe("http://chat.test/api/v1/me/avatar");
    expect(put.calls[0]!.init.method).toBe("PUT");
    expect([...(put.calls[0]!.init.body as FormData).keys()]).toEqual(["file"]);

    const remove = clientWith(null, 204);
    await remove.client.removeMyAvatar();
    expect(remove.calls[0]!.init.method).toBe("DELETE");
  });
});

describe("status", () => {
  it("is sent without what is not set, and read with the address of a custom emoji", async () => {
    const { client, calls } = clientWith({
      status: { text: "Busy", custom_emoji_id: "cm_1", expires_at: "2026-03-11T14:00:00Z" },
      appear_offline: true,
    });
    const mine = await client.setMyStatus({ text: "Busy", customEmojiId: "cm_1", expiresAt: new Date("2026-03-11T14:00:00Z") });
    expect(JSON.parse(calls[0]!.init.body as string)).toEqual({
      text: "Busy",
      custom_emoji_id: "cm_1",
      expires_at: "2026-03-11T14:00:00.000Z",
    });
    expect(mine).toEqual({
      status: {
        text: "Busy",
        customEmojiId: "cm_1",
        customEmojiUrl: "http://chat.test/api/v1/custom-media/cm_1/content",
        customEmojiStillUrl: "http://chat.test/api/v1/custom-media/cm_1/still",
        expiresAt: "2026-03-11T14:00:00Z",
      },
      appearOffline: true,
    });
    await client.setMyStatus({ appearOffline: false });
    expect(JSON.parse(calls[1]!.init.body as string)).toEqual({ appear_offline: false });
  });

  it("is absent once cleared, which says nothing about appearing offline", async () => {
    const { client, calls } = clientWith({ appear_offline: true });
    expect(await client.clearMyStatus()).toEqual({ appearOffline: true });
    expect(calls[0]!.init).toMatchObject({ method: "DELETE" });
    expect(calls[0]!.init.body).toBeUndefined();
  });
});
