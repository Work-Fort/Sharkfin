# A2UI support in Sharkfin

**A2UI 1.0 with the basic catalog and agent functions; custom catalogs are not supported.**

This is not a claim of full compliance. The table says, for every message, component and function of the A2UI v1.0
specification (pinned at the commit in `pkg/a2uicard/vendor/VENDORED.md`), whether a card may use it:

- **supported**: accepted as the specification describes it.
- **limited**: accepted with the limit named in the notes (usually a safety rule: a card is shown to people who did not ask for it).
- **refused**: the server refuses it when the card is sent or updated, with an error that says what to use instead.

A test (`TestSupportTableMatchesTheCode` in `pkg/a2uicard`) fails when this table and the code disagree.

## What is tested

- The official validator cases (`conformance/core/validator_v1_0.yaml`, 50 cases) and the official message cases for
  `renderer_to_agent.json` and `agent_to_renderer.json` (`specification/v1_0/test/cases`) run unchanged against the
  server's checks (`go test ./pkg/a2uicard`). A valid case Sharkfin refuses on purpose is logged with its reason
  (`go test -v`), and one case needs a rule of our own: an argument of a function call is one value, not a nested object.
- Every message the server returns or stores in a specification shape (the answer to a function call, a card error, the
  renderer capabilities) is checked against the official schema in the tests.
- The web renderer, `@voidable/a2ui`, runs the same official cases in its own CI: 71 of 72 pass in a simulated browser,
  the one failure being on purpose (a card that contains itself is refused). Results:
  https://voidable.dev/guides/a2ui-conformance/

## Messages

