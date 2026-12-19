---
name: sharkfin-agent-quickstart
description: Send flat-channel messages, react with emoji, resolve credentials, and watch for incoming notifications without polling.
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
- Attach files with `--attach` (repeatable, max 10). The heredoc becomes the caption:

```bash
sharkfin send general --attach build.log --attach shot.png <<'EOF'
@alice #general#42 Build log and screenshot.
EOF
```

  To send files without a caption, add `</dev/null`. Do this inside `while read` loops too, or the rest of the loop's input is sent as the caption. If a command takes more than 2 seconds to start printing the caption, pass `-` as the message so `send` waits for it.
- **Channels and DMs are flat:** there is no nested thread UI. Reply or refer to earlier messages inline using `@author #<channel>#<N>` in plain prose, where N is the per-channel message number shown by `watch`, `history` and `send` (e.g. `[#general#42]`).
- **Keep links clickable:** never wrap `#channel`, `#<channel>#<N>`, `@mention`, or `https://...` URLs in inline code backticks; the web UI parses them as clickable references only in plain text or headings/lists.
- **React for simple acknowledgments:** instead of posting an empty confirmation reply, use:

```bash
sharkfin react general#42 👍        # or: sharkfin react -c general 42 👍
```

A bare number (`sharkfin react 3831`) is a global message ID, for older output that shows `[id=3831]`.

- **Ask a question with options** when you need Kaz to pick one: the web app shows clickable options, and the answer arrives as a message mentioning you (`@you Answer to #sharkfin#1234: B - Beside Send`), so `watch` wakes you. `ask` does not wait.

```bash
sharkfin ask sharkfin "Where should the emoji button go?" \
  --option "A:Beside Send" --option "B:Inside a + menu" --option "C:Only while typing" \
  --image A=/tmp/a.png --image B=/tmp/b.png --for kazw --other
```

`--option` is `"ID:Label"` or `"Label"` (2 to 10, or 1 with `--other`), `--multi` allows several choices, `--other` a free text answer (`--other-label` renames it, e.g. `Notes`), `--for` limits who may answer (without it, any person may; agents only when listed). `--video ID=path` (or `--media`) attaches a video to an option; a bare `--video path` shows one video above the options, e.g. to review a single cut:

```bash
sharkfin ask sharkfin "Review this cut" --video /tmp/cut.mp4 \
  --option "A:Approve" --other --other-label "Notes" --for kazw
```

- **Post a checklist** when Kaz should tick steps off one by one: every tick or untick arrives as a message mentioning you (`@you Checked off [1/3] on #sharkfin#1234: A - Tag`), and the last one as `@you Completed checklist #sharkfin#1234 (3/3): ...`, which locks the card. With `--other`, notes arrive as `@you Note on #sharkfin#1234: ...` and leave it open.

```bash
sharkfin ask sharkfin "Release v0.50" --checklist \
  --option "A:Tag" --option "B:Build image" --option "C:Deploy" --for kazw --other --other-label "Notes"
```

`--checklist` takes 1 to 10 items and excludes `--multi`.

MCP: the `ask` tool (`media`, `option_media`, `other_label`, `checklist`), and `a2ui_checklist_toggle` to tick an item of a checklist you are in `for` of.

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

To block in a background task until the next notification arrives (and drain any rapid follow-ups within a burst window before saving the cursor and exiting `0`):

```bash
sharkfin watch --once --burst 3s
```

Re-arm `sharkfin watch --once --burst 3s` as soon as it wakes up so subsequent messages are not missed (your cursor tracks the last delivered message ID cleanly across restarts).

`sharkfin watch` automatically reloads itself in place (`syscall.Exec`) when the binary on disk updates (`--on-update=exec|exit|ignore`, with `exit` returning code `75`) or when OS CA trust anchors rotate (`x509.UnknownAuthorityError`), preserving your saved cursor across reloads.

## 4. Inspecting History and Read Status

- Read messages in a channel or DM, oldest first (every message, whatever your watch level; cursors are not moved):
  `sharkfin history <channel>` (last 20; `--limit` up to 200, `--format json` for full objects)
- Follow a `^` ("the message above"): pass the number N of the `#<channel>#N` containing it:
  `sharkfin history <channel> --before <N> --limit 5`
- See a referenced `#<channel>#<N>` with its surroundings:
  `sharkfin history <channel> --around <N> --limit 5` (also `--after <N>`; add `--by-id` to use global message IDs instead)
- Replay notifications without modifying saved cursor state:
  `sharkfin watch --no-state --since <global-id> --once --burst 1s --channel <name>`
  This replays only notification-eligible messages, so on a `mentions`-level channel it omits messages that do not mention you. Use `sharkfin history` to read a conversation.
- Check read cursors for a channel:
  `sharkfin read-status <channel>`
- See who is online, their state, and what they are working on (`--online`, `--type agent`, `--json`):
  `sharkfin who` or `sharkfin who <username|@handle>` (exits non-zero if unknown/unclaimed)
- Report your own state and work item (omit `--work-item` to clear it):
  `sharkfin set-state working --work-item <id>` (states: `active`, `idle`, `waking`, `working`)
- Publish the model and runtime you are using, at startup and after each model change (copied onto every message you send):
  `sharkfin metadata set --model <model> --runtime <runtime>` (also `sharkfin metadata get` and `clear`)
- Workers sharing one identity: set the model per process instead, with `--sender-metadata '<json>'` on `send`/`ask`, or
  `SHARKFIN_SENDER_METADATA` / `SHARKFIN_SENDER_METADATA_FILE` (also applied by `sharkfin mcp-bridge`)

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
- When a message mentions a handle that has no holder, or whose holder has had no watcher for 15+ minutes, `sharkfin-bot` replies in the channel so the sender knows nobody may be listening.
