// namerepair_test.go pins the name-repair pass's planning, its namer routing and its failure logging.
// The planning tests are pure, and the failure tests run on a fake tmux and a fake SessionNamer.
// The pass's effect on real panes and the watch loop's waits are pinned in strandflow_integration_test.go.

package reedengine

import (
	"errors"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/reedengine/render"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// fakeNamer is a SessionNamer answering from fixed fields and recording the drift queries it receives.
type fakeNamer struct {
	drift   bool
	idle    bool
	queries [][3]string
	// text is the rename text's prefix, "/rename " when empty.
	text string
	// running is the session each pane runs, by the pid of the pane's first process.
	running map[int]string
}

func (f *fakeNamer) PaneSession(panePID int) (string, bool) {
	sessionID, found := f.running[panePID]
	return sessionID, found
}

func (f *fakeNamer) SessionNameDrift(sessionID, workdir, want string) bool {
	f.queries = append(f.queries, [3]string{sessionID, workdir, want})
	return f.drift
}

func (f *fakeNamer) SessionIdle(string) bool { return f.idle }

func (f *fakeNamer) RenameText(want string) string {
	if f.text == "" {
		return "/rename " + want
	}
	return f.text + want
}

// encodeTitledPanes renders the live panes in list-panes' wire format, title included.
func encodeTitledPanes(live []LivePane) string {
	out := ""
	for _, p := range live {
		dead := "0"
		if p.Dead {
			dead = "1"
		}
		out += strings.Join([]string{p.ID, dead, strconv.Itoa(p.Top), strconv.Itoa(p.Width), strconv.Itoa(p.Height), strconv.Itoa(p.PID), p.Title}, " ") + "\n"
	}
	return out
}

// newRepairTestEngine persists strands, scripts the fake tmux with live, and returns the engine and its fake.
func newRepairTestEngine(t *testing.T, strands []Strand, live []LivePane) (*Engine, *fakeTmux) {
	t.Helper()
	e := newTestEngine(t)
	if err := SaveState(e.stateDir(), &ReedState{Strands: strands}); err != nil {
		t.Fatalf("SaveState: %v", err)
	}
	fake := installFakeTmux(t, e)
	fake.answer("list-panes", encodeTitledPanes(live), nil)
	fake.answerFormat(paneGenerationFormat, "$0|1|1000", nil)
	fake.answer("capture-pane", "idle screen", nil)
	return e, fake
}

// repairStrand returns a strand with the given GUID, name, pane ID and session ID, anchored in its own window.
func repairStrand(guid, name, pane, session string) Strand {
	return Strand{GUID: guid, Name: name, PaneID: pane, SessionID: session, Display: render.Display{Anchor: render.AnchorOwnWindow}}
}

// repairStrandName is the full name of the strand the repair fixtures persist.
const repairStrandName = "tc:s:worker"

func TestPlanSessionNameChecks(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	claude, untagged := &fakeNamer{}, &fakeNamer{}
	both := map[string]SessionNamer{"claude": claude, "": untagged}
	live := []LivePane{{ID: "%1"}, {ID: "%2", Dead: true}}
	tests := []struct {
		name                      string
		provider, paneID, session string
		namers                    map[string]SessionNamer
		// want is the namer of the one expected check, nil when no check is expected.
		want SessionNamer
	}{
		{"TaggedStrandGoesToItsTagsNamer", "claude", "%1", "sess-1", both, claude},
		{"UntaggedStrandGoesToTheEmptyTagsNamer", "", "%1", "sess-1", both, untagged},
		{"NoNamerForTheTag", "codex", "%1", "sess-1", both, nil},
		{"NoNamers", "", "%1", "sess-1", nil, nil},
		{"EmptySessionID", "", "%1", "", both, nil},
		{"DeadPane", "", "%2", "sess-1", both, nil},
		{"AbsentPane", "", "%9", "sess-1", both, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			strand := repairStrand("g1", repairStrandName, tt.paneID, tt.session)
			strand.Provider = tt.provider

			got := planSessionNameChecks([]Strand{strand}, live, tt.namers)

			var want []sessionNameCheck
			if tt.want != nil {
				want = []sessionNameCheck{{Strand: strand, Namer: tt.want}}
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("planSessionNameChecks() = %+v, want %+v", got, want)
			}
			if tt.want != nil && got[0].Namer != tt.want {
				t.Errorf("planSessionNameChecks() namer = %p, want %p", got[0].Namer, tt.want)
			}
		})
	}
}

