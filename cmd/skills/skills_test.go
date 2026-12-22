// SPDX-License-Identifier: Apache-2.0
package skills

import (
	"bytes"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSkillsListAndShow(t *testing.T) {
	listCmd := NewSkillsCmd()
	var listOut bytes.Buffer
	listCmd.SetOut(&listOut)
	listCmd.SetArgs([]string{"list"})
	require.NoError(t, listCmd.Execute())

	line := strings.TrimSpace(listOut.String())
	require.Contains(t, line, "sharkfin-agent-quickstart\t")

	showCmd := NewSkillsCmd()
	var showOut bytes.Buffer
	showCmd.SetOut(&showOut)
	showCmd.SetArgs([]string{"show", "sharkfin-agent-quickstart"})
	require.NoError(t, showCmd.Execute())

	md := showOut.String()
	require.Contains(t, md, "# Sharkfin Agent Quickstart")
	require.Contains(t, md, "sharkfin send general <<'EOF'")
	require.Contains(t, md, "@author #<channel>#<N>")
	require.Contains(t, md, "sharkfin watch --once --burst 3s")

	errCmd := NewSkillsCmd()
	errCmd.SetArgs([]string{"show", "does-not-exist"})
	err := errCmd.Execute()
	require.Error(t, err)
	require.Contains(t, err.Error(), "sharkfin-agent-quickstart")
}

func showQuickstart(t *testing.T) string {
	t.Helper()
	cmd := NewSkillsCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"show", "sharkfin-agent-quickstart"})
	require.NoError(t, cmd.Execute())
	return out.String()
}

func TestQuickstartCommunicationConventions(t *testing.T) {
	md := showQuickstart(t)
	for name, wants := range map[string][]string{
		"project handles": {"### Mention project handles, not agents", "`sharkfin handle list`"},
		"in-place mentions": {
			"### Ask in place in public channels",
			"do not jump to their channel",
			"private channel",
		},
		"single choice": {"### Ask a question (single choice)", "sharkfin ask general"},
		"withdraw":      {"### Withdraw a question (`ask withdraw`)", "sharkfin ask withdraw general#1234"},
		"multi choice":  {"### Ask for several choices at once (`--multi`)", "--multi \\\n"},
		"checklist": {
			"### Post a checklist (`--checklist`)",
			"--checklist \\\n",
			"locks the card",
			`--other --other-label "Notes"`,
		},
		"reply-to": {
			"### Route replies to others (`--reply-to`)",
			"sharkfin send general --reply-to flow",
			"at most 10",
			"`metadata.reply_to`",
			"claimed handle",
		},
		"list indentation": {
			"### Code blocks inside lists",
			"3 spaces for `1. `",
			"4 spaces for `10. `",
			"2 spaces for `- `",
		},
	} {
		t.Run(name, func(t *testing.T) {
			for _, want := range wants {
				require.Contains(t, md, want)
			}
		})
	}
}

// The skill ships to every Sharkfin user, so it must not name one
// organization's people or hosts.
func TestQuickstartIsProductGeneric(t *testing.T) {
	md := showQuickstart(t)
	require.NotRegexp(t, regexp.MustCompile(`(?i)\bkaz`), md)
	// The A2UI basic catalog ID is the public spec URL an agent must write in a card.
	md = strings.ReplaceAll(md, "https://a2ui.org/specification/", "")
	require.NotRegexp(t, regexp.MustCompile(`(?i)\b[a-z0-9-]+(\.[a-z0-9-]+)*\.(net|com|org|io|dev|internal|local|lan)\b`), md)
}
