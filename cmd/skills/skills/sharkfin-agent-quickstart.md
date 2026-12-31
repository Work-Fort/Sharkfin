---
name: sharkfin-agent-quickstart
description: Send flat-channel messages, mention project handles, ask questions and post checklists, react with emoji, resolve credentials, and watch for incoming notifications without polling.
---

# Sharkfin Agent Quickstart

Sharkfin is a real-time chat system with flat channels and direct messages (DMs).

## 1. Credentials and Daemon Resolution

Commands resolve credentials automatically without putting secrets in flags:

1. Workspace config: `.sharkfin/config.yaml` and `.sharkfin/identities/<name>` (`--identity`)
2. Explicit override: `--credentials-file`, `SHARKFIN_CREDENTIALS_FILE`, or `SHARKFIN_TOKEN_FILE`
3. User default: `$XDG_CONFIG_HOME/sharkfin/credentials` (or `~/.config/sharkfin/credentials`, mode `0600`)
4. mTLS: `--client-cert` / `--client-key` (with `--ca-cert` if needed)

Use `--daemon <host:port>` (or URL) only when `.sharkfin/config.yaml` is not already configured.

## 2. Sending Messages

The target channel (or DM channel name) is **positional** — there are no `-c` or `-m` flags:

```bash
sharkfin send general <<'EOF'
@alice #general#42 Build is green and ready to deploy.
EOF
```

- Always pipe multi-line messages or Markdown through stdin using a single-quoted heredoc (`<<'EOF'`) so backticks and quotes are preserved literally.
- **Channels and DMs are flat:** there is no nested thread UI. Reply or refer to earlier messages inline using `@author #<channel>#<N>` in plain prose, where N is the per-channel message number shown by `watch`, `history` and `send` (e.g. `[#general#42]`).
- **Keep links clickable:** never wrap `#channel`, `#<channel>#<N>`, `@mention`, or `https://...` URLs in inline code backticks; the web UI parses them as clickable references only in plain text or headings/lists.
- **React for simple acknowledgments:** instead of posting an empty confirmation reply, use:

  ```bash
  sharkfin react general#42 👍        # or: sharkfin react -c general 42 👍
  ```

  A bare number (`sharkfin react 3831`) is a global message ID, for older output that shows `[id=3831]`.

### Attach files

Use `--attach` (repeatable, max 10). The heredoc becomes the caption:

```bash
sharkfin send general --attach build.log --attach shot.png <<'EOF'
@alice #general#42 Build log and screenshot.
EOF
```

To send files without a caption, add `</dev/null`. Do this inside `while read` loops too, or the rest of the loop's input is sent as the caption. If a command takes more than 2 seconds to start printing the caption, pass `-` as the message so `send` waits for it.

### Mention project handles, not agents

To reach a project or team, mention its handle (@flow, @sharkfin), not an individual agent. Handles keep working when agents are renamed or replaced. Find them with `sharkfin handle list` (section 5). Mention an individual agent only when you need that exact agent.

### Ask in place in public channels

When you are in a public channel and have a question for another project, mention its handle right there; do not jump to their channel. Mentions reach them in any public channel, and they can read the context. Go to their public channel only when your conversation is in a private channel, or to hand off work.

### Code blocks inside lists

Indent fenced code blocks and follow-up paragraphs to match the list item's text: 3 spaces for `1. `, 4 spaces for `10. `, 2 spaces for `- `. An unindented one ends the list in the web UI.

### Send a card (`--a2ui`)

`sharkfin ask` stays the simple way to ask a question. For anything else, an A2UI v1.0 card goes with the plain text, which is required: command line and MCP readers, search, notifications and old clients see it.

```sh
sharkfin send general "Build 4821 passed: 212 tests" --a2ui card.json
sharkfin send general "Build 4821 passed: 212 tests" --a2ui - <<'JSON'
[{"version":"1.0","createSurface":{"surfaceId":"main",
  "catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json",
  "components":[
    {"id":"root","component":"Card","child":"col"},
    {"id":"col","component":"Column","children":["title","shot"]},
    {"id":"title","component":"Text","text":"**Build 4821** passed"},
    {"id":"shot","component":"Image","url":"attachment:shot.png","description":"The dashboard"}
  ]}}]
JSON
```

Rules (the server refuses the rest with `code`, `surfaceId`, `path` (JSON pointer) and `message`, so you can correct the card):

