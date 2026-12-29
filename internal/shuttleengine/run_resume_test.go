// run_resume_test.go covers Runner.start's resume preflight.

package shuttleengine

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// newResumeTestEngine returns a resume-capable fake engine whose prepared launch has a fixed command and session ID.
func newResumeTestEngine() *resumeFakeEngine {
	return &resumeFakeEngine{fakeEngine: &fakeEngine{PrepareLaunch: Launch{Cmd: "cmd", SessionID: "sess"}}}
}

// resumeSpec returns a spec that resumes a fixed session ID, with a prompt and one output file.
func resumeSpec() Spec {
	return Spec{Prompt: "x", OutputFiles: []string{"out.md"}, ResumeSessionID: "11111111-2222-3333-4444-555555555555"}
}

//testtiming:keep pins that the resume check runs against the runner's pane cwd and before Prepare, which the warning test does not observe
func TestRunnerStart_Resume_ChecksSessionAgainstPaneCwdBeforePrepare(t *testing.T) {
	tiergate.Require(t, 0)
	reed := &fakeReed{AddStrandResult: reedengine.Strand{GUID: "strand-1"}}
	engine := newResumeTestEngine()
	fx := newFixture(t, reed, &resumeSignalsEngine{engine}, withConfig(fastConfig))
	runner, anchorPath := fx.Runner, fx.Anchor
	readyStart(reed, engine.fakeEngine)

	// The resumed run's record names the spec's session, and a turn has ended under a newer id since.
	const newer = "66666666-7777-8888-9999-000000000000"
	spec := resumeSpec()
	seedPredecessor(t, fx, RunState{RunID: "run-old", SessionID: spec.ResumeSessionID}, "END@2026-11-23T08:10:00Z|"+newer+"\n")
	spec.ResumeRunDir = filepath.Join(fx.RunRoot, "run-old")
	if _, err := runner.Start(spec); err != nil {
		t.Fatalf("Start() error: %v", err)
	}

	if len(engine.CheckResumeCalls) != 1 {
		t.Fatalf("CheckResume calls = %d, want 1", len(engine.CheckResumeCalls))
	}
	got := engine.CheckResumeCalls[0]
	if got.SessionID != newer || got.Workdir != anchorPath {
		t.Errorf("CheckResume called with (%q, %q), want (%q, %q)", got.SessionID, got.Workdir, newer, anchorPath)
	}
	if len(engine.Order) < 3 || engine.Order[1] != "CheckResume" || engine.Order[2] != "Prepare" {
		t.Errorf("call order = %v, want CheckResume before Prepare", engine.Order)
	}
}

