// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/json"
	"testing"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

// The JSON must stay byte for byte what clients got before the generated types.
func TestChannelTeamProtoJSON(t *testing.T) {
	team := &sharkfinv1.ChannelTeam{Id: "tm_1", Slug: "core", Name: "Core <&> Team"}
	const teamJSON = `{"id":"tm_1","slug":"core","name":"Core \u003c\u0026\u003e Team"}`

	for name, tc := range map[string]struct {
		value any
		want  string
	}{
		"team": {team, teamJSON},
		"result": {
			&channelTeamResult{ID: 4, SetChannelTeamResponse: &sharkfinv1.SetChannelTeamResponse{Uuid: "u-4", Name: "ops", Team: team}},
			`{"id":4,"uuid":"u-4","name":"ops","team":` + teamJSON + `}`,
		},
		"result without team": {
			&channelTeamResult{ID: 4, SetChannelTeamResponse: &sharkfinv1.SetChannelTeamResponse{Uuid: "u-4", Name: "ops"}},
			`{"id":4,"uuid":"u-4","name":"ops"}`,
		},
		"private channel updated": {
			channelUpdatedEvent{ID: 4, ChannelUpdated: &sharkfinv1.ChannelUpdated{Uuid: "u-4", Name: "ops", Public: proto.Bool(false), Team: team, Default: proto.Bool(true)}},
			`{"id":4,"uuid":"u-4","name":"ops","public":false,"team":` + teamJSON + `,"default":true}`,
		},
		"public channel updated without team": {
			channelUpdatedEvent{ID: 4, ChannelUpdated: &sharkfinv1.ChannelUpdated{Uuid: "u-4", Name: "ops", Public: proto.Bool(true), Default: proto.Bool(false)}},
			`{"id":4,"uuid":"u-4","name":"ops","public":true,"default":false}`,
		},
		"default result": {
			&channelDefaultResult{ID: 4, SetChannelDefaultResponse: &sharkfinv1.SetChannelDefaultResponse{Uuid: "u-4", Name: "ops", Default: proto.Bool(true)}},
			`{"id":4,"uuid":"u-4","name":"ops","default":true}`,
		},
		"default result off": {
			&channelDefaultResult{ID: 4, SetChannelDefaultResponse: &sharkfinv1.SetChannelDefaultResponse{Uuid: "u-4", Name: "ops", Default: proto.Bool(false)}},
			`{"id":4,"uuid":"u-4","name":"ops","default":false}`,
		},
		"capabilities": {
			clientCapabilities{&sharkfinv1.ClientCapabilities{Permissions: []string{"history"}, Teams: []*sharkfinv1.ChannelTeam{team}}},
			`{"permissions":["history"],"teams":[` + teamJSON + `]}`,
		},
		"capabilities without permissions or teams": {
			clientCapabilities{&sharkfinv1.ClientCapabilities{Teams: []*sharkfinv1.ChannelTeam{}}},
			`{"permissions":null,"teams":[]}`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := json.Marshal(tc.value)
			require.NoError(t, err)
			require.Equal(t, tc.want, string(got))
		})
	}
}
