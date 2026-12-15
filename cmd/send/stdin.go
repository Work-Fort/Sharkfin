// SPDX-License-Identifier: Apache-2.0
package send

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
	"time"
)

// captionWait bounds how long an attachment send waits for the first byte of
// a caption on an open but silent stdin.
const captionWait = 2 * time.Second

func readBody(r io.Reader) (string, error) {
	raw, err := io.ReadAll(r)
	if err != nil {
		return "", fmt.Errorf("read stdin: %w", err)
	}
	return strings.TrimRight(string(raw), "\r\n"), nil
}

// readCaption reads an optional caption from stdin. Terminals and /dev/null
// yield no caption without being read. Other inputs get wait to produce their
// first byte, after which they are read to the end; if they stay silent, a
// note is written to stderr and the caption is empty.
func readCaption(stdin io.Reader, wait time.Duration, stderr io.Writer) (string, error) {
	if f, ok := stdin.(*os.File); ok {
		st, err := f.Stat()
		if err != nil {
			return "", fmt.Errorf("read stdin: %w", err)
		}
		if st.Mode()&fs.ModeCharDevice != 0 {
			return "", nil
		}
	}

	type result struct {
		body string
		err  error
	}
	started := make(chan struct{})
	done := make(chan result, 1)
	// On timeout this goroutine stays blocked in Read until the process exits:
	// an inherited blocking pipe supports neither deadlines nor cancellation.
	go func() {
		var first [1]byte
		_, err := io.ReadFull(stdin, first[:])
		close(started)
		if err == io.EOF {
			done <- result{}
			return
		}
		if err != nil {
			done <- result{err: fmt.Errorf("read stdin: %w", err)}
			return
		}
		body, err := readBody(io.MultiReader(strings.NewReader(string(first[:])), stdin))
		done <- result{body: body, err: err}
	}()

	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-started:
	case <-timer.C:
		select {
		case <-started: // Data arrived together with the timeout.
		default:
			fmt.Fprintf(stderr, "note: no caption received on stdin within %s; sending attachments without one\n", wait)
			return "", nil
		}
	}
	res := <-done
	return res.body, res.err
}
