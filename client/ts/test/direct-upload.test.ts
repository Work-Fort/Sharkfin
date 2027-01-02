// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { SharkfinClient } from "../src/client.js";
import { SharkfinError } from "../src/errors.js";

const BASE = "https://h/forts/x/api/sharkfin";
const UPLOADS = `${BASE}/api/v1/channels/general/attachments/direct-uploads`;
const STORAGE = "https://bucket.storage.example/pending/up1?X-Amz-Signature=x";
const SIGNED = { "Content-Type": "application/octet-stream", "Content-Length": "5", "If-None-Match": "*" };
const attachment = { attachment: { id: "att_1", filename: "a.png", url: "/media/att_1" } };

const json = (body: unknown, status = 200, headers?: Record<string, string>) =>
  new Response(JSON.stringify(body), { status, headers });

interface Call {
  method: string;
  url: string;
  headers: Record<string, string>;
  init: RequestInit;
}

/** A server that offers direct uploads, and its object store. Each part can be replaced. */
function server(parts: Partial<Record<"config" | "init" | "put" | "commit" | "stream", () => Response>> = {}) {
  const calls: Call[] = [];
  const fetchImpl = async (url: string, init: RequestInit = {}) => {
    calls.push({ method: init.method ?? "GET", url, headers: Object.fromEntries(new Headers(init.headers)), init });
    if (url.endsWith("/media/config")) return (parts.config ?? (() => json({ enabled: true, direct_upload: true })))();
    if (url === UPLOADS) {
      return (parts.init ?? (() => json({ upload_id: "up1", upload_url: STORAGE, method: "PUT", headers: SIGNED }, 201)))();
    }
    if (url === STORAGE) return (parts.put ?? (() => new Response("")))();
    if (url === `${UPLOADS}/up1/commit`) return (parts.commit ?? (() => json(attachment, 201)))();
    return (parts.stream ?? (() => json({ attachment: { id: "att_streamed" } }, 201)))();
  };
  const client = new SharkfinClient("wss://h/forts/x/api/sharkfin/ws", {
    token: "t",
    uploadHeaders: { "X-Upload-Secret": "s3cret" },
    fetch: fetchImpl as typeof fetch,
  });
  const steps = () => calls.map((c) => `${c.method} ${c.url.replace(BASE, "").split("?")[0]}`);
  return { client, calls, steps };
}

const file = () => new File(["hello"], "a.png", { type: "image/png" });
const DIRECT = ["POST /api/v1/channels/general/attachments/direct-uploads", "PUT https://bucket.storage.example/pending/up1"];
const COMMIT = "POST /api/v1/channels/general/attachments/direct-uploads/up1/commit";
const STREAM = "POST /api/v1/channels/general/attachments";
const CONFIG = "GET /api/v1/media/config";

