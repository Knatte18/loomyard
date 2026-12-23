// peerruns.go holds the status record of a server: its connected peers and the runs it runs for them.
// The server writes the record at every change, and a reader on the same machine renders it as text lines.

package farmserve

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"text/tabwriter"
	"time"
	"unicode"

	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/netlog"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/spawn"
)

// peerRunsMode lets the operator's user read the record a farm user's server writes.
const peerRunsMode = 0o644

// ownStatusDirMode closes the status directory a server makes itself to every other user.
const ownStatusDirMode = 0o700

// PeerRuns is the status record: which peers are connected to one server and what it runs for them now.
type PeerRuns struct {
	// PID and ProcessStart name the server's process, by which a reader tells a live server's record from a dead one's.
	PID          int    `json:"pid"`
	ProcessStart string `json:"process_start"`
	// Connected are the names of the connected peers, sorted; nil in the record of an earlier build, which names none.
	Connected []string `json:"connected"`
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

// PeerStatus is what the live farm servers of this machine do for its peers now.
type PeerStatus struct {
	// Serving says whether a farm server lives.
	Serving bool
	// Connected are the names of the connected peers, sorted; nil when no live server's record tells.
	Connected []string
	// Runs are the runs that hold slots.
	Runs []PeerRun
}

// WritePeerRuns writes the connected peers and runs as the status record of this process in dir, which must exist.
// It replaces the record through a rename, so a reader never sees a part of one.
func WritePeerRuns(dir string, connected []string, runs []PeerRun) error {
	pid := os.Getpid()
	start, _ := spawn.StartTime(pid)
	data, err := json.MarshalIndent(PeerRuns{PID: pid, ProcessStart: start, Connected: connected, Runs: runs}, "", "  ")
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

// ReadPeerStatus returns what the status records in dirs say of the servers that live.
// A directory with no record, and a record whose server is gone, add nothing.
// A record that cannot be read is an error, beside the status the others give.
func ReadPeerStatus(dirs ...string) (PeerStatus, error) {
	var status PeerStatus
	var err error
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
		status.Serving = true
		if record.Connected != nil {
			connected := append([]string{}, status.Connected...)
			connected = append(connected, record.Connected...)
			slices.Sort(connected)
			status.Connected = slices.Compact(connected)
		}
		status.Runs = append(status.Runs, record.Runs...)
	}
	return status, err
}

// WatchLines renders status at now as the lines of a terminal view.
// The first line says whether the farm runs.
// Under it stand the connected peers, unless status does not tell, and one line per run under a head line.
// readErr is why a status record was not read, nil when each was; its text follows the first line.
// window says the view stands in the farm window, whose first line also says what closing it does.
func WatchLines(status PeerStatus, readErr error, window bool, now time.Time) []string {
	var state string
	switch {
	case status.Serving:
		state = "The farm is running."
	case readErr != nil:
		state = "The farm's state cannot be read."
	default:
		state = "The farm is not running: no farm server runs on this machine."
	}
	if window {
		state += " " + peerengine.FarmWindowWarning
	}
	lines := []string{state}
	if readErr != nil {
		lines = append(lines, strings.Split(readErr.Error(), "\n")...)
	}
	if !status.Serving {
		if window && readErr == nil {
			lines = append(lines, "Once this machine's setup steps have run, it starts when a linked machine next sends it a run.")
		}
		return lines
	}
	switch {
	case len(status.Connected) > 0:
		lines = append(lines, "Connected machines: "+printable(strings.Join(status.Connected, ", ")))
	case status.Connected != nil:
		lines = append(lines, "No machine is connected.")
	}
	if len(status.Runs) == 0 {
		return append(lines, "Nothing runs for another machine now.")
	}
	return append(lines, runRows(status.Runs, now)...)
}

// runRows renders runs at now as the rows of a table under a head line.
func runRows(runs []PeerRun, now time.Time) []string {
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

// peerLinks holds which peers have a connection to the server now.
// It is safe for concurrent use.
type peerLinks struct {
	// changed holds a signal once a connection began or ended since it was last received.
	changed chan struct{}

	mu sync.Mutex
	// counts holds each connected peer's number of connections, one per hub.
	counts map[string]int
}

// newPeerLinks returns a peerLinks with no peer connected.
func newPeerLinks() *peerLinks {
	return &peerLinks{changed: make(chan struct{}, 1), counts: map[string]int{}}
}

// begin counts one more connection of peer, and returns the function that takes it off again.
func (l *peerLinks) begin(peer string) (end func()) {
	l.add(peer, 1)
	return func() { l.add(peer, -1) }
}

// add changes peer's number of connections by count and signals the change.
func (l *peerLinks) add(peer string, count int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.counts[peer] += count
	if l.counts[peer] == 0 {
		delete(l.counts, peer)
	}
	select {
	case l.changed <- struct{}{}:
	default:
	}
}

// peers returns the names of the connected peers, sorted, and an empty list for none.
func (l *peerLinks) peers() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	names := slices.AppendSeq([]string{}, maps.Keys(l.counts))
	slices.Sort(names)
	return names
}

// keepPeerRuns writes the status record at once and whenever the connected peers or the runs changed.
// changed signals a possible change of the runs.
// Once the server ends it writes a record with no peer and no run.
// A failed write is warned about once per episode and tried again at the next change.
func (s *server) keepPeerRuns(changed <-chan struct{}) {
	var writtenPeers []string
	var written []PeerRun
	current, warned := false, false
	write := func(connected []string, runs []PeerRun) {
		if current && slices.Equal(connected, writtenPeers) && reflect.DeepEqual(runs, written) {
			return
		}
		err := WritePeerRuns(s.opts.StatusDir, connected, runs)
		current = err == nil
		if err == nil {
			writtenPeers, written, warned = connected, runs, false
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
		write(s.links.peers(), s.sched.peerRuns())
		select {
		case <-changed:
		case <-s.links.changed:
		case <-s.ctx.Done():
			write([]string{}, []PeerRun{})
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
