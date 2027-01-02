// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, afterEach } from "vitest";
import { createServer, type Server } from "node:http";
import { WebSocketServer, type WebSocket as WSType } from "ws";
import { SharkfinClient, resolveUrl } from "../src/client.js";
import { SharkfinError } from "../src/errors.js";

let wss: WebSocketServer | undefined;
let httpServer: Server | undefined;
let client: SharkfinClient | undefined;

const WS = async () => (await import("ws")).WebSocket as unknown as typeof globalThis.WebSocket;

/** Start an HTTP server that also accepts WS upgrades on /ws. Returns the ws URL. */
function startServer(
  onWS: (ws: WSType) => void,
  onHTTP: (req: import("node:http").IncomingMessage, body: Buffer, res: import("node:http").ServerResponse) => void = (
    _req,
    _body,
    res,
  ) => {
    res.statusCode = 404;
    res.end();
  },
): Promise<{ wsUrl: string; httpBase: string }> {
  return new Promise((resolve) => {
    httpServer = createServer((req, res) => {
      const chunks: Buffer[] = [];
      req.on("data", (c: Buffer) => chunks.push(c));
      req.on("end", () => onHTTP(req, Buffer.concat(chunks), res));
    });
    wss = new WebSocketServer({ server: httpServer, path: "/ws" });
    wss.on("connection", onWS);
    httpServer.listen(0, () => {
      const port = (httpServer!.address() as { port: number }).port;
      resolve({ wsUrl: `ws://localhost:${port}/ws`, httpBase: `http://localhost:${port}` });
    });
  });
}

function replyTo(ws: WSType, handler: (req: { type: string; d?: any }) => unknown) {
  ws.on("message", (data) => {
    const req = JSON.parse(data.toString());
    ws.send(JSON.stringify({ type: "reply", ref: req.ref, ok: true, d: handler(req) }));
  });
}

afterEach(async () => {
  client?.close();
  client = undefined;
  wss?.close();
  wss = undefined;
  await new Promise<void>((r) => (httpServer ? httpServer.close(() => r()) : r()));
  httpServer = undefined;
});

const wireAttachment = {
  id: "a1",
  filename: "cat.png",
  content_type: "image/png",
  size_bytes: 1234,
  width: 640,
  height: 480,
  inline: true,
  url: "/media/a1?exp=1&disp=inline&sig=x",
  url_expires_at: "2026-12-14T10:15:00Z",
};

describe("resolveUrl", () => {
  it("joins root-relative paths onto the base, preserving prefixes", () => {
    expect(resolveUrl("http://h:16000", "/media/a1?sig=1")).toBe("http://h:16000/media/a1?sig=1");
    expect(resolveUrl("http://h/", "/media/a1")).toBe("http://h/media/a1");
    expect(resolveUrl("https://h/forts/x/api/sharkfin", "/media/a1")).toBe("https://h/forts/x/api/sharkfin/media/a1");
    expect(resolveUrl("http://h", "https://s3.example/k?sig=1")).toBe("https://s3.example/k?sig=1");
    expect(resolveUrl("http://h", "//cdn.example/x")).toBe("//cdn.example/x");
  });

  it("derives the HTTP base from the WebSocket URL unless overridden", () => {
    expect(new SharkfinClient("wss://h/forts/x/api/sharkfin/ws").baseUrl).toBe("https://h/forts/x/api/sharkfin");
    expect(new SharkfinClient("ws://localhost:16000/ws").resolveUrl("/media/a")).toBe("http://localhost:16000/media/a");
    expect(new SharkfinClient("ws://h/ws", { baseUrl: "http://other/" }).baseUrl).toBe("http://other");
  });
});

