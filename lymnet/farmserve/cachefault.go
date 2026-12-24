// cachefault.go finds, in a run's output, a build step that read a damaged file of a toolchain's cache.
// It also drops what a run left damaged there.

package farmserve

import (
	"bytes"
	"errors"
	"io"
	"time"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/netlog"
)

// maxFaultLineBytes bounds the output line that is read for a fault; a longer one is skipped.
const maxFaultLineBytes = 64 << 10

// cacheFault is one build step's report of a damaged file that a toolchain's cache holds.
type cacheFault struct {
	// line is the build step's message, which names the damaged file.
	line string
	// object names the damaged content as the toolchain's cache does; empty when the message does not tell it.
	object string
}

// cacheMender is a toolchain kind that keeps build steps' output in a cache which outlives the run,
// so that a file cut short in one run fails every later run that reads it.
type cacheMender interface {
	// cacheFaultIn returns the fault that an output line reports, and false for a line that reports none.
	cacheFaultIn(line []byte) (cacheFault, bool)
	// dropDamaged removes from the kind's cache, in the peer's caches at root, each entry fault may stem from.
	// A build that is running meanwhile reads a removed entry as one never made.
	dropDamaged(root string, fault cacheFault) error
	// dropWrittenSince removes the entries written since the time from the same cache, as safely.
	dropWrittenSince(root string, since time.Time) error
}

// cacheMenders returns the served toolchain kinds that mend their cache.
func cacheMenders() []cacheMender {
	var menders []cacheMender
	for _, lang := range servedLanguages() {
		if mender, ok := lang.toolchain.(cacheMender); ok {
			menders = append(menders, mender)
		}
	}
	return menders
}

// cacheFaultWatcher passes a run's output on and notes the first cache fault each of its menders finds there.
// It is not safe for concurrent use.
type cacheFaultWatcher struct {
	output  io.Writer
	menders []cacheMender
	// line is the start of the line whose end has not come yet.
	line []byte
	// overlong says that line passed maxFaultLineBytes, so the rest of it is skipped.
	overlong bool
	// faults holds the first fault of each mender that found one.
	faults map[cacheMender]cacheFault
}

// newCacheFaultWatcher returns a watcher that passes what it is written on to output.
func newCacheFaultWatcher(output io.Writer, menders []cacheMender) *cacheFaultWatcher {
	return &cacheFaultWatcher{output: output, menders: menders, faults: map[cacheMender]cacheFault{}}
}

// Write implements io.Writer.
func (w *cacheFaultWatcher) Write(data []byte) (int, error) {
	rest := data
	for {
		piece, after, ended := bytes.Cut(rest, []byte("\n"))
		w.overlong = w.overlong || len(w.line)+len(piece) > maxFaultLineBytes
		if !w.overlong {
			w.line = append(w.line, piece...)
		}
		if !ended {
			return w.output.Write(data)
		}
		w.endLine()
		rest = after
	}
}

// endLine reads the line written so far for a fault and starts the next line.
func (w *cacheFaultWatcher) endLine() {
	if !w.overlong {
		for _, mender := range w.menders {
			if _, found := w.faults[mender]; found {
				continue
			}
			if fault, ok := mender.cacheFaultIn(w.line); ok {
				w.faults[mender] = fault
			}
		}
	}
	w.line, w.overlong = w.line[:0], false
}

// mendCaches drops what the run that ended with result left or found damaged in its peer's caches.
// The run started at started, and watcher read its output.
// It returns the message of the damaged file that failed the run, empty when none did.
func (s *runSession) mendCaches(result farmwire.RunResult, watcher *cacheFaultWatcher, started time.Time) string {
	// The output's last line may lack its newline.
	watcher.endLine()
	message := ""
	for _, mender := range watcher.menders {
		fault, found := watcher.faults[mender]
		found = found && result.ExitCode != 0
		if found && message == "" {
			message = fault.line
		}
		err := s.dir.peer.as.act(func() error {
			var writtenErr, damagedErr error
			if result.LowFreeSpace {
				// A build step that does not check its writes ends well on a full root and leaves its files cut short.
				writtenErr = mender.dropWrittenSince(s.stores, started)
			}
			if found {
				damagedErr = mender.dropDamaged(s.stores, fault)
			}
			return errors.Join(writtenErr, damagedErr)
		})
		if err != nil {
			netlog.Warn("farmserve: a peer's cache may keep damaged entries", "dir", s.stores, "err", err)
		}
	}
	return message
}