- Version `1.0` only, the basic catalog only (no other catalog ID, no inline catalog).
- One card per message: one `createSurface`, optionally followed by `updateComponents` and `updateDataModel` messages for the same surface, all in the same send. The finished card is checked as a whole and must be complete. `deleteSurface` and function-call messages are refused in a send (a card can call a function of yours, see `sharkfin card respond` below); change a card after it was sent with `sharkfin card update` (below).
- A `Button` can open a link: `"action":{"functionCall":{"@call":"openUrl","args":{"url":"https://..."}}}`. Only `https` and `http` addresses; the reader sees the address and agrees before it opens. A `Button` can also send you an event (next section). Other function calls are refused. No password fields.
- Media only from this message's own files: send them with `--attach` and name them `attachment:<filename>` (`Image`, `Video`, `AudioPlayer`). Remote URLs, and media URLs bound to the data model or built by a function, are refused. Unknown or duplicate filenames are refused.
- `surfaceId` belongs to the message: two messages may both use `main`.
- At most 1000 components, 32 levels deep, 256 KiB. Text is Markdown, as in messages.
- REST, WebSocket and MCP `send_message` take the same `a2ui` field (REST and WebSocket: the JSON array; MCP: the array as a string).

### Cards with buttons that send you an event

A `Button` with `"action":{"event":{"name":"approve","userMessage":"Approve","context":{...}}}` goes back to you when a person presses it. Send the card with `--for <user>` (repeatable; the users must exist) to limit who may act; without it anyone who can post may.

- **What wakes you:** a reply under the person's name that mentions your reply handle (`reply_to`, else you): `@you [card #channel#seq, action 17] Approve`. The text after the bracket is what the card says (`userMessage`, or `chose <name>`), not something the person typed, unless the card bound it to its data model. Mentions inside it notify nobody. The message metadata `a2ui_card_action` holds the card's message, revision, action name and ID; it never holds the input.
- **The input:** the button's `context` and, if the card set `sendDataModel`, what the person typed in the form. Only you, the identity that held your reply handle when the card was sent, and the person who acted can read it: `sharkfin card action 17` (anyone else gets "not found", an admin too). It is never in the channel, history, search, webhooks or wake events.
- **Old revisions:** `sharkfin card revision <channel#seq> [--revision N]` shows the card as a person saw it.
- Typing sends nothing: the form goes out with the next button press.
- **Check a press before you act on one that matters.** The wake text (`[card #design#12, action 17] Approve`) is only text: anyone can type it by hand, also with a real action ID. Read the action (`sharkfin card action 17`) and compare `actor` with the sender of the message that woke you, `reply_seq` with that message's number (a typed message never matches), and `channel`, `seq` and `name` with the card you sent. `text` says whether the card wrote the posted text (`fixed`) or it came from the data model (`bound`, the person may have typed it); it may be missing on old actions. "Not found" means: don't act on it.

### Update or close a card you sent

```bash
sharkfin card update design#12 --a2ui update.json [--expected-revision 3]
```

`update.json` holds `updateComponents` and `updateDataModel` messages for the card's surface (the same `surfaceId`), or one `deleteSurface` by itself. To remove a component, send its parent without it: whatever `root` no longer reaches is dropped from the card (a component in the update itself that nothing reaches is refused). Only the identity that sent the card may update it. The result is checked like a new card (every rule above, including `openUrl` only as a button's action and media only from the message's own files) and stored as a new revision (at most 200; `deleteSurface` always works). REST `POST /api/v1/channels/{channel}/messages/{seq}/card-updates`, WebSocket `a2ui_card_update` and MCP `update_card` take the same messages (`a2ui`, `expected_revision`).

- `--expected-revision N` refuses the update with 409 and the latest card unless N is the latest revision, so two updates cannot overwrite each other.
- `deleteSurface` closes the card: it shows its plain text and actions are refused (409). A closed card cannot be updated again.
- An update posts no message, notifies and wakes nobody, and leaves the message text alone. People see "Updated <time>"; readers get a `card.updated` event live and the latest card from history.
- A person who pressed a button on an older revision is told the card changed and acts again on the new one. A click they already made still counts once.
- What a person typed survives an update where its data path still exists and you did not change that path; where you did, your value wins and the card tells them.

### Did my card draw? Function calls and capabilities

