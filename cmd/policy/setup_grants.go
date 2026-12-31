// SPDX-License-Identifier: Apache-2.0
package policy

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	commonv1 "github.com/Work-Fort/Proto/gen/go/workfort/common/v1"
	"github.com/google/uuid"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const setupGrantsBase = "/api/v1/policy/setup-grants"

func newSetupGrantsCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "setup-grants", Short: "Manage setup grants for newly created teams (policy admin)"}
	cmd.AddCommand(newSetupRulesCmd(), newSetupEnableCmd(), newSetupDisableCmd(), newSetupListCmd(), newSetupRevokeCmd(), newSetupBulkRevokeCmd())
	return cmd
}

// enumName is the last part of an enum value, in lower case.
func enumName(s fmt.Stringer, prefix string) string {
	return strings.ToLower(strings.TrimPrefix(s.String(), prefix))
}

func setupTime(t *timestamppb.Timestamp) string {
	if t == nil {
		return "-"
	}
	return t.AsTime().Format(time.RFC3339)
}

func printSetupRules(cmd *cobra.Command, rules []*commonv1.SetupGrantRule, revision int64) error {
	tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "SERVICE\tOPERATION\tSTATE\tACTIVE_GRANTS\tUPDATED_BY\tUPDATED_AT")
	for _, r := range rules {
		state := enumName(r.GetState(), "SETUP_GRANT_RULE_STATE_")
		if r.GetSuspensionReason() != 0 {
			state += " (" + enumName(r.GetSuspensionReason(), "SETUP_GRANT_SUSPENSION_REASON_") + ")"
		}
		by := r.GetUpdatedBy().GetUsername()
		if by == "" {
			by = "-"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%d\t%s\t%s\n", r.GetServicePrincipal(), r.GetOperation(), state, r.GetActiveGrantCount(), by, setupTime(r.GetUpdatedAt()))
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	_, err := fmt.Fprintf(cmd.OutOrStdout(), "Revision %d\n", revision)
	return err
}

func newSetupRulesCmd() *cobra.Command {
	var asJSON bool
	cmd := remoteCmd("rules", "List the rules and the operations that can be enabled", cobra.NoArgs, func(r *remote, cmd *cobra.Command, _ []string) error {
		var res commonv1.ListSetupGrantRulesResponse
		if err := r.call(cmd.Context(), http.MethodGet, setupGrantsBase+"/rules", nil, &res); err != nil {
			return err
		}
		if asJSON {
			return printMessage(cmd.OutOrStdout(), &res)
		}
		if err := printSetupRules(cmd, res.GetRules(), res.GetRevision()); err != nil {
			return err
		}
		_, err := fmt.Fprintf(cmd.OutOrStdout(), "Operations: %s\n", strings.Join(res.GetOperations(), ", "))
		return err
	})
	cmd.Flags().BoolVar(&asJSON, "json", false, "Print JSON")
	return cmd
}

// setupChangeFlags are those of enable and disable.
type setupChangeFlags struct {
	key, note string
	base      int64
}

func (f *setupChangeFlags) register(cmd *cobra.Command, base string) {
	cmd.Flags().StringVar(&f.key, "idempotency-key", "", "Key to repeat a request safely (default: a new one)")
	cmd.Flags().StringVar(&f.note, "note", "", "Note for the audit log")
	cmd.Flags().Int64Var(&f.base, "base-revision", 0, "Fail unless this is the current revision"+base)
}

func (f *setupChangeFlags) idempotencyKey() string {
	if f.key == "" {
		return uuid.NewString()
	}
	return f.key
}

func newSetupEnableCmd() *cobra.Command {
	f := &setupChangeFlags{}
	cmd := remoteCmd("enable <service> <operation>...", "Issue grants automatically for teams created from now on", cobra.MinimumNArgs(2), func(r *remote, cmd *cobra.Command, args []string) error {
		if !cmd.Flags().Changed("base-revision") {
			if f.key != "" {
				return errors.New("--idempotency-key needs --base-revision, so that the repeated request is the same")
			}
			var now commonv1.ListSetupGrantRulesResponse
			if err := r.call(cmd.Context(), http.MethodGet, setupGrantsBase+"/rules", nil, &now); err != nil {
				return err
			}
			f.base = now.GetRevision()
		}
		var res commonv1.EnableSetupGrantsResponse
		req := &commonv1.EnableSetupGrantsRequest{IdempotencyKey: f.idempotencyKey(), ServicePrincipal: args[0], Operations: args[1:], BaseRevision: &f.base, Note: f.note}
		if err := r.call(cmd.Context(), http.MethodPost, setupGrantsBase+"/rules/enable", req, &res); err != nil {
			return err
		}
		return printSetupRules(cmd, res.GetRules(), res.GetRevision())
	})
	f.register(cmd, " (default: the one read just before)")
	return cmd
}

func newSetupDisableCmd() *cobra.Command {
	f := &setupChangeFlags{}
	cmd := remoteCmd("disable <service> <operation>...", "Stop issuing new grants; issued ones keep working until revoked", cobra.MinimumNArgs(2), func(r *remote, cmd *cobra.Command, args []string) error {
		req := &commonv1.DisableSetupGrantsRequest{IdempotencyKey: f.idempotencyKey(), ServicePrincipal: args[0], Operations: args[1:], Note: f.note}
		if cmd.Flags().Changed("base-revision") {
			req.BaseRevision = &f.base
		}
		var res commonv1.DisableSetupGrantsResponse
		if err := r.call(cmd.Context(), http.MethodPost, setupGrantsBase+"/rules/disable", req, &res); err != nil {
			return err
		}
		return printSetupRules(cmd, res.GetRules(), res.GetRevision())
	})
	f.register(cmd, "")
	return cmd
}

func newSetupListCmd() *cobra.Command {
	var service, operation, team, page string
	var limit uint32
	var revoked, asJSON bool
	cmd := remoteCmd("grants", "List issued grants", cobra.NoArgs, func(r *remote, cmd *cobra.Command, _ []string) error {
		q := url.Values{}
		for k, v := range map[string]string{"service_principal": service, "operation": operation, "team_id": team, "page_token": page} {
			if v != "" {
				q.Set(k, v)
			}
		}
		if revoked {
			q.Set("include_revoked", "true")
		}
		if limit > 0 {
			q.Set("limit", strconv.FormatUint(uint64(limit), 10))
		}
		var res commonv1.ListSetupGrantsResponse
		if err := r.call(cmd.Context(), http.MethodGet, setupGrantsBase+"/grants?"+q.Encode(), nil, &res); err != nil {
			return err
		}
		if asJSON {
			return printMessage(cmd.OutOrStdout(), &res)
		}
		tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "SERVICE\tOPERATION\tTEAM\tSTATE\tISSUED_AT\tREVOKED_AT")
		for _, g := range res.GetGrants() {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", g.GetServicePrincipal(), g.GetOperation(), g.GetTeamId(), enumName(g.GetState(), "SETUP_GRANT_STATE_"), setupTime(g.GetIssuedAt()), setupTime(g.GetRevokedAt()))
		}
		if err := tw.Flush(); err != nil {
			return err
		}
		if next := res.GetNextPageToken(); next != "" {
			fmt.Fprintf(cmd.ErrOrStderr(), "more grants: --page-token %s\n", next)
		}
		return nil
	})
	cmd.Flags().StringVar(&service, "service", "", "Only this calling service")
	cmd.Flags().StringVar(&operation, "operation", "", "Only this operation")
	cmd.Flags().StringVar(&team, "team", "", "Only this Hive team ID")
	cmd.Flags().BoolVar(&revoked, "include-revoked", false, "Also list revoked grants")
	cmd.Flags().Uint32Var(&limit, "limit", 0, "Maximum number of grants to list (default: the server's)")
	cmd.Flags().StringVar(&page, "page-token", "", "Continue a list")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Print JSON")
	return cmd
}

