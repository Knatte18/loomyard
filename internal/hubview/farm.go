// farm.go implements the panel of the page hub's farm.
// It shows the farm's state and queue, this machine's peers, and its farm machines with whether each is paired with the hub.
// Its switches throttle a machine, turn the farm on or off and pick where tier runs go.

package hubview

import (
	"embed"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/lymnet/farmlisten"
)

const farmPanelName = "farm"

// The states shown of a hub's farm.
const (
	farmUp = "up"
	// farmIdle is a farm whose listener does not run, which starts on the hub's next gate call.
	farmIdle = "idle"
	// farmDown is a farm whose listener runs and takes no run, or whose last listener failed to bind.
	farmDown = "down"
)

// throttleDurations are how long the panel's throttle switch can hold a farm machine.
var throttleDurations = []time.Duration{time.Hour, 2 * time.Hour, 4 * time.Hour, 8 * time.Hour}

//go:embed templates/farm.html templates/inbox.html
var farmFiles embed.FS

var farmTemplate = parsedOnce(farmFiles, "templates/farm.html", "templates/inbox.html")

// FarmFacts is what a hub's farm panel shows of the hub's settings and of this machine's farm machines.
// The zero FarmFacts is that of a machine with no peer that no farm machine is paired with.
type FarmFacts struct {
	// Enabled reports that the hub sends tier runs to a farm.
	Enabled bool
	// Storage is where the hub asks a farm to keep its files, its disk or its RAM.
	Storage string
	// GateHost is the prime's own setting of where tier runs go.
	GateHost string
	// Overrides maps each beam and task whose own setting of where tier runs go overrides the prime's to its value.
	Overrides map[string]string
	// OverridesCause is why Overrides cannot be read, and empty when they read.
	OverridesCause string
	// Machines holds every farm machine paired with this machine, by name.
	Machines []FarmMachineRow
	// Peers holds every peer this machine is linked with, in the order of the peer record.
	Peers []FarmPeerRow
	// Slots is this machine's pool of run slots, which every peer's runs share, 0 while it has no peer.
	Slots int
	// PeersCause is why the peer record does not read, and empty when it reads.
	PeersCause string
	// LinksCause is why the state of the peers' links does not read, and empty when it reads.
	LinksCause string
}

// FarmPeerRow is one peer of this machine, as every hub's farm panel lists it.
type FarmPeerRow struct {
	// Name is the peer's machine name.
	Name string
	// Link says whether the peer is linked now, directly or through which machine.
	Link string
	// Linked reports that a link to the peer is open.
	Linked bool
	// LinkCause is why no link to the peer is open, empty when one is or no cause is known.
	LinkCause string
	// Mail reports that the open link carries mail between the orchs of the two machines.
	Mail bool
	// Serves says how the peer farms for this machine, or that it does not.
	Serves string
	// RunsHere reports that this machine farms for the peer.
	RunsHere bool
	// SendsHere reports that the peer may send tier runs to this machine, which farms for it.
	SendsHere bool
}

// FarmMachineRow is one farm machine paired with this machine, as a hub's farm panel lists it.
type FarmMachineRow struct {
	// Name is the farm machine's machine name.
	Name string
	// SSHAddress is the host and port of the machine's SSH destination, empty when its record names none.
	SSHAddress string
	// Paired reports that the machine is paired with the hub.
	Paired bool
	// RecordCause is why the machine's record does not read, and empty when it reads.
	RecordCause string
	// ThrottledUntil is when the machine's throttle ends, zero while none holds.
	ThrottledUntil time.Time
	// Cause is why the machine's throttle record does not read, and empty when it reads.
	Cause string
}

// farmPanel shows the farm of the page's hub.
type farmPanel struct{}

// farmMachineView is one farm machine as the panel shows it.
type farmMachineView struct {
	Name string
	// Paired reports that the machine is paired with the hub,
	// and SSHAddress names it where it is not.
	Paired     bool
	SSHAddress string
	Until      string
	Cause      string
	Throttle   actionStatus
	// Connected reports that the listener's farm is this machine.
	Connected bool
	Slots     int
	Holders   []string
	// Resources names the connected machine's threads, disk root and RAM root, as far as the farm reports them.
	Resources string
}

