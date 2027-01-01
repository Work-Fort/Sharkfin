// SPDX-License-Identifier: Apache-2.0

// Package livedesign implements `sharkfin live-design`: designs shown in a
// channel while someone works on them.
package livedesign

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/Work-Fort/Proto/wire"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/proto"

	"github.com/Work-Fort/sharkfin/cmd/internal/restcall"
)

const (
	designsPath  = "/api/v1/live-designs"
	kindArtifact = "artifact"
)

type options struct {
	rest       restcall.Options
	json       bool
	title      string
	kind       string
	attachment string
	file       string
	previewRef string
	message    string
	revision   int64
}

// NewLiveDesignCmd creates the live-design command group.
func NewLiveDesignCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "live-design",
		Short: "Show a design in a channel while you work on it",
		Long: `A live design is a file or a running preview that people in a channel see change
while you work on it. Start one, publish each new version, and end it:

  sharkfin live-design start design --title Bracket --file bracket.glb
  sharkfin live-design update ld_... --file bracket-2.glb
  sharkfin live-design end ld_...`,
	}
	cmd.AddCommand(newStartCmd(), newUpdateCmd(), newEndCmd(), newListCmd(), newGetCmd())
	return cmd
}

func (o *options) addFlags(cmd *cobra.Command) *cobra.Command {
	o.rest.AddFlags(cmd)
	cmd.Flags().BoolVar(&o.json, "json", false, "Output JSON")
	return cmd
}

func (o *options) addFileFlags(cmd *cobra.Command) {
	cmd.Flags().StringVar(&o.attachment, "attachment", "", "ID of an attachment in the channel (att_...)")
	cmd.Flags().StringVar(&o.file, "file", "", "File to upload and use")
	cmd.MarkFlagsMutuallyExclusive("attachment", "file")
}

func newStartCmd() *cobra.Command {
	var o options
	cmd := &cobra.Command{
		Use:   "start <channel>",
		Short: "Start a live design and announce it in the channel",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			o.rest.Resolve(cmd)
			channel := strings.TrimPrefix(args[0], "#")
			if o.kind == kindArtifact && o.attachment == "" && o.file == "" {
				return errors.New("an artifact needs --file or --attachment")
			}
			if o.kind != kindArtifact && (o.attachment != "" || o.file != "") {
				return fmt.Errorf("--kind %s takes --preview-ref, not a file", o.kind)
			}
			attachment, err := o.source(cmd, channel)
			if err != nil {
				return err
			}
			return o.call(cmd, http.MethodPost, designsPath, &sharkfinv1.StartLiveDesignRequest{
				Channel: channel, Title: o.title, Kind: o.kind, AttachmentId: attachment, PreviewRef: o.previewRef, MessageBody: o.message,
			})
		},
	}
	o.addFlags(cmd)
	o.addFileFlags(cmd)
	f := cmd.Flags()
	f.StringVar(&o.title, "title", "", "Title of the design (required)")
	f.StringVar(&o.kind, "kind", kindArtifact, "artifact (a file), web_preview or cad_live (a running preview)")
	f.StringVar(&o.previewRef, "preview-ref", "", "Opaque reference of a running preview; never a URL or a credential")
	f.StringVar(&o.message, "message", "", "Text of the message that announces it (default: the title)")
	_ = cmd.MarkFlagRequired("title")
	return cmd
}

func newUpdateCmd() *cobra.Command {
	var o options
	cmd := &cobra.Command{
		Use:   "update <id>",
		Short: "Publish a new revision of your live design",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			o.rest.Resolve(cmd)
			req := &sharkfinv1.PublishLiveDesignRevisionRequest{}
			f := cmd.Flags()
			if f.Changed("revision") {
				req.Revision = &o.revision
			}
			if f.Changed("title") {
				req.Title = &o.title
			}
			if f.Changed("preview-ref") {
				req.PreviewRef = &o.previewRef
			}
			attachment, err := o.sourceFor(cmd, args[0])
			if err != nil {
				return err
			}
			if attachment != "" {
				req.AttachmentId = &attachment
			}
			return o.call(cmd, http.MethodPatch, designPath(args[0]), req)
		},
	}
	o.addFlags(cmd)
	o.addFileFlags(cmd)
	f := cmd.Flags()
	f.Int64Var(&o.revision, "revision", 0, "Number of the new revision; refused unless it is higher than the current one (default: the next number)")
	f.StringVar(&o.title, "title", "", "New title")
	f.StringVar(&o.previewRef, "preview-ref", "", "New reference of a running preview")
	return cmd
}

func newEndCmd() *cobra.Command {
	var o options
	cmd := &cobra.Command{
		Use:   "end <id>",
		Short: "End a live design for good",
		Long:  "Ends a live design for good. --file or --attachment leaves a last still picture of a web_preview or cad_live.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			o.rest.Resolve(cmd)
			attachment, err := o.sourceFor(cmd, args[0])
			if err != nil {
				return err
			}
			req := &sharkfinv1.EndLiveDesignRequest{}
			if attachment != "" {
				req.EndedSnapshotAttachmentId = &attachment
			}
			return o.call(cmd, http.MethodPost, designPath(args[0])+"/end", req)
		},
	}
	o.addFlags(cmd)
	o.addFileFlags(cmd)
	return cmd
}

