// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/Work-Fort/Proto/wire"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// decodeRequest reads a JSON request body into its generated type: int64 as a
// number or a string, keys in snake_case or as the field's json_name, unknown
// keys ignored. It returns the body's members as sent, for what the type
// can't hold: whether a key was null, and the exact bytes of an open document.
// Its errors are meant for the caller and name the wrong member.
//
// ProtoJSON is stricter than encoding/json, which read these bodies before. So
// that callers keep working, a repeated key still means its last value, invalid
// UTF-8 is still replaced, and anything after the first JSON value and a body
// of null are still ignored.
func decodeRequest(body io.Reader, m proto.Message) (map[string]json.RawMessage, error) {
	var raw json.RawMessage
	if err := json.NewDecoder(body).Decode(&raw); err != nil {
		return nil, fmt.Errorf("invalid JSON body: %w", err)
	}
	var members map[string]json.RawMessage
	if err := json.Unmarshal(raw, &members); err != nil {
		return nil, errors.New("invalid JSON body: must be an object")
	}
	if members == nil {
		return nil, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var doc map[string]any
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("invalid JSON body: %w", err)
	}
	if err := unmarshalDoc(doc, m); err != nil {
		// ProtoJSON's error gives a position, not the member: find it.
		for _, key := range slices.Sorted(maps.Keys(doc)) {
			if unmarshalDoc(map[string]any{key: doc[key]}, m.ProtoReflect().New().Interface()) != nil {
				return nil, fmt.Errorf("invalid JSON body: %q has the wrong type", key)
			}
		}
		return nil, errors.New("invalid JSON body")
	}
	return members, nil
}

// takeMember splits one member off a JSON object body, for a member that callers
// may also send in a form its generated type refuses. The rest is for
// decodeRequest.
func takeMember(body io.Reader, name string) (json.RawMessage, io.Reader, error) {
	var members map[string]json.RawMessage
	if err := json.NewDecoder(body).Decode(&members); err != nil {
		return nil, nil, fmt.Errorf("invalid JSON body: %w", err)
	}
	member := members[name]
	delete(members, name)
	rest, err := json.Marshal(members)
	return member, bytes.NewReader(rest), err
}

func unmarshalDoc(doc map[string]any, m proto.Message) error {
	b, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	return wire.Unmarshal(b, m)
}

// protoObject returns m as a JSON object with its default values, which the
// wire helpers leave out. For answers whose readers expect every key.
func protoObject(m proto.Message) (map[string]any, error) {
	b, err := protojson.MarshalOptions{UseProtoNames: true, EmitDefaultValues: true}.Marshal(m)
	if err != nil {
		return nil, err
	}
	var obj map[string]any
	err = json.Unmarshal(b, &obj)
	return obj, err
}

// stringList returns list as strings; false when it is nil or holds anything
// else.
func stringList(list *structpb.ListValue) ([]string, bool) {
	if list == nil {
		return nil, false
	}
	out := make([]string, 0, len(list.GetValues()))
	for _, v := range list.GetValues() {
		s, ok := v.GetKind().(*structpb.Value_StringValue)
		if !ok {
			return nil, false
		}
		out = append(out, s.StringValue)
	}
	return out, true
}

func stepsFromProto(steps []*sharkfinv1.PromptStep) []domain.PromptStep {
	var out []domain.PromptStep
	for _, s := range steps {
		out = append(out, domain.PromptStep{Label: s.GetLabel(), State: s.GetState()})
	}
	return out
}

func outcomeFromProto(o *sharkfinv1.PromptOutcome) *domain.PromptOutcome {
	if o == nil {
		return nil
	}
	return &domain.PromptOutcome{Verb: o.GetVerb(), Detail: o.GetDetail(), Steps: stepsFromProto(o.GetSteps())}
}

func askRequestFromProto(channel string, m *sharkfinv1.AskQuestionRequest) askRequest {
	req := askRequest{
		Channel:       channel,
		Question:      m.GetQuestion(),
		Multi:         m.GetMulti(),
		Checklist:     m.GetChecklist(),
		Other:         m.GetOther(),
		OtherLabel:    m.GetOtherLabel(),
		For:           m.GetFor(),
		AttachmentIDs: m.GetAttachmentIds(),
		Media:         m.GetMedia(),
		ReplyTo:       m.GetReplyTo(),
		Steps:         stepsFromProto(m.GetSteps()),
	}
	if h := m.GetHeader(); h != nil {
		req.Header = &domain.PromptHeader{
			Title: h.GetTitle(), Subtitle: h.GetSubtitle(), Icon: h.GetIcon(), ActionLabel: h.GetActionLabel(), ActionURL: h.GetActionUrl(),
		}
	}
	for _, o := range m.GetOptions() {
		req.Options = append(req.Options, domain.PromptOption{ID: o.GetId(), Label: o.GetLabel(), Image: o.GetImage(), Media: o.GetMedia(), AllowNote: o.GetAllowNote(), RequiresNote: o.GetRequiresNote()})
	}
	if m.GetSenderMetadata() != nil {
		req.SenderMetadata, _ = json.Marshal(m.GetSenderMetadata().AsMap())
	}
	return req
}

