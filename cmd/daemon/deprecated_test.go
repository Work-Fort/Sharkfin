// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"
)

func TestTTSModelDirIsDeprecatedNoopFlag(t *testing.T) {
	cmd := NewDaemonCmd("test")
	f := cmd.Flags().Lookup("tts-model-dir")
	require.NotNil(t, f, "--tts-model-dir must stay accepted so existing deployments start")
	require.NoError(t, cmd.Flags().Parse([]string{"--tts-model-dir", "/opt/sharkfin/tts-models"}))
	require.Equal(t, "/opt/sharkfin/tts-models", f.Value.String())
	require.Contains(t, f.Usage, "Deprecated")

	v := viper.New()
	require.Empty(t, deprecatedFlagsSet(v))
	v.Set("tts-model-dir", "/opt/sharkfin/tts-models")
	require.Equal(t, []string{"tts-model-dir"}, deprecatedFlagsSet(v))
	warnDeprecatedFlags(v) // must not panic
}
