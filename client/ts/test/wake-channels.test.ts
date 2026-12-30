// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it, vi } from "vitest";
import { SharkfinClient } from "../src/client.js";

function setup(status: number, body?: unknown) {
  const fetch = vi.fn(async (_url: string, _init?: RequestInit) => new Response(body === undefined ? null : JSON.stringify(body), { status }));
  return { fetch, client: new SharkfinClient("http://host", { fetch: fetch as unknown as typeof globalThis.fetch }) };
}

describe("channel wakes", () => {
  it("lists the channels that wake the caller", async () => {
    const { fetch, client } = setup(200, {
      channels: [{ channel_uuid: "u", channel: "ops", created_at: "2026-12-30T08:00:00Z" }],
      next_cursor: "n",
    });
    expect(await client.listWakeChannels({ limit: 1, cursor: "a+b" })).toEqual({
      channels: [{ channelUuid: "u", channel: "ops", archived: false, createdAt: "2026-12-30T08:00:00Z" }],
      nextCursor: "n",
    });
    expect(fetch.mock.calls[0]![0]).toBe("http://host/api/v1/me/wake-channels?limit=1&cursor=a%2Bb");
  });

  it("lists agents, reading a missing eligible as false", async () => {
    const { fetch, client } = setup(200, {
      agents: [
        { identity_id: "a", username: "build", eligible: true, created_at: "2026-12-30T08:00:00Z" },
        { identity_id: "b", username: "old", created_at: "2026-12-30T08:01:00Z" },
      ],
    });
    const page = await client.listWakeAgents("ops");
    expect(page.agents.map((a) => a.eligible)).toEqual([true, false]);
    expect(page.nextCursor).toBeUndefined();
    expect(fetch.mock.calls[0]![0]).toBe("http://host/api/v1/channels/ops/wake-agents");
    expect(await setup(200, {}).client.listWakeAgents("ops")).toEqual({ agents: [] });
  });

  it("turns wakes on and off without a body", async () => {
    const on = setup(200, { identity_id: "a", username: "build", eligible: true, created_at: "2026-12-30T08:00:00Z" });
    expect((await on.client.addWakeAgent("ops", "a/b")).identityId).toBe("a");
    expect(on.fetch.mock.calls[0]![0]).toBe("http://host/api/v1/channels/ops/wake-agents/a%2Fb");
    expect(on.fetch.mock.calls[0]![1]).toMatchObject({ method: "PUT" });
    expect(on.fetch.mock.calls[0]![1]!.body).toBeUndefined();
    const self = setup(200, { channel_uuid: "u", channel: "ops", created_at: "2026-12-30T08:00:00Z" });
    expect((await self.client.addWakeChannel("ops")).channelUuid).toBe("u");
    const off = setup(204);
    await off.client.removeWakeAgent("ops", "build");
    await off.client.removeWakeChannel("u");
    expect(off.fetch.mock.calls.map(([url, init]) => [init!.method, url])).toEqual([
      ["DELETE", "http://host/api/v1/channels/ops/wake-agents/build"],
      ["DELETE", "http://host/api/v1/me/wake-channels/u"],
    ]);
  });
});