func newGetCmd() *cobra.Command {
	var o options
	return o.addFlags(&cobra.Command{
		Use:   "get <id>",
		Short: "Show a live design",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			o.rest.Resolve(cmd)
			return o.call(cmd, http.MethodGet, designPath(args[0]), nil)
		},
	})
}

func newListCmd() *cobra.Command {
	var o options
	return o.addFlags(&cobra.Command{
		Use:   "list <channel>",
		Short: "List the live designs of a channel, live ones first",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			o.rest.Resolve(cmd)
			raw, err := restcall.Do(cmd.Context(), &o.rest, http.MethodGet, "/api/v1/channels/"+url.PathEscape(strings.TrimPrefix(args[0], "#"))+"/live-designs", nil)
			if err != nil {
				return err
			}
			var list sharkfinv1.ListLiveDesignsResponse
			if err := wire.Unmarshal(raw, &list); err != nil {
				return fmt.Errorf("decode response: %w", err)
			}
			out := cmd.OutOrStdout()
			if o.json {
				if len(list.Sessions) == 0 {
					raw = []byte(`{"sessions":[]}`)
				}
				_, err := fmt.Fprintln(out, string(raw))
				return err
			}
			if len(list.Sessions) == 0 {
				_, err := fmt.Fprintln(out, "No live designs.")
				return err
			}
			for _, s := range list.Sessions {
				if err := printSession(out, s); err != nil {
					return err
				}
			}
			return nil
		},
	})
}

func designPath(id string) string { return designsPath + "/" + url.PathEscape(id) }

// call sends a request, or none when req is nil, and prints the session.
func (o *options) call(cmd *cobra.Command, method, path string, req proto.Message) error {
	raw, session, err := o.session(cmd, method, path, req)
	if err != nil {
		return err
	}
	if o.json {
		_, err := fmt.Fprintln(cmd.OutOrStdout(), string(raw))
		return err
	}
	return printSession(cmd.OutOrStdout(), session)
}

func (o *options) session(cmd *cobra.Command, method, path string, req proto.Message) ([]byte, *sharkfinv1.LiveDesignSession, error) {
	var body any
	if req != nil {
		raw, err := wire.Marshal(req)
		if err != nil {
			return nil, nil, err
		}
		body = json.RawMessage(raw)
	}
	raw, err := restcall.Do(cmd.Context(), &o.rest, method, path, body)
	if err != nil {
		return nil, nil, err
	}
	session := &sharkfinv1.LiveDesignSession{}
	if err := wire.Unmarshal(raw, session); err != nil {
		return nil, nil, fmt.Errorf("decode response: %w", err)
	}
	return raw, session, nil
}

// sourceFor is source for a session that exists: its channel takes the upload.
func (o *options) sourceFor(cmd *cobra.Command, id string) (string, error) {
	if o.file == "" {
		return o.attachment, nil
	}
	_, session, err := o.session(cmd, http.MethodGet, designPath(id), nil)
	if err != nil {
		return "", err
	}
	return o.source(cmd, session.GetChannelId())
}

// source returns the attachment to use, after uploading --file to the channel.
func (o *options) source(cmd *cobra.Command, channel string) (string, error) {
	if o.file == "" {
		return o.attachment, nil
	}
	data, err := os.ReadFile(o.file)
	if err != nil {
		return "", err
	}
	contentType := mime.TypeByExtension(strings.ToLower(filepath.Ext(o.file)))
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	path := "/api/v1/channels/" + url.PathEscape(channel) + "/attachments?" + url.Values{"filename": {filepath.Base(o.file)}}.Encode()
	raw, err := restcall.Upload(cmd.Context(), &o.rest, http.MethodPost, path, contentType, data)
	if err != nil {
		return "", fmt.Errorf("upload %s: %w", o.file, err)
	}
	var out sharkfinv1.UploadAttachmentResponse
	if err := wire.Unmarshal(raw, &out); err != nil {
		return "", fmt.Errorf("decode response: %w", err)
	}
	if out.GetAttachment().GetId() == "" {
		return "", errors.New("the upload returned no attachment")
	}
	return out.GetAttachment().GetId(), nil
}

func printSession(out io.Writer, s *sharkfinv1.LiveDesignSession) error {
	source := s.GetAttachmentId() + s.GetPreviewRef()
	_, err := fmt.Fprintf(out, "%s  %s  #%s  r%d  %s  @%s  %q  %s\n", s.GetId(), s.GetStatus(), s.GetChannel(), s.GetRevision(), s.GetKind(), s.GetOwner(), s.GetTitle(), source)
	return err
}
