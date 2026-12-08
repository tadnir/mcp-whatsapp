package client

import (
	"context"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/types"

	"github.com/sealjay/mcp-whatsapp/internal/store"
)

func TestResolveTargetSender(t *testing.T) {
	ctx := context.Background()
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { s.Close() })

	dm := types.NewJID("447700000001", types.DefaultUserServer)
	group := types.NewJID("123456789", types.GroupServer)
	for _, jid := range []types.JID{dm, group} {
		if err := s.StoreChat(jid.String(), "test", time.Now().UTC()); err != nil {
			t.Fatalf("seed chat: %v", err)
		}
	}
	seed := []store.Message{
		{ID: "dm-in", ChatJID: dm.String(), Sender: "447700000001"},
		{ID: "dm-out", ChatJID: dm.String(), Sender: "447700000009", IsFromMe: true},
		{ID: "g-in", ChatJID: group.String(), Sender: "447700000002"},
	}
	for _, m := range seed {
		m.Content, m.Timestamp = "hi", time.Now().UTC()
		if err := s.StoreMessage(ctx, m, nil, nil, nil, 0); err != nil {
			t.Fatalf("seed message: %v", err)
		}
	}

	c := &Client{store: s}
	cases := []struct {
		name      string
		chat      types.JID
		messageID string
		sender    string
		want      string
	}{
		{"incoming direct message", dm, "dm-in", "", "447700000001@s.whatsapp.net"},
		{"own message", dm, "dm-out", "", ""},
		{"incoming group message", group, "g-in", "", "447700000002@s.whatsapp.net"},
		{"unknown message", group, "nope", "", ""},
		{"explicit JID wins", group, "g-in", "447700000003@s.whatsapp.net", "447700000003@s.whatsapp.net"},
		{"explicit bare phone", group, "g-in", "447700000004", "447700000004@s.whatsapp.net"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := c.resolveTargetSender(ctx, tc.chat, tc.messageID, tc.sender)
			if err != nil {
				t.Fatalf("resolveTargetSender: %v", err)
			}
			gotStr := ""
			if !got.IsEmpty() {
				gotStr = got.String()
			}
			if gotStr != tc.want {
				t.Fatalf("got %q, want %q", gotStr, tc.want)
			}
		})
	}
}
