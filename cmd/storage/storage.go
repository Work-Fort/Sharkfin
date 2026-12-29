// SPDX-License-Identifier: Apache-2.0

// Package storage implements `sharkfin storage`: what attachments use, removing
// them, and how long they are kept.
package storage

import (
	"cmp"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/Work-Fort/Proto/wire"
	"github.com/google/uuid"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/Work-Fort/sharkfin/cmd/internal/restcall"
	"github.com/Work-Fort/sharkfin/pkg/media"
)

const (
	attachmentsPath = "/api/v1/storage/attachments"
	retentionPath   = "/api/v1/admin/storage/retention"

	kindPrefix  = "ATTACHMENT_MEDIA_KIND_"
	modePrefix  = "ATTACHMENT_RETENTION_MODE_"
	errorPrefix = "ATTACHMENT_STORAGE_ERROR_CODE_"

	scopeFort    = sharkfinv1.AttachmentStorageScopeKind_ATTACHMENT_STORAGE_SCOPE_KIND_FORT
	scopeChannel = sharkfinv1.AttachmentStorageScopeKind_ATTACHMENT_STORAGE_SCOPE_KIND_CHANNEL

	estimateNote = "This is an estimate. Files are deleted later, once nothing uses them, and the quota changes only then."
)

// options are the flags that every command has.
type options struct {
	rest   restcall.Options
	format string
}

func (o *options) addFlags(cmd *cobra.Command) {
	o.rest.AddFlags(cmd)
	cmd.Flags().StringVar(&o.format, "format", "line", "Output format: line or json")
}

// NewStorageCmd creates the storage command group.
func NewStorageCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "storage",
		Short: "See and clean up what attachments use",
	}
	prune := &cobra.Command{
		Use:   "prune",
		Short: "Remove attachments from messages, in two steps",
		Long: `Removes attachments from messages. The messages stay, and show
"[attachment removed]" in the attachment's place. This can't be undone.

First make a preview, which changes nothing, then execute it with its token.
Pinned, held and publicly shared attachments are left alone.`,
	}
	prune.AddCommand(newPreviewCmd(), newExecuteCmd())
	retention := &cobra.Command{
		Use:   "retention",
		Short: "See and set how long attachments are kept",
	}
	retention.AddCommand(newRetentionGetCmd(), newRetentionSetCmd())
	cmd.AddCommand(newAttachmentsCmd(), prune, retention)
	return cmd
}

// call sends a request and decodes the answer. req may be nil.
func (o *options) call(cmd *cobra.Command, method, path string, req, resp proto.Message) error {
	if o.format != "line" && o.format != "json" {
		return fmt.Errorf("invalid --format %q: use line or json", o.format)
	}
	o.rest.Resolve(cmd)
	var body any
	if req != nil {
		raw, err := wire.Marshal(req)
		if err != nil {
			return fmt.Errorf("encode request: %w", err)
		}
		body = jsonBody(raw)
	}
	raw, err := restcall.Do(cmd.Context(), &o.rest, method, path, body)
	if err != nil {
		var status *restcall.StatusError
		refused := &sharkfinv1.AttachmentStorageError{}
		if errors.As(err, &status) && wire.Unmarshal([]byte(status.Body), refused) == nil && refused.Code != 0 {
			return fmt.Errorf("%s: %s", strings.TrimPrefix(refused.Code.String(), errorPrefix), refused.Message)
		}
		return err
	}
	if o.format == "json" {
		_, err := fmt.Fprintln(cmd.OutOrStdout(), string(raw))
		if err != nil {
			return err
		}
	}
	if err := wire.Unmarshal(raw, resp); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	return nil
}

// jsonBody is JSON that is already encoded.
type jsonBody []byte

func (b jsonBody) MarshalJSON() ([]byte, error) { return b, nil }

// lines returns where to print for people: nowhere with --format json.
func (o *options) lines(cmd *cobra.Command) io.Writer {
	if o.format == "json" {
		return io.Discard
	}
	return cmd.OutOrStdout()
}

