// SPDX-License-Identifier: Apache-2.0
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// CustomMediaKind is the kind of a custom media asset.
type CustomMediaKind string

const (
	CustomMediaEmoji   CustomMediaKind = "emoji"
	CustomMediaSticker CustomMediaKind = "sticker"
)

const (
	customMediaPath        = "/api/v1/custom-media"
	customMediaKindPrefix  = "CUSTOM_MEDIA_KIND_"
	customMediaScopePrefix = "CUSTOM_MEDIA_SCOPE_"
)

func (k CustomMediaKind) wire() string { return customMediaKindPrefix + strings.ToUpper(string(k)) }

// CustomMediaAsset is a custom emoji or sticker.
type CustomMediaAsset struct {
	ID   string
	Kind CustomMediaKind
	// TeamID is the Hive team whose asset it is; empty: the whole Fort's.
	TeamID        string
	Name          string
	AltText       string
	Animated      bool
	Width, Height int
	Bytes         int64
	Retired       bool
	CreatedAt     time.Time
	// MediaURL and StillURL need the caller's credentials. StillURL is the first
	// frame of an animated asset.
	MediaURL, StillURL string
}

// UnmarshalJSON reads the asset as the server sends it.
func (a *CustomMediaAsset) UnmarshalJSON(raw []byte) error {
	var in struct {
		ID        string    `json:"id"`
		Kind      string    `json:"kind"`
		TeamID    string    `json:"team_id"`
		Name      string    `json:"name"`
		AltText   string    `json:"alt_text"`
		Animated  bool      `json:"animated"`
		Width     int       `json:"width"`
		Height    int       `json:"height"`
		Bytes     searchInt `json:"bytes"`
		Retired   bool      `json:"retired"`
		CreatedAt time.Time `json:"created_at"`
		MediaURL  string    `json:"media_url"`
		StillURL  string    `json:"still_url"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return err
	}
	*a = CustomMediaAsset{
		ID: in.ID, Kind: CustomMediaKind(strings.ToLower(strings.TrimPrefix(in.Kind, customMediaKindPrefix))), TeamID: in.TeamID,
		Name: in.Name, AltText: in.AltText, Animated: in.Animated, Width: in.Width, Height: in.Height, Bytes: int64(in.Bytes),
		Retired: in.Retired, CreatedAt: in.CreatedAt, MediaURL: in.MediaURL, StillURL: in.StillURL,
	}
	return nil
}

func (a *CustomMediaAsset) resolve(baseURL string) {
	a.MediaURL, a.StillURL = resolveURL(baseURL, a.MediaURL), resolveURL(baseURL, a.StillURL)
}

// ListCustomMediaOptions narrow a list and page through it.
type ListCustomMediaOptions struct {
	Kind CustomMediaKind
	// Query is looked for in names and alt texts.
	Query string
	// FortOnly leaves out the assets of teams; TeamID lists only those of one.
	FortOnly bool
	TeamID   string
	// Limit is the page size: 50 when 0, at most 200.
	Limit int
	// Cursor is NextCursor of the page before.
	Cursor string
}

// CustomMediaPage is a page of assets, newest first.
type CustomMediaPage struct {
	Assets []CustomMediaAsset `json:"assets"`
	// NextCursor is empty on the last page.
	NextCursor string `json:"next_cursor"`
}

// ListCustomMedia lists the active custom emojis and stickers that the caller may
// see. It needs emoji:use.
func (c *RESTClient) ListCustomMedia(ctx context.Context, opts *ListCustomMediaOptions) (*CustomMediaPage, error) {
	if opts == nil {
		opts = &ListCustomMediaOptions{}
	}
	v := url.Values{}
	if opts.Kind != "" {
		v.Set("kind", opts.Kind.wire())
	}
	if opts.Query != "" {
		v.Set("q", opts.Query)
	}
	if opts.FortOnly {
		v.Set("scope", customMediaScopePrefix+"FORT")
	}
	if opts.TeamID != "" {
		v.Set("team_id", opts.TeamID)
	}
	if opts.Limit != 0 {
		v.Set("limit", strconv.Itoa(opts.Limit))
	}
	if opts.Cursor != "" {
		v.Set("cursor", opts.Cursor)
	}
	path := customMediaPath
	if len(v) > 0 {
		path += "?" + v.Encode()
	}
	out := &CustomMediaPage{}
	if _, err := c.transport.do(ctx, http.MethodGet, path, nil, out); err != nil {
		return nil, err
	}
	for i := range out.Assets {
		out.Assets[i].resolve(c.transport.baseURL)
	}
	return out, nil
}

// UploadCustomMediaOptions describe a new asset. All but TeamID are required.
type UploadCustomMediaOptions struct {
	Kind    CustomMediaKind
	Name    string
	AltText string
	// TeamID makes it an asset of that Hive team; empty: of the whole Fort.
	TeamID string
}

// UploadCustomMedia uploads a WebP picture as a custom emoji or sticker. For the
// Fort it needs emoji:manage; for a team, emoji:upload and being in it.
func (c *RESTClient) UploadCustomMedia(ctx context.Context, file io.Reader, opts UploadCustomMediaOptions) (*CustomMediaAsset, error) {
	scope := "FORT"
	if opts.TeamID != "" {
		scope = "TEAM"
	}
	var b bytes.Buffer
	form := multipart.NewWriter(&b)
	// The server reads the parts in order: the file comes last.
	for _, f := range [][2]string{
		{"scope", customMediaScopePrefix + scope}, {"team_id", opts.TeamID},
		{"kind", opts.Kind.wire()}, {"name", opts.Name}, {"alt_text", opts.AltText},
	} {
		if f[1] == "" {
			continue
		}
		if err := form.WriteField(f[0], f[1]); err != nil {
			return nil, fmt.Errorf("client: form: %w", err)
		}
	}
	part, err := form.CreatePart(textproto.MIMEHeader{
		"Content-Disposition": {multipart.FileContentDisposition("file", opts.Name+".webp")},
		"Content-Type":        {"image/webp"},
	})
	if err != nil {
		return nil, fmt.Errorf("client: form: %w", err)
	}
	if _, err := io.Copy(part, file); err != nil {
		return nil, fmt.Errorf("client: read file: %w", err)
	}
	if err := form.Close(); err != nil {
		return nil, fmt.Errorf("client: form: %w", err)
	}
	out := &CustomMediaAsset{}
	if _, err := c.transport.doStream(ctx, http.MethodPost, customMediaPath, &b, int64(b.Len()), form.FormDataContentType(), out); err != nil {
		return nil, err
	}
	out.resolve(c.transport.baseURL)
	return out, nil
}

// RetireCustomMedia retires an asset for good; its name becomes free. It needs
// emoji:manage, or to have uploaded it for a team one is still in.
func (c *RESTClient) RetireCustomMedia(ctx context.Context, id string) error {
	_, err := c.transport.do(ctx, http.MethodDelete, customMediaPath+"/"+url.PathEscape(id), nil, nil)
	return err
}
