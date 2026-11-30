// junctions_test.go tests the rules of wiring and unwiring: the junctions, the scratch link and the unwire report.

package fabriccore_test

import (
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestJunctionRules(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("Junction", func(t *testing.T) {
		t.Parallel()

		absent := fabriccore.JunctionFacts{Name: "_lym", Link: "/hub/a/_lym", Target: "/hub/a-weft/_lym"}
		unresolved := absent
		unresolved.LinkPresent = true
		realDir := unresolved
		realDir.TargetResolves, realDir.ResolvedTarget = true, "/real/_lym"
		correct := realDir
		correct.IsLink, correct.ResolvedLink = true, "/real/_lym"
		drifted := correct
		drifted.ResolvedLink = "/elsewhere"
		dangling := correct
		dangling.ResolvedLink = ""
		realDotLym := realDir
		realDotLym.DotLym = true

		const unresolvedStop = "weft directory does not exist at /hub/a-weft/_lym; cannot validate junction target"
		tests := []struct {
			name     string
			judge    func(fabriccore.JunctionFacts) (fabriccore.JunctionStep, string)
			facts    fabriccore.JunctionFacts
			wantStep fabriccore.JunctionStep
			wantStop string
		}{
			{"AbsentIsCreated", fabriccore.JudgeJunction, absent, fabriccore.JunctionCreate, ""},
			{"UnresolvedTargetStops", fabriccore.JudgeJunction, unresolved, "", unresolvedStop},
			{"CorrectLinkIsKept", fabriccore.JudgeJunction, correct, fabriccore.JunctionKeep, ""},
			{"DriftedLinkIsRepointed", fabriccore.JudgeJunction, drifted, fabriccore.JunctionRepoint, ""},
			{"DanglingLinkIsRepointed", fabriccore.JudgeJunction, dangling, fabriccore.JunctionRepoint, ""},
			{"RealDotLymIsAdopted", fabriccore.JudgeJunction, realDotLym, fabriccore.JunctionAdopt, ""},
			{"RealDirectoryStops", fabriccore.JudgeJunction, realDir, "",
				"warp repo already contains a real _lym at /hub/a/_lym; it predates weft — move its content into the paired weft worktree's own _lym, or remove this directory, then re-run `lym fabric reconcile` to create the junction"},
			{"RemovalOfAbsentKeeps", fabriccore.JudgeJunctionRemoval, absent, fabriccore.JunctionKeep, ""},
			{"RemovalWithUnresolvedTargetStops", fabriccore.JudgeJunctionRemoval, unresolved, "", unresolvedStop},
			{"RemovalOfNonLinkStops", fabriccore.JudgeJunctionRemoval, realDir, "",
				"warp repo already contains a real _lym at /hub/a/_lym; it is not a junction — refusing to remove it"},
			{"RemovalOfDriftedLinkStops", fabriccore.JudgeJunctionRemoval, drifted, "",
				"warp junction /hub/a/_lym points to unexpected target /elsewhere (want /real/_lym); refusing to remove it"},
			{"RemovalOfCorrectLinkRemoves", fabriccore.JudgeJunctionRemoval, correct, fabriccore.JunctionRemove, ""},
		}
		for _, tt := range tests {
			step, stop := tt.judge(tt.facts)
			if step != tt.wantStep || stop != tt.wantStop {
				t.Errorf("%s: judged %q, %q; want %q, %q", tt.name, step, stop, tt.wantStep, tt.wantStop)
			}
		}
	})

	t.Run("ScratchLink", func(t *testing.T) {
		t.Parallel()

		absent := fabriccore.ScratchFacts{Link: "/w/.scratch", Target: "/r/scratch", RelLink: ".scratch", WeftPresent: true}
		excludeFailed := absent
		excludeFailed.ExcludeFailed, excludeFailed.ExcludeDetail, excludeFailed.ExcludePath = true, "denied", "/w/exclude"
		excludeFailed.Tracked = true
		tracked := absent
		tracked.Tracked, tracked.EntryPresent = true, true
		absentNoWeft := absent
		absentNoWeft.WeftPresent = false
		linkElsewhere := absent
		linkElsewhere.EntryPresent, linkElsewhere.IsLink, linkElsewhere.RawTarget = true, true, "/other"
		linkMissingTarget := linkElsewhere
		linkMissingTarget.RawTarget = "/r/scratch/"
		linkHealthy := linkMissingTarget
		linkHealthy.TargetExists = true
		linkMissingTargetNoWeft := linkMissingTarget
		linkMissingTargetNoWeft.WeftPresent = false
		file := absent
		file.EntryPresent = true
		directory := file
		directory.IsDir = true
		directoryWithTarget := directory
		directoryWithTarget.TargetExists = true
		directoryNoWeft := directory
		directoryNoWeft.WeftPresent = false

		const forward = "; move its content into the target /r/scratch and remove /w/.scratch, then rerun `lym fabric reconcile`"
		tests := []struct {
			name     string
			facts    fabriccore.ScratchFacts
			wantStep fabriccore.ScratchStep
			wantText string
		}{
			{"FailedExcludeComesFirst", excludeFailed, fabriccore.ScratchLeave,
				"scratch exclude not written at /w/exclude: denied; clear what blocks writing the exclude file, then rerun `lym fabric reconcile`"},
			{"TrackedComesBeforeTheEntry", tracked, fabriccore.ScratchLeave,
				"scratch left as found at /w/.scratch: tracked by git; stop tracking .scratch on the warp branch, move the untracked content into the target /r/scratch and remove /w/.scratch, then rerun `lym fabric reconcile`"},
			{"AbsentIsLinked", absent, fabriccore.ScratchLink, ""},
			{"AbsentWithoutWeftIsLeftAlone", absentNoWeft, fabriccore.ScratchNone, ""},
			{"LinkElsewhereIsLeft", linkElsewhere, fabriccore.ScratchLeave,
				"scratch left as found at /w/.scratch: a link to another target" + forward},
			{"CorrectLinkRestoresTheTarget", linkMissingTarget, fabriccore.ScratchRestoreTarget, ""},
			{"CorrectLinkWithTargetIsKept", linkHealthy, fabriccore.ScratchNone, ""},
			{"MissingTargetWithoutWeftIsLeftAlone", linkMissingTargetNoWeft, fabriccore.ScratchNone, ""},
			{"RegularFileIsLeft", file, fabriccore.ScratchLeave,
				"scratch left as found at /w/.scratch: a regular file" + forward},
			{"DirectoryBesideTheTargetIsLeft", directoryWithTarget, fabriccore.ScratchLeave,
				"scratch left as found at /w/.scratch: a real directory while the target /r/scratch already exists" + forward},
			{"DirectoryIsAdopted", directory, fabriccore.ScratchAdoptDirectory, ""},
			{"DirectoryWithoutWeftIsLeftAlone", directoryNoWeft, fabriccore.ScratchNone, ""},
		}
		for _, tt := range tests {
			step, text := fabriccore.JudgeScratchLink(tt.facts)
			if step != tt.wantStep || text != tt.wantText {
				t.Errorf("%s: JudgeScratchLink() = %q, %q; want %q, %q", tt.name, step, text, tt.wantStep, tt.wantText)
			}
		}

		const wantFailure = "scratch link not created at /w/.scratch: /r: denied; clear what the error names, moving any content under a real /w/.scratch into the target /r/scratch before removing it, then rerun `lym fabric reconcile`"
		if got := fabriccore.ScratchFailureText("/w/.scratch", "/r/scratch", "/r", "denied"); got != wantFailure {
			t.Errorf("ScratchFailureText() = %q; want %q", got, wantFailure)
		}
	})

	t.Run("UnwireVerdict", func(t *testing.T) {
		t.Parallel()

		names := []string{"_lym"}
		tests := []struct {
			name  string
			facts fabriccore.UnwireFacts
			want  fabriclayout.UnwireVerbResult
		}{
			{"AppliedWithWeftContent",
				fabriccore.UnwireFacts{Applied: true, JunctionsRemoved: names, ExcludeChanged: true, WeftPresent: true, WeftLymPresent: true},
				fabriclayout.UnwireVerbResult{Applied: true, JunctionsRemoved: names, WeftContent: "preserved", GitExclude: "reverted"}},
			{"DryRunThatStripsNothing",
				fabriccore.UnwireFacts{JunctionsRemoved: names, WeftPresent: true, WeftLymPresent: true},
				fabriclayout.UnwireVerbResult{JunctionsRemoved: names, WeftContent: "preserved", GitExclude: "unchanged"}},
			{"WeftWorktreeRemoved",
				fabriccore.UnwireFacts{Applied: true},
				fabriclayout.UnwireVerbResult{Applied: true, WeftContent: "not_present", GitExclude: "unchanged"}},
			{"WeftLymMissing",
				fabriccore.UnwireFacts{Applied: true, WeftPresent: true},
				fabriclayout.UnwireVerbResult{Applied: true, WeftContent: "not_present", GitExclude: "unchanged"}},
		}
		for _, tt := range tests {
			if got := fabriccore.UnwireVerdict(tt.facts); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("%s: UnwireVerdict() = %+v; want %+v", tt.name, got, tt.want)
			}
		}
	})
}