func TestRunnerStart_Resume_CarriesTheTranscriptFirst(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		// unawaited starts through StartSession in place of Start.
		unawaited bool
		// copied is what the carry reports.
		copied bool
		// specCopied is Spec.TranscriptCopied, the report of an earlier check.
		specCopied bool
		carryErr   error
		// held makes the resume check refuse with a *SessionHeldError.
		held    bool
		wantErr string
		// wantOrder is the engine's call order.
		wantOrder []string
		// wantRecorded is the run record's TranscriptCopied; it is read only for a run that started.
		wantRecorded bool
		// wantHeldCopied is the copy fact the held refusal carries.
		wantHeldCopied bool
	}{
		{name: "StartRecordsACopy", copied: true, wantOrder: []string{"CarryTranscript", "CheckResume", "Prepare"}, wantRecorded: true},
		{name: "StartSessionRecordsACopy", unawaited: true, copied: true, wantOrder: []string{"CarryTranscript", "CheckResume", "Prepare"}, wantRecorded: true},
		{name: "StartRecordsNoCopyWhenNothingWasCopied", wantOrder: []string{"CarryTranscript", "CheckResume", "Prepare"}},
		{name: "ARetrySpecsCopyFactIsRecordedThoughItsOwnCarryCopiedNothing", specCopied: true, wantOrder: []string{"CarryTranscript", "CheckResume", "Prepare"}, wantRecorded: true},
		{name: "AHeldRefusalCarriesTheCopy", copied: true, held: true, wantErr: "held by live process 4242", wantOrder: []string{"CarryTranscript", "CheckResume"}, wantHeldCopied: true},
		{name: "AHeldRefusalCarriesTheRetrySpecsCopyFact", specCopied: true, held: true, wantErr: "held by live process 4242", wantOrder: []string{"CarryTranscript", "CheckResume"}, wantHeldCopied: true},
		{name: "AFailedCarryRefusesBeforeTheCheck", carryErr: errors.New("disk full"), wantErr: "shuttle: resume check: disk full", wantOrder: []string{"CarryTranscript"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			reed := &fakeReed{AddStrandResult: reedengine.Strand{GUID: "strand-1"}}
			engine := newResumeTestEngine()
			engine.Copied, engine.CarryErr = tt.copied, tt.carryErr
			if tt.held {
				engine.Err = &SessionHeldError{SessionID: resumeSpec().ResumeSessionID, PID: 4242, Err: errors.New("held by live process 4242")}
			}
			readyStart(reed, engine.fakeEngine)
			fx := newFixture(t, reed, engine, withConfig(fastConfig))

			spec := resumeSpec()
			spec.TranscriptCopied = tt.specCopied
			var err error
			if tt.unawaited {
				spec.OutputFiles, spec.Unawaited = nil, true
				_, err = fx.Runner.StartSession(spec)
			} else {
				_, err = fx.Runner.Start(spec)
			}

			if !slices.Equal(engine.Order, tt.wantOrder) {
				t.Errorf("call order = %v; want %v", engine.Order, tt.wantOrder)
			}
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("start error = %v; want one containing %q", err, tt.wantErr)
				}
				var heldErr *SessionHeldError
				if errors.As(err, &heldErr) && heldErr.TranscriptCopied != tt.wantHeldCopied {
					t.Errorf("SessionHeldError.TranscriptCopied = %v; want %v", heldErr.TranscriptCopied, tt.wantHeldCopied)
				}
				if _, statErr := os.Stat(runDirRoot(fx.Runner.cfg, fx.Anchor)); !os.IsNotExist(statErr) {
					t.Errorf("run directory root stat error = %v; want it absent for a refused resume", statErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("start error: %v", err)
			}
			rs, found, err := loadRunState(soleStartupRunDir(t, fastConfig, fx.Anchor))
			if err != nil || !found {
				t.Fatalf("loadRunState: found=%v err=%v", found, err)
			}
			if rs.TranscriptCopied != tt.wantRecorded {
				t.Errorf("run record TranscriptCopied = %v; want %v", rs.TranscriptCopied, tt.wantRecorded)
			}
		})
	}
}