// channelUUID resolves a channel name. A UUID is taken as it is, which also works
// for direct messages.
func (o *options) channelUUID(cmd *cobra.Command, ref string) (string, error) {
	ref = strings.TrimPrefix(strings.TrimSpace(ref), "#")
	if ref == "" {
		return "", errors.New("--channel cannot be empty")
	}
	if id, err := uuid.Parse(ref); err == nil {
		return id.String(), nil
	}
	o.rest.Resolve(cmd)
	raw, err := restcall.Do(cmd.Context(), &o.rest, http.MethodGet, "/api/v1/channels/"+url.PathEscape(ref), nil)
	if err != nil {
		return "", fmt.Errorf("find channel %s: %w", ref, err)
	}
	return decodeUUID(raw)
}

func decodeUUID(raw []byte) (string, error) {
	ch := &sharkfinv1.ChannelRecord{}
	if err := wire.Unmarshal(raw, ch); err != nil {
		return "", fmt.Errorf("decode channel: %w", err)
	}
	if ch.Uuid == "" {
		return "", errors.New("the server sent no channel UUID")
	}
	return ch.Uuid, nil
}

// scopeFlags choose the Fort or a channel. There is no default.
type scopeFlags struct {
	channel string
	fort    bool
}

func (s *scopeFlags) add(cmd *cobra.Command) {
	cmd.Flags().StringVar(&s.channel, "channel", "", "One channel, by name or UUID (a direct message by UUID)")
	cmd.Flags().BoolVar(&s.fort, "fort", false, "The whole Fort")
	cmd.MarkFlagsOneRequired("channel", "fort")
	cmd.MarkFlagsMutuallyExclusive("channel", "fort")
}

func (s *scopeFlags) resolve(cmd *cobra.Command, o *options) (*sharkfinv1.AttachmentStorageScope, error) {
	if !cmd.Flags().Changed("channel") {
		if !s.fort {
			return nil, errors.New("choose --channel or --fort")
		}
		return &sharkfinv1.AttachmentStorageScope{Kind: scopeFort}, nil
	}
	id, err := o.channelUUID(cmd, s.channel)
	if err != nil {
		return nil, err
	}
	return &sharkfinv1.AttachmentStorageScope{Kind: scopeChannel, ChannelUuid: id}, nil
}

func parseKinds(names []string) (out []sharkfinv1.AttachmentMediaKind, err error) {
	for _, name := range names {
		v := sharkfinv1.AttachmentMediaKind_value[kindPrefix+strings.ToUpper(strings.TrimSpace(name))]
		if v == 0 {
			return nil, fmt.Errorf("unknown --kind %q: use image, video, audio, document, archive or other", name)
		}
		out = append(out, sharkfinv1.AttachmentMediaKind(v))
	}
	return out, nil
}

func kindName(k sharkfinv1.AttachmentMediaKind) string {
	return strings.ToLower(strings.TrimPrefix(k.String(), kindPrefix))
}

func modeName(m sharkfinv1.AttachmentRetentionMode) string {
	return strings.ToLower(strings.TrimPrefix(m.String(), modePrefix))
}

// parseAge reads a duration that may also be in days, such as 90d.
func parseAge(raw string) (time.Duration, error) {
	if days, ok := strings.CutSuffix(raw, "d"); ok {
		n, err := strconv.ParseInt(days, 10, 64)
		if err != nil || n < 1 || n > 36500 {
			return 0, fmt.Errorf("invalid duration %q: use 1d to 36500d", raw)
		}
		return time.Duration(n) * 24 * time.Hour, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d < time.Second {
		return 0, fmt.Errorf("invalid duration %q: use for example 90d or 12h", raw)
	}
	return d, nil
}

// parseCutoff reads an age, or an RFC 3339 instant.
func parseCutoff(raw string, now time.Time) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t, nil
	}
	d, err := parseAge(raw)
	if err != nil {
		return time.Time{}, fmt.Errorf("--older-than: %w, or an instant such as 2026-01-31T00:00:00Z", err)
	}
	return now.Add(-d), nil
}

