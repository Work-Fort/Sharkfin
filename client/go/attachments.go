// SPDX-License-Identifier: Apache-2.0
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
)

// Attachment URL dispositions accepted by AttachmentURLs. The server
// downgrades "inline" to "attachment" for types outside its inline
// allowlist.
const (
	DispositionInline     = "inline"
	DispositionAttachment = "attachment"
)

// uploadAttachment sends r straight to the object store when the server offers
// that, and through the server otherwise.
func uploadAttachment(ctx context.Context, t *restTransport, channel, filename string, r io.Reader, opts *UploadOpts) (*Attachment, error) {
	// Without an answer, the upload itself reports what is wrong.
	if cfg, err := mediaConfig(ctx, t); err == nil && cfg.DirectUpload && r != nil {
		var o UploadOpts
		if opts != nil {
			o = *opts
		}
		body, size, err := knownSize(r, o.Size, cfg.MaxUploadBytes)
		if err != nil {
			return nil, err
		}
		a, err := uploadDirect(ctx, t, channel, filename, body, size, o)
		if !errors.Is(err, errNoDirectUpload) {
			return a, err
		}
		r, o.Size = body, size
		opts = &o
	}
	return streamAttachment(ctx, t, channel, filename, r, opts)
}

// streamAttachment streams r to POST /api/v1/channels/{channel}/attachments.
func streamAttachment(ctx context.Context, t *restTransport, channel, filename string, r io.Reader, opts *UploadOpts) (*Attachment, error) {
	q := url.Values{}
	q.Set("filename", filename)
	contentType := "application/octet-stream"
	var size int64
	if opts != nil {
		if opts.ContentType != "" {
			contentType = opts.ContentType
		}
		size = opts.Size
		if opts.Width != nil {
			q.Set("width", strconv.Itoa(*opts.Width))
		}
		if opts.Height != nil {
			q.Set("height", strconv.Itoa(*opts.Height))
		}
		if opts.DurationMS != nil {
			q.Set("duration_ms", strconv.FormatInt(*opts.DurationMS, 10))
		}
	}
	path := "/api/v1/channels/" + url.PathEscape(channel) + "/attachments?" + q.Encode()
	var out struct {
		Attachment Attachment `json:"attachment"`
	}
	if _, err := t.doStream(ctx, http.MethodPost, path, r, size, contentType, &out); err != nil {
		return nil, err
	}
	out.Attachment.URL = resolveURL(t.baseURL, out.Attachment.URL)
	return &out.Attachment, nil
}

func deletePendingAttachment(ctx context.Context, t *restTransport, channel, id string) error {
	path := "/api/v1/channels/" + url.PathEscape(channel) + "/attachments/" + url.PathEscape(id)
	_, err := t.do(ctx, http.MethodDelete, path, nil, nil)
	return err
}

func attachmentURLsRequest(ids []string, disposition string) map[string]any {
	if ids == nil {
		ids = []string{}
	}
	d := map[string]any{"ids": ids}
	if disposition != "" {
		d["disposition"] = disposition
	}
	return d
}

func resolveURLMap(baseURL string, urls map[string]AttachmentURL) map[string]AttachmentURL {
	if urls == nil {
		return map[string]AttachmentURL{}
	}
	for id, u := range urls {
		u.URL = resolveURL(baseURL, u.URL)
		urls[id] = u
	}
	return urls
}

