// units_test.go checks how the user units are read and when a start goes through one, over recorded systemd answers.

package farmserve_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"github.com/Knatte18/lymnet/farmserve"
	"github.com/Knatte18/lymnet/internal/filelock"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/testkit/farmkit"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

// recordedUnits returns the units of a booted machine whose systemd manager is the recorded one.
func recordedUnits(t *testing.T, systemd *farmkit.Systemd) farmserve.UserUnits {
	t.Helper()
	return farmserve.UserUnits{Dir: t.TempDir(), Booted: func() bool { return true }, Run: systemd.Run}
}

func TestUserUnitsReadEveryRecordedState(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	ctx := context.Background()
	const unit = netdirs.PeerServiceUnitName

	states := []struct {
		recording string
		want      farmserve.UnitState
	}{
		{"not-found", farmserve.UnitState{}},
		{"disabled", farmserve.UnitState{Loaded: true}},
		{"enabled-inactive", farmserve.UnitState{Loaded: true, Enabled: true}},
		{"active", farmserve.UnitState{Loaded: true, Enabled: true, Active: true}},
	}
	for _, tt := range states {
		systemd := farmkit.NewSystemd(t)
		systemd.SetState(unit, tt.recording)
		got, err := recordedUnits(t, systemd).State(ctx, unit)
		if err != nil || got != tt.want {
			t.Errorf("State over %s = %+v, %v; want %+v", tt.recording, got, err, tt.want)
		}
	}

	unreachable := farmkit.NewSystemd(t)
	unreachable.NoBus()
	if _, err := recordedUnits(t, unreachable).State(ctx, unit); !errors.Is(err, farmserve.ErrNoUserBus) {
		t.Errorf("State with no bus = %v; want ErrNoUserBus", err)
	}

	systemd := farmkit.NewSystemd(t)
	units := recordedUnits(t, systemd)
	// The first call reads no lingering and enables it, and the second reads it enabled.
	for range 2 {
		if lingers, err := units.KeepLinger(ctx, "operator"); err != nil || !lingers {
			t.Errorf("KeepLinger = %v, %v; want true", lingers, err)
		}
	}
	wantCalls := []string{
		"loginctl show-user operator --property=Linger",
		"loginctl enable-linger operator",
		"loginctl show-user operator --property=Linger",
	}
	if !slices.Equal(systemd.Calls, wantCalls) {
		t.Errorf("KeepLinger twice ran %q; want %q", systemd.Calls, wantCalls)
	}
	away := farmkit.NewSystemd(t)
	away.LogOut()
	if lingers, err := recordedUnits(t, away).KeepLinger(ctx, "operator"); err != nil || !lingers {
		t.Errorf("KeepLinger of a user with no session = %v, %v; want true", lingers, err)
	}

	refusing := farmkit.NewSystemd(t)
	refusing.RefuseLinger()
	if lingers, err := recordedUnits(t, refusing).KeepLinger(ctx, "operator"); err != nil || lingers {
		t.Errorf("KeepLinger refused = %v, %v; want false and no error", lingers, err)
	}
}

