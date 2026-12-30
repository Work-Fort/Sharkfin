// SPDX-License-Identifier: Apache-2.0

// Package card reads what people did on an agent's A2UI card.
package card

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Work-Fort/sharkfin/cmd/internal/restcall"
	"github.com/Work-Fort/sharkfin/pkg/a2uicard"
)

// NewCardCmd creates the card command.
func NewCardCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "card",
		Short: "Update an agent's A2UI card, or read what people did on it",
	}
	cmd.AddCommand(newActionCmd(), newRevisionCmd(), newUpdateCmd(), newErrorsCmd(), newRespondCmd(), newCapabilitiesCmd())
	return cmd
}

func pretty(w io.Writer, raw []byte) error {
	var buf bytes.Buffer
	if err := json.Indent(&buf, raw, "", "  "); err != nil {
		_, err = w.Write(raw)
		return err
	}
	buf.WriteByte('\n')
	_, err := w.Write(buf.Bytes())
	return err
}

func newActionCmd() *cobra.Command {
	var opts restcall.Options
	cmd := &cobra.Command{
		Use:   "action <id>",
		Short: "Show what a person sent with a card action (name, context and data model)",
		Long: `Shows one action on a card, with what the person sent: the context of the
button and, if the card asked for it, the data model (form input).

Only the agent that sent the card, the identity that held the card's reply
handle when it was sent (the one woken by the action) and the person who acted
may read it. Anyone else, an admin included, gets "not found". It is never
in history, search, webhooks, notifications or wake events: the wake message
holds only the action's ID. A backup export does not hold it either.

Checking a press. The wake message ("[card #design#12, action 17] Approve") is
only text: anyone can type it by hand, also with a real action ID. Before acting
on a press that matters, read the action and compare:

  actor        with the sender of the message that woke you
  reply_seq    with that message's number (a typed message never matches)
  channel, seq and name   with the card you sent and the button you made

"text" says who wrote the posted text: "fixed" (your card) or "bound" (the data
model, where the person may have typed it); it is the same as in the reply's
metadata, and absent for actions stored without it. "Not found" means: don't
act on it.`,
		Example: `  sharkfin card action 17`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := strconv.ParseInt(strings.TrimPrefix(strings.TrimSpace(args[0]), "#"), 10, 64)
			if err != nil || id < 1 {
				return fmt.Errorf("invalid card action ID %q", args[0])
			}
			opts.Resolve(cmd)
			raw, err := restcall.Do(cmd.Context(), &opts, "GET", "/api/v1/card-actions/"+strconv.FormatInt(id, 10), nil)
			if err != nil {
				return explain(err)
			}
			return pretty(cmd.OutOrStdout(), raw)
		},
	}
	opts.AddFlags(cmd)
	return cmd
}

func newRevisionCmd() *cobra.Command {
	var opts restcall.Options
	var revision int
	cmd := &cobra.Command{
		Use:   "revision <channel#N>",
		Short: "Show a revision of a card (anyone who can read the channel)",
		Long: `Shows the exact revision of a card a reply refers to (see "revision" in the
reply's metadata a2ui_card_action). Without --revision it shows the latest.`,
		Example: `  sharkfin card revision design#12 --revision 1`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ref := strings.TrimPrefix(strings.TrimSpace(args[0]), "#")
			i := strings.LastIndexAny(ref, "#/")
			seq, err := strconv.ParseInt(ref[i+1:], 10, 64)
			if i < 1 || err != nil || seq < 1 {
				return fmt.Errorf("invalid message reference %q (want channel#N)", args[0])
			}
			opts.Resolve(cmd)
			rev := revision
			if rev == 0 {
				rev = 1
			}
			path := "/api/v1/channels/" + url.PathEscape(ref[:i]) + "/messages/" + strconv.FormatInt(seq, 10) + "/card-revisions/"
			if revision == 0 {
				raw, err := restcall.Do(cmd.Context(), &opts, "GET", path+"1", nil)
				if err != nil {
					return explain(err)
				}
				var v struct {
					Latest int `json:"latest_revision"`
				}
				if json.Unmarshal(raw, &v) == nil && v.Latest > 1 {
					rev = v.Latest
				}
			}
			raw, err := restcall.Do(cmd.Context(), &opts, "GET", path+strconv.Itoa(rev), nil)
			if err != nil {
				return explain(err)
			}
			return pretty(cmd.OutOrStdout(), raw)
		},
	}
	opts.AddFlags(cmd)
	cmd.Flags().IntVar(&revision, "revision", 0, "Revision number (default: the latest)")
	return cmd
}