func parseSize(raw string) (int64, error) {
	number, unit := strings.ToUpper(strings.TrimSpace(raw)), int64(1)
	for _, u := range []struct {
		suffix string
		bytes  int64
	}{{"KB", 1 << 10}, {"MB", 1 << 20}, {"GB", 1 << 30}, {"B", 1}} {
		if n, ok := strings.CutSuffix(number, u.suffix); ok {
			number, unit = strings.TrimSpace(n), u.bytes
			break
		}
	}
	n, err := strconv.ParseInt(number, 10, 64)
	if err != nil || n < 0 || n > (1<<62)/unit {
		return 0, fmt.Errorf("invalid --min-size %q: use for example 500KB, 10MB or 1GB", raw)
	}
	return n * unit, nil
}

func newAttachmentsCmd() *cobra.Command {
	var o options
	var channel, pageToken string
	var kinds []string
	var pageSize int32
	cmd := &cobra.Command{
		Use:   "attachments",
		Short: "Show what the attachments of each channel use",
		Long: `Shows what the attachments of each channel and direct message that you can read
use, largest first. Channels can share files, so don't add the rows up.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			parsed, err := parseKinds(kinds)
			if err != nil {
				return err
			}
			q := url.Values{}
			for _, k := range parsed {
				q.Add("media_kinds", k.String())
			}
			if channel != "" {
				id, err := o.channelUUID(cmd, channel)
				if err != nil {
					return err
				}
				q.Set("channel_uuid", id)
			}
			if pageSize != 0 {
				q.Set("page_size", strconv.Itoa(int(pageSize)))
			}
			if pageToken != "" {
				q.Set("page_token", pageToken)
			}
			resp := &sharkfinv1.ListAttachmentStorageResponse{}
			if err := o.call(cmd, http.MethodGet, withQuery(attachmentsPath, q), nil, resp); err != nil {
				return err
			}
			w := o.lines(cmd)
			if len(resp.Channels) == 0 {
				fmt.Fprintln(w, "No attachments.")
			}
			for _, ch := range resp.Channels {
				var parts []string
				for _, k := range ch.MediaKinds {
					parts = append(parts, fmt.Sprintf("%s %s (%d)", kindName(k.MediaKind), media.HumanSize(k.GetLiveBytes()), k.AttachmentCount))
				}
				name := "#" + ch.Channel
				if ch.ChannelType == "dm" {
					name = "dm:" + ch.Channel
				}
				fmt.Fprintf(w, "%s  %s  %d attachments  %s  [%s]\n", name, media.HumanSize(ch.GetLiveBytes()), ch.AttachmentCount, strings.Join(parts, ", "), ch.ChannelUuid)
			}
			if resp.NextPageToken != "" {
				fmt.Fprintf(w, "More: --page-token %s\n", resp.NextPageToken)
			}
			return nil
		},
	}
	o.addFlags(cmd)
	f := cmd.Flags()
	f.StringVar(&channel, "channel", "", "Only this channel, by name or UUID")
	f.StringSliceVar(&kinds, "kind", nil, "Only these kinds: image, video, audio, document, archive, other")
	f.Int32Var(&pageSize, "page-size", 0, "Channels per page (default: the server's)")
	f.StringVar(&pageToken, "page-token", "", "Continue after an earlier page")
	return cmd
}

func withQuery(path string, q url.Values) string {
	if len(q) == 0 {
		return path
	}
	return path + "?" + q.Encode()
}

func newPreviewCmd() *cobra.Command {
	var o options
	var scope scopeFlags
	var olderThan, minSize string
	var kinds []string
	cmd := &cobra.Command{
		Use:   "preview",
		Short: "Show what a prune would remove, and get its token",
		Example: `  sharkfin storage prune preview --channel builds --older-than 90d --kind archive
  sharkfin storage prune preview --fort --min-size 100MB --kind video`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			filter := &sharkfinv1.AttachmentPruneFilter{}
			var err error
			if filter.MediaKinds, err = parseKinds(kinds); err != nil {
				return err
			}
			if olderThan != "" {
				t, err := parseCutoff(olderThan, time.Now())
				if err != nil {
					return err
				}
				filter.OlderThan = timestamppb.New(t)
			}
			if minSize != "" {
				if filter.MinSizeBytes, err = parseSize(minSize); err != nil {
					return err
				}
			}
			req := &sharkfinv1.PreviewAttachmentPruneRequest{Filter: filter}
			if req.Scope, err = scope.resolve(cmd, &o); err != nil {
				return err
			}
			resp := &sharkfinv1.PreviewAttachmentPruneResponse{}
			if err := o.call(cmd, http.MethodPost, attachmentsPath+"/prune/preview", req, resp); err != nil {
				return err
			}
			w := o.lines(cmd)
			fmt.Fprintf(w, "Would remove %d attachments. The messages stay.\n", resp.MatchingCount)
			if resp.ExcludedCount > 0 {
				fmt.Fprintf(w, "%d more match but are pinned, held or publicly shared.\n", resp.ExcludedCount)
			}
			if resp.Limited {
				fmt.Fprintln(w, "More match than one prune removes: these are the oldest. Preview again afterwards.")
			}
			if resp.EstimatedReclaimableBytes != nil {
				fmt.Fprintf(w, "Could free about %s. %s\n", media.HumanSize(resp.GetEstimatedReclaimableBytes()), estimateNote)
			}
			if resp.PreviewToken != "" {
				fmt.Fprintf(w, "To remove them, before %s:\n  sharkfin storage prune execute %s --confirm\n",
					resp.ExpiresAt.AsTime().Format(time.RFC3339), resp.PreviewToken)
			}
			return nil
		},
	}
	o.addFlags(cmd)
	scope.add(cmd)
	f := cmd.Flags()
	f.StringVar(&olderThan, "older-than", "", "Only attachments sent before this: an age such as 90d or 12h, or an RFC 3339 instant")
	f.StringVar(&minSize, "min-size", "", "Only attachments of at least this size, such as 10MB")
	f.StringSliceVar(&kinds, "kind", nil, "Only these kinds: image, video, audio, document, archive, other")
	return cmd
}

func newExecuteCmd() *cobra.Command {
	var o options
	var confirm bool
	var key string
	cmd := &cobra.Command{
		Use:   "execute <preview-token>",
		Short: "Remove the attachments of a preview",
		Long: `Removes exactly the attachments of a preview, or nothing when anything about them
has changed since. This can't be undone.

After a failure whose outcome is unknown, such as a lost connection, repeat the
command with the --idempotency-key that it printed: it never removes twice.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !confirm {
				return errors.New("this can't be undone: add --confirm to remove the attachments of the preview")
			}
			key = cmp.Or(key, rand.Text())
			resp := &sharkfinv1.ExecuteAttachmentPruneResponse{}
			if err := o.call(cmd, http.MethodPost, attachmentsPath+"/prune", &sharkfinv1.ExecuteAttachmentPruneRequest{
				PreviewToken: args[0], Confirm: true, IdempotencyKey: key}, resp); err != nil {
				return fmt.Errorf("%w (idempotency key %s)", err, key)
			}
			w := o.lines(cmd)
			fmt.Fprintf(w, "Removed %d attachments.\n", resp.RemovedCount)
			if resp.EstimatedReclaimableBytes != nil {
				fmt.Fprintf(w, "Could free about %s. %s\n", media.HumanSize(resp.GetEstimatedReclaimableBytes()), estimateNote)
			}
			return nil
		},
	}
	o.addFlags(cmd)
	cmd.Flags().BoolVar(&confirm, "confirm", false, "Remove the attachments (required)")
	cmd.Flags().StringVar(&key, "idempotency-key", "", "Key of an earlier attempt with the same token (default: a new one)")
	return cmd
}