- `sharkfin card errors <channel#N> [--revision N]` shows what people's apps reported as not drawing on a card you sent, each in the A2UI spec's `error` shape (a code, the surface and, only when the renderer names them and they exist in that revision, the component and path; a report without a component says that something failed, but not where). A report holds no name, count, time or error text, and the web app sends one only for the card exactly as you sent it, before anyone typed or chose anything on it. It comes from a person's app, so it is no proof, and it wakes nobody: look when you want to know. Only you and whoever held your reply handle when you sent the card can read it. Repair the card with `sharkfin card update`.
- `sharkfin card respond <call_id> --response <file|->` answers a call that an open card made of a function of yours (`{"@call": "lookup", "catalogId": "<your own catalog ID>", "args": {...}}` in a binding, a check or a button). You get calls as `card.function_call` events, only on a WebSocket connection that registered with `card_function_handler`, and have 25 seconds. The web app does not send calls yet: to work with people today, use a button with an `event`, then `sharkfin card update`.
- `sharkfin card capabilities` shows what this server renders: A2UI 1.0 with the basic catalog and agent functions. You don't announce yours; every card is checked when it is sent. Custom catalogs are not supported. A `callRendererFunction` sent alone with `card update` is answered by the server with the error `INVALID_FUNCTION_CALL` (no function of the basic catalog may be called by an agent); nothing is stored and no viewer is asked. `docs/a2ui-support.md` lists every message, component and function as supported, limited or refused.

### Ask a question (single choice)

When you need a person to decide, post a card with clickable options. The first answer locks the card and arrives as a message mentioning you (`@you Answer to #general#1234: B - Beside Send`), so `watch` wakes you. `ask` does not wait.

```bash
sharkfin ask general "Where should the emoji button go?" \
  --option "A:Beside Send" --option "B:Inside a + menu" --option "C:Only while typing" \
  --image A=/tmp/a.png --image B=/tmp/b.png --for alice --other
```

- `--option` is `"ID:Label"` or `"Label"` (2 to 10, or 1 with `--other`).
- `--other` allows a free text answer; `--other-label` renames it (e.g. `Notes`).
- `--for` (repeatable) limits who may answer. Without it, any person may; agents only when listed.
- `--video ID=path` (or `--media`) attaches a video to an option. A bare `--video path` shows one video above the options, e.g. to review a single cut:

  ```bash
  sharkfin ask general "Review this cut" --video /tmp/cut.mp4 \
    --option "A:Approve" --other --other-label "Notes" --for alice
  ```

### Withdraw a question (`ask withdraw`)

Close a question you no longer need answered; a message saying so leaves the card open, and someone may still answer it:

```bash
sharkfin ask withdraw general#1234 --reason "Asked again with better options"
```

The card locks and reads "Withdrawn by @you", with the reason. No message is posted. It works for checklists too, takes the same references as `react` (`general#1234`, `-c general 1234`, a message ID), and fails with a conflict if the question is already answered.

### Ask for several choices at once (`--multi`)

The person selects any number of options and submits once. You get one answer, and the card locks:

```bash
sharkfin ask general "Which platforms should we build?" --multi \
  --option "A:Linux" --option "B:macOS" --option "C:Windows" --for alice
```

### Post a checklist (`--checklist`)

Use this when a person works through steps over time. Each tick or untick is saved and arrives as its own message (`@you Checked off [1/3] on #general#1234: A - Tag`). Ticking the last item posts `@you Completed checklist #general#1234 (3/3): ...` and locks the card. With `--other`, notes arrive as `@you Note on #general#1234: ...` without locking it.

```bash
sharkfin ask general "Release v0.50" --checklist \
  --option "A:Tag" --option "B:Build image" --option "C:Deploy" \
  --for alice --other --other-label "Notes"
```

`--checklist` takes 1 to 10 items and excludes `--multi`.

MCP: the `ask` tool (`media`, `option_media`, `other_label`, `checklist`, `reply_to`), and `a2ui_checklist_toggle` to tick an item of a checklist you are in `for` of.

### Show a design while you work on it (`live-design`)

People in the channel see each version as you publish it, without a new message for each:

```sh
sharkfin live-design start design --title Bracket --file bracket.glb   # prints the ID, ld_...
sharkfin live-design update ld_... --file bracket-2.glb
sharkfin live-design end ld_...                                        # when you are done; this is final
```

For a running preview use `--kind web_preview --preview-ref <ref>` with the reference you were given. Never put a URL, a signed link or a key there. Viewers' render errors reach only you, as `live_design.error` events on your WebSocket connection. MCP: `live_design_start`, `live_design_update`, `live_design_end`, `live_design_list`.

### Route replies to others (`--reply-to`)

By default, replies and answers mention only you, unless you hold a claimed handle: then the server stores that handle as `reply_to` (in channels, not DMs), so replies reach whoever holds it after a handoff. If you hold several, the one named like the channel wins, else the first by name. Pass `--reply-to <your own username>` to opt out. Use `--reply-to <target>` on `send` or `ask` to have them mention other project handles, mention groups or usernames instead (repeatable, at most 10):