func TestRunnerStart_Resume_RefusalLeavesNoRunDirOrStrand(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const newer = "66666666-7777-8888-9999-000000000000"
	tests := []struct {
		name     string
		checkErr error
		// heldNewer has the resumed run's record name the spec's session, and a live process hold a newer one of that run.
		heldNewer bool
		wantErr   string
	}{
		{name: "TheCheckRefuses", checkErr: errors.New("session is gone"), wantErr: "shuttle: resume check: session is gone"},
		{name: "AProcessHoldsANewerSessionOfTheRun", heldNewer: true, wantErr: `shuttle: resume check: process 4242 holds session "` + newer + `"`},
	}
	for _, tt := range tests {
		reed := &fakeReed{AddStrandResult: reedengine.Strand{GUID: "strand-1"}}
		resumer := newResumeTestEngine()
		resumer.Err = tt.checkErr
		fx := newFixture(t, reed, &heldSessionEngine{resumeSignalsEngine: &resumeSignalsEngine{resumer}, held: newer}, withConfig(fastConfig))
		spec := resumeSpec()
		var wantRunDirs []string
		if tt.heldNewer {
			seedPredecessor(t, fx, RunState{RunID: "run-old", SessionID: spec.ResumeSessionID}, "SESSION@2026-11-23T08:10:00Z|"+newer+"\n")
			spec.ResumeRunDir = filepath.Join(fx.RunRoot, "run-old")
			wantRunDirs = []string{spec.ResumeRunDir}
		}

		_, err := fx.Runner.Start(spec)
		if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
			t.Errorf("%s: Start() error = %v; want one containing %q", tt.name, err, tt.wantErr)
		}
		var held *SessionHeldError
		if errors.As(err, &held) != tt.heldNewer {
			t.Errorf("%s: Start() error is a *SessionHeldError = %v; want %v", tt.name, !tt.heldNewer, tt.heldNewer)
		}
		if len(reed.AddStrandCalls) != 0 || len(resumer.PrepareCalls) != 0 {
			t.Errorf("%s: AddStrand calls = %d, Prepare calls = %d; want none", tt.name, len(reed.AddStrandCalls), len(resumer.PrepareCalls))
		}
		root := runDirRoot(fx.Runner.cfg, fx.Anchor)
		if got := runDirsUnder(t, root); !slices.Equal(got, wantRunDirs) {
			t.Errorf("%s: run directories = %q; want %q", tt.name, got, wantRunDirs)
		}
		if _, statErr := os.Stat(root); !tt.heldNewer && !os.IsNotExist(statErr) {
			t.Errorf("%s: run directory root stat error = %v; want it absent", tt.name, statErr)
		}
	}
}

func TestRunnerStart_Resume_WarningReachesRunAndRunStarts(t *testing.T) {
	tiergate.Require(t, 0)
	reed := &fakeReed{AddStrandResult: reedengine.Strand{GUID: "strand-1"}}
	engine := newResumeTestEngine()
	engine.Warning = "registry unreadable"
	runner := newFixture(t, reed, engine, withConfig(fastConfig)).Runner
	readyStart(reed, engine.fakeEngine)

	run, err := runner.Start(resumeSpec())
	if err != nil {
		t.Fatalf("Start() error: %v", err)
	}
	if got := run.ResumeWarning(); got != "registry unreadable" {
		t.Errorf("ResumeWarning() = %q, want %q", got, "registry unreadable")
	}
}

func TestRunnerStart_Resume_EngineWithoutCapabilityRefuses(t *testing.T) {
	tiergate.Require(t, 0)
	reed := &fakeReed{AddStrandResult: reedengine.Strand{GUID: "strand-1"}}
	engine := &fakeEngine{PrepareLaunch: Launch{Cmd: "cmd"}}
	runner := newFixture(t, reed, engine, withConfig(fastConfig)).Runner

	_, err := runner.Start(resumeSpec())
	if err == nil || !strings.Contains(err.Error(), "SessionResumer") {
		t.Fatalf("Start() error = %v, want it to name the SessionResumer capability", err)
	}
	if len(reed.AddStrandCalls) != 0 || len(engine.PrepareCalls) != 0 {
		t.Errorf("run proceeded despite refusal: AddStrand=%d Prepare=%d", len(reed.AddStrandCalls), len(engine.PrepareCalls))
	}
}

//testtiming:keep pins that a spec with no ResumeSessionID never calls the resume check and carries no resume warning
func TestRunnerStart_NoResumeSessionID_NeverCallsCheck(t *testing.T) {
	tiergate.Require(t, 0)
	reed := &fakeReed{AddStrandResult: reedengine.Strand{GUID: "strand-1"}}
	engine := newResumeTestEngine()
	runner := newFixture(t, reed, engine, withConfig(fastConfig)).Runner
	readyStart(reed, engine.fakeEngine)

	run, err := runner.Start(Spec{Prompt: "x", OutputFiles: []string{"out.md"}})
	if err != nil {
		t.Fatalf("Start() error: %v", err)
	}
	if len(engine.CheckResumeCalls) != 0 {
		t.Errorf("CheckResume calls = %d, want 0", len(engine.CheckResumeCalls))
	}
	if run.ResumeWarning() != "" {
		t.Errorf("ResumeWarning() = %q, want empty", run.ResumeWarning())
	}
}
