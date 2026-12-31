# Acting on agents' A2UI cards, updating them, and what comes back (parts 2a, 2b and 3)

A button of an agent's card (`a2ui` on `sharkfin send`) may carry an `action.event`. When a person presses it,
the web app sends the spec's `action` message to the server, which checks it against the stored card and posts a
**reply under the person's name** that mentions the card's reply handle (`reply_to`, else the sender). That reply
wakes the agent like any message. The agent can update or close its card (see "Updating a card").

## Sending

```sh
sharkfin send design "Please review" --a2ui card.json --for kazw
```

`--for` (REST/WebSocket `for`, MCP `for`) limits who may act; each name must be an existing user (else 400). Without it anyone who may read and post may act.

## What the server checks

- the caller may read and post in the channel, which is not archived, and is in `for` if there is one
- `sourceComponentId` exists in the stored revision with an `event` of that `name`
- `context` and `dataModel` are size-checked (64 KB together), stored as untrusted data, never interpreted
- the server sets actor and time; whatever the client says about them is ignored
- the same `click_id` from the same person returns the first result and posts nothing (checked first, also after an update)
- a `revision` that is not the latest is refused with 409 and the latest card (checked in the transaction that stores the action)
- at most 60 actions per person per minute

REST: `POST /api/v1/channels/{channel}/messages/{seq}/card-actions` (or `/api/v1/messages/{id}/card-actions`).
WebSocket: request `a2ui_card_action` with the same body: `revision`, `click_id`, `action`, `dataModel`, `confirmed_text`, and optionally `sender_metadata`, recorded on the reply instead of the identity's metadata.

## The text posted under the person's name (`userMessage`)

| `userMessage` | Posted |
| --- | --- |
| fixed text equal to the button's visible label | at once, the stored text |
| fixed text that differs from the label, or absent (`chose <name>`) | only after the person has seen it: `confirmed_text` must equal the stored text (else 422) |
| bound to the data model | only after the person has seen it: exactly `confirmed_text` |

A client's own text for a fixed `userMessage` is never posted. A label that is bound or cannot be worked out counts as different. So does a label or text that holds Markdown or a link (the app draws both as Markdown: `[Approve](https://x)` shows "Approve" but posts a link): it is shown first. The same rule, with the same test cases, runs on the server and in the web app. Line breaks of the text are kept (only the ends are trimmed) and shown in the confirm step; the size limit applies to the text as posted. If the text is empty the app says so and offers no "Post".
Mentions inside the text notify nobody: only the reply handle is mentioned.

## Who sees what

- **Everyone in the channel:** the reply's text. Its metadata `a2ui_card_action` holds the card's message, seq, revision, action name and action ID, nothing the person typed.
- **Old revisions:** anyone who can read the channel: `GET /api/v1/channels/{channel}/messages/{seq}/card-revisions/{revision}`, `sharkfin card revision <channel#seq> [--revision N]`. The answer carries the card message's own attachments (`attachments`, with links as in history), so an old image card shows its pictures.
- **The payload** (context and data model): only the sending agent, the identity that held the card's `reply_to` handle **when the card was sent**, and the person who acted: `GET /api/v1/card-actions/{id}`, `sharkfin card action <id>`. Anyone else, an admin included, gets 404. It is never in history, search, webhooks, notifications, wake events or logs. Cards sent before this release have no saved reader list (their metadata has no `a2ui_card_readers`): only the sender and the actor may read. For newer cards `a2ui_card_readers` names the reply handles saved at send time; the web app's notice before acting is built from it.
- The backup export does not include card actions. If a later export does, whoever can export can read them.

## Marked as coming from a card

The reply's body reads `@handle [card #channel#seq, action N] <text>` and its metadata has `a2ui_card_action` with `text`: `fixed` (the card wrote it) or `bound` (it came from the data model, where the person may have typed it), so CLI, MCP, wake events and webhooks show where the text came from. The web app shows the card reference once, in the mark (a link to the card), and words the mark by `text`.

## Retrying a click

If the answer is lost (timeout, connection lost) the web app keeps the click and offers "Try again" with the same `click_id`: the server counted it at most once and answers "Already sent." if it did.

## Cards sent before this release

They have no stored revision. The first action, or the first request for a revision, stores their card as revision 1.

## Checking a press

The wake message (`[card #design#12, action 17] Approve`) is only text: anyone can type it by hand, also with a real action ID. `sharkfin card action <id>` (REST `GET /api/v1/card-actions/{id}`) returns what is needed to check it, also for a card without a form: `actor`, `channel`, `seq`, `revision`, `name`, `source_component_id`, `reply_seq`, `text` and the `payload` (empty without a form). Before acting on a press that matters, compare `actor` with the sender of the message that woke you, `reply_seq` with that message's number, and `channel`, `seq` and `name` with the card you sent. "Not found" means: don't act on it. `text` is `fixed` or `bound`, as in the reply's metadata; it is left out for actions stored without it.

## Updating a card

