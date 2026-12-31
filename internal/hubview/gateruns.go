// gateruns.go implements the panel that lists the tier runs of the page's hub, with their progress:
// those waiting for or holding a slot here or on the farm, beside the ended ones the panel's filter asks for.

package hubview

import (
	"cmp"
	"embed"
	"errors"
	"io"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/lymnet/farmlisten"
	"github.com/Knatte18/lymnet/farmserve"
)

const (
	gateRunsPanelName = "gate-runs"
	// gateStatusParam is the page's query parameter that holds the panel's status filter.
	gateStatusParam = "gate-status"
)

// The states of a tier run in flight, and the status filter of the runs that ended;
// an ended run shows its outcome.
const (
	gateWaiting = "waiting"
	gateRunning = "running"
	gateEnded   = "ended"
	// gateFailed is the outcome of a tier whose tests failed.
	gateFailed = "failed"
	// gateBlocked is the outcome of a tier a failed build kept from running.
	gateBlocked = "blocked"
)

//go:embed templates/gateruns.html
var gateRunsFiles embed.FS

var gateRunsTemplate = parsedOnce(gateRunsFiles, "templates/gateruns.html")

// farmQueue is the farm's queue as a hub's listener last mirrored it, with the farm machine the listener connects to.
type farmQueue struct {
	Host string
	// Slots is the slots this hub's peer can take now.
	Slots   int
	Running []farmEntry
	Waiting []farmEntry
	// Threads is the farm machine's hardware thread count, 0 when the farm names none.
	Threads int
	// DiskRoot is the farm's disk root, nil when the farm reports none.
	DiskRoot *farmDiskRoot
	// RAMRootMB and RAMRootFreeMB are the size and free space of the farm's RAM root, 0 when the farm reports none.
	RAMRootMB, RAMRootFreeMB int64
	// RAMRootBoundMB is the most the caches in the RAM root may hold, 0 when the farm names no bound.
	RAMRootBoundMB int64
}

// farmDiskRoot is the disk a farm keeps files on, in MB.
type farmDiskRoot struct {
	// SizeMB and FreeMB are those of the file system the root lies on.
	SizeMB, FreeMB int64
	// BoundMB is the most the root may hold, and HeldMB about what it holds.
	BoundMB, HeldMB int64
}

// farmEntry is one run in the farm's queue: running on its slots or waiting for them.
type farmEntry struct {
	Worktree string
	Tier     string
	// Since is when the run started, or when its request arrived for one that waits.
	Since time.Time
	// Expected is the run time its caller sent the farm, 0 when unknown.
	Expected time.Duration
}

// hubGate is what the panel reads of one hub's gate.
type hubGate struct {
	hub Hub
	// holders and waiters are the pool's held slots and held queue tickets.
	holders []gateslot.Holder
	waiters []gateslot.Waiter
	// farm is nil while the hub's farm listener does not run or holds no queue report.
	farm *farmQueue
	// records are the kept tier-run records, nil until they are read apart from the rest.
	records []gateslot.RunRecord
}

// gateRow is one tier run as the panel shows it.
type gateRow struct {
	Name string
	Tier string
	Host string
	// State is waiting or running for a run in flight, and the outcome of one that ended.
	State    string
	InFlight bool
	Start    time.Time
	Progress progress
}

// progress is how far a tier run has come, as a row shows it.
type progress struct {
	// Text is the elapsed time against the expected one, the elapsed time alone, or the wait.
	Text string
	// Bar reports that a bar shows the elapsed share of the expected time, Fill percent of it filled.
	Bar  bool
	Fill int
	// Over marks a run past its expected time, whose bar is full.
	Over bool
}

// gateRunsPanel lists the tier runs of the page's hub, and as one group those this machine runs for its peers.
type gateRunsPanel struct{}

// Smallest implements Panel.
func (gateRunsPanel) Smallest() Size {
	return Size{Width: 4, Height: 2}
}