// farmPage is what the farm panel's template renders.
type farmPage struct {
	Compact bool
	// Cause is why the farm's facts cannot be read, and empty when they read.
	Cause string
	// Unpaired reports that no farm machine is paired with this machine, and HubPaired that one is paired with the hub.
	Unpaired  bool
	HubPaired bool
	// State is the farm's state: up, idle or down.
	State string
	// Idle and Down, why the farm takes no run, are shown while the farm is on.
	Idle      bool
	Down      string
	Enabled   bool
	Farm      actionStatus
	Storage   string
	GateHost  string
	Placement actionStatus
	// Placements are the values the picker offers,
	// and PickCurrent reports that GateHost is one of them.
	Placements     []string
	PickCurrent    bool
	Overrides      map[string]string
	OverridesCause string
	Machines       []farmMachineView
	Durations      []string
	// Elsewhere names a connected farm that is none of the rows, and the Elsewhere fields say of it what a row says.
	Elsewhere          string
	ElsewhereSlots     int
	ElsewhereHolders   []string
	ElsewhereResources string
	Queue              []string
	Peers              []FarmPeerRow
	// PeerSlots is this machine's pool of run slots, 0 while it has no peer.
	PeerSlots  int
	PeersCause string
	LinksCause string
	ActionURL  string
}

// Smallest implements Panel.
func (farmPanel) Smallest() Size {
	return Size{Width: 4, Height: 2}
}

// Render implements Panel.
// A tile of two rows shows the farm's state, the farm switch, one line per machine and one line per peer.
// A hub no farm machine is paired with shows its machines alone, each naming how it becomes paired with the hub.
// Below them every hub shows this machine's peers.
func (farmPanel) Render(w io.Writer, request PanelRequest) error {
	page := farmPage{
		Compact:   request.Size.Height <= 2,
		ActionURL: hubURL(request.Hub.Shortname) + "/a",
	}
	markup, err := request.template("farm.html", farmTemplate())
	if err != nil {
		return err
	}
	var facts FarmFacts
	if request.Hub.ReadFarm != nil {
		if facts, err = request.Hub.ReadFarm(); err != nil {
			page.Peers, page.PeerSlots = facts.Peers, facts.Slots
			page.PeersCause, page.LinksCause = facts.PeersCause, facts.LinksCause
			page.Cause = "the farm of this hub cannot be read: " + strings.ReplaceAll(err.Error(), "\n", " ")
			return markup.Execute(w, page)
		}
	}
	page.Peers, page.PeerSlots = facts.Peers, facts.Slots
	page.PeersCause, page.LinksCause = facts.PeersCause, facts.LinksCause
	if len(facts.Machines) == 0 {
		page.Unpaired = true
		return markup.Execute(w, page)
	}
	for _, machine := range facts.Machines {
		view := farmMachineView{Name: machine.Name, Paired: machine.Paired, SSHAddress: machine.SSHAddress, Cause: machine.Cause}
		if machine.RecordCause != "" {
			view.Cause = "its record cannot be read: " + machine.RecordCause
		}
		if machine.Paired {
			page.HubPaired = true
			view.Throttle = switchStatus(request, throttleKey(machine.Name))
			if !machine.ThrottledUntil.IsZero() {
				view.Until = machine.ThrottledUntil.Local().Format("Mon 15:04")
			}
		}
		page.Machines = append(page.Machines, view)
	}
	if !page.HubPaired {
		return markup.Execute(w, page)
	}

	state, down, queue, err := readFarmState(request.Hub)
	if err != nil {
		page.Cause = "the farm's listener cannot be read: " + strings.ReplaceAll(err.Error(), "\n", " ")
		state = farmDown
	}
	page.State = state
	page.Enabled, page.Storage, page.GateHost = facts.Enabled, facts.Storage, facts.GateHost
	page.Overrides, page.OverridesCause = facts.Overrides, facts.OverridesCause
	if facts.Enabled {
		page.Idle, page.Down = state == farmIdle, down
	}
	page.Placements = []string{beamsetting.GateHostAuto, beamsetting.GateHostFarmFirst}
	page.PickCurrent = slices.Contains(page.Placements, facts.GateHost)
	if page.PickCurrent {
		// The current value leads, so the picker holds no draft until another is picked.
		slices.SortStableFunc(page.Placements, func(a, b string) int {
			switch facts.GateHost {
			case a:
				return -1
			case b:
				return 1
			}
			return 0
		})
	}
	for _, duration := range throttleDurations {
		page.Durations = append(page.Durations, fmt.Sprintf("%dh", int(duration/time.Hour)))
	}
	page.Farm = switchStatus(request, actionFarm)
	page.Placement = switchStatus(request, actionPlacement)
	if queue != nil {
		var holders []string
		for _, entry := range queue.Running {
			holders = append(holders, farmEntryLine(request.Hub.Path, entry, request.Now))
		}
		if at := connectedRow(facts.Machines, queue.Host); at >= 0 {
			page.Machines[at].Connected, page.Machines[at].Slots, page.Machines[at].Holders = true, queue.Slots, holders
			page.Machines[at].Resources = farmResources(*queue)
		} else {
			page.Elsewhere, page.ElsewhereSlots, page.ElsewhereHolders = queue.Host, queue.Slots, holders
			page.ElsewhereResources = farmResources(*queue)
		}
		for _, entry := range queue.Waiting {
			page.Queue = append(page.Queue, farmEntryLine(request.Hub.Path, entry, request.Now))
		}
	}
	return markup.Execute(w, page)
}

