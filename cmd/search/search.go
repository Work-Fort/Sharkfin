// SPDX-License-Identifier: Apache-2.0

// Package search implements `sharkfin search`: messages by their words, in every
// channel and direct message the caller can read.
package search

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

	"github.com/Work-Fort/sharkfin/cmd/internal/restcall"
)

const (
	searchPath = "/api/v1/messages/search"
	maxPage    = 100
)

type options struct {
	rest    restcall.Options
	channel string
	from    string
	after   string
	before  string
	cursor  string
	limit   int
	json    bool
}

// NewSearchCmd creates the search command.
func NewSearchCmd() *cobra.Command {
	var o options
	cmd := &cobra.Command{
		Use:   "search <words>...",
		Short: "Find messages by their words",
		Long: `Finds messages in every channel and direct message you can read, newest first.
A message matches when it has all of the words, whole and in any order. There are
no operators. Nothing is marked as read.

  sharkfin search deploy failed
  sharkfin search wi_12ab --channel general --from alice
  sharkfin search release --after 2026-12-01T00:00:00Z --before 2026-12-08T00:00:00Z`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error { return o.run(cmd, strings.Join(args, " ")) },
	}
	o.rest.AddFlags(cmd)
	f := cmd.Flags()
	f.StringVar(&o.channel, "channel", "", "Only this channel or direct message: its current name or UUID")
	f.StringVar(&o.from, "from", "", "Only messages of this username")
	f.StringVar(&o.after, "after", "", "Only messages later than this time, in UTC, such as 2026-12-01T09:00:00Z")
	f.StringVar(&o.before, "before", "", "Only messages earlier than this time, in UTC, such as 2026-12-01T09:00:00Z")
	f.StringVar(&o.cursor, "cursor", "", "Continue after an earlier search with the same words and filters: its next_cursor")
	f.IntVar(&o.limit, "limit", 25, "The most messages to list")
	f.BoolVar(&o.json, "json", false, "Output JSON")
	return cmd
}

func (o *options) run(cmd *cobra.Command, words string) error {
	if o.limit < 1 {
		return errors.New("--limit must be at least 1")
	}
	o.rest.Resolve(cmd)
	found, err := o.search(cmd, words)
	if err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	if o.json {
		raw := []byte(`{"results":[]}`)
		if len(found.Results) > 0 {
			if raw, err = wire.Marshal(found); err != nil {
				return fmt.Errorf("encode results: %w", err)
			}
		}
		_, err = fmt.Fprintln(out, string(raw))
		return err
	}
	return printResults(out, found)
}

// search reads pages until it has --limit messages or all of them.
func (o *options) search(cmd *cobra.Command, words string) (*sharkfinv1.SearchMessagesResponse, error) {
	all := &sharkfinv1.SearchMessagesResponse{NextCursor: o.cursor}
	for {
		q := url.Values{"q": {words}, "limit": {strconv.Itoa(min(o.limit-len(all.Results), maxPage))}}
		for name, value := range map[string]string{
			"channel": strings.TrimPrefix(o.channel, "#"), "from": strings.TrimPrefix(o.from, "@"),
			"after": o.after, "before": o.before, "cursor": all.NextCursor,
		} {
			if value != "" {
				q.Set(name, value)
			}
		}
		raw, err := restcall.Do(cmd.Context(), &o.rest, http.MethodGet, searchPath+"?"+q.Encode(), nil)
		if err != nil {
			return nil, err
		}
		page := &sharkfinv1.SearchMessagesResponse{}
		if err := wire.Unmarshal(raw, page); err != nil {
			return nil, fmt.Errorf("decode response: %w", err)
		}
		all.Results = append(all.Results, page.Results...)
		all.NextCursor = page.NextCursor
		if page.NextCursor == "" || len(page.Results) == 0 || len(all.Results) >= o.limit {
			return all, nil
		}
	}
}

func printResults(out io.Writer, found *sharkfinv1.SearchMessagesResponse) error {
	var b strings.Builder
	if len(found.Results) == 0 {
		b.WriteString("No matching messages.\n")
	}
	for _, hit := range found.Results {
		m := hit.GetMessage()
		fmt.Fprintf(&b, "#%s#%d  %s  @%s  %s\n", m.GetChannel(), m.GetSeq(), m.GetSentAt(), m.GetFrom(), hit.GetSnippet())
	}
	if found.NextCursor != "" {
		b.WriteString("There are more; raise --limit.\n")
	}
	_, err := io.WriteString(out, b.String())
	return err
}