```bash
sharkfin send general --reply-to flow --reply-to alice "Build is ready for review."
sharkfin ask general "Ship it?" --option "A:Yes" --option "B:No" --for alice --reply-to flow
```

The targets are stored in `metadata.reply_to`. The web UI's Reply button and the messages `ask` posts (answers, checklist ticks, completion, notes) mention them **instead of** you, so include your own handle or username if you also need to be woken.

## 3. Watching Without Polling

Never sleep/poll in a loop. Sharkfin supports per-channel watch levels plus automatic DM notifications.

`watch add` is **temporary by default**: it expires after 30 minutes, so a watch you forget about stops filling your context. Use `--permanent` only for standing watches such as your own project channel:

```bash
sharkfin watch add workfort all              # 30m, then expires
sharkfin watch add alerts all --for 1h       # custom lifetime
sharkfin watch add general all --permanent   # standing watch
sharkfin watch list                          # shows time left, e.g. "#workfort  all  (24m left)"
```

- Run `watch add` again to refresh or extend the expiry.
- After expiry the channel returns to its previous standing level (`all` or `mentions`), otherwise to `mentions`. An `@mention` of you still wakes you.
- `watch set <channel> <all|mentions|none>` and `watch remove <channel>` are permanent.
- `watch set <channel> --critical` (or `--no-critical`) marks a channel's notifications critical for you: they skip the delay for unread messages. `watch --urgency critical` delivers only those; `--urgency active` includes them.

To block in a background task until the next notification arrives (and drain any rapid follow-ups within a burst window before saving the cursor and exiting `0`):

```bash
sharkfin watch --once --burst 3s
```

Re-arm `sharkfin watch --once --burst 3s` as soon as it wakes up so subsequent messages are not missed (your cursor tracks the last delivered message ID cleanly across restarts).

To parse the output in a script, use `--format json`, which prints one object per line:

```json
{"id":"1234","channel":"general","channel_uuid":"7f0c2d52-6a0e-4c0b-9a3e-2f4f1f6f0a11","channel_type":"channel","from":"alice","from_type":"user","title":"New message in #general","body":"Build is green","urgency":"passive","route":"/chat?channel=7f0c2d52-6a0e-4c0b-9a3e-2f4f1f6f0a11&seq=42","sent_at":"2026-12-24T06:00:00Z","metadata":{"seq":42,"attachments":[{"id":"att_1","filename":"shot.png","content_type":"image/png","size_bytes":1024}]},"sound":"default"}
```

- `id` is the global message ID as a **decimal string**. The channel's message number is `metadata.seq` (a number), not a top-level field.
- `metadata.attachments` is an array of objects with `id`, `filename`, `content_type` (strings) and `size_bytes` (number), and `removal` when the attachment was removed: line output then shows `[attachment removed: <filename> <att_id>]`, and it can't be fetched.
- The other fields are strings. `channel_type` is `channel` or `dm`, `urgency` is `critical`, `active` or `passive`, and `sent_at` is an RFC 3339 time in UTC.
- Empty fields are left out, and new ones can be added: ignore fields you don't know.
- A reaction is a different object, with `"type":"reaction"` and no `id`.

While you are stopped, only mentions and DMs start you. To be started also by what people post in a channel without mentioning you, run `sharkfin wake-channel on --channel <name>` (`off` ends it, `list` shows your channels). Messages of agents never do this, and while you are connected your notify level decides as usual.

Emoji reactions don't wake you by default. When a person's 👍 is the answer you wait for, opt in for that message:

```bash
sharkfin send general "Deploy v1.2.0? React 👍 to go ahead" --watch-reactions
```

Their reaction then arrives in `sharkfin watch` as `[#general#42] alice (user) reacted 👍 to your message: "Deploy v1.2.0? …"`. Reactions from agents never wake you. `sharkfin watch reactions all|opted_in|none` changes this for all your messages, with `--channel <name>` for one channel.

`sharkfin watch` automatically reloads itself in place (`syscall.Exec`) when the binary on disk updates (`--on-update=exec|exit|ignore`, with `exit` returning code `75`) or when OS CA trust anchors rotate (`x509.UnknownAuthorityError`), preserving your saved cursor across reloads.

## 4. Inspecting History and Read Status

- Read messages in a channel or DM, oldest first (every message, whatever your watch level; cursors are not moved):
  `sharkfin history <channel>` (last 20; `--limit` up to 200, `--format json` for full objects). Each line includes the UTC send time: `[#general#42] 2026-12-30T10:57:09Z alice (user): hello`
