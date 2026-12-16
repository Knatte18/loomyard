// farmthrottle_test.go covers the farm machine throttle.
// It covers which farm machine a name or a hub picks, and the throttle a hub's runs are under as the records hold it.
// It also covers the one slot a throttled machine gives this machine and the farm field of reed's status bar.

package gatecli

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// writeFarmMachineRecord writes a farm machine record named name under stateDir that lists hubs as paired.
func writeFarmMachineRecord(t *testing.T, stateDir, name string, hubs ...string) pairedFarmMachine {
	t.Helper()
	dir := filepath.Join(stateDir, lymdirs.FarmMachinesDirName, name)
	record := farmMachine{Packages: map[string][]string{}}
	for _, hub := range hubs {
		record.Packages[hub] = nil
	}
	path := filepath.Join(dir, lymdirs.FarmMachineRecordName)
	if err := state.WriteJSON(path, path+".lock", record); err != nil {
		t.Fatalf("write the farm machine record %s: %v", path, err)
	}
	return pairedFarmMachine{name: name, dir: dir}
}

func TestPickFarmMachine(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	neve := pairedFarmMachine{name: "neve.local-2222", dir: "/state/neve.local-2222"}
	septim := pairedFarmMachine{name: "septim-2222", dir: "/state/septim-2222"}
	septimOther := pairedFarmMachine{name: "septim-2223", dir: "/state/septim-2223"}
	tests := []struct {
		name     string
		machines []pairedFarmMachine
		asked    string
		hub      []pairedFarmMachine
		want     pairedFarmMachine
		wantErr  bool
	}{
		{"NoNameTakesTheOneMachine", []pairedFarmMachine{neve}, "", nil, neve, false},
		{"NoNameTakesTheHubsMachine", []pairedFarmMachine{neve, septim}, "", []pairedFarmMachine{septim}, septim, false},
		{"NoNameAmongSeveralIsRefused", []pairedFarmMachine{neve, septim}, "", nil, pairedFarmMachine{}, true},
		{"TheFullNamePicks", []pairedFarmMachine{septim, septimOther}, "septim-2223", nil, septimOther, false},
		{"TheSSHHostPicks", []pairedFarmMachine{neve, septim}, "neve.local", nil, neve, false},
		{"AnSSHHostTwoMachinesShareIsRefused", []pairedFarmMachine{septim, septimOther}, "septim", nil, pairedFarmMachine{}, true},
		{"AnUnknownNameIsRefused", []pairedFarmMachine{neve}, "octavia", nil, pairedFarmMachine{}, true},
		{"NoMachineIsRefused", nil, "", nil, pairedFarmMachine{}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := pickFarmMachine(tt.machines, tt.asked, tt.hub)
			if (err != nil) != tt.wantErr || got != tt.want {
				t.Errorf("pickFarmMachine(%q) = %+v, %v; want %+v, error %v", tt.asked, got, err, tt.want, tt.wantErr)
			}
		})
	}
}

