// SPDX-License-Identifier: Apache-2.0
package send

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/Work-Fort/sharkfin/cmd/internal/sendermeta"
	"github.com/Work-Fort/sharkfin/pkg/config"
	"github.com/Work-Fort/sharkfin/pkg/domain"
)

type askOptions struct {
	sendOptions
	options    []string
	images     []string
	media      []string
	multi      bool
	checklist  bool
	other      bool
	otherLabel string
	forWho     []string
}

// NewAskCmd creates the ask subcommand: post a question with options.
func NewAskCmd() *cobra.Command {
	var opts askOptions
	cmd := &cobra.Command{
		Use:   "ask <channel> <question...>",
		Short: "Ask a question with options that people answer by clicking",
		Long: `Posts a question with 2 to 10 options using POST /api/v1/channels/{channel}/ask
(1 option is enough with --other, e.g. Approve plus free text notes).
The web app shows it as a card; the first answer locks it and is posted as a
message that mentions you ("@you Answer to #channel#seq: B - Label"), so
'sharkfin watch' wakes you up. ask does not wait for the answer.
'sharkfin ask withdraw <channel#N>' closes a question you no longer need.

--option takes "ID:Label" or "Label" (then A, B, C... are assigned).
--image ID=path attaches a picture to an option (uploaded like send --attach).
--video/--media ID=path attaches a video (or picture) to an option; a bare
path shows it above the options (one at most), e.g. a cut to review.
--other allows a free text answer; --other-label names it (default "Other").
--for limits who may answer (repeatable); without it any person may answer
(agents only when listed in --for).

--reply-to (repeatable) makes the answers, ticks and notes mention those
users, mention groups or project handles instead of you, e.g. --reply-to flow.

--checklist posts a stateful checklist instead (1 to 10 items; excludes
--multi). Items are ticked one by one; every tick or untick is posted as a
message that mentions you ("@you Checked off [1/3] on #channel#seq: A - Tag"),
and the card locks with "@you Completed checklist ..." once every item is
checked. With --other, notes can be sent without locking the checklist.`,
		Example: `  sharkfin ask sharkfin "Where should the emoji button go?" \
    --option "A:Beside Send" --option "B:Inside a + menu" --option "C:Only while typing" \
    --image A=/tmp/a.png --image B=/tmp/b.png --image C=/tmp/c.png \
    --for kazw --other

  # Review a single cut: approve, or answer with notes.
  sharkfin ask sharkfin "Review this cut" --video /tmp/cut.mp4 \
    --option "A:Approve" --other --other-label "Notes" --for kazw

  # A checklist ticked off item by item.
  sharkfin ask sharkfin "Release v0.50" --checklist \
    --option "A:Tag" --option "B:Build image" --option "C:Deploy" --for kazw --other --other-label "Notes"

  # Pick between videos.
  sharkfin ask sharkfin "Which intro?" --option "A:Fast" --option "B:Slow" \
    --video A=/tmp/fast.mp4 --video B=/tmp/slow.mp4 --for kazw`,
		Args: cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.addr = viper.GetString("daemon")
			opts.clientVersion = cmd.Root().Version
			opts.clientCert = firstNonEmpty(opts.clientCert, os.Getenv("SHARKFIN_CLIENT_CERT"))
			opts.clientKey = firstNonEmpty(opts.clientKey, os.Getenv("SHARKFIN_CLIENT_KEY"))
			opts.caCert = firstNonEmpty(opts.caCert, os.Getenv("SHARKFIN_CA_CERT"))
			if opts.out == nil {
				opts.out = cmd.OutOrStdout()
			}
			if opts.errOut == nil {
				opts.errOut = cmd.ErrOrStderr()
			}
			channel := strings.TrimSpace(args[0])
			if channel == "" {
				return errors.New("channel is required")
			}
			return runAsk(cmd.Context(), &opts, channel, strings.Join(args[1:], " "))
		},
	}
	flags := cmd.Flags()
	flags.StringVar(&opts.credentialsFile, "credentials-file", "", "Path to credentials file containing Bearer key/token")
	flags.StringVar(&opts.clientCert, "client-cert", "", "Client TLS certificate PEM path for mTLS")
	flags.StringVar(&opts.clientKey, "client-key", "", "Client TLS private key PEM path for mTLS")
	flags.StringVar(&opts.caCert, "ca-cert", "", "CA certificate PEM path for server verification")
	flags.StringVar(&opts.format, "format", "line", "Output format: line or json")
	flags.StringArrayVar(&opts.options, "option", nil, `An option, "ID:Label" or "Label" (2 to 10, or 1 with --other; repeatable)`)
	flags.StringArrayVar(&opts.images, "image", nil, "A picture for an option, ID=path (repeatable)")
	flags.StringArrayVar(&opts.media, "video", nil, "A video for an option, ID=path, or a bare path to show above the options (repeatable)")
	flags.StringArrayVar(&opts.media, "media", nil, "Same as --video (videos or pictures)")
	flags.BoolVar(&opts.multi, "multi", false, "Allow several choices")
	flags.BoolVar(&opts.checklist, "checklist", false, "Post a stateful checklist ticked item by item (1 to 10 --option items; excludes --multi)")
	flags.BoolVar(&opts.other, "other", false, "Allow a free text answer")
	flags.StringVar(&opts.otherLabel, "other-label", "", `Label of the free text answer (default "Other"), e.g. "Notes"`)
	flags.StringArrayVar(&opts.forWho, "for", nil, "Username who may answer (repeatable)")
	flags.StringVar(&opts.senderMetadata, sendermeta.FlagName, "", sendermeta.FlagUsage)
	flags.StringArrayVar(&opts.replyTo, "reply-to", nil, "Who the answers, ticks and notes mention instead of you: a user, mention group or project handle (repeatable, max 10). Default for an agent holding a claimed handle in a channel: that handle; pass your own username to opt out")
	cmd.AddCommand(newWithdrawCmd())
	return cmd
}

