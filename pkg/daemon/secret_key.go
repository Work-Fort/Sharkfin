// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

const secretKeyBytes = 32

// secretKey returns the key stored as setting, one of domain.IsSecretSetting, or
// domain.ErrSettingNotFound when none was made yet. A damaged one is an error and
// is never replaced.
func secretKey(store domain.SettingsStore, setting string) ([]byte, error) {
	raw, err := store.GetSetting(setting)
	if err != nil {
		return nil, err
	}
	return parseSecretKey(setting, raw)
}

func parseSecretKey(setting, raw string) ([]byte, error) {
	key, err := hex.DecodeString(raw)
	if err != nil || len(key) != secretKeyBytes {
		return nil, fmt.Errorf("the stored %s is damaged", setting) // without its value
	}
	return key, nil
}

// ensureSecretKey is secretKey that makes the key on first use. Of several servers
// that do so at once, all get the same one.
func ensureSecretKey(store domain.SettingsStore, setting string) ([]byte, error) {
	key, err := secretKey(store, setting)
	if !errors.Is(err, domain.ErrSettingNotFound) {
		return key, err
	}
	key = make([]byte, secretKeyBytes)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("make %s: %w", setting, err)
	}
	raw, err := store.InitSetting(setting, hex.EncodeToString(key))
	if err != nil {
		return nil, err
	}
	return parseSecretKey(setting, raw)
}
