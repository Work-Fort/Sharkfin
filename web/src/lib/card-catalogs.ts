// SPDX-License-Identifier: Apache-2.0
// Loaded with the A2UI surface, not with the app.
import { Catalog } from '@a2ui/web_core';

/**
 * A catalog that declares these functions of an agent, with any arguments and any value: a card names no more than
 * that, and the server has checked it. The renderer refuses a call of a function it doesn't know.
 */
export function agentCatalog(catalogId: string, names: Iterable<string>): Catalog<never> {
  const functions = Object.fromEntries(
    [...names].map((name) => [
      name,
      {
        type: 'object',
        properties: { '@call': { const: name }, args: { type: 'object', additionalProperties: true } },
        required: ['@call'],
        returnType: 'any',
      },
    ]),
  );
  return Catalog.fromJson({ catalogId, functions }, '1.0') as unknown as Catalog<never>;
}