// Render implements Panel.
// A tile of two rows shows only the runs in flight, with no filter.
func (gateRunsPanel) Render(w io.Writer, request PanelRequest) error {
	var causes []string
	gate, err := readHubGate(request.Hub)
	if err != nil {
		causes = append(causes, err.Error())
	}
	gate.records, err = readGateRecords(request.Hub, request.gateRecords)
	if err != nil {
		causes = append(causes, err.Error())
	}
	localHost, err := machinename.Name()
	if err != nil {
		causes = append(causes, "this machine's name cannot be read: "+err.Error())
	}
	compact := request.Size.Height <= 2
	status := request.Query.Get(gateStatusParam)
	var rows []gateRow
	var pages []hubsFilterLink
	switch {
	case compact:
		rows = inFlightGateRows(gate, localHost, request.Now)
	case status == gateEnded:
		rows, pages = endedPage(request, endedGateRows(gate, localHost))
	default:
		rows = gateRows(gate, localHost, request.Now, status)
	}
	var peerRows []gateRow
	if request.Hub.ReadPeerRuns != nil {
		runs, err := request.Hub.ReadPeerRuns()
		if err != nil {
			causes = append(causes, "the runs for peers cannot be read: "+strings.ReplaceAll(err.Error(), "\n", " "))
		}
		for _, row := range peerGateRows(runs, localHost, request.Now) {
			if compact || gateRowMatches(row, status) {
				peerRows = append(peerRows, row)
			}
		}
	}
	markup, err := request.template("gateruns.html", gateRunsTemplate())
	if err != nil {
		return err
	}
	return markup.Execute(w, struct {
		Compact  bool
		Filters  []hubsFilterLink
		Pages    []hubsFilterLink
		Rows     []gateRow
		PeerRows []gateRow
		Causes   []string
	}{
		Compact:  compact,
		Filters:  gateFilters(request),
		Pages:    pages,
		Rows:     rows,
		PeerRows: peerRows,
		Causes:   causes,
	})
}

// peerGateRows returns the rows at now of runs, which this machine, localHost, runs for its peers.
// A row is named by the sending machine and hub,
// and the rows of one machine and hub stand together, by their start.
func peerGateRows(runs []farmserve.PeerRun, localHost string, now time.Time) []gateRow {
	rows := make([]gateRow, 0, len(runs))
	for _, run := range runs {
		rows = append(rows, gateRow{
			Name: run.Peer + " · " + run.Hub, Tier: run.Tier, Host: localHost,
			State: gateRunning, InFlight: true, Start: run.Started.Local(),
			Progress: runProgress(now.Sub(run.Started), run.Expected()),
		})
	}
	slices.SortStableFunc(rows, func(a, b gateRow) int {
		return cmp.Or(strings.Compare(a.Name, b.Name), a.Start.Compare(b.Start))
	})
	return rows
}

// gateFilters returns the panel's filter links: the current runs, then one per status.
// Each opens the first page of its runs.
func gateFilters(request PanelRequest) []hubsFilterLink {
	link := func(label, status string) hubsFilterLink {
		return hubsFilterLink{Label: label, URL: filterURL(request, map[string]string{gateStatusParam: status, gatePageParam: ""})}
	}
	filters := []hubsFilterLink{link("current", "")}
	for _, status := range []string{gateWaiting, gateRunning, gateEnded} {
		filters = append(filters, link(status, status))
	}
	return filters
}

// gateRowMatches reports whether row, a run in flight, passes the status filter, empty for none.
func gateRowMatches(row gateRow, status string) bool {
	return status == "" || row.State == status
}

// gateRows returns the rows of gate at now that pass the status filter of the runs in flight.
// With no filter, the failures that still stand follow the runs in flight.
func gateRows(gate hubGate, localHost string, now time.Time, status string) []gateRow {
	rows := slices.DeleteFunc(inFlightGateRows(gate, localHost, now), func(row gateRow) bool { return !gateRowMatches(row, status) })
	if status == "" {
		rows = append(rows, standingFailures(gate, localHost)...)
	}
	return rows
}

// hubGateDir returns the directory of hub's gate, which holds its slot pool and its run log.
func hubGateDir(hub Hub) string {
	return gateslot.Dir(fabriclayout.BoltDir(hub.Path))
}

