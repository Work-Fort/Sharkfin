// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"context"
	"errors"
	"fmt"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/Work-Fort/Proto/wire"
	"github.com/mark3labs/mcp-go/mcp"
	"google.golang.org/protobuf/proto"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

func newLiveDesignStartTool() mcp.Tool {
	return mcp.NewTool("live_design_start",
		mcp.WithDescription("Show a design in a channel while you work on it. Posts a message that announces it and returns the session; publish each new version with live_design_update and finish with live_design_end. Viewers' render errors reach only you, as live_design.error events on your WebSocket connections."),
		mcp.WithString("channel", mcp.Required(), mcp.Description("Channel name or UUID")),
		mcp.WithString("title", mcp.Required(), mcp.Description("Short title, at most 200 characters")),
		mcp.WithString("kind", mcp.Required(), mcp.Enum(domain.LiveDesignArtifact, domain.LiveDesignWebPreview, domain.LiveDesignCAD), mcp.Description("artifact: a file, in attachment_id; web_preview and cad_live: a running preview, in preview_ref")),
		mcp.WithString("attachment_id", mcp.Description("For artifact: your upload to this channel, or a file already sent in it")),
		mcp.WithString("preview_ref", mcp.Description("For web_preview and cad_live: the opaque reference of a preview that the Fort authorized. Never a URL or a credential")),
		mcp.WithString("message", mcp.Description("Text of the message that announces it (default: the title)")),
	)
}

func newLiveDesignUpdateTool() mcp.Tool {
	return mcp.NewTool("live_design_update",
		mcp.WithDescription("Publish a new revision of a live design you started. What you leave out stays as it is. Refused once the design has ended."),
		mcp.WithString("id", mcp.Required(), mcp.Description("The session ID (ld_...)")),
		mcp.WithNumber("revision", mcp.Description("Number of the new revision, higher than the current one; a lower or equal one is refused. Set it when uploads can overtake each other (default: the next number)")),
		mcp.WithString("title", mcp.Description("New title")),
		mcp.WithString("attachment_id", mcp.Description("New file of an artifact")),
		mcp.WithString("preview_ref", mcp.Description("New preview reference of a web_preview or cad_live")),
	)
}

func newLiveDesignEndTool() mcp.Tool {
	return mcp.NewTool("live_design_end",
		mcp.WithDescription("End a live design for good. For its owner, and for admins."),
		mcp.WithString("id", mcp.Required(), mcp.Description("The session ID (ld_...)")),
		mcp.WithString("ended_snapshot_attachment_id", mcp.Description("For web_preview and cad_live: a last still picture (PNG, JPEG, WebP or GIF) to show once the preview is gone")),
	)
}

func newLiveDesignListTool() mcp.Tool {
	return mcp.NewTool("live_design_list",
		mcp.WithDescription("List the live designs of a channel you can read: live ones first, then ended ones, the last updated first (at most 100)."),
		mcp.WithString("channel", mcp.Required(), mcp.Description("Channel name or UUID")),
	)
}

func (s *SharkfinMCP) liveDesigns() liveDesigns {
	return liveDesigns{store: s.store, policy: s.policy, hub: s.hub, media: s.media, handles: s.handles(), transport: transportMCP}
}

func (s *SharkfinMCP) liveDesignCaller(ctx context.Context) (liveDesignCaller, error) {
	identity, err := s.store.GetIdentityByUsername(usernameFromCtx(ctx))
	if err != nil {
		return liveDesignCaller{}, fmt.Errorf("get identity: %w", err)
	}
	return liveDesignCaller{callerFromCtx(ctx), identity}, nil
}

func liveDesignResult(m proto.Message, err error) (*mcp.CallToolResult, error) {
	var refused *liveDesignRefusal
	if errors.As(err, &refused) {
		return mcp.NewToolResultError(refused.message), nil
	}
	if err != nil {
		return nil, err
	}
	raw, err := wire.Marshal(m)
	if err != nil {
		return nil, fmt.Errorf("encode live design: %w", err)
	}
	return mcp.NewToolResultText(string(raw)), nil
}

func (s *SharkfinMCP) handleLiveDesignStart(ctx context.Context, call mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	who, err := s.liveDesignCaller(ctx)
	if err != nil {
		return nil, err
	}
	d, err := s.liveDesigns().start(who, &sharkfinv1.StartLiveDesignRequest{
		Channel: call.GetString("channel", ""), Title: call.GetString("title", ""), Kind: call.GetString("kind", ""),
		AttachmentId: call.GetString("attachment_id", ""), PreviewRef: call.GetString("preview_ref", ""), MessageBody: call.GetString("message", ""),
	})
	if err != nil {
		return liveDesignResult(nil, err)
	}
	return liveDesignResult(protoLiveDesign(d), nil)
}

func (s *SharkfinMCP) handleLiveDesignUpdate(ctx context.Context, call mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	who, err := s.liveDesignCaller(ctx)
	if err != nil {
		return nil, err
	}
	req := &sharkfinv1.PublishLiveDesignRevisionRequest{
		Title: optionalString(call, "title"), AttachmentId: optionalString(call, "attachment_id"), PreviewRef: optionalString(call, "preview_ref"),
	}
	if call.GetArguments()["revision"] != nil {
		revision, err := wholeNumber(call, "revision", 64)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		req.Revision = &revision
	}
	d, err := s.liveDesigns().publish(who, call.GetString("id", ""), req)
	if err != nil {
		return liveDesignResult(nil, err)
	}
	return liveDesignResult(protoLiveDesign(d), nil)
}

func (s *SharkfinMCP) handleLiveDesignEnd(ctx context.Context, call mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	who, err := s.liveDesignCaller(ctx)
	if err != nil {
		return nil, err
	}
	d, err := s.liveDesigns().end(who, call.GetString("id", ""), &sharkfinv1.EndLiveDesignRequest{
		EndedSnapshotAttachmentId: optionalString(call, "ended_snapshot_attachment_id"),
	})
	if err != nil {
		return liveDesignResult(nil, err)
	}
	return liveDesignResult(protoLiveDesign(d), nil)
}

func (s *SharkfinMCP) handleLiveDesignList(ctx context.Context, call mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	who, err := s.liveDesignCaller(ctx)
	if err != nil {
		return nil, err
	}
	ref := call.GetString("channel", "")
	ch, err := s.store.GetChannelByRef(ref)
	if err != nil {
		return mcp.NewToolResultError("channel not found: " + ref), nil
	}
	if ok, err := checkReadChannel(s.store, s.policy, who.Identity, ch, who.stored.ID); err != nil {
		return nil, err
	} else if !ok {
		return mcp.NewToolResultError("you are not a participant of this channel"), nil
	}
	out, err := s.liveDesigns().list(ch)
	return liveDesignResult(out, err)
}