func TestUnitStartsChooseTheUnitOrTheDirectStart(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	const server, service = netdirs.OwnFarmServerUnitName, netdirs.PeerServiceUnitName
	serverStarted := "systemctl --user start " + server
	serviceStarted := "systemctl --user start " + service
	serverStopped := "systemctl --user disable --now " + server
	refusal := errors.New("the machine fails a start probe")

	// counts is how often each seam ran.
	type counts struct{ probes, probesAheadOfUnit, serverSpawns, serviceSpawns int }
	tests := []struct {
		name        string
		peerService bool
		// stop stops the farm server in place of a start.
		stop bool
		unit string
		// kept says the server's unit file is the one this lym writes, and no file of it is kept otherwise.
		kept      bool
		noBus     bool
		notBooted bool
		pidFile   bool
		// commandLine is what the pid file's process was started with; nil reads this test process's own.
		commandLine []string
		lockHeld    bool
		probeErr    error
		want        farmserve.StartOutcome
		wantErr     error
		wantCounts  counts
		// wantCall is the one call that starts or stops a unit, empty for none.
		wantCall string
	}{
		{name: "ActiveServerUnit", unit: "active", want: farmserve.StartOutcome{Running: true}},
		{
			name: "ServerOutsideItsUnit", unit: "enabled-inactive", pidFile: true,
			commandLine: []string{"/opt/lym", "farm", "serve", "-own-user", "-own-user-entered"},
			want:        farmserve.StartOutcome{Running: true, Outside: true, PID: os.Getpid()},
		},
		{
			name: "PidFileNamingAnotherProgram", unit: "enabled-inactive", pidFile: true,
			wantCounts: counts{probes: 1}, wantCall: serverStarted,
		},
		{
			name: "LoadedServerUnitThatLimitsSwap", unit: "enabled-inactive", kept: true,
			wantCounts: counts{probes: 1, probesAheadOfUnit: 1}, wantCall: serverStarted,
		},
		{
			name: "FailingProbe", unit: "enabled-inactive", probeErr: refusal,
			wantErr: refusal, wantCounts: counts{probes: 1},
		},
		{name: "ServerWithNoBus", noBus: true, wantCounts: counts{serverSpawns: 1}},
		{name: "ServerWithNoSystemd", notBooted: true, wantCounts: counts{serverSpawns: 1}},
		{name: "StopOfAnActiveServerUnit", stop: true, unit: "active", wantCall: serverStopped},
		{name: "StopWithNoServer", stop: true, unit: "enabled-inactive"},
		{name: "LoadedServiceUnit", peerService: true, unit: "enabled-inactive", wantCall: serviceStarted},
		{
			name: "ServiceOutsideItsUnit", peerService: true, unit: "enabled-inactive", lockHeld: true,
			want: farmserve.StartOutcome{Running: true, Outside: true},
		},
		{name: "ServiceWithNoBus", peerService: true, noBus: true, wantCounts: counts{serviceSpawns: 1}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			systemd := farmkit.NewSystemd(t)
			name := server
			if tt.peerService {
				name = service
			}
			if tt.unit != "" {
				systemd.SetState(name, tt.unit)
			}
			if tt.noBus {
				systemd.NoBus()
			}
			units := recordedUnits(t, systemd)
			units.Booted = func() bool { return !tt.notBooted }
			if tt.kept {
				if _, err := units.Keep(context.Background(), farmserve.OwnUserServerUnit("/opt/lym", nil)); err != nil {
					t.Fatal(err)
				}
			}
			state := t.TempDir()
			if tt.pidFile {
				installDir := filepath.Join(state, netdirs.OwnFarmInstallDirName)
				if err := os.MkdirAll(installDir, 0o755); err != nil {
					t.Fatal(err)
				}
				pid := []byte(strconv.Itoa(os.Getpid()) + "\n")
				if err := os.WriteFile(filepath.Join(installDir, netdirs.FarmServerPidName), pid, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if tt.lockHeld {
				peersDir := filepath.Join(state, netdirs.PeersDirName)
				if err := os.MkdirAll(peersDir, 0o755); err != nil {
					t.Fatal(err)
				}
				lock, err := filelock.Acquire(filepath.Join(peersDir, netdirs.PeerServiceLockName))
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = lock.Release() })
			}
			var ran counts
			starts := farmserve.UnitStarts{
				Units: units, Lym: "/opt/lym", StateDir: state,
				Probe: func(_ string, flags ...string) error {
					ran.probes++
					if slices.Contains(flags, farmserve.AheadOfUnitFlag) {
						ran.probesAheadOfUnit++
					}
					return tt.probeErr
				},
				SpawnOwnUser: func(string, string) (bool, error) {
					ran.serverSpawns++
					return false, nil
				},
				SpawnPeerService: func(string, string) error {
					ran.serviceSpawns++
					return nil
				},
			}
			if tt.commandLine != nil {
				starts.CommandLine = func(int) []string { return tt.commandLine }
			}
			act := starts.OwnUserServer
			switch {
			case tt.peerService:
				act = starts.PeerService
			case tt.stop:
				act = func(ctx context.Context) (farmserve.StartOutcome, error) {
					return farmserve.StartOutcome{}, starts.StopOwnUserServer(ctx)
				}
			}

			got, err := act(context.Background())

			if !errors.Is(err, tt.wantErr) || got != tt.want {
				t.Errorf("outcome = %+v, %v; want %+v, %v", got, err, tt.want, tt.wantErr)
			}
			if ran != tt.wantCounts {
				t.Errorf("seams ran %+v; want %+v", ran, tt.wantCounts)
			}
			var called string
			for _, call := range systemd.Calls {
				if call == serverStarted || call == serviceStarted || call == serverStopped {
					called = call
				}
			}
			if called != tt.wantCall {
				t.Errorf("unit call = %q; want %q", called, tt.wantCall)
			}
		})
	}
}
