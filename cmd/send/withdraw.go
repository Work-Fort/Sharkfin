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
	"os"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/Work-Fort/sharkfin/cmd/internal/msgref"
	"github.com/Work-Fort/sharkfin/pkg/config"
)

// newWithdrawCmd creates 'ask withdraw': close your own open question.
func newWithdrawCmd() *cobra.Command {
	var opts sendOptions
	var channel, reason string
	cmd := &cobra.Command{
		Use:   "withdraw <channel#N | message-id>",
		Short: "Withdraw a question you asked, so nobody can answer it any more",
		Long: `Closes a question or checklist you asked with 'sharkfin ask'. Its card locks
and reads "Withdrawn by @you", with --reason if given. No message is posted.
A question that is already answered can't be withdrawn.

The question is a channel reference (sharkfin#42, '#sharkfin#42', sharkfin/42,
or -c sharkfin 42), where N is the per-channel message number, or a bare
global message ID.`,
		Example: `  sharkfin ask withdraw sharkfin#42 --reason "Asked again with better options"`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.addr = viper.GetString("daemon")
			opts.clientVersion = cmd.Root().Version
			opts.clientCert = firstNonEmpty(opts.clientCert, os.Getenv("SHARKFIN_CLIENT_CERT"))
			opts.clientKey = firstNonEmpty(opts.clientKey, os.Getenv("SHARKFIN_CLIENT_KEY"))
			opts.caCert = firstNonEmpty(opts.caCert, os.Getenv("SHARKFIN_CA_CERT"))
			opts.out = cmd.OutOrStdout()
			tgt, err := msgref.Parse(args[0], channel)
			if err != nil {
				return err
			}
			return runWithdrawal(cmd.Context(), &opts, tgt, strings.TrimSpace(reason))
		},
	}
	flags := cmd.Flags()
	flags.StringVar(&opts.credentialsFile, "credentials-file", "", "Path to credentials file containing Bearer key/token")
	flags.StringVar(&opts.clientCert, "client-cert", "", "Client TLS certificate PEM path for mTLS")
	flags.StringVar(&opts.clientKey, "client-key", "", "Client TLS private key PEM path for mTLS")
	flags.StringVar(&opts.caCert, "ca-cert", "", "CA certificate PEM path for server verification")
	flags.StringVar(&opts.format, "format", "line", "Output format: line or json")
	flags.StringVarP(&channel, "channel", "c", "", "Channel of the question; the argument is then its per-channel number")
	flags.StringVar(&reason, "reason", "", "Why, shown on the card")
	return cmd
}

func runWithdrawal(ctx context.Context, opts *sendOptions, tgt msgref.Target, reason string) error {
	switch opts.format {
	case "line", "json":
	default:
		return fmt.Errorf("invalid --format %q (want line or json)", opts.format)
	}
	if (opts.clientCert != "") != (opts.clientKey != "") {
		return errors.New("--client-cert and --client-key must be set together")
	}
	token, err := resolveToken(opts)
	if err != nil {
		return err
	}
	httpClient, useTLS, err := buildHTTPClient(opts)
	if err != nil {
		return err
	}
	payload := map[string]any{"withdrawn": true}
	if reason != "" {
		payload["summary"] = reason
	}
	reqBytes, _ := json.Marshal(payload)
	endpoint, err := buildAPIURL(opts.addr, useTLS, tgt.APIPath()+"/a2ui-resolve")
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
		return fmt.Errorf("withdraw question: %w", err)
	}
	defer resp.Body.Close()
	config.WarnIfServerNewer(opts.clientVersion, resp.Header.Get("X-Sharkfin-Version"), os.Stderr)
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("read response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("withdraw failed (%s): %s", resp.Status, strings.TrimSpace(string(respBody)))
	}
	var parsed struct {
		MessageID int64  `json:"message_id"`
		Seq       int64  `json:"seq"`
		Channel   string `json:"channel"`
		Response  struct {
			Withdrawn bool `json:"withdrawn"`
		} `json:"response"`
	}
	if err := json.Unmarshal(respBody, &parsed); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	if !parsed.Response.Withdrawn {
		return errors.New("the server did not withdraw the question (it may be too old for withdrawals)")
	}
	if opts.format == "json" {
		fmt.Fprintln(opts.out, strings.TrimSpace(string(respBody)))
		return nil
	}
	fmt.Fprintf(opts.out, "withdrew #%s#%d (id=%d)\n", parsed.Channel, parsed.Seq, parsed.MessageID)
	return nil
}
