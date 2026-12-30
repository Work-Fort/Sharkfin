// SPDX-License-Identifier: Apache-2.0
import { afterEach, describe, expect, it, vi } from "vitest";
import { WebSocket, WebSocketServer } from "ws";
import {
  CallCardFunctionRequestSchema,
  CallCardFunctionResponseSchema,
  CardFunctionCalledSchema,
  RespondCardFunctionRequestSchema,
  fromWireJson,
} from "@workfort/proto";
import { CardFunctionError, SharkfinClient, SharkfinError } from "../src/index.js";
import type { AgentFunctionResponseMessage, CallAgentFunctionMessage, CardFunctionCall } from "../src/index.js";

type Frame = { type: string; ref?: string; d?: Record<string, unknown> };

const call: CallAgentFunctionMessage = {
  version: "1.0",
  callAgentFunction: {
    surfaceId: "main",
    functionCallId: "fc-1",
    callFunction: { "@call": "lookup_customer", catalogId: "https://agents.example.com/orders.json", args: { last_name: "Ada" } },
  },
};
const event = {
  call_id: "c1", message_id: 5, channel_uuid: "u", channel: "design", seq: 3, revision: 2,
  actor_username: "kazw", deadline_at: "2026-12-30T21:00:25Z", call,
};

let server: WebSocketServer | undefined;
let client: SharkfinClient | undefined;
afterEach(async () => {
  client?.close();
  for (const ws of server?.clients ?? []) ws.terminate();
  await new Promise((r) => (server ? server.close(r) : r(undefined)));
  server = client = undefined;
});

/** A server that records each request and answers it with what `answer` returns. */
async function connect(answer: (req: Frame) => { ok: boolean; d: unknown }, reconnect = false) {
  const got: Frame[] = [];
  server = new WebSocketServer({ port: 0 });
  server.on("connection", (ws) => {
    ws.on("message", (data) => {
      const req = JSON.parse(data.toString()) as Frame;
      got.push(req);
      ws.send(JSON.stringify({ type: "reply", ref: req.ref, ...answer(req) }));
    });
  });
  await new Promise((r) => server!.once("listening", r));
  const { port } = server.address() as { port: number };
  client = new SharkfinClient(`ws://127.0.0.1:${port}/ws`, {
    WebSocket: WebSocket as unknown as typeof globalThis.WebSocket,
    ...(reconnect ? { reconnect: () => 1 } : {}),
  });
  await client.connect();
  const push = (d: unknown) => server!.clients.forEach((ws) => ws.send(JSON.stringify({ type: "card.function_call", d })));
  return { client, got, push };
}

describe("card function calls", () => {
  it.each<[string, AgentFunctionResponseMessage]>([
    ["null", { version: "1.0", agentFunctionResponse: { functionCallId: "fc-1", value: null } }],
    ["an object", { version: "1.0", agentFunctionResponse: { functionCallId: "fc-1", value: { first_name: "Ada" } } }],
    ["an error", { version: "1.0", agentFunctionResponse: { functionCallId: "fc-1", error: { code: "TIMEOUT", message: "" } } }],
  ])("returns the agent's response as it is: %s", async (_name, response) => {
    const { client, got } = await connect(() => ({ ok: true, d: { call_id: "c1", response } }));
    expect(await client.cardFunctionCall({ channel: "design", seq: 3 }, { revision: 2, requestId: "r1", call })).toEqual({ callId: "c1", response });
    expect(got[0]).toMatchObject({ type: "card_function_call", d: { channel: "design", seq: 3, revision: 2, request_id: "r1", call } });
    expect(Object.keys(got[0].d!).sort()).toEqual(["call", "channel", "request_id", "revision", "seq"]);
    fromWireJson(CallCardFunctionRequestSchema, got[0].d as never);
    fromWireJson(CallCardFunctionResponseSchema, { call_id: "c1", response } as never);
  });

  it("tells a repeated request from a changed card", async () => {
    const bodies = [{ error: "still waiting", code: "call_pending" }, { error: "card changed", latest_revision: 3 }];
    const { client } = await connect(() => ({ ok: false, d: bodies.shift() }));
    const codes: unknown[] = [];
    for (let i = 0; i < 2; i++) {
      const err = await client.cardFunctionCall(5, { revision: 2, requestId: "r1", call }).catch((e) => e);
      expect(err).toBeInstanceOf(SharkfinError);
      codes.push((err as SharkfinError).body?.code);
    }
    expect(codes).toEqual(["call_pending", undefined]);
  });

  it("passes calls on as events, with the names in the A2UI message kept", async () => {
    const { client, push, got } = await connect(() => ({ ok: true, d: { registered: true } }));
    const next = new Promise<CardFunctionCall>((r) => client.on("card.function_call", r as never));
    await client.setCardFunctionHandler(true);
    expect(got[0]).toMatchObject({ type: "card_function_handler", d: { registered: true } });
    fromWireJson(CardFunctionCalledSchema, event as never);
    push(event);
    expect(await next).toEqual({
      callId: "c1", messageId: 5, channelUuid: "u", channel: "design", seq: 3, revision: 2,
      actorUsername: "kazw", deadlineAt: "2026-12-30T21:00:25Z", call,
    });
  });

  it("answers calls with what the handler returns, and hides unexpected errors", async () => {
    const { client, push, got } = await connect((r) => ({ ok: true, d: r.type === "card_function_respond" ? { accepted: true } : { registered: true } }));
    const results = [
      () => ({ first_name: "Ada" }),
      () => undefined,
      () => { throw new CardFunctionError("CUSTOMER_LOCKED", "Not now."); },
      () => { throw new Error("secret detail"); },
    ];
    const stop = await client.handleCardFunctions(() => results.shift()!());
    const responses = () => got.filter((f) => f.type === "card_function_respond").map((f) => f.d);
    for (let i = 1; i <= 4; i++) {
      push(event);
      await vi.waitFor(() => expect(responses()).toHaveLength(i));
    }
    const answer = (rest: object) => ({ call_id: "c1", response: { version: "1.0", agentFunctionResponse: { functionCallId: "fc-1", ...rest } } });
    expect(responses()).toEqual([
      answer({ value: { first_name: "Ada" } }),
      answer({ value: null }),
      answer({ error: { code: "CUSTOMER_LOCKED", message: "Not now." } }),
      answer({ error: { code: "FUNCTION_FAILED", message: "The function failed." } }),
    ]);
    for (const r of responses()) fromWireJson(RespondCardFunctionRequestSchema, r as never);
    await stop();
    expect(got.at(-1)).toMatchObject({ type: "card_function_handler", d: { registered: false } });
  });

  it("registers again after a reconnect", async () => {
    const { client, got } = await connect(() => ({ ok: true, d: { registered: true } }), true);
    await client.handleCardFunctions(() => null);
    for (const ws of server!.clients) ws.terminate();
    await vi.waitFor(() => expect(got.filter((f) => f.type === "card_function_handler" && f.d?.registered === true)).toHaveLength(2));
  });
});
