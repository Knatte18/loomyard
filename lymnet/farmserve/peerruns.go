// peerruns.go holds the status record of the runs a server runs for its peers.
// The server writes the record at every change, and a reader on the same machine renders it as text lines.

package farmserve

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
	"unicode"

	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/netlog"
	"github.com/Knatte18/lymnet/spawn"
)

// peerRunsMode lets the operator's user read the record a farm user's server writes.
const peerRunsMode = 0o644

// ownStatusDirMode closes the status directory a server makes itself to every other user.
const ownStatusDirMode = 0o700

// PeerRuns is the status record: what one server runs for its peers now.
type PeerRuns struct {
	// PID and ProcessStart name the server's process, by which a reader tells a live server's record from a dead one's.
	PID          int    `json:"pid"`
	ProcessStart string `json:"process_start"`
	// Runs are the runs that hold slots, in the order they were granted.
	Runs []PeerRun `json:"runs"`
}

// PeerRun is one tier run a server runs for a peer.
type PeerRun struct {
	// Peer is the sending machine, and Hub that machine's hub.
	Peer string `json:"peer"`
	Hub  string `json:"hub"`
	Tier string `json:"tier"`
	// Slots are the numbers of the server's run slots the run holds, from 1.
	Slots   []int     `json:"slots"`
	Started time.Time `json:"started"`
	// ExpectedSeconds is how long the sender expects the run to take; 0 when it named no figure.
	ExpectedSeconds int `json:"expected_seconds,omitempty"`
}

// Expected returns how long the sender expects the run to take, 0 when it named no figure.
func (r PeerRun) Expected() time.Duration { return time.Duration(r.ExpectedSeconds) * time.Second }

// StatusDirs returns the directories a server of this machine keeps its status record in, one per serving mode.
// stateDir is the per-user lym state directory of the operator.
func StatusDirs(stateDir string) []string {
	return []string{netdirs.FarmStatusDir, filepath.Join(stateDir, netdirs.OwnFarmStatusDirName)}
}

// WritePeerRuns writes runs as the status record of this process in dir, which must exist.
// It replaces the record through a rename, so a reader never sees a part of one.
func WritePeerRuns(dir string, runs []PeerRun) error {
	pid := os.Getpid()
	start, _ := spawn.StartTime(pid)
	data, err := json.MarshalIndent(PeerRuns{PID: pid, ProcessStart: start, Runs: runs}, "", "  ")
	if err != nil {
		return fmt.Errorf("farmserve: encode the status record: %w", err)
	}
	file, err := os.CreateTemp(dir, ".tmp-")
	if err != nil {
		return fmt.Errorf("farmserve: write the status record: %w", err)
	}
	// Removing fails harmlessly once the rename has moved the file.
	defer os.Remove(file.Name())
	_, err = file.Write(data)
	if err = errors.Join(err, file.Chmod(peerRunsMode), file.Close()); err != nil {
		return fmt.Errorf("farmserve: write the status record: %w", err)
	}
	if err := os.Rename(file.Name(), filepath.Join(dir, netdirs.FarmStatusRecordName)); err != nil {
		return fmt.Errorf("farmserve: write the status record: %w", err)
	}
	return nil
}

// ReadPeerRuns returns the runs the status records in dirs hold, and whether a live server wrote one of them.
// A directory with no record, and a record whose server is gone, add nothing.
// A record that cannot be read is an error, beside the runs of the others.
func ReadPeerRuns(dirs ...string) (runs []PeerRun, serving bool, err error) {
	for _, dir := range dirs {
		path := filepath.Join(dir, netdirs.FarmStatusRecordName)
		data, readErr := os.ReadFile(path)
		if errors.Is(readErr, fs.ErrNotExist) {
			continue
		}
		var record PeerRuns
		if readErr == nil {
			readErr = json.Unmarshal(data, &record)
		}
		if readErr != nil {
			err = errors.Join(err, fmt.Errorf("read the status record %s: %w", path, readErr))
			continue
		}
		// A server of another user answers no signal of this one, so its start time tells whether it lives.
		if start, alive := spawn.StartTime(record.PID); !alive || start != record.ProcessStart {
			continue
		}
		serving = true
		runs = append(runs, record.Runs...)
	}
	return runs, serving, err
}