// readHubGate reads the gate of hub as it stands now: its pool's held slots and queue tickets,
// and its listener's queue report.
// It leaves the tier-run records unread.
// The error holds the cause of every part that could not be read;
// those parts are empty,
// and the others still show.
func readHubGate(hub Hub) (hubGate, error) {
	gate := hubGate{hub: hub}
	pool := &gateslot.Pool{Dir: hubGateDir(hub)}
	var holdersErr, waitersErr, farmErr error
	gate.holders, holdersErr = pool.Holders()
	gate.waiters, waitersErr = pool.Waiters()
	gate.farm, farmErr = readFarmQueue(hub)
	return gate, errors.Join(holdersErr, waitersErr, farmErr)
}

// readGateRecords returns every kept tier-run record of hub, in start order.
// reader is the one that reads this hub's records alone.
func readGateRecords(hub Hub, reader *gateslot.RunRecordReader) ([]gateslot.RunRecord, error) {
	return reader.ReadSince(gateslot.RunLogDir(hubGateDir(hub)), time.Time{})
}

// keptGateRecord returns record with only the fields the panel's rows and expected run times are read from.
func keptGateRecord(record gateslot.RunRecord) gateslot.RunRecord {
	return gateslot.RunRecord{
		Worktree: record.Worktree, Slug: record.Slug, CallID: record.CallID, GateKey: record.GateKey, Tier: record.Tier,
		Command: record.Command, ScopeForm: record.ScopeForm, Host: record.Host, Start: record.Start, WallSec: record.WallSec,
		Outcome: record.Outcome, BlockedBy: record.BlockedBy, GuardStep: record.GuardStep, HandPicked: record.HandPicked,
		Carried: record.Carried, Build: record.Build, Abandoned: record.Abandoned, Rerun: record.Rerun,
	}
}

// gateRecordReader returns the one reader of hub's tier-run records, which every request shares.
func (s *Server) gateRecordReader(hub Hub) *gateslot.RunRecordReader {
	s.mu.Lock()
	defer s.mu.Unlock()
	reader, found := s.gateRecords[hub.Path]
	if !found {
		reader = &gateslot.RunRecordReader{Keep: keptGateRecord}
		s.gateRecords[hub.Path] = reader
	}
	return reader
}

// readFarmQueue returns the farm's queue as hub's farm listener last mirrored it,
// nil while the listener does not run or holds no queue report.
// The queue is that of the first peer's farm,
// and no further peer's farm is in it.
func readFarmQueue(hub Hub) (*farmQueue, error) {
	paths := farmlisten.NewPaths(fabriclayout.HubScratchDir(hub.Path))
	live, err := farmlisten.Held(paths)
	if err != nil || !live {
		return nil, err
	}
	record, found, err := farmlisten.ReadState(paths)
	if err != nil || !found || record.Queue == nil {
		return nil, err
	}
	queue := &farmQueue{
		Slots: record.Queue.Slots, DiskRoot: (*farmDiskRoot)(record.Queue.DiskRoot),
		RAMRootMB: record.Queue.RAMRootMB, RAMRootFreeMB: record.Queue.RAMRootFreeMB, RAMRootBoundMB: record.Queue.RAMRootBoundMB,
	}
	if len(record.Farms) > 0 {
		queue.Host, queue.Threads = record.Farms[0].Machine, record.Farms[0].Threads
	}
	for _, holder := range record.Queue.Holders {
		queue.Running = append(queue.Running, farmEntry{Worktree: holder.Worktree, Tier: holder.Tier, Since: holder.Since,
			Expected: time.Duration(holder.ExpectedSeconds) * time.Second})
	}
	for _, queued := range record.Queue.Queued {
		queue.Waiting = append(queue.Waiting, farmEntry{Worktree: queued.Worktree, Tier: queued.Tier, Since: queued.Since,
			Expected: time.Duration(queued.ExpectedSeconds) * time.Second})
	}
	return queue, nil
}

