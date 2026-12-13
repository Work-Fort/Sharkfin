// SPDX-License-Identifier: Apache-2.0
//go:build unix

package watch

import (
	"os"
	"syscall"
)

func platformExec(argv0 string, argv []string, envv []string) error {
	return syscall.Exec(argv0, argv, envv)
}

func platformFileIdentity(info os.FileInfo) (dev uint64, ino uint64, hasIno bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st == nil {
		return 0, 0, false
	}
	return uint64(st.Dev), uint64(st.Ino), true
}

func platformIsExecutable(info os.FileInfo) bool {
	return info.Mode().IsRegular() && info.Size() > 0 && info.Mode()&0111 != 0
}
