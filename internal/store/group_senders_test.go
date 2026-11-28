package store

import (
	"context"
	"testing"
	"time"
)

func TestListGroupSenders(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	// A sender stored by device JID, and one by an unknown LID, which is left out.
	if _, err := s.db.Exec(`INSERT INTO messages (id, chat_jid, sender, content, timestamp, is_from_me) VALUES
		('g5', '123456789@g.us', '447700000001:3@s.whatsapp.net', 'again', '2026-01-11 10:00:00', 0),
		('g6', '123456789@g.us', '55555555555@lid', 'who?', '2026-01-11 11:00:00', 0)`); err != nil {
		t.Fatal(err)
	}

	got, err := s.ListGroupSenders(ctx, GroupSendersParams{After: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)})
	if err != nil {
		t.Fatal(err)
	}
	var team *GroupSenders
	for i := range got {
		if got[i].ChatJID == "123456789@g.us" {
			team = &got[i]
		}
		if got[i].ChatJID[len(got[i].ChatJID)-5:] != "@g.us" {
			t.Fatalf("a direct chat came back: %+v", got[i])
		}
	}
	if team == nil {
		t.Fatalf("no Project Team in %+v", got)
	}
	if team.Name != "Project Team" || len(team.Senders) != 2 {
		t.Fatalf("team = %+v", team)
	}
	alice, bob := team.Senders[0], team.Senders[1]
	if alice.PhoneNumber != "447700000001" || alice.Messages != 2 {
		t.Fatalf("alice = %+v", alice)
	}
	if bob.PhoneNumber != "447700000002" || bob.Messages != 2 {
		t.Fatalf("bob = %+v", bob)
	}

	// The window: only Bob's last message is after Jan 8.
	got, err = s.ListGroupSenders(ctx, GroupSendersParams{
		After:  time.Date(2026, 1, 8, 0, 0, 0, 0, time.UTC),
		Before: time.Date(2026, 1, 10, 23, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range got {
		if g.ChatJID == "123456789@g.us" && (len(g.Senders) != 1 || g.Senders[0].PhoneNumber != "447700000002") {
			t.Fatalf("windowed team = %+v", g)
		}
	}
}
