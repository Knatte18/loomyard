// bridgemessage.go formats and parses the envelope of a bridge message and names the bridge channel of a pair of orchs.

package slackengine

import (
	"strconv"
	"strings"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/machinename"
)

const (
	// bridgeEnvelopePrefix opens the first line of every bridge message.
	bridgeEnvelopePrefix = creelengine.MachineEnvelopeLead
	// bridgeFromKey to bridgePartKey open the fields of the envelope line, in the order listed.
	bridgeFromKey        = "from="
	bridgeToKey          = "to="
	bridgeIDKey          = "id="
	bridgeReplyToKey     = "reply-to="
	bridgeDeliveredToKey = creelengine.MachineEnvelopeDeliveredToKey
	bridgePartKey        = "part="
	// bridgePartSeparator joins the number of a part and the count of parts.
	bridgePartSeparator = "/"
	// bridgeChannelPrefix opens the name of every bridge channel.
	bridgeChannelPrefix = "bridge-"
	// bridgeEndSeparator joins the two ends of a bridge channel's name.
	bridgeEndSeparator = "--"
)

// BridgeEnvelope is the first line of a bridge message: who wrote it, to whom, and under which ids.
type BridgeEnvelope struct {
	From, To agentname.MachineAddress
	// ID is the id the sending machine gave the message.
	ID int64
	// ReplyTo is the id the receiving machine gave the message this one answers, 0 for mail.
	ReplyTo int64
	// DeliveredTo is the name, on the sending machine, of the orch the answered message was delivered to.
	// Only a reply from an orch that message was forwarded to sets it.
	DeliveredTo string
	// Part is the number, from 1 to Parts, of the part of a long message the post carries.
	// Both are 0 for a message posted whole, and Parts is otherwise at least 2.
	Part, Parts int64
}

// FormatBridgeMessage returns the text of a bridge message: the envelope line, a newline and body as given.
// The line reads `[lym-bridge] from=<machine>::<name> to=<machine>::<name> id=<id>`.
// When ReplyTo is set, ` reply-to=<id>` follows the id.
// When DeliveredTo is set as well, ` delivered-to=<name>` follows the reply-to.
// When Parts is set, ` part=<number>/<count>` ends the line.
// The caller must escape body for Slack.
func FormatBridgeMessage(envelope BridgeEnvelope, body string) string {
	line := strings.Join([]string{
		bridgeEnvelopePrefix,
		bridgeFromKey + formatBridgeAddress(envelope.From),
		bridgeToKey + formatBridgeAddress(envelope.To),
		bridgeIDKey + strconv.FormatInt(envelope.ID, 10),
	}, " ")
	if envelope.ReplyTo != 0 {
		line += " " + bridgeReplyToKey + strconv.FormatInt(envelope.ReplyTo, 10)
		if envelope.DeliveredTo != "" {
			line += " " + bridgeDeliveredToKey + envelope.DeliveredTo
		}
	}
	if envelope.Parts != 0 {
		line += " " + bridgePartKey + strconv.FormatInt(envelope.Part, 10) + bridgePartSeparator + strconv.FormatInt(envelope.Parts, 10)
	}
	return line + "\n" + body
}

// formatBridgeAddress returns address in the `<machine>::<name>` form.
func formatBridgeAddress(address agentname.MachineAddress) string {
	return agentname.FormatMachineAddress(address.Machine, address.Name.String())
}

