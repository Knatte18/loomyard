// farmthrottle_test.go covers the farm machine throttle.
// It covers which farm machine a name picks and whose throttle a record is, also after a rename.
// It also covers the one slot a throttled machine gives this machine, and the farm field of reed's status bar.

package gatecli

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/lymnet/farmcore"
)

func TestPickFarmMachine(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	neve := farmMachine{name: "neve", dir: "/state/neve"}
	septim := farmMachine{name: "septim", dir: "/state/septim"}
	tests := []struct {
		name     string
		machines []farmMachine
		asked    string
		want     farmMachine
		wantErr  bool
	}{
		{"NoNameTakesTheOneMachine", []farmMachine{neve}, "", neve, false},
		{"NoNameAmongSeveralIsRefused", []farmMachine{neve, septim}, "", farmMachine{}, true},
		{"TheMachineNamePicks", []farmMachine{neve, septim}, "septim", septim, false},
		{"AnUnknownNameIsRefused", []farmMachine{neve}, "octavia", farmMachine{}, true},
		{"NoMachineIsRefused", nil, "", farmMachine{}, true},
	}
	for _, tt := range tests {
		got, err := pickFarmMachine(tt.machines, tt.asked)
		if (err != nil) != tt.wantErr || !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%s: pickFarmMachine(%q) = %+v, %v; want %+v, error %v", tt.name, tt.asked, got, err, tt.want, tt.wantErr)
		}
	}
}

