// farm.go implements the panel of the page hub's farm.
// The panel shows the farm's listener, the farm machines paired with it and its queue.
// Its switches throttle a machine, turn the farm on or off and pick where tier runs go.

package hubview

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/farmlisten"
	"github.com/Knatte18/loomyard/internal/lymdirs"
)

const farmPanelName = "farm"

// throttleDurations are how long the panel's throttle switch can hold a farm machine.
var throttleDurations = []time.Duration{time.Hour, 2 * time.Hour, 4 * time.Hour, 8 * time.Hour}

//go:embed templates/farm.html templates/inbox.html
var farmFiles embed.FS

var farmTemplate = template.Must(template.ParseFS(farmFiles, "templates/farm.html", "templates/inbox.html"))

// FarmFacts is what a hub's farm panel shows of the hub's settings and paired farm machines.
// The zero FarmFacts is that of a hub no farm machine is paired with.
type FarmFacts struct {
	// Enabled reports that the hub sends tier runs to a farm.
	Enabled bool
	// GateHost is the prime's own setting of where tier runs go.
	GateHost string
	// Overrides maps each beam and task whose own setting of where tier runs go overrides the prime's to its value.
	Overrides map[string]string
	// OverridesCause is why Overrides cannot be read, and empty when they read.
	OverridesCause string
	// Machines holds the farm machines paired with the hub, by name.
	Machines []FarmMachineRow
}

// FarmMachineRow is one farm machine paired with a hub.
type FarmMachineRow struct {
	// Name is the farm machine's host and SSH port, joined by a dash.
	Name string
	// ThrottledUntil is when the machine's throttle ends, zero while none holds.
	ThrottledUntil time.Time
	// Cause is why the machine's throttle record does not read, and empty when it reads.
	Cause string
}

// farmPanel shows the farm of the page's hub.
type farmPanel struct{}

// farmMachineView is one farm machine as the panel shows it.
type farmMachineView struct {
	Name     string
	Until    string
	Cause    string
	Throttle actionStatus
	// Connected reports that the listener's farm is this machine.
	Connected bool
	Slots     int
	Holders   []string
}

// farmPage is what the farm panel's template renders.
type farmPage struct {
	Compact bool
	// Cause is why the farm's facts cannot be read, and empty when they read.
	Cause    string
	Unpaired bool
	// PairUser is the user a pairing's SSH destination logs in as.
	PairUser string
	Up       bool
	// Down is why the farm takes no run, shown while the farm is on.
	Down      string
	Enabled   bool
	Farm      actionStatus
	GateHost  string
	Placement actionStatus
	// Placements are the values the picker offers, and PickCurrent reports that GateHost is one of them.
	Placements     []string
	PickCurrent    bool
	Overrides      map[string]string
	OverridesCause string
	Machines       []farmMachineView
	Durations      []string
	// Elsewhere names a connected farm that is none of the rows, with its slots and holders in ElsewhereHolders.
	Elsewhere        string
	ElsewhereSlots   int
	ElsewhereHolders []string
	Queue            []string
	ActionURL        string
}

// Smallest implements Panel.
func (farmPanel) Smallest() Size {
	return Size{Width: 4, Height: 2}
}

// Render implements Panel.
// A tile of two rows shows the farm's state, the farm switch and one line per machine.
func (farmPanel) Render(w io.Writer, request PanelRequest) error {
	page := farmPage{
		Compact:   request.Size.Height <= 2,
		PairUser:  lymdirs.FarmUserName,
		ActionURL: hubURL(request.Hub.Shortname) + "/a",
	}
	markup, err := request.template("farm.html", farmTemplate)
	if err != nil {
		return err
	}
	var facts FarmFacts
	if request.Hub.ReadFarm != nil {
		if facts, err = request.Hub.ReadFarm(); err != nil {
			page.Cause = "the farm of this hub cannot be read: " + strings.ReplaceAll(err.Error(), "\n", " ")
			return markup.Execute(w, page)
		}
	}
	if len(facts.Machines) == 0 {
		page.Unpaired = true
		return markup.Execute(w, page)
	}

	down, queue, err := readFarmState(request.Hub)
	if err != nil {
		page.Cause = "the farm's listener cannot be read: " + strings.ReplaceAll(err.Error(), "\n", " ")
	}
	page.Up = err == nil && down == ""
	page.Enabled, page.GateHost = facts.Enabled, facts.GateHost
	page.Overrides, page.OverridesCause = facts.Overrides, facts.OverridesCause
	if facts.Enabled {
		page.Down = down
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
	for _, machine := range facts.Machines {
		view := farmMachineView{Name: machine.Name, Cause: machine.Cause, Throttle: switchStatus(request, throttleKey(machine.Name))}
		if !machine.ThrottledUntil.IsZero() {
			view.Until = machine.ThrottledUntil.Local().Format("Mon 15:04")
		}
		page.Machines = append(page.Machines, view)
	}
	if queue != nil {
		var holders []string
		for _, entry := range queue.Running {
			holders = append(holders, farmEntryLine(request.Hub.Path, entry, request.Now))
		}
		if at := connectedRow(facts.Machines, queue.Host); at >= 0 {
			page.Machines[at].Connected, page.Machines[at].Slots, page.Machines[at].Holders = true, queue.Slots, holders
		} else {
			page.Elsewhere, page.ElsewhereSlots, page.ElsewhereHolders = queue.Host, queue.Slots, holders
		}
		for _, entry := range queue.Waiting {
			page.Queue = append(page.Queue, farmEntryLine(request.Hub.Path, entry, request.Now))
		}
	}
	return markup.Execute(w, page)
}

// readFarmState returns why hub's farm takes no run, empty while it takes runs, and its queue.
// The queue is nil while the listener does not run or holds no queue report.
func readFarmState(hub Hub) (down string, queue *farmQueue, err error) {
	paths := farmlisten.NewPaths(fabriclayout.HubScratchDir(hub.Path))
	live, err := farmlisten.Held(paths)
	if err != nil {
		return "", nil, err
	}
	// The record of a listener that is gone still names why its bind failed.
	record, _, err := farmlisten.ReadState(paths)
	if err != nil {
		return "", nil, err
	}
	queue, err = readFarmQueue(hub)
	return record.DownReason(live), queue, err
}

// connectedRow returns the index of the machine of machines that the connected farm named host is, or -1.
// A hub with one paired machine connects to that one, and any other farm is matched by its host name.
func connectedRow(machines []FarmMachineRow, host string) int {
	if len(machines) == 1 {
		return 0
	}
	return slices.IndexFunc(machines, func(machine FarmMachineRow) bool {
		at := strings.LastIndex(machine.Name, "-")
		return at >= 0 && strings.EqualFold(machine.Name[:at], host)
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
