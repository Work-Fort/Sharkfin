// SPDX-License-Identifier: Apache-2.0
// Proto's contract vectors for channel wakes. The npm package doesn't carry them, so
// fixtures/sharkfin_channel_wake_v1.json is a copy of contract-tests/ in Proto v0.165.0;
// pkg/daemon/channel_wakes_vectors_test.go fails when it differs from the version in go.mod.
import {
  ListWakeAgentsResponseSchema,
  ListWakeChannelsResponseSchema,
  WakeAgentSchema,
  WakeChannelSchema,
  fromWireJson,
  toWireJson,
} from "@workfort/proto";
import { readFileSync } from "node:fs";
import { describe, expect, it, vi } from "vitest";
import { SharkfinClient } from "../src/index.js";

interface Step {
  method: string;
  path: string;
  status: number;
  body?: any;
}
const vectors: { opt_in_scenarios: { id: string; steps: Step[] }[] } = JSON.parse(
  readFileSync(new URL("./fixtures/sharkfin_channel_wake_v1.json", import.meta.url), "utf8"),
);

/** Makes the client call that sends the step's request. */
function call(client: SharkfinClient, step: Step): Promise<unknown> {
  const url = new URL(step.path, "http://host");
  const parts = url.pathname.split("/").slice(3).map(decodeURIComponent);
  const limit = url.searchParams.get("limit");
  const opts = { ...(limit ? { limit: Number(limit) } : {}), cursor: url.searchParams.get("cursor") ?? undefined };
  if (parts[0] === "me") {
    if (step.method === "GET") return client.listWakeChannels(opts);
    return step.method === "PUT" ? client.addWakeChannel(parts[2]!) : client.removeWakeChannel(parts[2]!);
  }
  if (step.method === "GET") return client.listWakeAgents(parts[1]!, opts);
  return step.method === "PUT" ? client.addWakeAgent(parts[1]!, parts[3]!) : client.removeWakeAgent(parts[1]!, parts[3]!);
}

function expected(step: Step): unknown {
  const channel = (c: any) => ({ channelUuid: c.channel_uuid, channel: c.channel, archived: c.archived ?? false, createdAt: c.created_at });
  const agent = (a: any) => ({ identityId: a.identity_id, username: a.username, eligible: a.eligible ?? false, createdAt: a.created_at });
  const next = step.body?.next_cursor ? { nextCursor: step.body.next_cursor } : {};
  const mine = step.path.startsWith("/api/v1/me/");
  if (step.method === "DELETE") return undefined;
  if (step.method === "PUT") return mine ? channel(step.body) : agent(step.body);
  return mine ? { channels: (step.body.channels ?? []).map(channel), ...next } : { agents: (step.body.agents ?? []).map(agent), ...next };
}

describe("channel wake contract vectors", () => {
  it("has scenarios", () => expect(vectors.opt_in_scenarios.length).toBeGreaterThan(20));

  it.each(vectors.opt_in_scenarios)("$id", async ({ steps }) => {
    for (const step of steps) {
      const fetch = vi.fn(
        async (_url: string, _init?: RequestInit) =>
          new Response(step.body && step.status !== 204 ? JSON.stringify(step.body) : null, { status: step.status }),
      );
      const client = new SharkfinClient("http://host", { fetch: fetch as unknown as typeof globalThis.fetch });
      if (step.status >= 300) {
        await expect(call(client, step), step.path).rejects.toThrow();
      } else {
        if (step.body) {
          const mine = step.path.startsWith("/api/v1/me/");
          const list = step.method === "GET";
          const schema = mine
            ? list ? ListWakeChannelsResponseSchema : WakeChannelSchema
            : list ? ListWakeAgentsResponseSchema : WakeAgentSchema;
          expect(toWireJson(schema as any, fromWireJson(schema as any, step.body)), step.path).toEqual(step.body);
        }
        expect(await call(client, step), step.path).toEqual(expected(step));
      }
      const [url, init] = fetch.mock.calls[0]!;
      const sent = new URL(url);
      const want = new URL(step.path, "http://host");
      expect(init?.method ?? "GET").toBe(step.method);
      expect(sent.pathname).toBe(want.pathname);
    }
  });
});
