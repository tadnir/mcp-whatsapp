package store

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"
)

// GroupSender is one person who wrote in a group, with how many messages they
// sent there in the window.
type GroupSender struct {
	PhoneNumber string    `json:"phone_number"`
	Name        string    `json:"name,omitempty"`
	Messages    int       `json:"messages"`
	LastAt      time.Time `json:"last_at"`
}

// GroupSenders is the people who wrote in one group. Only messages already in
// the local cache count, so a member who never wrote is not in it.
type GroupSenders struct {
	ChatJID string        `json:"chat_jid"`
	Name    string        `json:"name,omitempty"`
	Senders []GroupSender `json:"senders"`
}

// GroupSendersParams bounds ListGroupSenders. After is exclusive, Before
// inclusive; a zero Before means now.
type GroupSendersParams struct {
	After  time.Time
	Before time.Time
}

// ListGroupSenders returns, for every group with messages in the window, the
// people other than the account owner who wrote in it, by phone number. A
// sender whose LID has no phone in the LID map is left out: it names no one a
// contact app could match. Message content is never read.
func (s *Store) ListGroupSenders(ctx context.Context, p GroupSendersParams) ([]GroupSenders, error) {
	where := []string{"chat_jid LIKE '%@g.us'", "is_from_me = 0", "timestamp > ?"}
	args := []any{p.After}
	if !p.Before.IsZero() {
		where = append(where, "timestamp <= ?")
		args = append(args, p.Before)
	}
	rows, err := s.db.QueryContext(ctx,
		"SELECT chat_jid, sender, timestamp FROM messages WHERE "+
			strings.Join(where, " AND ")+" ORDER BY timestamp", args...)
	if err != nil {
		return nil, fmt.Errorf("list group senders: %w", err)
	}
	defer rows.Close()

	type key struct{ chat, phone string }
	senders := map[key]*GroupSender{}
	groups := map[string][]string{}
	for rows.Next() {
		var (
			chat, sender string
			ts           time.Time
		)
		if err := rows.Scan(&chat, &sender, &ts); err != nil {
			return nil, err
		}
		phone := s.senderPhone(sender)
		if phone == "" {
			continue
		}
		k := key{chat, phone}
		g := senders[k]
		if g == nil {
			g = &GroupSender{PhoneNumber: phone}
			senders[k] = g
			groups[chat] = append(groups[chat], phone)
		}
		g.Messages++
		g.LastAt = ts.UTC()
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	result := make([]GroupSenders, 0, len(groups))
	for chat, phones := range groups {
		sort.Strings(phones)
		gs := GroupSenders{ChatJID: chat, Name: s.FindChatName(chat)}
		for _, phone := range phones {
			g := senders[key{chat, phone}]
			g.Name = s.ContactName(phone + "@s.whatsapp.net")
			gs.Senders = append(gs.Senders, *g)
		}
		result = append(result, gs)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].ChatJID < result[j].ChatJID })
	return result, nil
}

// senderPhone returns the phone number (bare digits) behind a stored group
// message sender, or "" when there is none: the sender is the owner, empty,
// or a LID the LID map cannot resolve. A stored sender is a full JID or a
// bare user part; a bare one is tried as a LID first, as resolveSenderPhone
// does, and is otherwise a phone number.
func (s *Store) senderPhone(sender string) string {
	if sender == "" || sender == "me" {
		return ""
	}
	if !strings.Contains(sender, "@") {
		sender = s.resolveSenderPhone(sender) + "@s.whatsapp.net"
	}
	user, server, _ := strings.Cut(sender, "@")
	user, _, _ = strings.Cut(user, ":") // device suffix
	return s.ResolveJIDToPhone(user + "@" + server)
}
