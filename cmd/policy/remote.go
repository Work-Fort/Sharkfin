// SPDX-License-Identifier: Apache-2.0
package policy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	policyv1 "github.com/Work-Fort/Proto/gen/go/workfort/policy/v1"
	"github.com/Work-Fort/Proto/wire"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/proto"

	"github.com/Work-Fort/sharkfin/cmd/internal/restcall"
)

const (
	sharedBase     = "/api/v1/policy/shared"
	activationPath = "/api/v1/admin/policy/activation"
	// maxSaveAttempts limits how often an edit starts again after somebody
	// else saved the policy first.
	maxSaveAttempts = 5
)

// remote is the daemon a command talks to.
type remote struct{ opts restcall.Options }

func remoteCmd(use, short string, args cobra.PositionalArgs, run func(r *remote, cmd *cobra.Command, args []string) error) *cobra.Command {
	r := &remote{}
	cmd := &cobra.Command{Use: use, Short: short, Args: args, RunE: func(cmd *cobra.Command, args []string) error {
		r.opts.Resolve(cmd)
		return run(r, cmd, args)
	}}
	r.opts.AddFlags(cmd)
	return cmd
}

func (r *remote) call(ctx context.Context, method, path string, req, res proto.Message) error {
	var body any
	if req != nil {
		raw, err := wire.Marshal(req)
		if err != nil {
			return err
		}
		body = json.RawMessage(raw)
	}
	out, err := restcall.Do(ctx, &r.opts, method, path, body)
	if err != nil {
		return err
	}
	if err := wire.Unmarshal(out, res); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	return nil
}

func (r *remote) get(ctx context.Context) (*policyv1.PolicySnapshot, error) {
	var res policyv1.GetPolicyResponse
	if err := r.call(ctx, http.MethodGet, sharedBase, nil, &res); err != nil {
		return nil, err
	}
	if res.GetSnapshot().GetPolicy() == nil {
		return nil, errors.New("the daemon sent no policy")
	}
	return res.GetSnapshot(), nil
}

func isConflict(err error) bool {
	var status *restcall.StatusError
	return errors.As(err, &status) && status.Code == http.StatusConflict
}

// explain turns the report of a refused save into an error to read.
func explain(err error) error {
	var status *restcall.StatusError
	if !errors.As(err, &status) || status.Code != http.StatusUnprocessableEntity {
		return err
	}
	var res policyv1.ReplacePolicyResponse // a rollback answers the same fields
	if wire.Unmarshal([]byte(status.Body), &res) != nil || res.GetReport() == nil {
		return err
	}
	lines := []string{"the policy was not saved:"}
	for _, i := range res.GetReport().GetIssues() {
		if i.GetSeverity() == "error" {
			lines = append(lines, strings.TrimPrefix(i.GetPath()+": ", ": ")+i.GetMessage())
		}
	}
	for _, t := range res.GetReport().GetTests() {
		if !t.GetPassed() {
			lines = append(lines, fmt.Sprintf("test %q: %s %s is allowed=%t, want %t", t.GetTestName(), t.GetPrincipal(), t.GetPermission(), t.GetAllowed(), t.GetWantAllowed()))
		}
	}
	return errors.New(strings.Join(lines, "\n  "))
}

type writeFlags struct {
	note string
	base int64
}

func (f *writeFlags) register(cmd *cobra.Command) {
	cmd.Flags().StringVar(&f.note, "note", "", "Note recorded on the new revision")
	cmd.Flags().Int64Var(&f.base, "base-revision", 0, "Fail unless this is the current revision (default: start again when somebody else saved first)")
}

