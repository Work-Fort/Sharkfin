// SPDX-License-Identifier: Apache-2.0

// Package emoji implements `sharkfin emoji`: the custom emojis and stickers that
// the web app has in its settings.
package emoji

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"os"
	"strings"
	"text/tabwriter"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/Work-Fort/Proto/wire"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/proto"

	"github.com/Work-Fort/sharkfin/cmd/internal/restcall"
)

const (
	mediaPath = "/api/v1/custom-media"
	pageSize  = "200"

	errorPrefix = "CUSTOM_MEDIA_ERROR_CODE_"

	kindEmoji   = "emoji"
	kindSticker = "sticker"

	scopeAll  = "all"
	scopeFort = "fort"
)

// options are the flags of the commands. Each has only some of them.
type options struct {
	rest  restcall.Options
	kind  string
	scope string // scopeAll, scopeFort or the ID of a team
	alt   string
	json  bool
}

// NewEmojiCmd creates the emoji command group.
func NewEmojiCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "emoji",
		Short: "List, upload and delete custom emojis and stickers",
	}
	cmd.AddCommand(newListCmd(), newUploadCmd(), newDeleteCmd())
	return cmd
}

func newListCmd() *cobra.Command {
	var o options
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List custom emojis and stickers",
		Args:  cobra.NoArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return o.list(cmd) },
	}
	o.rest.AddFlags(cmd)
	f := cmd.Flags()
	f.StringVar(&o.kind, "kind", "", "Only this kind: emoji or sticker")
	f.StringVar(&o.scope, "scope", scopeAll, "Only this scope: all, fort or a team ID")
	f.BoolVar(&o.json, "json", false, "Output JSON")
	return cmd
}

func newUploadCmd() *cobra.Command {
	var o options
	cmd := &cobra.Command{
		Use:   "upload <name> <file>",
		Short: "Upload a WebP picture as a custom emoji or sticker",
		Args:  cobra.ExactArgs(2),
		RunE:  func(cmd *cobra.Command, args []string) error { return o.upload(cmd, bareName(args[0]), args[1]) },
	}
	o.rest.AddFlags(cmd)
	f := cmd.Flags()
	f.StringVar(&o.kind, "kind", kindEmoji, "Kind: emoji or sticker")
	f.StringVar(&o.scope, "scope", scopeFort, "Who can use it: fort or a team ID")
	f.StringVar(&o.alt, "alt", "", "Description for screen readers and search (default: the name)")
	return cmd
}

func newDeleteCmd() *cobra.Command {
	var o options
	cmd := &cobra.Command{
		Use:   "delete <name>",
		Short: "Delete a custom emoji or sticker for good",
		Args:  cobra.ExactArgs(1),
		RunE:  func(cmd *cobra.Command, args []string) error { return o.delete(cmd, bareName(args[0])) },
	}
	o.rest.AddFlags(cmd)
	f := cmd.Flags()
	f.StringVar(&o.kind, "kind", "", "Only this kind: emoji or sticker")
	f.StringVar(&o.scope, "scope", scopeAll, "Only this scope: all, fort or a team ID")
	return cmd
}

// bareName takes a name also as it is written in a message, between colons.
func bareName(name string) string { return strings.Trim(name, ":") }

func kindLabel(k sharkfinv1.CustomMediaKind) string {
	if k == sharkfinv1.CustomMediaKind_CUSTOM_MEDIA_KIND_STICKER {
		return kindSticker
	}
	return kindEmoji
}

func scopeLabel(a *sharkfinv1.CustomMediaAsset) string {
	if a.GetScope() == sharkfinv1.CustomMediaScope_CUSTOM_MEDIA_SCOPE_TEAM {
		return a.GetTeamId()
	}
	return scopeFort
}

// wireKind returns the kind as the server has it, and "" for none.
func (o *options) wireKind() (string, error) {
	switch o.kind {
	case "":
		return "", nil
	case kindEmoji:
		return sharkfinv1.CustomMediaKind_CUSTOM_MEDIA_KIND_EMOJI.String(), nil
	case kindSticker:
		return sharkfinv1.CustomMediaKind_CUSTOM_MEDIA_KIND_STICKER.String(), nil
	}
	return "", fmt.Errorf("invalid --kind %q: use emoji or sticker", o.kind)
}

// wireScope returns the scope and team ID as the server has them; both are ""
// for all scopes.
func (o *options) wireScope() (scope, teamID string) {
	switch o.scope {
	case scopeAll, "":
		return "", ""
	case scopeFort:
		return sharkfinv1.CustomMediaScope_CUSTOM_MEDIA_SCOPE_FORT.String(), ""
	}
	return sharkfinv1.CustomMediaScope_CUSTOM_MEDIA_SCOPE_TEAM.String(), o.scope
}

// decode reads an answer into resp, or returns the server's reason for a refusal.
func decode(raw []byte, err error, resp proto.Message) error {
	if err != nil {
		var status *restcall.StatusError
		refused := &sharkfinv1.CustomMediaError{}
		if errors.As(err, &status) && wire.Unmarshal([]byte(status.Body), refused) == nil && refused.Code != 0 {
			return fmt.Errorf("%s: %s", strings.TrimPrefix(refused.Code.String(), errorPrefix), refused.Message)
		}
		return err
	}
	if err := wire.Unmarshal(raw, resp); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	return nil
}

