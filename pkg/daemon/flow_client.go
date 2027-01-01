// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"

	flowv1 "github.com/Work-Fort/Proto/gen/go/workfort/flow/v1"
	"github.com/Work-Fort/Proto/wire"
	"github.com/charmbracelet/log"
	"google.golang.org/protobuf/proto"
)

const (
	maxFlowResponse    = 1 << 20
	maxFlowDetailChars = 300
)

// flowClient is the holdClient that calls Flow's holds API over HTTP with
// Sharkfin's own client certificate.
type flowClient struct {
	base *url.URL
	hc   *webhookHTTPClient
}

var _ holdClient = (*flowClient)(nil)

// newFlowClient checks the settings. Plain HTTP is only accepted on loopback,
// for a Flow on the same host.
func newFlowClient(rawURL string, tlsCfg *WebhookTLSConfig) (*flowClient, error) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return nil, errors.New("the Flow URL must be an https URL")
	}
	switch {
	case u.Scheme == "https":
		if tlsCfg == nil || tlsCfg.CertFile == "" {
			return nil, errors.New("the Flow URL needs a client certificate (--webhook-client-cert and --webhook-client-key)")
		}
	case u.Scheme == "http" && isLoopbackHost(u.Hostname()):
	default:
		return nil, errors.New("the Flow URL must be an https URL")
	}
	hc, err := newWebhookHTTPClient(tlsCfg)
	if err != nil {
		return nil, fmt.Errorf("client certificate for Flow: %w", err)
	}
	return &flowClient{base: u, hc: hc}, nil
}

func isLoopbackHost(host string) bool {
	ip := net.ParseIP(host)
	return host == "localhost" || (ip != nil && ip.IsLoopback())
}

// call sends one request and returns the status and body of a 2xx or 409
// answer. Everything else is a *flowError.
func (f *flowClient) call(ctx context.Context, method string, u *url.URL, in proto.Message) (int, []byte, error) {
	var body io.Reader
	if in != nil {
		raw, err := wire.Marshal(in)
		if err != nil {
			return 0, nil, fmt.Errorf("encode Flow request: %w", err)
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return 0, nil, fmt.Errorf("build Flow request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := f.hc.client().Do(req)
	if err != nil {
		log.Warn("flow: request failed", "method", method, "path", u.Path, "err", err)
		return 0, nil, &flowError{http.StatusBadGateway, "Workflows could not be reached or did not answer."}
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxFlowResponse))
	if err != nil {
		log.Warn("flow: read response failed", "method", method, "path", u.Path, "err", err)
		return 0, nil, &flowError{http.StatusBadGateway, "Workflows could not be reached or did not answer."}
	}
	if resp.StatusCode/100 == 2 || resp.StatusCode == http.StatusConflict {
		return resp.StatusCode, raw, nil
	}
	log.Warn("flow: request refused", "method", method, "path", u.Path, "status", resp.StatusCode)
	return 0, nil, refusedByFlow(resp.StatusCode, raw)
}

func (f *flowClient) ActiveHold(ctx context.Context, target *flowv1.HoldTarget) (*flowv1.ActiveHoldResponse, error) {
	u := f.base.JoinPath("v1", "holds")
	u.RawQuery = url.Values{"target": {target.GetKind() + ":" + target.GetId()}, "active": {"true"}}.Encode()
	status, raw, err := f.call(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	var active flowv1.ActiveHoldResponse
	if status != http.StatusOK || wire.Unmarshal(raw, &active) != nil || active.Active == nil {
		return nil, errUnexpectedFlowAnswer
	}
	return &active, nil
}

func (f *flowClient) Hold(ctx context.Context, id string) (*flowv1.Hold, error) {
	status, raw, err := f.call(ctx, http.MethodGet, f.base.JoinPath("v1", "holds", id), nil)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, errUnexpectedFlowAnswer
	}
	return decodeHold(raw)
}

func (f *flowClient) CreateHold(ctx context.Context, req *flowv1.CreateDelegatedHoldRequest) (*flowv1.Hold, bool, error) {
	status, raw, err := f.call(ctx, http.MethodPost, f.base.JoinPath("v1", "delegated", "holds"), req)
	if err != nil {
		return nil, false, err
	}
	if status == http.StatusConflict {
		return nil, false, refusedByFlow(status, raw)
	}
	hold, err := decodeHold(raw)
	return hold, status == http.StatusCreated, err
}

func (f *flowClient) ReleaseHold(ctx context.Context, req *flowv1.ReleaseDelegatedHoldRequest) (*flowv1.Hold, *flowv1.HoldConflict, error) {
	status, raw, err := f.call(ctx, http.MethodPost, f.base.JoinPath("v1", "delegated", "holds", req.GetHoldId(), "release"), req)
	if err != nil {
		return nil, nil, err
	}
	if status == http.StatusConflict {
		var conflict flowv1.HoldConflict
		if wire.Unmarshal(raw, &conflict) != nil {
			return nil, nil, errUnexpectedFlowAnswer
		}
		return nil, &conflict, nil
	}
	hold, err := decodeHold(raw)
	return hold, nil, err
}

func decodeHold(raw []byte) (*flowv1.Hold, error) {
	var hold flowv1.Hold
	if wire.Unmarshal(raw, &hold) != nil {
		return nil, errUnexpectedFlowAnswer
	}
	return &hold, nil
}

func refusedByFlow(status int, body []byte) *flowError {
	var problem struct {
		Detail string `json:"detail"`
	}
	_ = json.Unmarshal(body, &problem)
	d := strings.TrimSpace(problem.Detail)
	// An older Flow doesn't have the route. There is no other one to fall back to.
	if status == http.StatusMethodNotAllowed || (status == http.StatusNotFound && d == "") {
		return &flowError{http.StatusBadGateway, "Workflows does not support this request; it may need an update."}
	}
	message := "Workflows refused the request."
	if d != "" {
		if r := []rune(d); len(r) > maxFlowDetailChars {
			d = string(r[:maxFlowDetailChars]) + "…"
		}
		message = "Workflows refused the request: " + d
	}
	// Flow's 401 is about Sharkfin's certificate, not about the person's sign-in.
	if status < 400 || status >= 500 || status == http.StatusUnauthorized {
		status = http.StatusBadGateway
	}
	return &flowError{status, message}
}
