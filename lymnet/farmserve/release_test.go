// release_test.go covers the release key a farm holds its callers to, its stored and earlier release and its refusals.

package farmserve

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/testkit/farmkit"
	"github.com/Knatte18/lymnet/testkit/netkit"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

// encodedKey returns the public key of signer as a frame carries it.
func encodedKey(signer ed25519.PrivateKey) string {
	return base64.StdEncoding.EncodeToString(signer.Public().(ed25519.PublicKey))
}

// storeRelease writes into dir a release signed by signer whose lym holds lym, and returns that lym's SHA-256.
func storeRelease(t *testing.T, dir string, signer ed25519.PrivateKey, serial uint64, lym string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "lym")
	mustDo(t, os.WriteFile(path, []byte(lym), 0o600))
	ref, pluginTar := netkit.Plugin(t, "plugin")
	signed := netkit.Release(t, signer, serial, "commit", path, ref, pluginTar)
	mustDo(t, os.MkdirAll(dir, 0o700))
	mustDo(t, lymrelease.WriteRelease(dir, signed, bytes.NewReader(pluginTar)))
	sum, err := lymrelease.FileSHA256(path)
	mustDo(t, err)
	return sum
}

// farmFrame has c take a frame of frameType with message as its body.
func farmFrame(t *testing.T, c *connection, frameType farmwire.FrameType, message any) {
	t.Helper()
	body, err := json.Marshal(message)
	mustDo(t, err)
	c.control(farmwire.Frame{Type: frameType, Body: body})
}

// storedSerial returns the serial of the release dir holds, 0 when it holds none.
func storedSerial(t *testing.T, dir string) uint64 {
	t.Helper()
	manifest, _, err := unverifiedRelease(dir)
	mustDo(t, err)
	return manifest.Serial
}

