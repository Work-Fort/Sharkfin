// SPDX-License-Identifier: Apache-2.0
// Proto's contract vectors for the order of sub-channels. The npm package doesn't carry them, so
// fixtures/sharkfin_sidebar_order.json is a copy of contract-tests/ in Proto v0.165.0;
// pkg/daemon/sidebar_order_vectors_test.go fails when it differs from the version in go.mod.
import { GetSidebarOrderResponseSchema, SetSidebarOrderRequestSchema, fromWireJson, toWireJson } from "@workfort/proto";
import { readFileSync } from "node:fs";
import { describe, expect, it, vi } from "vitest";
import { SharkfinClient } from "../src/index.js";

const vectors: any = JSON.parse(readFileSync(new URL("./fixtures/sharkfin_sidebar_order.json", import.meta.url), "utf8"));

function setup(status: number, body?: unknown) {
  const fetch = vi.fn(
    async (_url: string, _init?: RequestInit) =>
      new Response(status === 200 ? JSON.stringify(body) : "refused", { status }),
  );
  return { fetch, client: new SharkfinClient("http://host", { fetch: fetch as unknown as typeof globalThis.fetch }) };
}

const order = (o: any) => ({
  parentUuid: o.parent_channel_uuid,
  childUuids: o.child_channel_uuids ?? [],
  sortedCount: o.sorted_count ?? 0,
  revision: Number(o.revision ?? 0),
});

describe("sidebar order contract vectors", () => {
  it.each(vectors.responses as any[])("reads $id", async ({ body }) => {
    expect(toWireJson(GetSidebarOrderResponseSchema, fromWireJson(GetSidebarOrderResponseSchema, body))).toEqual(body);
    const { fetch, client } = setup(200, body);
    expect(await client.sidebarOrder()).toEqual((body.parents ?? []).map(order));
    expect(fetch.mock.calls[0]![0]).toBe("http://host/api/v1/me/sidebar-order");
  });

  it.each(vectors.requests as any[])("writes $id", async ({ body, expected_revision, children }) => {
    const { fetch, client } = setup(200, { parent_channel_uuid: "p", revision: "1" });
    await client.setSidebarOrder("p", children, Number(expected_revision));
    const [url, init] = fetch.mock.calls[0]!;
    expect(url).toBe("http://host/api/v1/me/sidebar-order/p");
    expect(init!.method).toBe("PUT");
    const sent = JSON.parse(init!.body as string);
    expect(sent).toEqual(body);
    expect(toWireJson(SetSidebarOrderRequestSchema, fromWireJson(SetSidebarOrderRequestSchema, sent))).toEqual(body);
  });

  it.each(vectors.scenarios as any[])("follows $id", async ({ steps }) => {
    for (const step of steps) {
      const { client } = setup(step.status, step.put ? step.order : { parents: step.parents });
      if (!step.put) {
        expect(await client.sidebarOrder()).toEqual(step.parents.map(order));
        continue;
      }
      const { child_channel_uuids: children = [], expected_revision: revision } = step.put.body;
      const saved = client.setSidebarOrder(step.put.parent, children, Number(revision));
      if (step.status === 200) expect(await saved).toEqual(order(step.order));
      else await expect(saved).rejects.toMatchObject({ status: step.status });
    }
  });
});