// TestFarmMachines_ListsEveryMachineWithItsPairingOfTheHub lists the farm machines of a temp state directory.
// A machine whose record does not read is listed with its cause.
func TestFarmMachines_ListsEveryMachineWithItsPairingOfTheHub(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	stateDir := t.TempDir()
	if got, err := FarmMachines(stateDir, "/hubs/a"); err != nil || len(got) != 0 {
		t.Errorf("FarmMachines() with no machine = %+v, %v; want none", got, err)
	}
	neve := writeFarmMachineRecord(t, stateDir, "neve.local-2222", "/hubs/a")
	septim := writeFarmMachineRecord(t, stateDir, "septim-2223", "/hubs/b")
	unread := writeFarmMachineRecord(t, stateDir, "octavia-2222", "/hubs/a")
	if err := os.WriteFile(filepath.Join(unread.dir, lymdirs.FarmMachineRecordName), []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := FarmMachines(stateDir, "/hubs/a")
	if err != nil || len(got) != 3 {
		t.Fatalf("FarmMachines(a) = %+v, %v; want three machines", got, err)
	}
	want := []FarmMachine{
		{Name: neve.name, Dir: neve.dir, SSHHost: "neve.local", SSHPort: "2222", PairedWithHub: true},
		{Name: unread.name, Dir: unread.dir, SSHHost: "octavia", SSHPort: "2222", RecordCause: got[1].RecordCause},
		{Name: septim.name, Dir: septim.dir, SSHHost: "septim", SSHPort: "2223"},
	}
	if !reflect.DeepEqual(got, want) || got[1].RecordCause == "" {
		t.Errorf("FarmMachines(a) = %+v; want %+v, the unread record with its cause", got, want)
	}
}

// TestHubThrottle_FollowsTheRecordOfTheHubsFarmMachine sets, lists and ends a throttle.
// It reads and writes the records under a temp state directory.
// A hub is under its own farm machine's throttle alone, and a throttle past its end holds no more.
func TestHubThrottle_FollowsTheRecordOfTheHubsFarmMachine(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	stateDir := t.TempDir()
	neve := writeFarmMachineRecord(t, stateDir, "neve.local-2222", "/hubs/a")
	writeFarmMachineRecord(t, stateDir, "septim-2222", "/hubs/b")
	now := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	until := now.Add(4 * time.Hour)
	const (
		neveAt   = "ssh://lymfarm@neve.local:2222"
		septimAt = "ssh://lymfarm@septim:2222"
		brokenAt = "ssh://lymfarm@0broken:2222"
	)

	if _, err := setFarmThrottle(stateDir, "/hubs/a", "", until); err != nil {
		t.Fatalf("setFarmThrottle() inside the hub = %v; want it to pick the hub's farm machine", err)
	}
	if got, err := hubThrottle(stateDir, "/hubs/a", neveAt, now); err != nil || !reflect.DeepEqual(got, activeThrottle{machine: neve, until: until}) {
		t.Errorf("hubThrottle(a, neve) = %+v, %v; want neve's throttle until %s", got, err, until)
	}
	if got, err := hubThrottle(stateDir, "/hubs/a", septimAt, now); err != nil || got.on() {
		t.Errorf("hubThrottle(a, septim) = %+v, %v; want none, since a is paired with no machine at that destination", got, err)
	}
	if got, err := hubThrottle(stateDir, "/hubs/b", septimAt, now); err != nil || got.on() {
		t.Errorf("hubThrottle(b) = %+v, %v; want none, since b's farm machine is not throttled", got, err)
	}
	if got, err := hubThrottle(stateDir, "/hubs/a", neveAt, until); err != nil || got.on() {
		t.Errorf("hubThrottle(a) at the throttle's end = %+v, %v; want none", got, err)
	}
	wantListed := []map[string]any{
		{"machine": "neve.local-2222", "throttled": true, "until": until.Format(time.RFC3339)},
		{"machine": "septim-2222", "throttled": false},
	}
	if got, err := farmThrottles(stateDir, now); err != nil || !reflect.DeepEqual(got, wantListed) {
		t.Errorf("farmThrottles() = %v, %v; want %v", got, err, wantListed)
	}

	if _, err := setFarmThrottle(stateDir, "", "neve.local", time.Time{}); err != nil {
		t.Fatalf("setFarmThrottle() off = %v", err)
	}
	if got, err := hubThrottle(stateDir, "/hubs/a", neveAt, now); err != nil || got.on() {
		t.Errorf("hubThrottle(a) after off = %+v, %v; want none", got, err)
	}

	// An unreadable record is listed with its cause and hides no other machine's throttle, and `off` rewrites it.
	broken := writeFarmMachineRecord(t, stateDir, "0broken-2222", "/hubs/a")
	if err := os.WriteFile(gateslot.FarmThrottlePath(broken.dir), []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := setFarmThrottle(stateDir, "", "neve.local", until); err != nil {
		t.Fatalf("setFarmThrottle() on = %v", err)
	}
	if got, err := hubThrottle(stateDir, "/hubs/a", neveAt, now); err != nil || got.machine != neve {
		t.Errorf("hubThrottle(a, neve) beside an unreadable record = %+v, %v; want neve's throttle and no error, since the destination names neve alone", got, err)
	}
	if got, err := hubThrottle(stateDir, "/hubs/a", brokenAt, now); err == nil || got.on() {
		t.Errorf("hubThrottle(a, broken) = %+v, %v; want none and the record's error", got, err)
	}
	if got, err := farmThrottles(stateDir, now); err != nil || len(got) != 3 || got[0]["error"] == nil {
		t.Errorf("farmThrottles() over an unreadable record = %v, %v; want it listed with an error", got, err)
	}
	if _, err := setFarmThrottle(stateDir, "", "0broken-2222", time.Time{}); err != nil {
		t.Fatalf("setFarmThrottle() off over an unreadable record = %v", err)
	}
	wantRepaired := map[string]any{"machine": "0broken-2222", "throttled": false}
	if got, err := farmThrottles(stateDir, now); err != nil || len(got) != 3 || !reflect.DeepEqual(got[0], wantRepaired) {
		t.Errorf("farmThrottles() after off = %v, %v; want %v first", got, err, wantRepaired)
	}
}

// TestHoldThrottleSlot_GivesThisMachineOneRunAtATime holds the slot once and waits a second hold out.
// A wait whose throttle ends takes no slot, and a released slot is taken again.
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
	neve := pairedFarmMachine{name: "neve.local-2222", dir: "/state/neve.local-2222"}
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
