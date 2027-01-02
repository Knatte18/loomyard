// sessionusage.go declares the provider-neutral token reading of one session.
// It also declares the optional UsageReader capability an engine implements to supply that reading.

package shuttleengine

import "time"

// SessionUsage is one session's token reading with the session's forks included.
// The zero value is the unknown reading.
type SessionUsage struct {
	// Known is true when the provider could read the session's counts;
	// otherwise every field but Version and VersionSince is zero.
	Known bool
	// Fresh is the input, cache-creation and output tokens of the session and its forks.
	Fresh int64
	// CacheRead is the cache-read tokens of the session and its forks.
	CacheRead int64
	// Forks is the number of fork transcripts the reading includes.
	Forks int
	// ForkFresh is the part of Fresh the forks account for.
	ForkFresh int64
	// ForkCacheRead is the part of CacheRead the forks account for.
	ForkCacheRead int64
	// SplitKnown is true when the provider read the four counts apart; the four are zero otherwise.
	SplitKnown bool
	// Input is the uncached input tokens of the session and its forks.
	Input int64
	// CacheWrite is the cache-creation tokens of the session and its forks.
	CacheWrite int64
	// Output is the output tokens of the session and its forks.
	Output int64
	// Version is the version of the provider's program the session last ran on, empty when its record names none.
	Version string
	// VersionSince is the UTC time of the session's first record on Version since it last ran on another one.
	// It is zero when Version is empty or that record carries no time.
	VersionSince time.Time
}

// UsageReader is an optional capability an engine may implement: the provider's token reading of a session.
// An engine without it leaves the usage unknown.
type UsageReader interface {
	// SessionUsage returns the token reading of one run's sessions, recorded under the pane cwd workdir, forks included.
	// sessionIDs holds the ids the provider gave the run's session, oldest first.
	// A message or fork that the records of several ids hold counts once.
	// An engine whose records cannot be joined reads the newest id alone, so its reading may be short.
	// Sessions whose counts it cannot read yield an unknown reading, which may still hold Version and VersionSince.
	SessionUsage(sessionIDs []string, workdir string) SessionUsage
}
