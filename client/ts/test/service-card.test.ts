// SPDX-License-Identifier: Apache-2.0
import { afterEach, describe, expect, it } from "vitest";
import { WebSocketServer } from "ws";
import { SharkfinClient, type BroadcastMessage, type ServiceCard } from "../src/index.js";

const wire = {
  layout: "full", tone: "info", title: "Ready", context_label: "Compute", ref_label: "wi_1", items_overflow_count: 7,
  actor: { username: "sam", display_name: "Sam", verb: "commented" },
  items: [{ label: "image", action_label: "See the log", url: "https://example.com/log" }],
  action: { label: "Open", url: "/runs/7" },
};
const card: ServiceCard = {
  layout: "full", tone: "info", title: "Ready", contextLabel: "Compute", refLabel: "wi_1", itemsOverflowCount: 7,
  actor: { username: "sam", displayName: "Sam", verb: "commented" },
  items: [{ label: "image", actionLabel: "See the log", url: "https://example.com/log" }],
  action: { label: "Open", url: "/runs/7" },
};

let server: WebSocketServer | undefined;
afterEach(() => server?.close());

describe("service cards", () => {
  it("are sent, and read from new messages and history", async () => {
    server = new WebSocketServer({ port: 0 });
    const message = { id: 7, seq: 3, channel: "general", channel_type: "channel", from: "svc", body: "x", sent_at: "2027-01-01T05:00:00Z" };
    const sent: any[] = [];
    server.on("connection", (ws) => {
      ws.on("message", (raw) => {
        const { type, ref, d } = JSON.parse(raw.toString());
        if (type === "send_message") {
          sent.push(d);
          ws.send(JSON.stringify({ type: "message.new", d: { ...message, service_card: d.service_card } }));
          ws.send(JSON.stringify({ type, ref, ok: true, d: { id: 7, seq: 3 } }));
        } else {
          ws.send(JSON.stringify({ type, ref, ok: true, d: { messages: [{ ...message, service_card: wire }, message] } }));
        }
      });
    });
    const { port } = server.address() as { port: number };
    const client = new SharkfinClient(`ws://127.0.0.1:${port}/ws`);
    const pushed: BroadcastMessage[] = [];
    client.on("message", (m: BroadcastMessage) => pushed.push(m));
    await client.connect();
    await client.sendMessage("general", "x", { serviceCard: card });
    const history = await client.history("general");
    client.close();

    expect(sent).toEqual([{ channel: "general", body: "x", service_card: wire }]);
    expect(pushed[0].serviceCard).toEqual(card);
    expect(history.map((m) => m.serviceCard)).toEqual([card, undefined]);
  });
});
