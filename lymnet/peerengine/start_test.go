// start_test.go covers what the start step records and writes, and which root steps a machine lacks.

package peerengine_test

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

const (
	startDistro   = "Ubuntu-24.04"
	startOperator = "operator"
)

// writeSetupRecordFile writes the record of the root step whose record file is name, as the step's script leaves it.
func writeSetupRecordFile(t *testing.T, dirs peerengine.Dirs, name string, revision int, port string) {
	t.Helper()
	if err := os.MkdirAll(dirs.SetupRecordDir, 0o755); err != nil {
		t.Fatal(err)
	}
	content := fmt.Sprintf("{\"revision\":%d,\"boot\":\"boot-1\",\"port\":%q}\n", revision, port)
	if err := os.WriteFile(filepath.Join(dirs.SetupRecordDir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// stepNames returns the names of steps in order.
func stepNames(steps []peerengine.RootStep) []string {
	var names []string
	for _, step := range steps {
		names = append(names, step.Name)
	}
	return names
}

func TestStartRecordsTheModeAndPortAndNamesTheLackingRootSteps(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()

	const (
		peerStep    = peerengine.PeerSetupStepName
		windowsStep = peerengine.WindowsSetupStepName
	)
	farmUser := peerengine.StartRequest{FarmUser: true}
	farmUserInWSL := peerengine.StartRequest{FarmUser: true, WSL: true, Distro: startDistro, User: startOperator}
	noFarmUserInWSL := peerengine.StartRequest{WSL: true, Distro: startDistro, User: startOperator}

	t.Run("StartRows", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name          string
			withPolicyDir bool
			prior         func(t *testing.T, dirs peerengine.Dirs)
			request       peerengine.StartRequest
			wantMode      peerengine.Mode
			wantPort      string
			wantException bool
			wantLacking   []string
			wantPeer      bool
			wantWindows   bool
			check         func(t *testing.T, dirs peerengine.Dirs, got peerengine.StartResult)
		}{
			{name: "FarmUserMachineOffWSL", withPolicyDir: true, request: farmUser,
				wantMode: peerengine.ModeFarmUser, wantPort: "22", wantLacking: []string{peerStep}, wantPeer: true},
			{name: "FarmUserMachineInWSL", withPolicyDir: true, request: farmUserInWSL,
				wantMode: peerengine.ModeFarmUser, wantPort: "2222", wantLacking: []string{windowsStep, peerStep},
				wantPeer: true, wantWindows: true},
			{name: "WSLWithNoFarmUserAndNoModeIsTheException", request: noFarmUserInWSL,
				wantPort: "2222", wantException: true, wantLacking: []string{windowsStep}, wantWindows: true},
			{name: "ThatMachineRunAgainWithAFarmUserKeepsItsPort", withPolicyDir: true,
				prior: func(t *testing.T, dirs peerengine.Dirs) {
					if _, err := peerengine.Start(dirs, noFarmUserInWSL); err != nil {
						t.Fatalf("Start() of the exception failed: %v", err)
					}
				},
				request:  farmUserInWSL,
				wantMode: peerengine.ModeFarmUser, wantPort: "2222", wantLacking: []string{windowsStep, peerStep},
				wantPeer: true, wantWindows: true},
			{name: "SSHPortFlagWinsOverARecordedPort", withPolicyDir: true,
				prior: func(t *testing.T, dirs peerengine.Dirs) {
					if _, err := peerengine.Start(dirs, farmUser); err != nil {
						t.Fatalf("first Start() failed: %v", err)
					}
				},
				request:  peerengine.StartRequest{FarmUser: true, SSHPort: "2200"},
				wantMode: peerengine.ModeFarmUser, wantPort: "2200", wantLacking: []string{peerStep}, wantPeer: true},
			{name: "RecordOfAnEarlierBuildKeepsThePortOfItsDestination", withPolicyDir: true,
				prior: func(t *testing.T, dirs peerengine.Dirs) {
					const earlier = `{"serving_off":false,"peers":[],"ssh":"ssh://lymfarm@home.lan:2200"}`
					if err := os.MkdirAll(filepath.Dir(dirs.RecordPath()), 0o700); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(dirs.RecordPath(), []byte(earlier), 0o600); err != nil {
						t.Fatal(err)
					}
				},
				request:  farmUser,
				wantMode: peerengine.ModeFarmUser, wantPort: "2200", wantLacking: []string{peerStep}, wantPeer: true},
			{name: "PolicyIsWrittenOnceItsDirectoryIsMade",
				prior: func(t *testing.T, dirs peerengine.Dirs) {
					approveFarmPeer(t, dirs, "alpha", offerToken(t, "alpha", "home"), hubOne)
					if err := os.Mkdir(filepath.Dir(dirs.PolicyFile), 0o755); err != nil {
						t.Fatal(err)
					}
				},
				request:  farmUser,
				wantMode: peerengine.ModeFarmUser, wantPort: "22", wantLacking: []string{peerStep}, wantPeer: true,
				check: func(t *testing.T, dirs peerengine.Dirs, got peerengine.StartResult) {
					if got.Policy != peerengine.PolicyWritten {
						t.Errorf("Start() policy write = %v; want PolicyWritten", got.Policy)
					}
					policy, err := peerengine.ReadPolicy(dirs.PolicyFile)
					if err != nil {
						t.Fatalf("ReadPolicy() failed: %v", err)
					}
					if _, accepted := policy.Accepts("alpha"); !accepted {
						t.Errorf("the policy approves no peer alpha after Start(); want it written from the record")
					}
				}},
			{name: "OwnUserModeAndServeOffStayOnAMachineWithAFarmUser", withPolicyDir: true,
				prior: func(t *testing.T, dirs peerengine.Dirs) {
					if _, _, err := peerengine.SetServing(dirs, true, peerengine.ModeOwnUser, false); err != nil {
						t.Fatal(err)
					}
					if _, _, err := peerengine.SetServing(dirs, false, peerengine.ModeNone, false); err != nil {
						t.Fatal(err)
					}
				},
				request:  farmUser,
				wantMode: peerengine.ModeOwnUser, wantPort: "22", wantPeer: true,
				check: func(t *testing.T, dirs peerengine.Dirs, _ peerengine.StartResult) {
					record, err := peerengine.ReadRecord(dirs)
					if err != nil {
						t.Fatalf("ReadRecord() failed: %v", err)
					}
					if !record.ServingOff {
						t.Error("the record serves again after Start(); want a serve off kept")
					}
				}},
			{name: "OwnUserMachineInWSLHasNoWindowsStep",
				prior: func(t *testing.T, dirs peerengine.Dirs) {
					if _, _, err := peerengine.SetServing(dirs, true, peerengine.ModeOwnUser, false); err != nil {
						t.Fatal(err)
					}
				},
				request:  noFarmUserInWSL,
				wantMode: peerengine.ModeOwnUser, wantPort: "22"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				dirs := machineDirs(t, trustedSeed, tt.withPolicyDir)
				dirs.Lym = "/opt/lym"
				if tt.prior != nil {
					tt.prior(t, dirs)
				}

				got, err := peerengine.Start(dirs, tt.request)

				if err != nil {
					t.Fatalf("Start() failed: %v", err)
				}
				if got.Mode != tt.wantMode || got.Port != tt.wantPort || got.Exception != tt.wantException {
					t.Errorf("Start() = mode %q, port %q, exception %v; want %q, %q, %v",
						got.Mode, got.Port, got.Exception, tt.wantMode, tt.wantPort, tt.wantException)
				}
				if names := stepNames(got.Lacking); !slices.Equal(names, tt.wantLacking) {
					t.Errorf("Start() lacking = %q; want %q", names, tt.wantLacking)
				}
				if (got.Scripts.Peer != "") != tt.wantPeer || (got.Scripts.Windows != "") != tt.wantWindows {
					t.Errorf("Start() wrote %+v; want a peer script %v and a Windows script %v", got.Scripts, tt.wantPeer, tt.wantWindows)
				}
				if tt.check != nil {
					tt.check(t, dirs, got)
				}

				recordBefore, err := os.ReadFile(dirs.RecordPath())
				if err != nil {
					t.Fatal(err)
				}
				if _, err := peerengine.Start(dirs, tt.request); err != nil {
					t.Fatalf("second Start() failed: %v", err)
				}
				recordAfter, err := os.ReadFile(dirs.RecordPath())
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(recordBefore, recordAfter) {
					t.Errorf("the record after a second Start() = %q; want the first run's %q", recordAfter, recordBefore)
				}
			})
		}
	})

	t.Run("TheWindowsScriptLacksWhileItsRAMRootDiffersInSize", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name string
			// setMB is the size the record holds as set, 0 for none.
			setMB, recordedMB int64
			wantLacking       []string
			// wantReason is what the Windows step's reason holds, "" for no step.
			wantReason string
		}{
			// 48 GB less 4 slots of 2048 and 4096 for the machine.
			{"TheSizeTheMemoryCallsFor", 0, 36864, nil, ""},
			{"ASizeTheMemoryNoLongerCallsFor", 0, 16384, []string{windowsStep},
				"it last mounted a RAM root of 16384 MB and this machine calls for 36864 MB"},
			{"ASizeWithinTheTolerance", 0, 36764, nil, ""},
			{"TheSizeSet", 40000, 40000, nil, ""},
			{"ASizeSetWithinTheTolerance", 40000, 39900, []string{windowsStep},
				"it last mounted a RAM root of 39900 MB and this machine calls for 40000 MB"},
			{"ASizeSetSinceTheScriptRan", 40000, 36864, []string{windowsStep},
				"it last mounted a RAM root of 36864 MB and this machine calls for 40000 MB"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				dirs := machineDirs(t, trustedSeed, false)
				dirs.Lym = "/opt/lym"
				dirs.MemInfo = writeMemInfo(t, "MemTotal:       50331648 kB\n")
				record := fmt.Sprintf(`{"ssh_port":"2222","ram_root_mb":%d,"peers":[{"name":"alpha","mode":"farm-user","slots":4,`+
					`"hubs":[{"origin":"%s","port":42100}]}]}`, tt.setMB, hubOne)
				if err := os.MkdirAll(filepath.Dir(dirs.RecordPath()), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(dirs.RecordPath(), []byte(record), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.MkdirAll(dirs.SetupRecordDir, 0o755); err != nil {
					t.Fatal(err)
				}
				setup := fmt.Sprintf(`{"revision":%d,"port":"2222","ram_root_mb":%d}`, peerengine.WindowsSetupRevision, tt.recordedMB)
				if err := os.WriteFile(filepath.Join(dirs.SetupRecordDir, netdirs.WindowsSetupRecordName), []byte(setup), 0o644); err != nil {
					t.Fatal(err)
				}

				got, err := peerengine.Start(dirs, noFarmUserInWSL)

				if err != nil {
					t.Fatalf("Start() failed: %v", err)
				}
				if names := stepNames(got.Lacking); !slices.Equal(names, tt.wantLacking) {
					t.Errorf("Start() lacking = %q; want %q", names, tt.wantLacking)
				}
				if tt.wantReason != "" && len(got.Lacking) == 1 && got.Lacking[0].Reason != tt.wantReason {
					t.Errorf("the Windows step's reason = %q; want %q", got.Lacking[0].Reason, tt.wantReason)
				}
			})
		}
	})

	t.Run("StartRefusesAPortOutsideTheRange", func(t *testing.T) {
		t.Parallel()
		dirs := machineDirs(t, trustedSeed, true)
		dirs.Lym = "/opt/lym"
		if _, err := peerengine.Start(dirs, peerengine.StartRequest{FarmUser: true, SSHPort: "70000"}); err == nil {
			t.Error("Start() with --ssh-port 70000 error = nil; want a refusal")
		}
	})

	t.Run("ApprovedHubPackagesReachTheRootStep", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name        string
			packages    string
			wantLacking []string
			// wantRefused is set where the record names a package which is no Debian package name.
			wantRefused bool
		}{
			{"APackageDpkgLacks", `,"packages":["libssl-dev"]`, []string{peerStep}, false},
			{"NoPackage", "", nil, false},
			{"AShellWord", `,"packages":["git;reboot"]`, nil, true},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				dirs := machineDirs(t, trustedSeed, true)
				dirs.Lym = "/opt/lym"
				writeSetupRecordFile(t, dirs, netdirs.PeerSetupRecordName, peerengine.PeerSetupRevision, "22")
				dirs.DpkgStatus = filepath.Join(t.TempDir(), "status")
				status := "Package: openssh-server\nStatus: install ok installed\n\n" +
					"Package: git\nStatus: install ok installed\n\nPackage: tmux\nStatus: install ok installed\n\n"
				if err := os.WriteFile(dirs.DpkgStatus, []byte(status), 0o644); err != nil {
					t.Fatal(err)
				}
				record := `{"mode":"farm-user","ssh_port":"22","peers":[{"name":"alpha","mode":"farm-user","slots":1,` +
					`"hubs":[{"origin":"` + hubOne + `","port":42100` + tt.packages + `}]}]}`
				if err := os.MkdirAll(filepath.Dir(dirs.RecordPath()), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(dirs.RecordPath(), []byte(record), 0o600); err != nil {
					t.Fatal(err)
				}

				got, err := peerengine.Start(dirs, farmUser)

				if tt.wantRefused {
					if err == nil || !strings.Contains(err.Error(), "alpha") || !strings.Contains(err.Error(), hubOne) {
						t.Errorf("Start() error = %v; want a refusal naming peer alpha and hub %s", err, hubOne)
					}
					if _, err := os.Stat(dirs.SetupScriptPath()); !errors.Is(err, fs.ErrNotExist) {
						t.Errorf("stat of the peer setup script = %v; want none written", err)
					}
					return
				}
				if err != nil {
					t.Fatalf("Start() failed: %v", err)
				}
				if names := stepNames(got.Lacking); !slices.Equal(names, tt.wantLacking) {
					t.Errorf("Start() lacking = %q; want %q", names, tt.wantLacking)
				}
				script, err := os.ReadFile(got.Scripts.Peer)
				if err != nil {
					t.Fatal(err)
				}
				if installs := strings.Contains(string(script), "'libssl-dev'"); installs != (tt.packages != "") {
					t.Errorf("the peer setup script installs libssl-dev = %v; want %v", installs, tt.packages != "")
				}
			})
		}
	})

	t.Run("LackingRows", func(t *testing.T) {
		t.Parallel()
		const allPackages = "Package: openssh-server\nStatus: install ok installed\n\n" +
			"Package: git\nStatus: install ok installed\n\n" +
			"Package: tmux\nStatus: install ok installed\n\n"
		const withoutTmux = "Package: openssh-server\nStatus: install ok installed\n\n" +
			"Package: git\nStatus: install ok installed\n\n"
		tests := []struct {
			name         string
			peerRevision int
			peerPort     string
			winRevision  int
			winPort      string
			dpkg         string
			want         []string
		}{
			{"RecordsAtTheCurrentRevisionsAndPortNameNothing",
				peerengine.PeerSetupRevision, "2222", peerengine.WindowsSetupRevision, "2222", allPackages, nil},
			{"PeerRecordBelowItsRevision",
				peerengine.PeerSetupRevision - 1, "2222", peerengine.WindowsSetupRevision, "2222", allPackages, []string{peerStep}},
			{"WindowsRecordBelowItsRevision",
				peerengine.PeerSetupRevision, "2222", peerengine.WindowsSetupRevision - 1, "2222", allPackages, []string{windowsStep}},
			{"ARecordAtAnotherPortNamesBothSteps",
				peerengine.PeerSetupRevision, "22", peerengine.WindowsSetupRevision, "22", allPackages, []string{windowsStep, peerStep}},
			{"DpkgLackingTmuxNamesThePeerScript",
				peerengine.PeerSetupRevision, "2222", peerengine.WindowsSetupRevision, "2222", withoutTmux, []string{peerStep}},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				dirs := machineDirs(t, trustedSeed, true)
				writeSetupRecordFile(t, dirs, netdirs.PeerSetupRecordName, tt.peerRevision, tt.peerPort)
				writeSetupRecordFile(t, dirs, netdirs.WindowsSetupRecordName, tt.winRevision, tt.winPort)
				dirs.DpkgStatus = filepath.Join(t.TempDir(), "status")
				if err := os.WriteFile(dirs.DpkgStatus, []byte(tt.dpkg), 0o644); err != nil {
					t.Fatal(err)
				}
				record := peerengine.Record{Mode: peerengine.ModeFarmUser, SSHPort: "2222"}

				got, err := peerengine.LackingRootSteps(dirs, record, startDistro)

				if err != nil {
					t.Fatalf("LackingRootSteps() failed: %v", err)
				}
				if names := stepNames(got); !slices.Equal(names, tt.want) {
					t.Errorf("LackingRootSteps() = %q; want %q", names, tt.want)
				}
			})
		}
	})
}
