// SPDX-License-Identifier: Apache-2.0
package policy

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	policyv1 "github.com/Work-Fort/Proto/gen/go/workfort/policy/v1"
	"github.com/Work-Fort/Proto/wire"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	pkgpolicy "github.com/Work-Fort/sharkfin/pkg/policy"
)

const remoteBase = `{
	// the team
	"groups": {"devs": ["ann"]},
	"channels": [{"channel": "general", "read": ["group:devs"]}],
	"dms": [{"from": ["ann"], "to": ["bob"]}, {"from": ["cat"], "to": ["bob"]}]
}`

// fakeDaemon stores a policy as the daemon does. Before each of the first
// len(meanwhile) saves somebody else saves that document.
type fakeDaemon struct {
	t         *testing.T
	raw       string
	revision  int64
	puts      int
	meanwhile []string
	activated string
}

func (f *fakeDaemon) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	reply := func(status int, m proto.Message) {
		raw, err := wire.Marshal(m)
		require.NoError(f.t, err)
		w.WriteHeader(status)
		_, _ = w.Write(raw)
	}
	pol, err := pkgpolicy.Parse([]byte(f.raw))
	require.NoError(f.t, err)
	switch r.Method + " " + r.URL.Path {
	case "GET " + sharedBase:
		shared, err := pol.Shared()
		require.NoError(f.t, err)
		reply(200, &policyv1.GetPolicyResponse{CanReplace: true, Snapshot: &policyv1.PolicySnapshot{Revision: &policyv1.PolicyRevision{Revision: f.revision}, Policy: shared, Hujson: f.raw}})
	case "PUT " + sharedBase:
		f.puts++
		if len(f.meanwhile) > 0 {
			f.raw, f.meanwhile = f.meanwhile[0], f.meanwhile[1:]
			f.revision++
		}
		body, err := io.ReadAll(r.Body)
		require.NoError(f.t, err)
		var req policyv1.ReplacePolicyRequest
		require.NoError(f.t, wire.Unmarshal(body, &req), string(body))
		require.NotNil(f.t, req.BaseRevision, "a save always names its base")
		if req.GetBaseRevision() != f.revision {
			http.Error(w, "the policy has changed", http.StatusConflict)
			return
		}
		out, _, issues, err := pol.ApplyShared([]byte(f.raw), req.GetDraft().GetPolicy())
		require.NoError(f.t, err)
		if pkgpolicy.HasErrors(issues) {
			reply(422, &policyv1.ReplacePolicyResponse{Report: &policyv1.ValidationReport{Issues: pkgpolicy.IssuesProto(issues)}})
			return
		}
		f.raw = string(out)
		f.revision++
		reply(200, &policyv1.ReplacePolicyResponse{Saved: true, Revision: &policyv1.PolicyRevision{Revision: f.revision}, Report: &policyv1.ValidationReport{Valid: true}})
	case "GET " + activationPath:
		_, _ = io.WriteString(w, `{"active":false,"can_activate":true,"revision":7,"report_sha256":"abc","proposed_rules":[{}],"identities_compared":2,
			"differences":[{"username":"dana","role":"super_admin","new_role":"user","gained":[],"lost":["sharkfin:key:admin"]}],
			"database_only":[{"username":"dana","role":"super_admin","rights":["super_admin"]}]}`)
	case "POST " + activationPath:
		body, _ := io.ReadAll(r.Body)
		f.activated = string(body)
		_, _ = io.WriteString(w, `{"active":true}`)
	default:
		http.NotFound(w, r)
	}
}

func (f *fakeDaemon) run(args ...string) (string, error) {
	f.t.Helper()
	srv := httptest.NewServer(f)
	defer srv.Close()
	credentials := filepath.Join(f.t.TempDir(), "credentials")
	require.NoError(f.t, os.WriteFile(credentials, []byte("not-a-real-token\n"), 0o600))
	old := viper.Get("daemon")
	viper.Set("daemon", srv.URL)
	defer viper.Set("daemon", old)
	cmd := NewPolicyCmd()
	cmd.SilenceUsage, cmd.SilenceErrors = true, true
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(io.Discard)
	cmd.SetArgs(append(args, "--credentials-file", credentials))
	err := cmd.Execute()
	return out.String(), err
}

func (f *fakeDaemon) must(args ...string) string {
	f.t.Helper()
	out, err := f.run(args...)
	require.NoError(f.t, err)
	return out
}

