// SPDX-License-Identifier: Apache-2.0
package domain

// AgentCardKey is the metadata key holding a card an agent sent with
// `a2ui` (validated by pkg/a2uicard). It is kept apart from PromptA2UIKey
// (Sharkfin's own question and checklist cards), so a custom card can never
// pose as a question or an answer. Clients cannot set it directly.
const AgentCardKey = "a2ui_card"
