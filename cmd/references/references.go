// SPDX-License-Identifier: Apache-2.0

// Package references implements `sharkfin references`: the later messages that link
// to a message.
package references

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/Work-Fort/Proto/wire"
	"github.com/spf13/cobra"

	"github.com/Work-Fort/sharkfin/cmd/internal/msgref"
	"github.com/Work-Fort/sharkfin/cmd/internal/restcall"
)

const maxPage = 200

type options struct {
	rest    restcall.Options
	channel string
	order   string
	limit   int
	json    bool
}

// NewReferencesCmd creates the references command.
func NewReferencesCmd() *cobra.Command {
	var o options
	cmd := &cobra.Command{
		Use:   "references <channel#N>",
		Short: "List the later messages that link to a message",
		Long: `Lists the messages after #channel#N that link to it, from every channel and
direct message you can read. Links in code don't count. Nothing is marked as read.`,
		Example: `  sharkfin references general#42
  sharkfin references general/42 --order desc --limit 5
  sharkfin references -c general 42 --json`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error { return o.run(cmd, args[0]) },
	}
	o.rest.AddFlags(cmd)
	f := cmd.Flags()
	f.StringVarP(&o.channel, "channel", "c", "", "Channel of the message, which is then given as its number")
	f.StringVar(&o.order, "order", "asc", "asc: oldest first; desc: newest first")
	f.IntVar(&o.limit, "limit", 50, "The most messages to list")
	f.BoolVar(&o.json, "json", false, "Output JSON")
	return cmd
}

func (o *options) run(cmd *cobra.Command, arg string) error {
	if o.limit < 1 {
		return errors.New("--limit must be at least 1")
	}
	if o.order != "asc" && o.order != "desc" {
		return errors.New("--order must be asc or desc")
	}
	target, err := msgref.Parse(arg, o.channel)
	if err != nil {
		return err
	}
	if target.Channel == "" {
		return fmt.Errorf("%q has no channel (want channel#N)", arg)
	}
	o.rest.Resolve(cmd)
	list, err := o.list(cmd, target)
	if err != nil {
		return err
	}
	if o.json {
		raw, err := wire.Marshal(list)
		if err != nil {
			return fmt.Errorf("encode references: %w", err)
		}
		_, err = fmt.Fprintln(cmd.OutOrStdout(), string(raw))
		return err
	}
	return printList(cmd.OutOrStdout(), list)
}

// list reads pages until it has --limit messages or all of them.
func (o *options) list(cmd *cobra.Command, target msgref.Target) (*sharkfinv1.ListMessageReferencesResponse, error) {
	var all *sharkfinv1.ListMessageReferencesResponse
	for {
		have := len(all.GetReferences())
		q := url.Values{"order": {o.order}, "limit": {strconv.Itoa(min(o.limit-have, maxPage))}}
		if c := all.GetNextCursor(); c != "" {
			q.Set("cursor", c)
		}
		raw, err := restcall.Do(cmd.Context(), &o.rest, http.MethodGet, target.APIPath()+"/references?"+q.Encode(), nil)
		if err != nil {
			return nil, err
		}
		page := &sharkfinv1.ListMessageReferencesResponse{}
		if err := wire.Unmarshal(raw, page); err != nil {
			return nil, fmt.Errorf("decode response: %w", err)
		}
		got := len(page.References)
		page.References = append(all.GetReferences(), page.References...)
		all = page
		if all.NextCursor == "" || got == 0 || len(all.References) >= o.limit {
			return all, nil
		}
	}
}

func printList(out io.Writer, list *sharkfinv1.ListMessageReferencesResponse) error {
	var b strings.Builder
	if len(list.References) == 0 {
		b.WriteString("No later messages link here.\n")
	}
	for _, r := range list.References {
		m := r.GetMessage()
		fmt.Fprintf(&b, "#%s#%d  %s  @%s  %s\n", m.GetChannel(), m.GetSeq(), m.GetSentAt(), m.GetFrom(), strings.Join(strings.Fields(m.GetBody()), " "))
	}
	if list.NextCursor != "" {
		b.WriteString("There are more; raise --limit.\n")
	}
	_, err := io.WriteString(out, b.String())
	return err
}
