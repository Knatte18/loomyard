// finalize_owner_test.go covers Finalize's owner checks against scripted reconcile reports and owner seams.

package landingshed

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/shedfake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// ownerRun is a Finalize over scripted owner seams.
// Unless configured otherwise, this machine owns the run and its parent.
type ownerRun struct {
	fz     *Finalize
	merger *recordingParentMerger
	// handOvers holds each hand-over as "owner/subject".
	handOvers []string
}

func newOwnerRun(t *testing.T, configure func(*ownerRun, *Deps)) *ownerRun {
	t.Helper()
	run := &ownerRun{merger: &recordingParentMerger{results: []mergeCallResult{{result: fabriclayout.MergeResult{Committed: true}}}}}
	deps := newTestDeps(t)
	deps.Slug = "me"
	deps.AdoptSubject = func() (string, error) { return "beam", nil }
	deps.Reconcile = reconcileTo(fabriclayout.EntryOutcome{Slug: "me", State: fabriclayout.EntryActive})
	deps.ParentOwner = func() (ParentOwnership, error) { return ParentOwnership{Here: true}, nil }
	configure(run, &deps)
	run.fz = &Finalize{deps: deps, resolver: &recordingResolver{result: resolved(false)}, parentOpener: func() (parentMerger, error) { return run.merger, nil }}
	return run
}

// reconcileTo returns a reconcile whose report holds entry alone.
func reconcileTo(entry fabriclayout.EntryOutcome) func() (fabriclayout.OriginReport, error) {
	return func() (fabriclayout.OriginReport, error) {
		return fabriclayout.OriginReport{Entries: []fabriclayout.EntryOutcome{entry}}, nil
	}
}

// handOver makes d hand the run over by recording the call, and refuses the landing as a real hand-over does.
func (r *ownerRun) handOver(d *Deps) {
	d.HandOver = func(owner, subject string) error {
		r.handOvers = append(r.handOvers, owner+"/"+subject)
		return fmt.Errorf("%w: machine %q holds the run now", fabricengine.ErrHandedOver, owner)
	}
}

// requireMerges fails unless the run made want parent-side merges.
func (r *ownerRun) requireMerges(t *testing.T, want int) {
	t.Helper()
	if len(r.merger.calls) != want {
		t.Errorf("parent-side merge calls = %d; want %d", len(r.merger.calls), want)
	}
}

// requireOwnerHalt runs one call and fails unless it is an owner halt whose reason holds every fragment.
func (r *ownerRun) requireOwnerHalt(t *testing.T, fragments ...string) {
	t.Helper()
	ptr := shedfake.RequireOutcome(t, r.fz, shedengine.Stuck)
	reason := requireFinalizeReason(t, ptr)
	if !ptr.Halt || !strings.HasPrefix(reason, OwnerHaltPrefix) {
		t.Errorf("Halt = %v, reason = %q; want a halt opening with %q", ptr.Halt, reason, OwnerHaltPrefix)
	}
	for _, want := range fragments {
		if !strings.Contains(reason, want) {
			t.Errorf("reason = %q; want it to carry %q", reason, want)
		}
	}
}

