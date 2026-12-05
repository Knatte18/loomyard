// scenarios_test.go holds the scenarios the package's recordings were made from, and what drives them.

package tmuxrec_test

import (
	"errors"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tmuxrec"
)

// paneEndPolls is how many status reads a scenario makes at most while a pane's process ends.
const paneEndPolls = 50

// world is what a scenario drives: the session, and how a pane's process ends in it.
type world struct {
	session *tmuxrec.Session
	// endProcess ends the process pid, the process of a strand's pane.
	// Over a replay the recording holds the end, so it does nothing.
	endProcess func(pid int)
	// wait spaces two reads while a pane's process ends.
	wait func()
}

// reading reads, as the scenario's step, the liveness one server-wide pane listing reports and reed's strand table.
func reading(w *world, step string) tmuxrec.Reading {
	got := tmuxrec.Reading{Step: step}
	listed, err := listedStrands(w)
	if err != nil {
		got.Err = err.Error()
		return got
	}
	got.Listed = listed
	status, err := w.session.Reed.Status()
	if err != nil {
		got.Err = err.Error()
		return got
	}
	for _, strand := range status.Strands {
		got.Strands = append(got.Strands, tmuxrec.StrandReading{GUID: strand.GUID, Name: strand.Name, Live: strand.Live, Retiring: strand.Retiring})
	}
	return got
}

// listedStrands reads the liveness of the strands of reed's state from one server-wide pane listing.
func listedStrands(w *world) ([]tmuxrec.ListedStrand, error) {
	st, err := reedengine.LoadState(w.session.StateDir)
	if err != nil {
		return nil, err
	}
	listing, err := w.session.Reed.ListServerPanes()
	if err != nil {
		return nil, err
	}
	var listed []tmuxrec.ListedStrand
	for _, strand := range listing.SessionStrands(w.session.Reed.SessionName(), st) {
		listed = append(listed, tmuxrec.ListedStrand{GUID: strand.GUID, Live: strand.Live})
	}
	return listed, nil
}

// checkListingAgrees fails t for each reading whose server listing reads a strand's liveness unlike reed's strand table.
// A reading that failed holds no strand table and is passed over.
func checkListingAgrees(t *testing.T, readings []tmuxrec.Reading) {
	t.Helper()
	for _, reading := range readings {
		if reading.Err != "" {
			continue
		}
		status := map[string]bool{}
		for _, strand := range reading.Strands {
			status[strand.GUID] = strand.Live
		}
		listed := map[string]bool{}
		for _, strand := range reading.Listed {
			listed[strand.GUID] = strand.Live
		}
		if diff := cmp.Diff(status, listed); diff != "" {
			t.Errorf("step %s: the server listing's liveness mismatch (-strand table +listing):\n%s", reading.Step, diff)
		}
	}
}

// notStarted is the error a reading records for a start whose provider never came up.
const notStarted = "the provider did not start"

// pastedText is the text the paste scenario pastes into its pane: two lines, as a mail to an agent can be.
const pastedText = "Read the review comments.\nThen answer each one."

// scenario is one recorded scenario: the runner's startup timeout it runs under, and its steps.
// The steps return what reed read at each.
type scenario struct {
	startupTimeoutS int
	run             func(t *testing.T, w *world) []tmuxrec.Reading
}

// sessionStartupTimeoutS gives a session's provider time to come up.
const sessionStartupTimeoutS = 30

