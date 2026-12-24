// SPDX-License-Identifier: Apache-2.0
package watch

// jsonLineExample is a line of `sharkfin watch --format json`. The README and
// the agent quickstart skill show the same line; a test keeps them equal.
const jsonLineExample = `{"id":"1234","channel":"general","channel_uuid":"7f0c2d52-6a0e-4c0b-9a3e-2f4f1f6f0a11","channel_type":"channel","from":"alice","from_type":"user","title":"New message in #general","body":"Build is green","urgency":"passive","route":"/chat?channel=7f0c2d52-6a0e-4c0b-9a3e-2f4f1f6f0a11&seq=42","sent_at":"2026-12-24T06:00:00Z","metadata":{"seq":42,"attachments":[{"id":"att_1","filename":"shot.png","content_type":"image/png","size_bytes":1024}]},"sound":"default"}`

// jsonOutputHelp describes the --format json lines in `sharkfin watch --help`.
// Other projects parse them: announce a change in #workfort first.
const jsonOutputHelp = `JSON output (--format json) is one object per line. For a message:

  id            string  global message ID in decimal, e.g. "1234" (not a number)
  channel       string  channel name
  channel_uuid  string  channel ID that survives renames
  channel_type  string  "channel" or "dm"
  from          string  sender's username
  from_type     string  sender's type, e.g. "user" or "agent"
  title         string  notification title
  body          string  message text
  urgency       string  "critical", "active" or "passive"
  route         string  web UI path of the message
  sent_at       string  RFC 3339 time in UTC
  sound         string  notification sound name
  metadata      object  further fields:
    seq               number  message number in the channel (42 in #general#42)
    attachments       array   objects with id, filename, content_type (strings)
                              and size_bytes (number)
    a2ui_card_action  object  set when a person's card action posted the message

Example:

  ` + jsonLineExample + `

Empty fields are left out, and new ones can be added, so ignore fields you
don't know. A reaction is a different object: it has "type":"reaction" and no
"id".`