// ParseBridgeMessage reads text, a bridge message as Slack delivers it,
// and returns its envelope and the body after the first line.
// It reports whether the first line is a bridge envelope in exactly this form:
// the prefix, then `from=`, `to=` and `id=` in that order, and an optional `reply-to=`.
// An optional `delivered-to=` may follow a reply-to and no other field.
// An optional `part=<number>/<count>` ends the line, with a count of at least 2 and a number from 1 to the count.
// Each id is a positive integer,
// and each address parses as a cross-machine address with a valid machine name.
// A delivered-to name parses as an agent name.
// It judges no machine as this one's.
func ParseBridgeMessage(text string) (BridgeEnvelope, string, bool) {
	line, body, _ := strings.Cut(text, "\n")
	fields := strings.Split(line, " ")
	if len(fields) < 4 || len(fields) > 7 || fields[0] != bridgeEnvelopePrefix {
		return BridgeEnvelope{}, "", false
	}
	from, fromOK := parseBridgeAddress(fields[1], bridgeFromKey)
	to, toOK := parseBridgeAddress(fields[2], bridgeToKey)
	id, idOK := parseBridgeID(fields[3], bridgeIDKey)
	if !fromOK || !toOK || !idOK {
		return BridgeEnvelope{}, "", false
	}
	envelope := BridgeEnvelope{From: from, To: to, ID: id}
	optional := fields[4:]
	if len(optional) > 0 && strings.HasPrefix(optional[0], bridgeReplyToKey) {
		replyTo, replyToOK := parseBridgeID(optional[0], bridgeReplyToKey)
		if !replyToOK {
			return BridgeEnvelope{}, "", false
		}
		envelope.ReplyTo = replyTo
		optional = optional[1:]
		if len(optional) > 0 && strings.HasPrefix(optional[0], bridgeDeliveredToKey) {
			deliveredTo := strings.TrimPrefix(optional[0], bridgeDeliveredToKey)
			if _, err := agentname.Parse(deliveredTo); err != nil {
				return BridgeEnvelope{}, "", false
			}
			envelope.DeliveredTo = deliveredTo
			optional = optional[1:]
		}
	}
	if len(optional) > 0 {
		part, parts, partOK := parseBridgePart(optional[0])
		if !partOK || len(optional) > 1 {
			return BridgeEnvelope{}, "", false
		}
		envelope.Part, envelope.Parts = part, parts
	}
	return envelope, body, true
}

// parseBridgePart returns the number and the count of a `part=<number>/<count>` field,
// and reports whether field is one with a count of at least 2 and a number from 1 to the count.
func parseBridgePart(field string) (part, parts int64, ok bool) {
	number, count, _ := strings.Cut(field, bridgePartSeparator)
	part, partOK := parseBridgeID(number, bridgePartKey)
	parts, partsOK := parseBridgeID(count, "")
	return part, parts, partOK && partsOK && parts > 1 && part <= parts
}

// parseBridgeAddress returns the address that follows key in field,
// and reports whether field is key followed by a cross-machine address in the `<machine>::<name>` form.
func parseBridgeAddress(field, key string) (agentname.MachineAddress, bool) {
	value, found := strings.CutPrefix(field, key)
	if !found {
		return agentname.MachineAddress{}, false
	}
	address, err := agentname.ParseMachineAddress(value, nil, machinename.CheckName)
	return address, err == nil
}

// parseBridgeID returns the id that follows key in field,
// and reports whether field is key followed by a positive integer written without sign or leading zero.
func parseBridgeID(field, key string) (int64, bool) {
	value, found := strings.CutPrefix(field, key)
	if !found {
		return 0, false
	}
	id, err := strconv.ParseInt(value, 10, 64)
	if err != nil || id <= 0 || strconv.FormatInt(id, 10) != value {
		return 0, false
	}
	return id, true
}

// BridgeChannelName returns the name of the bridge channel of the pair of orchs one and other, lower-cased.
// The name reads `bridge-<end>--<end>`, each end being the machine, `-` and the agent name with `:` turned to `-`.
// The name is the same whichever of the two orchs comes first.
// A name over Slack's length limit is cut and ends in a hash of the whole name.
func BridgeChannelName(one, other agentname.MachineAddress) string {
	ends := []string{bridgeChannelEnd(one), bridgeChannelEnd(other)}
	if ends[1] < ends[0] {
		ends[0], ends[1] = ends[1], ends[0]
	}
	return fitName(bridgeChannelPrefix + ends[0] + bridgeEndSeparator + ends[1])
}

// bridgeChannelEnd returns one end of a bridge channel's name.
func bridgeChannelEnd(address agentname.MachineAddress) string {
	return slackNamePart(address.Machine) + channelNameSeparator + slackNamePart(address.Name.String())
}
