// SPDX-License-Identifier: Apache-2.0
package watch

import "testing"

func TestDecodeNotificationLegacyNumericFrame(t *testing.T) {
	raw := []byte(`{"id":42,"seq":7,"channel":"general","channel_type":"channel","from":"alice","from_type":"user","title":"t","body":"hi","urgency":"active","sent_at":"2026-12-17T10:00:00Z","attachments":[{"id":"att_1","filename":"a.png","content_type":"image/png","size_bytes":1024}]}`)
	n, err := DecodeNotification(raw)
	if err != nil {
		t.Fatal(err)
	}
	if n.ID != 42 || n.Seq != 7 || n.Channel != "general" || n.From != "alice" {
		t.Fatalf("unexpected: %+v", n)
	}
	if len(n.Attachments) != 1 || n.Attachments[0].ID != "att_1" || n.Attachments[0].SizeBytes != 1024 {
		t.Fatalf("attachments: %+v", n.Attachments)
	}
}

// A commonv1.Notification frame: string id, seq and attachments in metadata,
// int64 size_bytes as a string.
func TestDecodeNotificationCommonV1Frame(t *testing.T) {
	raw := []byte(`{"id":"42","channel":"general","channel_uuid":"u-1","channel_type":"channel","from":"alice","from_type":"user","title":"t","body":"hi","urgency":"active","sent_at":"2026-12-17T10:00:00Z","metadata":{"seq":7,"attachments":[{"id":"att_1","filename":"a.png","content_type":"image/png","size_bytes":"1024"}]}}`)
	n, err := DecodeNotification(raw)
	if err != nil {
		t.Fatal(err)
	}
	if n.ID != 42 || n.Seq != 7 {
		t.Fatalf("id/seq: %+v", n)
	}
	if len(n.Attachments) != 1 || n.Attachments[0].Filename != "a.png" || n.Attachments[0].SizeBytes != 1024 {
		t.Fatalf("attachments: %+v", n.Attachments)
	}
	got := formatNotification(n, raw, &watchOptions{format: "line"})
	if want := "[#general#7] alice (user): hi [📎 a.png image/png 1KB att_1]"; got != want {
		t.Fatalf("line\n got: %q\nwant: %q", got, want)
	}
}

func TestDecodeNotificationMetadataStringSeqAndTopLevelPrecedence(t *testing.T) {
	n, err := DecodeNotification([]byte(`{"id":"9","channel":"c","metadata":{"seq":"3"}}`))
	if err != nil || n.ID != 9 || n.Seq != 3 {
		t.Fatalf("string metadata seq: %+v %v", n, err)
	}
	n, err = DecodeNotification([]byte(`{"id":9,"seq":5,"channel":"c","attachments":[{"id":"top"}],"metadata":{"seq":3,"attachments":[{"id":"meta"}]}}`))
	if err != nil || n.Seq != 5 || len(n.Attachments) != 1 || n.Attachments[0].ID != "top" {
		t.Fatalf("top-level must win: %+v %v", n, err)
	}
}

func TestDecodeNotificationDismissFrames(t *testing.T) {
	for _, raw := range []string{
		`{"type":"dismiss","channel":"c","up_to_id":12}`,
		`{"type":"dismiss","channel":"c","up_to_id":"12"}`,
	} {
		n, err := DecodeNotification([]byte(raw))
		if err != nil || n.Type != "dismiss" || n.UpToID != 12 {
			t.Fatalf("%s: %+v %v", raw, n, err)
		}
	}
}

func TestDecodeNotificationRejectsBadID(t *testing.T) {
	if _, err := DecodeNotification([]byte(`{"id":"abc","channel":"c"}`)); err == nil {
		t.Fatal("expected error for non-numeric id")
	}
}

func TestDecodeNotificationCardAction(t *testing.T) {
	raw := `{"id":"5","channel":"design","metadata":{"seq":2,"a2ui_card_action":{"message_id":1,"seq":1,"revision":1,"name":"approve","action_id":3,"text":"fixed"}}}`
	n, err := DecodeNotification([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if n.A2UICardAction["name"] != "approve" || n.A2UICardAction["action_id"] != float64(3) {
		t.Fatalf("a2ui_card_action: %+v", n.A2UICardAction)
	}
	n, err = DecodeNotification([]byte(`{"id":"6","metadata":{"seq":1}}`))
	if err != nil || n.A2UICardAction != nil {
		t.Fatalf("plain notification: %+v %v", n.A2UICardAction, err)
	}
}