func getAttachment(ctx context.Context, t *restTransport, id string, opts *GetAttachmentOpts) (*AttachmentMetadata, error) {
	q := url.Values{}
	if opts != nil {
		if opts.Disposition != "" {
			q.Set("disposition", opts.Disposition)
		}
		if opts.Proxy {
			q.Set("proxy", "true")
		}
	}
	path := "/api/v1/attachments/" + url.PathEscape(id)
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	var out AttachmentMetadata
	if _, err := t.do(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	out.URL = resolveURL(t.baseURL, out.URL)
	return &out, nil
}

func mediaConfig(ctx context.Context, t *restTransport) (*MediaConfig, error) {
	var out MediaConfig
	if _, err := t.do(ctx, http.MethodGet, "/api/v1/media/config", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// resolveBroadcastAttachments rewrites relative attachment URLs in a
// message.new payload. Payloads without attachments are returned as-is;
// all other fields are preserved verbatim.
func resolveBroadcastAttachments(baseURL string, d json.RawMessage) json.RawMessage {
	if !bytes.Contains(d, []byte(`"attachments"`)) {
		return d
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(d, &fields); err != nil {
		return d
	}
	raw, ok := fields["attachments"]
	if !ok {
		return d
	}
	var atts []map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber() // keep integers (size_bytes etc.) exact
	if err := dec.Decode(&atts); err != nil {
		return d
	}
	for _, a := range atts {
		if u, ok := a["url"].(string); ok {
			a["url"] = resolveURL(baseURL, u)
		}
	}
	b, err := json.Marshal(atts)
	if err != nil {
		return d
	}
	fields["attachments"] = b
	out, err := json.Marshal(fields)
	if err != nil {
		return d
	}
	return out
}

// --- RESTClient ---

// UploadAttachment uploads a file to a channel as a pending attachment
// and returns it. When MediaConfig.DirectUpload is set, the file goes
// straight to the server's object store, otherwise through the server.
// The body is streamed from r without buffering, except that a direct
// upload reads it into memory when neither opts.Size nor r (Len or Seek)
// tells its size. Pass
// the returned ID in SendOpts.AttachmentIDs to attach it to a message.
// Pending uploads that are never sent expire server-side. The client's
// default request timeout does not apply; bound the upload with ctx.
func (c *RESTClient) UploadAttachment(ctx context.Context, channel, filename string, r io.Reader, opts *UploadOpts) (*Attachment, error) {
	return uploadAttachment(ctx, &c.transport, channel, filename, r, opts)
}

// DeletePendingAttachment deletes one of the caller's pending (not yet
// sent) uploads in channel. Returns an error wrapping ErrNotFound if
// the attachment is unknown, already attached, or not the caller's.
func (c *RESTClient) DeletePendingAttachment(ctx context.Context, channel, id string) error {
	return deletePendingAttachment(ctx, &c.transport, channel, id)
}

// AttachmentURLs issues fresh signed URLs for attachment ids, keyed by
// id. IDs the caller may not read are omitted from the result.
// disposition is DispositionInline, DispositionAttachment, or "" for
// the server default. Returned URLs are absolute.
func (c *RESTClient) AttachmentURLs(ctx context.Context, ids []string, disposition string) (map[string]AttachmentURL, error) {
	var out struct {
		URLs map[string]AttachmentURL `json:"urls"`
	}
	if _, err := c.transport.do(ctx, http.MethodPost, "/api/v1/attachments/urls", attachmentURLsRequest(ids, disposition), &out); err != nil {
		return nil, err
	}
	return resolveURLMap(c.transport.baseURL, out.URLs), nil
}

// GetAttachment returns the metadata of attachment id (an "att_..." ID)
// with a fresh signed URL (absolute). opts may be nil. Returns an error
// wrapping ErrNotFound when the attachment is unknown or not readable by
// the caller.
func (c *RESTClient) GetAttachment(ctx context.Context, id string, opts *GetAttachmentOpts) (*AttachmentMetadata, error) {
	return getAttachment(ctx, &c.transport, id, opts)
}

// MediaConfig returns the server's media settings (upload limits,
// inline types, URL TTLs). Enabled is false when media is disabled.
func (c *RESTClient) MediaConfig(ctx context.Context) (*MediaConfig, error) {
	return mediaConfig(ctx, &c.transport)
}

// ResolveURL makes a server-issued URL absolute by joining root-relative
// paths (e.g. "/media/...") onto the client's base URL. Absolute URLs
// are returned unchanged.
func (c *RESTClient) ResolveURL(u string) string {
	return resolveURL(c.transport.baseURL, u)
}

// --- Client ---

// UploadAttachment uploads a file to a channel as a pending attachment
// over HTTP. See RESTClient.UploadAttachment.
func (c *Client) UploadAttachment(ctx context.Context, channel, filename string, r io.Reader, opts *UploadOpts) (*Attachment, error) {
	t := c.rest()
	return uploadAttachment(ctx, &t, channel, filename, r, opts)
}

// DeletePendingAttachment deletes one of the caller's pending uploads
// over HTTP. See RESTClient.DeletePendingAttachment.
func (c *Client) DeletePendingAttachment(ctx context.Context, channel, id string) error {
	t := c.rest()
	return deletePendingAttachment(ctx, &t, channel, id)
}

// GetAttachment returns attachment metadata over HTTP. See
// RESTClient.GetAttachment.
func (c *Client) GetAttachment(ctx context.Context, id string, opts *GetAttachmentOpts) (*AttachmentMetadata, error) {
	t := c.rest()
	return getAttachment(ctx, &t, id, opts)
}

// AttachmentURLs issues fresh signed URLs for attachment ids via the
// attachment_urls WebSocket operation. See RESTClient.AttachmentURLs.
func (c *Client) AttachmentURLs(ctx context.Context, ids []string, disposition string) (map[string]AttachmentURL, error) {
	raw, err := c.request(ctx, "attachment_urls", attachmentURLsRequest(ids, disposition))
	if err != nil {
		return nil, err
	}
	var resp struct {
		URLs map[string]AttachmentURL `json:"urls"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, err
	}
	return resolveURLMap(c.baseURL, resp.URLs), nil
}

// MediaConfig returns the server's media settings over HTTP. See
// RESTClient.MediaConfig.
func (c *Client) MediaConfig(ctx context.Context) (*MediaConfig, error) {
	t := c.rest()
	return mediaConfig(ctx, &t)
}

// ResolveURL makes a server-issued URL absolute by joining root-relative
// paths (e.g. "/media/...") onto the client's HTTP base URL. Absolute
// URLs are returned unchanged.
func (c *Client) ResolveURL(u string) string {
	return resolveURL(c.baseURL, u)
}
