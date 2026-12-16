// release_test.go covers the farm's pin, its stored and earlier release, its refused releases and the repin.

package farmserve

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/lymrelease"
	"github.com/Knatte18/loomyard/internal/testkit/farmkit"
	"github.com/Knatte18/loomyard/internal/testkit/releasekit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// encodedKey returns the public key of signer as a frame carries it.
func encodedKey(signer ed25519.PrivateKey) string {
	return base64.StdEncoding.EncodeToString(signer.Public().(ed25519.PublicKey))
}

// pinRelease writes signer's key as the pin of installDir.
func pinRelease(t *testing.T, installDir string, signer ed25519.PrivateKey) {
	t.Helper()
	releasekit.Pin(t, lymrelease.Machine{Dirs: releaseDirs(installDir)}, signer)
}

// storeRelease writes into dir a release signed by signer whose lym holds lym, and returns that lym's SHA-256.
func storeRelease(t *testing.T, dir string, signer ed25519.PrivateKey, serial uint64, lym string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "lym")
	mustDo(t, os.WriteFile(path, []byte(lym), 0o600))
	ref, pluginTar := releasekit.Plugin(t, "plugin")
	signed := releasekit.Release(t, signer, serial, "commit", path, ref, pluginTar)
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
	tiergate.Require(t, 0)
	t.Parallel()
	signer, other := releasekit.Signer(1), releasekit.Signer(2)
	refusedEntry := refusedBuild{Build: strings.Repeat("c", 64), Cause: "cause", Serial: 30}
	// farm returns a connection of a farm over an empty install directory, with the caller's end.
	farm := func(t *testing.T) (*connection, *farmwire.Conn, *updater, string) {
		t.Helper()
		installDir := t.TempDir()
		u := updaterIn(t, installDir)
		farmEnd, callerEnd := callerPair(t)
		c := connectionOn(farmEnd, &machine{toolchains: t.TempDir()})
		c.dialer.updates = u
		return c, callerEnd, u, installDir
	}
	helloOf := func(u *updater) farmwire.Hello {
		var hello farmwire.Hello
		u.releases.hello(&hello, 0)
		return hello
	}

	t.Run("TheFirstReportedKeyIsPinned", func(t *testing.T) {
		t.Parallel()
		c, _, u, _ := farm(t)

		farmFrame(t, c, farmwire.FrameReleaseHeld, farmwire.ReleaseHeld{Machine: "desk", PublicKey: encodedKey(signer)})

		if hello := helloOf(u); hello.ReleasePin != encodedKey(signer) || hello.ReleasePinMachine != "desk" {
			t.Errorf("Hello pin = %q of %q; want %q of %q", hello.ReleasePin, hello.ReleasePinMachine, encodedKey(signer), "desk")
		}
	})

	t.Run("ACallerOfAnotherKeyIsRefusedRuns", func(t *testing.T) {
		t.Parallel()
		c, callerEnd, _, installDir := farm(t)
		pinRelease(t, installDir, signer)

		farmFrame(t, c, farmwire.FrameReleaseHeld, farmwire.ReleaseHeld{Machine: "lap", PublicKey: encodedKey(other)})

		var state farmwire.ProvisionState
		frame := receiveEach(t, callerEnd, farmwire.FrameProvisionState)[farmwire.FrameProvisionState]
		mustDo(t, json.Unmarshal(frame.Body, &state))
		c.dialer.running.Wait()
		if state.Ready || !strings.Contains(state.Down, encodedKey(signer)) || !strings.Contains(state.Down, encodedKey(other)) {
			t.Errorf("provision state = %+v; want it down with a cause naming both keys", state)
		}
	})

	t.Run("AnOwnUserFarmKeepsToTheKeyItsMachineTrusts", func(t *testing.T) {
		t.Parallel()
		c, callerEnd, u, _ := farm(t)
		receiver := releasekit.Machine(t, "lym")
		releasekit.Pin(t, receiver, signer)
		u.opts.OwnUser = &OwnUser{Release: receiver}
		u.releases.machine = &receiver
		retry := make(chan time.Time)
		var retryAfter atomic.Int64
		c.dialer.opts.Now = time.Now
		c.dialer.opts.After = func(wait time.Duration) <-chan time.Time {
			retryAfter.Store(int64(wait))
			return retry
		}

		farmFrame(t, c, farmwire.FrameRepin, farmwire.Repin{Machine: "lap", PublicKey: encodedKey(other)})
		farmFrame(t, c, farmwire.FrameReleaseHeld, farmwire.ReleaseHeld{Machine: "lap", PublicKey: encodedKey(other)})

		var state farmwire.ProvisionState
		frame := receiveEach(t, callerEnd, farmwire.FrameProvisionState)[farmwire.FrameProvisionState]
		mustDo(t, json.Unmarshal(frame.Body, &state))
		close(retry)
		c.dialer.running.Wait()
		// The farm hears of no change of its machine's trust, so the connection closes for the caller to be judged anew.
		if retryAfter.Load() <= 0 {
			t.Fatal("the refused caller's connection is never closed; want a close after the retry span")
		}
		if _, err := farmkit.Receive(t, callerEnd); err == nil {
			t.Error("Receive() after the retry span = nil error; want the connection closed")
		}
		if state.Ready || !strings.Contains(state.Down, encodedKey(signer)) || !strings.Contains(state.Down, encodedKey(other)) {
			t.Errorf("provision state = %+v; want it down with a cause naming both keys", state)
		}
		if pin, _, err := lymrelease.ReadPin(receiver.Dirs); err != nil || !pin.PublicKey.Equal(signer.Public()) {
			t.Errorf("the machine's pin after a caller's repin = %+v, %v; want the operator's kept", pin, err)
		}
	})

	t.Run("ARepinToThePinnedKeyKeepsTheRecords", func(t *testing.T) {
		t.Parallel()
		c, _, _, installDir := farm(t)
		pinRelease(t, installDir, signer)
		release := releaseDirs(installDir).ReleaseDir()
		storeRelease(t, release, signer, 20, "lym")
		changeUpdateRecord(installDir, func(record *updateRecord) { record.Refused = []refusedBuild{refusedEntry} })

		farmFrame(t, c, farmwire.FrameRepin, farmwire.Repin{Machine: "desk", PublicKey: encodedKey(signer)})

		refused := readUpdateRecord(installDir).Refused
		if got := storedSerial(t, release); got != 20 || !slices.Equal(refused, []refusedBuild{refusedEntry}) {
			t.Errorf("stored serial = %d, refused = %v; want 20 and %v", got, refused, refusedEntry)
		}
	})

	t.Run("ARepinToAnotherKeyDropsTheOldKeysRecords", func(t *testing.T) {
		t.Parallel()
		c, callerEnd, u, installDir := farm(t)
		pinRelease(t, installDir, signer)
		release := releaseDirs(installDir).ReleaseDir()
		u.releases = newReleaseStore(installDir, storeRelease(t, release, signer, 20, "lym"))
		changeUpdateRecord(installDir, func(record *updateRecord) { record.Refused = []refusedBuild{refusedEntry} })
		closed := closedBy(callerEnd)

		farmFrame(t, c, farmwire.FrameRepin, farmwire.Repin{Machine: "lap", PublicKey: encodedKey(other)})

		awaited(t, closed, "close of the caller's connection")
		hello, refused := helloOf(u), readUpdateRecord(installDir).Refused
		if got := storedSerial(t, release); got != 0 || len(refused) != 0 {
			t.Errorf("stored serial = %d, refused = %v; want the release and the entries gone", got, refused)
		}
		if hello.ReleasePin != encodedKey(other) || hello.ReleaseRunning != 0 {
			t.Errorf("Hello = pin %q, running %d; want pin %q and no running release",
				hello.ReleasePin, hello.ReleaseRunning, encodedKey(other))
		}
	})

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
			previous := filepath.Join(installDir, lymdirs.FarmPreviousServerName)
			mustDo(t, os.WriteFile(previous, []byte(tt.binary), 0o600))

			u.connected()

			_, err := os.Stat(previous)
			kept, record := err == nil, storedSerial(t, previousReleaseDir(installDir)) != 0
			if kept != tt.wantKept || record != tt.wantKept {
				t.Errorf("previous binary kept %v, its record %v; want %v for both", kept, record, tt.wantKept)
			}
		})
	}

	t.Run("AReleaseBelowTheStoredOneIsNotStored", func(t *testing.T) {
		t.Parallel()
		installDir := t.TempDir()
		pinRelease(t, installDir, signer)
		release := releaseDirs(installDir).ReleaseDir()
		storeRelease(t, release, signer, 30, "newer lym")
		lower := filepath.Join(t.TempDir(), "release")
		storeRelease(t, lower, signer, 20, "lym")
		signed, _, err := lymrelease.ReadRelease(lower)
		mustDo(t, err)
		incoming := &incomingRelease{signed: signed, tarPath: filepath.Join(lower, lymdirs.ReleasePluginTarFileName)}

		err = newReleaseStore(installDir, "").store(incoming, false)

		if got := storedSerial(t, release); err == nil || got != 30 {
			t.Errorf("store() error = %v, stored serial = %d; want an error and the stored 30", err, got)
		}
	})

	t.Run("ARepinRefusesTheOtherCallersOfTheOldKeyAndClosesThoseItRefused", func(t *testing.T) {
		t.Parallel()
		c, callerEnd, u, installDir := farm(t)
		pinRelease(t, installDir, signer)
		// reporting returns the caller's end of another connection, followed as a served one is, that reported key.
		// It returns the causes the farm sends that caller and the close of its connection.
		reporting := func(key ed25519.PrivateKey) (<-chan string, <-chan struct{}) {
			farmEnd, callerEnd := callerPair(t)
			followed := connectionOn(farmEnd, &machine{toolchains: t.TempDir()})
			followed.dialer.updates = u
			ctx, cancel := context.WithCancel(context.Background())
			followed.ctx = ctx
			changed, unwatch := u.releases.watch()
			var following sync.WaitGroup
			following.Go(func() { followed.followRecords(changed) })
			t.Cleanup(func() {
				cancel()
				following.Wait()
				unwatch()
			})
			causes, closed := make(chan string, 1), make(chan struct{})
			go func() {
				defer close(closed)
				for {
					frame, err := callerEnd.Receive()
					if err != nil {
						return
					}
					var state farmwire.ProvisionState
					if frame.Type == farmwire.FrameProvisionState && json.Unmarshal(frame.Body, &state) == nil {
						causes <- state.Down
					}
				}
			}()
			farmFrame(t, followed, farmwire.FrameReleaseHeld, farmwire.ReleaseHeld{Machine: "lap", PublicKey: encodedKey(key)})
			return causes, closed
		}
		oldKey, _ := reporting(signer)
		newKey, newKeyClosed := reporting(other)
		awaited(t, newKey, "refusal of the caller of another key")
		repinnerClosed := closedBy(callerEnd)

		farmFrame(t, c, farmwire.FrameRepin, farmwire.Repin{Machine: "desk", PublicKey: encodedKey(other)})

		awaited(t, repinnerClosed, "close of the repinning caller's connection")
		if cause := awaited(t, oldKey, "refusal of the caller of the old key"); !strings.Contains(cause, encodedKey(other)) {
			t.Errorf("cause = %q; want it to name the new pin", cause)
		}
		awaited(t, newKeyClosed, "close of the caller whose key is now pinned")
	})

	t.Run("TheHelloNamesOnlyTheRefusalsAboveTheRunningRelease", func(t *testing.T) {
		t.Parallel()
		installDir := t.TempDir()
		pinRelease(t, installDir, signer)
		build := storeRelease(t, releaseDirs(installDir).ReleaseDir(), signer, 20, "lym")
		changeUpdateRecord(installDir, func(record *updateRecord) {
			record.refuseRelease(strings.Repeat("a", 64), 10, "older")
			record.refuseRelease(refusedEntry.Build, refusedEntry.Serial, refusedEntry.Cause)
			record.refuse(strings.Repeat("d", 64), "no release")
		})
		var hello farmwire.Hello

		newReleaseStore(installDir, build).hello(&hello, 0)

		want := []farmwire.ReleaseRefusal{{Serial: 30, Build: refusedEntry.Build, Cause: "cause"}}
		if hello.ReleaseRunning != 20 || !slices.Equal(hello.ReleaseRefused, []uint64{30}) ||
			!slices.Equal(hello.ReleaseRefusals, want) {
			t.Errorf("Hello = running %d, refused %v %v; want running 20, refused [30] %v",
				hello.ReleaseRunning, hello.ReleaseRefused, hello.ReleaseRefusals, want)
		}
	})
}
