// SPDX-License-Identifier: Apache-2.0
package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// CardFunctionCallEvent is the type of the event that carries a
// CardFunctionCall.
const CardFunctionCallEvent = "card.function_call"

// Codes a card function call fails with when Sharkfin answers it, not the agent.
const (
	CardFunctionAgentOffline = "AGENT_OFFLINE"
	CardFunctionTimeout      = "TIMEOUT"
	CardFunctionInvalidCall  = "INVALID_FUNCTION_CALL"
)

// CardFunction is the function a card calls, resolved by the renderer.
type CardFunction struct {
	Name      string `json:"@call"`
	CatalogID string `json:"catalogId"`
	// Args is a JSON object, or empty when the call has none.
	Args json.RawMessage `json:"args,omitempty"`
}

// CallAgentFunction is the content of an A2UI callAgentFunction message.
type CallAgentFunction struct {
	SurfaceID string `json:"surfaceId"`
	// FunctionCallID is the renderer's. Two viewers may use the same one.
	FunctionCallID string       `json:"functionCallId"`
	Function       CardFunction `json:"callFunction"`
}

type callAgentFunctionMessage struct {
	Version string            `json:"version"`
	Call    CallAgentFunction `json:"callAgentFunction"`
}

// CardFunctionCall is a call of a function of the agent that sent a card. Only
// one connection of the agent that registered for it gets it.
type CardFunctionCall struct {
	CallID        string `json:"call_id"`
	MessageID     int64  `json:"message_id"`
	ChannelUUID   string `json:"channel_uuid"`
	Channel       string `json:"channel"`
	Seq           int64  `json:"seq"`
	Revision      int    `json:"revision"`
	ActorUsername string `json:"actor_username"`
	// DeadlineAt is an RFC 3339 time. A later response isn't delivered.
	DeadlineAt string                   `json:"deadline_at"`
	Message    callAgentFunctionMessage `json:"call"`
}

// Function returns the function that is called.
func (c CardFunctionCall) Function() CardFunction { return c.Message.Call.Function }

