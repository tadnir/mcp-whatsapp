package client

import (
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	waProto "go.mau.fi/whatsmeow/binary/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// Media types stored for shared locations. They have no file to download:
// the position is in the message content.
const (
	mediaTypeLocation     = "location"
	mediaTypeLiveLocation = "live_location"
)

// stanzaMediaTypeLiveLocation is the `mediatype` WhatsApp puts on a live
// location's stanza. For a masked position it is the only sign of what the
// message was.
const stanzaMediaTypeLiveLocation = "livelocation"

const (
	liveLocationNote   = "This is the position when sharing started; WhatsApp shows later ones only on the phone."
	maskedLiveLocation = "Live location: WhatsApp did not send the position to linked devices; open it on the phone."
)

// position is what LocationMessage and LiveLocationMessage have in common.
type position interface {
	GetDegreesLatitude() float64
	GetDegreesLongitude() float64
	GetAccuracyInMeters() uint32
	GetSpeedInMps() float32
	GetDegreesClockwiseFromMagneticNorth() uint32
}

// extractLocation renders a shared location as message text plus its media
// type; both are empty when msg isn't one. final is the last position of a
// live location, which only history sync carries (nil otherwise), and sent is
// when sharing started.
func extractLocation(msg *waProto.Message, final *waProto.LiveLocationMessage, sent time.Time) (content, mediaType string) {
	if inner := msg.GetEphemeralMessage().GetMessage(); inner != nil {
		msg = inner // history sync doesn't unwrap disappearing messages
	}

	if live := msg.GetLiveLocationMessage(); live != nil {
		caption := live.GetCaption()
		note := liveLocationNote
		if final != nil && final.DegreesLatitude != nil && final.DegreesLongitude != nil {
			live = final
			note = "This is the last position the phone reported."
		}
		hasPosition := live.DegreesLatitude != nil && live.DegreesLongitude != nil
		if !hasPosition {
			return joinParts(maskedLiveLocation, caption), mediaTypeLiveLocation
		}
		updated := sent.Add(time.Duration(live.GetTimeOffset()) * time.Second)
		return joinParts(
			"Live location: "+formatPosition(live),
			caption,
			"Position from "+updated.UTC().Format("2006-01-02 15:04:05")+" UTC.",
			note,
		), mediaTypeLiveLocation
	}

	if loc := msg.GetLocationMessage(); loc != nil {
		label, mediaType, note := "Location: ", mediaTypeLocation, ""
		if loc.GetIsLive() {
			label, mediaType, note = "Live location: ", mediaTypeLiveLocation, liveLocationNote
		}
		where := "no coordinates"
		if loc.DegreesLatitude != nil && loc.DegreesLongitude != nil {
			where = formatPosition(loc)
		}
		return joinParts(label+where, loc.GetName(), loc.GetAddress(), loc.GetURL(), loc.GetComment(), note), mediaType
	}

	return "", ""
}

// formatPosition renders coordinates with a map link, then whichever of
// accuracy, speed and heading the sender included.
func formatPosition(p position) string {
	lat := strconv.FormatFloat(p.GetDegreesLatitude(), 'f', -1, 64)
	lon := strconv.FormatFloat(p.GetDegreesLongitude(), 'f', -1, 64)
	out := fmt.Sprintf("%s, %s https://www.google.com/maps?q=%s,%s", lat, lon, lat, lon)

	var details []string
	if v := p.GetAccuracyInMeters(); v > 0 {
		details = append(details, fmt.Sprintf("accuracy %d m", v))
	}
	if v := p.GetSpeedInMps(); v > 0 {
		details = append(details, fmt.Sprintf("speed %.1f m/s", v))
	}
	if v := p.GetDegreesClockwiseFromMagneticNorth(); v > 0 {
		details = append(details, fmt.Sprintf("heading %d°", v))
	}
	if len(details) > 0 {
		out += " (" + strings.Join(details, ", ") + ")"
	}
	return out
}

// joinParts joins the non-empty parts with " | ".
func joinParts(parts ...string) string {
	kept := parts[:0]
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			kept = append(kept, p)
		}
	}
	return strings.Join(kept, " | ")
}

// isMaskedLiveLocation reports whether msg is the empty stand-in WhatsApp
// sends linked devices in place of a live location's position.
func isMaskedLiveLocation(msg *waProto.Message, stanzaMediaType string) bool {
	return msg.GetPlaceholderMessage() != nil && stanzaMediaType == stanzaMediaTypeLiveLocation
}

// liveShareGap is how long a sender's live location may go quiet before a
// masked position counts as a new share rather than more of the same one.
const liveShareGap = 15 * time.Minute

// liveShares remembers when each sender last shared a live position in each
// chat, so a share's masked updates don't each become a message. The zero
// value is ready to use. It isn't persisted: a restart in the middle of a
// share costs one extra message.
type liveShares struct {
	mu   sync.Mutex
	last map[string]time.Time
}

// seen records a live position at ts and reports whether it continues a share
// already seen.
func (l *liveShares) seen(chatJID, sender string, ts time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	key := chatJID + "|" + sender
	last, ok := l.last[key]
	if l.last == nil {
		l.last = make(map[string]time.Time)
	}
	if ts.After(last) {
		l.last[key] = ts
	}
	return ok && ts.Sub(last) <= liveShareGap
}

// messageKinds names the protobuf fields set on msg, for logging a message
// that isn't stored. It never includes their values.
func messageKinds(msg *waProto.Message) string {
	var kinds []string
	msg.ProtoReflect().Range(func(fd protoreflect.FieldDescriptor, _ protoreflect.Value) bool {
		if name := string(fd.Name()); name != "messageContextInfo" {
			kinds = append(kinds, name)
		}
		return true
	})
	if len(kinds) == 0 {
		return "empty"
	}
	return strings.Join(kinds, ", ")
}