// edit reads the policy, changes it and saves it. When somebody else saved
// meanwhile it starts again from the new policy, so change runs once for each
// attempt and must refuse a policy that no longer has what it is to change.
func (r *remote) edit(cmd *cobra.Command, f *writeFlags, change func(p *policyv1.Policy) error) error {
	ctx := cmd.Context()
	pinned := cmd.Flags().Changed("base-revision")
	for attempt := 1; ; attempt++ {
		snapshot, err := r.get(ctx)
		if err != nil {
			return err
		}
		revision := snapshot.GetRevision().GetRevision()
		if pinned && revision != f.base {
			return fmt.Errorf("the current revision is %d, not %d", revision, f.base)
		}
		p := snapshot.GetPolicy()
		if err := change(p); err != nil {
			return err
		}
		req := &policyv1.ReplacePolicyRequest{Draft: &policyv1.PolicyDraft{Source: &policyv1.PolicyDraft_Policy{Policy: p}}, BaseRevision: &revision, Note: f.note}
		var res policyv1.ReplacePolicyResponse
		err = r.call(ctx, http.MethodPut, sharedBase, req, &res)
		if err == nil {
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Saved revision %d\n", res.GetRevision().GetRevision())
			if n := res.GetReport().GetCommentsDropped(); n > 0 {
				fmt.Fprintf(cmd.ErrOrStderr(), "warning: %d comments could not be kept\n", n)
			}
			return err
		}
		if !isConflict(err) || pinned {
			return explain(err)
		}
		if attempt == maxSaveAttempts {
			return fmt.Errorf("the policy kept changing; gave up after %d attempts: %w", attempt, err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(attempt) * 50 * time.Millisecond):
		}
	}
}

func editCmd(use, short string, args cobra.PositionalArgs, run func(r *remote, cmd *cobra.Command, f *writeFlags, args []string) error) *cobra.Command {
	f := &writeFlags{}
	cmd := remoteCmd(use, short, args, func(r *remote, cmd *cobra.Command, args []string) error { return run(r, cmd, f, args) })
	f.register(cmd)
	return cmd
}

func printMessage(w io.Writer, m proto.Message) error {
	raw, err := wire.Marshal(m)
	if err != nil {
		return err
	}
	return printJSON(w, json.RawMessage(raw))
}

func printJSON(w io.Writer, v any) error {
	out, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(w, string(out))
	return err
}

func newShowCmd() *cobra.Command {
	var asJSON bool
	cmd := remoteCmd("show", "Show the daemon's current policy", cobra.NoArgs, func(r *remote, cmd *cobra.Command, _ []string) error {
		s, err := r.get(cmd.Context())
		if err != nil {
			return err
		}
		if asJSON {
			return printMessage(cmd.OutOrStdout(), s)
		}
		_, err = fmt.Fprintln(cmd.OutOrStdout(), strings.TrimRight(s.GetHujson(), "\n"))
		return err
	})
	cmd.Flags().BoolVar(&asJSON, "json", false, "Print the revision and the structured policy as JSON")
	return cmd
}

func findGroup(p *policyv1.Policy, name string) *policyv1.Group {
	for _, g := range p.GetGroups() {
		if g.GetName() == name {
			return g
		}
	}
	return nil
}

func newGroupCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "group", Aliases: []string{"groups"}, Short: "Manage policy groups on the daemon"}
	cmd.AddCommand(
		remoteCmd("list [group]", "List groups and their members", cobra.MaximumNArgs(1), func(r *remote, cmd *cobra.Command, args []string) error {
			s, err := r.get(cmd.Context())
			if err != nil {
				return err
			}
			groups := s.GetPolicy().GetGroups()
			if len(args) == 1 {
				g := findGroup(s.GetPolicy(), args[0])
				if g == nil {
					return fmt.Errorf("no group %q", args[0])
				}
				groups = []*policyv1.Group{g}
			}
			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			fmt.Fprintln(tw, "GROUP\tMEMBERS")
			for _, g := range groups {
				fmt.Fprintf(tw, "%s\t%s\n", g.GetName(), strings.Join(g.GetMembers(), ", "))
			}
			return tw.Flush()
		}),
		editCmd("add-member <group> <principal>...", "Add principals to a group, creating it if needed", cobra.MinimumNArgs(2),
			func(r *remote, cmd *cobra.Command, f *writeFlags, args []string) error {
				return r.edit(cmd, f, func(p *policyv1.Policy) error {
					g := findGroup(p, args[0])
					if g == nil {
						g = &policyv1.Group{Name: args[0]}
						p.Groups = append(p.Groups, g)
					}
					for _, who := range args[1:] {
						if !slices.Contains(g.Members, who) {
							g.Members = append(g.Members, who)
						}
					}
					return nil
				})
			}),
		editCmd("remove-member <group> <principal>...", "Remove principals from a group", cobra.MinimumNArgs(2),
			func(r *remote, cmd *cobra.Command, f *writeFlags, args []string) error {
				return r.edit(cmd, f, func(p *policyv1.Policy) error {
					g := findGroup(p, args[0])
					if g == nil {
						return fmt.Errorf("no group %q", args[0])
					}
					for _, who := range args[1:] {
						if !slices.Contains(g.Members, who) {
							return fmt.Errorf("%s is not in group %q", who, args[0])
						}
						g.Members = slices.DeleteFunc(g.Members, func(m string) bool { return m == who })
					}
					return nil
				})
			}),
		editCmd("delete <group>", "Delete a group", cobra.ExactArgs(1),
			func(r *remote, cmd *cobra.Command, f *writeFlags, args []string) error {
				return r.edit(cmd, f, func(p *policyv1.Policy) error {
					if findGroup(p, args[0]) == nil {
						return fmt.Errorf("no group %q", args[0])
					}
					p.Groups = slices.DeleteFunc(p.Groups, func(g *policyv1.Group) bool { return g.GetName() == args[0] })
					return nil
				})
			}),
	)
	return cmd
}

