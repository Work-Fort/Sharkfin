// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, vi } from "vitest";
import { SharkfinClient } from "../src/client.js";
import { SharkfinError } from "../src/errors.js";

const wireHold = {
  hold_id: "hld_1",
  generation: 3,
  target: { kind: "worker", id: "wkr_wi_1" },
  state: "paused_unconfirmed",
  actor: { id: "usr_1", username: "kaz", kind: "user" },
  delegate: { username: "sharkfin", kind: "service" },
  created_at: "2026-12-23T09:00:00Z",
  vm: { status: "paused", updated_at: "2026-12-23T09:00:01Z", vm_hold_generation: 7 },
  later_field: { nested_key: 1 },
};

const hold = {
  holdId: "hld_1",
  generation: 3,
  target: { kind: "worker", id: "wkr_wi_1" },
  state: "paused_unconfirmed",
  reason: "",
  actor: { id: "usr_1", username: "kaz", kind: "user" },
  delegate: { username: "sharkfin", kind: "service" },
  createdAt: "2026-12-23T09:00:00Z",
  vm: { status: "paused", updatedAt: "2026-12-23T09:00:01Z", vmHoldGeneration: 7 },
};

function setup(status: number, body: unknown) {
  const text = typeof body === "string" ? body : JSON.stringify(body);
  const fetch = vi.fn(async (_url: string, _init?: RequestInit) => new Response(text, { status }));
  const client = new SharkfinClient("ws://host/ws", { fetch: fetch as unknown as typeof globalThis.fetch, token: "t" });
  return { client, fetch };
}

describe("agent holds", () => {
  it("reads the open hold of a target", async () => {
    const { client, fetch } = setup(200, { active: true, hold: wireHold });
    expect(await client.agentHold("worker:wkr_wi_1")).toMatchObject(hold);
    expect(fetch.mock.calls[0]![0]).toBe("http://host/api/v1/agent-holds?target=worker%3Awkr_wi_1");
  });

  it("returns undefined without an open hold", async () => {
    expect(await setup(200, { active: false }).client.agentHold("worker:w")).toBeUndefined();
  });

  it("tells a new hold from one that was already open", async () => {
    const { client, fetch } = setup(201, wireHold);
    const res = await client.holdAgent("worker:wkr_wi_1", "looping");
    expect(res.created).toBe(true);
    expect(res.hold).toMatchObject(hold);
    expect(JSON.parse(String(fetch.mock.calls[0]![1]!.body))).toEqual({ target: "worker:wkr_wi_1", reason: "looping" });
    expect((await setup(200, wireHold).client.holdAgent("worker:w", "")).created).toBe(false);
  });

  it("releases one generation", async () => {
    const { client, fetch } = setup(200, { ...wireHold, state: "released" });
    expect((await client.releaseAgent("hld_1", 3)).state).toBe("released");
    expect(fetch.mock.calls[0]![0]).toBe("http://host/api/v1/agent-holds/hld_1/release");
    expect(JSON.parse(String(fetch.mock.calls[0]![1]!.body))).toEqual({ generation: 3 });
  });

  it("hands over the current hold on a conflict", async () => {
    const { client } = setup(409, { code: "stale_generation", hold: { ...wireHold, generation: 4 } });
    const err = await client.releaseAgent("hld_1", 3).catch((e) => e);
    expect(err).toBeInstanceOf(SharkfinError);
    expect(err.status).toBe(409);
    expect(err.body.hold).toMatchObject({ ...hold, generation: 4 });
  });

  it("reports an error once, with the server's own words", async () => {
    const { client, fetch } = setup(502, "Flow could not be reached or did not answer.\n");
    const err = await client.holdAgent("worker:w", "").catch((e) => e);
    expect(err.status).toBe(502);
    expect(err.serverMessage).toBe("Flow could not be reached or did not answer.");
    expect(fetch).toHaveBeenCalledTimes(1);
  });

  it("emits hold.changed in the same shape", async () => {
    let onMessage: ((e: { data: string }) => void) | undefined;
    class FakeWS {
      addEventListener(type: string, fn: (e: never) => void) {
        if (type === "open") queueMicrotask(() => fn({} as never));
        if (type === "message") onMessage = fn as never;
      }
      removeEventListener() {}
      close() {}
    }
    const client = new SharkfinClient("ws://host/ws", { WebSocket: FakeWS as unknown as typeof WebSocket });
    await client.connect();
    const got = vi.fn();
    client.on("hold.changed", got);
    onMessage!({ data: JSON.stringify({ type: "hold.changed", d: wireHold }) });
    expect(got.mock.calls[0]![0]).toMatchObject(hold);
  });
});
