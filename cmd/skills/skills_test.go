// SPDX-License-Identifier: Apache-2.0
package skills

import (
	"bytes"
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
	require.Contains(t, md, "@author #<channel>#<id>")
	require.Contains(t, md, "sharkfin watch --once --burst 3s")

	errCmd := NewSkillsCmd()
	errCmd.SetArgs([]string{"show", "does-not-exist"})
	err := errCmd.Execute()
	require.Error(t, err)
	require.Contains(t, err.Error(), "sharkfin-agent-quickstart")
}
