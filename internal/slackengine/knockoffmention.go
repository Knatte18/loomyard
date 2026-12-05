// knockoffmention.go declares the words that open a post meant for the operator.
// It also decides which outbound posts mention the configured operator.
// A knock-off post mentions them, so Slack notifies their phone;
// a repeat of the same knock-off within the window does not.

package slackengine

import (
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/logger"
)

// The words that open a post meant for the operator: the marker, then the phrase naming what the post is about.
const (
	// OperatorMarker marks a post or a reply as meant for the operator.
	OperatorMarker = creelengine.OperatorMarker
	// OperatorPostPrefix is the marker, with the space that follows it.
	OperatorPostPrefix = OperatorMarker + " "
	// KnockOffPhrase names a knock-off: a stop that waits for the operator.
	KnockOffPhrase = creelengine.KnockOffPhrase
	// HeldPhrase names a held run.
	HeldPhrase = creelengine.HeldPhrase
	// MergeReadyPhrase names a beam ready to merge.
	MergeReadyPhrase = creelengine.MergeReadyPhrase
	// SplitReadyPhrase names a split ready for approval.
	SplitReadyPhrase = creelengine.SplitReadyPhrase
)

// KnockOffPrefix opens the first line of every knock-off post, lym's and an orch's alike.
// The slug follows it, then the stop's key when the stop has one, then a colon.
const KnockOffPrefix = OperatorPostPrefix + KnockOffPhrase + " "

// legacyKnockOffPrefix is the earlier opening of a knock-off post.
// A sender on an earlier build or role text still opens a knock-off with it.
const legacyKnockOffPrefix = OperatorPostPrefix + creelengine.LegacyKnockOffPhrase + " "

// knockOffHeader returns the slug and the key a body's first line names after KnockOffPrefix or the earlier prefix.
// The key is empty for a keyless post.
// ok is false for a body whose first line does not open with either prefix and a slug.
func knockOffHeader(body string) (slug, key string, ok bool) {
	firstLine, _, _ := strings.Cut(body, "\n")
	rest, found := strings.CutPrefix(firstLine, KnockOffPrefix)
	if !found {
		rest, found = strings.CutPrefix(firstLine, legacyKnockOffPrefix)
	}
	if !found {
		return "", "", false
	}
	header, _, _ := strings.Cut(rest, ":")
	fields := strings.Fields(header)
	switch len(fields) {
	case 0:
		return "", "", false
	case 1:
		return fields[0], "", true
	}
	return fields[0], fields[1], true
}

// operatorMentions remembers, in memory, when each knock-off last mentioned the operator, by slug and key.
type operatorMentions struct {
	last map[string]time.Time
	// windowRead is the failure episode of the window's read.
	windowRead logger.Episode
}

// mentionKey is the memory's key of a knock-off: its slug and key, so a keyless post meets only an earlier keyless one.
func mentionKey(slug, key string) string {
	return slug + "\x00" + key
}

// due reports whether a knock-off post of slug and key mentions operator at now:
// it does unless the memory holds a mention of the same slug and key less than window ago.
// No configured operator mentions no one.
func (m *operatorMentions) due(operator, slug, key string, now time.Time, window time.Duration) bool {
	if operator == "" {
		return false
	}
	last, seen := m.last[mentionKey(slug, key)]
	return !seen || now.Sub(last) >= window
}

// record keeps that the knock-off of slug and key mentioned the operator at now.
// It forgets each mention older than window.
func (m *operatorMentions) record(slug, key string, now time.Time, window time.Duration) {
	if m.last == nil {
		m.last = map[string]time.Time{}
	}
	for held, at := range m.last {
		if now.Sub(at) >= window {
			delete(m.last, held)
		}
	}
	m.last[mentionKey(slug, key)] = now
}

// window reads the dedup window through read, `slack.remind_after_min`.
// A nil read or a failed one reads as no window, so every knock-off post mentions the operator;
// a failure is logged once per episode.
func (m *operatorMentions) window(read func() (time.Duration, error)) time.Duration {
	if read == nil {
		return 0
	}
	window, err := read()
	if err != nil {
		m.windowRead.Fail("slackengine: the mention window is unreadable; every knock-off post mentions the operator", "error", err)
		return 0
	}
	m.windowRead.Recover("slackengine: the mention window reads again")
	return window
}

// mentionText returns text with the Slack mention of operator before it.
func mentionText(operator, text string) string {
	return "<@" + operator + "> " + text
}
