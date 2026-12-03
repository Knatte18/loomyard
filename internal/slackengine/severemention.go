// severemention.go declares the words that open a post meant for the operator.
// It also decides which outbound posts mention the configured operator.
// A severe-halt post mentions them, so Slack notifies their phone; a repeat of the same halt within the window does not.

package slackengine

import (
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
)

// The words that open a post meant for the operator: the marker, then the phrase naming what the post is about.
const (
	// OperatorMarker marks a post or a reply as meant for the operator.
	OperatorMarker = "[operator]"
	// OperatorPostPrefix is the marker, with the space that follows it.
	OperatorPostPrefix = OperatorMarker + " "
	// SevereHaltPhrase names a severe halt.
	SevereHaltPhrase = "severe halt"
	// HeldPhrase names a held run.
	HeldPhrase = "held"
	// MergeReadyPhrase names a beam ready to merge.
	MergeReadyPhrase = "merge ready"
	// SplitReadyPhrase names a split ready for approval.
	SplitReadyPhrase = "split ready"
)

// SevereHaltPrefix opens the first line of every severe-halt post, lym's and an orch's alike.
// The slug follows it, then the halt's key when the halt has one, then a colon.
const SevereHaltPrefix = OperatorPostPrefix + SevereHaltPhrase + " "

// severeHaltHeader returns the slug and the key a body's first line names after SevereHaltPrefix.
// The key is empty for a keyless post.
// ok is false for a body whose first line does not open with the prefix and a slug.
func severeHaltHeader(body string) (slug, key string, ok bool) {
	firstLine, _, _ := strings.Cut(body, "\n")
	rest, found := strings.CutPrefix(firstLine, SevereHaltPrefix)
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

// operatorMentions remembers, in memory, when each severe halt last mentioned the operator, by slug and key.
type operatorMentions struct {
	last map[string]time.Time
	// windowRead is the failure episode of the window's read.
	windowRead logger.Episode
}

// mentionKey is the memory's key of a halt: its slug and key, so a keyless post meets only an earlier keyless one.
func mentionKey(slug, key string) string {
	return slug + "\x00" + key
}

// due reports whether a severe-halt post of slug and key mentions operator at now:
// it does unless the memory holds a mention of the same slug and key less than window ago.
// No configured operator mentions no one.
func (m *operatorMentions) due(operator, slug, key string, now time.Time, window time.Duration) bool {
	if operator == "" {
		return false
	}
	last, seen := m.last[mentionKey(slug, key)]
	return !seen || now.Sub(last) >= window
}

// record keeps that the halt of slug and key mentioned the operator at now, and forgets each mention older than window.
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
// A nil read or a failed one reads as no window, so every severe-halt post mentions the operator;
// a failure is logged once per episode.
func (m *operatorMentions) window(read func() (time.Duration, error)) time.Duration {
	if read == nil {
		return 0
	}
	window, err := read()
	if err != nil {
		m.windowRead.Fail("slackengine: the mention window is unreadable; every severe-halt post mentions the operator", "error", err)
		return 0
	}
	m.windowRead.Recover("slackengine: the mention window reads again")
	return window
}

// mentionText returns text with the Slack mention of operator before it.
func mentionText(operator, text string) string {
	return "<@" + operator + "> " + text
}
