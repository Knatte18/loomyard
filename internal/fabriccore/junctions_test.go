// junctions_test.go tests the rules that keep wiring and unwiring from replacing or removing what is no link of fabric's.

package fabriccore_test

import (
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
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
		realDotLym := realDir
		realDotLym.DotLym = true
		correct := realDir
		correct.IsLink, correct.ResolvedLink = true, "/real/_lym"
		drifted := correct
		drifted.ResolvedLink = "/elsewhere"

		tests := []struct {
			name     string
			judge    func(fabriccore.JunctionFacts) (fabriccore.JunctionStep, string)
			facts    fabriccore.JunctionFacts
			wantStep fabriccore.JunctionStep
			// wantStop is a part of the text of a stop, empty for none.
			wantStop string
		}{
			{"RealDotLymIsAdopted", fabriccore.JudgeJunction, realDotLym, fabriccore.JunctionAdopt, ""},
			{"RealDirectoryStops", fabriccore.JudgeJunction, realDir, "",
				"move its content into the paired weft worktree's own _lym, or remove this directory, then re-run `lym fabric reconcile`"},
			{"UnresolvedTargetStops", fabriccore.JudgeJunction, unresolved, "", "cannot validate junction target"},
			{"RemovalOfAbsentKeeps", fabriccore.JudgeJunctionRemoval, absent, fabriccore.JunctionKeep, ""},
			{"RemovalWithUnresolvedTargetStops", fabriccore.JudgeJunctionRemoval, unresolved, "", "cannot validate junction target"},
			{"RemovalOfNonLinkStops", fabriccore.JudgeJunctionRemoval, realDir, "", "it is not a junction"},
			{"RemovalOfDriftedLinkStops", fabriccore.JudgeJunctionRemoval, drifted, "", "points to unexpected target /elsewhere"},
			{"RemovalOfCorrectLinkRemoves", fabriccore.JudgeJunctionRemoval, correct, fabriccore.JunctionRemove, ""},
		}
		for _, tt := range tests {
			step, stop := tt.judge(tt.facts)
			if step != tt.wantStep || (stop == "") != (tt.wantStop == "") || !strings.Contains(stop, tt.wantStop) {
				t.Errorf("%s: judged %q, %q; want %q, %q", tt.name, step, stop, tt.wantStep, tt.wantStop)
			}
		}
	})

	t.Run("ScratchLink", func(t *testing.T) {
		t.Parallel()

		absent := fabriccore.ScratchFacts{Link: "/w/.scratch", Target: "/r/scratch", RelLink: ".scratch", WeftPresent: true}
		tracked := absent
		tracked.Tracked, tracked.EntryPresent = true, true
		linkElsewhere := absent
		linkElsewhere.EntryPresent, linkElsewhere.IsLink, linkElsewhere.RawTarget = true, true, "/other"
		linkMissingTarget := linkElsewhere
		linkMissingTarget.RawTarget = "/r/scratch/"
		file := absent
		file.EntryPresent = true
		directory := file
		directory.IsDir = true
		directoryWithTarget := directory
		directoryWithTarget.TargetExists = true

		// Each way forward moves the content before it removes what stands at the link.
		const forward = "move its content into the target /r/scratch and remove /w/.scratch, then rerun `lym fabric reconcile`"
		tests := []struct {
			name     string
			facts    fabriccore.ScratchFacts
			wantStep fabriccore.ScratchStep
			// wantText is a part of the note, empty for none.
			wantText string
		}{
			{"AbsentIsLinked", absent, fabriccore.ScratchLink, ""},
			{"TrackedIsLeft", tracked, fabriccore.ScratchLeave,
				"move the untracked content into the target /r/scratch and remove /w/.scratch, then rerun `lym fabric reconcile`"},
			{"LinkElsewhereIsLeft", linkElsewhere, fabriccore.ScratchLeave, forward},
			{"CorrectLinkRestoresTheTarget", linkMissingTarget, fabriccore.ScratchRestoreTarget, ""},
			{"RegularFileIsLeft", file, fabriccore.ScratchLeave, forward},
			{"DirectoryBesideTheTargetIsLeft", directoryWithTarget, fabriccore.ScratchLeave, forward},
			{"DirectoryIsAdopted", directory, fabriccore.ScratchAdoptDirectory, ""},
		}
		for _, tt := range tests {
			step, text := fabriccore.JudgeScratchLink(tt.facts)
			if step != tt.wantStep || (text == "") != (tt.wantText == "") || !strings.Contains(text, tt.wantText) {
				t.Errorf("%s: JudgeScratchLink() = %q, %q; want %q, %q", tt.name, step, text, tt.wantStep, tt.wantText)
			}
		}

		const wantFailure = "moving any content under a real /w/.scratch into the target /r/scratch before removing it"
		if got := fabriccore.ScratchFailureText("/w/.scratch", "/r/scratch", "/r", "denied"); !strings.Contains(got, wantFailure) {
			t.Errorf("ScratchFailureText() = %q; want it to contain %q", got, wantFailure)
		}
	})
}
