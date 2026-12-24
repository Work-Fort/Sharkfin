// SPDX-License-Identifier: Apache-2.0
package daemon

import "fmt"

// Values of --log-output.
const (
	LogOutputStderr = "stderr"
	LogOutputFile   = "file"
	LogOutputBoth   = "both"
)

// ValidateLogOutput rejects values that --log-output does not know.
func ValidateLogOutput(output string) error {
	switch output {
	case LogOutputStderr, LogOutputFile, LogOutputBoth:
		return nil
	}
	return fmt.Errorf("invalid log-output %q: want stderr, file or both", output)
}
