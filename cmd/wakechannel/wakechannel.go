// SPDX-License-Identifier: Apache-2.0

// Package wakechannel implements `sharkfin wake-channel`: which channels wake
// an agent when a person posts there while it is offline.
package wakechannel

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/Work-Fort/Proto/wire"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/proto"

	"github.com/Work-Fort/sharkfin/cmd/internal/restcall"
)

const (
	selfPath = "/api/v1/me/wake-channels"
	pageSize = "200"
)

type options struct {
	rest    restcall.Options
	channel string
	agent   string
	json    bool
}

// NewWakeChannelCmd creates the wake-channel command.
func NewWakeChannelCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "wake-channel",
		Short: "Choose the channels that wake an agent",
		Long: `Chooses the channels where a person's post wakes an agent while it is offline,
without a mention. It is off by default and changes no watch or notification level.

An agent does this for itself. An operator (manage_roles) does it for others with
--channel and --agent.

  sharkfin wake-channel list
  sharkfin wake-channel on sharkfin
  sharkfin wake-channel off sharkfin
  sharkfin wake-channel list --channel sharkfin
  sharkfin wake-channel on --channel sharkfin --agent sharkfin-lead`,
		Args: cobra.NoArgs,
	}
	cmd.AddCommand(newListCmd(), newSwitchCmd("on", "Let a channel wake an agent", http.MethodPut),
		newSwitchCmd("off", "Stop a channel from waking an agent", http.MethodDelete))
	return cmd
}

func ref(s string) string { return strings.TrimPrefix(strings.TrimSpace(s), "#") }

func agentsPath(channel string) string {
	return "/api/v1/channels/" + url.PathEscape(ref(channel)) + "/wake-agents"
}

func newListCmd() *cobra.Command {
	var o options
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List the channels that wake you, or with --channel the agents it wakes",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			o.rest.Resolve(cmd)
			if cmd.Flags().Changed("channel") {
				if ref(o.channel) == "" {
					return errors.New("--channel must not be empty")
				}
				return o.listAgents(cmd)
			}
			return o.listChannels(cmd)
		},
	}
	o.rest.AddFlags(cmd)
	cmd.Flags().StringVar(&o.channel, "channel", "", "List the agents that this channel wakes (operators)")
	cmd.Flags().BoolVar(&o.json, "json", false, "Output JSON")
	return cmd
}

// page reads one page of a list into m.
func (o *options) page(cmd *cobra.Command, path, cursor string, m proto.Message) error {
	q := url.Values{"limit": {pageSize}}
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	return o.call(cmd, http.MethodGet, path+"?"+q.Encode(), m)
}

func (o *options) call(cmd *cobra.Command, method, path string, m proto.Message) error {
	raw, err := restcall.Do(cmd.Context(), &o.rest, method, path, nil)
	if err != nil || m == nil {
		return err
	}
	if err := wire.Unmarshal(raw, m); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	return nil
}

func (o *options) listChannels(cmd *cobra.Command) error {
	all := &sharkfinv1.ListWakeChannelsResponse{}
	for {
		page := &sharkfinv1.ListWakeChannelsResponse{}
		if err := o.page(cmd, selfPath, all.NextCursor, page); err != nil {
			return err
		}
		all.Channels = append(all.Channels, page.Channels...)
		if all.NextCursor = page.NextCursor; all.NextCursor == "" {
			break
		}
	}
	if o.json {
		return printJSON(cmd.OutOrStdout(), all)
	}
	var b strings.Builder
	if len(all.Channels) == 0 {
		b.WriteString("No channels wake you.\n")
	}
	for _, ch := range all.Channels {
		fmt.Fprintf(&b, "#%s  since %s", ch.GetChannel(), ch.GetCreatedAt().AsTime().Format(time.RFC3339))
		if ch.GetArchived() {
			b.WriteString("  (archived)")
		}
		b.WriteString("\n")
	}
	_, err := io.WriteString(cmd.OutOrStdout(), b.String())
	return err
}

func (o *options) listAgents(cmd *cobra.Command) error {
	all := &sharkfinv1.ListWakeAgentsResponse{}
	for {
		page := &sharkfinv1.ListWakeAgentsResponse{}
		if err := o.page(cmd, agentsPath(o.channel), all.NextCursor, page); err != nil {
			return err
		}
		all.Agents = append(all.Agents, page.Agents...)
		if all.NextCursor = page.NextCursor; all.NextCursor == "" {
			break
		}
	}
	if o.json {
		return printJSON(cmd.OutOrStdout(), all)
	}
	var b strings.Builder
	if len(all.Agents) == 0 {
		fmt.Fprintf(&b, "#%s wakes no agents.\n", ref(o.channel))
	}
	for _, a := range all.Agents {
		fmt.Fprintf(&b, "@%s  since %s", a.GetUsername(), a.GetCreatedAt().AsTime().Format(time.RFC3339))
		if !a.GetEligible() {
			b.WriteString("  (no longer eligible)")
		}
		b.WriteString("\n")
	}
	_, err := io.WriteString(cmd.OutOrStdout(), b.String())
	return err
}

func printJSON(out io.Writer, m proto.Message) error {
	raw, err := wire.Marshal(m)
	if err != nil {
		return fmt.Errorf("encode response: %w", err)
	}
	_, err = fmt.Fprintln(out, string(raw))
	return err
}

func newSwitchCmd(name, short, method string) *cobra.Command {
	var o options
	cmd := &cobra.Command{
		Use:   name + " [<channel>]",
		Short: short,
		Long:  short + ": yourself, or with --channel and --agent another one. A channel is a name or UUID.",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			channel := o.channel
			if len(args) == 1 {
				if channel != "" {
					return errors.New("give the channel once: as an argument or with --channel")
				}
				channel = args[0]
			}
			if channel = ref(channel); channel == "" {
				return errors.New("a channel is required")
			}
			agent := strings.TrimPrefix(strings.TrimSpace(o.agent), "@")
			if cmd.Flags().Changed("agent") && agent == "" {
				return errors.New("--agent must not be empty")
			}
			path, who := selfPath+"/"+url.PathEscape(channel), "you"
			if agent != "" {
				path, who = agentsPath(channel)+"/"+url.PathEscape(agent), "@"+agent
			}
			o.rest.Resolve(cmd)
			if err := o.call(cmd, method, path, nil); err != nil {
				return err
			}
			verb := "wakes"
			if method == http.MethodDelete {
				verb = "no longer wakes"
			}
			_, err := fmt.Fprintf(cmd.OutOrStdout(), "#%s %s %s\n", channel, verb, who)
			return err
		},
	}
	o.rest.AddFlags(cmd)
	cmd.Flags().StringVar(&o.channel, "channel", "", "The channel, instead of the argument")
	cmd.Flags().StringVar(&o.agent, "agent", "", "Change this agent instead of yourself (operators)")
	return cmd
}
