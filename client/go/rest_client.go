// SPDX-License-Identifier: Apache-2.0
package client

import (
	"net/http"
	"time"
)

// RESTClient is a stateless HTTP-only client for the Sharkfin server.
// Unlike *Client it does not open a WebSocket connection and does not
// receive server-pushed events. Consumers that receive events via a
// registered webhook instead of the WS event stream should use this
// type — it has no background goroutines, no reconnection state, and
// no Dial step.
type RESTClient struct {
	transport restTransport
}

// NewRESTClient constructs a REST-only Sharkfin client. baseURL must
// point at the server root (e.g. "http://localhost:16000"), not at a
// sub-path — REST method paths like "/api/v1/channels" are appended
// directly. A WebSocket URL such as "ws://localhost:16000/ws" is also
// accepted: the scheme is rewritten to http(s) and a trailing "/ws"
// is trimmed. Authentication is provided via WithAPIKey;
// other Options (WithDialer, WithReconnect) are accepted for
// signature compatibility but are ignored because there is no WS
// connection.
func NewRESTClient(baseURL string, opts ...Option) *RESTClient {
	o := clientOpts{}
	for _, opt := range opts {
		opt(&o)
	}
	httpClient := &http.Client{Timeout: 30 * time.Second}
	tlsCfg, tlsErr := buildTLSConfig(o.clientCertFile, o.clientKeyFile, o.caCertFile)
	if tlsErr == nil && tlsCfg != nil {
		tr := http.DefaultTransport.(*http.Transport).Clone()
		tr.TLSClientConfig = tlsCfg
		httpClient.Transport = tr
	}
	return &RESTClient{
		transport: restTransport{
			baseURL:    deriveBaseURL(baseURL),
			httpClient: httpClient,
			apiKey:     o.apiKey,
			initErr:    tlsErr,
		},
	}
}

// Close releases any resources held by the client. Currently a no-op
// because the underlying http.Client does not require explicit
// cleanup. Provided so callers can write symmetric setup/teardown
// code.
func (c *RESTClient) Close() error {
	return nil
}