describe("attachments", () => {
  it("camel-cases and resolves attachments on history, unread and message.new", async () => {
    const { wsUrl, httpBase } = await startServer((ws) => {
      replyTo(ws, () => ({
        messages: [{ id: 1, from: "alice", body: "", sent_at: "2026-12-14T00:00:00Z", attachments: [wireAttachment] }, { id: 2, from: "bob", body: "x", sent_at: "2026-12-14T00:00:01Z" }],
      }));
      setTimeout(() => {
        ws.send(
          JSON.stringify({
            type: "message.new",
            d: { id: 3, channel: "general", channel_type: "channel", from: "alice", body: "", sent_at: "2026-12-14T00:00:02Z", attachments: [{ ...wireAttachment, url: "https://s3.example/a1?sig=1" }] },
          }),
        );
      }, 50);
    });
    client = new SharkfinClient(wsUrl, { WebSocket: await WS() });
    const pushed = new Promise<any>((resolve) => client!.on("message", resolve));
    await client.connect();

    for (const msgs of [await client.history("general"), await client.unreadMessages("general")]) {
      expect(msgs).toHaveLength(2);
      expect(msgs[1].attachments).toBeUndefined();
      expect(msgs[0].attachments).toEqual([
        {
          id: "a1",
          filename: "cat.png",
          contentType: "image/png",
          sizeBytes: 1234,
          width: 640,
          height: 480,
          inline: true,
          url: `${httpBase}/media/a1?exp=1&disp=inline&sig=x`,
          urlExpiresAt: "2026-12-14T10:15:00Z",
        },
      ]);
    }

    const msg = await pushed;
    expect(msg.attachments[0].contentType).toBe("image/png");
    expect(msg.attachments[0].url).toBe("https://s3.example/a1?sig=1"); // absolute left alone
  });

  it("sendMessage sends attachment_ids only when set", async () => {
    const seen: any[] = [];
    const { wsUrl } = await startServer((ws) => replyTo(ws, (req) => (seen.push(req.d), { id: seen.length })));
    client = new SharkfinClient(wsUrl, { WebSocket: await WS() });
    await client.connect();

    expect(await client.sendMessage("general", "", { attachmentIds: ["a1", "a2"] })).toBe(1);
    expect(await client.sendMessage("general", "hi", { attachmentIds: [] })).toBe(2);
    expect(seen[0]).toEqual({ channel: "general", body: "", attachment_ids: ["a1", "a2"] });
    expect(seen[1]).toEqual({ channel: "general", body: "hi" });
  });

  it("attachmentUrls uses the attachment_urls op and resolves URLs", async () => {
    const seen: any[] = [];
    const { wsUrl, httpBase } = await startServer((ws) =>
      replyTo(ws, (req) => {
        seen.push(req);
        return { urls: { a1: { url: "/media/a1?sig=2", url_expires_at: "2026-12-14T11:00:00Z" } } };
      }),
    );
    client = new SharkfinClient(wsUrl, { WebSocket: await WS() });
    await client.connect();

    const urls = await client.attachmentUrls(["a1", "gone"], "attachment");
    expect(seen[0]).toMatchObject({ type: "attachment_urls", d: { ids: ["a1", "gone"], disposition: "attachment" } });
    expect(urls).toEqual({ a1: { url: `${httpBase}/media/a1?sig=2`, urlExpiresAt: "2026-12-14T11:00:00Z" } });

    await client.attachmentUrls(["a1"]);
    expect(seen[1].d).toEqual({ ids: ["a1"] });

    await client.attachmentUrls(["a1"], "attachment", { proxy: true });
    expect(seen[2].d).toEqual({ ids: ["a1"], disposition: "attachment", proxy: true });
  });

  it("uploadAttachment POSTs the raw body with query hints and auth", async () => {
    const reqs: { method?: string; url?: string; headers: Record<string, unknown>; body: Buffer }[] = [];
    const { wsUrl, httpBase } = await startServer(
      () => {},
      (req, body, res) => {
        if (req.url === "/api/v1/media/config") return res.writeHead(404).end();
        reqs.push({ method: req.method, url: req.url, headers: req.headers, body });
        res.statusCode = 201;
        res.setHeader("Content-Type", "application/json");
        res.end(JSON.stringify({ attachment: { ...wireAttachment, size_bytes: body.length } }));
      },
    );
    client = new SharkfinClient(wsUrl, { WebSocket: await WS(), apiKey: "k1" });

    const file = new File([new Uint8Array([0x89, 0x50, 0x4e, 0x47])], "cat pic.png", { type: "image/png" });
    const a = await client.uploadAttachment("general", file, { width: 640, height: 480 });
    expect(reqs[0].method).toBe("POST");
    const u = new URL(reqs[0].url!, httpBase);
    expect(u.pathname).toBe("/api/v1/channels/general/attachments");
    expect(Object.fromEntries(u.searchParams)).toEqual({ filename: "cat pic.png", width: "640", height: "480" });
    expect(reqs[0].headers["content-type"]).toBe("image/png");
    expect(reqs[0].headers["authorization"]).toBe("Bearer k1");
    expect([...reqs[0].body]).toEqual([0x89, 0x50, 0x4e, 0x47]);
    expect(a).toMatchObject({ id: "a1", sizeBytes: 4, contentType: "image/png", url: `${httpBase}/media/a1?exp=1&disp=inline&sig=x` });

    // ReadableStream body (streamed, half-duplex) with explicit filename and default content type.
    const stream = new ReadableStream<Uint8Array>({
      start(c) {
        c.enqueue(new TextEncoder().encode("hel"));
        c.enqueue(new TextEncoder().encode("lo"));
        c.close();
      },
    });
    await client.uploadAttachment("dm/x", stream, { filename: "a.bin", durationMs: 1500 });
    const u2 = new URL(reqs[1].url!, httpBase);
    expect(u2.pathname).toBe("/api/v1/channels/dm%2Fx/attachments");
    expect(Object.fromEntries(u2.searchParams)).toEqual({ filename: "a.bin", duration_ms: "1500" });
    expect(reqs[1].headers["content-type"]).toBe("application/octet-stream");
    expect(reqs[1].body.toString()).toBe("hello");
  });

  it("uploadAttachment surfaces HTTP errors as SharkfinError with status", async () => {
    const { wsUrl } = await startServer(
      () => {},
      (_req, _body, res) => {
        res.statusCode = 413;
        res.end("file exceeds max upload size (10 bytes)\n");
      },
    );
    client = new SharkfinClient(wsUrl, { WebSocket: await WS() });
    const err = await client.uploadAttachment("general", new Blob(["0123456789abc"]), { filename: "big" }).catch((e) => e);
    expect(err).toBeInstanceOf(SharkfinError);
    expect(err.status).toBe(413);
    expect(err.serverMessage).toBe("HTTP 413: file exceeds max upload size (10 bytes)");
  });

  it("deletePendingAttachment sends DELETE and maps 404", async () => {
    const seen: string[] = [];
    const { wsUrl } = await startServer(
      () => {},
      (req, _body, res) => {
        seen.push(`${req.method} ${req.url}`);
        res.statusCode = req.url!.endsWith("/missing") ? 404 : 204;
        res.end(res.statusCode === 404 ? "attachment not found or not available" : undefined);
      },
    );
    client = new SharkfinClient(wsUrl, { WebSocket: await WS() });
    await client.deletePendingAttachment("general", "a1");
    expect(seen[0]).toBe("DELETE /api/v1/channels/general/attachments/a1");
    const err = await client.deletePendingAttachment("general", "missing").catch((e) => e);
    expect(err).toBeInstanceOf(SharkfinError);
    expect(err.status).toBe(404);
  });

  it("setAttachmentPoster PUTs the picture with its type", async () => {
    const seen: string[] = [];
    const { wsUrl } = await startServer(
      () => {},
      (req, body, res) => {
        seen.push(`${req.method} ${req.url} ${req.headers["content-type"]} ${body}`);
        res.statusCode = 204;
        res.end();
      },
    );
    client = new SharkfinClient(wsUrl, { WebSocket: await WS() });
    await client.setAttachmentPoster("general", "a1", new Blob(["still"], { type: "image/webp" }));
    expect(seen).toEqual(["PUT /api/v1/channels/general/attachments/a1/poster image/webp still"]);
  });

  it("mediaConfig converts keys and uses a custom fetch when given", async () => {
    const calls: string[] = [];
    const fakeFetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
      calls.push(`${init?.method ?? "GET"} ${String(input)} ${new Headers(init?.headers).get("authorization")}`);
      return new Response(
        JSON.stringify({ enabled: true, max_upload_bytes: 52428800, max_attachments: 10, inline_types: ["image/png"], pending_ttl_seconds: 86400, image_url_ttl_seconds: 900, av_url_ttl_seconds: 3600, upload_rate_per_minute: 30, supports_range_requests: true }),
        { status: 200, headers: { "Content-Type": "application/json" } },
      );
    }) as typeof fetch;
    const c = new SharkfinClient("wss://h/ws", { fetch: fakeFetch, token: "t" });
    expect(await c.mediaConfig()).toEqual({
      enabled: true,
      maxUploadBytes: 52428800,
      maxAttachments: 10,
      inlineTypes: ["image/png"],
      pendingTtlSeconds: 86400,
      imageUrlTtlSeconds: 900,
      avUrlTtlSeconds: 3600,
      uploadRatePerMinute: 30,
      supportsRangeRequests: true,
    });
    expect(calls).toEqual(["GET https://h/api/v1/media/config Bearer t"]);
  });
});