// PeerRunLines renders runs at now as the lines of a terminal view, one line per run under a head line.
// serving says whether a farm server is up, which a view with no run names.
func PeerRunLines(runs []PeerRun, serving bool, now time.Time) []string {
	switch {
	case !serving:
		return []string{"No farm server runs on this machine."}
	case len(runs) == 0:
		return []string{"The farm server runs nothing for a peer now."}
	}
	var text bytes.Buffer
	table := tabwriter.NewWriter(&text, 0, 0, 2, ' ', 0)
	fmt.Fprintln(table, "FROM\tHUB\tTIER\tSLOT\tSTARTED\tPROGRESS")
	for _, run := range runs {
		slots := make([]string, len(run.Slots))
		for i, slot := range run.Slots {
			slots[i] = strconv.Itoa(slot)
		}
		fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\t%s\n", printable(run.Peer), printable(run.Hub), printable(run.Tier),
			strings.Join(slots, ","), run.Started.Local().Format("15:04:05"), runProgress(now.Sub(run.Started), run.Expected()))
	}
	// A write into a buffer cannot fail.
	_ = table.Flush()
	return strings.Split(strings.TrimSuffix(text.String(), "\n"), "\n")
}

// runProgress words how far a run elapsed into it has come against its expected time.
// A run with no expected time shows its elapsed time alone.
func runProgress(elapsed, expected time.Duration) string {
	elapsed = max(elapsed, 0)
	text := formatSpan(elapsed)
	if expected <= 0 {
		return text
	}
	text += " of " + formatSpan(expected)
	if elapsed > expected {
		return text + ", " + formatSpan(elapsed-expected) + " over"
	}
	return fmt.Sprintf("%s, %d%%", text, int(100*elapsed/expected))
}

// formatSpan renders d, which is not negative, in whole seconds as `45s`, `12m05s` or `1h05m12s`.
// From one day on it renders days and hours alone, as `2d03h`.
func formatSpan(d time.Duration) string {
	seconds := int(d / time.Second)
	switch {
	case seconds < 60:
		return fmt.Sprintf("%ds", seconds)
	case seconds < 60*60:
		return fmt.Sprintf("%dm%02ds", seconds/60, seconds%60)
	case seconds < 24*60*60:
		return fmt.Sprintf("%dh%02dm%02ds", seconds/3600, seconds/60%60, seconds%60)
	default:
		return fmt.Sprintf("%dd%02dh", seconds/(24*60*60), seconds/3600%24)
	}
}

// printable returns text without the characters a terminal acts on, since a peer names its hub and tier itself.
func printable(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return -1
	}, text)
}

// readyStatusDir makes the status directory of a server that has no setup script to make it, closed to other users.
func readyStatusDir(opts Options) {
	if opts.StatusDir == "" || (opts.OwnUser == nil && !opts.StandIns) {
		return
	}
	// The mode is set apart from the making, since the directory may stand already.
	if err := errors.Join(os.MkdirAll(opts.StatusDir, ownStatusDirMode), os.Chmod(opts.StatusDir, ownStatusDirMode)); err != nil {
		netlog.Warn("farmserve: the status directory is not made", "dir", opts.StatusDir, "err", err)
	}
}

// keepPeerRuns writes the status record at once and at each signal of changed that changed the runs.
// Once the server ends it writes a record with no run.
// A failed write is warned about once per episode and tried again at the next change.
func (s *server) keepPeerRuns(changed <-chan struct{}) {
	var written []PeerRun
	current, warned := false, false
	write := func(runs []PeerRun) {
		if current && reflect.DeepEqual(runs, written) {
			return
		}
		err := WritePeerRuns(s.opts.StatusDir, runs)
		current = err == nil
		if err == nil {
			written, warned = runs, false
			return
		}
		if !warned {
			warned = true
			forward := "run `lym peer start` on this machine and the root step it prints, which makes the directory"
			if s.opts.OwnUser != nil {
				forward = "make the directory writable for this user, then run `lym machine start` once this server has ended"
			}
			netlog.Warn("farmserve: the runs for peers are not shown on this machine; way forward: "+forward,
				"dir", s.opts.StatusDir, "err", err)
		}
	}
	for {
		write(s.sched.peerRuns())
		select {
		case <-changed:
		case <-s.ctx.Done():
			write([]PeerRun{})
			return
		}
	}
}

// peerRuns returns the runs that hold slots, in the order they were granted.
func (s *scheduler) peerRuns() []PeerRun {
	s.mu.Lock()
	defer s.mu.Unlock()
	runs := make([]PeerRun, 0, len(s.holders))
	for _, held := range s.holders {
		peer, hub := callerNames(held.key.caller)
		runs = append(runs, PeerRun{
			Peer: peer, Hub: hub, Tier: held.request.Tier, Slots: slices.Clone(held.numbers),
			Started: held.since.UTC(), ExpectedSeconds: held.request.ExpectedSeconds,
		})
	}
	return runs
}

// freeNumbersLocked returns the count lowest slot numbers no granted run holds; the caller holds mu.
func (s *scheduler) freeNumbersLocked(count int) []int {
	var free []int
	for number := 1; number <= s.slots && len(free) < count; number++ {
		if !slices.ContainsFunc(s.holders, func(held lease) bool { return slices.Contains(held.numbers, number) }) {
			free = append(free, number)
		}
	}
	return free
}