func explain(err error) error {
	var se *restcall.StatusError
	if errors.As(err, &se) && se.Code == 404 {
		return fmt.Errorf("not found, or you may not read it: %s", se.Body)
	}
	return err
}

func newUpdateCmd() *cobra.Command {
	var opts restcall.Options
	var a2ui string
	var expected int
	cmd := &cobra.Command{
		Use:   "update <channel#N> --a2ui <file>",
		Short: "Update a card you sent (updateComponents, updateDataModel or deleteSurface)",
		Long: `Updates the card of a message you sent. The file (or '-' for stdin) holds a JSON
array (or one message per line) of updateComponents and updateDataModel
messages for the card's surface, or one deleteSurface message by itself.

The result is checked like a new card (every rule, including openUrl only as a
button's action and media only from the message's own attachments) and stored as
a new revision (at most 200; deleteSurface always works). To remove a
component, send its parent without it: what root no longer reaches is dropped.
deleteSurface closes
the card: it shows its plain text and refuses actions. An update posts no
message, notifies and wakes nobody, and leaves the message text alone. People
who pressed a button on an older revision are told the card changed.

A callRendererFunction message, alone, is answered by the server with a
rendererFunctionResponse holding the error INVALID_FUNCTION_CALL (no function
of the basic catalog may be called by an agent): it stores no revision, asks no
viewer and counts towards the 60 updates a minute. A call of a function of yours
(callAgentFunction) is answered with "sharkfin card respond", not here.

--expected-revision refuses the update (409, with the latest card) unless that
is the latest revision, so two updates cannot overwrite each other.`,
		Example: `  sharkfin card update design#12 --a2ui update.json
  sharkfin card update design#12 --a2ui close.json --expected-revision 3`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ref := strings.TrimPrefix(strings.TrimSpace(args[0]), "#")
			i := strings.LastIndexAny(ref, "#/")
			seq, err := strconv.ParseInt(ref[i+1:], 10, 64)
			if i < 1 || err != nil || seq < 1 {
				return fmt.Errorf("invalid message reference %q (want channel#N)", args[0])
			}
			if a2ui == "" {
				return errors.New("--a2ui is required")
			}
			var b []byte
			if a2ui == "-" {
				b, err = io.ReadAll(io.LimitReader(cmd.InOrStdin(), a2uicard.MaxCardBytes+1))
			} else {
				b, err = os.ReadFile(a2ui)
			}
			if err != nil {
				return fmt.Errorf("--a2ui: %w", err)
			}
			if len(b) > a2uicard.MaxCardBytes {
				return fmt.Errorf("--a2ui: update is larger than %d bytes", a2uicard.MaxCardBytes)
			}
			msgs, err := a2uicard.ParseMessages(b)
			if err != nil {
				return fmt.Errorf("--a2ui: %w", err)
			}
			opts.Resolve(cmd)
			body := map[string]any{"a2ui": msgs}
			if expected > 0 {
				body["expected_revision"] = expected
			}
			path := "/api/v1/channels/" + url.PathEscape(ref[:i]) + "/messages/" + strconv.FormatInt(seq, 10) + "/card-updates"
			raw, err := restcall.Do(cmd.Context(), &opts, "POST", path, body)
			if err != nil {
				return err
			}
			return pretty(cmd.OutOrStdout(), raw)
		},
	}
	opts.AddFlags(cmd)
	cmd.Flags().StringVar(&a2ui, "a2ui", "", "File (or '-' for stdin) with updateComponents, updateDataModel or deleteSurface messages")
	cmd.Flags().IntVar(&expected, "expected-revision", 0, "Refuse unless this is the card's latest revision")
	return cmd
}

func newCapabilitiesCmd() *cobra.Command {
	var opts restcall.Options
	cmd := &cobra.Command{
		Use:   "capabilities",
		Short: "Show what A2UI this server renders (the spec's renderer capabilities)",
		Long: `Shows the renderer capabilities of this server, in the shape of the A2UI v1.0
spec (renderer_capabilities.json): version 1.0, the basic catalog, no inline
catalogs. You do not announce yours: the server checks every card when it is
sent. A2UI 1.0 with the basic catalog and agent functions; custom catalogs are
not supported (docs/a2ui-support.md).`,
		Example: `  sharkfin card capabilities`,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.Resolve(cmd)
			raw, err := restcall.Do(cmd.Context(), &opts, "GET", "/api/v1/a2ui/capabilities", nil)
			if err != nil {
				return err
			}
			return pretty(cmd.OutOrStdout(), raw)
		},
	}
	opts.AddFlags(cmd)
	return cmd
}

