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
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Work-Fort/sharkfin/cmd/internal/restcall"
)

// NewCardCmd creates the card command.
func NewCardCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "card",
		Short: "Read what people did on an agent's A2UI card",
	}
	cmd.AddCommand(newActionCmd(), newRevisionCmd())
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
holds only the action's ID. Whoever can export a backup can read it there.`,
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
