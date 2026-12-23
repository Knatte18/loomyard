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

// reading reads, as the scenario's step, the liveness one server-wide pane listing reports and reed's strand table.
func reading(session *tmuxrec.Session, step string) tmuxrec.Reading {
	got := tmuxrec.Reading{Step: step}
	listed, err := listedStrands(session)
	if err != nil {
		got.Err = err.Error()
		return got
	}
	got.Listed = listed
	status, err := session.Reed.Status()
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
func listedStrands(session *tmuxrec.Session) ([]tmuxrec.ListedStrand, error) {
	st, err := reedengine.LoadState(session.StateDir)
	if err != nil {
		return nil, err
	}
	listing, err := session.Reed.ListServerPanes()
	if err != nil {
		return nil, err
	}
	var listed []tmuxrec.ListedStrand
	for _, strand := range listing.SessionStrands(session.Reed.SessionName(), st) {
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
	run             func(t *testing.T, session *tmuxrec.Session) []tmuxrec.Reading
}

// sessionStartupTimeoutS gives a session's provider time to come up.
const sessionStartupTimeoutS = 30

// scenarios are the package's recorded scenarios, by recording name.
// Each reads the strand table before any session starts.
var scenarios = map[string]scenario{
	// A session starts, is stopped, starts again resuming its provider session, and is stopped again.
	"session-start-stop": {startupTimeoutS: sessionStartupTimeoutS, run: func(t *testing.T, session *tmuxrec.Session) []tmuxrec.Reading {
		runner := session.Runner
		readings := []tmuxrec.Reading{reading(session, "before")}
		first, err := runner.StartSession(tmuxrec.SessionSpec(""))
		if err != nil {
			t.Fatalf("StartSession() error = %v", err)
		}
		readings = append(readings, reading(session, "started"))
		if err := runner.StopStrand(first.StrandGUID); err != nil {
			t.Fatalf("StopStrand(%q) error = %v", first.StrandGUID, err)
		}
		readings = append(readings, reading(session, "stopped"))
		second, err := runner.StartSession(tmuxrec.SessionSpec(first.SessionID))
		if err != nil {
			t.Fatalf("StartSession() of the resume error = %v", err)
		}
		readings = append(readings, reading(session, "resumed"))
		if err := runner.StopStrand(second.StrandGUID); err != nil {
			t.Fatalf("StopStrand(%q) error = %v", second.StrandGUID, err)
		}
		return append(readings, reading(session, "stopped again"))
	}},
	// A session starts under a runner that gives its provider no time, and the provider is never up.
	"session-not-started": {startupTimeoutS: 0, run: func(t *testing.T, session *tmuxrec.Session) []tmuxrec.Reading {
		session.Engine.StartupFn = func(string) shuttleengine.StartupState { return shuttleengine.StartupPending }
		readings := []tmuxrec.Reading{reading(session, "before")}
		_, err := session.Runner.StartSession(tmuxrec.SessionSpec(""))
		if !errors.Is(err, shuttleengine.ErrNotStarted) {
			t.Fatalf("StartSession() error = %v; want one wrapping ErrNotStarted", err)
		}
		readings = append(readings, tmuxrec.Reading{Step: "start", Err: notStarted})
		return append(readings, reading(session, "after"))
	}},
	// A session starts, a text is pasted into its pane and submitted, and the strand is stopped.
	"session-paste": {startupTimeoutS: sessionStartupTimeoutS, run: func(t *testing.T, session *tmuxrec.Session) []tmuxrec.Reading {
		runner := session.Runner
		readings := []tmuxrec.Reading{reading(session, "before")}
		started, err := runner.StartSession(tmuxrec.SessionSpec(""))
		if err != nil {
			t.Fatalf("StartSession() error = %v", err)
		}
		readings = append(readings, reading(session, "started"))
		if err := session.Reed.PasteSubmit(started.StrandGUID, pastedText, true); err != nil {
			t.Fatalf("PasteSubmit(%q) error = %v", started.StrandGUID, err)
		}
		readings = append(readings, reading(session, "pasted"))
		if err := runner.StopStrand(started.StrandGUID); err != nil {
			t.Fatalf("StopStrand(%q) error = %v", started.StrandGUID, err)
		}
		return append(readings, reading(session, "stopped"))
	}},
}