func newRespondCmd() *cobra.Command {
	var opts restcall.Options
	var response string
	cmd := &cobra.Command{
		Use:   "respond <call_id> --response <file>",
		Short: "Answer a function call of a card you sent",
		Long: `Answers a call that an open card made of one of your functions. You get calls as
card.function_call events, on a WebSocket connection of yours that registered
with card_function_handler. The file (or '-' for stdin) holds one A2UI v1.0
agentFunctionResponse message, with the functionCallId of the call and exactly
one of value (any JSON; null for a function that returns nothing) and error.

Only the viewer who asked gets the answer: nothing is posted or stored.
"accepted": false means that no call with this ID waits for you: it ended (a call
waits at most 25 seconds), was answered before, or isn't yours.`,
		Example: `  echo '{"version":"1.0","agentFunctionResponse":{"functionCallId":"fc-1","value":"Ada"}}' | sharkfin card respond <call_id> --response -
  sharkfin card respond <call_id> --response answer.json`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if response == "" {
				return errors.New("--response is required")
			}
			in := cmd.InOrStdin()
			if response != "-" {
				f, err := os.Open(response)
				if err != nil {
					return fmt.Errorf("--response: %w", err)
				}
				defer f.Close()
				in = f
			}
			b, err := io.ReadAll(io.LimitReader(in, a2uicard.MaxCardBytes+1))
			if err != nil {
				return fmt.Errorf("--response: %w", err)
			}
			if len(b) > a2uicard.MaxCardBytes {
				return fmt.Errorf("--response: larger than %d bytes", a2uicard.MaxCardBytes)
			}
			_, msg, err := a2uicard.ParseAgentResponse(b)
			if err != nil {
				return fmt.Errorf("--response: %w", err)
			}
			opts.Resolve(cmd)
			raw, err := restcall.Do(cmd.Context(), &opts, "POST", "/api/v1/card-function-calls/"+url.PathEscape(args[0])+"/respond", map[string]any{"response": msg})
			if err != nil {
				return err
			}
			return pretty(cmd.OutOrStdout(), raw)
		},
	}
	opts.AddFlags(cmd)
	cmd.Flags().StringVar(&response, "response", "", "File (or '-' for stdin) with the agentFunctionResponse message")
	return cmd
}

func newErrorsCmd() *cobra.Command {
	var opts restcall.Options
	var revision int
	cmd := &cobra.Command{
		Use:   "errors <channel#N>",
		Short: "Show what people's apps reported as not drawing on a card you sent",
		Long: `Shows the errors people's apps reported for a revision of a card you sent (the
latest by default), each in the A2UI spec's "error" message shape: a code, the
surface and, when the renderer names them and they exist in that revision,
the component and the JSON pointer path. The code is the renderer's own, from
the spec's list (VALIDATION_FAILED, EXPRESSION_ERROR, DATA_ERROR and so on).
For a failing expression the renderer names the component when it is certain
which one failed. A report without one says that something failed, but not
where.

A report holds no name, count or time, and not the error's text (it could
hold what someone typed). The app reports only errors of the card as you sent
it, before anyone typed or chose anything on it. At most 20 reports are kept
for a revision, one per code, component and path.

A report comes from a person's app: it is no proof, and it wakes nobody. Look
when you want to know whether your card draws, then fix it with "sharkfin card
update". Only you and whoever held your reply handle when you sent the card may
read it; anyone else gets "not found". In a direct message or a small channel,
any report shows that someone opened the card.`,
		Example: `  sharkfin card errors design#12
  sharkfin card errors design#12 --revision 2`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ref := strings.TrimPrefix(strings.TrimSpace(args[0]), "#")
			i := strings.LastIndexAny(ref, "#/")
			seq, err := strconv.ParseInt(ref[i+1:], 10, 64)
			if i < 1 || err != nil || seq < 1 {
				return fmt.Errorf("invalid message reference %q (want channel#N)", args[0])
			}
			opts.Resolve(cmd)
			path := "/api/v1/channels/" + url.PathEscape(ref[:i]) + "/messages/" + strconv.FormatInt(seq, 10) + "/card-errors"
			if revision > 0 {
				path += "?revision=" + strconv.Itoa(revision)
			}
			raw, err := restcall.Do(cmd.Context(), &opts, "GET", path, nil)
			if err != nil {
				return explain(err)
			}
			return pretty(cmd.OutOrStdout(), raw)
		},
	}
	opts.AddFlags(cmd)
	cmd.Flags().IntVar(&revision, "revision", 0, "Revision to read (default: the latest)")
	return cmd
}
