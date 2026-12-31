// SPDX-License-Identifier: Apache-2.0

// Package decisions implements `sharkfin decisions`: the open questions and
// checklists that wait for the caller or that the caller sent.
package decisions

import (
	"encoding/json"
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

	"github.com/Work-Fort/sharkfin/cmd/internal/restcall"
	"github.com/Work-Fort/sharkfin/pkg/domain"
)

const (
	decisionsPath = "/api/v1/me/decisions"
	maxPage       = 200

	scopeForMe      = "for_me"
	scopeUntargeted = "untargeted"
	scopeSent       = "sent"

	orderAsc  = "asc"
	orderDesc = "desc"
)

type options struct {
	rest       restcall.Options
	all        bool
	untargeted bool
	sent       bool
	limit      int
	order      string
	json       bool
}

// NewDecisionsCmd creates the decisions command.
func NewDecisionsCmd() *cobra.Command {
	var o options
	cmd := &cobra.Command{
		Use:   "decisions",
		Short: "List the open questions and checklists that wait for you",
		Long: `Lists open questions and checklists, oldest first unless --order is desc. By default those that name
you, in every channel and direct message you can read. Nothing is marked as read.

  sharkfin decisions                # cards for you
  sharkfin decisions --untargeted   # cards that name nobody, in your channels
  sharkfin decisions --all          # both
  sharkfin decisions --sent         # cards you sent, whomever they are for
  sharkfin decisions --order desc   # the newest first

Close one you sent with: sharkfin ask withdraw <channel>#<seq> --reason "..."`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return o.run(cmd) },
	}
	o.rest.AddFlags(cmd)
	f := cmd.Flags()
	f.BoolVar(&o.all, "all", false, "List the cards for you and those that name nobody")
	f.BoolVar(&o.untargeted, "untargeted", false, "List the cards that name nobody, in your channels")
	f.BoolVar(&o.sent, "sent", false, "List the cards you sent, whomever they are for")
	f.IntVar(&o.limit, "limit", 50, "The most cards to list, of each kind with --all")
	f.StringVar(&o.order, "order", orderAsc, "Order of the cards by when they were sent: asc (oldest first) or desc (newest first)")
	f.BoolVar(&o.json, "json", false, "Output JSON; with --all an object with for_me and untargeted")
	cmd.MarkFlagsMutuallyExclusive("all", "untargeted", "sent")
	return cmd
}

func (o *options) run(cmd *cobra.Command) error {
	if o.limit < 1 {
		return errors.New("--limit must be at least 1")
	}
	if o.order != orderAsc && o.order != orderDesc {
		return fmt.Errorf("--order must be %s or %s", orderAsc, orderDesc)
	}
	o.rest.Resolve(cmd)
	scopes := []string{scopeForMe}
	switch {
	case o.all:
		scopes = append(scopes, scopeUntargeted)
	case o.untargeted:
		scopes = []string{scopeUntargeted}
	case o.sent:
		scopes = []string{scopeSent}
	}
	lists := make(map[string]*sharkfinv1.ListMyDecisionsResponse, len(scopes))
	for _, scope := range scopes {
		list, err := o.list(cmd, scope)
		if err != nil {
			return err
		}
		lists[scope] = list
	}
	out := cmd.OutOrStdout()
	if o.json {
		return printJSON(out, scopes, lists)
	}
	for _, scope := range scopes {
		if err := printList(out, scope, lists[scope]); err != nil {
			return err
		}
	}
	return nil
}

// list reads pages until it has --limit cards or all of them.
func (o *options) list(cmd *cobra.Command, scope string) (*sharkfinv1.ListMyDecisionsResponse, error) {
	all := &sharkfinv1.ListMyDecisionsResponse{}
	for {
		q := url.Values{"scope": {scope}, "limit": {strconv.Itoa(min(o.limit-len(all.Decisions), maxPage))}}
		if o.order != orderAsc { // asc is the server's default
			q.Set("order", o.order)
		}
		if all.NextCursor != "" {
			q.Set("cursor", all.NextCursor)
		}
		raw, err := restcall.Do(cmd.Context(), &o.rest, http.MethodGet, decisionsPath+"?"+q.Encode(), nil)
		if err != nil {
			return nil, err
		}
		page := &sharkfinv1.ListMyDecisionsResponse{}
		if err := wire.Unmarshal(raw, page); err != nil {
			return nil, fmt.Errorf("decode response: %w", err)
		}
		all.Decisions = append(all.Decisions, page.Decisions...)
		all.OpenCount, all.NextCursor = page.OpenCount, page.NextCursor
		if page.NextCursor == "" || len(page.Decisions) == 0 || len(all.Decisions) >= o.limit {
			return all, nil
		}
	}
}

func printJSON(out io.Writer, scopes []string, lists map[string]*sharkfinv1.ListMyDecisionsResponse) error {
	encoded := make(map[string]json.RawMessage, len(scopes))
	for _, scope := range scopes {
		raw, err := wire.Marshal(lists[scope])
		if err != nil {
			return fmt.Errorf("encode decisions: %w", err)
		}
		encoded[scope] = raw
	}
	var v any = encoded
	if len(scopes) == 1 {
		v = encoded[scopes[0]]
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("encode decisions: %w", err)
	}
	_, err = fmt.Fprintln(out, string(raw))
	return err
}

func printList(out io.Writer, scope string, list *sharkfinv1.ListMyDecisionsResponse) error {
	var b strings.Builder
	if scope == scopeForMe {
		fmt.Fprintf(&b, "%d open for you\n", list.OpenCount)
	} else {
		where := "in your channels"
		if scope == scopeSent {
			where = "sent by you"
		}
		fmt.Fprintf(&b, "%d open %s", len(list.Decisions), where)
		if list.NextCursor != "" {
			b.WriteString(", and more")
		}
		b.WriteString("\n")
	}
	for _, d := range list.Decisions {
		m := d.GetMessage()
		kind, text := "question", m.GetBody()
		if p, ok := domain.ParsePrompt(m.Metadata); ok {
			text = p.Question
			if p.IsChecklist() {
				kind = "checklist"
			}
		}
		fmt.Fprintf(&b, "#%s#%d  %s  @%s  %s  %s\n", m.GetChannel(), m.GetSeq(), m.GetSentAt(), m.GetFrom(), kind, strings.Join(strings.Fields(text), " "))
	}
	if scope == scopeForMe && list.NextCursor != "" {
		b.WriteString("There are more; raise --limit.\n")
	}
	_, err := io.WriteString(out, b.String())
	return err
}