func TestAThrottleIsListedAndSetPerFarmMachine(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	stateDir := t.TempDir()
	now := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	until := now.Add(4 * time.Hour)
	machines, err := farmMachinesOf(stateDir, []farmcore.PeerEntry{
		{Name: "neve", PublicKey: "key-neve", Destination: "ssh://lymfarm@neve.lan:2222"},
		{Name: "own", PublicKey: "key-own", OwnUser: true},
		{Name: "septim", PublicKey: "key-septim", Destination: "ssh://lymfarm@septim.lan:2222"},
	})
	if err != nil {
		t.Fatalf("farmMachinesOf() = %v", err)
	}
	listed := func(step string, at time.Time, want []map[string]any) {
		t.Helper()
		if got := farmThrottles(machines, at); !reflect.DeepEqual(got, want) {
			t.Errorf("farmThrottles() %s = %v; want %v", step, got, want)
		}
	}
	set := func(name string, until time.Time) {
		t.Helper()
		if _, err := setFarmThrottle(machines, name, until); err != nil {
			t.Fatalf("setFarmThrottle(%s) = %v", name, err)
		}
	}
	none := []map[string]any{{"machine": "neve", "throttled": false}, {"machine": "septim", "throttled": false}}

	listed("before any throttle", now, none)
	set("neve", until)
	listed("under neve's throttle", now, []map[string]any{
		{"machine": "neve", "throttled": true, "until": "2026-12-13T14:00:00Z"}, {"machine": "septim", "throttled": false},
	})
	listed("at the throttle's end", until, none)
	set("neve", time.Time{})
	listed("after off", now, none)

	set("septim", until)
	set("neve", until)
	if err := os.WriteFile(gateslot.FarmThrottlePath(machines[0].dir), []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := throttleOf(machines, now); err == nil || !reflect.DeepEqual(got.machine, machines[1]) {
		t.Errorf("throttleOf() beside an unreadable record = %+v, %v; want septim's throttle and the record's error", got, err)
	}
	if got := farmThrottles(machines, now); len(got) != 2 || got[0]["error"] == nil {
		t.Errorf("farmThrottles() over an unreadable record = %v; want neve listed with an error", got)
	}
	set("neve", time.Time{})
	set("septim", time.Time{})
	listed("after off over an unreadable record", now, none)
}

func TestAThrottleFollowsItsFarmMachineThroughARename(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const (
		inForce = `{"until": "2026-12-13T14:00:00Z"}`
		keyed   = `{"until": "2026-12-13T14:00:00Z", "public_key": "key-septim"}`
		ended   = `{"until": "2026-12-13T09:00:00Z", "public_key": "key-septim"}`
		paired  = `{"ssh": "ssh://lymfarm@septim.lan:2222", "packages": {"/hubs/a": []}}`
	)
	septim := farmcore.PeerEntry{Name: "septim", PublicKey: "key-septim", Destination: "ssh://lymfarm@septim.lan:2222"}
	other := farmcore.PeerEntry{Name: "other", PublicKey: "key-other", Destination: "ssh://lymfarm@other.lan:2222"}
	now := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	tests := []struct {
		name string
		// files are the files of the farm machine directories, by their path below them.
		files map[string]string
		live  []farmcore.PeerEntry
		// want is the machine whose throttle holds, empty for none.
		want string
	}{
		{"ARenamedMachineIsKnownByItsKey", map[string]string{"old/throttle.json": keyed}, []farmcore.PeerEntry{other, septim}, "septim"},
		{"AThrottleStaysWithItsMachineWhenAnotherTakesTheName", map[string]string{"old/throttle.json": keyed},
			[]farmcore.PeerEntry{{Name: "old", PublicKey: "key-other", Destination: other.Destination}, septim}, "septim"},
		{"AnEarlierBuildsThrottleHoldsUnderTheMachinesName",
			map[string]string{"septim/throttle.json": inForce, "septim/machine.json": paired}, []farmcore.PeerEntry{other, septim}, "septim"},
		{"AnEarlierBuildsThrottleOfARenamedMachineIsKnownByItsDestination",
			map[string]string{"old/throttle.json": inForce, "old/machine.json": paired}, []farmcore.PeerEntry{other, septim}, "septim"},
		{"AnEndedThrottleUnderTheNewNameHidesNone",
			map[string]string{"septim/throttle.json": ended, "old/throttle.json": keyed}, []farmcore.PeerEntry{septim}, "septim"},
		{"AnUnlinkedMachinesThrottleHoldsOverNoOther",
			map[string]string{"septim/throttle.json": keyed, "septim/machine.json": paired}, []farmcore.PeerEntry{other}, ""},
		{"AnEarlierBuildsThrottleWithNoReadableRecordHoldsOverNone",
			map[string]string{"old/throttle.json": inForce, "old/machine.json": "not json"}, []farmcore.PeerEntry{septim}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			stateDir := t.TempDir()
			for name, content := range tt.files {
				path := filepath.Join(stateDir, "farm-machines", filepath.FromSlash(name))
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			holding := func() string {
				t.Helper()
				machines, err := farmMachinesOf(stateDir, tt.live)
				if err != nil || len(machines) != len(tt.live) {
					t.Fatalf("farmMachinesOf() = %+v, %v; want the %d live peers", machines, err, len(tt.live))
				}
				throttle, err := throttleOf(machines, now)
				if err != nil {
					t.Fatalf("throttleOf() = %v", err)
				}
				return throttle.machine.name
			}
			if got := holding(); got != tt.want {
				t.Fatalf("throttled machine = %q; want %q", got, tt.want)
			}
			if tt.want == "" {
				return
			}
			machines, err := farmMachinesOf(stateDir, tt.live)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := setFarmThrottle(machines, tt.want, time.Time{}); err != nil {
				t.Fatalf("setFarmThrottle() off = %v", err)
			}
			if got := holding(); got != "" {
				t.Errorf("throttled machine after off = %q; want none", got)
			}
		})
	}
}

func TestHoldThrottleSlot_GivesThisMachineOneRunAtATime(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	dir := t.TempDir()
	holds := func() bool { return true }
	first, err := holdThrottleSlot(t.Context(), dir, holds, time.Millisecond)
	if err != nil || first == nil {
		t.Fatalf("holdThrottleSlot() of a free slot = %v, %v; want the slot", first, err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if second, err := holdThrottleSlot(ctx, dir, holds, time.Millisecond); err == nil || second != nil {
		t.Errorf("holdThrottleSlot() of a held slot = %v, %v; want the wait to end with its context", second, err)
	}
	if ended, err := holdThrottleSlot(t.Context(), dir, func() bool { return false }, time.Millisecond); err != nil || ended != nil {
		t.Errorf("holdThrottleSlot() once the throttle ended = %v, %v; want no slot and no error", ended, err)
	}
	if moved, err := holdThrottleSlot(t.Context(), filepath.Join(dir, "moved"), holds, time.Millisecond); err != nil || moved != nil {
		t.Errorf("holdThrottleSlot() of a directory that is gone = %v, %v; want no slot and no error", moved, err)
	}
	if err := first.Release(); err != nil {
		t.Fatalf("Release() = %v", err)
	}
	again, err := holdThrottleSlot(t.Context(), dir, holds, time.Millisecond)
	if err != nil || again == nil {
		t.Fatalf("holdThrottleSlot() after the release = %v, %v; want the slot", again, err)
	}
	t.Cleanup(func() { _ = again.Release() })
}

func TestFarmBarText(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	now := time.Date(2026, 12, 13, 10, 0, 0, 0, time.Local)
	neve := farmMachine{name: "neve", dir: "/state/neve"}
	tests := []struct {
		name      string
		farmState string
		gateHost  string
		throttle  activeThrottle
		want      string
	}{
		{"UpWithItsGateHost", farmBarUp, "farm-first", activeThrottle{}, "farm up · farm-first"},
		{"DownWithAnUnreadGateHost", farmBarDown, "", activeThrottle{}, "farm down"},
		{"IdleWhileNoListenerRuns", farmBarIdle, "", activeThrottle{}, "farm idle"},
		{"AThrottleEndingTodayShowsItsTime", farmBarUp, "auto", activeThrottle{machine: neve, until: now.Add(4 * time.Hour)}, "farm up · auto · throttled to 14:00"},
		{"AThrottleEndingLaterShowsItsDay", farmBarUp, "auto", activeThrottle{machine: neve, until: now.Add(30 * time.Hour)}, "farm up · auto · throttled to Mon 16:00"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := farmBarText(tt.farmState, tt.gateHost, tt.throttle, now); got != tt.want {
				t.Errorf("farmBarText() = %q; want %q", got, tt.want)
			}
		})
	}
}
