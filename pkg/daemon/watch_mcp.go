// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/mark3labs/mcp-go/mcp"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

func (s *SharkfinMCP) handleWatchSet(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	level := strings.ToLower(strings.TrimSpace(req.GetString("level", "")))
	if !domain.ValidNotifyLevel(level) {
		return mcp.NewToolResultError("level must be one of: all, mentions, none"), nil
	}
	ttl := watchTTL{
		Duration:  req.GetString("duration", ""),
		ExpiresAt: req.GetString("expires_at", ""),
		Permanent: req.GetBool("permanent", false),
	}
	deadline, err := ttl.deadline(level, time.Now())
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	ident, err := s.store.GetIdentityByUsername(usernameFromCtx(ctx))
	if err != nil {
		return nil, fmt.Errorf("get identity: %w", err)
	}
	channel := req.GetString("channel", "")
	ch, err := s.store.GetChannelByRef(channel)
	if err != nil {
		return mcp.NewToolResultError("channel not found: " + channel), nil
	}
	if !checkPolicyChannelAccess(s.policy, callerFromCtx(ctx), ch.UUID, ch.Name, ch.Public, "read") {
		return mcp.NewToolResultError("permission denied by policy: read " + ch.Name), nil
	}
	if ch.Type == "dm" || !ch.Public {
		isMember, err := s.store.IsChannelMember(ch.ID, ident.ID)
		if err != nil {
			return nil, fmt.Errorf("check membership: %w", err)
		}
		if !isMember {
			if ch.Type == "dm" {
				return mcp.NewToolResultError("you are not a participant of this channel"), nil
			}
			return mcp.NewToolResultError("channel is private, requires an invite"), nil
		}
	}
	if err := applyNotifyLevel(s.store, ch.ID, ident.ID, level, deadline); err != nil {
		return nil, fmt.Errorf("set notify level: %w", err)
	}
	data, err := json.Marshal(notifyResult(ch.Name, level, deadline))
	if err != nil {
		return nil, fmt.Errorf("marshal result: %w", err)
	}
	return mcp.NewToolResultText(string(data)), nil
}

func (s *SharkfinMCP) handleWatchList(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	ident, err := s.store.GetIdentityByUsername(usernameFromCtx(ctx))
	if err != nil {
		return nil, fmt.Errorf("get identity: %w", err)
	}
	watches, err := s.store.ListChannelWatches(ident.ID)
	if err != nil {
		return nil, fmt.Errorf("list watches: %w", err)
	}
	includeMuted := req.GetBool("all", false)
	now := time.Now()
	out := make([]watchInfo, 0, len(watches))
	for _, cw := range watches {
		if !checkPolicyChannelAccess(s.policy, callerFromCtx(ctx), cw.ChannelUUID, cw.Channel, cw.Public, "read") {
			continue
		}
		if !includeMuted && cw.NotifyLevel == domain.NotifyNone {
			continue
		}
		out = append(out, newWatchInfo(cw, now))
	}
	data, err := json.Marshal(out)
	if err != nil {
		return nil, fmt.Errorf("marshal watches: %w", err)
	}
	return mcp.NewToolResultText(string(data)), nil
}
