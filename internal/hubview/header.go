// header.go serves the header of a hub's pages and runs its auto switches, of the hub's prime and of each local beam.
// Beside the board writes, theirs is the one write the view makes in process.

package hubview

import (
	"embed"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// autonomyAction names the autonomy write: its flight's action, and the key within a hub of the prime's.
const autonomyAction = "autonomy"

// AutonomyInherit is the setting that takes a beam's own auto away, so the beam follows the places above it.
const AutonomyInherit = "inherit"

// accountWarnPercent is the used share past which an account window's bar warns.
const accountWarnPercent = 80

//go:embed templates/header.html
var headerFiles embed.FS

var headerTemplate = parsedOnce(headerFiles, "templates/header.html")

// HeaderFacts is what a hub's header shows of the hub's prime and its local beams.
type HeaderFacts struct {
	// Daemons holds the prime, first, and each local beam that runs a dobby and an orch of its own.
	Daemons []Daemon
	// Beams is the number of local beams.
	Beams int
	// Accounts holds one entry for each window of each account that has a reading.
	Accounts []AccountWindow
	// AccountsKept reports that an engine keeps accounts.
	AccountsKept bool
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

// Daemon is one worktree with a dobby and an orch: whether they run, and the level the worktree stands at.
type Daemon struct {
	// Name is the beam's slug, or the label of the prime.
	Name string
	// Slug is the beam's slug, empty for the prime.
	Slug      string
	DobbyLive bool
	OrchLive  bool
	WorktreeLevel
}

// WorktreeLevel is the level of one worktree with an orch, and the auto and away the level follows from.
type WorktreeLevel struct {
	// Level is empty when the auto or away it depends on did not read.
	Level stopclass.BeamLevel
	// Auto is empty when it did not read.
	Auto stopclass.Level
	// AutoInherited reports that Auto comes from AutoFrom, a place above this one:
	// the nearest that sets it, or the prime when none does.
	AutoInherited bool
	AutoFrom      string
	// Away reports that the operator is away from the worktree's orch.
	Away          bool
	AwayInherited bool
	// AwayCause is why Away does not read, and empty when it reads.
	AwayCause string
}

// worktreeLine is one worktree as the header shows it.
type worktreeLine struct {
	Daemon
	Write autonomyStatus
}

// autonomyKey returns the key within a hub of the auto switch of the beam worktree, or of the prime when it is empty.
func autonomyKey(worktree string) string {
	if worktree == "" {
		return autonomyAction
	}
	return autonomyAction + "/" + worktree
}

// autonomyStatus is what an auto switch shows of its latest write.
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
	// Cause is why the facts of the prime and its beams cannot be read, and empty when they read.
	Cause     string
	Facts     HeaderFacts
	Worktrees []worktreeLine
	Accounts  []accountBar
	// Autos are the values of auto that every switch offers, and Inherit the one a beam's switch offers beside them.
	Autos       []stopclass.Level
	Inherit     string
	AutonomyURL string
	// Dev marks the page as a dev-mode server's.
	Dev bool
}

// serveHeader answers the header of a hub's pages, read as the hub's records stand now.
// Facts of the prime and its beams that do not read show their cause,
// and the rest of the header still shows.
func (s *Server) serveHeader(w http.ResponseWriter, r *http.Request) {
	hub, _, ok := s.lookupHub(w, r)
	if !ok {
		return
	}
	page := headerPage{
		Block:       readHubBlock(hub),
		Autos:       stopclass.Levels(),
		Inherit:     AutonomyInherit,
		AutonomyURL: hubURL(hub.Shortname) + "/" + autonomyAction,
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
	for _, daemon := range facts.Daemons {
		line, key := worktreeLine{Daemon: daemon}, autonomyKey(daemon.Slug)
		if write, found := s.flight(hub.Shortname + "/" + key); found {
			line.Write = autonomyStatus{actionStatus: statusOf(write, now, hub.Shortname, key), PID: write.pid}
		}
		page.Worktrees = append(page.Worktrees, line)
	}
	markup, err := PanelRequest{dev: s.dev}.template("header.html", headerTemplate())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeFragment(w, http.StatusOK, markup, "header.html", page)
}

// checkAutonomy refuses a setting the auto switch of worktree does not offer, and a worktree that has no switch.
// An empty worktree is the prime.
func checkAutonomy(hub Hub, worktree, setting string) error {
	settings := []string{}
	for _, level := range stopclass.Levels() {
		settings = append(settings, string(level))
	}
	if worktree != "" {
		settings = append(settings, AutonomyInherit)
		facts, err := hub.ReadHeader()
		if err != nil {
			return fmt.Errorf("the beams of this hub cannot be read: %w", err)
		}
		if !slices.ContainsFunc(facts.Daemons, func(daemon Daemon) bool { return daemon.Slug == worktree }) {
			return fmt.Errorf("no local beam %q runs an orch of its own; refresh the page for the ones that do", worktree)
		}
	}
	if !slices.Contains(settings, setting) {
		return fmt.Errorf("the auto switch has no value %q; pick one of %s", setting, strings.Join(settings, ", "))
	}
	return nil
}

// serveAutonomy writes the posted auto of the hub's prime, or of the local beam the form names.
// It waits on the write at most the action wait, and then answers that the write still runs.
func (s *Server) serveAutonomy(w http.ResponseWriter, r *http.Request) {
	hub, _, ok := s.lookupHub(w, r)
	if !ok {
		return
	}
	answer := func(status int, line autonomyStatus) {
		writeFragment(w, status, headerTemplate(), "autonomy-status", line)
	}
	worktree, setting := r.PostFormValue("worktree"), r.PostFormValue("level")
	if err := checkAutonomy(hub, worktree, setting); err != nil {
		answer(http.StatusUnprocessableEntity, autonomyStatus{actionStatus: actionStatus{Refusal: err.Error()}})
		return
	}
	write, err := s.writeAutonomy(hub, worktree, setting)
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
		actionStatus: statusOf(current, s.cfg.Now(), hub.Shortname, autonomyKey(worktree)), PID: current.pid,
	})
}

// writeAutonomy starts the write of setting as the auto of the beam worktree, or of the prime when it is empty.
// It returns the write's flight without waiting for the write to end.
// The write is in flight until its child ended, so no exit of the server runs ahead of it.
func (s *Server) writeAutonomy(hub Hub, worktree, setting string) (*flight, error) {
	key := hub.Shortname + "/" + autonomyKey(worktree)
	subject := hub.Shortname
	if worktree != "" {
		subject = worktree + " in " + hub.Shortname
	}
	write := &flight{action: autonomyAction, ended: make(chan struct{})}
	end, err := s.life.begin(key, func() string {
		s.mu.Lock()
		defer s.mu.Unlock()
		if write.pid == 0 {
			return "the autonomy write of " + subject
		}
		return fmt.Sprintf("the autonomy write of %s (pid %d)", subject, write.pid)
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
		if err := hub.SetAutonomy(worktree, setting, childEnv(os.Environ()), started); err != nil {
			refusal = err.Error()
		}
		s.finish(write, refusal)
		end()
		close(write.ended)
	}()
	return write, nil
}