// inFlightGateRows returns the rows of gate's runs in flight at now, by their start.
// A local holder or waiter of the same worktree root and tier as one of the farm's shows once, as the farm's.
// A run moving between the two shows in both until the request it leaves is cancelled.
// A farm entry whose worktree is not the hub's belongs to another hub and is left out.
// localHost is this machine's name, which a local run and a record that names no host ran on.
func inFlightGateRows(gate hubGate, localHost string, now time.Time) []gateRow {
	var inFlight []gateRow
	hub := gate.hub
	history := gateslot.RecentRunHistory(gate.records, localHost, now)
	type runKey struct{ root, tier string }
	onFarm := map[runKey]bool{}
	farmHost := ""
	if gate.farm != nil {
		farmHost = gate.farm.Host
		for _, entries := range []struct {
			state string
			list  []farmEntry
		}{{gateRunning, gate.farm.Running}, {gateWaiting, gate.farm.Waiting}} {
			for _, entry := range entries.list {
				root, ours := worktreeRoot(hub.Path, entry.Worktree)
				if !ours {
					continue
				}
				onFarm[runKey{root, entry.Tier}] = true
				row := gateRow{Name: filepath.Base(root), Tier: entry.Tier, Host: farmHost,
					State: entries.state, InFlight: true, Start: entry.Since}
				if entries.state == gateRunning {
					row.Progress = runProgress(now.Sub(entry.Since), entry.Expected)
				} else {
					row.Progress = waitProgress(now.Sub(entry.Since))
				}
				inFlight = append(inFlight, row)
			}
		}
	}
	for _, holder := range gate.holders {
		root, _ := worktreeRoot(hub.Path, holder.Worktree)
		if holder.Tier == "" || onFarm[runKey{root, holder.Tier}] {
			continue
		}
		inFlight = append(inFlight, gateRow{
			Name: filepath.Base(root), Tier: holder.Tier, Host: localHost,
			State: gateRunning, InFlight: true, Start: holder.Started,
			Progress: runProgress(now.Sub(holder.Started), history.Expected(localHost, farmHost, holder.Tier, holder.GateKey)),
		})
	}
	for _, waiter := range gate.waiters {
		name := "pid " + strconv.Itoa(waiter.PID)
		if waiter.Worktree != "" {
			root, _ := worktreeRoot(hub.Path, waiter.Worktree)
			if onFarm[runKey{root, waiter.Tier}] {
				continue
			}
			name = filepath.Base(root)
		}
		if waiter.Tier == "" {
			continue
		}
		inFlight = append(inFlight, gateRow{
			Name: name, Tier: waiter.Tier, Host: localHost,
			State: gateWaiting, InFlight: true, Start: waiter.Started, Progress: waitProgress(now.Sub(waiter.Started)),
		})
	}
	slices.SortStableFunc(inFlight, func(a, b gateRow) int { return a.Start.Compare(b.Start) })
	return inFlight
}

// worktreeRoot returns the root of the worktree of hubPath that path lies in, and whether it lies in one.
// path may be a directory inside its worktree, such as the anchored one;
// the root is the first directory below the hub.
// A path outside the hub is returned as it is.
func worktreeRoot(hubPath, path string) (string, bool) {
	rel, err := filepath.Rel(hubPath, path)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return path, false
	}
	first, _, _ := strings.Cut(filepath.ToSlash(rel), "/")
	return filepath.Join(hubPath, first), true
}

// runProgress returns the progress of a running tier run elapsed into it, against its expected time.
// A run past its expected time shows a full bar with its overrun;
// one with no expected time shows its elapsed time alone.
// A negative elapsed time reads as none, since the farm's clock stamps a farm run's start and may be ahead of this one.
func runProgress(elapsed, expected time.Duration) progress {
	elapsed = max(elapsed, 0)
	if expected <= 0 {
		return progress{Text: formatSpan(elapsed)}
	}
	if elapsed > expected {
		return progress{Text: formatSpan(elapsed) + " / " + formatSpan(expected) + ", " + formatSpan(elapsed-expected) + " over",
			Bar: true, Fill: 100, Over: true}
	}
	return progress{Text: formatSpan(elapsed) + " / " + formatSpan(expected), Bar: true, Fill: int(100 * elapsed / expected)}
}

// waitProgress returns the progress of a tier run waiting since waited ago: its wait alone.
// A negative wait reads as none.
func waitProgress(waited time.Duration) progress {
	return progress{Text: "waiting " + formatSpan(max(waited, 0))}
}
