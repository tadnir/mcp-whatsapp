package client

import (
	"context"
	"strings"

	"go.mau.fi/whatsmeow/types"
)

// resolveTargetSender returns the sender JID to use when reacting to or
// quoting messageID in chat. An explicit senderJID wins (a bare phone number
// is accepted). Otherwise the sender is looked up in the message cache, so
// callers only need the message ID and chat JID that list_messages prints.
// Our own messages resolve to an empty JID, which whatsmeow treats as "from
// me". In a LID-addressed group the sender is given as its LID, which is how
// the group's members address each other's messages.
func (c *Client) resolveTargetSender(ctx context.Context, chat types.JID, messageID, senderJID string) (types.JID, error) {
	if senderJID != "" {
		if !strings.Contains(senderJID, "@") {
			return c.groupAddressedSender(ctx, chat, senderJID), nil
		}
		return types.ParseJID(senderJID)
	}
	if c.store == nil {
		return types.EmptyJID, nil
	}
	sender, isFromMe, found, err := c.store.MessageSender(ctx, chat.String(), messageID)
	if err != nil {
		return types.EmptyJID, err
	}
	if !found || isFromMe || sender == "" || sender == "me" {
		return types.EmptyJID, nil
	}
	if strings.Contains(sender, "@") {
		parsed, perr := types.ParseJID(sender)
		if perr != nil {
			return types.EmptyJID, nil
		}
		if chat.Server != types.GroupServer {
			return parsed, nil
		}
		sender = parsed.User
	}
	return c.groupAddressedSender(ctx, chat, sender), nil
}

// groupAddressedSender turns a bare user part into a JID. In 1:1 chats and
// phone-number groups that is user@s.whatsapp.net. In LID groups it is the
// user's LID: the stored user part is either a phone number we mapped from a
// LID (mapped back here) or a LID we could not map (used as-is).
func (c *Client) groupAddressedSender(ctx context.Context, chat types.JID, user string) types.JID {
	pn := types.JID{User: user, Server: types.DefaultUserServer}
	if chat.Server != types.GroupServer || c.wa == nil {
		return pn
	}
	info, err := c.groupInfo(ctx, chat, false)
	if err != nil || info.AddressingMode != types.AddressingModeLID {
		return pn
	}
	if lid := c.lidForPN(ctx, pn); !lid.IsEmpty() {
		return lid
	}
	return types.JID{User: user, Server: types.HiddenUserServer}
}