// askPlan is the parsed --option, --image and --video flags: the options and
// the files to upload, in upload order.
type askPlan struct {
	options []domain.PromptOption
	files   []string
	// imageFor and mediaFor map an option ID to its index in files.
	imageFor map[string]int
	mediaFor map[string]int
	// promptMedia is the index in files of the media shown above the
	// options, or -1.
	promptMedia int
}

// buildAskPlan parses --option, --image and --video/--media. oneOption
// allows a single option (--other or --checklist).
func buildAskPlan(specs, images, media []string, oneOption bool) (*askPlan, error) {
	minOptions := domain.MinPromptOptions
	if oneOption {
		minOptions = 1
	}
	if len(specs) < minOptions || len(specs) > domain.MaxPromptOptions {
		if oneOption {
			return nil, fmt.Errorf("1 to %d --option flags are required", domain.MaxPromptOptions)
		}
		return nil, fmt.Errorf("%d to %d --option flags are required (or 1 with --other)", domain.MinPromptOptions, domain.MaxPromptOptions)
	}
	plan := &askPlan{
		options:     make([]domain.PromptOption, len(specs)),
		imageFor:    map[string]int{},
		mediaFor:    map[string]int{},
		promptMedia: -1,
	}
	for i, s := range specs {
		plan.options[i] = domain.ParseOptionSpec(s)
		if plan.options[i].ID == "" {
			plan.options[i].ID = string(rune('A' + i))
		}
	}
	optionID := func(flag, spec, id string) (string, error) {
		for _, o := range plan.options {
			if strings.EqualFold(o.ID, id) {
				_, hasImage := plan.imageFor[o.ID]
				_, hasMedia := plan.mediaFor[o.ID]
				if hasImage || hasMedia {
					return "", fmt.Errorf("%s %q: option %q already has a picture or video", flag, spec, id)
				}
				return o.ID, nil
			}
		}
		return "", fmt.Errorf("%s %q: no option %q", flag, spec, id)
	}
	for _, img := range images {
		id, path, ok := strings.Cut(img, "=")
		id, path = strings.TrimSpace(id), strings.TrimSpace(path)
		if !ok || id == "" || path == "" {
			return nil, fmt.Errorf("--image %q: want ID=path", img)
		}
		oid, err := optionID("--image", img, id)
		if err != nil {
			return nil, err
		}
		plan.imageFor[oid] = len(plan.files)
		plan.files = append(plan.files, path)
	}
	for _, m := range media {
		id, path, ok := strings.Cut(m, "=")
		id, path = strings.TrimSpace(id), strings.TrimSpace(path)
		if !ok {
			// A bare path: shown above the options.
			path = strings.TrimSpace(m)
			if path == "" {
				return nil, fmt.Errorf("--video %q: want ID=path or path", m)
			}
			if plan.promptMedia >= 0 {
				return nil, errors.New("--video: only one video can be shown above the options (use ID=path for options)")
			}
			plan.promptMedia = len(plan.files)
			plan.files = append(plan.files, path)
			continue
		}
		if id == "" || path == "" {
			return nil, fmt.Errorf("--video %q: want ID=path or path", m)
		}
		oid, err := optionID("--video", m, id)
		if err != nil {
			return nil, err
		}
		plan.mediaFor[oid] = len(plan.files)
		plan.files = append(plan.files, path)
	}
	return plan, nil
}