// find reads all pages of what the caller may see, narrowed by the flags and by
// query, which the server looks for in names and descriptions.
func (o *options) find(cmd *cobra.Command, query string) (*sharkfinv1.ListCustomMediaResponse, error) {
	kind, err := o.wireKind()
	if err != nil {
		return nil, err
	}
	scope, teamID := o.wireScope()
	o.rest.Resolve(cmd)
	all := &sharkfinv1.ListCustomMediaResponse{}
	cursor := ""
	for {
		q := url.Values{"limit": {pageSize}}
		for name, value := range map[string]string{"kind": kind, "scope": scope, "team_id": teamID, "q": query, "cursor": cursor} {
			if value != "" {
				q.Set(name, value)
			}
		}
		page := &sharkfinv1.ListCustomMediaResponse{}
		raw, err := restcall.Do(cmd.Context(), &o.rest, http.MethodGet, mediaPath+"?"+q.Encode(), nil)
		if err := decode(raw, err, page); err != nil {
			return nil, err
		}
		all.Assets = append(all.Assets, page.Assets...)
		if page.NextCursor == "" || page.NextCursor == cursor {
			return all, nil
		}
		cursor = page.NextCursor
	}
}

func (o *options) list(cmd *cobra.Command) error {
	found, err := o.find(cmd, "")
	if err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	if o.json {
		raw := []byte(`{"assets":[]}`)
		if len(found.Assets) > 0 {
			if raw, err = wire.Marshal(found); err != nil {
				return fmt.Errorf("encode assets: %w", err)
			}
		}
		_, err = fmt.Fprintln(out, string(raw))
		return err
	}
	if len(found.Assets) == 0 {
		_, err = fmt.Fprintln(out, "No custom emojis or stickers.")
		return err
	}
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(w, "NAME\tKIND\tSCOPE\tSIZE\tDESCRIPTION")
	for _, a := range found.Assets {
		_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%dx%d\t%s\n", a.GetName(), kindLabel(a.GetKind()), scopeLabel(a), a.GetWidth(), a.GetHeight(), a.GetAltText())
	}
	return w.Flush()
}

func (o *options) upload(cmd *cobra.Command, name, path string) error {
	kind, err := o.wireKind()
	if err != nil {
		return err
	}
	scope, teamID := o.wireScope()
	if kind == "" || scope == "" {
		return errors.New("--kind must be emoji or sticker, and --scope fort or a team ID")
	}
	file, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	alt := strings.TrimSpace(o.alt)
	if alt == "" {
		alt = name
	}
	contentType, body, err := uploadBody(file, name, [][2]string{
		{"scope", scope}, {"team_id", teamID}, {"kind", kind}, {"name", name}, {"alt_text", alt},
	})
	if err != nil {
		return fmt.Errorf("encode upload: %w", err)
	}
	o.rest.Resolve(cmd)
	asset := &sharkfinv1.CustomMediaAsset{}
	raw, err := restcall.Upload(cmd.Context(), &o.rest, http.MethodPost, mediaPath, contentType, body)
	if err := decode(raw, err, asset); err != nil {
		return err
	}
	_, err = fmt.Fprintf(cmd.OutOrStdout(), "Uploaded %s :%s:\n", kindLabel(asset.GetKind()), asset.GetName())
	return err
}

// uploadBody is the form of an upload. The server reads its parts in order, so
// the file comes last.
func uploadBody(file []byte, name string, fields [][2]string) (contentType string, body []byte, err error) {
	var b bytes.Buffer
	form := multipart.NewWriter(&b)
	for _, f := range fields {
		if f[1] == "" {
			continue
		}
		if err := form.WriteField(f[0], f[1]); err != nil {
			return "", nil, err
		}
	}
	part, err := form.CreatePart(textproto.MIMEHeader{
		"Content-Disposition": {multipart.FileContentDisposition("file", name+".webp")},
		"Content-Type":        {"image/webp"},
	})
	if err != nil {
		return "", nil, err
	}
	if _, err := io.Copy(part, bytes.NewReader(file)); err != nil {
		return "", nil, err
	}
	if err := form.Close(); err != nil {
		return "", nil, err
	}
	return form.FormDataContentType(), b.Bytes(), nil
}

func (o *options) delete(cmd *cobra.Command, name string) error {
	if name == "" {
		return errors.New("the name is empty")
	}
	found, err := o.find(cmd, name)
	if err != nil {
		return err
	}
	var named []*sharkfinv1.CustomMediaAsset
	var scopes []string
	for _, a := range found.Assets {
		if a.GetName() == name {
			named = append(named, a)
			scopes = append(scopes, scopeLabel(a))
		}
	}
	switch {
	case len(named) == 0 && o.kind != "":
		return fmt.Errorf("no custom %s named %q", o.kind, name)
	case len(named) == 0:
		return fmt.Errorf("no custom emoji or sticker named %q", name)
	case len(named) > 1:
		// The Fort and each team may use the same name.
		return fmt.Errorf("%q exists more than once; choose one with --scope: %s", name, strings.Join(scopes, ", "))
	}
	raw, err := restcall.Do(cmd.Context(), &o.rest, http.MethodDelete, mediaPath+"/"+url.PathEscape(named[0].GetId()), nil)
	if err := decode(raw, err, &sharkfinv1.RetireCustomMediaResponse{}); err != nil {
		return err
	}
	_, err = fmt.Fprintf(cmd.OutOrStdout(), "Deleted %s :%s:\n", kindLabel(named[0].GetKind()), name)
	return err
}
