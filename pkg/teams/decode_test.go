// SPDX-License-Identifier: Apache-2.0
package teams

import (
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	hivev1 "github.com/Work-Fort/Proto/gen/go/workfort/hive/v1"
	"github.com/Work-Fort/Proto/wire"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// hiveToday is the directory as Hive sends it today (rest_teams.go): every
// list written out, a null handle for a team without one. It is the sample
// agreed with Hive in Proto's wire tests (#workfort#2004).
const hiveToday = `{"etag":"ep1-42-0011223344556677","teams":[` +
	`{"id":"team_1","slug":"combine","display_name":"Combine","sharkfin_handle":"combine",` +
	`"members":[{"kind":"agent","principal":"combine-lead","username":"combine-lead","can_hold_handle":true},` +
	`{"kind":"user","principal":"sub-1","username":"kaz","can_hold_handle":false}]},` +
	`{"id":"team_2","slug":"empty","display_name":"Empty","sharkfin_handle":null,"members":[]}]}`

var wantTeams = []domain.Team{
	{
		ID: "team_1", Slug: "combine", DisplayName: "Combine", SharkfinHandle: "combine",
		Members: []domain.TeamMember{
			{Kind: "agent", Principal: "combine-lead", Username: "combine-lead", CanHoldHandle: true},
			{Kind: "user", Principal: "sub-1", Username: "kaz"},
		},
	},
	{ID: "team_2", Slug: "empty", DisplayName: "Empty"},
}

// protoDirectory is the same directory as the Proto type, with team_count.
func protoDirectory() *hivev1.TeamDirectory {
	return &hivev1.TeamDirectory{
		Etag: "ep1-42-0011223344556677",
		Teams: []*hivev1.DirectoryTeam{
			{
				Id: "team_1", Slug: "combine", DisplayName: "Combine", SharkfinHandle: proto.String("combine"),
				Members: []*hivev1.DirectoryTeamMember{
					{Kind: "agent", Principal: "combine-lead", Username: "combine-lead", CanHoldHandle: true},
					{Kind: "user", Principal: "sub-1", Username: "kaz"},
				},
			},
			{Id: "team_2", Slug: "empty", DisplayName: "Empty"},
		},
		TeamCount: proto.Int32(2),
	}
}

func marshalProto(t *testing.T, m proto.Message) string {
	t.Helper()
	raw, err := wire.Marshal(m)
	require.NoError(t, err)
	return string(raw)
}

func requireTeams(t *testing.T, got []domain.Team) {
	t.Helper()
	require.Len(t, got, len(wantTeams))
	for i := range wantTeams {
		require.Equal(t, wantTeams[i].ID, got[i].ID)
		require.Equal(t, wantTeams[i].Slug, got[i].Slug)
		require.Equal(t, wantTeams[i].DisplayName, got[i].DisplayName)
		require.Equal(t, wantTeams[i].SharkfinHandle, got[i].SharkfinHandle)
		require.Len(t, got[i].Members, len(wantTeams[i].Members))
		for j := range wantTeams[i].Members {
			require.Equal(t, wantTeams[i].Members[j], got[i].Members[j])
		}
	}
}

func TestDecode_TodayHiveFormat(t *testing.T) {
	snap, err := decode([]byte(hiveToday), "")
	require.NoError(t, err)
	require.Equal(t, `"ep1-42-0011223344556677"`, snap.ETag)
	requireTeams(t, snap.Teams)
}

func TestDecode_ProtoFormat(t *testing.T) {
	body := marshalProto(t, protoDirectory())
	// Proto JSON leaves out the empty members list and the absent handle.
	require.NotContains(t, body, `"members":[]`)
	require.NotContains(t, body, `null`)

	snap, err := decode([]byte(body), `"from-header"`)
	require.NoError(t, err)
	require.Equal(t, `"from-header"`, snap.ETag)
	requireTeams(t, snap.Teams)
}

func TestDecode_ProtoLowerCamelCase(t *testing.T) {
	// ProtoJSON readers also accept the lowerCamelCase JSON names.
	body := `{"etag":"e","teamCount":1,"teams":[{"id":"t","slug":"s","displayName":"S","sharkfinHandle":"@h",` +
		`"members":[{"kind":"agent","principal":"p","username":"u","canHoldHandle":true}]}]}`
	snap, err := decode([]byte(body), "")
	require.NoError(t, err)
	require.Len(t, snap.Teams, 1)
	require.Equal(t, "S", snap.Teams[0].DisplayName)
	require.Equal(t, "h", snap.Teams[0].SharkfinHandle)
	require.True(t, snap.Teams[0].Members[0].CanHoldHandle)
}

func TestDecode_ProtoEmptyDirectory(t *testing.T) {
	// Proto JSON leaves out an empty teams list; team_count tells it apart
	// from a broken answer.
	body := marshalProto(t, &hivev1.TeamDirectory{Etag: "e", TeamCount: proto.Int32(0)})
	require.Equal(t, `{"etag":"e","team_count":0}`, body)
	snap, err := decode([]byte(body), "")
	require.NoError(t, err)
	require.Empty(t, snap.Teams)

	// Today's empty form keeps working.
	snap, err = decode([]byte(`{"etag":"e","teams":[]}`), "")
	require.NoError(t, err)
	require.Empty(t, snap.Teams)
}

func TestDecode_Rejects(t *testing.T) {
	for name, body := range map[string]string{
		"no teams, no count":   `{"etag":"x"}`,
		"null teams, no count": `{"etag":"x","teams":null}`,
		"count too high":       `{"teams":[{"id":"1","slug":"a"}],"team_count":2}`,
		"count too low":        `{"teams":[{"id":"1","slug":"a"}],"team_count":0}`,
		"count without teams":  `{"team_count":1}`,
		"negative count":       `{"team_count":-1}`,
		"wrong type":           `{"teams":[{"id":1,"slug":"a"}]}`,
		"not an object":        `[]`,
		"no id":                `{"teams":[{"slug":"a"}]}`,
		"duplicate slug":       `{"teams":[{"id":"1","slug":"a"},{"id":"2","slug":"a"}]}`,
		"duplicate handle":     `{"teams":[{"id":"1","slug":"a","sharkfin_handle":"h"},{"id":"2","slug":"b","sharkfin_handle":"@h"}]}`,
		"invalid member":       `{"teams":[{"id":"1","slug":"a","members":[{"kind":"agent","principal":"p"}]}]}`,
	} {
		_, err := decode([]byte(body), "")
		require.Error(t, err, name)
	}
}

func TestDecode_Projects(t *testing.T) {
	dir := protoDirectory()
	dir.Teams[0].Projects = []*hivev1.DirectoryProject{
		{Id: "prj-1", Name: "orbit", SharkfinHandle: proto.String("orbit"), EligibleHolderAgentIds: []string{"combine-lead"}},
		{Name: "no ID"},
		{Id: "prj-2", Name: "plain"},
	}
	snap, err := decode([]byte(marshalProto(t, dir)), "")
	require.NoError(t, err)
	require.Equal(t, []domain.Project{
		{ID: "prj-1", Name: "orbit", SharkfinHandle: "orbit", EligibleHolderAgentIDs: []string{"combine-lead"}},
		{ID: "prj-2", Name: "plain"},
	}, snap.Teams[0].Projects)
	require.Empty(t, snap.Teams[1].Projects)
}