func TestGroupAndRuleRoundTrip(t *testing.T) {
	f := &fakeDaemon{t: t, raw: remoteBase, revision: 1}
	require.Contains(t, f.must("show"), "// the team")
	require.Contains(t, f.must("group", "add-member", "devs", "bob", "carol"), "Saved revision 2")
	f.must("group", "add-member", "ops", "dan")
	f.must("group", "remove-member", "devs", "ann")
	list := f.must("group", "list")
	require.Regexp(t, `devs\s+bob, carol`, list)
	require.Regexp(t, `ops\s+dan`, list)
	f.must("group", "delete", "ops")
	require.NotContains(t, f.must("groups", "list"), "ops")
	require.Contains(t, f.raw, "// the team")

	f.must("rule", "add", "--principal", "group:devs", "--capability", "sharkfin:channel:write", "--scope", "channel=random")
	require.Regexp(t, `channels/random/write\s+group:devs\s+sharkfin:channel:write\[channel=random\]`, f.must("rule", "list"))
	f.must("rule", "update", "channels/random/write", "--add-principal", "eve")
	require.Contains(t, f.must("rule", "list", "channels/random/write"), `"eve"`)
	f.must("rule", "delete", "channels/random/write")
	require.NotContains(t, f.must("rules", "list"), "random")
	f.must("rule", "add", "--id", "ops", "--principal", "dan", "--capability", "sharkfin:key:admin")
	require.Contains(t, f.raw, `"sharkfin:key:admin"`)

	puts := f.puts
	for _, args := range [][]string{
		{"group", "remove-member", "devs", "nobody"}, {"group", "delete", "nope"}, {"rule", "delete", "nope"},
		{"rule", "add", "--id", "ops", "--principal", "dan", "--capability", "x"},
	} {
		_, err := f.run(args...)
		require.Error(t, err, args)
	}
	require.Equal(t, puts, f.puts, "nothing to change is never sent")
	_, err := f.run("rule", "add", "--principal", "dan", "--capability", "sharkfin:channel:write", "--scope", "nope=1")
	require.ErrorContains(t, err, "the policy was not saved")
}

func TestEditStartsAgainAfterConflict(t *testing.T) {
	theirs := strings.Replace(remoteBase, `["ann"]}`, `["ann", "zoe"]}`, 1)
	f := &fakeDaemon{t: t, raw: remoteBase, revision: 1, meanwhile: []string{theirs, theirs}}
	require.Contains(t, f.must("group", "add-member", "devs", "bob"), "Saved revision 4")
	require.Equal(t, 3, f.puts)
	require.Regexp(t, `devs\s+ann, zoe, bob`, f.must("group", "list"), "the other change survives")

	// It gives up in the end, and at once with a fixed base.
	f = &fakeDaemon{t: t, raw: remoteBase, revision: 1, meanwhile: []string{theirs, theirs, theirs, theirs, theirs, theirs}}
	_, err := f.run("group", "add-member", "devs", "bob")
	require.ErrorContains(t, err, "gave up after 5 attempts")
	require.Equal(t, maxSaveAttempts, f.puts)
	f = &fakeDaemon{t: t, raw: remoteBase, revision: 1, meanwhile: []string{theirs}}
	_, err = f.run("group", "add-member", "devs", "bob", "--base-revision", "1")
	require.ErrorContains(t, err, "409")
	require.Equal(t, 1, f.puts)

	// dms/0 names a place: after somebody removed the first rule it is another one.
	f = &fakeDaemon{t: t, raw: remoteBase, revision: 1, meanwhile: []string{strings.Replace(remoteBase, `{"from": ["ann"], "to": ["bob"]}, `, ``, 1)}}
	_, err = f.run("rule", "delete", "dms/0")
	require.ErrorContains(t, err, "somebody else changed rule")
	require.Contains(t, f.raw, `"cat"`)
}

func TestActivationPreviewAndActivate(t *testing.T) {
	f := &fakeDaemon{t: t, raw: remoteBase, revision: 7}
	out := f.must("activation", "preview")
	require.Contains(t, out, "dana, role super_admin: super_admin")
	require.Contains(t, out, "- sharkfin:key:admin")
	require.Contains(t, out, "--base-revision 7 --report-sha256 abc --accept-differences")
	_, err := f.run("activation", "activate", "--base-revision", "7")
	require.Error(t, err, "the checksum of the preview is required")
	f.must("activation", "activate", "--base-revision", "7", "--report-sha256", "abc", "--accept-differences")
	require.JSONEq(t, `{"base_revision":7,"report_sha256":"abc","accept_differences":true}`, f.activated)
}