func runAsk(ctx context.Context, opts *askOptions, channel, question string) error {
	switch opts.format {
	case "line", "json":
	default:
		return fmt.Errorf("invalid --format %q (want line or json)", opts.format)
	}
	if (opts.clientCert != "") != (opts.clientKey != "") {
		return errors.New("--client-cert and --client-key must be set together")
	}
	if opts.checklist && opts.multi {
		return errors.New("--checklist and --multi are mutually exclusive")
	}
	plan, err := buildAskPlan(opts.options, opts.images, opts.media, opts.other || opts.checklist)
	if err != nil {
		return err
	}
	if strings.TrimSpace(opts.otherLabel) != "" && !opts.other {
		return errors.New("--other-label needs --other")
	}
	options := plan.options
	replyTo, err := domain.NormalizeReplyTo(opts.replyTo)
	if err != nil {
		return fmt.Errorf("--reply-to: %w", err)
	}
	senderMeta, err := sendermeta.Resolve(opts.senderMetadata, opts.errOut)
	if err != nil {
		return err
	}
	token, err := resolveToken(&opts.sendOptions)
	if err != nil {
		return err
	}
	httpClient, useTLS, err := buildHTTPClient(&opts.sendOptions)
	if err != nil {
		return err
	}
	var attachmentIDs []string
	var promptMedia string
	if len(plan.files) > 0 {
		opts.attach = plan.files
		if attachmentIDs, err = uploadAttachments(ctx, &opts.sendOptions, useTLS, token, channel); err != nil {
			return err
		}
		for i := range options {
			if fi, ok := plan.imageFor[options[i].ID]; ok {
				options[i].Image = attachmentIDs[fi]
			}
			if fi, ok := plan.mediaFor[options[i].ID]; ok {
				options[i].Media = attachmentIDs[fi]
			}
		}
		if plan.promptMedia >= 0 {
			promptMedia = attachmentIDs[plan.promptMedia]
		}
	}

	payload := map[string]any{
		"question": question,
		"options":  options,
		"multi":    opts.multi,
		"other":    opts.other,
	}
	if opts.checklist {
		payload["checklist"] = true
	}
	if len(opts.forWho) > 0 {
		payload["for"] = opts.forWho
	}
	if len(attachmentIDs) > 0 {
		payload["attachment_ids"] = attachmentIDs
	}
	if promptMedia != "" {
		payload["media"] = promptMedia
	}
	if label := strings.TrimSpace(opts.otherLabel); label != "" {
		payload["other_label"] = label
	}
	if senderMeta != nil {
		payload[domain.SenderMetadataKey] = senderMeta
	}
	if len(replyTo) > 0 {
		payload["reply_to"] = replyTo
	}
	reqBytes, _ := json.Marshal(payload)
	endpoint, err := buildAPIURL(opts.addr, useTLS, "/api/v1/channels/"+url.PathEscape(channel)+"/ask")
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(reqBytes))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("post question: %w", err)
	}
	defer resp.Body.Close()
	config.WarnIfServerNewer(opts.clientVersion, resp.Header.Get("X-Sharkfin-Version"), os.Stderr)
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("ask failed (%s): %s", resp.Status, strings.TrimSpace(string(respBody)))
	}
	var parsed struct {
		ID      int64  `json:"id"`
		Seq     int64  `json:"seq"`
		Channel string `json:"channel"`
	}
	_ = json.Unmarshal(respBody, &parsed)
	if parsed.Channel == "" {
		parsed.Channel = channel
	}
	if opts.format == "json" {
		b, _ := json.Marshal(parsed)
		fmt.Fprintln(opts.out, string(b))
		return nil
	}
	fmt.Fprintf(opts.out, "sent #%s#%d (id=%d)\n", parsed.Channel, parsed.Seq, parsed.ID)
	return nil
}