type ruleFlags struct {
	id, description                                     string
	principals, capabilities, scope, addWho, removedWho []string
}

func (f *ruleFlags) register(cmd *cobra.Command) {
	cmd.Flags().StringSliceVar(&f.principals, "principal", nil, "Username, group:<name>, team:<slug> or type:user|agent|service (repeatable)")
	cmd.Flags().StringSliceVar(&f.capabilities, "capability", nil, "Capability, for example sharkfin:channel:read (repeatable)")
	cmd.Flags().StringSliceVar(&f.scope, "scope", nil, "Limit the capabilities: channel=<name>, handle=<slug> or to=<principal> (repeatable)")
	cmd.Flags().StringVar(&f.description, "description", "", "Rule description")
}

func (f *ruleFlags) apply(cmd *cobra.Command, rule *policyv1.Rule) error {
	changed := cmd.Flags().Changed
	if changed("principal") {
		rule.Principals = f.principals
	}
	if changed("description") {
		rule.Description = f.description
	}
	if changed("capability") {
		var scope map[string]string
		if len(rule.Grants) > 0 {
			scope = rule.Grants[0].GetScope()
		}
		rule.Grants = nil
		for _, c := range f.capabilities {
			rule.Grants = append(rule.Grants, &policyv1.Grant{Permission: c, Scope: scope})
		}
	}
	if changed("scope") {
		scope := map[string]string{}
		for _, s := range f.scope {
			key, value, ok := strings.Cut(s, "=")
			if !ok || key == "" || value == "" {
				return fmt.Errorf("invalid --scope %q: want key=value", s)
			}
			scope[key] = value
		}
		for _, g := range rule.Grants {
			g.Scope = scope
		}
	}
	for _, who := range f.addWho {
		if !slices.Contains(rule.Principals, who) {
			rule.Principals = append(rule.Principals, who)
		}
	}
	for _, who := range f.removedWho {
		if !slices.Contains(rule.Principals, who) {
			return fmt.Errorf("%s is not in rule %q", who, rule.GetId())
		}
		rule.Principals = slices.DeleteFunc(rule.Principals, func(p string) bool { return p == who })
	}
	return nil
}

// sameRule finds a rule by id. Some ids are only places in a list, so on a
// later attempt the rule has to be the one the first attempt saw.
func sameRule(id string) func(p *policyv1.Policy) (*policyv1.Rule, error) {
	var first *policyv1.Rule
	return func(p *policyv1.Policy) (*policyv1.Rule, error) {
		i := slices.IndexFunc(p.GetRules(), func(r *policyv1.Rule) bool { return r.GetId() == id })
		if i < 0 {
			return nil, fmt.Errorf("no rule %q", id)
		}
		rule := p.Rules[i]
		if first == nil {
			first = proto.Clone(rule).(*policyv1.Rule)
		} else if !proto.Equal(first, rule) {
			return nil, fmt.Errorf("somebody else changed rule %q meanwhile: look at it again", id)
		}
		return rule, nil
	}
}

func grantText(g *policyv1.Grant) string {
	var scope []string
	for k, v := range g.GetScope() {
		scope = append(scope, k+"="+v)
	}
	if len(scope) == 0 {
		return g.GetPermission()
	}
	slices.Sort(scope)
	return g.GetPermission() + "[" + strings.Join(scope, ",") + "]"
}

func newRuleCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "rule", Aliases: []string{"rules"}, Short: "Manage policy rules on the daemon"}

	var added, updated ruleFlags
	addCmd := editCmd("add", "Add a rule", cobra.NoArgs, func(r *remote, cmd *cobra.Command, f *writeFlags, _ []string) error {
		return r.edit(cmd, f, func(p *policyv1.Policy) error {
			if added.id != "" && slices.ContainsFunc(p.GetRules(), func(r *policyv1.Rule) bool { return r.GetId() == added.id }) {
				return fmt.Errorf("rule %q already exists", added.id)
			}
			rule := &policyv1.Rule{Id: added.id}
			if err := added.apply(cmd, rule); err != nil {
				return err
			}
			p.Rules = append(p.Rules, rule)
			return nil
		})
	})
	added.register(addCmd)
	addCmd.Flags().StringVar(&added.id, "id", "", "Rule ID; channel, handle and direct message rules get theirs from the daemon")
	_ = addCmd.MarkFlagRequired("principal")
	_ = addCmd.MarkFlagRequired("capability")

	updateCmd := editCmd("update <rule-id>", "Change fields of a rule", cobra.ExactArgs(1), func(r *remote, cmd *cobra.Command, f *writeFlags, args []string) error {
		find := sameRule(args[0])
		return r.edit(cmd, f, func(p *policyv1.Policy) error {
			rule, err := find(p)
			if err != nil {
				return err
			}
			return updated.apply(cmd, rule)
		})
	})
	updated.register(updateCmd)
	updateCmd.Flags().StringSliceVar(&updated.addWho, "add-principal", nil, "Add a principal and keep the others (repeatable)")
	updateCmd.Flags().StringSliceVar(&updated.removedWho, "remove-principal", nil, "Remove a principal (repeatable)")
	updateCmd.MarkFlagsOneRequired("principal", "capability", "scope", "description", "add-principal", "remove-principal")

	cmd.AddCommand(
		remoteCmd("list [rule-id]", "List rules", cobra.MaximumNArgs(1), func(r *remote, cmd *cobra.Command, args []string) error {
			s, err := r.get(cmd.Context())
			if err != nil {
				return err
			}
			if len(args) == 1 {
				rule, err := sameRule(args[0])(s.GetPolicy())
				if err != nil {
					return err
				}
				return printMessage(cmd.OutOrStdout(), rule)
			}
			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			fmt.Fprintln(tw, "ID\tPRINCIPALS\tCAPABILITIES")
			for _, rule := range s.GetPolicy().GetRules() {
				var grants []string
				for _, g := range rule.GetGrants() {
					grants = append(grants, grantText(g))
				}
				fmt.Fprintf(tw, "%s\t%s\t%s\n", rule.GetId(), strings.Join(rule.GetPrincipals(), ", "), strings.Join(grants, ", "))
			}
			return tw.Flush()
		}),
		addCmd, updateCmd,
		editCmd("delete <rule-id>", "Delete a rule", cobra.ExactArgs(1), func(r *remote, cmd *cobra.Command, f *writeFlags, args []string) error {
			find := sameRule(args[0])
			return r.edit(cmd, f, func(p *policyv1.Policy) error {
				rule, err := find(p)
				if err != nil {
					return err
				}
				p.Rules = slices.DeleteFunc(p.Rules, func(r *policyv1.Rule) bool { return r == rule })
				return nil
			})
		}),
	)
	return cmd
}

func newEvalCmd() *cobra.Command {
	var principal, permission, pageToken string
	var scope map[string]string
	var anywhere bool
	cmd := remoteCmd("eval", "Ask who may do what, and why", cobra.NoArgs, func(r *remote, cmd *cobra.Command, _ []string) error {
		req := &policyv1.EvalPolicyRequest{Permission: permission, Resource: scope, Anywhere: anywhere}
		if principal != "" {
			req.Principal = &principal
		}
		if pageToken != "" {
			req.PageToken = &pageToken
		}
		var res policyv1.EvalPolicyResponse
		if err := r.call(cmd.Context(), http.MethodPost, sharedBase+"/eval", req, &res); err != nil {
			return err
		}
		return printMessage(cmd.OutOrStdout(), &res)
	})
	cmd.Flags().StringVar(&principal, "principal", "", "Username; leave out to list everyone who may")
	cmd.Flags().StringVar(&permission, "permission", "", "Capability; leave out to list all of the principal's")
	cmd.Flags().StringToStringVar(&scope, "resource", nil, "What it is about, for example channel=general")
	cmd.Flags().BoolVar(&anywhere, "anywhere", false, "Ask about any channel, handle or recipient")
	cmd.Flags().StringVar(&pageToken, "page-token", "", "Continue a list")
	cmd.MarkFlagsOneRequired("principal", "permission")
	return cmd
}

