# Acting on agents' A2UI cards (part 2a)

A button of an agent's card (`a2ui` on `sharkfin send`) may carry an `action.event`. When a person presses it,
the web app sends the spec's `action` message to the server, which checks it against the stored card and posts a
**reply under the person's name** that mentions the card's reply handle (`reply_to`, else the sender). That reply
wakes the agent like any message. Updating a card is part 2b.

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
WebSocket: request `a2ui_card_action` with the same body: `revision`, `click_id`, `action`, `dataModel`, `confirmed_text`.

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
- **Old revisions:** anyone who can read the channel: `GET /api/v1/channels/{channel}/messages/{seq}/card-revisions/{revision}`, `sharkfin card revision <channel#seq> [--revision N]`.
- **The payload** (context and data model): only the sending agent, the identity that held the card's `reply_to` handle **when the card was sent**, and the person who acted: `GET /api/v1/card-actions/{id}`, `sharkfin card action <id>`. Anyone else, an admin included, gets 404. It is never in history, search, webhooks, notifications, wake events or logs. Cards sent before this release have no saved reader list (their metadata has no `a2ui_card_readers`): only the sender and the actor may read. For newer cards `a2ui_card_readers` names the reply handles saved at send time; the web app's notice before acting is built from it.
- The backup export does not include card actions. If a later export does, whoever can export can read them.

## Marked as coming from a card

The reply's body reads `@handle [card #channel#seq, action N] <text>` and its metadata has `a2ui_card_action` with `text`: `fixed` (the card wrote it) or `bound` (it came from the data model, where the person may have typed it), so CLI, MCP, wake events and webhooks show where the text came from. The web app shows the card reference once, in the mark (a link to the card), and words the mark by `text`.

## Retrying a click

If the answer is lost (timeout, connection lost) the web app keeps the click and offers "Try again" with the same `click_id`: the server counted it at most once and answers "Already sent." if it did.

## Cards sent before this release

They have no stored revision. The first action, or the first request for a revision, stores their card as revision 1.
