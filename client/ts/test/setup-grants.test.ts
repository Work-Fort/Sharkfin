// SPDX-License-Identifier: Apache-2.0
import {
  BulkRevokeSetupGrantsRequestSchema,
  BulkRevokeSetupGrantsResponseSchema,
  DisableSetupGrantsRequestSchema,
  EnableSetupGrantsRequestSchema,
  EnableSetupGrantsResponseSchema,
  ListSetupGrantRulesResponseSchema,
  ListSetupGrantsResponseSchema,
  RevokeSetupGrantRequestSchema,
  RevokeSetupGrantResponseSchema,
  fromWireJson,
  toWireJson,
} from "@workfort/proto";
import { describe, expect, it, vi } from "vitest";
import { SharkfinClient } from "../src/index.js";

const OP = "sharkfin:provisioning:channel_create";
const AT = "2026-12-30T12:00:00Z";
const BASE = "/api/v1/policy/setup-grants";

function answering(body: unknown, status = 200) {
  const fetch = vi.fn(async (_url: string, _init?: RequestInit) => new Response(JSON.stringify(body), { status }));
  const client = new SharkfinClient("ws://host/ws", { fetch: fetch as unknown as typeof globalThis.fetch });
  return { client, sent: () => JSON.parse(fetch.mock.calls[0]![1]!.body as string), url: () => fetch.mock.calls[0]![0] };
}

/** Fails when the body isn't exactly what the contract defines. */
function checked(schema: Parameters<typeof fromWireJson>[0], body: any) {
  expect(toWireJson(schema, fromWireJson(schema, body))).toEqual(body);
  return body;
}

const wireRule = {
  service_principal: "service-flow",
  operation: OP,
  state: "SETUP_GRANT_RULE_STATE_ENABLED",
  cutoff: { directory_epoch: "e", opt_in_after_seq: "0", cutoff_digest: "d" },
  revision: "3",
  updated_by: { id: "1", username: "root", kind: "user" },
  updated_at: AT,
  active_grant_count: 2,
};
const rule = { servicePrincipal: "service-flow", operation: OP, state: "enabled", optInAfterSeq: 0, revision: 3, updatedBy: "root", updatedAt: AT, activeGrantCount: 2 };
const wireGrant = { service_principal: "service-flow", operation: OP, team_id: "t1", state: "SETUP_GRANT_STATE_ACTIVE", rule_revision: "3", issued_at: AT };
const grant = { servicePrincipal: "service-flow", operation: OP, teamId: "t1", state: "active", issuedAt: AT };

describe("setup grants", () => {
  it("lists rules", async () => {
    const { updated_by: _, ...rest } = wireRule;
    const suspended = { ...rest, state: "SETUP_GRANT_RULE_STATE_SUSPENDED", suspension_reason: "SETUP_GRANT_SUSPENSION_REASON_HISTORY_MISMATCH" };
    const { client, url } = answering(checked(ListSetupGrantRulesResponseSchema, { rules: [wireRule, suspended], operations: [OP], revision: "3" }));
    const { updatedBy: __, ...bare } = rule;
    expect(await client.setupGrantRules()).toEqual({
      rules: [rule, { ...bare, state: "suspended", suspensionReason: "history_mismatch" }],
      operations: [OP],
      revision: 3,
    });
    expect(url()).toContain(`${BASE}/rules`);
  });

  it("takes a state it doesn't know as unknown", async () => {
    const { client } = answering({ rules: [{ ...wireRule, state: "SETUP_GRANT_RULE_STATE_LATER" }] });
    expect((await client.setupGrantRules()).rules[0]!.state).toBe("unknown");
  });

  it("enables and disables", async () => {
    const change = { idempotencyKey: "k", servicePrincipal: "service-flow", operations: [OP], note: "why" };
    const wire = { idempotency_key: "k", service_principal: "service-flow", operations: [OP], note: "why" };
    const answer = checked(EnableSetupGrantsResponseSchema, { rules: [wireRule], revision: "3" });
    const on = answering(answer);
    expect(await on.client.enableSetupGrants(change, 0)).toEqual({ rules: [rule], revision: 3 });
    expect(checked(EnableSetupGrantsRequestSchema, on.sent())).toEqual({ ...wire, base_revision: "0" });
    expect(on.url()).toContain(`${BASE}/rules/enable`);
    const off = answering(answer);
    await off.client.disableSetupGrants(change);
    expect(checked(DisableSetupGrantsRequestSchema, off.sent())).toEqual(wire);
    expect(off.url()).toContain(`${BASE}/rules/disable`);
  });

  it("rejects when the rules changed", async () => {
    const { client } = answering({ code: "PROVISIONING_ERROR_CODE_POLICY_REVISION_STALE", message: "m" }, 409);
    await expect(client.enableSetupGrants({ idempotencyKey: "k", servicePrincipal: "s", operations: [OP] }, 1)).rejects.toMatchObject({ status: 409 });
  });

  it("lists grants", async () => {
    const { client, url } = answering(checked(ListSetupGrantsResponseSchema, { grants: [wireGrant], next_page_token: "p2" }));
    expect(await client.setupGrants({ teamId: "t1", includeRevoked: true, limit: 5 })).toEqual({ grants: [grant], nextPageToken: "p2" });
    expect(url()).toContain(`${BASE}/grants?team_id=t1&include_revoked=true&limit=5`);
  });

  it("revokes one or many", async () => {
    const revoked = { ...wireGrant, state: "SETUP_GRANT_STATE_REVOKED", revoked_at: AT, revoked_by: { username: "root" } };
    const one = answering(checked(RevokeSetupGrantResponseSchema, { grant: revoked }));
    expect(await one.client.revokeSetupGrant("service-flow", OP, "t1")).toEqual({ ...grant, state: "revoked", revokedAt: AT, revokedBy: "root" });
    checked(RevokeSetupGrantRequestSchema, one.sent());
    const some = answering(checked(BulkRevokeSetupGrantsResponseSchema, { revoked_count: 2 }));
    expect(await some.client.bulkRevokeSetupGrants("service-flow", [OP], ["t1", "t2"])).toBe(2);
    expect(checked(BulkRevokeSetupGrantsRequestSchema, some.sent())).toEqual({ service_principal: "service-flow", operations: [OP], team_ids: ["t1", "t2"] });
    const all = answering({});
    expect(await all.client.bulkRevokeSetupGrants("service-flow", [OP], "all")).toBe(0);
    expect(all.sent().all_teams).toBe(true);
  });
});