func newRevisionsCmd() *cobra.Command {
	var before int64
	var limit uint32
	cmd := remoteCmd("revisions [revision]", "List policy revisions, or show one", cobra.MaximumNArgs(1), func(r *remote, cmd *cobra.Command, args []string) error {
		if len(args) == 1 {
			var res policyv1.GetPolicyRevisionResponse
			if err := r.call(cmd.Context(), http.MethodGet, sharedBase+"/revisions/"+url.PathEscape(args[0]), nil, &res); err != nil {
				return err
			}
			_, err := fmt.Fprintln(cmd.OutOrStdout(), res.GetSnapshot().GetHujson())
			return err
		}
		q := url.Values{"limit": {strconv.FormatUint(uint64(limit), 10)}}
		if before > 0 {
			q.Set("before", strconv.FormatInt(before, 10))
		}
		var res policyv1.ListPolicyRevisionsResponse
		if err := r.call(cmd.Context(), http.MethodGet, sharedBase+"/revisions?"+q.Encode(), nil, &res); err != nil {
			return err
		}
		tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "REVISION\tCREATED_BY\tCREATED_AT\tSHA256\tNOTE")
		for _, rev := range res.GetRevisions() {
			note := rev.GetNote()
			if rev.RolledBackFrom != nil {
				note = strings.TrimSpace(fmt.Sprintf("(rolled back to %d) %s", rev.GetRolledBackFrom(), note))
			}
			fmt.Fprintf(tw, "%d\t%s\t%s\t%.12s\t%s\n", rev.GetRevision(), rev.GetCreatedBy(), rev.GetCreatedAt().AsTime().Format(time.RFC3339), rev.GetSha256(), note)
		}
		return tw.Flush()
	})
	cmd.Flags().Int64Var(&before, "before", 0, "List revisions older than this one")
	cmd.Flags().Uint32Var(&limit, "limit", 50, "Maximum number of revisions to list")
	return cmd
}

