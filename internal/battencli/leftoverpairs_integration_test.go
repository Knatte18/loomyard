// leftoverpairs_integration_test.go pins what the dobby reads over the pairs no run's own teardown takes.
// It drives DobbyOrphans over hubforge hubs.

package battencli

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/prreview"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestDobbyOrphans_ListsOnlyAPairNoBoardEntryAndNoRunDirectoryNames(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	tests := []struct {
		name            string
		registerProcess bool
		wantProcessLive bool
	}{
		{"NoProcessRegistered", false, false},
		{"ProcessRegisteredUnderTheSlug", true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
			for _, slug := range []string{"on-board", "has-run-directory", "orphan"} {
				hubforge.AddPair(t, h, slug)
			}
			// Claude Code makes an isolated subagent's worktree on a branch of its own; it is no pair.
			gitkit.Git(t, h.PrimeWorktree(), "worktree", "add", "-b", "worktree-agent-1", filepath.Join(h.PrimeWorktree(), ".claude", "worktrees", "agent-1"))
			writeHubBoard(t, h, `{"version":1,"entries":[{"id":0,"slug":"on-board","title":"B","kind":"task","labels":["bug"],"status":"draft"}]}`)
			if err := os.MkdirAll(shedrun.RunDir(h.Location, "has-run-directory"), 0o755); err != nil {
				t.Fatalf("create the run directory: %v", err)
			}
			if tt.registerProcess {
				if err := runproc.Register(fabriclayout.RunProcDir(h.Path), "orphan", runproc.SelfRecord(runproc.RoleBatten)); err != nil {
					t.Fatalf("register a process under the orphan: %v", err)
				}
			}

			got, err := DobbyOrphans(h.Location, h.BoardDir())

			if err != nil {
				t.Fatalf("DobbyOrphans() error = %v; want nil", err)
			}
			if len(got) != 1 || got[0].Slug != "orphan" {
				t.Fatalf("DobbyOrphans() = %+v; want the pair named orphan alone", got)
			}
			if got[0].LastCommit.IsZero() {
				t.Error("DobbyOrphans() LastCommit = the zero time; want the newer tip's commit time")
			}
			if got[0].ProcessLive != tt.wantProcessLive {
				t.Errorf("DobbyOrphans() ProcessLive = %v; want %v", got[0].ProcessLive, tt.wantProcessLive)
			}
		})
	}
}

// stateHeads answers each pull request's read with the state it holds for that number.
// It notes the numbers it was asked for.
type stateHeads struct {
	states map[int]prreview.State
	asked  []int
}

func (s *stateHeads) Head(_ context.Context, number int) (prreview.Head, error) {
	s.asked = append(s.asked, number)
	return prreview.Head{State: s.states[number]}, nil
}

func TestDobbyOrphans_KeepsAReviewPairWhosePullRequestIsOpen(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	for number, state := range map[int]prreview.State{1: prreview.StateOpen, 2: prreview.StateClosed} {
		slug := prreview.Slug(number)
		hubforge.AddPair(t, h, slug)
		if err := prreview.RecordPair(h.Location, slug, prreview.Pair{Number: number}); err != nil {
			t.Fatalf("record the review pair %s (%s): %v", slug, state, err)
		}
	}
	// The entry of a pair that does not stand is recorded last, since a later record write drops it.
	if err := prreview.RecordPair(h.Location, "pr-3", prreview.Pair{Number: 3}); err != nil {
		t.Fatalf("record the review pair pr-3: %v", err)
	}
	reader := &stateHeads{states: map[int]prreview.State{1: prreview.StateOpen, 2: prreview.StateClosed, 3: prreview.StateOpen}}

	got, err := dobbyOrphans(h.Location, h.BoardDir(), func() (prreview.HeadReader, error) { return reader, nil })

	if err != nil {
		t.Fatalf("dobbyOrphans() error = %v; want nil", err)
	}
	if len(got) != 1 || got[0].Slug != "pr-2" {
		t.Errorf("dobbyOrphans() = %+v; want the closed pull request's pair pr-2 alone", got)
	}
	slices.Sort(reader.asked)
	if want := []int{1, 2}; !slices.Equal(reader.asked, want) {
		t.Errorf("pull requests read = %v; want %v, none of a pair that does not stand", reader.asked, want)
	}
}

// writeHubBoard overwrites the hub board's board.json with content.
func writeHubBoard(t *testing.T, h *hubforge.Hub, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(h.BoardDir(), "board.json"), []byte(content), 0o644); err != nil {
		t.Fatalf("write board.json: %v", err)
	}
}
