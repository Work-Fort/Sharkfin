// SPDX-License-Identifier: Apache-2.0
package config

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestWarnIfServerNewer(t *testing.T) {
	var buf bytes.Buffer

	require.False(t, WarnIfServerNewer("dev", "v0.28.0", &buf))
	require.False(t, WarnIfServerNewer("v0.28.0", "dev", &buf))
	require.False(t, WarnIfServerNewer("v0.28.0", "v0.28.5", &buf))
	require.False(t, WarnIfServerNewer("v0.29.0", "v0.28.0", &buf))
	require.Empty(t, buf.String())

	require.True(t, WarnIfServerNewer("v0.27.0", "v0.28.0", &buf))
	require.Contains(t, buf.String(), "daemon is running v0.28.0 while your CLI is v0.27.0")

	buf.Reset()
	require.True(t, WarnIfServerNewer("v0.28.0", "v1.0.0", &buf))
	require.Contains(t, buf.String(), "v1.0.0")
}
