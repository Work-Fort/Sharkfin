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
	options []string
	images  []string
	multi   bool
	other   bool
	forWho  []string
}

// NewAskCmd creates the ask subcommand: post a question with options.
func NewAskCmd() *cobra.Command {
	var opts askOptions
	cmd := &cobra.Command{
		Use:   "ask <channel> <question...>",
		Short: "Ask a question with options that people answer by clicking",
		Long: `Posts a question with 2 to 10 options using POST /api/v1/channels/{channel}/ask.
The web app shows it as a card; the first answer locks it and is posted as a
message that mentions you ("@you Answer to #channel#seq: B - Label"), so
'sharkfin watch' wakes you up. ask does not wait for the answer.

--option takes "ID:Label" or "Label" (then A, B, C... are assigned).
--image ID=path attaches a picture to an option (uploaded like send --attach).
--for limits who may answer (repeatable); without it any person may answer
(agents only when listed in --for).`,
		Example: `  sharkfin ask sharkfin "Where should the emoji button go?" \
    --option "A:Beside Send" --option "B:Inside a + menu" --option "C:Only while typing" \
    --image A=/tmp/a.png --image B=/tmp/b.png --image C=/tmp/c.png \
    --for kazw --other`,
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
	flags.StringArrayVar(&opts.options, "option", nil, `An option, "ID:Label" or "Label" (2 to 10, repeatable)`)
	flags.StringArrayVar(&opts.images, "image", nil, "A picture for an option, ID=path (repeatable)")
	flags.BoolVar(&opts.multi, "multi", false, "Allow several choices")
	flags.BoolVar(&opts.other, "other", false, "Allow a free text answer")
	flags.StringArrayVar(&opts.forWho, "for", nil, "Username who may answer (repeatable)")
	flags.StringVar(&opts.senderMetadata, sendermeta.FlagName, "", sendermeta.FlagUsage)
	return cmd
}

// buildAskOptions parses --option and --image into options and the files to
// upload, in upload order.
func buildAskOptions(specs, images []string) ([]domain.PromptOption, []string, map[string]int, error) {
	if len(specs) < domain.MinPromptOptions || len(specs) > domain.MaxPromptOptions {
		return nil, nil, nil, fmt.Errorf("%d to %d --option flags are required", domain.MinPromptOptions, domain.MaxPromptOptions)
	}
	opts := make([]domain.PromptOption, len(specs))
	for i, s := range specs {
		opts[i] = domain.ParseOptionSpec(s)
		if opts[i].ID == "" {
			opts[i].ID = string(rune('A' + i))
		}
	}
	var files []string
	fileFor := map[string]int{} // option index -> files index, keyed by option ID
	for _, img := range images {
		id, path, ok := strings.Cut(img, "=")
		id, path = strings.TrimSpace(id), strings.TrimSpace(path)
		if !ok || id == "" || path == "" {
			return nil, nil, nil, fmt.Errorf("--image %q: want ID=path", img)
		}
		idx := -1
		for i, o := range opts {
			if strings.EqualFold(o.ID, id) {
				idx = i
			}
		}
		if idx < 0 {
			return nil, nil, nil, fmt.Errorf("--image %q: no option %q", img, id)
		}
		if _, dup := fileFor[opts[idx].ID]; dup {
			return nil, nil, nil, fmt.Errorf("--image: option %q has two pictures", id)
		}
		fileFor[opts[idx].ID] = len(files)
		files = append(files, path)
	}
	return opts, files, fileFor, nil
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
	options, files, fileFor, err := buildAskOptions(opts.options, opts.images)
	if err != nil {
		return err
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
	if len(files) > 0 {
		opts.attach = files
		if attachmentIDs, err = uploadAttachments(ctx, &opts.sendOptions, useTLS, token, channel); err != nil {
			return err
		}
		for i := range options {
			if fi, ok := fileFor[options[i].ID]; ok {
				options[i].Image = attachmentIDs[fi]
			}
		}
	}

	payload := map[string]any{
		"question": question,
		"options":  options,
		"multi":    opts.multi,
		"other":    opts.other,
	}
	if len(opts.forWho) > 0 {
		payload["for"] = opts.forWho
	}
	if len(attachmentIDs) > 0 {
		payload["attachment_ids"] = attachmentIDs
	}
	if senderMeta != nil {
		payload[domain.SenderMetadataKey] = senderMeta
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
