// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"strings"

	"github.com/charmbracelet/log"
	"github.com/spf13/viper"
)

// deprecatedNoopFlags are still accepted so existing deployments keep starting, but do nothing.
var deprecatedNoopFlags = map[string]string{
	"tts-model-dir": "browser-local TTS playback was removed; the flag is ignored",
}

// deprecatedFlagsSet returns the deprecated no-op flags that are set to a non-empty value.
func deprecatedFlagsSet(v *viper.Viper) []string {
	var set []string
	for _, name := range []string{"tts-model-dir"} {
		if strings.TrimSpace(v.GetString(name)) != "" {
			set = append(set, name)
		}
	}
	return set
}

// warnDeprecatedFlags logs a deprecation notice for each deprecated no-op flag that is set.
func warnDeprecatedFlags(v *viper.Viper) {
	for _, name := range deprecatedFlagsSet(v) {
		log.Warn("deprecated flag is set and ignored", "flag", "--"+name, "reason", deprecatedNoopFlags[name])
	}
}
