// detachspans_test.go covers the record of a capped call's wait and the read of one strand's waits.

package gatecli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestCallWaitsIn(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const strand, other = "task:darn-writer", "task:gate-fixer"
	const none = -1
	base := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	at := func(minute int) time.Time { return base.Add(time.Duration(minute) * time.Minute) }
	// call is one call's wait, its times in minutes past a fixed moment.
	type call struct {
		// run numbers the run the call waited on.
		run    int
		strand string
		start  int
		// end is when the call returned, or -1 for a call with no recorded return.
		end int
		// until is the call's own deadline.
		until int
		// fromTent is whether the call came from inside a tent, which keeps its run outside the worktree.
		fromTent bool
	}
	tests := []struct {
		name     string
		calls    []call
		strand   string
		from, to int
		want     [][2]int
	}{
		{"ReturnedCall", []call{{0, strand, 10, 40, 45, false}}, strand, 0, 60, [][2]int{{10, 40}}},
		{"WaitingCallEndsAtTheWindow", []call{{0, strand, 10, none, 90, false}}, strand, 0, 60, [][2]int{{10, 60}}},
		{"CallWithNoReturnEndsAtItsDeadline", []call{{0, strand, 10, none, 25, false}}, strand, 0, 60, [][2]int{{10, 25}}},
		{"CallThatJoinedAnotherStrandsRun", []call{{0, other, 10, 15, 20, false}, {0, strand, 12, 40, 45, false}}, strand, 0, 60, [][2]int{{12, 40}}},
		{"StarterIsNotExtendedByAnotherStrandsCall", []call{{0, strand, 10, 20, 25, false}, {0, other, 21, none, 90, false}}, strand, 0, 60, [][2]int{{10, 20}}},
		{"CallReturnedBeforeTheWindow", []call{{0, strand, 10, 20, 25, false}}, strand, 30, 60, nil},
		{"CallStartedAfterTheWindow", []call{{0, strand, 70, 80, 85, false}}, strand, 0, 60, nil},
		{"EmptyStrandMatchesNoWaitWithoutOne", []call{{0, "", 10, 40, 45, false}}, "", 0, 60, nil},
		{"CallsSortedByStart", []call{{0, strand, 30, 35, 40, false}, {1, strand, 5, 12, 15, false}}, strand, 0, 60, [][2]int{{5, 12}, {30, 35}}},
		{"CallFromATent", []call{{0, strand, 10, 40, 45, true}}, strand, 0, 60, [][2]int{{10, 40}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			location := &lymcwd.Location{HubPath: t.TempDir(), WorktreeName: "work", AnchorRel: "."}
			for i, c := range tt.calls {
				root := filepath.Join(gateslot.WaitDir(location.AnchorPath()), detachDirName)
				if c.fromTent {
					root = fabriclayout.TentRunsDir(location.HubPath, location.WorktreeName)
				}
				path := filepath.Join(root, "key", fmt.Sprintf("run%d", c.run), waitsDirName, fmt.Sprintf("%d.json", i))
				wait := callWait{Strand: c.strand, Start: at(c.start), Until: at(c.until)}
				written := c.start
				if c.end != none {
					wait.End, written = at(c.end), c.end
				}
				if err := writeCallWait(path, wait); err != nil {
					t.Fatal(err)
				}
				if err := os.Chtimes(path, at(written), at(written)); err != nil {
					t.Fatal(err)
				}
			}
			var want []pauserecord.Interval
			for _, span := range tt.want {
				want = append(want, pauserecord.Interval{Start: at(span[0]), End: at(span[1])})
			}
			got := CallWaitsIn(location)(tt.strand, at(tt.from), at(tt.to))
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("CallWaitsIn()(%q, %d, %d) mismatch (-want +got):\n%s", tt.strand, tt.from, tt.to, diff)
			}
		})
	}
}

func TestFrontRun_RecordsTheCallersWait(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const strand = "lym:work:implementer"
	f, _, _ := newFrontOver(t, detachSeams{claimBound: time.Hour, launch: func(spawn runnerSpawn) (int, error) {
		run := detachRun{dir: spawn.runDir}
		if err := run.claim(os.Getpid(), "runner-start"); err != nil {
			return 0, err
		}
		return os.Getpid(), run.writeExit(detachExit{})
	}})
	location := &lymcwd.Location{HubPath: t.TempDir(), WorktreeName: "work", AnchorRel: "."}
	f.call.strand = strand
	f.keyDir = detachKeyDir(location.AnchorPath(), verbTest, "/work", f.call.words)

	if code := f.run(context.Background()); code != 0 {
		t.Fatalf("run() = %d; want 0", code)
	}
	returned := time.Now()

	spans := CallWaitsIn(location)(strand, f.start.Add(-time.Minute), returned.Add(time.Hour))
	if len(spans) != 1 || !spans[0].Start.Equal(f.start) || spans[0].End.After(returned) {
		t.Errorf("CallWaitsIn() = %v; want one span from %v that ends by %v", spans, f.start, returned)
	}
}