// readFarmState returns the state of hub's farm, why it takes no run while it is down, and its queue.
// A farm whose listener does not run, and whose last listener recorded no failed bind, is idle.
// The queue is nil while the listener does not run or holds no queue report.
func readFarmState(hub Hub) (state, down string, queue *farmQueue, err error) {
	paths := farmlisten.NewPaths(fabriclayout.HubScratchDir(hub.Path))
	live, err := farmlisten.Held(paths)
	if err != nil {
		return "", "", nil, err
	}
	// The record of a listener that is gone still names why its bind failed.
	record, _, err := farmlisten.ReadState(paths)
	if err != nil {
		return "", "", nil, err
	}
	if !live && record.BindCause == "" {
		return farmIdle, "", nil, nil
	}
	queue, err = readFarmQueue(hub)
	if down = record.HubDownReason(live); down != "" {
		return farmDown, down, queue, err
	}
	return farmUp, "", queue, err
}

// farmResources returns the line of the threads, the disk root and the RAM root of the farm of queue.
// It leaves out each that the farm does not report.
func farmResources(queue farmQueue) string {
	gigabytes := func(mb int64) string { return fmt.Sprintf("%.1f GB", float64(mb)/1024) }
	var parts []string
	if queue.Threads > 0 {
		parts = append(parts, fmt.Sprintf("%d threads", queue.Threads))
	}
	if disk := queue.DiskRoot; disk != nil {
		parts = append(parts, fmt.Sprintf("disk: holds %s of at most %s, %s of %s free",
			gigabytes(disk.HeldMB), gigabytes(disk.BoundMB), gigabytes(disk.FreeMB), gigabytes(disk.SizeMB)))
	}
	if queue.RAMRootMB > 0 {
		ram := fmt.Sprintf("RAM root: %s of %s free", gigabytes(queue.RAMRootFreeMB), gigabytes(queue.RAMRootMB))
		if queue.RAMRootBoundMB > 0 {
			ram += ", caches at most " + gigabytes(queue.RAMRootBoundMB)
		}
		parts = append(parts, ram)
	}
	return strings.Join(parts, " · ")
}

// connectedRow returns the index of the machine of machines that the connected farm named host is, or -1.
// Only a machine paired with the hub is a candidate,
// and the farm is matched by its machine name.
func connectedRow(machines []FarmMachineRow, host string) int {
	return slices.IndexFunc(machines, func(machine FarmMachineRow) bool {
		return machine.Paired && strings.EqualFold(machine.Name, host)
	})
}

// farmEntryLine returns the line of one run of the farm's queue at now.
// A run of another hub's worktree shows without its name.
func farmEntryLine(hubPath string, entry farmEntry, now time.Time) string {
	line := entry.Tier + " " + formatSpan(max(now.Sub(entry.Since), 0))
	if root, ours := worktreeRoot(hubPath, entry.Worktree); ours {
		return filepath.Base(root) + " " + line
	}
	return line
}

// switchStatus returns what the switch of key shows of its latest action: one that runs or was refused.
func switchStatus(request PanelRequest, key string) actionStatus {
	if request.Flights == nil {
		return actionStatus{}
	}
	run, found := request.Flights(key)
	if !found || (run.done && run.refusal == "") {
		return actionStatus{}
	}
	return statusOf(run, request.Now, request.Hub.Shortname, key)
}