func describePolicy(mode sharkfinv1.AttachmentRetentionMode, ttl int64) string {
	if mode != sharkfinv1.AttachmentRetentionMode_ATTACHMENT_RETENTION_MODE_TTL {
		return modeName(mode)
	}
	if ttl%86400 == 0 {
		return fmt.Sprintf("remove after %dd", ttl/86400)
	}
	return fmt.Sprintf("remove after %ds", ttl)
}

func printPolicy(w io.Writer, p, fort *sharkfinv1.AttachmentRetentionPolicy, e *sharkfinv1.EffectiveAttachmentRetention) {
	fmt.Fprintf(w, "Policy: %s (revision %d)\n", describePolicy(p.GetMode(), p.GetTtlSeconds()), p.GetRevision())
	if fort != nil {
		fmt.Fprintf(w, "Fort policy: %s (revision %d)\n", describePolicy(fort.Mode, fort.TtlSeconds), fort.GetRevision())
	}
	fmt.Fprintf(w, "In effect: %s\n", describePolicy(e.GetMode(), e.GetTtlSeconds()))
}

func newRetentionGetCmd() *cobra.Command {
	var o options
	var scope scopeFlags
	cmd := &cobra.Command{
		Use:   "get",
		Short: "Show a retention policy",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			s, err := scope.resolve(cmd, &o)
			if err != nil {
				return err
			}
			q := url.Values{"scope_kind": {s.Kind.String()}}
			if s.ChannelUuid != "" {
				q.Set("channel_uuid", s.ChannelUuid)
			}
			resp := &sharkfinv1.GetAttachmentRetentionPolicyResponse{}
			if err := o.call(cmd, http.MethodGet, withQuery(retentionPath, q), nil, resp); err != nil {
				return err
			}
			printPolicy(o.lines(cmd), resp.Policy, resp.FortPolicy, resp.Effective)
			return nil
		},
	}
	o.addFlags(cmd)
	scope.add(cmd)
	return cmd
}