//testtiming:keep pins which strands get a title repair: a bound live drifted pane only, never a matching, dead, unbound or vanished one; its covering tests run this code without asserting it
func TestPlanTitleRepairs(t *testing.T) {
	tiergate.Require(t, 0)
	strands := []Strand{
		repairStrand("drifted", "tc:s:a", "%1", ""),
		repairStrand("matching", "tc:s:b", "%2", ""),
		repairStrand("dead", "tc:s:c", "%3", ""),
		repairStrand("unbound", "tc:s:d", "", ""),
		repairStrand("gone", "tc:s:e", "%9", ""),
	}
	live := []LivePane{
		{ID: "%1", Title: "claude"},
		{ID: "%2", Title: "tc:s:b"},
		{ID: "%3", Title: "stale", Dead: true},
	}
	got := planTitleRepairs(strands, live)
	want := []titleRepair{{GUID: "drifted", PaneID: "%1", OldTitle: "claude", Name: "tc:s:a"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("planTitleRepairs = %+v, want %+v", got, want)
	}
}

// testRepairNamesSessionName captures the process-global logger at Debug, so it stays serial.
func testRepairNamesSessionName(t *testing.T) {
	tests := []struct {
		name  string
		namer fakeNamer
		// clientsErr is the failure list-clients answers with.
		clientsErr error
		// failedRuns is how many repairs run on one engine before heal.
		failedRuns int
		// fail scripts the fake tmux to fail before the first repair; heal scripts it healthy again before the last.
		fail, heal func(f *fakeTmux)
		// failedRenames is whether each repair run before heal still renames.
		failedRenames bool
		// failMsg is the failure line every run before heal logs, and healMsg the recovery line the repair after heal logs.
		failMsg, healMsg string
		// wantSession is the session whose name is checked, the strand's recorded one when empty.
		wantSession string
	}{
		{
			name:        "ASessionResumedUnderANewIDIsCheckedUnderIt",
			namer:       fakeNamer{drift: true, idle: true, running: map[int]string{4242: "sess-2"}},
			wantSession: "sess-2",
		},
		{
			name:          "UnreadableClientListStillRenames",
			namer:         fakeNamer{drift: true, idle: true},
			clientsErr:    errors.New("list-clients failed"),
			failedRuns:    2,
			failedRenames: true,
			heal:          func(f *fakeTmux) { f.answer("list-clients", "", nil) },
			failMsg:       "operator activity unreadable",
			healMsg:       "operator activity readable again for session name repair",
		},
		{
			name:       "FailedCaptureLogsOncePerEpisode",
			namer:      fakeNamer{drift: true, idle: true},
			failedRuns: 3,
			fail:       func(f *fakeTmux) { f.answer("capture-pane", "", errors.New("capture failed")) },
			heal:       func(f *fakeTmux) { f.answer("capture-pane", "idle screen", nil) },
			failMsg:    "could not capture pane for session name repair",
			healMsg:    "session name repair captures the pane again",
		},
		{
			name:       "FailedRenameLogsOncePerEpisode",
			namer:      fakeNamer{drift: true, idle: true},
			failedRuns: 3,
			fail:       func(f *fakeTmux) { f.answer("load-buffer", "", errors.New("paste failed")) },
			heal:       func(f *fakeTmux) { f.answer("load-buffer", "", nil) },
			failMsg:    "could not type the session rename",
			healMsg:    "session rename types again",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs := logcapture.CaptureVerbose(t)
			logger.SetVerbosity(2)
			strand := repairStrand("g1", "tc:s:worker", "%1", "sess-1")
			e, fake := newRepairTestEngine(t,
				[]Strand{strand},
				[]LivePane{{ID: "%1", Title: strand.Name, PID: 4242}})
			fake.answer("list-clients", "", tt.clientsErr)
			if tt.fail != nil {
				tt.fail(fake)
			}
			namer := tt.namer
			namers := map[string]SessionNamer{"": &namer}

			runs := 1 + tt.failedRuns
			repairedRuns := 0
			for run := 0; run < runs; run++ {
				healed := run == tt.failedRuns
				if healed && tt.heal != nil {
					tt.heal(fake)
				}
				want := healed || tt.failedRenames
				repaired, err := e.repairNames(namers)
				if err != nil {
					t.Fatalf("repairNames run %d: %v", run, err)
				}
				if repaired != want {
					t.Errorf("repairNames run %d repaired = %v, want %v", run, repaired, want)
				}
				if repaired {
					repairedRuns++
				}
			}

			wantSession := "sess-1"
			if tt.wantSession != "" {
				wantSession = tt.wantSession
			}
			wantQuery := [3]string{wantSession, e.geom.PaneCwd, "tc:s:worker"}
			if len(namer.queries) != runs {
				t.Errorf("drift queries = %v, want %d of [%v]", namer.queries, runs, wantQuery)
			}
			for _, query := range namer.queries {
				if query != wantQuery {
					t.Errorf("drift query = %v, want %v", query, wantQuery)
				}
			}
			// A failed capture never reaches the paste, so only the healed run pastes.
			wantPastes := runs
			if strings.Contains(tt.failMsg, "capture") {
				wantPastes = 1
			}
			pastes := fake.ArgvFor("load-buffer")
			if len(pastes) != wantPastes {
				t.Fatalf("load-buffer calls = %v, want %d paste-submit invocations", pastes, wantPastes)
			}
			argv := pastes[0]
			if !containsArg(argv, "paste-buffer") || !containsArg(argv, "-p") || !containsArg(argv, "-d") {
				t.Errorf("paste-submit argv = %v, want paste-buffer -p -d", argv)
			}
			if argv[len(argv)-1] != "Enter" || !containsArg(argv, "send-keys") {
				t.Errorf("paste-submit argv = %v, want it to end in send-keys Enter", argv)
			}
			wantStdin := make([]string, wantPastes)
			for i := range wantStdin {
				wantStdin[i] = namer.RenameText("tc:s:worker")
			}
			if got := fake.StdinFor("load-buffer"); !reflect.DeepEqual(got, wantStdin) {
				t.Errorf("load-buffer stdin = %q, want %q", got, wantStdin)
			}
			if keys := fake.ArgvFor("send-keys"); len(keys) != 0 {
				t.Errorf("separate send-keys calls = %v, want none, the whole write is one invocation", keys)
			}
			if got := countLogLines(logs.String(), "INFO", "reed: repaired session name"); got != repairedRuns {
				t.Errorf("session repair INFO lines = %d, want %d; log:\n%s", got, repairedRuns, logs.String())
			}
			if tt.failedRuns == 0 {
				return
			}
			if got := countLogLines(logs.String(), "WARN", tt.failMsg); got != 1 {
				t.Errorf("failure WARN lines = %d, want exactly 1; log:\n%s", got, logs.String())
			}
			if got := countLogLines(logs.String(), "DEBUG", tt.failMsg); got != tt.failedRuns-1 {
				t.Errorf("failure DEBUG lines = %d, want %d; log:\n%s", got, tt.failedRuns-1, logs.String())
			}
			if got := countLogLines(logs.String(), "DEBUG", "failed_ticks="); got < tt.failedRuns-1 {
				t.Errorf("failure DEBUG lines carrying failed_ticks = %d, want at least %d; log:\n%s", got, tt.failedRuns-1, logs.String())
			}
			if got := countLogLines(logs.String(), "INFO", tt.healMsg); got != 1 {
				t.Errorf("recovery INFO lines = %d, want exactly 1; log:\n%s", got, logs.String())
			}
		})
	}
}

func testRepairNamesUnanswerableSessionCheck(t *testing.T) {
	e, fake := newRepairTestEngine(t,
		[]Strand{repairStrand("g1", "tc:s:worker", "%1", "")},
		[]LivePane{{ID: "%1", Title: "claude"}})
	fake.answer("has-session", "", errors.New("tmux unreachable"))

	if _, err := e.repairNames(nil); err == nil {
		t.Fatal("repairNames: want the session-check error")
	}
	if sel := fake.ArgvFor("select-pane"); len(sel) != 0 {
		t.Errorf("select-pane calls = %v, want none on a down session", sel)
	}
}
