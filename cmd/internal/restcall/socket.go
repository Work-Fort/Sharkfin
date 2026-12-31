// SPDX-License-Identifier: Apache-2.0
package restcall

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/Work-Fort/Proto/wire"
	"github.com/gorilla/websocket"
	"google.golang.org/protobuf/proto"

	"github.com/Work-Fort/sharkfin/pkg/config"
)

// Socket sends the requests that the daemon only answers on its WebSocket,
// with the same credentials as Do. It is not safe for concurrent use.
type Socket struct {
	conn *websocket.Conn
	refs int
}

// DialSocket connects to the daemon's WebSocket. The connection and all its
// requests must finish within 15 seconds, and within ctx.
func DialSocket(ctx context.Context, o *Options) (*Socket, error) {
	token, err := resolveToken(o)
	if err != nil {
		return nil, err
	}
	tlsCfg, err := buildTLSConfig(o)
	if err != nil {
		return nil, err
	}
	endpoint, err := buildURL(o.Addr, tlsCfg != nil, "/ws")
	if err != nil {
		return nil, err
	}
	hdr := http.Header{}
	if token != "" {
		hdr.Set("Authorization", "Bearer "+token)
	}
	deadline := time.Now().Add(requestTimeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	dialCtx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	dialer := *websocket.DefaultDialer
	dialer.TLSClientConfig = tlsCfg
	// buildURL returns http or https; the socket has ws or wss.
	conn, resp, err := dialer.DialContext(dialCtx, "ws"+strings.TrimPrefix(endpoint, "http"), hdr)
	if err != nil {
		if errors.Is(err, websocket.ErrBadHandshake) && resp != nil {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
			return nil, &StatusError{Code: resp.StatusCode, Body: strings.TrimSpace(string(body))}
		}
		return nil, fmt.Errorf("connect: %w", err)
	}
	config.WarnIfServerNewer(o.ClientVersion, resp.Header.Get("X-Sharkfin-Version"), os.Stderr)
	_ = conn.SetReadDeadline(deadline)
	_ = conn.SetWriteDeadline(deadline)
	return &Socket{conn: conn}, nil
}

// Call sends a request and returns the data of its reply. req may be nil.
func (s *Socket) Call(typ string, req proto.Message) (json.RawMessage, error) {
	s.refs++
	ref := strconv.Itoa(s.refs)
	frame := map[string]any{"type": typ, "ref": ref}
	if req != nil {
		d, err := wire.Marshal(req)
		if err != nil {
			return nil, fmt.Errorf("encode %s: %w", typ, err)
		}
		frame["d"] = json.RawMessage(d)
	}
	if err := s.conn.WriteJSON(frame); err != nil {
		return nil, fmt.Errorf("send %s: %w", typ, err)
	}
	for {
		var reply struct {
			Ref string          `json:"ref"`
			OK  *bool           `json:"ok"`
			D   json.RawMessage `json:"d"`
		}
		if err := s.conn.ReadJSON(&reply); err != nil {
			return nil, fmt.Errorf("read reply to %s: %w", typ, err)
		}
		if reply.Ref != ref {
			continue // an event
		}
		if reply.OK == nil || !*reply.OK {
			var e sharkfinv1.SocketError
			if err := wire.Unmarshal(reply.D, &e); err != nil || e.Message == "" {
				return nil, fmt.Errorf("%s failed", typ)
			}
			return nil, errors.New(e.Message)
		}
		return reply.D, nil
	}
}

// Close ends the connection.
func (s *Socket) Close() {
	_ = s.conn.WriteControl(websocket.CloseMessage,
		websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), time.Now().Add(time.Second))
	_ = s.conn.Close()
}
