// SPDX-License-Identifier: Apache-2.0
package admin

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/Work-Fort/Proto/wire"
	"github.com/spf13/cobra"

	"github.com/Work-Fort/sharkfin/cmd/internal/restcall"
)

func newDeactivateExternalCmd() *cobra.Command {
	var opts restcall.Options
	var issuer, subject string
	cmd := &cobra.Command{
		Use:   "deactivate-external --issuer <url> --subject <sub>",
		Short: "Deactivate an outside user by OIDC issuer and subject, through the running daemon",
		Long: `Deactivate the account of an outside user, end its sessions, push registrations
and open connections. The user is named by an issuer of the daemon's
--oidc-issuers-file and the subject it gave them, both exactly as in the iss and
sub of its tokens: "https://a.example/" is not "https://a.example", which is what
the daemon trusts even if the file has the slash. Usernames are not accepted,
since they can change.

Unlike most admin commands this calls the running daemon (--daemon) and needs
credentials with manage_roles. It only succeeds when everything is done; run it
again after any error. "Not found" does not prove that an account was removed.`,
		Example: `  sharkfin admin deactivate-external --issuer https://id.testers.example --subject 6f1c1c52`,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if cmd.Flags().Changed("db") {
				return errors.New("--db has no effect here: this command calls the running daemon")
			}
			if issuer == "" || subject == "" {
				return errors.New("--issuer and --subject are required")
			}
			body, err := wire.Marshal(&sharkfinv1.DeactivateExternalIdentityRequest{Issuer: issuer, Subject: subject})
			if err != nil {
				return err
			}
			opts.Resolve(cmd)
			out, err := restcall.Do(cmd.Context(), &opts, http.MethodPost, "/api/v1/admin/external-identities/deactivate", json.RawMessage(body))
			if err != nil {
				return err
			}
			var res sharkfinv1.ChatIdentityActivation
			if err := wire.Unmarshal(out, &res); err != nil {
				return fmt.Errorf("decode response: %w", err)
			}
			if !res.GetDeactivated() {
				return errors.New("the daemon did not confirm the deactivation")
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Deactivated external identity %q (deactivated_at=%s)\n", res.GetUsername(), res.GetDeactivatedAt())
			return err
		},
	}
	cmd.Flags().StringVar(&issuer, "issuer", "", "Issuer URL exactly as in the iss of its tokens; a trailing slash makes a difference (required)")
	cmd.Flags().StringVar(&subject, "subject", "", "Subject (sub) the issuer gave the user, matched exactly (required)")
	opts.AddFlags(cmd)
	return cmd
}
