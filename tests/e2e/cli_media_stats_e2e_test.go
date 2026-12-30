// SPDX-License-Identifier: Apache-2.0
package e2e

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Work-Fort/sharkfin-e2e/harness"
	"github.com/lestrrat-go/jwx/v2/jwa"
	"github.com/lestrrat-go/jwx/v2/jwk"
	"github.com/lestrrat-go/jwx/v2/jwt"
)

// smallWebP is a still picture of 16x16 pixels.
const smallWebP = "UklGRlIBAABXRUJQVlA4TEYBAAAvD8ADEE2sQET/Q10EiCABAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAOABDDAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAADgOMgxAQKIxAA0AAAAesYa7JUAAA=="

// TestCLIMediaAndStatsParity does with the CLI what the web app's emoji settings
// and Stats page do, with the same permissions, on a running daemon.
func TestCLIMediaAndStatsParity(t *testing.T) {
	maybeParallel(t)
	dir := t.TempDir()
	db := harness.AltDB(t)

	rawKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	priv, err := jwk.FromRaw(rawKey)
	if err != nil {
		t.Fatal(err)
	}
	_ = priv.Set(jwk.KeyIDKey, "local")
	_ = priv.Set(jwk.AlgorithmKey, jwa.RS256)
	pub, err := jwk.PublicKeyOf(priv)
	if err != nil {
		t.Fatal(err)
	}
	set := jwk.NewSet()
	_ = set.AddKey(pub)
	jwks := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(set)
	}))
	t.Cleanup(jwks.Close)
	const issuer = "http://127.0.0.1:1"
	tok, err := jwt.NewBuilder().Subject("human-sub").Issuer(issuer).Audience([]string{"workfort-local"}).
		Expiration(time.Now().Add(time.Hour)).Claim("preferred_username", "localuser").Build()
	if err != nil {
		t.Fatal(err)
	}
	signed, err := jwt.Sign(tok, jwt.WithKey(jwa.RS256, priv))
	if err != nil {
		t.Fatal(err)
	}

	write := func(name string, content []byte) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, content, 0o400); err != nil {
			t.Fatal(err)
		}
		return path
	}
	flowKey := "sfk_" + strings.Repeat("cd", 32)
	d := startLocalDaemon(t, dir, db, "--seed-file", write("seed.json", localSeed(t, issuer, jwks.URL, flowKey)),
		"--media-backend", "fs", "--media-dir", filepath.Join(dir, "media"))
	d.waitHealthy(t)

	const worker = "local-worker-wi-1"
	code, raw := d.request(t, flowKey, http.MethodPost, "/api/v1/api-keys",
		`{"name":"`+worker+`","principal":"`+worker+`","scopes":["agent-build"]}`)
	if code != http.StatusCreated {
		t.Fatalf("mint worker key: %d %s", code, raw)
	}
	var minted struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal(raw, &minted); err != nil {
		t.Fatal(err)
	}

	// The owner may do everything here, the worker only what everyone may.
	owner, ungranted := write("owner.token", signed), write("worker.key", []byte(minted.Key))
	run := func(credentials string, wantOK bool, args ...string) string {
		t.Helper()
		out, err := exec.Command(sharkfinBin, append(args, "--daemon", d.addr, "--credentials-file", credentials)...).CombinedOutput()
		if (err == nil) != wantOK {
			t.Fatalf("sharkfin %s: err=%v, want ok=%t:\n%s", strings.Join(args, " "), err, wantOK, out)
		}
		return string(out)
	}
	contains := func(out string, want ...string) {
		t.Helper()
		for _, w := range want {
			if !strings.Contains(out, w) {
				t.Fatalf("want %q in:\n%s", w, out)
			}
		}
	}
	names := func(credentials string, args ...string) string {
		t.Helper()
		var list struct {
			Assets []struct {
				Name string `json:"name"`
				Kind string `json:"kind"`
			} `json:"assets"`
		}
		out := run(credentials, true, append([]string{"emoji", "list", "--json"}, args...)...)
		if err := json.Unmarshal([]byte(out), &list); err != nil {
			t.Fatalf("%v in:\n%s", err, out)
		}
		var got []string
		for _, a := range list.Assets {
			got = append(got, a.Name+"="+strings.ToLower(strings.TrimPrefix(a.Kind, "CUSTOM_MEDIA_KIND_")))
		}
		return strings.Join(got, " ")
	}
	wantNames := func(want, credentials string, args ...string) {
		t.Helper()
		if got := names(credentials, args...); got != want {
			t.Fatalf("emoji list %v = %q, want %q", args, got, want)
		}
	}

	webp, err := base64.StdEncoding.DecodeString(smallWebP)
	if err != nil {
		t.Fatal(err)
	}
	picture := write("picture.webp", webp)

	contains(run(owner, true, "emoji", "list"), "No custom emojis or stickers.")
	contains(run(owner, true, "emoji", "upload", "wave", picture), "Uploaded emoji :wave:")
	contains(run(owner, true, "emoji", "upload", "ship-it", picture, "--kind", "sticker", "--alt", "Ship it"), "Uploaded sticker :ship-it:")
	contains(run(owner, false, "emoji", "upload", "wave", picture), "NAME_TAKEN")
	contains(run(owner, false, "emoji", "upload", "text", write("text.webp", []byte("text"))), "INVALID_MEDIA")
	contains(run(owner, true, "emoji", "list"), "wave", "ship-it", "Ship it", "16x16")
	wantNames("ship-it=sticker wave=emoji", owner)
	wantNames("wave=emoji", owner, "--kind", "emoji")

	// Without emoji:manage: see them, but neither upload nor delete.
	wantNames("ship-it=sticker", ungranted, "--kind", "sticker")
	contains(run(ungranted, false, "emoji", "upload", "mine", picture), "PERMISSION_DENIED")
	contains(run(ungranted, false, "emoji", "delete", "wave"), "PERMISSION_DENIED")
	wantNames("ship-it=sticker wave=emoji", owner)

	contains(run(owner, false, "emoji", "delete", "wave", "--kind", "sticker"), `no custom sticker named "wave"`)
	contains(run(owner, true, "emoji", "delete", "wave"), "Deleted emoji :wave:")
	wantNames("ship-it=sticker", owner)
	contains(run(owner, true, "emoji", "delete", "ship-it", "--kind", "sticker"), "Deleted sticker :ship-it:")
	wantNames("", owner)

	if code, raw := d.request(t, minted.Key, http.MethodPost, "/api/v1/channels/general/messages", `{"body":"hello"}`); code != http.StatusCreated {
		t.Fatalf("send: %d %s", code, raw)
	}
	// Whoever may read messages sees the counts, as on the Stats page.
	for _, credentials := range []string{owner, ungranted} {
		contains(run(credentials, true, "stats", "--days", "7"), "Today", "This week", "All time", "#general", "Days and hours are in UTC.")
	}
	var stats struct {
		Days    int `json:"days"`
		Senders struct {
			Agents int `json:"agents"`
		} `json:"senders"`
	}
	out := run(owner, true, "stats", "--days", "7", "--json")
	if err := json.Unmarshal([]byte(out), &stats); err != nil || stats.Days != 7 || stats.Senders.Agents < 1 {
		t.Fatalf("stats = %+v, err = %v in:\n%s", stats, err, out)
	}
	contains(run(owner, false, "stats", "--days", "8"), "days must be 7, 30 or 90")
	if out, err := exec.Command(sharkfinBin, "stats", "--daemon", d.addr, "--credentials-file", write("bad.key", []byte("sfk_"+strings.Repeat("00", 32)))).CombinedOutput(); err == nil {
		t.Fatalf("stats with an unknown key succeeded:\n%s", out)
	}

	// The usage ranges need sharkfin:usage:view.
	contains(run(owner, true, "stats", "usage"), "People", "Agents")
	contains(run(owner, true, "stats", "usage", "--json"), `"chat_agents_sending":"SMALL_COUNT_BUCKET_`)
	contains(run(ungranted, false, "stats", "usage"), "403", "permission denied: sharkfin:usage:view")
}
