// wait.go waits a bounded time for a call to reach the record of its chain.

package batchingnudge

import (
	"os"
	"time"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// recordTailBytes bounds the record tail a judgment reads, so a call at a large context costs one bounded read.
const recordTailBytes = 4 << 20

// Wait bounds the wait for a call to reach its chain's record: at most Attempts pauses of Tick each.
// An engine can write a message's lines only after its calls start,
// so a fast call can run its after-tool-call hook before its own message is there to judge.
type Wait struct {
	Tick     time.Duration
	Attempts int
	// Sleep pauses between attempts.
	Sleep func(time.Duration)
}

// DefaultWait returns the wait of a running session.
// It covers the write delay after a message ends, and leaves out only the early calls of a message still being written.
func DefaultWait() Wait {
	return Wait{Tick: 25 * time.Millisecond, Attempts: 80, Sleep: time.Sleep}
}

// Record is a chain's record to wait on.
type Record struct {
	Path string
	// WorthWaiting reports from the first tail read whether the chain can be due a nudge.
	WorthWaiting func(tail []byte) bool
	// HoldsCall reports whether tail holds what the judgment needs of the call.
	HoldsCall func(tail []byte) bool
}

// Tail returns the tail of record once it holds the call, with held true.
// When the wait ends first, it returns the latest tail with held false.
// A record that cannot be read or is not worth waiting for returns a nil tail at once.
func (w Wait) Tail(record Record) (tail []byte, held bool) {
	readSize := int64(-1)
	for attempt := 0; ; attempt++ {
		info, err := os.Stat(record.Path)
		if err != nil {
			return nil, false
		}
		if info.Size() != readSize {
			readSize = info.Size()
			tail, err = shuttleengine.ReadFileTail(record.Path, recordTailBytes)
			if err != nil || (attempt == 0 && !record.WorthWaiting(tail)) {
				return nil, false
			}
			if record.HoldsCall(tail) {
				return tail, true
			}
		}
		if attempt >= w.Attempts {
			return tail, false
		}
		w.Sleep(w.Tick)
	}
}
