// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, afterEach } from "vitest";
import { WebSocketServer, type WebSocket as WSType } from "ws";
import { SharkfinClient } from "../src/client.js";
import type { AnswerResult, ChecklistUpdate } from "../src/types.js";

let wss: WebSocketServer;
let client: SharkfinClient;

function startServer(handler: (ws: WSType) => void): Promise<string> {
  return new Promise((resolve) => {
    wss = new WebSocketServer({ port: 0 }, () => {
      resolve(`ws://localhost:${(wss.address() as { port: number }).port}`);
    });
    wss.on("connection", handler);
  });
}

afterEach(async () => {
  client?.close();
  await new Promise<void>((r) => wss?.close(() => r()));
});

const wireResponse = {
  message_id: 5,
  responder: "kazw",
  choices: ["B"],
  reply_message_id: 6,
  reply_seq: 4,
  responded_at: "2026-12-16T13:00:00Z",
};
const camelResponse = {
  messageId: 5,
  responder: "kazw",
  choices: ["B"],
  replyMessageId: 6,
  replySeq: 4,
  respondedAt: "2026-12-16T13:00:00Z",
};

describe("questions (a2ui)", () => {
  it("asks, answers, hydrates history and emits a2ui.responded", async () => {
    const url = await startServer((ws) => {
      ws.on("message", (data) => {
        const req = JSON.parse(data.toString());
        const reply = (d: unknown) => ws.send(JSON.stringify({ type: "reply", ref: req.ref, ok: true, d }));
        switch (req.type) {
          case "ask":
            expect(req.d).toEqual({
              channel: "design",
              question: "Where?",
              options: [{ id: "A", label: "Here" }, { label: "There" }],
              multi: false,
              other: true,
              for: ["kazw"],
              attachment_ids: [],
            });
            reply({ id: 5, seq: 3, channel: "design", body: "@kazw Where?", prompt: { kind: "question" } });
            break;
          case "a2ui_respond":
            expect(req.d).toEqual({ channel: "design", seq: 3, choices: ["B"] });
            ws.send(JSON.stringify({
              type: "a2ui.responded",
              d: { channel: "design", channel_type: "channel", message_id: 5, seq: 3, response: wireResponse },
            }));
            reply({ message_id: 5, seq: 3, channel: "design", summary: "B - There", response: wireResponse });
            break;
          case "history":
            reply({
              messages: [{ id: 5, seq: 3, from: "asker", body: "q", sent_at: "x", prompt_responses: [wireResponse] }],
            });
            break;
        }
      });
    });
    client = new SharkfinClient(url, { WebSocket: (await import("ws")).WebSocket as unknown as typeof globalThis.WebSocket });
    await client.connect();
    const events: AnswerResult[] = [];
    client.on("a2ui.responded", (ev) => events.push(ev as AnswerResult));

    const asked = await client.ask("design", "Where?", {
      options: [{ id: "A", label: "Here" }, { label: "There" }],
      other: true,
      for: ["kazw"],
    });
    expect(asked.seq).toBe(3);

    const answered = await client.a2uiRespond({ channel: "design", seq: 3 }, { choices: ["B"] });
    expect(answered.summary).toBe("B - There");
    expect(answered.response).toEqual(camelResponse);
    expect(events).toHaveLength(1);
    expect(events[0].messageId).toBe(5);
    expect(events[0].response).toEqual(camelResponse);

    const msgs = await client.history("design");
    expect(msgs[0].promptResponses).toEqual([camelResponse]);
  });
});

describe("questions with media", () => {
  it("sends prompt media, option media and the other label", async () => {
    let got: unknown;
    const url = await startServer((ws) => {
      ws.on("message", (data) => {
        const req = JSON.parse(data.toString());
        if (req.type !== "ask") return;
        got = req.d;
        ws.send(JSON.stringify({
          type: "reply", ref: req.ref, ok: true,
          d: { id: 5, seq: 3, channel: "design", body: "Review", prompt: { kind: "question", other_label: "Notes", media: "att_v" } },
        }));
      });
    });
    client = new SharkfinClient(url, { WebSocket: (await import("ws")).WebSocket as unknown as typeof globalThis.WebSocket });
    await client.connect();
    const asked = await client.ask("design", "Review", {
      options: [{ id: "A", label: "Approve", media: "att_o" }],
      other: true,
      otherLabel: "Notes",
      media: "att_v",
      attachmentIds: ["att_v", "att_o"],
    });
    expect(got).toEqual({
      channel: "design",
      question: "Review",
      options: [{ id: "A", label: "Approve", media: "att_o" }],
      multi: false,
      other: true,
      for: [],
      attachment_ids: ["att_v", "att_o"],
      media: "att_v",
      other_label: "Notes",
    });
    expect(asked.prompt.otherLabel).toBe("Notes");
    expect(asked.prompt.media).toBe("att_v");
  });
});

describe("checklists (a2ui)", () => {
  it("asks a checklist, toggles items, hydrates state and emits a2ui.checklist_updated", async () => {
    const wireState = [{ item_id: "A", checked: true, checked_by: "kazw", checked_at: "2026-12-19T10:00:00Z" }];
    const camelState = [{ itemId: "A", checked: true, checkedBy: "kazw", checkedAt: "2026-12-19T10:00:00Z" }];
    const url = await startServer((ws) => {
      ws.on("message", (data) => {
        const req = JSON.parse(data.toString());
        const reply = (d: unknown) => ws.send(JSON.stringify({ type: "reply", ref: req.ref, ok: true, d }));
        switch (req.type) {
          case "ask":
            expect(req.d.checklist).toBe(true);
            expect(req.d.multi).toBe(false);
            reply({ id: 7, seq: 2, channel: "design", body: "Steps", prompt: { kind: "checklist", mode: "checklist" } });
            break;
          case "a2ui_checklist_toggle":
            expect(req.d).toEqual({ channel: "design", seq: 2, item_id: "A", checked: true });
            ws.send(JSON.stringify({
              type: "a2ui.checklist_updated",
              d: {
                channel: "design", channel_type: "channel", message_id: 7, seq: 2, item_id: "A", checked: true,
                by: "kazw", done: 1, total: 2, completed: false, checklist_state: wireState,
              },
            }));
            reply({
              message_id: 7, seq: 2, channel: "design", item_id: "A", checked: true, changed: true,
              done: 1, total: 2, completed: false, checklist_state: wireState, reply_id: 8, reply_seq: 3,
            });
            break;
          case "history":
            reply({ messages: [{ id: 7, seq: 2, from: "asker", body: "Steps", sent_at: "x", checklist_state: wireState }] });
            break;
        }
      });
    });
    client = new SharkfinClient(url, { WebSocket: (await import("ws")).WebSocket as unknown as typeof globalThis.WebSocket });
    await client.connect();
    const events: ChecklistUpdate[] = [];
    client.on("a2ui.checklist_updated", (ev) => events.push(ev as ChecklistUpdate));

    const asked = await client.ask("design", "Steps", { options: [{ label: "One" }, { label: "Two" }], checklist: true });
    expect(asked.prompt.kind).toBe("checklist");

    const res = await client.a2uiChecklistToggle({ channel: "design", seq: 2 }, "A", true);
    expect(res.done).toBe(1);
    expect(res.replySeq).toBe(3);
    expect(res.checklistState).toEqual(camelState);
    expect(events).toHaveLength(1);
    expect(events[0].by).toBe("kazw");
    expect(events[0].checklistState).toEqual(camelState);

    const hist = await client.history("design");
    expect(hist[0].checklistState).toEqual(camelState);
  });
});