func TestFarmReleaseRecords(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	signer, other := netkit.Signer(1), netkit.Signer(2)
	refusedEntry := refusedBuild{Build: strings.Repeat("c", 64), Cause: "cause", Serial: 30}

	callersOfAnotherKey := []struct {
		name string
		// trust has the farm of u trust what its machine does.
		trust func(t *testing.T, u *updater)
		// wantTrusted is how the refusal names what the farm's machine trusts.
		wantTrusted string
	}{
		{"AFarmUsersServerRefusesACallerOfAnotherKeyThanItsPolicys", func(*testing.T, *updater) {}, encodedKey(signer)},
		{"AnOwnUserServerRefusesACallerOfAnotherKeyThanItsMachines", func(t *testing.T, u *updater) {
			receiver := netkit.Machine(t, "lym")
			netkit.Pin(t, receiver, signer)
			u.releases.machine = &receiver
		}, encodedKey(signer)},
		{"AFarmWhoseMachineTrustsNoKeyTakesNoneFromItsCaller", func(t *testing.T, u *updater) {
			u.releases.policyFile = filepath.Join(t.TempDir(), "missing")
		}, "no release key"},
	}
	for _, tt := range callersOfAnotherKey {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			u := updaterIn(t, t.TempDir())
			tt.trust(t, u)
			farmEnd, callerEnd := callerPair(t)
			c := connectionOn(farmEnd, &machine{toolchains: t.TempDir()})
			c.served.updates = u
			retry := make(chan time.Time)
			var retryAfter atomic.Int64
			c.served.opts.Now = time.Now
			c.served.opts.After = func(wait time.Duration) <-chan time.Time {
				retryAfter.Store(int64(wait))
				return retry
			}

			farmFrame(t, c, farmwire.FrameReleaseHeld, farmwire.ReleaseHeld{Machine: "lap", PublicKey: encodedKey(other)})

			var state farmwire.ProvisionState
			frame := receiveEach(t, callerEnd, farmwire.FrameProvisionState)[farmwire.FrameProvisionState]
			mustDo(t, json.Unmarshal(frame.Body, &state))
			close(retry)
			c.served.running.Wait()
			// The farm hears of no change of its machine's trust, so the connection closes for the caller to be judged anew.
			if retryAfter.Load() <= 0 {
				t.Fatal("the refused caller's connection is never closed; want a close after the retry span")
			}
			if _, err := farmkit.Receive(t, callerEnd); err == nil {
				t.Error("Receive() after the retry span = nil error; want the connection closed")
			}
			if state.Ready || !strings.Contains(state.Down, tt.wantTrusted) || !strings.Contains(state.Down, encodedKey(other)) {
				t.Errorf("provision state = %+v; want it down with a cause naming %q and the caller's key", state, tt.wantTrusted)
			}
		})
	}

	refusals := []struct {
		name string
		// stored and earlier are the serials of the stored and earlier release, 0 for none.
		stored, earlier uint64
		wantStored      uint64
	}{
		{"RefusingWithAnEarlierReleaseMakesItTheStoredOne", 20, 10, 10},
		{"RefusingWithNoEarlierReleaseDropsTheStoredOne", 20, 0, 0},
		{"APromotionCutShortIsCompletedAndRecordsNothing", 0, 10, 10},
	}
	for _, tt := range refusals {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			installDir := t.TempDir()
			release := releaseDirs(installDir).ReleaseDir()
			var want []refusedBuild
			if tt.stored != 0 {
				build := storeRelease(t, release, signer, tt.stored, "new lym")
				want = []refusedBuild{{Build: build, Cause: "cause", Serial: tt.stored}}
			}
			if tt.earlier != 0 {
				storeRelease(t, previousReleaseDir(installDir), signer, tt.earlier, "old lym")
			}

			mustDo(t, RefuseStoredRelease(installDir, "cause", true))

			stored, earlier := storedSerial(t, release), storedSerial(t, previousReleaseDir(installDir))
			if stored != tt.wantStored || earlier != 0 {
				t.Errorf("stored serial = %d, earlier %d; want %d and none", stored, earlier, tt.wantStored)
			}
			if refused := readUpdateRecord(installDir).Refused; !slices.Equal(refused, want) {
				t.Errorf("refused = %v; want %v", refused, want)
			}
		})
	}

	previousBinaries := []struct {
		name, binary string
		wantKept     bool
	}{
		{"TheFirstConnectionKeepsTheEarlierReleasesLym", "old lym", true},
		{"TheFirstConnectionRemovesAnotherBinary", "some other lym", false},
	}
	for _, tt := range previousBinaries {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			installDir := t.TempDir()
			u := updaterIn(t, installDir)
			u.opts.Swapped = true
			storeRelease(t, previousReleaseDir(installDir), signer, 10, "old lym")
			previous := filepath.Join(installDir, netdirs.FarmPreviousServerName)
			mustDo(t, os.WriteFile(previous, []byte(tt.binary), 0o600))

			u.connected()

			_, err := os.Stat(previous)
			kept, record := err == nil, storedSerial(t, previousReleaseDir(installDir)) != 0
			if kept != tt.wantKept || record != tt.wantKept {
				t.Errorf("previous binary kept %v, its record %v; want %v for both", kept, record, tt.wantKept)
			}
		})
	}

	storedReleases := []struct {
		name string
		// storedSigner signed the stored release of serial 30.
		storedSigner ed25519.PrivateKey
		wantStored   uint64
	}{
		{"AReleaseBelowTheStoredOneIsNotStored", signer, 30},
		{"AStoredReleaseOfAKeyNoLongerTrustedGivesWayToALowerSerial", other, 20},
	}
	for _, tt := range storedReleases {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			installDir := t.TempDir()
			release := releaseDirs(installDir).ReleaseDir()
			storeRelease(t, release, tt.storedSigner, 30, "newer lym")
			lower := filepath.Join(t.TempDir(), "release")
			storeRelease(t, lower, signer, 20, "lym")
			signed, _, err := lymrelease.ReadRelease(lower)
			mustDo(t, err)
			incoming := &incomingRelease{signed: signed, tarPath: filepath.Join(lower, netdirs.ReleasePluginTarFileName)}

			err = updaterIn(t, installDir).releases.store(incoming, false)

			if got := storedSerial(t, release); (err == nil) != (tt.wantStored == 20) || got != tt.wantStored {
				t.Errorf("store() error = %v, stored serial = %d; want the stored %d", err, got, tt.wantStored)
			}
		})
	}

	t.Run("TheHelloNamesOnlyTheRefusalsAboveTheRunningRelease", func(t *testing.T) {
		t.Parallel()
		installDir := t.TempDir()
		u := updaterIn(t, installDir)
		u.releases.buildID = storeRelease(t, releaseDirs(installDir).ReleaseDir(), signer, 20, "lym")
		changeUpdateRecord(installDir, func(record *updateRecord) {
			record.refuseRelease(strings.Repeat("a", 64), 10, "older")
			record.refuseRelease(refusedEntry.Build, refusedEntry.Serial, refusedEntry.Cause)
			record.refuse(strings.Repeat("d", 64), "no release")
		})
		var hello farmwire.Hello

		u.releases.hello(&hello, 0)

		want := []farmwire.ReleaseRefusal{{Serial: 30, Build: refusedEntry.Build, Cause: "cause"}}
		if hello.ReleaseRunning != 20 || !slices.Equal(hello.ReleaseRefused, []uint64{30}) ||
			!slices.Equal(hello.ReleaseRefusals, want) {
			t.Errorf("Hello = running %d, refused %v %v; want running 20, refused [30] %v",
				hello.ReleaseRunning, hello.ReleaseRefused, hello.ReleaseRefusals, want)
		}
	})
}
