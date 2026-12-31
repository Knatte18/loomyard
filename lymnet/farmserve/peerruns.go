// peerruns.go holds the status record of a server: its connected peers and the runs it runs for them.
// The record is read on the same machine and rendered as text lines.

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

	"github.com/Knatte18/lymnet/farmwire"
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
	// Release is the serial of the signed release the server runs, 0 for none.
	Release uint64 `json:"release,omitempty"`
	// Refused are the releases above Release that the server refused for good.
	Refused []farmwire.ReleaseRefusal `json:"refused_releases,omitempty"`
	// Updating says the server takes an update.
	Updating bool `json:"updating,omitempty"`
	// HoldsDisk says the server's disk root holds files of a peer;
	// false in the record of an earlier build, which does not say.
	HoldsDisk bool `json:"holds_disk,omitempty"`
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
	// Alone says the run has the farm to itself; false in the record of an earlier build, which does not say.
	Alone bool `json:"alone,omitempty"`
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
	// Refused are the releases the servers refused for good, each above the one its server runs.
	Refused []farmwire.ReleaseRefusal
}

// WritePeerRuns writes record as the status record of this process in dir, which must exist.
// It sets the fields that name the process.
// It replaces the record whole, so a reader never sees a part of one.
func WritePeerRuns(dir string, record PeerRuns) error {
	record.PID = os.Getpid()
	record.ProcessStart, _ = spawn.StartTime(record.PID)
	data, err := json.MarshalIndent(record, "", "  ")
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
		record, live, readErr := readPeerRuns(dir)
		err = errors.Join(err, readErr)
		if !live {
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
		status.Refused = append(status.Refused, record.Refused...)
	}
	return status, err
}

// readPeerRuns returns the status record in dir, and reports whether the server that wrote it lives.
// It returns the zero record for a directory with none.
func readPeerRuns(dir string) (record PeerRuns, live bool, err error) {
	path := filepath.Join(dir, netdirs.FarmStatusRecordName)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return PeerRuns{}, false, nil
	}
	if err == nil {
		err = json.Unmarshal(data, &record)
	}
	if err != nil {
		return PeerRuns{}, false, fmt.Errorf("read the status record %s: %w", path, err)
	}
	// A server of another user answers no signal of this one, so its start time tells whether it lives.
	start, alive := spawn.StartTime(record.PID)
	return record, alive && start == record.ProcessStart, nil
}

// WatchLines renders status at now as the lines of a terminal view.
// The first line says whether the farm runs.
// Then stand the connected peers, unless status does not tell, and one line per run under a head line.
// A run that has the farm to itself is named above them, with when it is expected to end.
// readErr is why a status record was not read, nil when each was; its text follows the first line.
// missing names the step the machine lacks before its farm can run, empty for none.
// It stands under the first line while the farm does not run.
// window says the view stands in the farm window, whose first line also says what closing it does.
func WatchLines(status PeerStatus, readErr error, missing string, window bool, now time.Time) []string {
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
		switch {
		case readErr != nil:
		case missing != "":
			lines = append(lines, missing)
		default:
			lines = append(lines, "The join and the setup scripts are in place. Run `lym peer start`, which has the peer service start the farm; "+
				"when the farm stays down, `lym peer list` and the farm server's log name the cause.")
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
	for _, run := range status.Runs {
		if run.Alone {
			lines = append(lines, aloneLine(run))
		}
	}
	return append(lines, runRows(status.Runs, now)...)
}

// aloneLine names run, which has the farm to itself, and when it is expected to end.
func aloneLine(run PeerRun) string {
	end := "its sender names no expected end"
	if run.ExpectedSeconds > 0 {
		end = "it is expected to end at " + run.Started.Add(run.Expected()).Local().Format("15:04:05")
	}
	return fmt.Sprintf("The %s run of hub %s from %s has the farm alone, so every other run waits; %s.",
		printable(run.Tier), printable(run.Hub), printable(run.Peer), end)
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

// statusRecord returns the status record of the server as it is now, without the fields that name its process.
func (s *server) statusRecord() PeerRuns {
	_, running, _ := s.updates.releases.running()
	return PeerRuns{
		Connected: s.links.peers(), Runs: s.sched.peerRuns(),
		Release: running.Serial, Refused: s.updates.releases.refusals(running.Serial), Updating: s.updates.busy(),
		HoldsDisk: s.holdsDisk(),
	}
}

// keepPeerRuns writes the status record at once and whenever what it says changed.
// changed signals a possible change of the runs or of an update.
// Once the server ends it writes a record with no peer and no run, which still names its release and refusals.
// A failed write is warned about once per episode and tried again at the next change.
func (s *server) keepPeerRuns(changed <-chan struct{}) {
	stored, unwatch := s.updates.releases.watch()
	defer unwatch()
	var written PeerRuns
	current, warned := false, false
	write := func(record PeerRuns) {
		if current && reflect.DeepEqual(record, written) {
			return
		}
		err := WritePeerRuns(s.opts.StatusDir, record)
		current = err == nil
		if err == nil {
			written, warned = record, false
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
		write(s.statusRecord())
		select {
		case <-changed:
		case <-s.links.changed:
		case <-s.looked:
		case <-stored:
		case <-s.ctx.Done():
			// An update may have put another release in place already, which this server never ran.
			write(PeerRuns{Connected: []string{}, Runs: []PeerRun{}, Release: written.Release, Refused: written.Refused})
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
			Started: held.since.UTC(), ExpectedSeconds: held.request.ExpectedSeconds, Alone: held.alone(),
		})
	}
	return runs
}

// freeNumbersLocked returns the count lowest slot numbers no granted run holds;
// the caller holds mu.
func (s *scheduler) freeNumbersLocked(count int) []int {
	var free []int
	for number := 1; number <= s.slots && len(free) < count; number++ {
		if !slices.ContainsFunc(s.holders, func(held lease) bool { return slices.Contains(held.numbers, number) }) {
			free = append(free, number)
		}
	}
	return free
}