func newRetentionSetCmd() *cobra.Command {
	var o options
	var scope scopeFlags
	var ttl string
	var revision, fortRevision int64
	cmd := &cobra.Command{
		Use:   "set <inherit|disabled|ttl>",
		Short: "Set a retention policy",
		Long: `Sets how long the attachments of the Fort or one channel are kept. With ttl they
are removed for good after --ttl.

A policy of the Fort reaches every channel that inherits it, also direct messages
and private channels that you can't read.

Give the revisions that "sharkfin storage retention get" showed: if a policy has
changed since, nothing is written.`,
		Example: `  sharkfin storage retention set ttl --channel builds --ttl 30d --expected-revision 0
  sharkfin storage retention set inherit --channel builds --expected-revision 1 --expected-fort-revision 0`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			mode := sharkfinv1.AttachmentRetentionMode(sharkfinv1.AttachmentRetentionMode_value[modePrefix+strings.ToUpper(args[0])])
			if mode == 0 {
				return fmt.Errorf("unknown mode %q: use inherit, disabled or ttl", args[0])
			}
			req := &sharkfinv1.UpdateAttachmentRetentionPolicyRequest{Mode: mode, ExpectedRevision: &revision}
			isTTL := mode == sharkfinv1.AttachmentRetentionMode_ATTACHMENT_RETENTION_MODE_TTL
			if isTTL != (ttl != "") {
				return errors.New("--ttl is required with ttl, and only then")
			}
			if isTTL {
				d, err := parseAge(ttl)
				if err != nil {
					return fmt.Errorf("--ttl: %w", err)
				}
				req.TtlSeconds = int64(d / time.Second)
			}
			inherit := mode == sharkfinv1.AttachmentRetentionMode_ATTACHMENT_RETENTION_MODE_INHERIT
			if inherit != cmd.Flags().Changed("expected-fort-revision") {
				return errors.New("--expected-fort-revision is required with inherit, and only then")
			}
			if inherit {
				req.ExpectedFortRevision = &fortRevision
			}
			var err error
			if req.Scope, err = scope.resolve(cmd, &o); err != nil {
				return err
			}
			resp := &sharkfinv1.UpdateAttachmentRetentionPolicyResponse{}
			if err := o.call(cmd, http.MethodPut, retentionPath, req, resp); err != nil {
				return err
			}
			printPolicy(o.lines(cmd), resp.Policy, resp.FortPolicy, resp.Effective)
			return nil
		},
	}
	o.addFlags(cmd)
	scope.add(cmd)
	f := cmd.Flags()
	f.StringVar(&ttl, "ttl", "", "How long to keep attachments, such as 90d")
	f.Int64Var(&revision, "expected-revision", 0, "Revision of the policy that you have read (required)")
	f.Int64Var(&fortRevision, "expected-fort-revision", 0, "Revision of the Fort's policy that you have read (required with inherit)")
	_ = cmd.MarkFlagRequired("expected-revision")
	return cmd
}