beforeEach(() => vi.stubGlobal("XMLHttpRequest", undefined));
afterEach(() => {
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

describe("direct uploads", () => {
  it("sends the file to the object store with the signed headers and no credentials", async () => {
    const { client, calls, steps } = server();
    const a = await client.uploadAttachment("general", file(), { width: 2, height: 3 });
    expect(a).toMatchObject({ id: "att_1", url: `${BASE}/media/att_1` });
    expect(steps()).toEqual([CONFIG, ...DIRECT, COMMIT]);

    const [, init, put, commit] = calls;
    expect(JSON.parse(init.init.body as string)).toEqual({
      filename: "a.png",
      declared_content_type: "image/png",
      size_bytes: 5,
      width: 2,
      height: 3,
    });
    expect(JSON.parse(commit.init.body as string)).toEqual({ width: 2, height: 3 });
    expect(init.headers.authorization).toBe("Bearer t");
    expect(put.headers).toEqual({ "content-type": "application/octet-stream", "if-none-match": "*" });
    expect(put.init.credentials).toBe("omit");
    expect(put.init.redirect).toBe("error");
    expect(await (put.init.body as Blob).text()).toBe("hello");

    await client.uploadAttachment("general", file());
    expect(steps().filter((s) => s === CONFIG)).toHaveLength(1);
  });

  it("knows the size of a stream and of bytes", async () => {
    const { client, calls } = server();
    await client.uploadAttachment("general", file().stream(), { filename: "s" });
    await client.uploadAttachment("general", new TextEncoder().encode("hello"), { filename: "b" });
    const inits = calls.filter((c) => c.url === UPLOADS).map((c) => JSON.parse(c.init.body as string));
    expect(inits.map((i) => [i.filename, i.size_bytes])).toEqual([["s", 5], ["b", 5]]);
  });

  it("uploads through the server when it has no direct uploads, or its settings are unknown", async () => {
    for (const config of [() => json({ enabled: true }), () => new Response("no", { status: 404 })]) {
      const { client, steps } = server({ config });
      expect((await client.uploadAttachment("general", file())).id).toBe("att_streamed");
      expect(steps()).toEqual([CONFIG, STREAM]);
    }
    const { client, steps } = server({ init: () => new Response("not available", { status: 501 }) });
    expect((await client.uploadAttachment("general", file())).id).toBe("att_streamed");
    expect(steps()).toEqual([CONFIG, DIRECT[0], STREAM]);
  });

  it("follows the settings as they change", async () => {
    let direct = false;
    const { client, steps } = server({ config: () => json({ enabled: true, direct_upload: direct }) });
    await client.uploadAttachment("general", file());
    direct = true;
    expect((await client.mediaConfig()).directUpload).toBe(true);
    await client.uploadAttachment("general", file());
    expect(steps()).toEqual([CONFIG, STREAM, CONFIG, ...DIRECT, COMMIT]);
  });

  it("repeats a commit that failed for the moment, and only that", async () => {
    vi.useFakeTimers();
    let commits = 0;
    const { client, steps } = server({
      commit: () => {
        commits++;
        if (commits === 1) throw new TypeError("network");
        return commits === 2 ? new Response("later", { status: 503, headers: { "Retry-After": "5" } }) : json(attachment);
      },
    });
    const done = client.uploadAttachment("general", file());
    await vi.advanceTimersByTimeAsync(5900);
    expect(commits).toBe(2);
    await vi.advanceTimersByTimeAsync(200);
    expect((await done).id).toBe("att_1");
    expect(steps()).toEqual([CONFIG, ...DIRECT, COMMIT, COMMIT, COMMIT]);

    const gone = server({ commit: () => new Response("upload not found", { status: 404 }) });
    await expect(gone.client.uploadAttachment("general", file())).rejects.toMatchObject({ status: 404 });
    expect(gone.steps()).toEqual([CONFIG, ...DIRECT, COMMIT]);

    const down = server({ commit: () => new Response("later", { status: 503 }) });
    const failed = expect(down.client.uploadAttachment("general", file())).rejects.toMatchObject({ status: 503 });
    await vi.advanceTimersByTimeAsync(60_000);
    await failed;
    expect(down.steps().filter((s) => s === COMMIT)).toHaveLength(4);
  });

  it("stops waiting for the next commit when it is aborted", async () => {
    const ctl = new AbortController();
    const { client, steps } = server({ commit: () => new Response("later", { status: 503 }) });
    const done = client.uploadAttachment("general", file(), { signal: ctl.signal }).catch((e) => e);
    await vi.waitFor(() => expect(steps()).toContain(COMMIT));
    await new Promise((resolve) => setTimeout(resolve, 10));
    ctl.abort();
    expect((await done).name).toBe("AbortError");
    expect(steps().filter((s) => s === COMMIT)).toHaveLength(1);
  });

  it("reports a refusal of the server or the object store", async () => {
    const quota = server({ init: () => new Response("storage quota exceeded", { status: 507 }) });
    await expect(quota.client.uploadAttachment("general", file())).rejects.toMatchObject({ status: 507 });
    expect(quota.steps()).toEqual([CONFIG, DIRECT[0]]);

    const storage = server({ put: () => new Response("<Error/>", { status: 403 }) });
    const err = await storage.client.uploadAttachment("general", file()).catch((e) => e);
    expect(err).toBeInstanceOf(SharkfinError);
    expect(err.status).toBe(403);
    expect(err.message).not.toContain("Signature");
    expect(storage.steps()).toEqual([CONFIG, ...DIRECT]);

    // A repeat of the same request found the file in place.
    const stored = server({ put: () => new Response("", { status: 412 }) });
    expect((await stored.client.uploadAttachment("general", file())).id).toBe("att_1");
  });

  it("goes through the server when the page can't reach the object store, unless the server refuses", async () => {
    const put = () => {
      throw new TypeError("blocked by CORS");
    };
    const { client, steps } = server({ put });
    expect((await client.uploadAttachment("general", file())).id).toBe("att_streamed");
    expect(steps()).toEqual([CONFIG, ...DIRECT, STREAM]);

    const cloud = server({ put, stream: () => new Response("use a direct upload", { status: 409 }) });
    await expect(cloud.client.uploadAttachment("general", file())).rejects.toThrow("the storage could not be reached");
  });

  it("reports progress with XMLHttpRequest", async () => {
    const sent: Record<string, unknown>[] = [];
    vi.stubGlobal(
      "XMLHttpRequest",
      class {
        status = 0;
        withCredentials = false;
        upload: { onprogress?: (e: unknown) => void } = {};
        onload?: () => void;
        onloadend?: () => void;
        headers: Record<string, string> = {};
        open(method: string, url: string) {
          sent.push({ method, url, headers: this.headers, xhr: this });
        }
        setRequestHeader(name: string, value: string) {
          this.headers[name] = value;
        }
        send() {
          this.upload.onprogress!({ loaded: 5, total: 5, lengthComputable: true });
          this.status = 200;
          this.onload!();
          this.onloadend!();
        }
      },
    );
    const { client, steps } = server();
    const onProgress = vi.fn();
    expect((await client.uploadAttachment("general", file(), { onProgress })).id).toBe("att_1");
    expect(onProgress.mock.calls).toEqual([[{ loaded: 5, total: 5 }]]);
    expect(steps()).toEqual([CONFIG, DIRECT[0], COMMIT]);
    expect(sent).toHaveLength(1);
    expect(sent[0]).toMatchObject({
      method: "PUT",
      url: STORAGE,
      headers: { "Content-Type": "application/octet-stream", "If-None-Match": "*" },
      xhr: { withCredentials: false },
    });
  });
});