func newSetupRevokeCmd() *cobra.Command {
	var note string
	cmd := remoteCmd("revoke <service> <operation> <team-id>", "Revoke one issued grant for good", cobra.ExactArgs(3), func(r *remote, cmd *cobra.Command, args []string) error {
		var res commonv1.RevokeSetupGrantResponse
		req := &commonv1.RevokeSetupGrantRequest{ServicePrincipal: args[0], Operation: args[1], TeamId: args[2], Note: note}
		if err := r.call(cmd.Context(), http.MethodPost, setupGrantsBase+"/grants/revoke", req, &res); err != nil {
			return err
		}
		_, err := fmt.Fprintf(cmd.OutOrStdout(), "Revoked at %s\n", setupTime(res.GetGrant().GetRevokedAt()))
		return err
	})
	cmd.Flags().StringVar(&note, "note", "", "Note for the audit log")
	return cmd
}

func newSetupBulkRevokeCmd() *cobra.Command {
	var note string
	var teams []string
	var all bool
	cmd := remoteCmd("bulk-revoke <service> <operation>...", "Revoke issued grants of some teams or of all teams for good", cobra.MinimumNArgs(2), func(r *remote, cmd *cobra.Command, args []string) error {
		if all == (len(teams) > 0) {
			return errors.New("give either --team or --all-teams")
		}
		var res commonv1.BulkRevokeSetupGrantsResponse
		req := &commonv1.BulkRevokeSetupGrantsRequest{ServicePrincipal: args[0], Operations: args[1:], TeamIds: teams, AllTeams: all, Note: note}
		if err := r.call(cmd.Context(), http.MethodPost, setupGrantsBase+"/grants/bulk-revoke", req, &res); err != nil {
			return err
		}
		_, err := fmt.Fprintf(cmd.OutOrStdout(), "Revoked %d grants\n", res.GetRevokedCount())
		return err
	})
	cmd.Flags().StringSliceVar(&teams, "team", nil, "Hive team ID (repeatable)")
	cmd.Flags().BoolVar(&all, "all-teams", false, "Every team")
	cmd.Flags().StringVar(&note, "note", "", "Note for the audit log")
	return cmd
}
