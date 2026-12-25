// stencilpins_test.go pins that a start or resume that puts a driver to work lists the stencils changed since the start.
// It also pins that only a change made by hand warns the parent orch, in one line that names no stencil.

package loomcli

import (
	"errors"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/contracts/stencils"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/stencilstore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// editInstalledStencil appends a line to the body of name's board copy under stencilsDir.
func editInstalledStencil(t *testing.T, stencilsDir, name string) {
	t.Helper()
	path := stencilstore.Path(stencilsDir, name)
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(content, []byte("\nedited after the run started\n")...), 0o644); err != nil {
		t.Fatal(err)
	}
}

// refreshInstalledStencil rewrites name's board copy under stencilsDir with a new body and its matching stamp.
func refreshInstalledStencil(t *testing.T, stencilsDir, name string) {
	t.Helper()
	body := []byte("refreshed after the run started\n")
	if err := os.WriteFile(stencilstore.Path(stencilsDir, name), stencilstore.ApplyStamp(body, stencilstore.BodyHash(body)), 0o644); err != nil {
		t.Fatal(err)
	}
}

// assertParentNotices asserts the recorded parent notices.
// It wants none when wantCounts is empty.
// Otherwise it wants exactly one, which holds wantCounts and the list command and does not name the stencil unnamed.
func assertParentNotices(t *testing.T, notices []string, wantCounts, unnamed string) {
	t.Helper()
	if wantCounts == "" {
		if len(notices) != 0 {
			t.Errorf("parent notices = %q; want none", notices)
		}
		return
	}
	if len(notices) != 1 {
		t.Fatalf("parent notices = %q; want one", notices)
	}
	for _, part := range []string{wantCounts, `"lym stencil changed pair"`} {
		if !strings.Contains(notices[0], part) {
			t.Errorf("parent notice %q lacks %q", notices[0], part)
		}
	}
	if strings.Contains(notices[0], unnamed) {
		t.Errorf("parent notice %q names the stencil %q; want counts only", notices[0], unnamed)
	}
}

func TestResumeVerb_NamesStencilsChangedSinceTheRunStarted(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	edited, refreshed := stencils.Registry().Names()[0], stencils.Registry().Names()[1]
	both := []string{edited, refreshed}
	slices.Sort(both)
	const oneByHand = "changed since the run started: 1, by hand: 1"
	tests := []struct {
		name string
		pin  bool
		// edit changes one stencil by hand, and refresh rewrites another as a lym update does.
		edit, refresh bool
		// parked resumes a parked live driver instead of spawning a Go driver.
		parked bool
		// notifyErr is what the parent post returns.
		notifyErr error
		want      []string
		// wantCounts is the part of the parent notice that gives the counts, empty for no notice.
		wantCounts string
	}{
		{name: "RunWithoutPinsWarnsOfNothing", edit: true},
		{name: "UnchangedStencilsWarnOfNothing", pin: true},
		{name: "EditedStencilWarnsTheParent", pin: true, edit: true, want: []string{edited}, wantCounts: oneByHand},
		{name: "StencilRefreshedByAnUpdateIsOnlyListed", pin: true, refresh: true, want: []string{refreshed}},
		{name: "EditBesideAnUpdateCountsBoth", pin: true, edit: true, refresh: true, want: both, wantCounts: "changed since the run started: 2, by hand: 1"},
		{name: "ParkedDriverWakeWarnsOfTheEditedStencil", pin: true, edit: true, parked: true, want: []string{edited}, wantCounts: oneByHand},
		{name: "FailedParentPostStillListsTheEditedStencil", pin: true, edit: true, notifyErr: errors.New("creel is down"), want: []string{edited}, wantCounts: oneByHand},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			directory := fakeDriverDirectory{}
			if tt.parked {
				directory = fakeDriverDirectory{found: true, row: reedengine.DirectoryRow{Name: driverStrandDisplayName, GUID: "g-drv", Live: true}}
			}
			c, _ := newDriverReceiver(t, &fakeDriverStarter{}, &fakeDriverPaneProbe{})
			c.driverSender, c.driverDirectory, c.bouncerSubdir = &fakeDriverSender{}, directory, fakeBouncerSubdir
			c.spawnGoDriver = func() (int, error) { return 4242, nil }
			var notices []string
			c.notifyParent = func(line string) error {
				notices = append(notices, line)
				return tt.notifyErr
			}
			if err := shedrun.WriteSeed(c.location, c.runID, shedrun.Seed{Recipe: shedrun.RecipeTapestry, Driver: shedrun.DriverGo}); err != nil {
				t.Fatalf("write seed: %v", err)
			}
			writeStatusFixture(t, c.shedPaths.StatusPath, c.shedPaths.StatusLockPath, shedengine.Status{State: shedengine.StateBlocked})
			if tt.parked {
				putParkMarker(t, c)
			}
			if tt.pin {
				c.writeStencilPins()
			}
			if tt.edit {
				editInstalledStencil(t, c.runDeps.Geom.StencilsDir, edited)
			}
			if tt.refresh {
				refreshInstalledStencil(t, c.runDeps.Geom.StencilsDir, refreshed)
			}

			env, code := runResume(t, c)

			if !env.OK || code != 0 {
				t.Fatalf("resume envelope ok = %v, exit code = %d (%s); want a spawned or woken driver", env.OK, code, env.Error)
			}
			if !reflect.DeepEqual(env.StencilsChanged, tt.want) {
				t.Errorf("stencils_changed = %v; want %v", env.StencilsChanged, tt.want)
			}
			assertParentNotices(t, notices, tt.wantCounts, edited)
		})
	}
}

func TestStartSuccessFields(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	edited := stencils.Registry().Names()[0]
	tests := []struct {
		name            string
		edit            bool
		putDriverToWork bool
		want            []string
		// wantCounts is the part of the parent notice that gives the counts, empty for no notice.
		wantCounts string
	}{
		{"SpawnedDriverListsTheEditedStencil", true, true, []string{edited}, "changed since the run started: 1, by hand: 1"},
		{"SpawnedDriverWithUnchangedStencilsWarnsOfNothing", false, true, nil, ""},
		{"WorkingDriverLeftAloneWarnsOfNothing", true, false, nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c, _ := newDriverReceiver(t, &fakeDriverStarter{}, &fakeDriverPaneProbe{strandsFn: noStrands})
			var notices []string
			c.notifyParent = func(line string) error {
				notices = append(notices, line)
				return nil
			}
			c.writeStencilPins()
			if tt.edit {
				editInstalledStencil(t, c.runDeps.Geom.StencilsDir, edited)
			}

			fields := c.startSuccessFields("go", "pair", tt.putDriverToWork)

			got, listed := fields[stencilsChangedField]
			if tt.want == nil && listed {
				t.Errorf("stencils_changed = %v; want the key absent", got)
			}
			if tt.want != nil && !reflect.DeepEqual(got, tt.want) {
				t.Errorf("stencils_changed = %v; want %v", got, tt.want)
			}
			assertParentNotices(t, notices, tt.wantCounts, edited)
		})
	}
}