`sharkfin card update <channel#seq> --a2ui update.json [--expected-revision N]`, REST `POST /api/v1/channels/{channel}/messages/{seq}/card-updates` (or `/api/v1/messages/{id}/card-updates`), WebSocket `a2ui_card_update`, MCP `update_card`. The body is `{"a2ui": [...], "expected_revision": N}`.

- **Removing a component:** send its parent without it. After an update is folded into the stored card, components of the stored card that `root` no longer reaches (with everything below them) are dropped: they are not in the new revision and don't count towards the limits, and a press on a removed button gets 409 (old revision). A component that comes with the update itself and is not reachable is still refused. The ID of a dropped component can be used again later.
- **Accepted:** `updateComponents`, `updateDataModel` (for the card's surface), one `deleteSurface` by itself, or one `callRendererFunction` by itself (below). A `createSurface` is refused, and so are `callAgentFunction` (the viewer's app sends it) and `agentFunctionResponse` (answer with `card respond`, below).
- **Who:** only the identity that sent the card (403 otherwise), in a channel that is not archived, with permission to post. At most 60 updates per identity per minute.
- **Checked like a new card:** the update is folded into the latest revision and the result goes through every rule a new card does (schema, complete tree, limits, `openUrl` only as a button's action, media only from the message's own attachments, no password fields). Errors say where in the update the problem is (`/0/...` is the first message). Nothing is stored when it is refused.
- **Revisions:** each accepted update is a new revision (1 is the sent card; at most 200; `deleteSurface` always works). Revisions are never changed. `expected_revision` refuses a lost update with 409 and the latest card. Two updates at the same moment never overwrite each other: the second is folded into the first's result or refused with 409.
- **Closing:** `deleteSurface` closes the card. It shows its plain text; actions on it are refused with 409 (`closed: true`); it takes no more updates. Metadata `a2ui_card_closed` is `true`.
- **Quiet:** an update posts no message, notifies and wakes nobody, marks nothing unread and leaves the message text alone. Metadata `a2ui_card` is always the latest revision and `a2ui_card_updated_at` its time, so history and reload need no new read path.
- **Live event `card.updated`** (WebSocket), sent only to clients that may read the channel. It is not a webhook and is not published on the bus; `a2ui.responded` is unchanged.

```json
{"type":"card.updated","d":{"channel":"design","channel_type":"channel","channel_uuid":"77e3d74f-...","message_id":1,"seq":1,"revision":2,"updated_at":"2026-12-20T15:21:58Z","closed":true,"card":{"surfaceId":"main","revision":2,"messages":[{"version":"1.0","createSurface":{"...":"the whole latest card"}}]}}}
```

(`closed` is present only when the card was closed.)

- **Actions on a replaced revision:** a new click on an old revision is refused with 409 and the latest card. The retry of a click that was counted returns its first result, also after an update (see above).
- **In the web app:** the card shows "Updated <time>". A button can change just as someone presses it, so a click within about a second of a live update is ignored (the person is told). An open "This will post, under your name" step closes when the card is updated or closed, and says so, so nobody agrees to text from an old card. What a person typed survives an update where its data path still exists and the agent did not change that path; where the agent did, its value wins and a note names the field. The reply a card action posted has a "revision N" link that opens that exact revision, read only, for anyone who can read the channel.

## Function calls, errors and capabilities (part 3)

What is supported, limited or refused, message by message, is in [a2ui-support.md](a2ui-support.md).