// scenarios are the package's recorded scenarios, by recording name.
// Each reads the strand table before any session starts.
var scenarios = map[string]scenario{
	// A session starts, is stopped, starts again resuming its provider session, and is stopped again.
	"session-start-stop": {startupTimeoutS: sessionStartupTimeoutS, run: func(t *testing.T, w *world) []tmuxrec.Reading {
		runner := w.session.Runner
		readings := []tmuxrec.Reading{reading(w, "before")}
		first, err := runner.StartSession(tmuxrec.SessionSpec(""))
		if err != nil {
			t.Fatalf("StartSession() error = %v", err)
		}
		readings = append(readings, reading(w, "started"))
		if err := runner.StopStrand(first.StrandGUID); err != nil {
			t.Fatalf("StopStrand(%q) error = %v", first.StrandGUID, err)
		}
		readings = append(readings, reading(w, "stopped"))
		second, err := runner.StartSession(tmuxrec.SessionSpec(first.SessionID))
		if err != nil {
			t.Fatalf("StartSession() of the resume error = %v", err)
		}
		readings = append(readings, reading(w, "resumed"))
		if err := runner.StopStrand(second.StrandGUID); err != nil {
			t.Fatalf("StopStrand(%q) error = %v", second.StrandGUID, err)
		}
		return append(readings, reading(w, "stopped again"))
	}},
	// A session starts, its pane's process ends, and the strand is stopped.
	"session-ends": {startupTimeoutS: sessionStartupTimeoutS, run: func(t *testing.T, w *world) []tmuxrec.Reading {
		runner := w.session.Runner
		readings := []tmuxrec.Reading{reading(w, "before")}
		started, err := runner.StartSession(tmuxrec.SessionSpec(""))
		if err != nil {
			t.Fatalf("StartSession() error = %v", err)
		}
		readings = append(readings, reading(w, "started"))
		status, err := w.session.Reed.Status()
		if err != nil || len(status.Strands) != 1 {
			t.Fatalf("Status() = %+v, %v; want the one started strand", status, err)
		}
		w.endProcess(status.Strands[0].PanePID)
		var last tmuxrec.Reading
		ended := false
		for range paneEndPolls {
			last = reading(w, "ended")
			// A reading lists the panes before it reads reed's status, so the process can end between the two.
			// The strand counts as ended only once both have seen the end.
			if len(last.Strands) == 1 && !last.Strands[0].Live && len(last.Listed) == 1 && !last.Listed[0].Live {
				ended = true
				break
			}
			w.wait()
		}
		if !ended {
			t.Fatalf("no reading found the strand dead in both the listing and the status in paneEndPolls = %d reads; last = %+v", paneEndPolls, last)
		}
		readings = append(readings, last)
		if err := runner.StopStrand(started.StrandGUID); err != nil {
			t.Fatalf("StopStrand(%q) error = %v", started.StrandGUID, err)
		}
		return append(readings, reading(w, "stopped"))
	}},
	// A session starts under a runner that gives its provider no time, and the provider is never up.
	"session-not-started": {startupTimeoutS: 0, run: func(t *testing.T, w *world) []tmuxrec.Reading {
		w.session.Engine.StartupFn = func(string) shuttleengine.StartupState { return shuttleengine.StartupPending }
		readings := []tmuxrec.Reading{reading(w, "before")}
		_, err := w.session.Runner.StartSession(tmuxrec.SessionSpec(""))
		if !errors.Is(err, shuttleengine.ErrNotStarted) {
			t.Fatalf("StartSession() error = %v; want one wrapping ErrNotStarted", err)
		}
		readings = append(readings, tmuxrec.Reading{Step: "start", Err: notStarted})
		return append(readings, reading(w, "after"))
	}},
	// A session starts, a text is pasted into its pane and submitted, and the strand is stopped.
	"session-paste": {startupTimeoutS: sessionStartupTimeoutS, run: func(t *testing.T, w *world) []tmuxrec.Reading {
		runner := w.session.Runner
		readings := []tmuxrec.Reading{reading(w, "before")}
		started, err := runner.StartSession(tmuxrec.SessionSpec(""))
		if err != nil {
			t.Fatalf("StartSession() error = %v", err)
		}
		readings = append(readings, reading(w, "started"))
		if err := w.session.Reed.PasteSubmit(started.StrandGUID, pastedText, true); err != nil {
			t.Fatalf("PasteSubmit(%q) error = %v", started.StrandGUID, err)
		}
		readings = append(readings, reading(w, "pasted"))
		if err := runner.StopStrand(started.StrandGUID); err != nil {
			t.Fatalf("StopStrand(%q) error = %v", started.StrandGUID, err)
		}
		return append(readings, reading(w, "stopped"))
	}},
}