func resolveRequestFromProto(messageID int64, m *sharkfinv1.ResolveQuestionRequest) resolveRequest {
	return resolveRequest{
		MessageID:  messageID,
		Summary:    m.GetSummary(),
		Withdrawn:  m.GetWithdrawn(),
		ResolvedBy: m.GetResolvedBy(),
		Silent:     m.Silent,
		Choices:    m.GetChoices(),
		Source:     m.GetSource(),
		Note:       m.GetNote(),
		Outcome:    outcomeFromProto(m.GetOutcome()),
	}
}

func answerRequestFromProto(m *sharkfinv1.AnswerQuestionRequest, members map[string]json.RawMessage) answerRequest {
	return answerRequest{
		MessageID: m.GetMessageId(), Channel: m.GetChannel(), Seq: m.GetSeq(),
		Choices: m.GetChoices(), OtherText: m.OtherText, Note: m.GetNote(), SenderMetadata: rawSenderMetadata(members),
	}
}

func checklistToggleRequestFromProto(m *sharkfinv1.ToggleChecklistItemRequest, members map[string]json.RawMessage) checklistToggleRequest {
	return checklistToggleRequest{
		MessageID: m.GetMessageId(), Channel: m.GetChannel(), Seq: m.GetSeq(),
		ItemID: m.GetItemId(), Checked: m.Checked, SenderMetadata: rawSenderMetadata(members),
	}
}

func cardActionRequestFromProto(m *sharkfinv1.ActOnCardRequest, members map[string]json.RawMessage) cardActionRequest {
	return cardActionRequest{
		MessageID: m.GetMessageId(), Channel: m.GetChannel(), Seq: m.GetSeq(),
		Revision: int(m.GetRevision()), ClickID: m.GetClickId(), Action: members["action"], DataModel: members["dataModel"],
		ConfirmedText: m.ConfirmedText, SenderMetadata: rawSenderMetadata(members),
	}
}

func cardUpdateRequestFromProto(m *sharkfinv1.UpdateCardRequest, members map[string]json.RawMessage) cardUpdateRequest {
	return cardUpdateRequest{
		MessageID: m.GetMessageId(), Channel: m.GetChannel(), Seq: m.GetSeq(),
		A2UI: members["a2ui"], ExpectedRevision: int(m.GetExpectedRevision()),
	}
}

func cardErrorRequestFromProto(m *sharkfinv1.ReportCardErrorRequest) cardErrorRequest {
	return cardErrorRequest{
		MessageID: m.GetMessageId(), Channel: m.GetChannel(), Seq: m.GetSeq(),
		Revision: int(m.GetRevision()), Code: m.GetCode(), ComponentID: m.GetComponentId(), Path: m.GetPath(),
	}
}

func cardFunctionRequestFromProto(m *sharkfinv1.CallCardFunctionRequest, members map[string]json.RawMessage) cardFunctionRequest {
	return cardFunctionRequest{
		MessageID: m.GetMessageId(), Channel: m.GetChannel(), Seq: m.GetSeq(),
		Revision: int(m.GetRevision()), RequestID: m.GetRequestId(), Call: members["call"],
	}
}

// errUnknownField refuses a body with a field its type doesn't have.
var errUnknownField = errors.New("unknown field")

// decodeKnownRequest is decodeRequest that refuses unknown fields. Its error
// wraps errUnknownField and names the first one in sorted order.
func decodeKnownRequest(body io.Reader, m proto.Message) error {
	_, err := decodeKnownMembers(body, m)
	return err
}

// decodeKnownMembers is decodeKnownRequest that also returns the members as sent.
func decodeKnownMembers(body io.Reader, m proto.Message) (map[string]json.RawMessage, error) {
	members, err := decodeRequest(body, m)
	if err != nil {
		return nil, err
	}
	fields := m.ProtoReflect().Descriptor().Fields()
	for _, name := range slices.Sorted(maps.Keys(members)) {
		if fields.ByName(protoreflect.Name(name)) == nil && fields.ByJSONName(name) == nil {
			return nil, fmt.Errorf("%w %q", errUnknownField, name)
		}
	}
	return members, nil
}
