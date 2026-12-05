// slackpost.go handles posts to the hub's Slack relay program.
// It asks the bridge whether the relay runs before a post, notes the relay's state in the result,
// and records one hub event for each post stored.

package creelengine

import (
	"fmt"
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
	// ReleasedPhrase names a released run.
	ReleasedPhrase = "released"
	// MergeReadyPhrase names a beam ready to merge.
	MergeReadyPhrase = "merge ready"
	// SplitReadyPhrase names a split ready for approval.
	SplitReadyPhrase = "split ready"
	// LegacyKnockOffPhrase is the earlier name of a knock-off, which a sender on an earlier build or role text still writes.
	LegacyKnockOffPhrase = "severe halt"
)

// slackKindPhrases are the kind phrases that follow OperatorMarker, each one or more words, before the entry's slug.
var slackKindPhrases = [][]string{
	strings.Fields(KnockOffPhrase), strings.Fields(HeldPhrase), strings.Fields(ReleasedPhrase),
	strings.Fields(MergeReadyPhrase), strings.Fields(SplitReadyPhrase), strings.Fields(LegacyKnockOffPhrase),
}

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

// openingSlug reads the board entry's slug from a body that opens `[operator] <kind phrase> <slug>`.
// A colon that ends the slug's word is not part of the slug.
// It returns "" when the body opens otherwise or the kind phrase is not followed by a slug.
func openingSlug(body string) string {
	words := strings.Fields(body)
	if len(words) == 0 || words[0] != OperatorMarker {
		return ""
	}
	rest := words[1:]
	for _, phrase := range slackKindPhrases {
		if len(rest) > len(phrase) && slices.Equal(rest[:len(phrase)], phrase) {
			return strings.TrimSuffix(rest[len(phrase)], ":")
		}
	}
	return ""
}
