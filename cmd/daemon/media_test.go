// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/infra/s3media"
	"github.com/Work-Fort/sharkfin/pkg/media"
)

func mediaViper(overrides map[string]string) *viper.Viper {
	v := viper.New()
	for _, f := range mediaFlags {
		v.SetDefault(f.name, f.def)
	}
	for k, val := range overrides {
		v.Set(k, val)
	}
	return v
}

func TestParseByteSize(t *testing.T) {
	for in, want := range map[string]int64{"1024": 1024, "50MiB": 50 << 20, "512 KiB": 512 << 10, "1GiB": 1 << 30, "10B": 10} {
		got, err := media.ParseSize(in)
		require.NoError(t, err, in)
		require.Equal(t, want, got, in)
	}
	for _, in := range []string{"", "0", "-1", "ten", "5MB"} {
		_, err := media.ParseSize(in)
		require.Error(t, err, in)
	}
}

func TestParsePathStyle(t *testing.T) {
	for _, in := range []string{"", "auto", "AUTO"} {
		got, err := parsePathStyle(in)
		require.NoError(t, err)
		require.Nil(t, got, in)
	}
	got, err := parsePathStyle("true")
	require.NoError(t, err)
	require.True(t, *got)
	got, err = parsePathStyle("false")
	require.NoError(t, err)
	require.False(t, *got)
	_, err = parsePathStyle("maybe")
	require.Error(t, err)
}

func TestBuildMediaConfig(t *testing.T) {
	state := t.TempDir()
	cfg, err := buildMediaConfig(mediaViper(nil), state)
	require.NoError(t, err)
	require.EqualValues(t, 50<<20, cfg.MaxUpload)
	require.Equal(t, 15*time.Minute, cfg.ImageTTL)
	require.Equal(t, time.Hour, cfg.AVTTL)
	require.Equal(t, 24*time.Hour, cfg.PendingTTL)
	fs, ok := cfg.Store.(*media.FSStore)
	require.True(t, ok)
	require.Equal(t, filepath.Join(state, "media"), fs.Root())

	cfg, err = buildMediaConfig(mediaViper(map[string]string{"media-backend": "none"}), state)
	require.NoError(t, err)
	require.Nil(t, cfg)

	cfg, err = buildMediaConfig(mediaViper(map[string]string{"media-backend": "db"}), state)
	require.NoError(t, err)
	require.True(t, cfg.Database)
	require.Nil(t, cfg.Store)

	for k, v := range map[string]string{"media-backend": "ftp", "media-max-upload": "lots", "media-av-url-ttl": "5s"} {
		_, err := buildMediaConfig(mediaViper(map[string]string{k: v}), state)
		require.Error(t, err, k)
	}

	t.Setenv("SHARKFIN_MEDIA_S3_ACCESS_KEY", "")
	t.Setenv("SHARKFIN_MEDIA_S3_SECRET_KEY", "")
	_, err = buildMediaConfig(mediaViper(map[string]string{"media-backend": "s3", "media-s3-bucket": "b"}), state)
	require.ErrorContains(t, err, "media-s3-access-key-file")

	// Env fallback when the key-file flags are unset.
	t.Setenv("SHARKFIN_MEDIA_S3_ACCESS_KEY", "AKIA")
	t.Setenv("SHARKFIN_MEDIA_S3_SECRET_KEY", "secret")
	cfg, err = buildMediaConfig(mediaViper(map[string]string{
		"media-backend": "s3", "media-s3-bucket": "b", "media-s3-region": "auto",
		"media-s3-endpoint": "http://127.0.0.1:9", "media-s3-path-style": "false",
	}), state)
	require.NoError(t, err)
	_, ok = cfg.Store.(*s3media.S3Store)
	require.True(t, ok)

	_, err = buildMediaConfig(mediaViper(map[string]string{
		"media-backend": "s3", "media-s3-bucket": "b", "media-s3-path-style": "sometimes",
	}), state)
	require.ErrorContains(t, err, "media-s3-path-style")

	keyFile := filepath.Join(t.TempDir(), "k")
	require.NoError(t, os.WriteFile(keyFile, []byte("AKIA\n"), 0o600))
	cfg, err = buildMediaConfig(mediaViper(map[string]string{
		"media-backend": "s3", "media-s3-bucket": "b", "media-s3-endpoint": "http://127.0.0.1:9",
		"media-s3-access-key-file": keyFile, "media-s3-secret-key-file": keyFile, "media-s3-proxy": "true",
	}), state)
	require.NoError(t, err)
	require.True(t, cfg.S3Proxy)
	_, ok = cfg.Store.(*s3media.S3Store)
	require.True(t, ok)
}
