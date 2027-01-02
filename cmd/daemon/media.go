// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/viper"

	pkgdaemon "github.com/Work-Fort/sharkfin/pkg/daemon"
	"github.com/Work-Fort/sharkfin/pkg/infra/s3media"
	"github.com/Work-Fort/sharkfin/pkg/infra/s3util"
	"github.com/Work-Fort/sharkfin/pkg/media"
)

// mediaFlags are registered alongside the other daemon flags.
var mediaFlags = []struct {
	name string
	def  string
	desc string
}{
	{"media-backend", "fs", "Attachment storage backend: fs, s3, db (in Sharkfin's own database), or none (disables uploads)"},
	{"media-dir", "", "Directory for fs media storage (defaults to <state dir>/media)"},
	{"media-max-upload", "50MiB", "Initial maximum attachment size (bytes, or with KiB/MiB/GiB suffix); the media_max_upload server setting overrides it"},
	{"media-image-url-ttl", "15m", "Lifetime of signed URLs for images"},
	{"media-av-url-ttl", "1h", "Lifetime of signed URLs for audio, video and other (non-image) files"},
	{"media-pending-ttl", "24h", "How long unsent uploads are kept before cleanup"},
	{"public-share-url", "", "Base URL of public share links, such as https://chat.example.com (public links are off without it); the public_share_url server setting overrides it"},
	{"media-s3-endpoint", "", "S3-compatible endpoint URL (empty for AWS)"},
	{"media-s3-region", "us-east-1", "S3 region"},
	{"media-s3-bucket", "", "S3 bucket for media"},
	{"media-s3-prefix", "sharkfin/", "Key prefix inside the S3 bucket"},
	{"media-s3-access-key-file", "", "Path to file containing the S3 access key ID (falls back to $SHARKFIN_MEDIA_S3_ACCESS_KEY)"},
	{"media-s3-secret-key-file", "", "Path to file containing the S3 secret access key (falls back to $SHARKFIN_MEDIA_S3_SECRET_KEY)"},
	{"media-s3-path-style", "auto", "S3 addressing: auto (path-style when an endpoint is set), true, or false"},
	{"media-s3-proxy", "false", "Stream signed-in users' /media/ files from S3 through sharkfind instead of handing out presigned S3 URLs; public /s/{token} links always redirect to presigned S3 URLs"},
}

// readSecretFile reads a secret from the file named by --flag. When the flag
// is unset it falls back to the env var envName; the file stays primary.
func readSecretFile(flag, path, envName string) (string, error) {
	if path == "" {
		if v := strings.TrimSpace(os.Getenv(envName)); v != "" {
			return v, nil
		}
		return "", fmt.Errorf("--%s (or $%s) is required for the s3 media backend", flag, envName)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read --%s: %w", flag, err)
	}
	return strings.TrimSpace(string(b)), nil
}

// parsePathStyle maps --media-s3-path-style to s3util.Config.PathStyle
// (nil = auto).
func parsePathStyle(raw string) (*bool, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "auto":
		return nil, nil
	}
	b, err := strconv.ParseBool(strings.TrimSpace(raw))
	if err != nil {
		return nil, fmt.Errorf("--media-s3-path-style must be auto, true or false (got %q)", raw)
	}
	return &b, nil
}

// buildMediaConfig turns the media flags into a server config (nil = disabled).
func buildMediaConfig(v *viper.Viper, stateDir string) (*pkgdaemon.MediaConfig, error) {
	maxUpload, err := media.ParseSize(v.GetString("media-max-upload"))
	if err != nil {
		return nil, fmt.Errorf("--media-max-upload: %w", err)
	}
	durations := map[string]time.Duration{}
	for _, name := range []string{"media-image-url-ttl", "media-av-url-ttl", "media-pending-ttl"} {
		d, err := time.ParseDuration(v.GetString(name))
		if err != nil || d < time.Minute {
			return nil, fmt.Errorf("--%s must be a duration of at least 1m", name)
		}
		durations[name] = d
	}
	shareURL, err := pkgdaemon.NormalizePublicShareURL(v.GetString("public-share-url"))
	if err != nil {
		return nil, fmt.Errorf("--public-share-url: %w", err)
	}
	cfg := &pkgdaemon.MediaConfig{
		PublicShareURL: shareURL,
		MaxUpload:      maxUpload,
		ImageTTL:       durations["media-image-url-ttl"],
		AVTTL:          durations["media-av-url-ttl"],
		PendingTTL:     durations["media-pending-ttl"],
	}

	switch backend := strings.ToLower(strings.TrimSpace(v.GetString("media-backend"))); backend {
	case "none", "off", "disabled":
		return nil, nil
	case "", "fs":
		dir := v.GetString("media-dir")
		if dir == "" {
			dir = filepath.Join(stateDir, "media")
		}
		st, err := media.NewFSStore(dir)
		if err != nil {
			return nil, fmt.Errorf("init media dir: %w", err)
		}
		cfg.Store = st
	case "db":
		cfg.Database = true
	case "s3":
		access, err := readSecretFile("media-s3-access-key-file", v.GetString("media-s3-access-key-file"), "SHARKFIN_MEDIA_S3_ACCESS_KEY")
		if err != nil {
			return nil, err
		}
		secret, err := readSecretFile("media-s3-secret-key-file", v.GetString("media-s3-secret-key-file"), "SHARKFIN_MEDIA_S3_SECRET_KEY")
		if err != nil {
			return nil, err
		}
		pathStyle, err := parsePathStyle(v.GetString("media-s3-path-style"))
		if err != nil {
			return nil, err
		}
		st, err := s3media.NewS3Store(s3media.S3Config{
			Config: s3util.Config{
				Bucket:    v.GetString("media-s3-bucket"),
				Region:    v.GetString("media-s3-region"),
				Endpoint:  v.GetString("media-s3-endpoint"),
				AccessKey: access,
				SecretKey: secret,
				PathStyle: pathStyle,
			},
			Prefix: v.GetString("media-s3-prefix"),
		})
		if err != nil {
			return nil, fmt.Errorf("init s3 media: %w", err)
		}
		cfg.Store = st
		proxy, err := strconv.ParseBool(v.GetString("media-s3-proxy"))
		if err != nil {
			return nil, fmt.Errorf("--media-s3-proxy: %w", err)
		}
		cfg.S3Proxy = proxy
	default:
		return nil, fmt.Errorf("--media-backend must be fs, s3, db or none (got %q)", backend)
	}
	return cfg, nil
}
