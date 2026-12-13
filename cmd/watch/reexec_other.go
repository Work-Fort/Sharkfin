// SPDX-License-Identifier: Apache-2.0
//go:build !unix

package watch

import (
	"os"
)

func platformExec(argv0 string, argv []string, envv []string) error {
	return errExecUnsupported
}

func platformFileIdentity(info os.FileInfo) (dev uint64, ino uint64, hasIno bool) {
	return 0, 0, false
}

func platformIsExecutable(info os.FileInfo) bool {
	return info.Mode().IsRegular() && info.Size() > 0
}
