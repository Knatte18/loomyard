// integrate_test.go tests the rules of replaying local records commits onto their upstream.

package fabriccore_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestIntegrateRules(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	changes := []struct {
		name                      string
		current, oldBlob, newBlob string
		want                      fabriccore.IntegrateChangeVerdict
	}{
		{"BuildHoldsTheNewBlob", "new", "old", "new", fabriccore.IntegrateChangeHeld},
		{"BuildHoldsTheOldBlob", "old", "old", "new", fabriccore.IntegrateChangeApply},
		{"BuildHoldsAnother", "other", "old", "new", fabriccore.IntegrateChangeConflict},
		{"DeletionAlreadyDone", "", "old", "", fabriccore.IntegrateChangeHeld},
		{"DeletionToApply", "old", "old", "", fabriccore.IntegrateChangeApply},
	}
	for _, tt := range changes {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := fabriccore.JudgeIntegrateChange(tt.current, tt.oldBlob, tt.newBlob); got != tt.want {
				t.Errorf("JudgeIntegrateChange(%q, %q, %q) = %q; want %q", tt.current, tt.oldBlob, tt.newBlob, got, tt.want)
			}
		})
	}

	skips := []struct {
		name  string
		paths []string
		want  bool
	}{
		{"CommitThatChangedTheMarker", []string{"a/file", ".marker"}, true},
		{"CommitThatLeftTheMarker", []string{"a/.marker", "a/file"}, false},
	}
	for _, tt := range skips {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := fabriccore.IntegrateSkipsCommit(tt.paths, ".marker"); got != tt.want {
				t.Errorf("IntegrateSkipsCommit(%v) = %v; want %v", tt.paths, got, tt.want)
			}
		})
	}

	texts := []struct {
		name, weftPath, slug string
	}{
		{"PairWorktreeNamesThePairsSlug", "/hub/task-weft", "task"},
		{"OtherPathNamesItsBaseName", "/hub/records", "records"},
	}
	for _, tt := range texts {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			want := "local commit c1 changed a/x, a/y, which the upstream changed too; " +
				"tag the local tip by hand (`git -C " + tt.weftPath + " tag archive/" + tt.slug + "/tip tip`), " +
				"save the changes of c1 and of every later local commit outside the weft, " +
				"reset the weft branch by hand to its parent (`git -C " + tt.weftPath + " reset --keep c1^`), " +
				"re-run `lym fabric anchor " + tt.slug + " --set b`, " +
				"then write the saved changes back at b and commit them; the tag keeps every dropped commit reachable until they are back"
			if got := fabriccore.IntegrateConflictText(tt.weftPath, "c1", "tip", "b", []string{"a/x", "a/y"}); got != want {
				t.Errorf("IntegrateConflictText(%q) = %q; want %q", tt.weftPath, got, want)
			}
		})
	}
}
