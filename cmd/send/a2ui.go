// SPDX-License-Identifier: Apache-2.0
package send

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/Work-Fort/sharkfin/pkg/a2uicard"
)

// a2uiFlagUsage documents --a2ui on send.
const a2uiFlagUsage = `Attach an A2UI v1.0 card: a file, or '-' for stdin, holding a JSON array (or one message per line) with one createSurface, optionally followed by updateComponents and updateDataModel for the same surface. The message text is required. Basic catalog only; a Button may send an event to you (people's actions arrive as a message mentioning your reply handle; read the input with 'sharkfin card action <id>') or open an https or http address with openUrl; media only as "attachment:<filename>" naming a file given with --attach`

// a2uiHelp is appended to the send help.
const a2uiHelp = `

A2UI card (--a2ui): the server checks it against the official v1.0 schemas and
refuses what it cannot show, naming the code, surfaceId, JSON-pointer path and
reason. A card is one createSurface, optionally followed by updateComponents and
updateDataModel messages for the same surface; it is checked as built. No deleteSurface or function calls: A2UI 1.0 with the basic catalog; agent functions and custom catalogs are not supported (docs/a2ui-support.md). Text with --a2ui must be an
argument (stdin may hold the card). Use 'sharkfin ask' to ask a question. Change or close a card you
sent with 'sharkfin card update <channel#N> --a2ui update.json'.`

// readA2UI loads the card named by src ("-" is stdin) and returns it as a JSON
// array, so one-message-per-line input reaches the server in one piece.
func readA2UI(src string, stdin io.Reader) (json.RawMessage, error) {
	var b []byte
	var err error
	if src == "-" {
		b, err = io.ReadAll(io.LimitReader(stdin, a2uicard.MaxCardBytes+1))
	} else {
		b, err = os.ReadFile(src)
	}
	if err != nil {
		return nil, fmt.Errorf("--a2ui: %w", err)
	}
	if len(b) > a2uicard.MaxCardBytes {
		return nil, fmt.Errorf("--a2ui: card is larger than %d bytes", a2uicard.MaxCardBytes)
	}
	msgs, err := a2uicard.ParseMessages(b)
	if err != nil {
		return nil, fmt.Errorf("--a2ui: %w", err)
	}
	out, err := json.Marshal(msgs)
	if err != nil {
		return nil, fmt.Errorf("--a2ui: %w", err)
	}
	return out, nil
}

// loadA2UI returns the card for --a2ui, or nil when it is not set.
func loadA2UI(opts *sendOptions, body string) (json.RawMessage, error) {
	if opts.a2ui == "" {
		return nil, nil
	}
	if strings.TrimSpace(body) == "" {
		return nil, errors.New("--a2ui needs plain text as an argument: command line and MCP readers, search and notifications show it")
	}
	return readA2UI(opts.a2ui, opts.stdin)
}