// TestFinalize_OwnerChecks pins that a landing happens only when this machine owns the run and its parent.
// A parent already holding the task's work lands whatever the owners say.
func TestFinalize_OwnerChecks(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	runElsewhere := reconcileTo(fabriclayout.EntryOutcome{Slug: "me", State: fabriclayout.EntryOwnedElsewhere, Owner: "desk"})
	parentOwned := func(owner ParentOwnership, err error) func() (ParentOwnership, error) {
		return func() (ParentOwnership, error) { return owner, err }
	}
	for _, tt := range []struct {
		name      string
		configure func(*ownerRun, *Deps)
		// wantInReason names what the halting reason must carry; empty wants the run to land.
		wantInReason []string
	}{
		{name: "a run and parent owned here land", configure: func(*ownerRun, *Deps) {}},
		{
			name:         "a run owned elsewhere halts",
			configure:    func(_ *ownerRun, d *Deps) { d.Reconcile = runElsewhere },
			wantInReason: []string{`machine "desk"`, `"lym adopt beam"`},
		},
		{
			name: "a prime owned elsewhere halts",
			configure: func(_ *ownerRun, d *Deps) {
				d.ParentOwner = parentOwned(ParentOwnership{Owner: "laptop"}, nil)
			},
			wantInReason: []string{"the prime", `machine "laptop"`},
		},
		{
			name: "a parent pair owned elsewhere halts",
			configure: func(_ *ownerRun, d *Deps) {
				d.ParentOwner = parentOwned(ParentOwnership{Slug: "base", Owner: "laptop"}, nil)
			},
			wantInReason: []string{`the parent pair "base"`, `machine "laptop"`},
		},
		{
			name: "a parent holding the work lands under owners elsewhere",
			configure: func(_ *ownerRun, d *Deps) {
				d.Reconcile = runElsewhere
				d.ParentOwner = parentOwned(ParentOwnership{Owner: "laptop"}, nil)
				d.ParentHoldsTaskWork = func() (bool, error) { return true, nil }
			},
		},
		{
			name: "a failed read of whether the parent holds the work halts",
			configure: func(_ *ownerRun, d *Deps) {
				d.ParentHoldsTaskWork = func() (bool, error) { return false, errors.New("no origin record") }
			},
			wantInReason: []string{"no origin record"},
		},
		{
			name: "a failed read of the parent's owner halts",
			configure: func(_ *ownerRun, d *Deps) {
				d.ParentOwner = parentOwned(ParentOwnership{}, errors.New("board unreadable"))
			},
			wantInReason: []string{"board unreadable"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			run := newOwnerRun(t, tt.configure)
			if len(tt.wantInReason) == 0 {
				shedfake.RequireOutcome(t, run.fz, shedengine.Done)
				run.requireMerges(t, 1)
				return
			}
			run.requireOwnerHalt(t, tt.wantInReason...)
			run.requireMerges(t, 0)
		})
	}

	t.Run("a run the reconcile reads owned elsewhere is handed over and merges nothing", func(t *testing.T) {
		t.Parallel()
		run := newOwnerRun(t, func(r *ownerRun, d *Deps) {
			d.Reconcile = runElsewhere
			r.handOver(d)
		})

		run.requireOwnerHalt(t, `machine "desk"`)

		run.requireMerges(t, 0)
		if want := []string{"desk/beam"}; !slices.Equal(run.handOvers, want) {
			t.Errorf("hand-overs = %v; want %v", run.handOvers, want)
		}
	})

	t.Run("an owner read after the merge is handed over before the landing is recorded", func(t *testing.T) {
		t.Parallel()
		recorded := 0
		run := newOwnerRun(t, func(r *ownerRun, d *Deps) {
			d.OwnedElsewhere = func() (string, string, bool, error) { return "desk", "beam", true, nil }
			d.CommitStatus = func() error { recorded++; return nil }
			r.handOver(d)
		})

		run.requireOwnerHalt(t, `machine "desk"`)

		run.requireMerges(t, 1)
		if recorded != 1 {
			t.Errorf("status commits = %d; want the one before the merge alone", recorded)
		}
		if want := []string{"desk/beam"}; !slices.Equal(run.handOvers, want) {
			t.Errorf("hand-overs = %v; want %v", run.handOvers, want)
		}
	})

	// A failed read of origin or of the owner gives no verdict.
	readErr := errors.New("origin unreachable")
	for _, tt := range []struct {
		name          string
		configure     func(*ownerRun, *Deps)
		wantErr       error
		wantTransient bool
		wantMerges    int
	}{
		{
			name: "a reconcile error merges nothing",
			configure: func(_ *ownerRun, d *Deps) {
				d.Reconcile = func() (fabriclayout.OriginReport, error) { return fabriclayout.OriginReport{}, readErr }
			},
			wantErr: readErr,
		},
		{
			name: "an origin that turns unreachable under the lock merges nothing",
			configure: func(_ *ownerRun, d *Deps) {
				reads, active := 0, d.Reconcile
				d.Reconcile = func() (fabriclayout.OriginReport, error) {
					if reads++; reads == 1 {
						return active()
					}
					return fabriclayout.OriginReport{Unreachable: true}, nil
				}
			},
			wantTransient: true,
		},
		{
			name: "an unreadable owner after the merge hands nothing over",
			configure: func(r *ownerRun, d *Deps) {
				d.OwnedElsewhere = func() (string, string, bool, error) { return "", "", false, readErr }
				r.handOver(d)
			},
			wantErr: readErr, wantTransient: true, wantMerges: 1,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			run := newOwnerRun(t, tt.configure)

			outcome, _, err := run.fz.Call(context.Background())

			if outcome != "" || err == nil || (tt.wantErr != nil && !errors.Is(err, tt.wantErr)) {
				t.Errorf("Call() = %q, %v; want no verdict and an error wrapping %v", outcome, err, tt.wantErr)
			}
			if tt.wantTransient && shedengine.TransientOf(err) != shedengine.TransientGitTransport {
				t.Errorf("Call() error = %v; want a git-transport transient mark, so the driver re-steps it", err)
			}
			run.requireMerges(t, tt.wantMerges)
			if len(run.handOvers) != 0 {
				t.Errorf("hand-overs = %v; want none", run.handOvers)
			}
		})
	}
}
