// header.go serves the header of a hub's pages and runs its autonomy switch, the one write the view makes in process.

package hubview

import (
	"embed"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// autonomyAction names the autonomy write: its flight's action and its key within a hub.
const autonomyAction = "autonomy"

// accountWarnPercent is the used share past which an account window's bar warns.
const accountWarnPercent = 80

//go:embed templates/header.html
var headerFiles embed.FS

var headerTemplate = template.Must(template.ParseFS(headerFiles, "templates/header.html"))

// HeaderFacts is what a hub's header shows of the hub's prime.
type HeaderFacts struct {
	// Daemons holds the dobby and orch of the prime and of each local beam that runs them.
	Daemons []Daemon
	// Beams is the number of local beams.
	Beams int
	// Accounts holds one entry for each window of each account that has a reading.
	Accounts []AccountWindow
	// AccountsKept reports that an engine keeps accounts.
	AccountsKept bool
	// Autonomy is the prime's autonomy level.
	Autonomy stopclass.Level
	// Tenting reports that sessions start inside tenter: the switch is on, on a kernel that enforces tenter.
	Tenting bool
	// TentingShim reports that sessions start outside tenter with the git shim alone:
	// the switch is at shim, on a kernel that enforces tenter.
	TentingShim bool
	// TentingNotApplicable reports that the kernel cannot enforce tenter.
	// Sessions then start outside it whatever the switch says, and the tenting switch shows n/a and offers no write.
	TentingNotApplicable bool
}

// AccountWindow is one usage window of one account.
type AccountWindow struct {
	Account string
	// Window is the window's short label.
	Window string
	// UsedPercent is the share of the window's allowance used.
	UsedPercent float64
	// ResetsAt is when the window resets, zero when that is not known.
	ResetsAt time.Time
	// BlockedUntil is when a usage limit's block of the account ends, zero while none blocks it.
	BlockedUntil time.Time
}

// accountBar is one account window as the header draws it.
type accountBar struct {
	AccountWindow
	// State is the bar's class.
	// It is warn past accountWarnPercent, full at the whole allowance or while the account is blocked, and empty otherwise.
	State string
	// Hint is the bar's tooltip.
	Hint string
}

// accountBars returns the bar of each window of windows at now.
func accountBars(windows []AccountWindow, now time.Time) []accountBar {
	const clock = "Mon 15:04"
	var bars []accountBar
	for _, window := range windows {
		bar := accountBar{AccountWindow: window, Hint: fmt.Sprintf("%.0f%% used", window.UsedPercent)}
		if !window.ResetsAt.IsZero() {
			bar.Hint += ", resets " + window.ResetsAt.Local().Format(clock)
		}
		blocked := window.BlockedUntil.After(now)
		if blocked {
			bar.Hint += ", blocked until " + window.BlockedUntil.Local().Format(clock)
		}
		switch {
		case blocked || window.UsedPercent >= 100:
			bar.State = "full"
		case window.UsedPercent > accountWarnPercent:
			bar.State = "warn"
		}
		bars = append(bars, bar)
	}
	return bars
}

// slotSquares returns one entry for each gate slot of a pool of slots, true for a held one.
// More holders than slots, as a lowered slot count leaves behind, give one entry each.
func slotSquares(slots, held int) []bool {
	squares := make([]bool, max(slots, held))
	for i := range held {
		squares[i] = true
	}
	return squares
}

// Daemon is whether the dobby and the orch of one worktree run.
type Daemon struct {
	// Name is the beam's slug, or the label of the prime.
	Name      string
	DobbyLive bool
	OrchLive  bool
}

// autonomyStatus is what the autonomy switch shows of its latest write.
type autonomyStatus struct {
	actionStatus
	// PID is the process id of the write's child, 0 until the child started.
	PID int
}

// headerPage is what the header's template renders.
type headerPage struct {
	// Block holds the run counts and the inbox count of the hub.
	Block hubBlock
	// Held and Waiting count the hub's gate slots held and the runs waiting for one.
	Held    int
	Waiting int
	// Slots holds one entry for each gate slot, true for a held one.
	Slots []bool
	// FarmState is the farm's state: up, idle or down.
	FarmState string
	GateCause string
	// Cause is why the facts of the prime cannot be read, and empty when they read.
	Cause       string
	Facts       HeaderFacts
	Accounts    []accountBar
	Levels      []stopclass.Level
	Autonomy    autonomyStatus
	Tenting     actionStatus
	AutonomyURL string
	TentingURL  string
	// Dev marks the page as a dev-mode server's.
	Dev bool
}

// serveHeader answers the header of a hub's pages, read as the hub's records stand now.
// Facts of the prime that do not read show their cause, and the rest of the header still shows.
func (s *Server) serveHeader(w http.ResponseWriter, r *http.Request) {
	hub, _, ok := s.lookupHub(w, r)
	if !ok {
		return
	}
	page := headerPage{
		Block:       readHubBlock(hub),
		Levels:      stopclass.Levels(),
		AutonomyURL: hubURL(hub.Shortname) + "/" + autonomyAction,
		TentingURL:  hubURL(hub.Shortname) + "/a/" + actionTenting,
		Dev:         s.dev != nil,
	}
	// Without a Runs layout the counts have no page to link to.
	if !hasRunsLayout(s.dev, hub) {
		for index := range page.Block.Counts {
			page.Block.Counts[index].URL = ""
		}
	}
	gate, gateErr := readHubGate(hub)
	// A config that does not read leaves the slot count zero, so only the held slots show.
	config, configErr := gateslot.LoadConfig(hub.ConfigDirs)
	farmState, _, _, farmErr := readFarmState(hub)
	if farmErr != nil {
		farmState = farmDown
	}
	// readHubGate reports a failed lock probe and a failed queue read already,
	// so the farm state's error joins only when the gate's does not hold it.
	if farmErr != nil && gateErr != nil && strings.Contains(gateErr.Error(), farmErr.Error()) {
		farmErr = nil
	}
	if err := errors.Join(gateErr, configErr, farmErr); err != nil {
		page.GateCause = strings.ReplaceAll(err.Error(), "\n", " ")
	}
	page.Held, page.Waiting, page.FarmState = len(gate.holders), len(gate.waiters), farmState
	page.Slots = slotSquares(config.Slots, page.Held)
	facts, err := hub.ReadHeader()
	if err != nil {
		page.Cause = strings.ReplaceAll(err.Error(), "\n", " ")
	}
	page.Facts = facts
	now := s.cfg.Now()
	page.Accounts = accountBars(page.Facts.Accounts, now)
	if write, found := s.flight(hub.Shortname + "/" + autonomyAction); found {
		page.Autonomy = autonomyStatus{actionStatus: statusOf(write, now, hub.Shortname, autonomyAction), PID: write.pid}
	}
	if run, found := s.flight(hub.Shortname + "/" + actionTenting); found {
		page.Tenting = statusOf(run, now, hub.Shortname, actionTenting)
	}
	markup, err := PanelRequest{dev: s.dev}.template("header.html", headerTemplate)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeFragment(w, http.StatusOK, markup, "header.html", page)
}

// serveAutonomy writes the posted autonomy level of the hub's prime.
// It waits on the write at most the action wait, and then answers that the write still runs.
func (s *Server) serveAutonomy(w http.ResponseWriter, r *http.Request) {
	hub, _, ok := s.lookupHub(w, r)
	if !ok {
		return
	}
	answer := func(status int, line autonomyStatus) {
		writeFragment(w, status, headerTemplate, "autonomy-status", line)
	}
	level := stopclass.Level(r.PostFormValue("level"))
	if !slices.Contains(stopclass.Levels(), level) {
		answer(http.StatusUnprocessableEntity, autonomyStatus{actionStatus: actionStatus{
			Refusal: fmt.Sprintf("there is no autonomy level %q; pick one of the switch's levels", level),
		}})
		return
	}
	write, err := s.writeAutonomy(hub, level)
	if err != nil {
		answer(refusalStatus(err), autonomyStatus{actionStatus: actionStatus{Refusal: err.Error()}})
		return
	}
	select {
	case <-write.ended:
	case <-time.After(s.cfg.ActionWait):
	}
	s.mu.Lock()
	current := *write
	s.mu.Unlock()
	status := http.StatusOK
	if current.done && current.refusal != "" {
		status = http.StatusUnprocessableEntity
	}
	answer(status, autonomyStatus{
		actionStatus: statusOf(current, s.cfg.Now(), hub.Shortname, autonomyAction), PID: current.pid,
	})
}

// writeAutonomy starts the write of level in a goroutine of the server and returns its flight.
// The write is in flight until its child ended, so no exit of the server runs ahead of it.
func (s *Server) writeAutonomy(hub Hub, level stopclass.Level) (*flight, error) {
	key := hub.Shortname + "/" + autonomyAction
	write := &flight{action: autonomyAction, ended: make(chan struct{})}
	end, err := s.life.begin(key, func() string {
		s.mu.Lock()
		defer s.mu.Unlock()
		if write.pid == 0 {
			return "the autonomy write of " + hub.Shortname
		}
		return fmt.Sprintf("the autonomy write of %s (pid %d)", hub.Shortname, write.pid)
	})
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	write.start = s.cfg.Now()
	s.flights[key] = write
	s.mu.Unlock()

	go func() {
		refusal := ""
		started := func(pid int) {
			s.mu.Lock()
			write.pid = pid
			s.mu.Unlock()
			// Called without s.mu, which the action's note takes.
			s.life.noted()
		}
		if err := hub.SetAutonomy(level, childEnv(os.Environ()), started); err != nil {
			refusal = err.Error()
		}
		s.finish(write, refusal)
		end()
		close(write.ended)
	}()
	return write, nil
}
