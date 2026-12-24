// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

// testdata/client_json.json holds what Sharkfin's own structs wrote before the
// generated types, with every field set and with every field empty. Read into
// the generated type and written again, it must be the same JSON.
func TestClientJSONKeepsShape(t *testing.T) {
	raw, err := os.ReadFile("testdata/client_json.json")
	require.NoError(t, err)
	var golden map[string]map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(raw, &golden))
	for name, bodies := range golden {
		message, variant, _ := strings.Cut(name, " ")
		var always []string
		if variant == "archived" {
			always = []string{"id", "archived"}
		}
		mt, err := protoregistry.GlobalTypes.FindMessageByName(protoreflect.FullName("workfort.sharkfin.v1." + message))
		require.NoError(t, err)
		for state, body := range bodies {
			t.Run(name+" "+state, func(t *testing.T) {
				m := mt.New().Interface()
				members, err := decodeRequest(bytes.NewReader(body), m)
				require.NoError(t, err)
				raw := map[string]any{}
				for _, open := range []string{"card", "payload", "errors", "renderer_function_response", "metadata"} {
					if doc, ok := members[open]; ok && message != "ChannelMessage" {
						raw[open] = doc
					}
				}
				got, err := json.Marshal(clientJSON{msg: m, always: always, raw: raw})
				require.NoError(t, err)
				require.JSONEq(t, string(body), string(got))
			})
		}
	}
}

func TestAlwaysSentNamesRealFields(t *testing.T) {
	for name, fields := range alwaysSent {
		mt, err := protoregistry.GlobalTypes.FindMessageByName("workfort.sharkfin.v1." + protoreflect.FullName(name))
		require.NoError(t, err, name)
		for _, f := range fields {
			fd := mt.Descriptor().Fields().ByName(protoreflect.Name(f))
			require.NotNil(t, fd, "%s.%s", name, f)
			require.False(t, fd.HasPresence(), "%s.%s is sent when it is set", name, f)
		}
	}
}

func TestClientJSONRaw(t *testing.T) {
	b, err := json.Marshal(clientJSON{msg: &sharkfinv1.UserUpdated{Username: "a"}, raw: map[string]any{"metadata": json.RawMessage(`{"n":12345678901234567890}`)}})
	require.NoError(t, err)
	require.Equal(t, `{"username":"a","metadata":{"n":12345678901234567890}}`, string(b))
	_, err = json.Marshal(clientJSON{msg: &sharkfinv1.UserUpdated{}, raw: map[string]any{"nope": 1}})
	require.Error(t, err)
	b, err = json.Marshal(clientList([]*sharkfinv1.ChannelRecord{}))
	require.NoError(t, err)
	require.Equal(t, `[]`, string(b))
}

// handleChangeJSON reads a HandleHolderChange back into a HandleChange.
type handleChangeJSON struct {
	Slug           string `json:"slug"`
	Holder         string `json:"holder"`
	PreviousHolder string `json:"previous_holder"`
	Changed        bool   `json:"changed"`
}

// decodeUserList reads a user_list with the generated type.
func decodeUserList(t *testing.T, users string) []*sharkfinv1.ChatUser {
	t.Helper()
	var list sharkfinv1.ListChatUsersResponse
	requireProtoAnswer(t, []byte(users), &list)
	return list.GetUsers()
}

// Where Sharkfin sent null for a list without values, it still does.
func TestClientJSONKeepsNull(t *testing.T) {
	pol, err := policy.Parse([]byte(`{"groups":{"a":null},"dms":[{"from":["a"],"to":["*"]}]}`))
	require.NoError(t, err)
	want, err := json.Marshal(pol)
	require.NoError(t, err)
	for want, v := range map[string]any{
		string(want): policyJSON(pol),
		`{"groups":{"a":["b"]},"channels":[{"channel":"c"}]}`: policyJSON(&policy.Policy{Groups: map[string][]string{"a": {"b"}}, Channels: []policy.ChannelRule{{Channel: "c"}}}),
		`null`: policyJSON(nil),
		`{"name":"r","built_in":false,"permissions":null}`:                                 chatRoleJSON(domain.Role{Name: "r"}, nil),
		`{"id":"","name":"","principal":"","key_prefix":"","scopes":null,"created_at":""}`: apiKeyJSON(&sharkfinv1.SharkfinApiKey{}),
	} {
		got, err := json.Marshal(v)
		require.NoError(t, err)
		require.JSONEq(t, want, string(got))
	}
}

func TestTakeMember(t *testing.T) {
	tests, rest, err := takeMember(strings.NewReader(`{"policy":"{}","tests":{"tests":[]}}`), "tests")
	require.NoError(t, err)
	require.Equal(t, `{"tests":[]}`, string(tests))
	var req sharkfinv1.ValidateSharkfinPolicyRequest
	_, err = decodeRequest(rest, &req)
	require.NoError(t, err)
	require.Equal(t, "{}", req.GetPolicy())
	_, _, err = takeMember(strings.NewReader(`[]`), "tests")
	require.Error(t, err)
}
