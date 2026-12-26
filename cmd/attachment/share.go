// SPDX-License-Identifier: Apache-2.0
package attachment

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/Work-Fort/sharkfin/pkg/config"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/media"
)

func shareCmds(opts *options, prep func(*cobra.Command)) []*cobra.Command {
	const access = `Needs the share_media permission (admins have it) or, when a policy is active,
"share" on the attachment's channel ("manage" does not include it).`
	share := &cobra.Command{
		Use:   "share <att_id>",
		Short: "Make a public link to an attachment that expires",
		Long: `Make a public link to an attachment: anyone who has it can fetch the file
without signing in, until it expires or is revoked. An attachment has at most
one active link; --replace revokes that one and makes a new one.

` + access,
		Example: `  sharkfin attachment share att_0123456789abcdef0123456789abcdef
  sharkfin attachment share att_0123456789abcdef0123456789abcdef --ttl 7d --replace`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			prep(cmd)
			return runShare(cmd.Context(), opts, args[0])
		},
	}
	share.Flags().StringVar(&opts.ttl, "ttl", "24h", "How long the link works: 5m to 90d")
	share.Flags().BoolVar(&opts.replace, "replace", false, "Revoke the active link, if any, and make a new one")

	get := &cobra.Command{
		Use:   "share-get <att_id>",
		Short: "Print an attachment's active public link",
		Long:  "Print an attachment's active public link. Anyone who can read its channel may.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			prep(cmd)
			return runShareGet(cmd.Context(), opts, args[0])
		},
	}
	for _, c := range []*cobra.Command{share, get} {
		c.Flags().StringVar(&opts.format, "format", "line", "Output format: line or json")
	}

	revoke := &cobra.Command{
		Use:   "share-revoke <att_id>",
		Short: "Revoke an attachment's active public link",
		Long:  "Revoke an attachment's active public link; it stops working at once.\n\n" + access,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			prep(cmd)
			return runShareRevoke(cmd.Context(), opts, args[0])
		},
	}
	return []*cobra.Command{share, get, revoke}
}

type shareLink struct {
	Active    bool   `json:"active"`
	Token     string `json:"token,omitempty"`
	URL       string `json:"url,omitempty"`
	ExpiresAt string `json:"expires_at,omitempty"`
	CreatedAt string `json:"created_at,omitempty"`
}

// parseTTL reads a Go duration, or whole days such as "7d".
func parseTTL(raw string) (time.Duration, error) {
	raw = strings.TrimSpace(raw)
	d, err := time.ParseDuration(raw)
	if days, ok := strings.CutSuffix(raw, "d"); ok {
		var n int
		n, err = strconv.Atoi(days)
		if n > 1000 || n < 0 {
			n = 1000 // out of range either way; avoids overflow
		}
		d = time.Duration(n) * 24 * time.Hour
	}
	if err != nil {
		return 0, fmt.Errorf("invalid --ttl %q (want for example 30m, 24h or 7d)", raw)
	}
	if d < domain.MinMediaShareTTL || d > domain.MaxMediaShareTTL {
		return 0, fmt.Errorf("--ttl must be between 5m and 90d (got %s)", raw)
	}
	return d, nil
}

// callShare calls the share endpoint of an attachment and returns the status
// and body of its answer.
func callShare(ctx context.Context, opts *options, method, id string, payload any) (int, []byte, error) {
	if !media.ValidAttachmentID(id) {
		return 0, nil, fmt.Errorf("invalid attachment id %q", id)
	}
	client, base, err := setup(opts)
	if err != nil {
		return 0, nil, err
	}
	auth, err := resolveAuth(opts)
	if err != nil {
		return 0, nil, err
	}
	var body io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return 0, nil, err
		}
		body = bytes.NewReader(raw)
	}
	endpoint := *base
	endpoint.Path = strings.TrimRight(base.Path, "/") + "/api/v1/attachments/" + id + "/share"
	req, err := http.NewRequestWithContext(ctx, method, endpoint.String(), body)
	if err != nil {
		return 0, nil, err
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("attachment share: %w", err)
	}
	defer resp.Body.Close()
	config.WarnIfServerNewer(opts.clientVersion, resp.Header.Get("X-Sharkfin-Version"), os.Stderr)
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return 0, nil, fmt.Errorf("read response: %w", err)
	}
	return resp.StatusCode, raw, nil
}

func shareFailed(status int, body []byte) error {
	return fmt.Errorf("attachment share failed (%d %s): %s", status, http.StatusText(status), strings.TrimSpace(string(body)))
}

func printShare(opts *options, raw []byte) error {
	var l shareLink
	if err := json.Unmarshal(raw, &l); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	l.Active = l.Active || l.URL != ""
	if opts.format == "json" {
		return json.NewEncoder(opts.out).Encode(l)
	}
	if !l.Active {
		return errors.New("no active public link")
	}
	if l.URL == "" {
		return fmt.Errorf("the active public link (expires %s) has no address: public links are not configured on this server (public_share_url); share-revoke still revokes it", l.ExpiresAt)
	}
	_, err := fmt.Fprintf(opts.out, "%s\nexpires %s\n", l.URL, l.ExpiresAt)
	return err
}

func checkFormat(format string) error {
	if format != "line" && format != "json" {
		return fmt.Errorf("invalid --format %q (want line or json)", format)
	}
	return nil
}

func runShare(ctx context.Context, opts *options, id string) error {
	if err := checkFormat(opts.format); err != nil {
		return err
	}
	ttl, err := parseTTL(opts.ttl)
	if err != nil {
		return err
	}
	status, raw, err := callShare(ctx, opts, http.MethodPost, id, map[string]any{
		"ttl_seconds": int64(ttl / time.Second), "replace": opts.replace,
	})
	if err != nil {
		return err
	}
	switch status {
	case http.StatusCreated:
		return printShare(opts, raw)
	case http.StatusConflict:
		var l shareLink
		if json.Unmarshal(raw, &l) == nil && l.URL != "" {
			return fmt.Errorf("an active public link already exists: %s (expires %s); use --replace for a new one", l.URL, l.ExpiresAt)
		}
	}
	return shareFailed(status, raw)
}

func runShareGet(ctx context.Context, opts *options, id string) error {
	if err := checkFormat(opts.format); err != nil {
		return err
	}
	status, raw, err := callShare(ctx, opts, http.MethodGet, id, nil)
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return shareFailed(status, raw)
	}
	return printShare(opts, raw)
}

func runShareRevoke(ctx context.Context, opts *options, id string) error {
	status, raw, err := callShare(ctx, opts, http.MethodDelete, id, nil)
	if err != nil {
		return err
	}
	if status != http.StatusNoContent {
		return shareFailed(status, raw)
	}
	_, err = fmt.Fprintf(opts.out, "revoked the public link of %s\n", id)
	return err
}
