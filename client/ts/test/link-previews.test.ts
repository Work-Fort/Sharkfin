// SPDX-License-Identifier: Apache-2.0
import { afterEach, describe, expect, it, vi } from "vitest";
import { WebSocketServer } from "ws";
import { SharkfinClient, type BroadcastMessage, type MessageLinkPreviewsUpdated } from "../src/index.js";

const wire = {
  url: "https://jam.example/", site_name: "AI Game Jam", title: "Asmongold's $100,000 AI Game Jam", theme_color: "#0c0b19", card_type: "large",
  image_url: "/api/v1/messages/7/link-previews/0/image", image_width: 1200, image_height: 630, image_alt: "A cup",
  icon_url: "/api/v1/messages/7/link-previews/0/icon",
};
const preview = {
  url: "https://jam.example/", siteName: "AI Game Jam", title: "Asmongold's $100,000 AI Game Jam", themeColor: "#0c0b19", cardType: "large",
  imageUrl: "http://chat/api/v1/messages/7/link-previews/0/image", imageWidth: 1200, imageHeight: 630, imageAlt: "A cup",
  iconUrl: "http://chat/api/v1/messages/7/link-previews/0/icon",
};

let server: WebSocketServer | undefined;
afterEach(() => server?.close());

describe("link previews", () => {
  it("come with messages and with their event, on the server's own address", async () => {
    server = new WebSocketServer({ port: 0 });
    const message = { id: 7, seq: 3, channel: "general", channel_type: "channel", from: "ann", body: "x", sent_at: "2026-12-31T05:00:00Z" };
    server.on("connection", (ws) => {
      ws.on("message", (raw) => {
        const { ref } = JSON.parse(raw.toString());
        ws.send(JSON.stringify({ type: "message.new", d: { ...message, link_previews_pending: true } }));
        ws.send(JSON.stringify({
          type: "message.link_previews",
          d: { channel: "general", message_id: 7, seq: 3, link_previews: [wire], link_previews_pending: false, link_previews_removed: false },
        }));
        ws.send(JSON.stringify({
          type: "message.link_previews",
          d: { channel: "general", message_id: 7, seq: 3, link_previews: [], link_previews_pending: false, link_previews_removed: true },
        }));
        ws.send(JSON.stringify({ type: "history", ref, ok: true, d: { messages: [{ ...message, link_previews: [wire] }] } }));
      });
    });
    const { port } = server.address() as { port: number };
    const client = new SharkfinClient(`ws://127.0.0.1:${port}/ws`, { baseUrl: "http://chat", mediaBaseUrl: "http://media" });
    const updates: MessageLinkPreviewsUpdated[] = [];
    const messages: BroadcastMessage[] = [];
    client.on("message.link_previews", (u: MessageLinkPreviewsUpdated) => updates.push(u));
    client.on("message", (m: BroadcastMessage) => messages.push(m));
    await client.connect();
    const history = await client.history("general");
    client.close();

    expect(messages[0]).toMatchObject({ id: 7, linkPreviewsPending: true });
    expect(messages[0].linkPreviews).toBeUndefined();
    const update = { channel: "general", messageId: 7, seq: 3, linkPreviewsPending: false };
    expect(updates).toEqual([
      { ...update, linkPreviews: [preview], linkPreviewsRemoved: false },
      { ...update, linkPreviews: [], linkPreviewsRemoved: true },
    ]);
    expect(history[0].linkPreviews).toEqual([preview]);
  });

  it("are removed by message", async () => {
    const fetch = vi.fn(async () => new Response(null, { status: 204 }));
    const client = new SharkfinClient("ws://host/ws", { fetch: fetch as unknown as typeof globalThis.fetch });
    await expect(client.removeLinkPreviews(7)).resolves.toBeUndefined();
    expect(fetch).toHaveBeenCalledWith("http://host/api/v1/messages/7/link-previews", expect.objectContaining({ method: "DELETE" }));

    fetch.mockResolvedValueOnce(new Response("only the author of a message can remove its link previews\n", { status: 403 }));
    await expect(client.removeLinkPreviews(7)).rejects.toMatchObject({ status: 403 });
  });
});