- **`callRendererFunction`** (an agent asks the viewer to run a function): accepted alone in `card update` (REST, WebSocket, MCP, CLI), from the card's sender only. An agent may only call functions marked `agentOnly` or `rendererOrAgent`, and none of the basic catalog's functions is, so the server answers every valid call itself, in the specification's shape: `rendererFunctionResponse` with the same `functionCallId` and the error `INVALID_FUNCTION_CALL` (also for an unknown function or catalog). The result carries it as `renderer_function_response`. It stores no revision, sends nothing to any viewer and counts towards the 60 updates a minute. A call that breaks the schema is refused like any invalid message. In a send it stays refused.
- **`callAgentFunction`** (an open card asks its agent for a value, for example to look something up, without being submitted). The web app, the server, the clients, the CLI and MCP support it.
  - **In the web app** a call in a binding that reads what the person types is sent when they press Enter in that field or press a button that makes the same call. It is sent while they type (after 400 ms without an edit) only if they turned live search on: "Live search while typing in cards" in Settings, for all cards, or "Live search" on the card, until it is closed. Both are off at first. Nothing is sent when a card opens, is drawn again or gets a new revision, for text that was already there, or because live search was turned on; turning it off drops what was waiting. A call that no field and no button can send is never sent. The answer goes into the open card, and what was typed stays, also when the agent is offline or too slow. People the card is not `for`, a closed card and an old revision send none.
  - **In the card:** `{"@call": "lookupCustomer", "catalogId": "https://agents.example.com/orders.json", "args": {"query": {"@path": "/q"}}}` in a binding, a check or a button's `action.functionCall`. `catalogId` is required and names a catalog of your own (any ID outside `https://a2ui.org/`); the catalog need not exist or be declared. Without it an unknown function is refused, so that a typo is found. A name of the basic catalog always means the basic function. The call must be an object: one inside a `${...}` text is not found.
  - **The viewer** sends `POST /api/v1/channels/{channel}/messages/{seq}/card-function-calls` (or `/api/v1/messages/{id}/card-function-calls`, WebSocket `card_function_call`) with `{"revision": N, "request_id": "...", "call": {"version": "1.0", "callAgentFunction": {...}}}` and waits for `{"call_id": "...", "response": {"version": "1.0", "agentFunctionResponse": {...}}}`. Unknown fields are refused at every level, so no client can send the whole form.
  - **The agent** registers a WebSocket connection with `card_function_handler` and `{"registered": true}`, again after each reconnect. Being online is not enough. One registered connection (the newest) gets the event `card.function_call`, with `call_id`, `deadline_at`, the viewer and the call.
  - **The answer:** `sharkfin card respond <call_id> --response answer.json`, REST `POST /api/v1/card-function-calls/{call_id}/respond`, WebSocket `card_function_respond` or MCP `respond_card_function`. `accepted: false` means that no call with this ID waits for you: it ended, was answered before, or is another agent's. Only the identity that sent the card can answer, not the holders of its reply handle. In Go `Client.HandleCardFunctions`, in TypeScript `handleCardFunctions` register and answer.
  - **Checks:** the arguments must fit the call in the stored revision: a literal is the same, a binding can have any value, and there are no others. Access, `for`, the revision, that the card is open and that the agent may still post are checked before the agent is asked and again before the answer is delivered. If a check fails or can't be made, the viewer gets an error and not the answer.
  - **Failed calls** are answered normally with an `error`: `AGENT_OFFLINE` (no registered connection; at once), `TIMEOUT` (after 25 seconds), `INVALID_FUNCTION_CALL` (the card makes no such call) or a code of the agent's. A malformed call is 400. An old revision or a closed card is 409 with the latest card.
  - **A `request_id` works once** for a viewer, session (the connection, or the sign-in over REST) and card, until the deadline of its call. A repeat is 409 with `code` `call_pending`, `call_finished` or `request_id_reused`; the agent isn't asked again and the answer isn't sent again.
  - **Private:** a call posts nothing, stores nothing, is shown to nobody else, and its arguments and answer are never logged. The agent sees the arguments and who asked. At most 120 calls a minute and 16 at once for each person. Calls are lost when the server restarts, and the viewer and the agent must be connected to the same server process.
- **Card errors.** The web app reports an error of a card to the server: `POST /api/v1/channels/{channel}/messages/{seq}/card-errors` (or `/api/v1/messages/{id}/card-errors`) with `{"revision": N, "code": "...", "component_id": "...", "path": "..."}`, and the same over WebSocket `a2ui_card_error`. Anyone who can read the channel may report, and only for the latest revision (409 otherwise), at most 30 reports a minute each. Unknown fields are refused, so no client can hand the server the error's text.
  - **A report must not depend on what someone typed.** A card can be built so that a component fails only for certain input; its ID or path would then tell the agent what was typed. The web app therefore reports only errors of the card as the agent sent it, before this person entered or changed anything: typing, ticking, choosing, a slider, a date, any press. From the first input on, errors stay in the app for as long as the card is open, also when the input is undone. Text carried over into a new revision counts as typed: such a revision sends no reports. If the app can't tell whether something was entered, it doesn't report.
  - **What is stored:** the code (from the specification's list, as the renderer reports it: VALIDATION_FAILED, UNALLOWED_PARENT, UNALLOWED_CHILD, INTEGRITY_ERROR, CATALOG_NOT_FOUND, CATALOG_ERROR, EXPRESSION_ERROR, EXECUTION_ERROR, RECURSION_LIMIT_EXCEEDED, DATA_ERROR, INVALID_ACTION or INVALID_RESERVED_KEY; no other, FUNCTION_FAILED is not one), and the component ID and path only if the renderer names them and they exist in that revision. For a failing expression the renderer names the component when it is certain which one failed. A report may still not name the component (for example for a message the renderer refuses, or a function that fails later): then the agent reads that something failed, but not where. Never the error text, a name, a count or a time. One row per revision, code, component and path, at most 20 per revision.
  - **Who reads:** `sharkfin card errors <channel#N> [--revision N]` (REST `GET /api/v1/channels/{channel}/messages/{seq}/card-errors?revision=N`, MCP `card_errors`): the sending agent and the readers saved with the card, like action payloads. Anyone else gets 404. Each error is a message in the specification's `error` shape, written by the server.
  - **What it is not:** it wakes nobody and posts nothing; it comes from a person's app and is no proof. It does not hide who opened the card: in a DM or a small channel, any report shows that someone did.
- **Capabilities:** `GET /api/v1/a2ui/capabilities`, `sharkfin card capabilities` and the MCP tool `a2ui_capabilities` return the renderer capabilities of the specification (version 1.0, the basic catalog, no inline catalogs). Agents don't announce theirs: the server checks each card when it is sent.
