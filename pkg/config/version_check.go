// SPDX-License-Identifier: Apache-2.0
package config

import (
	"fmt"
	"io"
	"strconv"
	"strings"
)

type semverParts struct {
	major int
	minor int
	patch int
}

func parseSemver(raw string) (semverParts, bool) {
	v := strings.TrimSpace(raw)
	v = strings.TrimPrefix(v, "v")
	if v == "" || v == "dev" {
		return semverParts{}, false
	}
	if idx := strings.IndexAny(v, "-+"); idx >= 0 {
		v = v[:idx]
	}
	parts := strings.Split(v, ".")
	if len(parts) < 2 || len(parts) > 3 {
		return semverParts{}, false
	}
	maj, err := strconv.Atoi(parts[0])
	if err != nil || maj < 0 {
		return semverParts{}, false
	}
	min, err := strconv.Atoi(parts[1])
	if err != nil || min < 0 {
		return semverParts{}, false
	}
	pat := 0
	if len(parts) == 3 {
		pat, err = strconv.Atoi(parts[2])
		if err != nil || pat < 0 {
			return semverParts{}, false
		}
	}
	return semverParts{major: maj, minor: min, patch: pat}, true
}

// WarnIfServerNewer prints a single stderr warning when the daemon has a newer
// major or minor release than the running CLI client.
func WarnIfServerNewer(clientVersion, serverVersion string, w io.Writer) bool {
	if w == nil {
		return false
	}
	cli, ok1 := parseSemver(clientVersion)
	srv, ok2 := parseSemver(serverVersion)
	if !ok1 || !ok2 {
		return false
	}
	if srv.major > cli.major || (srv.major == cli.major && srv.minor > cli.minor) {
		fmt.Fprintf(w, "sharkfin: warning: daemon is running %s while your CLI is %s; consider upgrading sharkfin\n",
			strings.TrimSpace(serverVersion), strings.TrimSpace(clientVersion))
		return true
	}
	return false
}
