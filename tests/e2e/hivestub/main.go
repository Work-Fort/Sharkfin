// SPDX-License-Identifier: Apache-2.0

// Command hivestub serves a fake Hive team directory over mTLS for the web
// UI's Playwright tests: hivestub <dir> <teams.json>. It writes the CA and a
// client certificate into dir, prints one JSON line with the URL and file
// paths, and serves the teams in teams.json until it is killed.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/Work-Fort/sharkfin-e2e/harness"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: hivestub <dir> <teams.json>")
		os.Exit(2)
	}
	var teams []harness.HiveTeam
	raw, err := os.ReadFile(os.Args[2])
	if err == nil {
		err = json.Unmarshal(raw, &teams)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "hivestub: read teams:", err)
		os.Exit(1)
	}
	h, stop, err := harness.NewHiveStub(os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, "hivestub:", err)
		os.Exit(1)
	}
	defer stop()
	h.SetTeams(teams...)
	out, _ := json.Marshal(map[string]string{"url": h.URL, "ca": h.CAFile, "cert": h.CertFile, "key": h.KeyFile})
	fmt.Println(string(out))
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	<-sig
}
