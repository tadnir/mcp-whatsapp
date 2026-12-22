package client

import (
	"context"
	"strings"
	"testing"
	"time"

	waProto "go.mau.fi/whatsmeow/binary/proto"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"

	"github.com/sealjay/mcp-whatsapp/internal/store"
)

var locationSent = time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

func liveLocation(lat, lon float64) *waProto.LiveLocationMessage {
	return &waProto.LiveLocationMessage{
		DegreesLatitude:  proto.Float64(lat),
		DegreesLongitude: proto.Float64(lon),
	}
}

func TestExtractLocation(t *testing.T) {
	live := liveLocation(51.5007, -0.1246)
	live.AccuracyInMeters = proto.Uint32(12)
	live.SpeedInMps = proto.Float32(1.5)
	live.DegreesClockwiseFromMagneticNorth = proto.Uint32(90)
	live.Caption = proto.String("on my way")

	final := liveLocation(51.6, -0.2)
	final.TimeOffset = proto.Uint32(600)

	tests := []struct {
		name          string
		msg           *waProto.Message
		final         *waProto.LiveLocationMessage
		wantType      string
		wantContent   []string
		absentContent []string
	}{
		{name: "nil message"},
		{name: "text", msg: &waProto.Message{Conversation: proto.String("hi")}},
		{
			name: "place",
			msg: &waProto.Message{LocationMessage: &waProto.LocationMessage{
				DegreesLatitude:  proto.Float64(51.5007),
				DegreesLongitude: proto.Float64(-0.1246),
				Name:             proto.String("Clock Tower"),
				Address:          proto.String("1 Example St"),
			}},
			wantType:      "location",
			wantContent:   []string{"Location: 51.5007, -0.1246", "https://www.google.com/maps?q=51.5007,-0.1246", "Clock Tower", "1 Example St"},
			absentContent: []string{"Live", "accuracy"},
		},
		{
			name: "zero coordinates are a position",
			msg: &waProto.Message{LocationMessage: &waProto.LocationMessage{
				DegreesLatitude: proto.Float64(0), DegreesLongitude: proto.Float64(0),
			}},
			wantType:    "location",
			wantContent: []string{"Location: 0, 0"},
		},
		{
			name:        "place without coordinates",
			msg:         &waProto.Message{LocationMessage: &waProto.LocationMessage{Name: proto.String("Cafe")}},
			wantType:    "location",
			wantContent: []string{"no coordinates", "Cafe"},
		},
		{
			name: "location flagged live",
			msg: &waProto.Message{LocationMessage: &waProto.LocationMessage{
				DegreesLatitude: proto.Float64(1), DegreesLongitude: proto.Float64(2), IsLive: proto.Bool(true),
			}},
			wantType:    "live_location",
			wantContent: []string{"Live location: 1, 2", liveLocationNote},
		},
		{
			name:        "live start",
			msg:         &waProto.Message{LiveLocationMessage: live},
			wantType:    "live_location",
			wantContent: []string{"Live location: 51.5007, -0.1246", "accuracy 12 m, speed 1.5 m/s, heading 90°", "on my way", "Position from 2026-01-01 12:00:00 UTC", liveLocationNote},
		},
		{
			name:          "live with final position",
			msg:           &waProto.Message{LiveLocationMessage: live},
			final:         final,
			wantType:      "live_location",
			wantContent:   []string{"Live location: 51.6, -0.2", "on my way", "Position from 2026-01-01 12:10:00 UTC", "last position"},
			absentContent: []string{"51.5007", liveLocationNote},
		},
		{
			name:        "live without coordinates",
			msg:         &waProto.Message{LiveLocationMessage: &waProto.LiveLocationMessage{}},
			wantType:    "live_location",
			wantContent: []string{maskedLiveLocation},
		},
		{
			name: "disappearing",
			msg: &waProto.Message{EphemeralMessage: &waProto.FutureProofMessage{
				Message: &waProto.Message{LiveLocationMessage: live},
			}},
			wantType:    "live_location",
			wantContent: []string{"51.5007, -0.1246"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			content, mediaType := extractLocation(tc.msg, tc.final, locationSent)
			if mediaType != tc.wantType {
				t.Errorf("mediaType = %q, want %q", mediaType, tc.wantType)
			}
			if tc.wantType == "" && content != "" {
				t.Errorf("content = %q, want empty", content)
			}
			for _, want := range tc.wantContent {
				if !strings.Contains(content, want) {
					t.Errorf("content = %q, want it to contain %q", content, want)
				}
			}
			for _, absent := range tc.absentContent {
				if strings.Contains(content, absent) {
					t.Errorf("content = %q, want it without %q", content, absent)
				}
			}
		})
	}
}

// TestHandleMessage_LiveLocation walks shares through the event handler: the
// first position is stored, masked updates to it are not, and a masked
// position with no recent share before it is.
func TestHandleMessage_LiveLocation(t *testing.T) {
	const chat = "15550100001@s.whatsapp.net"
	s := newTestStoreWithLIDMap(t, nil)
	c := newClientWithStore(t, s)
	if err := s.StoreChat(chat, "Alex", locationSent); err != nil {
		t.Fatal(err)
	}

	jid, err := types.ParseJID(chat)
	if err != nil {
		t.Fatal(err)
	}
	receive := func(id string, after time.Duration, stanzaType string, msg *waProto.Message) {
		c.handleMessage(&events.Message{
			Info: types.MessageInfo{
				MessageSource: types.MessageSource{Chat: jid, Sender: jid},
				ID:            id,
				Timestamp:     locationSent.Add(after),
				MediaType:     stanzaType,
			},
			Message: msg,
		})
	}
	placeholder := &waProto.Message{PlaceholderMessage: &waProto.PlaceholderMessage{
		Type: waProto.PlaceholderMessage_MASK_LINKED_DEVICES.Enum(),
	}}

	receive("start", 0, "livelocation", &waProto.Message{LiveLocationMessage: liveLocation(1, 2)})
	receive("update-1", 10*time.Minute, "livelocation", placeholder)
	receive("update-2", 20*time.Minute, "livelocation", placeholder)
	receive("other-masked", 21*time.Minute, "", placeholder)
	receive("next-share", 2*time.Hour, "livelocation", placeholder)
	receive("next-update", 2*time.Hour+time.Minute, "livelocation", placeholder)

	msgs, err := s.ListMessages(context.Background(), store.ListMessagesParams{ChatJID: chat})
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 2 || msgs[0].ID != "next-share" || msgs[1].ID != "start" {
		t.Fatalf("stored messages = %+v, want next-share and start", msgs)
	}
	if msgs[0].Content != maskedLiveLocation || msgs[0].MediaType != "live_location" {
		t.Errorf("masked share = %q (%s)", msgs[0].Content, msgs[0].MediaType)
	}
	if !strings.Contains(msgs[1].Content, "Live location: 1, 2") {
		t.Errorf("start = %q, want its coordinates", msgs[1].Content)
	}
}

func TestMessageKinds(t *testing.T) {
	got := messageKinds(&waProto.Message{
		Conversation:       proto.String("secret"),
		MessageContextInfo: &waProto.MessageContextInfo{},
	})
	if got != "conversation" {
		t.Errorf("messageKinds = %q, want field names without values", got)
	}
	if got := messageKinds(nil); got != "empty" {
		t.Errorf("messageKinds(nil) = %q, want empty", got)
	}
}