// AsCardFunctionCall decodes a card.function_call event.
func (e Event) AsCardFunctionCall() (*CardFunctionCall, error) {
	var out CardFunctionCall
	if err := json.Unmarshal(e.Data, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// CardFunctionError says why a call has no value.
type CardFunctionError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *CardFunctionError) Error() string { return e.Code + ": " + e.Message }

// CardFunctionResponse is the answer to a call: exactly one of Value and Error.
type CardFunctionResponse struct {
	FunctionCallID string
	// Value is JSON. For a function that returns nothing it is null; it is nil
	// only when there is an Error.
	Value json.RawMessage
	Error *CardFunctionError
}

// MarshalJSON writes the A2UI agentFunctionResponse message.
func (r CardFunctionResponse) MarshalJSON() ([]byte, error) {
	if (r.Value == nil) == (r.Error == nil) {
		return nil, errors.New("client: a card function response needs exactly one of Value and Error")
	}
	body := map[string]any{"functionCallId": r.FunctionCallID}
	if r.Error != nil {
		body["error"] = r.Error
	} else {
		body["value"] = r.Value
	}
	return json.Marshal(map[string]any{"version": "1.0", "agentFunctionResponse": body})
}

// UnmarshalJSON reads the A2UI agentFunctionResponse message.
func (r *CardFunctionResponse) UnmarshalJSON(raw []byte) error {
	var msg struct {
		Response map[string]json.RawMessage `json:"agentFunctionResponse"`
	}
	if err := json.Unmarshal(raw, &msg); err != nil {
		return err
	}
	value, hasValue := msg.Response["value"]
	failure, hasError := msg.Response["error"]
	if hasValue == hasError {
		return errors.New("client: a card function response needs exactly one of value and error")
	}
	*r = CardFunctionResponse{Value: value}
	if hasError {
		r.Error = &CardFunctionError{}
		if err := json.Unmarshal(failure, r.Error); err != nil {
			return err
		}
	}
	return json.Unmarshal(msg.Response["functionCallId"], &r.FunctionCallID)
}

// CardFunctionRequest calls a function of the agent that sent a card. The card is
// named with MessageID, or with Channel and Seq.
type CardFunctionRequest struct {
	MessageID int64
	Channel   string
	Seq       int64
	// Revision is the revision the viewer sees.
	Revision int
	// RequestID is new for each call. A repeated one is refused with a
	// *ServerError that wraps ErrConflict: the answer isn't sent twice.
	RequestID string
	Call      CallAgentFunction
}

func callCardFunction(ctx context.Context, t *restTransport, req CardFunctionRequest) (*CardFunctionResponse, error) {
	path := "/api/v1/messages/" + strconv.FormatInt(req.MessageID, 10)
	if req.MessageID == 0 {
		path = "/api/v1/channels/" + url.PathEscape(strings.TrimPrefix(req.Channel, "#")) + "/messages/" + strconv.FormatInt(req.Seq, 10)
	}
	body := map[string]any{
		"revision": req.Revision, "request_id": req.RequestID,
		"call": callAgentFunctionMessage{Version: "1.0", Call: req.Call},
	}
	var out struct {
		Response CardFunctionResponse `json:"response"`
	}
	if _, err := t.do(ctx, http.MethodPost, path+"/card-function-calls", body, &out); err != nil {
		return nil, err
	}
	return &out.Response, nil
}

func respondCardFunction(ctx context.Context, t *restTransport, callID string, r CardFunctionResponse) (bool, error) {
	var out struct {
		Accepted bool `json:"accepted"`
	}
	_, err := t.do(ctx, http.MethodPost, "/api/v1/card-function-calls/"+url.PathEscape(callID)+"/respond", map[string]any{"response": r}, &out)
	return out.Accepted, err
}

// CallCardFunction calls a function of the agent that sent a card and waits for
// the answer, at most about 25 seconds. A call that got no value is no error
// here: look at the response's Error.
func (c *RESTClient) CallCardFunction(ctx context.Context, req CardFunctionRequest) (*CardFunctionResponse, error) {
	return callCardFunction(ctx, &c.transport, req)
}

// RespondCardFunction answers a call of a card this identity sent. It returns
// false when no call with this ID waits for this identity.
func (c *RESTClient) RespondCardFunction(ctx context.Context, callID string, r CardFunctionResponse) (bool, error) {
	return respondCardFunction(ctx, &c.transport, callID, r)
}

// CallCardFunction is RESTClient.CallCardFunction.
func (c *Client) CallCardFunction(ctx context.Context, req CardFunctionRequest) (*CardFunctionResponse, error) {
	t := c.rest()
	return callCardFunction(ctx, &t, req)
}

// RespondCardFunction is RESTClient.RespondCardFunction.
func (c *Client) RespondCardFunction(ctx context.Context, callID string, r CardFunctionResponse) (bool, error) {
	t := c.rest()
	return respondCardFunction(ctx, &t, callID, r)
}

// SetCardFunctionHandler makes this connection take the function calls of the
// cards its identity sent, as card.function_call events, or stops it. It holds
// for this connection only: call it again after a "reconnect" event, or use
// HandleCardFunctions.
func (c *Client) SetCardFunctionHandler(ctx context.Context, registered bool) error {
	_, err := c.request(ctx, "card_function_handler", map[string]bool{"registered": registered})
	return err
}

// CardFunctionHandler runs a function for a card and returns its value, which is
// written as JSON (nil as null). ctx ends when the
// call can no longer be answered.
// To choose the code the card gets, return a *CardFunctionError; another error is
// sent as FUNCTION_FAILED without its text.
type CardFunctionHandler func(ctx context.Context, call CardFunctionCall) (any, error)

// HandleCardFunctions registers this connection, again after every reconnect, and
// answers each call with what handle returns. Calls run at the same time. They no
// longer reach Events.
func (c *Client) HandleCardFunctions(ctx context.Context, handle CardFunctionHandler) error {
	c.cardFunctions.Store(&handle)
	if err := c.SetCardFunctionHandler(ctx, true); err != nil {
		c.cardFunctions.Store(nil)
		return err
	}
	return nil
}

func (c *Client) answerCardFunction(handle CardFunctionHandler, data json.RawMessage) {
	call, err := Event{Data: data}.AsCardFunctionCall()
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), cardFunctionAnswerTimeout)
	defer cancel()
	res := CardFunctionResponse{FunctionCallID: call.Message.Call.FunctionCallID}
	value, err := handle(ctx, *call)
	var failure *CardFunctionError
	if errors.As(err, &failure) {
		res.Error = failure
	} else if err == nil {
		res.Value, err = json.Marshal(value)
	}
	if err != nil && failure == nil {
		res.Value, res.Error = nil, &CardFunctionError{Code: "FUNCTION_FAILED", Message: "The function failed."}
	}
	if _, err := c.RespondCardFunction(ctx, call.CallID, res); err != nil && c.opts.logger != nil {
		c.opts.logger.Warn("card function response not delivered", "call_id", call.CallID, "err", fmt.Sprintf("%T", err))
	}
}
