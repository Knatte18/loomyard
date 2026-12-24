// originseams_test.go drives the origin reconcile's seams through the fake substrates, so it spawns nothing.

package pairteardown

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// removeRecorder replaces a teardown's removal with one that keeps the request it was given and answers with err.
type removeRecorder struct {
	request Request
	err     error
}

// install replaces td's removal with one that keeps the request in r, adds "remove" to f's calls and returns r.err.
func (r *removeRecorder) install(f *fakeSubstrates, td *Teardown) {
	td.remove = func(req Request) (fabriclayout.RemoveResult, error) {
		r.request = req
		f.calls = append(f.calls, "remove")
		return fabriclayout.RemoveResult{}, r.err
	}
}

func TestTeardown_OriginSeams(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("A busy pair is live unless a hub pause covers it", func(t *testing.T) {
		t.Parallel()
		paused := false
		seams := (&fakeSubstrates{quiets: []quietState{busy}}).teardown().OriginSeams(SeamOptions{HubPaused: func(string) (bool, error) { return paused, nil }})
		for _, paused = range []bool{true, false} {
			if got, err := seams.LivePair("slug"); err != nil || got == paused {
				t.Errorf("LivePair() with a hub pause %v = %v, %v; want %v", paused, got, err, !paused)
			}
		}
	})

	t.Run("The owner seam reads who owns an entry and returns every read error", func(t *testing.T) {
		t.Parallel()
		const board = `{"version":1,"prime_owner":"other","entries":[` +
			`{"slug":"mine","kind":"project","beam":true,"owner_machine":"here"},` +
			`{"slug":"theirs","kind":"project","beam":true,"owner_machine":"other"},` +
			`{"slug":"child","kind":"task"}]}`
		errAny := errors.New("any error")
		here := func() (machinename.Identity, error) { return machinename.Identity{Name: "here"}, nil }
		nameless := func() (machinename.Identity, error) { return machinename.Identity{}, errScripted }
		parentOf := func(string) (string, error) { return "theirs", nil }
		orphaned := func(string) (string, error) { return "", errScripted }
		for _, row := range []struct {
			name          string
			machine       func() (machinename.Identity, error)
			parentOf      func(slug string) (string, error)
			board         string
			slug          string
			wantOwner     string
			wantSubject   string
			wantElsewhere bool
			wantErr       error
		}{
			{"recorded for this machine", here, parentOf, board, "mine", "here", "mine", false, nil},
			{"recorded for another machine", here, parentOf, board, "theirs", "other", "theirs", true, nil},
			{"unowned under a parent owned elsewhere", here, parentOf, board, "child", "other", "theirs", true, nil},
			{"a machine error", nameless, parentOf, board, "mine", "", "", false, errScripted},
			{"a parent error", here, orphaned, board, "child", "", "", false, errScripted},
			{"undecodable bytes", here, parentOf, "{", "mine", "", "", false, errAny},
		} {
			seams := (&fakeSubstrates{}).teardown().OriginSeams(SeamOptions{Machine: row.machine, ParentOf: row.parentOf})
			owner, subject, elsewhere, err := seams.OwnerOf("/hub", []byte(row.board), row.slug)
			switch {
			case row.wantErr == errAny:
				if err == nil {
					t.Errorf("%s: OwnerOf error = nil; want an error", row.name)
				}
			case !errors.Is(err, row.wantErr):
				t.Errorf("%s: OwnerOf error = %v; want %v", row.name, err, row.wantErr)
			case owner != row.wantOwner || subject != row.wantSubject || elsewhere != row.wantElsewhere:
				t.Errorf("%s: OwnerOf = %q, %q, %v; want %q, %q, %v", row.name, owner, subject, elsewhere, row.wantOwner, row.wantSubject, row.wantElsewhere)
			}
		}
	})

	wakeHeld := func(string) (bool, error) { return true, nil }
	for _, tt := range []struct {
		name     string
		fakes    fakeSubstrates
		wakeHeld func(string) (bool, error)
		// earlier is whether an earlier snapshot of the pair stands.
		earlier   bool
		removeErr error
		wantErr   error
		wantBusy  fabriclayout.TeardownReport
		// wantSteps are the snapshot, the lift of the wake hold and the removal, in call order.
		wantSteps []string
		// wantForced is whether the removal is forced over a snapshot, and ends a busy driver.
		wantForced bool
	}{
		{name: "An ended pair is removed locally without force", wantSteps: []string{"remove"}},
		{
			name: "A driver lock still held is busy with nothing removed", fakes: fakeSubstrates{driverLockHeld: true},
			wantBusy: fabriclayout.TeardownReport{Busy: true, BusyOn: fabriclayout.BusyOnDriver},
		},
		{name: "A failed removal is returned", removeErr: errScripted, wantErr: errScripted, wantSteps: []string{"remove"}},
		{
			name: "A lock held at the removal is busy on the lock", removeErr: fabricengine.ErrPairBusy,
			wantBusy: fabriclayout.TeardownReport{Busy: true, BusyOn: fabriclayout.BusyOnLock}, wantSteps: []string{"remove"},
		},
		{
			name: "A wake hold is lifted only once the uncommitted paths are kept", wakeHeld: wakeHeld,
			wantSteps: []string{"snapshot", "lift", "remove"}, wantForced: true,
		},
		{
			name: "An earlier snapshot forces the removal over another", earlier: true,
			wantSteps: []string{"snapshot", "remove"}, wantForced: true,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := tt.fakes
			td := f.teardown()
			removal := &removeRecorder{err: tt.removeErr}
			removal.install(&f, td)
			options := SeamOptions{WakeHeld: tt.wakeHeld, LiftWakeHold: func(string) error { f.calls = append(f.calls, "lift"); return nil }}

			report, err := td.OriginSeams(options).Teardown(fabriclayout.EndedTeardown{Slug: "slug", EarlierSnapshot: tt.earlier})

			if !errors.Is(err, tt.wantErr) || report.Busy != tt.wantBusy.Busy || report.BusyOn != tt.wantBusy.BusyOn {
				t.Errorf("Teardown() = busy %v on %q, %v; want busy %v on %q, %v", report.Busy, report.BusyOn, err, tt.wantBusy.Busy, tt.wantBusy.BusyOn, tt.wantErr)
			}
			steps := slices.DeleteFunc(slices.Clone(f.calls), func(call string) bool { return !slices.Contains([]string{"snapshot", "lift", "remove"}, call) })
			if !slices.Equal(steps, tt.wantSteps) {
				t.Errorf("steps = %v; want %v", steps, tt.wantSteps)
			}
			if !slices.Contains(steps, "remove") {
				return
			}
			got := removal.request
			if !got.Local || got.Verdict != fabriclayout.EntryEnded || got.QuietWait != time.Duration(0) ||
				got.Force != tt.wantForced || got.Snapshot != tt.wantForced || got.RefuseWhenBusy == tt.wantForced {
				t.Errorf("removal request = %+v; want local under the ended verdict with no wait, forced over a snapshot: %v", got, tt.wantForced)
			}
		})
	}
}