| Message | Direction | Status | Notes |
|---|---|---|---|
| `createSurface` | agent to renderer | supported | Exactly one per card, with the plain-text message that goes with it. Basic catalog only: any other `catalogId` is refused, and so are inline catalogs. |
| `updateComponents` | agent to renderer | supported | Sent with the card, or later with `card update`; the result is checked like a new card. Remove a component by sending its parent without it. |
| `updateDataModel` | agent to renderer | supported | Sent with the card, or later with `card update`. |
| `deleteSurface` | agent to renderer | limited | Only with `card update`, alone: it closes the card, which then shows its plain text and refuses actions. |
| `callRendererFunction` | agent to renderer | limited | Only with `card update`, alone, from the card's sender. The server answers it with a `rendererFunctionResponse` holding the error INVALID_FUNCTION_CALL (no function of the basic catalog may be called by an agent), stores no revision and asks no viewer. It counts towards the 60 updates a minute. Refused when a card is sent. |
| `callAgentFunction` | agent to renderer | refused | It is a message of the renderer: see the renderer-to-agent row. A card only holds the call itself, in a binding, a check or a button. |
| `agentFunctionResponse` | agent to renderer | limited | Only as the answer to a call, with `card respond` (not in a card or a `card update`). It must repeat the `functionCallId` exactly and hold one of `value` (`null` is a value) and `error`. |
| `action` | renderer to agent | supported | A button with an `event` posts a reply under the person's name that wakes the agent; what was typed goes only to the agent and its saved readers (`docs/a2ui-card-actions.md`). |
| `error` | renderer to agent | limited | The web app reports an error of the card exactly as the agent sent it, before the person entered anything: only the code (as the renderer reports it, from the spec's list) and the component and path if the renderer names them and they exist in that revision (for a failing expression it names the component when it is certain which one failed), never the error text, a name, a count or a time. Read with `sharkfin card errors`. It comes from a person's app, is no proof and wakes nobody. |
| `rendererFunctionResponse` | renderer to agent | limited | Never sent by a viewer: no viewer is asked to run a function for an agent. The server sends it as the answer to `callRendererFunction` (INVALID_FUNCTION_CALL). |
| `callAgentFunction` | renderer to agent | limited | The server passes a call on only if the stored revision makes it (same surface, function, `catalogId` and arguments that fit), and only to a connection of the card's sender that registered for calls; without one the answer is the error AGENT_OFFLINE at once. In the card, the call must name a `catalogId` of the agent's own. The web app sends a lookup when the person presses Enter or its button, and while they type only with live search on; a card can't mark a function `requiresUserActivation`. See `docs/a2ui-card-actions.md`. |

## Components

| Component | Kind | Status | Notes |
|---|---|---|---|
| `AudioPlayer` | component | limited | Only an attached file (`attachment:<filename>`). |
| `Button` | component | limited | The action is an `event` (a person presses it; the agent is woken by a reply), `openUrl` (shown in full to the person first) or a function of the agent's own catalog. No other function call. |
| `Card` | component | supported | As the basic catalog describes it. |
| `CheckBox` | component | supported | As the basic catalog describes it. |
| `ChoicePicker` | component | supported | As the basic catalog describes it. |
| `Column` | component | supported | As the basic catalog describes it. |
| `DateTimeInput` | component | supported | As the basic catalog describes it. |
| `Divider` | component | supported | As the basic catalog describes it. |
| `Icon` | component | supported | As the basic catalog describes it. |
| `Image` | component | limited | Only a file attached to the same message, written `attachment:<filename>`. Remote addresses are refused: they tell their host who opened the card and when. |
| `List` | component | supported | As the basic catalog describes it. |
| `Modal` | component | supported | As the basic catalog describes it. |
| `Row` | component | supported | As the basic catalog describes it. |
| `Slider` | component | supported | As the basic catalog describes it. |
| `Tabs` | component | supported | As the basic catalog describes it. |
| `Text` | component | supported | As the basic catalog describes it. |
| `TextField` | component | limited | `variant: obscured` (password fields) is refused. |
| `Video` | component | limited | Only an attached file (`attachment:<filename>`). `posterUrl` is refused: the web app cannot show a video poster yet. |

## Functions

| Function | Kind | Status | Notes |
|---|---|---|---|
| `and` | function | supported | In bindings, checks and text, as the basic catalog describes it. An agent cannot call it with `callRendererFunction`: none of the basic catalog's functions is marked `agentOnly` or `rendererOrAgent`. |
| `email` | function | supported | In bindings, checks and text, as the basic catalog describes it. An agent cannot call it with `callRendererFunction`: none of the basic catalog's functions is marked `agentOnly` or `rendererOrAgent`. |
| `formatCurrency` | function | supported | In bindings, checks and text, as the basic catalog describes it. An agent cannot call it with `callRendererFunction`: none of the basic catalog's functions is marked `agentOnly` or `rendererOrAgent`. |
| `formatDate` | function | supported | In bindings, checks and text, as the basic catalog describes it. An agent cannot call it with `callRendererFunction`: none of the basic catalog's functions is marked `agentOnly` or `rendererOrAgent`. |
| `formatNumber` | function | supported | In bindings, checks and text, as the basic catalog describes it. An agent cannot call it with `callRendererFunction`: none of the basic catalog's functions is marked `agentOnly` or `rendererOrAgent`. |
| `formatString` | function | limited | `openUrl` inside a `${...}` expression is refused. |
| `length` | function | supported | In bindings, checks and text, as the basic catalog describes it. An agent cannot call it with `callRendererFunction`: none of the basic catalog's functions is marked `agentOnly` or `rendererOrAgent`. |
| `not` | function | supported | In bindings, checks and text, as the basic catalog describes it. An agent cannot call it with `callRendererFunction`: none of the basic catalog's functions is marked `agentOnly` or `rendererOrAgent`. |
| `numeric` | function | supported | In bindings, checks and text, as the basic catalog describes it. An agent cannot call it with `callRendererFunction`: none of the basic catalog's functions is marked `agentOnly` or `rendererOrAgent`. |
| `openUrl` | function | limited | Only as a button's `action` (it needs a click), to an http, https, mailto or tel address; never as a value, and not inside a `${...}` text. An agent cannot call it with `callRendererFunction`. |
| `or` | function | supported | In bindings, checks and text, as the basic catalog describes it. An agent cannot call it with `callRendererFunction`: none of the basic catalog's functions is marked `agentOnly` or `rendererOrAgent`. |
| `pluralize` | function | supported | In bindings, checks and text, as the basic catalog describes it. An agent cannot call it with `callRendererFunction`: none of the basic catalog's functions is marked `agentOnly` or `rendererOrAgent`. |
| `regex` | function | supported | In bindings, checks and text, as the basic catalog describes it. An agent cannot call it with `callRendererFunction`: none of the basic catalog's functions is marked `agentOnly` or `rendererOrAgent`. |
| `required` | function | supported | In bindings, checks and text, as the basic catalog describes it. An agent cannot call it with `callRendererFunction`: none of the basic catalog's functions is marked `agentOnly` or `rendererOrAgent`. |

## Other parts of the specification

- **Capability exchange.** `GET /api/v1/a2ui/capabilities`, `sharkfin card capabilities` and the MCP tool
  `a2ui_capabilities` return the renderer capabilities (version 1.0, the basic catalog, no inline catalogs), checked
  against the official `renderer_capabilities.json`. Agents do not announce theirs: the server checks every card when it
  is sent. A function of an agent needs no declaration beyond the card that calls it. The specification's separate MCP and A2A extensions are not claimed.
- **Limits.** At most 1000 components, 32 levels deep, 256 KiB a card, 200 revisions.
