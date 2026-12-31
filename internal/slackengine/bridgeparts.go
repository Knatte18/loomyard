// bridgeparts.go cuts a bridge message too long for one Slack post into numbered parts and joins the parts again.

package slackengine

import (
	"strings"
	"unicode/utf8"
)

const (
	// bridgePostLimit is the longest text, in bytes, of one bridge post.
	// Slack may split a post of more than about 4,000 characters, and a text never has more characters than bytes.
	bridgePostLimit = 3900
	// widestPartCount is a part count no message reaches, which reserves the width of the part field.
	widestPartCount = 99
	// slackSpaces are the blanks a post's end may lose in Slack.
	slackSpaces = " \t\n"
)

// partsOutcome says what the posts read so far hold of a bridge message.
type partsOutcome int

const (
	// partsWhole means every part is there.
	partsWhole partsOutcome = iota
	// partsAwaited means a later part has not come yet.
	partsAwaited
	// partsLost means the message can no longer become whole at this post.
	partsLost
)

// bridgePostTexts returns the texts of the posts that carry one message, in the order to post them.
// A message that fits one post has the plain envelope, and every post of a longer one carries its part number.
// envelope must name no part, and body must be escaped for Slack.
func bridgePostTexts(envelope BridgeEnvelope, body string) []string {
	if whole := FormatBridgeMessage(envelope, body); len(whole) <= bridgePostLimit {
		return []string{whole}
	}
	envelope.Part, envelope.Parts = widestPartCount, widestPartCount
	room := bridgePostLimit - len(FormatBridgeMessage(envelope, ""))
	var bodies []string
	for len(body) > room {
		cut := bridgeCut(body, room)
		bodies = append(bodies, body[:cut])
		body = body[cut:]
	}
	bodies = append(bodies, body)
	texts := make([]string, 0, len(bodies))
	envelope.Parts = int64(len(bodies))
	for i, part := range bodies {
		envelope.Part = int64(i + 1)
		texts = append(texts, FormatBridgeMessage(envelope, part))
	}
	return texts
}

// bridgeCut returns where to cut escaped, a text for Slack longer than room bytes, so that the first piece fits room.
// It cuts before a blank when one stands in the second half, and otherwise never inside a character or an escape.
func bridgeCut(escaped string, room int) int {
	isSpace := func(i int) bool { return strings.IndexByte(slackSpaces, escaped[i]) >= 0 }
	for i := room; i > room/2; i-- {
		if isSpace(i) && !isSpace(i-1) {
			return i
		}
	}
	cut := room
	for !utf8.RuneStart(escaped[cut]) {
		cut--
	}
	if start := strings.LastIndexByte(escaped[:cut], '&'); start > 0 && !strings.Contains(escaped[start:cut], ";") {
		cut = start
	}
	return cut
}

// joinBridgeParts returns the whole body, as Slack delivers it, of the bridge message that message begins.
// envelope and body are what message parses to, and later holds the channel's posts after it, oldest first.
// The body is empty unless the outcome is partsWhole.
func joinBridgeParts(message Message, envelope BridgeEnvelope, body string, later []Message) (string, partsOutcome) {
	if envelope.Parts == 0 {
		return joinSplitPost(message, body, later), partsWhole
	}
	if envelope.Part != 1 {
		return "", partsLost
	}
	next := envelope
	next.Part++
	for _, post := range later {
		found, part, ok := ParseBridgeMessage(post.Text)
		if !ok || post.BotID != message.BotID {
			continue
		}
		if found != next {
			repeated := next
			repeated.Part = found.Part
			if found == repeated && found.Part < next.Part {
				continue
			}
			return "", partsLost
		}
		body += part
		if next.Part == next.Parts {
			return body, partsWhole
		}
		next.Part++
	}
	return "", partsAwaited
}

// joinSplitPost returns body with the pieces that Slack split off its post, message, put back.
// Only a post of more than bridgePostLimit characters has such pieces.
func joinSplitPost(message Message, body string, later []Message) string {
	piece := message.Text
	for _, post := range later {
		if utf8.RuneCountInString(piece) <= bridgePostLimit {
			break
		}
		if post.BotID != message.BotID {
			continue
		}
		if strings.HasPrefix(post.Text, bridgeEnvelopePrefix) || strings.HasPrefix(post.Text, RelayNoticePrefix) {
			break
		}
		piece = post.Text
		body += piece
	}
	return body
}
