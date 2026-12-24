// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, vi } from "vitest";
import { SharkfinClient } from "../src/index.js";

describe("messageStats", () => {
  it("asks for a range in a time zone and returns camelCase keys", async () => {
    const total = { count: 2, previous: 1 };
    const body = {
      days: 7,
      time_zone: "America/Edmonton",
      totals: { today: total, week: total, all_time: total },
      daily: [{ date: "2026-12-24", count: 2, total: 9 }],
      hourly: [0, 2],
      channels: [{ uuid: "u", name: "dev", count: 2 }],
      senders: { people: 1, agents: 1, services: 0 },
    };
    const fetch = vi.fn(async (_url: string, _init?: RequestInit) => new Response(JSON.stringify(body)));
    const client = new SharkfinClient("ws://host/ws", { fetch: fetch as unknown as typeof globalThis.fetch });
    const { time_zone, totals, ...same } = body;
    expect(await client.messageStats({ days: 7, timeZone: "America/Edmonton" })).toEqual({
      ...same,
      timeZone: time_zone,
      totals: { today: totals.today, week: totals.week, allTime: totals.all_time },
    });
    expect(fetch.mock.calls[0]![0]).toBe("http://host/api/v1/stats/messages?days=7&tz=America%2FEdmonton");
  });
});
