// sharedrelease_integration_linux_test.go drives a farm user's server over the release its machine shares.
// The probe it runs is real, of a script that stands for the lym.

package farmserve

import (
	"bytes"
	"crypto/ed25519"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/filewatch"
	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/testkit/farmkit"
	"github.com/Knatte18/lymnet/testkit/netkit"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

// shareOnMachine writes into share a release with serial, signed by signer, whose lym is the file at lym, and that lym.
func shareOnMachine(t *testing.T, share string, signer ed25519.PrivateKey, serial uint64, lym string) {
	t.Helper()
	ref, pluginTar := netkit.Plugin(t, "plugin")
	signed := netkit.Release(t, signer, serial, "commit", lym, ref, pluginTar)
	mustDo(t, lymrelease.WriteRelease(share, signed, bytes.NewReader(pluginTar)))
	content, err := os.ReadFile(lym)
	mustDo(t, err)
	mustDo(t, os.WriteFile(filepath.Join(share, netdirs.ReleaseShareLymName), content, 0o755))
}

func TestAFarmUserServerTakesOnlyAVerifiedNewerSharedRelease(t *testing.T) {
	tiercheck.Require(t, 1)
	t.Parallel()
	const sharedSerial = 2
	tests := []struct {
		name string
		// arrange shares a release for u's farm, whose machine trusts netkit.Signer(1).
		// script is a lym that passes the probe, and u.opts.RunnerBinary the lym the server runs.
		arrange func(t *testing.T, u *updater, share, script string)
		// wantTaken says the server takes the release and restarts as its lym.
		wantTaken  bool
		wantStored uint64
		// wantUnfit says the release is left alone, with its lym put right, until the share is written anew.
		wantUnfit bool
		// wantPutBack says the server takes the release, cannot store it and has its own binary back in place.
		wantPutBack bool
	}{
		{"ANewerReleaseIsProbedAndPutInPlace", func(t *testing.T, _ *updater, share, script string) {
			shareOnMachine(t, share, netkit.Signer(1), sharedSerial, script)
		}, true, sharedSerial, false, false},
		{"AReleaseThatCannotBeStoredLeavesTheServersOwnBinary", func(t *testing.T, u *updater, share, script string) {
			// The probe removes the record of the trusted key, without which no release is stored.
			content, err := os.ReadFile(script)
			mustDo(t, err)
			content = append(content, "\n/bin/rm '"+u.opts.PolicyFile+"'\n"...)
			mustDo(t, os.WriteFile(script, content, 0o700))
			shareOnMachine(t, share, netkit.Signer(1), sharedSerial, script)
		}, true, 0, false, true},
		{"AReleaseOfAnotherKeyIsNotTaken", func(t *testing.T, _ *updater, share, script string) {
			shareOnMachine(t, share, netkit.Signer(2), sharedSerial, script)
		}, false, 0, false, false},
		{"AReleaseNotAboveTheStoredOneIsNotTaken", func(t *testing.T, u *updater, share, script string) {
			netkit.HoldOnFarm(t, u.opts.InstallDir, script, sharedSerial+1)
			shareOnMachine(t, share, netkit.Signer(1), sharedSerial, script)
		}, false, sharedSerial + 1, false, false},
		{"ARefusedBuildIsNotTakenAgain", func(t *testing.T, u *updater, share, script string) {
			build, err := lymrelease.FileSHA256(script)
			mustDo(t, err)
			changeUpdateRecord(u.opts.InstallDir, func(record *updateRecord) {
				record.refuseRelease(build, sharedSerial-1, "its probe failed")
			})
			shareOnMachine(t, share, netkit.Signer(1), sharedSerial, script)
		}, false, 0, false, false},
		{"ABuildRefusedForAFaultOfTheMachineIsTakenInANewerReleaseOnceMended", func(t *testing.T, u *updater, share, script string) {
			fault := filepath.Join(t.TempDir(), "fault")
			mustDo(t, os.WriteFile(fault, nil, 0o600))
			content, err := os.ReadFile(script)
			mustDo(t, err)
			content = append(content, "\nif [ -e '"+fault+"' ]; then exit "+strconv.Itoa(farmwire.ProbeMachineExit)+"; fi\n"...)
			mustDo(t, os.WriteFile(script, content, 0o700))
			shareOnMachine(t, share, netkit.Signer(1), sharedSerial-1, script)
			if !u.takeShared() {
				t.Fatal("takeShared() = false for the first release; want it taken and probed")
			}
			u.goroutines.Wait()
			mustDo(t, os.Remove(fault))
			if u.takeShared() {
				t.Fatal("takeShared() = true for the refused release itself; want only a newer one taken")
			}
			build, err := lymrelease.FileSHA256(script)
			mustDo(t, err)
			if cause := readUpdateRecord(u.opts.InstallDir).refusal(build); cause != "" {
				t.Errorf("refusal(build) = %q; want the build not refused for good", cause)
			}
			shareOnMachine(t, share, netkit.Signer(1), sharedSerial, script)
		}, true, sharedSerial, false, false},
		{"ALymThatDoesNotMatchItsManifestIsNotTaken", func(t *testing.T, _ *updater, share, script string) {
			shareOnMachine(t, share, netkit.Signer(1), sharedSerial, script)
			mustDo(t, os.WriteFile(filepath.Join(share, netdirs.ReleaseShareLymName), []byte("another lym"), 0o755))
		}, false, 0, true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			installDir, share := t.TempDir(), t.TempDir()
			u := updaterIn(t, installDir)
			u.opts.ReleaseShare = share
			installed := filepath.Join(installDir, netdirs.FarmServerName)
			u.opts.RunnerBinary = installed
			mustDo(t, os.WriteFile(installed, []byte("own lym"), 0o700))
			ownID, err := lymrelease.FileSHA256(u.opts.RunnerBinary)
			mustDo(t, err)
			u.opts.BuildID = ownID
			u.releases.buildID = ownID
			restarted := make(chan string, 1)
			u.restart = func(binary string) { restarted <- binary }
			script := farmkit.ScriptRunner(t, "echo "+strconv.Itoa(u.opts.HandshakeVersion))
			tt.arrange(t, u, share, script)
			installedChanges, err := filewatch.Watch(installDir, netdirs.FarmServerName)
			mustDo(t, err)
			t.Cleanup(func() { _ = installedChanges.Close() })

			if taken := u.takeShared(); taken != tt.wantTaken {
				t.Fatalf("takeShared() = %v; want %v", taken, tt.wantTaken)
			}

			if tt.wantPutBack {
				u.goroutines.Wait()
				if got, err := os.ReadFile(installed); err != nil || string(got) != "own lym" {
					t.Errorf("installed server = %q, %v; want the server's own binary back", got, err)
				}
				if _, err := os.Stat(filepath.Join(installDir, netdirs.FarmPreviousServerName)); !errors.Is(err, fs.ErrNotExist) {
					t.Errorf("stat of the previous binary = %v; want none, as before the update", err)
				}
			} else if tt.wantTaken {
				if got := farmkit.OutcomeOf(t, restarted); got != installed {
					t.Errorf("restart(%q); want %q", got, installed)
				}
				// A server killed at any moment must leave a binary to start the farm from.
				if event := farmkit.OutcomeOf(t, installedChanges.Events()); event.Op != "create" {
					t.Errorf("first change at the installed server's path = %q; want the new binary put over the old one, a create", event.Op)
				}
				want, err := os.ReadFile(script)
				mustDo(t, err)
				if got, err := os.ReadFile(installed); err != nil || !bytes.Equal(got, want) {
					t.Errorf("installed server = %q, %v; want the shared lym", got, err)
				}
			} else {
				if u.busy() {
					t.Error("the farm takes an update; want none pending")
				}
				leftovers, err := filepath.Glob(filepath.Join(installDir, netdirs.FarmUpdatePrefix+"*"))
				mustDo(t, err)
				if len(leftovers) != 0 {
					t.Errorf("the install directory keeps %v; want no staged file", leftovers)
				}
			}
			if got := storedSerial(t, releaseDirs(installDir).ReleaseDir()); got != tt.wantStored {
				t.Errorf("stored release's serial = %d; want %d", got, tt.wantStored)
			}

			if tt.wantUnfit {
				u.restart = func(binary string) { restarted <- binary }
				content, err := os.ReadFile(script)
				mustDo(t, err)
				mustDo(t, os.WriteFile(filepath.Join(share, netdirs.ReleaseShareLymName), content, 0o755))
				if u.takeShared() {
					t.Error("takeShared() = true before the share was written anew; want false")
				}
				shareOnMachine(t, share, netkit.Signer(1), sharedSerial, script)
				if !u.takeShared() {
					t.Fatal("takeShared() = false once the share was written anew; want true")
				}
				farmkit.OutcomeOf(t, restarted)
			}
		})
	}
}
