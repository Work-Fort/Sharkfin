// SPDX-License-Identifier: Apache-2.0

package media

import (
	"bytes"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

func mustKey(t *testing.T) []byte {
	t.Helper()
	k, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	if len(k) != 32 {
		t.Fatalf("key len %d", len(k))
	}
	return k
}

type signedURL struct {
	id, disp, sig string
	exp           int64
}

func parsePath(t *testing.T, p string) signedURL {
	t.Helper()
	u, err := url.Parse(p)
	if err != nil {
		t.Fatal(err)
	}
	id, ok := strings.CutPrefix(u.Path, "/media/")
	if !ok {
		t.Fatalf("bad path %q", p)
	}
	q := u.Query()
	exp, err := strconv.ParseInt(q.Get("exp"), 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	return signedURL{id: id, exp: exp, disp: q.Get("disp"), sig: q.Get("sig")}
}

func TestSignerVerify(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	oldKey, newKey, removedKey := mustKey(t), mustKey(t), mustKey(t)
	id := NewAttachmentID()
	otherID := NewAttachmentID()

	signer, err := NewSigner(newKey, oldKey)
	if err != nil {
		t.Fatal(err)
	}
	oldSigner, _ := NewSigner(oldKey)
	removedSigner, _ := NewSigner(removedKey)

	good := parsePath(t, signer.Path(id, now.Add(5*time.Minute), DispInline))
	fromOld := parsePath(t, oldSigner.Path(id, now.Add(time.Minute), DispAttachment))
	fromRemoved := parsePath(t, removedSigner.Path(id, now.Add(time.Minute), DispInline))
	expired := parsePath(t, signer.Path(id, now.Add(-time.Second), DispInline))
	atBoundary := parsePath(t, signer.Path(id, now, DispInline))

	flip := func(sig string) string {
		b := []byte(sig)
		i := len(b) - 2
		if b[i] == 'A' {
			b[i] = 'B'
		} else {
			b[i] = 'A'
		}
		return string(b)
	}

	tests := []struct {
		name    string
		u       signedURL
		wantErr error
	}{
		{"round trip", good, nil},
		{"exp == now ok", atBoundary, nil},
		{"expired", expired, ErrExpired},
		{"tampered id", signedURL{otherID, good.disp, good.sig, good.exp}, ErrBadSignature},
		{"invalid id", signedURL{"att_XYZ", good.disp, good.sig, good.exp}, ErrBadSignature},
		{"tampered exp", signedURL{good.id, good.disp, good.sig, good.exp + 3600}, ErrBadSignature},
		{"tampered disp", signedURL{good.id, DispAttachment, good.sig, good.exp}, ErrBadSignature},
		{"unknown disp", signedURL{good.id, "foo", good.sig, good.exp}, ErrBadSignature},
		{"tampered sig", signedURL{good.id, good.disp, flip(good.sig), good.exp}, ErrBadSignature},
		{"unknown version", signedURL{good.id, good.disp, "v2." + strings.TrimPrefix(good.sig, "v1."), good.exp}, ErrBadSignature},
		{"no version", signedURL{good.id, good.disp, strings.TrimPrefix(good.sig, "v1."), good.exp}, ErrBadSignature},
		{"malformed base64", signedURL{good.id, good.disp, "v1.!!!not-base64", good.exp}, ErrBadSignature},
		{"truncated sig", signedURL{good.id, good.disp, good.sig[:20], good.exp}, ErrBadSignature},
		{"empty sig", signedURL{good.id, good.disp, "", good.exp}, ErrBadSignature},
		{"rotated: old key verifies", fromOld, nil},
		{"removed key fails", fromRemoved, ErrBadSignature},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := signer.Verify(tt.u.id, tt.u.exp, tt.u.disp, tt.u.sig, now)
			if tt.wantErr == nil {
				if err != nil {
					t.Fatalf("Verify() = %v, want nil", err)
				}
				return
			}
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Verify() = %v, want %v", err, tt.wantErr)
			}
		})
	}
}

func TestSignerPathFormat(t *testing.T) {
	s, err := NewSigner(bytes.Repeat([]byte{1}, 32))
	if err != nil {
		t.Fatal(err)
	}
	id := "att_0123456789abcdef0123456789abcdef"
	p := s.Path(id, time.Unix(1700000000, 0), DispAttachment)
	prefix := "/media/" + id + "?exp=1700000000&disp=attachment&sig=v1."
	if !strings.HasPrefix(p, prefix) {
		t.Fatalf("Path() = %q, want prefix %q", p, prefix)
	}
	sig := strings.TrimPrefix(p, prefix)
	if len(sig) != 43 || strings.ContainsAny(sig, "=+/") {
		t.Fatalf("sig %q is not unpadded base64url of 32 bytes", sig)
	}
	if s.Path(id, time.Unix(1700000000, 0), DispAttachment) != p {
		t.Fatal("Path is not deterministic")
	}
}

func TestNewSignerKeyLength(t *testing.T) {
	tests := []struct {
		name     string
		active   []byte
		previous [][]byte
		wantErr  bool
	}{
		{"32 bytes", make([]byte, 32), nil, false},
		{"64 bytes", make([]byte, 64), nil, false},
		{"short active", make([]byte, 31), nil, true},
		{"nil active", nil, nil, true},
		{"short previous", make([]byte, 32), [][]byte{make([]byte, 16)}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := NewSigner(tt.active, tt.previous...)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if err != nil && !errors.Is(err, ErrShortKey) {
				t.Fatalf("err = %v, want ErrShortKey", err)
			}
		})
	}
}

func TestAttachmentID(t *testing.T) {
	seen := map[string]bool{}
	for range 100 {
		id := NewAttachmentID()
		if !ValidAttachmentID(id) {
			t.Fatalf("NewAttachmentID() = %q is not valid", id)
		}
		if seen[id] {
			t.Fatalf("duplicate id %q", id)
		}
		seen[id] = true
	}
	for _, bad := range []string{
		"", "att_", "att_0123456789abcdef0123456789abcde", "att_0123456789abcdef0123456789abcdef0",
		"att_0123456789ABCDEF0123456789abcdef", "ATT_0123456789abcdef0123456789abcdef",
		"att_0123456789abcdef0123456789abcdeg", "../0123456789abcdef0123456789abcdef",
	} {
		if ValidAttachmentID(bad) {
			t.Errorf("ValidAttachmentID(%q) = true", bad)
		}
	}
}
