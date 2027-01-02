// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, vi, afterEach } from "vitest";
import { SharkfinClient } from "../src/client.js";
import { SharkfinError } from "../src/errors.js";

/** Scriptable XMLHttpRequest; the browser's real one is covered by the web e2e tests. */
class FakeXHR {
  static last: FakeXHR;
  static created = 0;
  method = "";
  url = "";
  headers: Record<string, string> = {};
  body: unknown;
  status = 0;
  responseText = "";
  replyHeaders: Record<string, string> = {};
  withCredentials = false;
  aborted = false;
  upload: { onprogress?: (e: unknown) => void } = {};
  onload?: () => void;
  onerror?: () => void;
  onabort?: () => void;
  onloadend?: () => void;
  constructor() {
    FakeXHR.last = this;
    FakeXHR.created++;
  }
  open(method: string, url: string) {
    this.method = method;
    this.url = url;
  }
  setRequestHeader(name: string, value: string) {
    this.headers[name.toLowerCase()] = value;
  }
  getResponseHeader(name: string) {
    return this.replyHeaders[name] ?? null;
  }
  send(body: unknown) {
    this.body = body;
  }
  abort() {
    this.aborted = true;
    this.onabort?.();
    this.onloadend?.();
  }
  reply(status: number, text: string, headers: Record<string, string> = {}) {
    this.status = status;
    this.responseText = text;
    this.replyHeaders = headers;
    this.onload?.();
    this.onloadend?.();
  }
}

const wire = { id: "a1", filename: "a.png", content_type: "image/png", size_bytes: 4, inline: true, url: "/media/a1?sig=x" };
const ok = JSON.stringify({ attachment: wire });

/** Lets an upload get as far as its XMLHttpRequest: the client first asks how the server takes files. */
const started = () => new Promise((resolve) => setTimeout(resolve));

/** `fetchImpl` gets everything but the first request for the media settings. */
function setup(fetchImpl = vi.fn(async () => new Response(ok, { status: 201 }))) {
  FakeXHR.created = 0;
  vi.stubGlobal("XMLHttpRequest", FakeXHR);
  const fetch = async (url: string, init?: RequestInit) =>
    url.endsWith("/api/v1/media/config")
      ? new Response(JSON.stringify({ enabled: true }))
      : (fetchImpl as unknown as (url: string, init?: RequestInit) => Promise<Response>)(url, init);
  const client = new SharkfinClient("wss://h/forts/x/api/sharkfin/ws", { token: "t", fetch: fetch as typeof globalThis.fetch });
  return { client, fetchImpl };
}

const file = () => new File([new Uint8Array(4)], "a.png", { type: "image/png" });

afterEach(() => vi.unstubAllGlobals());

describe("uploadAttachment with onProgress", () => {
  it("sends the same request as fetch and reports progress", async () => {
    const { client, fetchImpl } = setup();
    const onProgress = vi.fn();
    const body = file();
    const viaXHR = client.uploadAttachment("dm/x", body, { width: 2, onProgress });
    await started();
    const xhr = FakeXHR.last;
    xhr.upload.onprogress!({ loaded: 1, total: 4, lengthComputable: true });
    xhr.upload.onprogress!({ loaded: 4, total: 0, lengthComputable: false });
    xhr.reply(201, ok);
    const a = await viaXHR;
    expect(onProgress.mock.calls).toEqual([[{ loaded: 1, total: 4 }], [{ loaded: 4, total: 4 }]]);
    expect(a.url).toBe("https://h/forts/x/api/sharkfin/media/a1?sig=x");
    expect(fetchImpl).not.toHaveBeenCalled();

    expect(await client.uploadAttachment("dm/x", body, { width: 2 })).toEqual(a);
    const [url, init] = fetchImpl.mock.calls[0] as unknown as [string, RequestInit];
    expect(xhr.method).toBe(init.method);
    expect(xhr.url).toBe(url);
    expect(url.startsWith("https://h/forts/x/api/sharkfin/api/v1/channels/dm%2Fx/attachments?")).toBe(true);
    expect(xhr.headers).toEqual(Object.fromEntries(init.headers as Headers));
    expect(xhr.headers).toEqual({ authorization: "Bearer t", "content-type": "image/png" });
    expect(xhr.body).toBe(body);
    expect(xhr.withCredentials).toBe(false);
    expect(init.credentials).toBe("same-origin");
  });

  it("keeps using fetch without onProgress, for other bodies, or without XMLHttpRequest", async () => {
    const { client, fetchImpl } = setup();
    const onProgress = vi.fn();
    await client.uploadAttachment("general", file());
    await client.uploadAttachment("general", new Uint8Array(4), { filename: "a", onProgress });
    vi.stubGlobal("XMLHttpRequest", undefined);
    await client.uploadAttachment("general", file(), { onProgress });
    expect(fetchImpl).toHaveBeenCalledTimes(3);
    expect(FakeXHR.created).toBe(0);
  });

  it("gives the same errors as fetch, with Retry-After", async () => {
    const headers = { "Retry-After": "60" };
    const { client } = setup(vi.fn(async () => new Response("slow down\n", { status: 429, headers })));
    const viaFetch = await client.uploadAttachment("general", file()).catch((e) => e);
    const p = client.uploadAttachment("general", file(), { onProgress: () => {} }).catch((e) => e);
    await started();
    FakeXHR.last.reply(429, "slow down\n", headers);
    const viaXHR = await p;
    for (const err of [viaFetch, viaXHR]) {
      expect(err).toBeInstanceOf(SharkfinError);
      expect(err).toMatchObject({ status: 429, retryAfter: 60, serverMessage: "HTTP 429: slow down" });
    }

    const date = client.uploadAttachment("general", file(), { onProgress: () => {} }).catch((e) => e);
    await started();
    FakeXHR.last.reply(503, "", { "Retry-After": new Date(Date.now() + 30_000).toUTCString() });
    const { retryAfter } = await date;
    expect(retryAfter).toBeGreaterThanOrEqual(28);
    expect(retryAfter).toBeLessThanOrEqual(30);
  });

  it("rejects with a TypeError on network failure and on bad JSON rejects instead of hanging", async () => {
    const { client } = setup();
    const p = client.uploadAttachment("general", file(), { onProgress: () => {} }).catch((e) => e);
    await started();
    FakeXHR.last.onerror!();
    expect(await p).toBeInstanceOf(TypeError);
    const bad = client.uploadAttachment("general", file(), { onProgress: () => {} }).catch((e) => e);
    await started();
    FakeXHR.last.reply(200, "<html>");
    expect(await bad).toBeInstanceOf(SyntaxError);
  });

  it("aborts through the signal", async () => {
    const { client } = setup();
    const ctl = new AbortController();
    const p = client.uploadAttachment("general", file(), { onProgress: () => {}, signal: ctl.signal }).catch((e) => e);
    await started();
    ctl.abort();
    expect((await p).name).toBe("AbortError");
    expect(FakeXHR.last.aborted).toBe(true);

    const before = FakeXHR.created;
    const early = client.uploadAttachment("general", file(), { onProgress: () => {}, signal: ctl.signal });
    expect((await early.catch((e) => e)).name).toBe("AbortError");
    expect(FakeXHR.created).toBe(before);
  });
});

