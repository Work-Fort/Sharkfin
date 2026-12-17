// SPDX-License-Identifier: Apache-2.0

// Package sendermeta resolves per-message sender metadata (the model,
// harness and runtime a message was sent from) for CLI commands. Workers that
// share one identity but run different models set it per process instead of
// changing the identity's metadata.
package sendermeta

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

const (
	// EnvInline holds sender metadata as an inline JSON object.
	EnvInline = "SHARKFIN_SENDER_METADATA"
	// EnvFile names a JSON file holding sender metadata, read on every use.
	EnvFile = "SHARKFIN_SENDER_METADATA_FILE"
	// FlagName is the CLI flag that overrides both environment variables.
	FlagName = "sender-metadata"
	// FlagUsage describes FlagName.
	FlagUsage = "JSON object of sender runtime/model metadata overriding " + EnvInline + " and " + EnvFile
)

// Resolve returns the sender metadata to attach to a message, or nil when
// none is set. The first source set wins: flag, then EnvInline, then EnvFile.
// An invalid flag value is an error; problems with the environment are
// warned about on stderr and ignored, so a stale or broken file never stops a
// message from being sent. An empty object counts as unset.
func Resolve(flag string, stderr io.Writer) (domain.IdentityMetadata, error) {
	if strings.TrimSpace(flag) != "" {
		m, err := domain.ParseIdentityMetadata([]byte(flag))
		if err != nil {
			return nil, fmt.Errorf("--%s: %w", FlagName, err)
		}
		return nonEmpty(m), nil
	}
	if raw := os.Getenv(EnvInline); strings.TrimSpace(raw) != "" {
		m, err := domain.ParseIdentityMetadata([]byte(raw))
		if err != nil {
			warn(stderr, "%s ignored: %v", EnvInline, err)
			return nil, nil
		}
		return nonEmpty(m), nil
	}
	path := strings.TrimSpace(os.Getenv(EnvFile))
	if path == "" {
		return nil, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			warn(stderr, "%s ignored: %v", EnvFile, err)
		}
		return nil, nil
	}
	if strings.TrimSpace(string(raw)) == "" {
		return nil, nil
	}
	m, err := domain.ParseIdentityMetadata(raw)
	if err != nil {
		warn(stderr, "%s ignored (%s): %v", EnvFile, path, err)
		return nil, nil
	}
	return nonEmpty(m), nil
}

func nonEmpty(m domain.IdentityMetadata) domain.IdentityMetadata {
	if len(m) == 0 {
		return nil
	}
	return m
}

func warn(w io.Writer, format string, args ...any) {
	if w == nil {
		w = os.Stderr
	}
	fmt.Fprintf(w, "warning: "+format+"\n", args...)
}
