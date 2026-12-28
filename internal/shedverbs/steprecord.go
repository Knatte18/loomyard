// steprecord.go holds the record helpers behind `lym shed step`'s own per-invocation record: an
// in-flight file written before the producer call and the full envelope written before stdout is
// printed, both under Spec.StepsDir, plus the last_step summary status reads back from them.
//
// A record write failure is logged and reported to the caller, which then prints the full
// envelope on stdout; keeping records can never change the exit code.

package shedverbs

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/buildvcs"
	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/logger"
)

const (
	inflightSuffix = ".inflight.json"
	envelopeSuffix = ".json"
)

// inflightRecord is the content of a `<trace_id>.inflight.json` file.
// It also carries the build identity of the lym that ran the step;
// a record without those fields decodes as an unknown identity.
type inflightRecord struct {
	TraceID   string    `json:"trace_id"`
	PID       int       `json:"pid"`
	StartedAt time.Time `json:"started_at"`
	buildvcs.Identity
}

// LastStep is the status envelope's last_step value: the most recent step record's trace id,
// whether its envelope file exists, and that file's path once it does.
// It also carries the build identity recorded for that step,
// and binary_changed: true when the running lym is a different known build.
// An undecodable record reports an unknown identity and binary_changed false.
type LastStep struct {
	TraceID       string `json:"trace_id"`
	Finished      bool   `json:"finished"`
	EnvelopePath  string `json:"envelope_path,omitempty"`
	VCSRevision   string `json:"vcs_revision"`
	VCSModified   bool   `json:"vcs_modified"`
	BinaryChanged bool   `json:"binary_changed"`
}

// stepRecorder writes one step invocation's records.
// The zero value, and one built over an empty dir, keeps nothing.
type stepRecorder struct {
	dir     string
	traceID string
	build   buildvcs.Identity
}

// newStepRecorder returns a recorder for traceID under dir that records build as the step's build identity;
// an empty dir or trace id disables it.
func newStepRecorder(dir, traceID string, build buildvcs.Identity) *stepRecorder {
	if dir == "" || traceID == "" {
		return &stepRecorder{}
	}
	return &stepRecorder{dir: dir, traceID: traceID, build: build}
}

// enabled reports whether the recorder keeps records.
func (r *stepRecorder) enabled() bool { return r.dir != "" }

// begin writes the in-flight record atomically: the trace id, this process's pid, the start time and the build identity.
func (r *stepRecorder) begin() {
	if !r.enabled() {
		return
	}
	data, err := json.Marshal(inflightRecord{TraceID: r.traceID, PID: os.Getpid(), StartedAt: time.Now().UTC(), Identity: r.build})
	if err == nil {
		err = fsx.AtomicWriteBytes(filepath.Join(r.dir, r.traceID+inflightSuffix), data)
	}
	if err != nil {
		logger.Warn("shed: step record: write in-flight record failed", "dir", r.dir, "error", err.Error())
	}
}

// write stores envelope in `<trace_id>.json` and reports the path written.
// It reports false for a disabled recorder and for a failed write, the failure logged.
// The file appears whole or not at all, since its existence marks the step finished.
func (r *stepRecorder) write(envelope []byte) (string, bool) {
	if !r.enabled() {
		return "", false
	}
	path := filepath.Join(r.dir, r.traceID+envelopeSuffix)
	if err := fsx.AtomicWriteBytes(path, envelope); err != nil {
		logger.Warn("shed: step record: write envelope record failed", "dir", r.dir, "error", err.Error())
		return "", false
	}
	return path, true
}

// RunningStepPID returns the pid of the newest step in stepsDir that has an in-flight record and no envelope beside it,
// and false when none does.
// A record that cannot be read, or carries no pid, never counts;
// an absent or unreadable directory reports false.
func RunningStepPID(stepsDir string) (int, bool) {
	entries, err := os.ReadDir(stepsDir)
	if err != nil {
		return 0, false
	}
	var newest time.Time
	pid := 0
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, inflightSuffix) {
			continue
		}
		traceID := strings.TrimSuffix(name, inflightSuffix)
		if _, err := os.Stat(filepath.Join(stepsDir, traceID+envelopeSuffix)); err == nil {
			continue
		}
		data, err := os.ReadFile(filepath.Join(stepsDir, name))
		if err != nil {
			continue
		}
		var rec inflightRecord
		if json.Unmarshal(data, &rec) != nil || rec.PID <= 0 {
			continue
		}
		if pid == 0 || rec.StartedAt.After(newest) {
			newest, pid = rec.StartedAt, rec.PID
		}
	}
	return pid, pid != 0
}

// LastStepBuildChanged reports whether the last step recorded in stepsDir ran on a known build other than against.
// It is false when stepsDir holds no step record, and for a record that carries no build identity.
// against is the identity of the lym on disk, so any difference counts, a rollback included.
func LastStepBuildChanged(stepsDir string, against buildvcs.Identity) bool {
	last := lastStepOf(stepsDir, against)
	return last != nil && last.BinaryChanged
}

// lastStepOf reads dir for the most recent in-flight record and reports it, or nil when dir is
// empty, unreadable or holds none.
// running is the build identity of the calling lym, compared with the chosen record's recorded one to set binary_changed.
func lastStepOf(dir string, running buildvcs.Identity) *LastStep {
	if dir == "" {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	type candidate struct {
		traceID string
		started time.Time
		build   buildvcs.Identity
	}
	var cands []candidate
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, inflightSuffix) {
			continue
		}
		c := candidate{traceID: strings.TrimSuffix(name, inflightSuffix)}
		if data, err := os.ReadFile(filepath.Join(dir, name)); err == nil {
			var rec inflightRecord
			if json.Unmarshal(data, &rec) == nil {
				c.started = rec.StartedAt
				c.build = rec.Identity
			}
		}
		if c.started.IsZero() {
			if info, err := e.Info(); err == nil {
				c.started = info.ModTime()
			}
		}
		cands = append(cands, c)
	}
	if len(cands) == 0 {
		return nil
	}
	sort.Slice(cands, func(i, j int) bool {
		if !cands[i].started.Equal(cands[j].started) {
			return cands[i].started.Before(cands[j].started)
		}
		return cands[i].traceID < cands[j].traceID
	})
	last := cands[len(cands)-1]
	out := &LastStep{
		TraceID:       last.traceID,
		VCSRevision:   last.build.Revision,
		VCSModified:   last.build.Modified,
		BinaryChanged: binaryChanged(running, last.build),
	}
	envelope := filepath.Join(dir, last.traceID+envelopeSuffix)
	if _, err := os.Stat(envelope); err == nil {
		out.Finished = true
		out.EnvelopePath = envelope
	}
	return out
}
