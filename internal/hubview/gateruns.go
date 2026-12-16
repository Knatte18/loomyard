// gateruns.go implements the panel that lists the tier runs of the page's hub:
// those waiting for or holding a slot here or on the farm, and the latest that ended, with their progress.

package hubview

import (
	"cmp"
	"embed"
	"errors"
	"html/template"
	"io"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/farmlisten"
	"github.com/Knatte18/loomyard/internal/farmserve"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/machinename"
)

const (
	gateRunsPanelName = "gate-runs"
	// gateStatusParam is the page's query parameter that holds the panel's status filter.
	gateStatusParam = "gate-status"
	// gateRunsWindow is how long after its end a tier run stays listed.
	gateRunsWindow = 2 * time.Hour
	// gateEndedCap is how many ended tier runs the panel lists at most.
	gateEndedCap = 10
)

// The states of a tier run in flight, and the status filter of the runs that ended; an ended run shows its outcome.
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

var gateRunsTemplate = template.Must(template.ParseFS(gateRunsFiles, "templates/gateruns.html"))

// farmQueue is the farm's queue as a hub's listener last mirrored it, with the farm machine the listener connects to.
type farmQueue struct {
	Host string
	// Slots is the slots this hub's peer can take now.
	Slots   int
	Running []farmEntry
	Waiting []farmEntry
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
	farm    *farmQueue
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
	localHost, err := machinename.Name()
	if err != nil {
		causes = append(causes, "this machine's name cannot be read: "+err.Error())
	}
	compact := request.Size.Height <= 2
	status := request.Query.Get(gateStatusParam)
	var rows []gateRow
	for _, row := range gateRows(gate, localHost, request.Now) {
		if compact && !row.InFlight {
			continue
		}
		if !compact && !gateRowMatches(row, status) {
			continue
		}
		rows = append(rows, row)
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
	markup, err := request.template("gateruns.html", gateRunsTemplate)
	if err != nil {
		return err
	}
	return markup.Execute(w, struct {
		Compact  bool
		Filters  []hubsFilterLink
		Rows     []gateRow
		PeerRows []gateRow
		Causes   []string
	}{
		Compact:  compact,
		Filters:  gateFilters(request),
		Rows:     rows,
		PeerRows: peerRows,
		Causes:   causes,
	})
}

// peerGateRows returns the rows at now of runs, which this machine, localHost, runs for its peers.
// A row is named by the sending machine and hub, and the rows of one machine and hub stand together, by their start.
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

// gateFilters returns the panel's filter links, one per status.
func gateFilters(request PanelRequest) []hubsFilterLink {
	filters := []hubsFilterLink{{Label: "All runs", URL: filterURL(request, map[string]string{gateStatusParam: ""})}}
	for _, status := range []string{gateWaiting, gateRunning, gateEnded} {
		filters = append(filters, hubsFilterLink{Label: status, URL: filterURL(request, map[string]string{gateStatusParam: status})})
	}
	return filters
}

// gateRowMatches reports whether row passes the status filter, empty for none.
func gateRowMatches(row gateRow, status string) bool {
	switch status {
	case "":
		return true
	case gateEnded:
		return !row.InFlight
	default:
		return row.InFlight && row.State == status
	}
}

// readHubGate reads the gate of hub: its pool's held slots and queue tickets,
// and its listener's queue report and its tier-run records.
// A read that fails leaves its part empty and joins its error to the one returned, so the other parts still show.
func readHubGate(hub Hub) (hubGate, error) {
	gate := hubGate{hub: hub}
	gateDir := gateslot.Dir(fabriclayout.BoltDir(hub.Path))
	pool := &gateslot.Pool{Dir: gateDir}
	var holdersErr, waitersErr, recordsErr, farmErr error
	gate.holders, holdersErr = pool.Holders()
	gate.waiters, waitersErr = pool.Waiters()
	gate.records, recordsErr = gateslot.ReadRunRecords(gateslot.RunLogDir(gateDir))
	gate.farm, farmErr = readFarmQueue(hub)
	return gate, errors.Join(holdersErr, waitersErr, recordsErr, farmErr)
}

// readFarmQueue returns the farm's queue as hub's farm listener last mirrored it, nil while the listener does not run.
// The panel shows the first peer's farm: the record's queue and farms are that peer's.
// A further peer's lie under its others.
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
	queue := &farmQueue{Slots: record.Queue.Slots}
	if len(record.Farms) > 0 {
		queue.Host = record.Farms[0].Machine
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

// gateRows returns the rows of gate at now: the runs in flight by their start, then the runs that ended.
// The ended runs are at most gateEndedCap of those that ended within gateRunsWindow.
// Failed and blocked runs come first, and newest first within each.
// A local holder or waiter of the same worktree root and tier as one of the farm's shows once, as the farm's.
// A run moving between the two shows in both until the request it leaves is cancelled.
// A farm entry whose worktree is not the hub's belongs to another hub, which lists it itself.
// localHost is this machine's name, which a local run and a record that names no host ran on.
func gateRows(gate hubGate, localHost string, now time.Time) []gateRow {
	var inFlight, ended []gateRow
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
	for _, record := range gate.records {
		if record.Carried || record.Build || record.End.Before(now.Add(-gateRunsWindow)) {
			continue
		}
		name := record.Slug
		if name == "" {
			root, _ := worktreeRoot(hub.Path, record.Worktree)
			name = filepath.Base(root)
		}
		outcome := record.Outcome
		if record.BlockedBy != "" {
			outcome = gateBlocked
		}
		ended = append(ended, gateRow{
			Name: name, Tier: record.TierKey(), Host: record.HostOr(localHost),
			State: outcome, Start: record.Start,
			Progress: progress{Text: formatSpan(time.Duration(record.WallSec * float64(time.Second)))},
		})
	}
	slices.SortStableFunc(inFlight, func(a, b gateRow) int { return a.Start.Compare(b.Start) })
	slices.SortStableFunc(ended, func(a, b gateRow) int {
		if order := cmp.Compare(endedRank(a), endedRank(b)); order != 0 {
			return order
		}
		return cmp.Compare(b.Start.UnixNano(), a.Start.UnixNano())
	})
	return append(inFlight, ended[:min(len(ended), gateEndedCap)]...)
}

// endedRank returns the place of an ended run's outcome in the panel's order: a failed or blocked run before any other.
func endedRank(row gateRow) int {
	if row.State == gateFailed || row.State == gateBlocked {
		return 0
	}
	return 1
}

// worktreeRoot returns the root of the worktree of hubPath that path lies in, and whether it lies in one.
// A holder may name the anchored directory inside its worktree, so the root is the first directory below the hub.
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
// A run past its expected time shows a full bar with its overrun; one with no expected time shows its elapsed time alone.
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