describe("mediaBaseUrl and uploadHeaders", () => {
  const MEDIA = "http://127.0.0.1:4000/forts/x/api/sharkfin";
  const secret = { "X-Upload-Secret": "s3cret" };
  const reply = () => vi.fn(async (_url: string, _init?: RequestInit) => new Response(ok, { status: 200 }));
  const make = (opts: object, fetchImpl: ReturnType<typeof reply>) => {
    vi.stubGlobal("XMLHttpRequest", FakeXHR);
    return new SharkfinClient("wss://h/forts/x/api/sharkfin/ws", { fetch: fetchImpl as unknown as typeof fetch, ...opts });
  };
  const sentTo = (f: ReturnType<typeof reply>) =>
    f.mock.calls.map(([url, init]) => [url.split("/api/v1/")[0], new Headers(init?.headers).get("X-Upload-Secret")]);

  it("sends uploads and deletes to the media address with the headers, and nothing else", async () => {
    const f = reply();
    const client = make({ mediaBaseUrl: MEDIA + "/", uploadHeaders: secret }, f);
    const viaXHR = client.uploadAttachment("general", file(), { onProgress: () => {} });
    await started();
    const xhr = FakeXHR.last;
    xhr.reply(201, ok);
    expect(xhr.url.startsWith(`${MEDIA}/api/v1/channels/general/attachments?`)).toBe(true);
    expect(xhr.headers["x-upload-secret"]).toBe("s3cret");
    expect((await viaXHR).url).toBe(`${MEDIA}/media/a1?sig=x`);

    await client.uploadAttachment("general", file());
    await client.setAttachmentPoster("general", "a1", file());
    await client.deletePendingAttachment("general", "a1");
    await client.mediaConfig();
    await client.getMessageBySeq("general", 1);
    expect(sentTo(f)).toEqual([
      ["https://h/forts/x/api/sharkfin", null],
      [MEDIA, "s3cret"],
      [MEDIA, "s3cret"],
      [MEDIA, "s3cret"],
      ["https://h/forts/x/api/sharkfin", null],
      ["https://h/forts/x/api/sharkfin", null],
    ]);
    // A redirect would carry the headers to another address.
    expect(f.mock.calls.map(([, init]) => init?.redirect)).toEqual([undefined, "error", "error", "error", undefined, undefined]);
    expect(f.mock.calls.some(([url]) => url.includes("s3cret"))).toBe(false);
    expect(client.resolveUrl("https://s3.example/a")).toBe("https://s3.example/a");
  });

  it("never sends the headers without a media address", async () => {
    const f = reply();
    const client = make({ uploadHeaders: secret }, f);
    await client.uploadAttachment("general", file());
    await client.deletePendingAttachment("general", "a1");
    expect(sentTo(f)).toEqual([
      ["https://h/forts/x/api/sharkfin", null],
      ["https://h/forts/x/api/sharkfin", null],
      ["https://h/forts/x/api/sharkfin", null],
    ]);
  });
});
