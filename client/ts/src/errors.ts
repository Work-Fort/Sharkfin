// SPDX-License-Identifier: Apache-2.0
import type { AttachmentStorageErrorCode, CustomMediaErrorCode } from "./types.js";

/** Error returned when the server replies with ok:false, or a REST call fails with an HTTP error status. */
export class SharkfinError extends Error {
  /**
   * @param serverMessage error text from the server
   * @param status HTTP status code, set for errors from REST calls
   * @param retryAfter seconds to wait before retrying, when the server sent Retry-After
   */
  constructor(
    public readonly serverMessage: string,
    public readonly status?: number,
    public readonly retryAfter?: number,
    /** The server's JSON reply body when it sent more than a message (e.g. the latest card of a 409). */
    public readonly body?: Record<string, unknown>,
  ) {
    super(`sharkfin: ${serverMessage}`);
    this.name = "SharkfinError";
  }
}

/** Thrown by a CardFunctionHandler to choose the error that the card gets. */
export class CardFunctionError extends Error {
  constructor(
    public readonly code: string,
    message: string,
  ) {
    super(message);
    this.name = "CardFunctionError";
  }
}

/** Why the server refused custom media, from a REST or a WebSocket error; undefined for other errors. */
export function customMediaErrorCode(err: unknown): CustomMediaErrorCode | undefined {
  if (!(err instanceof SharkfinError)) return undefined;
  const refusal = (err.body?.custom_media ?? err.body) as { code?: unknown } | undefined;
  const prefix = "CUSTOM_MEDIA_ERROR_CODE_";
  if (typeof refusal?.code !== "string" || !refusal.code.startsWith(prefix)) return undefined;
  return refusal.code.slice(prefix.length) as CustomMediaErrorCode;
}

/** Why the server refused an attachment storage call; undefined for other errors. */
export function attachmentStorageErrorCode(err: unknown): AttachmentStorageErrorCode | undefined {
  const code = err instanceof SharkfinError ? err.body?.code : undefined;
  const prefix = "ATTACHMENT_STORAGE_ERROR_CODE_";
  if (typeof code !== "string" || !code.startsWith(prefix)) return undefined;
  return code.slice(prefix.length) as AttachmentStorageErrorCode;
}