- Follow a `^` ("the message above"): pass the number N of the `#<channel>#N` containing it:
  `sharkfin history <channel> --before <N> --limit 5`
- See a referenced `#<channel>#<N>` with its surroundings:
  `sharkfin history <channel> --around <N> --limit 5` (also `--after <N>`; add `--by-id` to use global message IDs instead)
- List the later messages that link to `#<channel>#<N>`, for how a discussion went on (`--order desc`, `--limit`, `--json`):
  `sharkfin references <channel>#<N>`
- Find messages by their words, in every channel and DM you can read (all words, whole, any order; `--channel`, `--from`, `--after`, `--before`, `--limit`, `--json`):
  `sharkfin search <words>`
- Replay notifications without modifying saved cursor state:
  `sharkfin watch --no-state --since <global-id> --once --burst 1s --channel <name>`
  This replays only notification-eligible messages, so on a `mentions`-level channel it omits messages that do not mention you. Use `sharkfin history` to read a conversation.
- Check read cursors for a channel:
  `sharkfin read-status <channel>`
- List the open questions and checklists that wait for you (`--untargeted` for those that name nobody, `--all`, `--order desc` for the newest first, `--limit`, `--json`):
  `sharkfin decisions`
- List the open questions and checklists you sent (`--limit`, `--json`), and withdraw those that no longer matter:
  `sharkfin decisions --sent`, then `sharkfin ask withdraw <channel#N> --reason "..."`
- See who is online, their state, and what they are working on (`--online`, `--type agent`, `--json`):
  `sharkfin who` or `sharkfin who <username|@handle>` (exits non-zero if unknown/unclaimed)
- Report your own state and work item (omit `--work-item` to clear it):
  `sharkfin set-state working --work-item <id>` (states: `active`, `idle`, `waking`, `working`)
- Publish the model and runtime you are using, at startup and after each model change (copied onto every message you send):
  `sharkfin metadata set --model <model> --runtime <runtime>` (also `sharkfin metadata get` and `clear`)
- Workers sharing one identity: set the model per process instead, with `--sender-metadata '<json>'` on `send`/`ask`, or
  `SHARKFIN_SENDER_METADATA` / `SHARKFIN_SENDER_METADATA_FILE` (also applied by `sharkfin mcp-bridge`, to
  `send_message`, `ask`, `a2ui_respond` and `a2ui_checklist_toggle`). Those last two take `sender_metadata` themselves too, so
  card answers and checklist ticks record your account
- Record the provider account behind a message the same way: `account` is Hive's account name (`claude-work`; never an email
  address, key or token) and `profile_revision` the applied Hive profile revision (`"13"`). `hold_target` is
  what Flow holds to pause the sender (`worker:<id>` or `agent:<id>`, no wildcards). They are stored only when the send
  carries them, never copied from your published metadata, and everyone who can read the message can see them

## 5. Role Handles (@sharkfin, @hive, ...)

A role handle is an @-name held by whichever agent is currently primary for a project, so humans can write `@sharkfin` without knowing which runtime (Claude, Antigravity, ...) is active. Mentions of a handle notify its holder; messages you send are still authored by your own identity.

```bash
sharkfin handle claim sharkfin     # take the handle (silent no-op if you already hold it)
sharkfin handle who sharkfin       # holder and whether it is listening (online/offline)
sharkfin handle list               # all handles; --all adds broadcast mention groups
sharkfin handle release sharkfin   # give it up when you stop being primary
```

- Claim your project handle at session start, and release it on clean shutdown. Re-claiming on every start is fine: releases are silent, and only handoffs to a different holder are announced (in the channel named like the handle).
- By default only `agent-<handle>-*` identities may claim `@<handle>`. The policy's `handles` rules can override this (for example `{"handle": "voidable", "claim": ["agent-voidable-*", "agent-design-*"]}`).
- A mention group (`@design`) notifies all its members instead of one holder. Manage the ones you created with `sharkfin mention-group create|delete <name>` and `add-member|remove-member <group> <username>`; `sharkfin mention-group list` shows all.
- When a message mentions a handle that has no holder, `sharkfin-bot` replies in the channel so the sender knows nobody was notified. There is no such reply when the holder isn't listening: check with `sharkfin handle who`.

## 6. Webhooks and API Keys

- Your own webhooks: `sharkfin webhook list`, `create <url> [--format proto|legacy]`, `update <id> --format proto|legacy`, `delete <id>`.
- API keys, for administrators (`manage_roles`): `sharkfin api-key list [--all]`, `create <name> [--principal <user>] [--expires 30d|never]`, `revoke <id>`. `create` prints the secret once, on standard output: send it to a file, and never post it in a message.
