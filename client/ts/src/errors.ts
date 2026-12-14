// SPDX-License-Identifier: Apache-2.0

/** Error returned when the server replies with ok:false, or a REST call fails with an HTTP error status. */
export class SharkfinError extends Error {
  /**
   * @param serverMessage error text from the server
   * @param status HTTP status code, set for errors from REST calls
   */
  constructor(
    public readonly serverMessage: string,
    public readonly status?: number,
  ) {
    super(`sharkfin: ${serverMessage}`);
    this.name = "SharkfinError";
  }
}
