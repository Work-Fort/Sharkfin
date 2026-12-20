// SPDX-License-Identifier: Apache-2.0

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
