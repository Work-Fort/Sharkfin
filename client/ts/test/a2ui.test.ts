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

describe("withdrawn questions", () => {
  it("emits a2ui.withdrawn, not a2ui.responded, and hydrates history", async () => {
    const wire = { message_id: 5, responder: "asker", choices: [], responded_at: "x", withdrawn: true, reason: "moved" };
    const want = { messageId: 5, responder: "asker", choices: [], respondedAt: "x", withdrawn: true, reason: "moved" };
    const url = await startServer((ws) => {
      ws.on("message", (data) => {
        const req = JSON.parse(data.toString());
        ws.send(JSON.stringify({ type: "a2ui.withdrawn", d: { channel: "design", message_id: 5, seq: 3, response: wire } }));
        ws.send(JSON.stringify({
          type: "reply", ref: req.ref, ok: true,
          d: { messages: [{ id: 5, seq: 3, from: "asker", body: "q", sent_at: "x", prompt_responses: [wire] }] },
        }));
      });
    });
    client = new SharkfinClient(url, { WebSocket: (await import("ws")).WebSocket as unknown as typeof globalThis.WebSocket });
    await client.connect();
    const events: AnswerResult[] = [];
    const answers: unknown[] = [];
    client.on("a2ui.withdrawn", (ev) => events.push(ev as AnswerResult));
    client.on("a2ui.responded", (ev) => answers.push(ev));
    const msgs = await client.history("design");
    expect(msgs[0].promptResponses).toEqual([want]);
    expect(events.map((e) => e.response)).toEqual([want]);
    expect(answers).toEqual([]);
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

describe("card updates", () => {
  it("emits card.updated with the card's wire names kept, and sends a2ui_card_update", async () => {
    const card = { surfaceId: "main", revision: 2, messages: [{ version: "1.0", createSurface: { dataModel: { snake_case_key: "v" } } }] };
    let got: unknown;
    const url = await startServer((ws) => {
      ws.on("message", (data) => {
        const req = JSON.parse(data.toString());
        if (req.type !== "a2ui_card_update") return;
        got = req.d;
        ws.send(JSON.stringify({
          type: "card.updated",
          d: { channel: "design", channel_type: "channel", message_id: 5, seq: 3, revision: 2, updated_at: "2026-12-20T10:00:00Z", closed: true, card },
        }));
        ws.send(JSON.stringify({
          type: "reply", ref: req.ref, ok: true,
          d: { message_id: 5, seq: 3, channel: "design", revision: 2, closed: true, updated_at: "2026-12-20T10:00:00Z" },
        }));
      });
    });
    client = new SharkfinClient(url, { WebSocket: (await import("ws")).WebSocket as unknown as typeof globalThis.WebSocket });
    await client.connect();
    const events: unknown[] = [];
    client.on("card.updated", (ev) => events.push(ev));

    const res = await client.cardUpdate({ channel: "design", seq: 3 }, [{ version: "1.0", deleteSurface: { surfaceId: "main" } }], 1);
    expect(got).toEqual({ channel: "design", seq: 3, a2ui: [{ version: "1.0", deleteSurface: { surfaceId: "main" } }], expected_revision: 1 });
    expect(res).toMatchObject({ messageId: 5, revision: 2, closed: true, updatedAt: "2026-12-20T10:00:00Z" });
    expect(events).toEqual([
      { messageId: 5, seq: 3, channel: "design", channelType: "channel", revision: 2, updatedAt: "2026-12-20T10:00:00Z", closed: true, card },
    ]);
  });

  it("reports a card error with only the revision, code, component and path (a2ui_card_error)", async () => {
    let got: unknown;
    const url = await startServer((ws) => {
      ws.on("message", (data) => {
        const req = JSON.parse(data.toString());
        if (req.type !== "a2ui_card_error") return;
        got = req.d;
        ws.send(JSON.stringify({ type: "reply", ref: req.ref, ok: true, d: {} }));
      });
    });
    client = new SharkfinClient(url, { WebSocket: (await import("ws")).WebSocket as unknown as typeof globalThis.WebSocket });
    await client.connect();
    await client.cardError({ channel: "design", seq: 3 }, { revision: 2, code: "VALIDATION_FAILED", componentId: "title", path: "/components/0/text", message: "typed text" } as never);
    expect(got).toEqual({ channel: "design", seq: 3, revision: 2, code: "VALIDATION_FAILED", component_id: "title", path: "/components/0/text" });
    await client.cardError({ channel: "design", seq: 3 }, { revision: 2, code: "EXPRESSION_ERROR" });
    expect(got).toEqual({ channel: "design", seq: 3, revision: 2, code: "EXPRESSION_ERROR" });
  });

  it("reads one revision of a card with its wire names kept", async () => {
    const card = { surfaceId: "main", revision: 1, messages: [{ createSurface: { data_model: {} } }] };
    let path = "";
    client = new SharkfinClient("ws://localhost:1", {
      baseUrl: "http://x",
      fetch: (async (u: string) => {
        path = u;
        return new Response(JSON.stringify({ message_id: 5, seq: 3, channel: "design", revision: 1, latest_revision: 2, card, created_at: "t" }), { status: 200 });
      }) as unknown as typeof fetch,
    });
    const v = await client.cardRevision({ channel: "design", seq: 3 }, 1);
    expect(path).toBe("http://x/api/v1/channels/design/messages/3/card-revisions/1");
    expect(v).toMatchObject({ messageId: 5, revision: 1, latestRevision: 2, createdAt: "t" });
    expect(v.card).toEqual(card);
  });
});

describe("sender metadata on card answers", () => {
  it("is sent only when given, on answers, ticks and card actions", async () => {
    const got: Array<{ type: string; sender: unknown }> = [];
    const url = await startServer((ws) => {
      ws.on("message", (data) => {
        const req = JSON.parse(data.toString());
        if (!req.type.startsWith("a2ui_")) return;
        got.push({ type: req.type, sender: req.d.sender_metadata });
        ws.send(JSON.stringify({ type: "reply", ref: req.ref, ok: true, d: { message_id: 5, seq: 3, channel: "design" } }));
      });
    });
    client = new SharkfinClient(url, { WebSocket: (await import("ws")).WebSocket as unknown as typeof globalThis.WebSocket });
    await client.connect();
    const target = { channel: "design", seq: 3 };
    const sender = { account: "claude-work", profile_revision: "13" };
    for (const senderMetadata of [undefined, sender]) {
      await client.a2uiRespond(target, { choices: ["A"], senderMetadata });
      await client.a2uiChecklistToggle(target, "A", true, { senderMetadata });
      await client.cardAction(target, { revision: 1, clickId: "c", action: { name: "approve" }, senderMetadata });
    }
    expect(got).toEqual([undefined, sender].flatMap((s) =>
      ["a2ui_respond", "a2ui_checklist_toggle", "a2ui_card_action"].map((type) => ({ type, sender: s }))));
  });
});

describe("decision cards", () => {
  const wireOutcome = { verb: "approved", detail: "Moved.", steps: [{ label: "Build", state: "current" }] };

  it("sends header, steps and notes, and emits a2ui.outcome_updated", async () => {
    const sent: any[] = [];
    let socket!: WSType;
    const url = await startServer((ws) => {
      socket = ws;
      ws.on("message", (data) => {
        const req = JSON.parse(data.toString());
        sent.push(req);
        const d = req.type === "ask" ? { id: 5, seq: 3, channel: "design", body: "", prompt: { kind: "question" } } : { message_id: 5, response: wireResponse };
        ws.send(JSON.stringify({ type: "reply", ref: req.ref, ok: true, d }));
      });
    });
    client = new SharkfinClient(url, { reconnect: false });
    await client.connect();
    await client.ask("design", "Right?", {
      options: [{ label: "Approve", allowNote: true }, { label: "Send back", requiresNote: true }],
      header: { title: "Work", icon: "workflow", actionLabel: "Open", actionUrl: "/flow/1" },
      steps: [{ label: "Build", state: "upcoming" }],
    });
    expect(sent[0].d).toMatchObject({
      options: [{ label: "Approve", allow_note: true }, { label: "Send back", requires_note: true }],
      header: { title: "Work", icon: "workflow", action_label: "Open", action_url: "/flow/1" },
      steps: [{ label: "Build", state: "upcoming" }],
    });
    const updated = new Promise<AnswerResult>((r) => client.on("a2ui.outcome_updated", r));
    socket.send(JSON.stringify({ type: "a2ui.outcome_updated", d: { message_id: 5, response: { ...wireResponse, id: 7, note: "Nice", outcome: wireOutcome } } }));
    expect((await updated).response).toMatchObject({ id: 7, note: "Nice", outcome: wireOutcome });
  });

  it("updates an outcome over HTTP", async () => {
    const calls: [string, unknown][] = [];
    await startServer(() => {});
    client = new SharkfinClient("ws://h/ws", {
      fetch: (async (u: string, init: RequestInit) => {
        calls.push([u, JSON.parse(String(init.body))]);
        return new Response(JSON.stringify({ message_id: 5, response: { ...wireResponse, outcome: wireOutcome } }));
      }) as unknown as typeof fetch,
    });
    const res = await client.updatePromptOutcome(5, { verb: "approved" }, { responseId: 7 });
    expect(calls).toEqual([["http://h/api/v1/messages/5/a2ui-outcome", { outcome: { verb: "approved" }, response_id: 7 }]]);
    expect(res.response.outcome).toEqual(wireOutcome);
  });
});
