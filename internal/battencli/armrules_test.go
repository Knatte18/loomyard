// armrules_test.go tables the pure rules of batten's pre-run, pre-step and window reopening.

package battencli

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/battenrecipe"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedverbs"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestArmRules(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("actRefusalKindOf", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name        string
			answer      actAnswer
			statusFound bool
			want        actRefusalKind
		}{
			{"Act", actAnswer{}, false, actRefusalNone},
			{"HandOver", actAnswer{refuses: true, handsOver: true}, false, actRefusalOwnedElsewhere},
			{"PauseCovers", actAnswer{refuses: true, pauseCovers: true}, false, actRefusalCovered},
			{"LandedWithAStatusFile", actAnswer{refuses: true, landedTerminal: true}, true, actRefusalDoneSlug},
			{"LandedWithNoStatusFile", actAnswer{refuses: true, landedTerminal: true}, false, actRefusalPlain},
			{"AnyOtherWait", actAnswer{refuses: true}, true, actRefusalPlain},
		}
		for _, tt := range tests {
			if got := actRefusalKindOf(tt.answer, tt.statusFound); got != tt.want {
				t.Errorf("%s: actRefusalKindOf(%+v, %t) = %d; want %d", tt.name, tt.answer, tt.statusFound, got, tt.want)
			}
		}
	})

	t.Run("preDriveStopOf", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name                  string
			cancelHeld, seedFound bool
			want                  preDriveStop
		}{
			{"SeededWithNoCancel", false, true, preDriveGo},
			{"CancelLockHeld", true, false, preDriveStopCancel},
			{"NoSeed", false, false, preDriveStopNoSeed},
		}
		for _, tt := range tests {
			if got := preDriveStopOf(tt.cancelHeld, tt.seedFound); got != tt.want {
				t.Errorf("%s: preDriveStopOf(%t, %t) = %d; want %d", tt.name, tt.cancelHeld, tt.seedFound, got, tt.want)
			}
		}
	})

	t.Run("continuePassReason", func(t *testing.T) {
		t.Parallel()
		driven := continuePassFacts{statusFound: true, state: shedengine.StateRunning, producer: battenrecipe.NameRunShed}
		tests := []struct {
			name   string
			mutate func(f *continuePassFacts)
			want   string
		}{
			{"ADrivenRunAtRunShed", func(*continuePassFacts) {}, ""},
			{"NoStatusFile", func(f *continuePassFacts) { f.statusFound = false }, "it has no status file"},
			{"AtLand", func(f *continuePassFacts) { f.producer = battenrecipe.NameLand }, "its status reads running at Land, not running at Run-Shed"},
			{"BlockedAtRunShed", func(f *continuePassFacts) { f.state = shedengine.StateBlocked }, "its status reads blocked at Run-Shed, not running at Run-Shed"},
			{"GoneUnreadable", func(f *continuePassFacts) { f.goneError = "list failed" }, "whether its task worktree is gone does not read: list failed"},
			{"Gone", func(f *continuePassFacts) { f.gone = true }, "its task worktree is gone"},
			{"Undriven", func(f *continuePassFacts) { f.undriven = "not named" }, "not named"},
			{"FullPassOwed", func(f *continuePassFacts) { f.fullPassOwed = true }, "its parent's dobby owes it a full pass"},
		}
		for _, tt := range tests {
			facts := driven
			tt.mutate(&facts)
			if got := continuePassReason(facts); got != tt.want {
				t.Errorf("%s: continuePassReason(%+v) = %q; want %q", tt.name, facts, got, tt.want)
			}
		}
	})

	t.Run("dobbyRunReason", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name  string
			facts dobbyRunFacts
			want  string
		}{
			{"Named", dobbyRunFacts{named: true}, ""},
			{"NotNamed", dobbyRunFacts{}, "its parent's dobby does not name it as a run it drives"},
			{"NoParent", dobbyRunFacts{parentError: "boom"}, "its parent worktree does not resolve: boom"},
			{"NoGeometry", dobbyRunFacts{geometryError: "boom"}, "its parent's dobby geometry does not resolve: boom"},
			{"UnreadableState", dobbyRunFacts{stateError: "boom"}, "its parent's dobby state does not read: boom"},
		}
		for _, tt := range tests {
			if got := dobbyRunReason(tt.facts); got != tt.want {
				t.Errorf("%s: dobbyRunReason(%+v) = %q; want %q", tt.name, tt.facts, got, tt.want)
			}
		}
	})

	t.Run("preStepKindOf", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name  string
			stage preStepStage
			want  string
		}{
			{"RunLockProbeFailed", preStepRunLockProbe, shedverbs.KindBootstrap},
			{"RunLockHeld", preStepRunLockHeld, shedverbs.KindBusy},
			{"ActRuleWait", preStepActRule, shedverbs.KindBootstrap},
			{"StatusDecodeFailed", preStepStatusDecode, shedverbs.KindUnseeded},
			{"FoundStatusRefused", preStepFoundStatus, shedverbs.KindBootstrap},
			{"SeedingRefused", preStepSeedRefused, shedverbs.KindBusy},
			{"SeedCommitFailed", preStepSeedCommit, shedverbs.KindBootstrap},
			{"SeedFailed", preStepSeed, shedverbs.KindUnseeded},
		}
		for _, tt := range tests {
			if got := preStepKindOf(tt.stage); got != tt.want {
				t.Errorf("%s: preStepKindOf(%d) = %q; want %q", tt.name, tt.stage, got, tt.want)
			}
		}
	})

	t.Run("windowReopens", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name                                           string
			switchOn, past, attachChecked, attached, close bool
			want                                           bool
		}{
			{"PastOpenWindowWithNoClient", true, true, true, false, false, true},
			{"SwitchOff", false, true, true, false, false, false},
			{"StillAtOpenWindow", true, false, true, false, false, false},
			{"ClientCheckFailed", true, true, false, false, false, false},
			{"ClientAttached", true, true, true, true, false, false},
			{"ClosedForGood", true, true, true, false, true, false},
		}
		for _, tt := range tests {
			if got := windowReopens(tt.switchOn, tt.past, tt.attachChecked, tt.attached, tt.close); got != tt.want {
				t.Errorf("%s: windowReopens() = %t; want %t", tt.name, got, tt.want)
			}
		}
	})

	t.Run("closesWindowAt", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			producer string
			want     bool
		}{
			{battenrecipe.NameCloseWindow, true},
			{battenrecipe.NameLand, true},
			{battenrecipe.NameWorktreeTeardown, true},
			{battenrecipe.NameRunShed, false},
		}
		for _, tt := range tests {
			if got := closesWindowAt(tt.producer); got != tt.want {
				t.Errorf("closesWindowAt(%q) = %t; want %t", tt.producer, got, tt.want)
			}
		}
	})

	t.Run("pastOpenWindow", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name    string
			current string
			history []string
			want    bool
		}{
			{"StillAtOpenWindow", battenrecipe.NameOpenWindow, []string{battenrecipe.NameOpenWindow}, false},
			{"BackAtRunShed", battenrecipe.NameRunShed, []string{battenrecipe.NameOpenWindow, battenrecipe.NameCloseWindow}, true},
		}
		for _, tt := range tests {
			status := shedengine.Status{CurrentProducer: tt.current}
			for _, row := range tt.history {
				status.History = append(status.History, shedengine.HistoryEntry{Producer: row, Outcome: shedengine.Done})
			}
			if got := pastOpenWindow(status); got != tt.want {
				t.Errorf("%s: pastOpenWindow(%+v) = %t; want %t", tt.name, status, got, tt.want)
			}
		}
	})
}
