// SPDX-License-Identifier: Apache-2.0
package send

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"
)

// pipeWith returns the read end of an OS pipe holding data. The write end is
// closed unless keepOpen is set.
func pipeWith(t *testing.T, data string, keepOpen bool) *os.File {
	t.Helper()
	r, w, err := os.Pipe()
	require.NoError(t, err)
	_, err = w.WriteString(data)
	require.NoError(t, err)
	if !keepOpen {
		require.NoError(t, w.Close())
	}
	t.Cleanup(func() {
		_ = w.Close()
		_ = r.Close()
	})
	return r
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("broken stdin") }

func TestSendAttachCaptionSources(t *testing.T) {
	var uploads atomic.Int32
	bodies := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/media/config") {
			_, _ = w.Write([]byte(`{"enabled":true}`))
			return
		}
		if strings.HasSuffix(r.URL.Path, "/attachments") {
			uploads.Add(1)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"attachment":{"id":"att_1"}}`))
			return
		}
		var msg struct {
			Body string `json:"body"`
		}
		_ = json.NewDecoder(r.Body).Decode(&msg)
		bodies <- msg.Body
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":1}`))
	}))
	defer srv.Close()

	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("SHARKFIN_TOKEN", "sf_sess_caption")
	viper.Set("daemon", srv.URL)
	t.Cleanup(func() { viper.Set("daemon", "") })

	shot := filepath.Join(dir, "shot.png")
	require.NoError(t, os.WriteFile(shot, []byte("pngdata"), 0o600))
	captionFile := filepath.Join(dir, "caption.md")
	require.NoError(t, os.WriteFile(captionFile, []byte("from `file`\nline two\n"), 0o600))
	open := func(t *testing.T, path string) io.Reader {
		f, err := os.Open(path)
		require.NoError(t, err)
		t.Cleanup(func() { _ = f.Close() })
		return f
	}

	tests := []struct {
		name     string
		stdin    func(t *testing.T) io.Reader
		args     []string
		want     string
		wantNote bool
		wantErr  string
	}{
		{name: "heredoc or file", stdin: func(t *testing.T) io.Reader { return open(t, captionFile) }, want: "from `file`\nline two"},
		{name: "pipe", stdin: func(t *testing.T) io.Reader { return pipeWith(t, "from pipe\n", false) }, want: "from pipe"},
		{name: "empty pipe", stdin: func(t *testing.T) io.Reader { return pipeWith(t, "", false) }},
		{name: "idle open pipe", stdin: func(t *testing.T) io.Reader { return pipeWith(t, "", true) }, wantNote: true},
		{name: "dev null", stdin: func(t *testing.T) io.Reader { return open(t, os.DevNull) }},
		{name: "dash", stdin: func(t *testing.T) io.Reader { return pipeWith(t, "from dash\n", false) }, args: []string{"-"}, want: "from dash"},
		{name: "argument ignores stdin", stdin: func(*testing.T) io.Reader { return failingReader{} }, args: []string{"from", "args"}, want: "from args"},
		{name: "unreadable stdin", stdin: func(*testing.T) io.Reader { return failingReader{} }, wantErr: "broken stdin"},
		{name: "directory as stdin", stdin: func(t *testing.T) io.Reader { return open(t, dir) }, wantErr: "read stdin"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			uploads.Store(0)
			cmd := NewSendCmd()
			var stderr bytes.Buffer
			cmd.SetOut(io.Discard)
			cmd.SetErr(&stderr)
			cmd.SetIn(tt.stdin(t))
			cmd.SetArgs(append([]string{"general", "--attach", shot}, tt.args...))

			start := time.Now()
			err := cmd.Execute()
			require.Less(t, time.Since(start), 10*time.Second)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				require.Zero(t, uploads.Load(), "nothing may be uploaded when stdin fails")
				return
			}
			require.NoError(t, err)
			require.Equal(t, int32(1), uploads.Load())
			require.Equal(t, tt.want, <-bodies)
			if tt.wantNote {
				require.Contains(t, stderr.String(), "no caption received on stdin")
			} else {
				require.Empty(t, stderr.String())
			}
		})
	}
}

func TestReadCaptionReadsToEndOnceStarted(t *testing.T) {
	r, w, err := os.Pipe()
	require.NoError(t, err)
	defer r.Close()
	_, err = w.WriteString("first ")
	require.NoError(t, err)
	go func() {
		time.Sleep(600 * time.Millisecond) // Well past the first-byte wait.
		_, _ = w.WriteString("second\n")
		_ = w.Close()
	}()

	var stderr bytes.Buffer
	body, err := readCaption(r, 200*time.Millisecond, &stderr)
	require.NoError(t, err)
	require.Equal(t, "first second", body)
	require.Empty(t, stderr.String())
}
