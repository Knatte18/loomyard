// sharedrelease_integration_linux_test.go drives a farm user's server over the release its machine shares.
// The probe it runs is real, of a script that passes it.

package farmserve

import (
	"bytes"
	"crypto/ed25519"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/netdirs"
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
		// arrange shares a release for u's farm, whose pin is netkit.Signer(1).
		// script is a lym that passes the probe, and u.opts.RunnerBinary the lym the server runs.
		arrange     func(t *testing.T, u *updater, share, script string)
		wantTaken   bool
		wantRestart bool
		wantStored  uint64
		// wantUnfit says the release is left alone, with its lym put right, until the share is written anew.
		wantUnfit bool
	}{
		{"ANewerReleaseIsProbedAndPutInPlace", func(t *testing.T, _ *updater, share, script string) {
			shareOnMachine(t, share, netkit.Signer(1), sharedSerial, script)
		}, true, true, sharedSerial, false},
		{"AReleaseOfTheLymTheServerRunsIsStoredWithNoRestart", func(t *testing.T, u *updater, share, _ string) {
			shareOnMachine(t, share, netkit.Signer(1), sharedSerial, u.opts.RunnerBinary)
		}, true, false, sharedSerial, false},
		{"AReleaseOfAnotherKeyIsNotTaken", func(t *testing.T, _ *updater, share, script string) {
			shareOnMachine(t, share, netkit.Signer(2), sharedSerial, script)
		}, false, false, 0, false},
		{"AReleaseNotAboveTheStoredOneIsNotTaken", func(t *testing.T, u *updater, share, script string) {
			storeOnFarm(t, u.opts.InstallDir, script, sharedSerial+1)
			shareOnMachine(t, share, netkit.Signer(1), sharedSerial, script)
		}, false, false, sharedSerial + 1, false},
		{"ARefusedBuildIsNotTakenAgain", func(t *testing.T, u *updater, share, script string) {
			build, err := lymrelease.FileSHA256(script)
			mustDo(t, err)
			changeUpdateRecord(u.opts.InstallDir, func(record *updateRecord) {
				record.refuseRelease(build, sharedSerial, "its probe failed")
			})
			shareOnMachine(t, share, netkit.Signer(1), sharedSerial, script)
		}, false, false, 0, false},
		{"ALymThatDoesNotMatchItsManifestIsNotTaken", func(t *testing.T, _ *updater, share, script string) {
			shareOnMachine(t, share, netkit.Signer(1), sharedSerial, script)
			mustDo(t, os.WriteFile(filepath.Join(share, netdirs.ReleaseShareLymName), []byte("another lym"), 0o755))
		}, false, false, 0, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			installDir, share := t.TempDir(), t.TempDir()
			u := updaterIn(t, installDir)
			u.opts.ReleaseShare = share
			u.opts.RunnerBinary = filepath.Join(installDir, "own-lymfarm")
			mustDo(t, os.WriteFile(u.opts.RunnerBinary, []byte("own lym"), 0o700))
			ownID, err := lymrelease.FileSHA256(u.opts.RunnerBinary)
			mustDo(t, err)
			u.opts.BuildID = ownID
			u.releases = newReleaseStore(installDir, ownID)
			pinRelease(t, installDir, netkit.Signer(1))
			restarted := make(chan string, 1)
			u.restart = func(binary string) { restarted <- binary }
			script := scriptRunner(t, "echo "+strconv.Itoa(u.opts.HandshakeVersion))
			tt.arrange(t, u, share, script)

			if taken := u.takeShared(); taken != tt.wantTaken {
				t.Fatalf("takeShared() = %v; want %v", taken, tt.wantTaken)
			}

			if tt.wantRestart {
				installed := filepath.Join(installDir, netdirs.FarmServerName)
				if got := awaited(t, restarted, "restart as the shared lym"); got != installed {
					t.Errorf("restart(%q); want %q", got, installed)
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
				awaited(t, restarted, "restart as the shared lym")
			}
		})
	}
}
