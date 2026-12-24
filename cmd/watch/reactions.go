// SPDX-License-Identifier: Apache-2.0
package watch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

const reactionWakesPath = "/api/v1/me/reaction-wakes"

// reactionLine is the --format json output for a reaction. It has no "id", so
// that readers which resume from message IDs don't mistake it for one.
type reactionLine struct {
	Type       string `json:"type"`
	ReactionID int64  `json:"reaction_id"`
	TargetID   int64  `json:"target_id"`
	TargetSeq  int64  `json:"target_seq"`
	Emoji      string `json:"emoji"`
	From       string `json:"from"`
	FromType   string `json:"from_type"`
	Channel    string `json:"channel"`

	channelType string
	excerpt     string
	urgency     string
}

// decodeReaction decodes the notification of a reaction; ok is false for
// other frames.
func decodeReaction(data []byte) (r reactionLine, ok bool) {
	var w struct {
		Channel     string `json:"channel"`
		ChannelType string `json:"channel_type"`
		From        string `json:"from"`
		FromType    string `json:"from_type"`
		Urgency     string `json:"urgency"`
		Metadata    struct {
			Kind          string    `json:"kind"`
			ReactionID    flexInt64 `json:"reaction_id"`
			Emoji         string    `json:"emoji"`
			TargetID      flexInt64 `json:"target_id"`
			TargetSeq     flexInt64 `json:"target_seq"`
			TargetExcerpt string    `json:"target_excerpt"`
		} `json:"metadata"`
	}
	if err := json.Unmarshal(data, &w); err != nil || w.Metadata.Kind != "reaction" {
		return reactionLine{}, false
	}
	return reactionLine{
		Type:        "reaction",
		ReactionID:  int64(w.Metadata.ReactionID),
		TargetID:    int64(w.Metadata.TargetID),
		TargetSeq:   int64(w.Metadata.TargetSeq),
		Emoji:       w.Metadata.Emoji,
		From:        w.From,
		FromType:    firstNonEmpty(w.FromType, "user"),
		Channel:     w.Channel,
		channelType: w.ChannelType,
		excerpt:     w.Metadata.TargetExcerpt,
		urgency:     w.Urgency,
	}, true
}

// decodeReactionCursor returns the reaction ID the server says to resume after.
func decodeReactionCursor(data []byte) (int64, bool) {
	var w struct {
		Type       string    `json:"type"`
		ReactionID flexInt64 `json:"reaction_id"`
	}
	if err := json.Unmarshal(data, &w); err != nil || w.Type != "reaction_cursor" {
		return 0, false
	}
	return int64(w.ReactionID), true
}

func (r reactionLine) matches(opts *watchOptions) bool {
	return matchesNotification(Notification{Channel: r.Channel, FromType: r.FromType, Urgency: r.urgency}, opts)
}

func (r reactionLine) format(opts *watchOptions) string {
	if opts.format == "json" {
		b, _ := json.Marshal(r)
		return string(b)
	}
	target := "#" + r.Channel
	if r.channelType == "dm" {
		target = "dm:" + r.Channel
	}
	prefix := ""
	if opts.prefix != "" {
		prefix = opts.prefix + " "
	}
	return fmt.Sprintf("%s[%s#%d] %s (%s) reacted %s to your message: \"%s\"",
		prefix, target, r.TargetSeq, r.From, r.FromType, r.Emoji, lineCollapse.Replace(r.excerpt))
}

func newWatchReactionsCmd(opts *watchOptions) *cobra.Command {
	var channel string
	cmd := &cobra.Command{
		Use:   "reactions [opted_in|all|none|default]",
		Short: "Show or set which reactions from people wake you",
		Long: `Sets which emoji reactions people leave on your messages wake your watch:

  opted_in  only on messages sent with 'sharkfin send --watch-reactions' (the default)
  all       on any of your messages
  none      never

With --channel the mode applies to that channel only; 'default' removes it
again. Reactions from agents and services never wake you, and neither do
reactions in a channel you muted. Without a mode, the current settings are shown.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			applyEnvDefaults(opts, cmd.OutOrStdout(), cmd.ErrOrStderr())
			ch := strings.TrimPrefix(strings.TrimSpace(channel), "#")
			if len(args) == 0 {
				if cmd.Flags().Changed("channel") {
					return errors.New("--channel needs a mode: opted_in, all, none or default")
				}
				return runWatchReactions(cmd.Context(), opts, http.MethodGet, nil)
			}
			if cmd.Flags().Changed("channel") && ch == "" {
				return errors.New("--channel is empty")
			}
			mode := strings.ToLower(strings.TrimSpace(args[0]))
			if !domain.ValidReactionWakeMode(mode) && (mode != "default" || ch == "") {
				return fmt.Errorf("invalid mode %q (want opted_in, all or none, or default with --channel)", args[0])
			}
			body := map[string]string{"mode": mode}
			if ch != "" {
				body["channel"] = ch
			}
			return runWatchReactions(cmd.Context(), opts, http.MethodPut, body)
		},
	}
	cmd.Flags().StringVar(&channel, "channel", "", "Set the mode for this channel only")
	return cmd
}

// runWatchReactions reads or changes the modes and prints the result.
func runWatchReactions(ctx context.Context, opts *watchOptions, method string, body map[string]string) error {
	if err := validateAuthOptions(opts); err != nil {
		return err
	}
	var payload any
	if body != nil {
		payload = body
	}
	raw, err := doWatchAPIRequest(ctx, opts, method, reactionWakesPath, "", payload)
	if err != nil {
		return err
	}
	var res struct {
		Mode     string            `json:"mode"`
		Channels map[string]string `json:"channels"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return fmt.Errorf("decode reaction wakes response: %w", err)
	}
	tw := tabwriter.NewWriter(opts.out, 0, 2, 2, ' ', 0)
	fmt.Fprintf(tw, "default\t%s\n", res.Mode)
	for _, name := range slices.Sorted(maps.Keys(res.Channels)) {
		fmt.Fprintf(tw, "#%s\t%s\n", name, res.Channels[name])
	}
	return tw.Flush()
}
