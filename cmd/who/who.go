// SPDX-License-Identifier: Apache-2.0

// Package who implements `sharkfin who [agent]`: live presence of users and
// agents (online status, state, work item, connections, last seen).
package who

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/Work-Fort/sharkfin/cmd/internal/restcall"
)

// Connections mirrors the daemon's presence connection counts.
type Connections struct {
	WS       int  `json:"ws"`
	Watch    int  `json:"watch"`
	Presence bool `json:"presence"`
}

// Entry mirrors the daemon's PresenceEntry.
type Entry struct {
	Username       string      `json:"username"`
	Type           string      `json:"type"`
	Online         bool        `json:"online"`
	State          string      `json:"state,omitempty"`
	WorkItem       string      `json:"work_item,omitempty"`
	LastSeen       *time.Time  `json:"last_seen,omitempty"`
	Connections    Connections `json:"connections"`
	ResolvedHandle string      `json:"resolved_handle,omitempty"`
}

type options struct {
	rest    restcall.Options
	online  bool
	typ     string
	jsonOut bool
	out     io.Writer
	now     func() time.Time
}

// NewWhoCmd creates the who command.
func NewWhoCmd() *cobra.Command {
	var opts options
	cmd := &cobra.Command{
		Use:   "who [agent]",
		Short: "Show who is online, their state, and what they are working on",
		Long: `Show live presence for users and agents.

  sharkfin who                     # everyone, online first
  sharkfin who --online --type agent
  sharkfin who agent-sharkfin-claude
  sharkfin who @sharkfin           # resolves a role handle to its holder

Exits non-zero when the named user or handle is unknown or unclaimed.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.rest.Resolve(cmd)
			if opts.out == nil {
				opts.out = cmd.OutOrStdout()
			}
			if opts.now == nil {
				opts.now = time.Now
			}
			if len(args) == 1 {
				return runOne(cmd.Context(), &opts, args[0])
			}
			return runList(cmd.Context(), &opts)
		},
	}
	opts.rest.AddFlags(cmd)
	f := cmd.Flags()
	f.BoolVar(&opts.online, "online", false, "Only show online users")
	f.StringVar(&opts.typ, "type", "", "Only show identities of this type: agent, user, or service")
	f.BoolVar(&opts.jsonOut, "json", false, "Output JSON")
	return cmd
}

func runList(ctx context.Context, opts *options) error {
	switch opts.typ {
	case "", "agent", "user", "service":
	default:
		return fmt.Errorf("invalid --type %q (want agent, user, or service)", opts.typ)
	}
	q := url.Values{}
	if opts.online {
		q.Set("online", "true")
	}
	if opts.typ != "" {
		q.Set("type", opts.typ)
	}
	path := "/api/v1/presence"
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	raw, err := restcall.Do(ctx, &opts.rest, http.MethodGet, path, nil)
	if err != nil {
		return err
	}
	var resp struct {
		Users []Entry `json:"users"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	SortEntries(resp.Users)
	if opts.jsonOut {
		return writeJSON(opts.out, resp)
	}
	tw := tabwriter.NewWriter(opts.out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "USERNAME\tTYPE\tSTATUS\tSTATE\tWORK_ITEM\tCONNECTIONS\tLAST_SEEN")
	for _, e := range resp.Users {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			e.Username, e.Type, status(e), dash(e.State), dash(e.WorkItem),
			connections(e.Connections), lastSeen(e.LastSeen, opts.now()))
	}
	return tw.Flush()
}

func runOne(ctx context.Context, opts *options, target string) error {
	target = strings.TrimPrefix(strings.TrimSpace(target), "@")
	if target == "" || strings.ContainsAny(target, "/?#") {
		return fmt.Errorf("invalid user or handle %q", target)
	}
	raw, err := restcall.Do(ctx, &opts.rest, http.MethodGet, "/api/v1/presence/"+target, nil)
	if err != nil {
		var se *restcall.StatusError
		if errors.As(err, &se) && se.Code == http.StatusNotFound {
			return fmt.Errorf("%s: %s", target, se.Body)
		}
		return err
	}
	var e Entry
	if err := json.Unmarshal(raw, &e); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	if opts.jsonOut {
		return writeJSON(opts.out, e)
	}
	name := e.Username
	if e.ResolvedHandle != "" {
		name = fmt.Sprintf("@%s → %s", e.ResolvedHandle, e.Username)
	}
	fmt.Fprintf(opts.out, "%s (%s): %s\n", name, e.Type, status(e))
	if e.State != "" {
		fmt.Fprintf(opts.out, "  state:       %s\n", e.State)
	}
	if e.WorkItem != "" {
		fmt.Fprintf(opts.out, "  work item:   %s\n", e.WorkItem)
	}
	fmt.Fprintf(opts.out, "  connections: %s\n", connections(e.Connections))
	fmt.Fprintf(opts.out, "  last seen:   %s\n", lastSeenLong(e.LastSeen, opts.now()))
	return nil
}

// SortEntries orders online users first, then alphabetically.
func SortEntries(es []Entry) {
	sort.SliceStable(es, func(i, j int) bool {
		if es[i].Online != es[j].Online {
			return es[i].Online
		}
		return es[i].Username < es[j].Username
	})
}

func status(e Entry) string {
	if e.Online {
		return "online"
	}
	return "offline"
}

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func connections(c Connections) string {
	var parts []string
	if c.WS > 0 {
		parts = append(parts, fmt.Sprintf("ws:%d", c.WS))
	}
	if c.Watch > 0 {
		parts = append(parts, fmt.Sprintf("watch:%d", c.Watch))
	}
	if c.Presence {
		parts = append(parts, "presence")
	}
	if len(parts) == 0 {
		return "-"
	}
	return strings.Join(parts, ",")
}

func lastSeen(t *time.Time, now time.Time) string {
	if t == nil {
		return "-"
	}
	return humanAgo(now.Sub(*t))
}

func lastSeenLong(t *time.Time, now time.Time) string {
	if t == nil {
		return "never (since daemon start)"
	}
	return fmt.Sprintf("%s (%s)", t.UTC().Format(time.RFC3339), humanAgo(now.Sub(*t)))
}

func humanAgo(d time.Duration) string {
	switch {
	case d < 0:
		d = 0
		fallthrough
	case d < time.Minute:
		return fmt.Sprintf("%ds ago", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}
