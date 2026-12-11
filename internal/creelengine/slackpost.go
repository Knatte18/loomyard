// slackpost.go handles posts to the hub's Slack relay program.
// It asks the bridge whether the relay runs before a post, notes the relay's state in the result,
// and records one hub event for each post stored.

package creelengine

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/hubevents"
)

// slackPostWhatRunes is the longest the event's text may be, in characters.
const slackPostWhatRunes = 200

// The words that open a message the operator is meant to see: the marker, a kind phrase, then the entry's slug.
const (
	// OperatorMarker opens a message the operator is meant to see.
	OperatorMarker = "[operator]"
	// KnockOffPhrase names a knock-off: a stop that waits for the operator.
	KnockOffPhrase = "knock-off"
	// HeldPhrase names a held run.
	HeldPhrase = "held"
	// MergeReadyPhrase names a beam ready to merge.
	MergeReadyPhrase = "merge ready"
	// SplitReadyPhrase names a split ready for approval.
	SplitReadyPhrase = "split ready"
	// LegacyKnockOffPhrase is the earlier name of a knock-off, which a sender on an earlier build or role text still writes.
	LegacyKnockOffPhrase = "severe halt"
)

// slackKindPhraseNames are the kind phrases that follow OperatorMarker before the entry's slug.
var slackKindPhraseNames = []string{KnockOffPhrase, HeldPhrase, MergeReadyPhrase, SplitReadyPhrase, LegacyKnockOffPhrase}

// slackKindPhrases are slackKindPhraseNames split into words, in the same order.
var slackKindPhrases = func() [][]string {
	phrases := make([][]string, 0, len(slackKindPhraseNames))
	for _, name := range slackKindPhraseNames {
		phrases = append(phrases, strings.Fields(name))
	}
	return phrases
}()

// slackRelayCheck asks the bridge about a post from sender to receiver when receiver is this hub's Slack relay program.
// It answers whether the relay runs, or the bridge's refusal of a sender whose mail the relay would drop unposted.
// It asks nothing and answers nil for any other receiver, for a program sender and in a daemon without the bridge.
func (s *Store) slackRelayCheck(sender Sender, receiver string) (*bool, error) {
	bridge := s.bridge
	if bridge == nil || sender.Kind == KindProgram {
		return nil, nil
	}
	relay, err := agentname.FormatProgram(s.geom.Shortname, BridgeProgram)
	if err != nil || receiver != relay {
		return nil, nil
	}
	live, err := bridge.RelayPostReady(sender.Name)
	if err != nil {
		return nil, err
	}
	return &live, nil
}

// noteRelay records the state of the hub's Slack relay in r, for a post stored to receiver, the relay's program.
func (r *PostResult) noteRelay(receiver string, live bool) {
	r.ReceiverLive, r.Delivered, r.Warning = new(live), new(live), relayDownWarning(receiver, live)
}

// relayDownWarning says that the Slack relay receiver is not running, so its mail waits.
// The relay posts the waiting mail only when it starts within a day, and drops older mail.
// It names the command that starts the relay, and it is empty when the relay is live.
func relayDownWarning(receiver string, live bool) string {
	if live {
		return ""
	}
	return fmt.Sprintf("%s is not running, so the message waits in its mail, and the relay posts it only if it starts within a day, "+
		"since it drops older mail; way forward: start it with lym slack start", receiver)
}

// SetEventRecorder sets the function called with one hub event draft for each post stored to this hub's Slack relay.
// It is called once, before the scheduler starts, and a nil function records nothing.
func (s *Store) SetEventRecorder(record func(hubevents.Draft)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.recordEvent = record
}

// recordSlackPost records a post of body from sender to receiver when receiver is this hub's Slack relay program.
// It runs after the post was stored and holds no lock while the recorder runs.
func (s *Store) recordSlackPost(sender Sender, receiver, body string) {
	s.mu.Lock()
	record := s.recordEvent
	s.mu.Unlock()
	if record == nil {
		return
	}
	relay, err := agentname.FormatProgram(s.geom.Shortname, BridgeProgram)
	if err != nil || receiver != relay {
		return
	}
	firstLine, _, _ := strings.Cut(body, "\n")
	what := []rune(strings.TrimSpace(firstLine))
	if len(what) > slackPostWhatRunes {
		what = what[:slackPostWhatRunes]
	}
	record(hubevents.Draft{
		Actor: sender.Name, Entry: hubevents.Entry{Slug: openingSlug(body)},
		Kind: hubevents.KindSlackPost, What: string(what),
	})
}

// openingSlug reads the board entry's slug from a body that opens with a knock-off header, "" for any other body.
func openingSlug(body string) string {
	header, _ := ParseKnockOffHeader(body)
	return header.Slug
}

var (
	// slackMention matches the Slack mention of a user that opens a post the relay made, with the space after it.
	slackMention = regexp.MustCompile(`^<@[A-Z0-9]+>\s*`)
	// slackTextUnescape reverses the three escapes Slack applies to a post's text.
	slackTextUnescape = strings.NewReplacer("&lt;", "<", "&gt;", ">", "&amp;", "&")
)

// KnockOffHeader is what the header line of a post meant for the operator names:
// `[operator] <kind phrase> <slug>`, and for a knock-off the key of the halt it concerns.
type KnockOffHeader struct {
	// Kind is the kind phrase, LegacyKnockOffPhrase included.
	Kind string
	// Slug is the board entry's slug.
	Slug string
	// Key is the halt's key of a knock-off, empty for a keyless knock-off and for every other kind.
	Key string
}

// IsKnockOff reports whether the header names a knock-off, under its current or its earlier phrase.
func (h KnockOffHeader) IsKnockOff() bool {
	return h.Kind == KnockOffPhrase || h.Kind == LegacyKnockOffPhrase
}

// SlackPostFirstLine returns the first line of text, a creel body or a post's text as Slack holds it.
// A leading Slack user mention is dropped, Slack's escapes are undone and the line's surrounding spaces are trimmed.
func SlackPostFirstLine(text string) string {
	firstLine, _, _ := strings.Cut(slackMention.ReplaceAllString(text, ""), "\n")
	return strings.TrimSpace(slackTextUnescape.Replace(firstLine))
}

// ParseKnockOffHeader reads the knock-off header from the first line of text.
// text is a creel body, or a post's text as Slack holds it:
// a leading Slack user mention is dropped and Slack's escapes are undone before the line is read.
// The slug is the first word after the kind phrase, and a knock-off's key the second, both before the first colon.
// ok is false for a first line that opens with no kind phrase after OperatorMarker, or names no slug after it.
func ParseKnockOffHeader(text string) (KnockOffHeader, bool) {
	words := strings.Fields(SlackPostFirstLine(text))
	if len(words) == 0 || words[0] != OperatorMarker {
		return KnockOffHeader{}, false
	}
	rest := words[1:]
	for i, phrase := range slackKindPhrases {
		if len(rest) < len(phrase) || !slices.Equal(rest[:len(phrase)], phrase) {
			continue
		}
		named, _, _ := strings.Cut(strings.Join(rest[len(phrase):], " "), ":")
		fields := strings.Fields(named)
		if len(fields) == 0 {
			return KnockOffHeader{}, false
		}
		header := KnockOffHeader{Kind: slackKindPhraseNames[i], Slug: fields[0]}
		if header.IsKnockOff() && len(fields) > 1 {
			header.Key = fields[1]
		}
		return header, true
	}
	return KnockOffHeader{}, false
}
