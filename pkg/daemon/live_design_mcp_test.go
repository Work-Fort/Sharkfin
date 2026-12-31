// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"testing"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/Work-Fort/Proto/wire"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// The MCP tools follow the same rules as REST, with and without a policy.
func TestLiveDesignMCPTools(t *testing.T) {
	superChannelsModes(t, func(t *testing.T, e *superChannelsEnv) {
		require.NoError(t, e.store.GrantPermission(domain.RoleAgent, "send_message"))
		e.mcp.SetMedia(e.media)
		files := e.privateChannels()
		type args = map[string]any
		design := func(ok bool, out string) *sharkfinv1.LiveDesignSession {
			t.Helper()
			require.True(t, ok, out)
			s := &sharkfinv1.LiveDesignSession{}
			require.NoError(t, wire.Unmarshal([]byte(out), s))
			return s
		}
		refused := func(want string, ok bool, out string) {
			t.Helper()
			require.False(t, ok, out)
			require.Contains(t, out, want)
		}
		list := func() []*sharkfinv1.LiveDesignSession {
			t.Helper()
			ok, out := e.tool("builder", e.mcp.handleLiveDesignList, args{"channel": "den"})
			require.True(t, ok, out)
			l := &sharkfinv1.ListLiveDesignsResponse{}
			require.NoError(t, wire.Unmarshal([]byte(out), l))
			return l.Sessions
		}

		file := design(e.tool("builder", e.mcp.handleLiveDesignStart, args{"channel": "den", "title": "Bracket", "kind": "artifact", "attachment_id": files["den"]}))
		require.Equal(t, files["den"], file.GetAttachmentId())
		require.Equal(t, "builder", file.Owner)
		site := design(e.tool("builder", e.mcp.handleLiveDesignStart, args{"channel": "den", "title": "Site", "kind": "web_preview", "preview_ref": "pvw_1", "message": "Have a look"}))
		msg, err := e.store.GetMessageByID(site.MessageId)
		require.NoError(t, err)
		require.Equal(t, "Have a look", msg.Body)

		for want, a := range map[string]args{
			"title is required": {"channel": "den", "kind": "web_preview", "preview_ref": "pvw_2"},
			"kind must be":      {"channel": "den", "title": "x", "kind": "video", "preview_ref": "pvw_2"},
			"never an address":  {"channel": "den", "title": "x", "kind": "web_preview", "preview_ref": "https://example.com/?sig=1"},
			"attachment_id is":  {"channel": "den", "title": "x", "kind": "artifact"},
			"channel not found": {"channel": "none", "title": "x", "kind": "web_preview", "preview_ref": "pvw_2"},
			"attachment":        {"channel": "den", "title": "x", "kind": "artifact", "attachment_id": files["den-lab"]},
		} {
			ok, out := e.tool("builder", e.mcp.handleLiveDesignStart, a)
			require.False(t, ok, "%v: %s", a, out)
			require.Contains(t, out, want)
		}

		// A person outside the channel learns nothing about it.
		ok, out := e.tool("bob", e.mcp.handleLiveDesignList, args{"channel": "den"})
		refused("not a participant", ok, out)
		_, missing := e.tool("bob", e.mcp.handleLiveDesignEnd, args{"id": "ld_none"})
		ok, out = e.tool("bob", e.mcp.handleLiveDesignEnd, args{"id": site.Id})
		refused(missing, ok, out)

		next := design(e.tool("builder", e.mcp.handleLiveDesignUpdate, args{"id": site.Id, "revision": float64(5), "title": "Site 2"}))
		require.EqualValues(t, 5, next.Revision)
		require.Equal(t, "Site 2", next.Title)
		require.Equal(t, "pvw_1", next.GetPreviewRef())
		ok, out = e.tool("builder", e.mcp.handleLiveDesignUpdate, args{"id": site.Id, "revision": float64(5), "title": "Late"})
		refused("revision", ok, out)
		ok, out = e.tool("builder", e.mcp.handleLiveDesignUpdate, args{"id": site.Id, "revision": 5.5})
		refused("revision", ok, out)
		require.EqualValues(t, 6, design(e.tool("builder", e.mcp.handleLiveDesignUpdate, args{"id": site.Id})).Revision)

		ended := design(e.tool("builder", e.mcp.handleLiveDesignEnd, args{"id": site.Id}))
		require.Equal(t, domain.LiveDesignEnded, ended.Status)
		_, err = time.Parse(time.RFC3339, ended.EndedAt)
		require.NoError(t, err)
		for _, fn := range []func() (bool, string){
			func() (bool, string) { return e.tool("builder", e.mcp.handleLiveDesignEnd, args{"id": site.Id}) },
			func() (bool, string) { return e.tool("builder", e.mcp.handleLiveDesignUpdate, args{"id": site.Id}) },
		} {
			ok, out := fn()
			refused("ended", ok, out)
		}

		designs := list()
		require.Len(t, designs, 2)
		require.True(t, proto.Equal(file, designs[0]), "live ones come first")
		require.True(t, proto.Equal(ended, designs[1]))
	})
}