func newRollbackCmd() *cobra.Command {
	return editCmd("rollback <revision>", "Save an earlier revision again as the newest one (super admin)", cobra.ExactArgs(1),
		func(r *remote, cmd *cobra.Command, f *writeFlags, args []string) error {
			revision, err := strconv.ParseInt(args[0], 10, 64)
			if err != nil {
				return fmt.Errorf("invalid revision %q", args[0])
			}
			req := &policyv1.RollbackPolicyRequest{Revision: revision, Note: f.note}
			if cmd.Flags().Changed("base-revision") {
				req.BaseRevision = &f.base
			}
			var res policyv1.RollbackPolicyResponse
			if err := r.call(cmd.Context(), http.MethodPost, sharedBase+"/rollback", req, &res); err != nil {
				return explain(err)
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Saved revision %d\n", res.GetRevision().GetRevision())
			return err
		})
}

// activationReport is what GET .../activation answers.
type activationReport struct {
	Active        bool              `json:"active"`
	CanActivate   bool              `json:"can_activate"`
	Blocked       string            `json:"blocked"`
	Revision      int64             `json:"revision"`
	ReportSHA256  string            `json:"report_sha256"`
	ProposedRules []json.RawMessage `json:"proposed_rules"`
	Compared      int               `json:"identities_compared"`
	Differences   []struct {
		Username    string   `json:"username"`
		Role        string   `json:"role"`
		NewRole     string   `json:"new_role"`
		Deactivated bool     `json:"deactivated"`
		Gained      []string `json:"gained"`
		Lost        []string `json:"lost"`
	} `json:"differences"`
	DatabaseOnly []struct {
		Username    string   `json:"username"`
		Role        string   `json:"role"`
		Deactivated bool     `json:"deactivated"`
		Rights      []string `json:"rights"`
	} `json:"database_only"`
}

func (a *activationReport) print(w io.Writer) {
	name := func(username string, deactivated bool) string {
		if deactivated {
			return username + " (deactivated)"
		}
		return username
	}
	if a.Active {
		fmt.Fprintln(w, "The policy is active: its rules decide, not the database roles.")
	} else {
		fmt.Fprintln(w, "The policy is not active: the database roles decide about role permissions.")
	}
	fmt.Fprintf(w, "Compared %d identities under revision %d.\n", a.Compared, a.Revision)
	if n := len(a.ProposedRules); n > 0 {
		fmt.Fprintf(w, "Activation adds %d rules from the database roles to the policy.\n", n)
	}
	fmt.Fprintf(w, "\nAdministrators and protected rights only in the database (%d):\n", len(a.DatabaseOnly))
	for _, d := range a.DatabaseOnly {
		fmt.Fprintf(w, "  %s, role %s: %s\n", name(d.Username, d.Deactivated), d.Role, strings.Join(d.Rights, ", "))
	}
	fmt.Fprintf(w, "\nIdentities whose rights change (%d):\n", len(a.Differences))
	for _, d := range a.Differences {
		fmt.Fprintf(w, "  %s, role %s -> %s\n", name(d.Username, d.Deactivated), d.Role, d.NewRole)
		for _, right := range d.Gained {
			fmt.Fprintf(w, "    + %s\n", right)
		}
		for _, right := range d.Lost {
			fmt.Fprintf(w, "    - %s\n", right)
		}
	}
	switch {
	case a.Blocked != "" && !a.Active:
		fmt.Fprintf(w, "\nCan't activate: %s\n", a.Blocked)
	case a.CanActivate:
		accept := ""
		if len(a.Differences)+len(a.DatabaseOnly) > 0 {
			accept = " --accept-differences"
		}
		fmt.Fprintf(w, "\nTo activate as a super admin:\n  sharkfin policy activation activate --base-revision %d --report-sha256 %s%s\n", a.Revision, a.ReportSHA256, accept)
	}
}

func newActivationCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "activation", Short: "Compare the policy with the database roles, and switch to it"}
	var asJSON bool
	preview := remoteCmd("preview", "Show whose rights would change", cobra.NoArgs, func(r *remote, cmd *cobra.Command, _ []string) error {
		out, err := restcall.Do(cmd.Context(), &r.opts, http.MethodGet, activationPath, nil)
		if err != nil {
			return err
		}
		if asJSON {
			return printJSON(cmd.OutOrStdout(), json.RawMessage(out))
		}
		var report activationReport
		if err := json.Unmarshal(out, &report); err != nil {
			return fmt.Errorf("decode response: %w", err)
		}
		report.print(cmd.OutOrStdout())
		return nil
	})
	preview.Flags().BoolVar(&asJSON, "json", false, "Print the report as JSON")

	var base int64
	var sum string
	var accept bool
	activate := remoteCmd("activate", "Let the policy's rules decide instead of the database roles (super admin)", cobra.NoArgs, func(r *remote, cmd *cobra.Command, _ []string) error {
		_, err := restcall.Do(cmd.Context(), &r.opts, http.MethodPost, activationPath, map[string]any{
			"base_revision": base, "report_sha256": sum, "accept_differences": accept,
		})
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(cmd.OutOrStdout(), "The policy is active.")
		return err
	})
	activate.Flags().Int64Var(&base, "base-revision", 0, "Revision the preview was made for")
	activate.Flags().StringVar(&sum, "report-sha256", "", "Checksum the preview printed")
	activate.Flags().BoolVar(&accept, "accept-differences", false, "Accept the changes the preview listed")
	_ = activate.MarkFlagRequired("base-revision")
	_ = activate.MarkFlagRequired("report-sha256")

	cmd.AddCommand(preview, activate,
		remoteCmd("deactivate", "Let the database roles decide again (super admin)", cobra.NoArgs, func(r *remote, cmd *cobra.Command, _ []string) error {
			if _, err := restcall.Do(cmd.Context(), &r.opts, http.MethodDelete, activationPath, nil); err != nil {
				return err
			}
			_, err := fmt.Fprintln(cmd.OutOrStdout(), "The database roles decide again. Roles that activation took away are not restored.")
			return err
		}))
	return cmd
}
