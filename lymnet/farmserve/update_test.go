// update_test.go covers which updates a farm refuses and how it takes and gives up an update's binary.
// It also covers what a caller of another build than the farm's is told.
// It covers how an update holds off the machine's provisions as well.

package farmserve

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/testkit/netkit"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

func TestTheUpdateRecordKeepsEachRefusedBuildWithinItsBound(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	installDir := t.TempDir()
	build := func(i int) string { return fmt.Sprintf("%064x", i) }
	for i := range maxRefusedBuilds + 1 {
		changeUpdateRecord(installDir, func(record *updateRecord) { record.refuse(build(i), fmt.Sprintf("cause %d", i)) })
	}
	changeUpdateRecord(installDir, func(record *updateRecord) { record.refuse(build(1), "cause 1 again") })

	record := readUpdateRecord(installDir)

	if cause := record.refusal(build(0)); cause != "" {
		t.Errorf("refusal(oldest build) = %q; want it dropped past the bound of %d", cause, maxRefusedBuilds)
	}
	if cause := record.refusal(build(1)); cause != "cause 1 again" {
		t.Errorf("refusal(build refused twice) = %q; want %q", cause, "cause 1 again")
	}
	for i := 2; i <= maxRefusedBuilds; i++ {
		if cause, want := record.refusal(build(i)), fmt.Sprintf("cause %d", i); cause != want {
			t.Errorf("refusal(build %d) = %q; want %q", i, cause, want)
		}
	}
	if len(record.Refused) != maxRefusedBuilds {
		t.Errorf("refused builds kept = %d; want %d", len(record.Refused), maxRefusedBuilds)
	}
}

func TestACallerOfAnotherBuildIsGrantedNoRun(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	own, other := strings.Repeat("a", 64), strings.Repeat("b", 64)
	lease, err := json.Marshal(farmwire.LeaseRequest{RunID: 7, Slots: 1, Tier: "tier1"})
	if err != nil {
		t.Fatal(err)
	}
	// farm returns a connection, with the caller's end, of a farm that pins signer's key and runs its release of serial 20.
	signer := netkit.Signer(1)
	farm := func(t *testing.T) (*connection, *farmwire.Conn, *updater) {
		t.Helper()
		installDir := t.TempDir()
		u := updaterIn(t, installDir)
		pinRelease(t, installDir, signer)
		running := storeRelease(t, releaseDirs(installDir).ReleaseDir(), signer, 20, "own lym")
		u.releases = newReleaseStore(installDir, running)
		farmEnd, callerEnd := callerPair(t)
		c := connectionOn(farmEnd, &machine{toolchains: t.TempDir()})
		c.dialer.opts.BuildID = running
		c.dialer.updates = u
		return c, callerEnd, u
	}
	// push returns the push of a release with serial, signed by key.
	push := func(t *testing.T, key ed25519.PrivateKey, serial uint64) farmwire.ReleasePush {
		t.Helper()
		lym := filepath.Join(t.TempDir(), "lym")
		mustDo(t, os.WriteFile(lym, []byte("pushed lym"), 0o600))
		ref, tar := netkit.Plugin(t, "plugin")
		signed := netkit.Release(t, key, serial, "commit", lym, ref, tar)
		return farmwire.ReleasePush{Manifest: signed.Manifest, Signature: signed.Signature}
	}

	t.Run("AReportJudgedAnew", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name  string
			facts judgeFacts
			want  judgeAction
		}{
			{"AKeyThatCannotBeJudged", judgeFacts{takeFailed: true, keyRefused: true}, judgeWarn},
			{"ARefusedCallerWhoseKeyNowMatches", judgeFacts{keyRefused: true, mismatch: "other key"}, judgeClose},
			{"AKeyThatNowDiffers", judgeFacts{refusal: "other key"}, judgeRefuseKey},
			{"ARefusalAlreadyTold", judgeFacts{refusal: "other key", keyRefused: true, mismatch: "other key"}, judgeOffer},
			{"AMatchingKey", judgeFacts{}, judgeOffer},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				if got := judgeReport(tt.facts); got != tt.want {
					t.Errorf("judgeReport(%+v) = %d; want %d", tt.facts, got, tt.want)
				}
			})
		}
	})

	refusedPushes := []struct {
		name   string
		key    ed25519.PrivateKey
		serial uint64
		// refused is the serial the update record refuses, 0 for none.
		refused uint64
		want    string
	}{
		{"APushSignedByAnotherKeyThanThePinIsRefused", netkit.Signer(2), 30, 0, "does not verify"},
		{"APushWhoseSerialIsBelowTheRunningOneIsRefused", signer, 10, 0, "is not above"},
		{"APushOfARefusedSerialIsRefused", signer, 30, 30, "its probe failed on serial 30"},
	}
	for _, tt := range refusedPushes {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c, callerEnd, u := farm(t)
			if tt.refused != 0 {
				changeUpdateRecord(u.opts.InstallDir, func(record *updateRecord) {
					record.refuseRelease(other, tt.refused, "its probe failed on serial 30")
				})
			}
			farmFrame(t, c, farmwire.FrameReleasePush, push(t, tt.key, tt.serial))

			var state farmwire.ProvisionState
			frame := receiveEach(t, callerEnd, farmwire.FrameProvisionState)[farmwire.FrameProvisionState]
			mustDo(t, json.Unmarshal(frame.Body, &state))
			c.dialer.running.Wait()
			if state.Ready || !strings.Contains(state.Down, tt.want) {
				t.Errorf("provision state = %+v; want it down with a cause naming %q", state, tt.want)
			}
			if pending := u.pendingSerial(); pending != 0 || c.release != nil || c.incoming != nil {
				t.Errorf("pending serial %d, release %v, update %v; want none taken", pending, c.release, c.incoming)
			}
		})
	}

	t.Run("ACallerOfTheFarmsBuildLeasesOnceItsProvisionIsMet", func(t *testing.T) {
		t.Parallel()
		farmEnd, _ := callerPair(t)
		c := connectionOn(farmEnd, &machine{toolchains: t.TempDir()})
		c.dialer.opts.BuildID = own
		admitKitPeer(t, c)

		c.requestUpdate(updateRequestBody(t, own))
		c.requestLease(lease)

		c.mu.Lock()
		waiting, mismatch := len(c.waiting), c.mismatch
		c.mu.Unlock()
		if waiting != 1 || mismatch != "" {
			t.Errorf("leases waiting for the Provision = %d, mismatch %q; want 1 and none", waiting, mismatch)
		}
	})

	t.Run("ARequestNamingNoSHA256IsIgnored", func(t *testing.T) {
		t.Parallel()
		farmEnd, _ := callerPair(t)
		c := connectionOn(farmEnd, &machine{toolchains: t.TempDir()})
		c.dialer.opts.BuildID = own

		c.requestUpdate(updateRequestBody(t, "not a SHA-256"))

		c.mu.Lock()
		mismatch := c.mismatch
		c.mu.Unlock()
		if mismatch != "" || c.incoming != nil {
			t.Errorf("mismatch = %q, incoming update %v; want the request ignored", mismatch, c.incoming)
		}
	})
}

func TestAnUpdateThatArrivesBrokenIsGivenUp(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	build := strings.Repeat("b", 64)
	tests := []struct {
		name string
		// sizeBefore is how many bytes of the binary arrived before the chunk.
		sizeBefore int64
		chunk      farmwire.UpdateChunk
	}{
		{"AChunkOutOfOrder", 0, farmwire.UpdateChunk{Offset: 1, Data: []byte("x")}},
		{"ABinaryWhoseSHA256DiffersFromTheOneAskedFor", 0,
			farmwire.UpdateChunk{Offset: 0, Data: []byte("not the binary asked for"), Last: true}},
		{"ABinaryPastTheBound", maxUpdateBytes, farmwire.UpdateChunk{Offset: maxUpdateBytes, Data: []byte("x")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			installDir := t.TempDir()
			u := updaterIn(t, installDir)
			farmEnd, callerEnd := callerPair(t)
			c := connectionOn(farmEnd, &machine{toolchains: t.TempDir()})
			c.dialer.updates = u
			closed := closedBy(callerEnd)
			p, refusal := u.begin(c, build)
			if p == nil {
				t.Fatalf("begin() refused: %q; want the update taken", refusal)
			}
			u.mu.Lock()
			p.size = tt.sizeBefore
			u.mu.Unlock()
			body, err := json.Marshal(tt.chunk)
			if err != nil {
				t.Fatal(err)
			}

			u.receive(p, body)

			awaited(t, closed, "close of the caller's connection")
			c.dialer.running.Wait()
			if leftovers, _ := filepath.Glob(filepath.Join(installDir, netdirs.FarmUpdatePrefix+"*")); len(leftovers) != 0 {
				t.Errorf("files of the update left = %v; want none", leftovers)
			}
			if hold := u.sched.report("").Hold; hold != "" {
				t.Errorf("queue report hold = %q; want the update's hold lifted", hold)
			}
		})
	}
}

func TestACallerWhoseUpdateTheFarmCannotReceiveIsClosedWhenTheRetrySpanPasses(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	u := updaterIn(t, filepath.Join(t.TempDir(), "absent"))
	u.opts.Now = func() time.Time { return now }
	farmEnd, callerEnd := callerPair(t)
	c := connectionOn(farmEnd, &machine{toolchains: t.TempDir()})
	c.dialer.updates = u
	c.dialer.opts.Now = u.opts.Now
	lifted, waits := make(chan time.Time), make(chan time.Duration, 1)
	c.dialer.opts.After = func(wait time.Duration) <-chan time.Time {
		waits <- wait
		return lifted
	}
	closed := closedBy(callerEnd)

	if p, refusal := u.begin(c, strings.Repeat("b", 64)); p != nil {
		t.Fatalf("begin() = %v, %q; want a refusal", p, refusal)
	}

	if wait := awaited(t, waits, "wait for the retry span"); wait != updateRetryAfter {
		t.Errorf("wait for the retry span = %v; want %v", wait, updateRetryAfter)
	}
	select {
	case <-closed:
		t.Fatal("the caller's connection closed before the retry span passed; want it open")
	default:
	}
	lifted <- now.Add(updateRetryAfter)
	awaited(t, closed, "close of the caller's connection")
}

func TestBeginRefusesWhileTheFarmDrains(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	u := updaterIn(t, t.TempDir())
	u.sched.drain()
	farmEnd, _ := callerPair(t)
	c := connectionOn(farmEnd, &machine{toolchains: t.TempDir()})

	p, refusal := u.begin(c, strings.Repeat("b", 64))

	if p != nil || refusal != drainRefusal {
		t.Errorf("begin() = %v, %q; want the drain's refusal %q", p, refusal, drainRefusal)
	}

	other := strings.Repeat("c", 64)
	tests := []struct {
		name  string
		facts updateBeginFacts
		// want is what the refusal starts with, empty for no refusal.
		want        string
		wantBlocked bool
	}{
		{"ADrainingFarm", updateBeginFacts{draining: true, recordRefusal: "refused for good", pending: true},
			"the farm server is draining", false},
		{"ABuildRefusedForGood", updateBeginFacts{recordRefusal: "refused for good", pending: true}, "refused for good", false},
		{"AnInstalledPendingUpdate", updateBeginFacts{pending: true, installed: true, pendingBuild: other},
			"the farm restarts as lym build cccccccccccc, which its machine installed", true},
		{"ASharedPendingUpdate", updateBeginFacts{pending: true, shared: true, pendingBuild: other},
			"the farm takes lym build cccccccccccc, which its machine shares", true},
		{"APendingUpdateOfAnotherCaller", updateBeginFacts{pending: true, pendingBuild: other},
			"the farm takes lym build cccccccccccc from another caller", true},
		{"AFreeFarm", updateBeginFacts{}, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, blocked := updateBeginRefusal(tt.facts)
			if !strings.HasPrefix(got, tt.want) || (got == "") != (tt.want == "") || blocked != tt.wantBlocked {
				t.Errorf("updateBeginRefusal(%+v) = %q, %v; want a refusal starting %q, %v",
					tt.facts, got, blocked, tt.want, tt.wantBlocked)
			}
		})
	}
}

func TestRestorePreviousWithNoPreviousBinaryRestoresNothing(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		// storesOwn stores a pinned release whose lym is the start's own build.
		storesOwn bool
	}{
		{"NoStoredRelease", false},
		{"TheStartRunsTheStoredRelease", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			installDir := t.TempDir()
			opts := Options{
				InstallDir: installDir, RunnerBinary: filepath.Join(installDir, "lymfarm"), BuildID: strings.Repeat("b", 64),
			}
			var want []refusedBuild
			if tt.storesOwn {
				signer := netkit.Signer(1)
				pinRelease(t, installDir, signer)
				opts.BuildID = storeRelease(t, releaseDirs(installDir).ReleaseDir(), signer, 20, "own lym")
				want = []refusedBuild{{Build: opts.BuildID, Serial: 20}}
			}

			binary, err := restorePrevious(opts, errors.New("a probe failed"))

			if binary != "" || err != nil {
				t.Errorf("restorePrevious() = %q, %v; want no binary and no error", binary, err)
			}
			refused := readUpdateRecord(installDir).Refused
			for i := range refused {
				refused[i].Cause = ""
			}
			if !slices.Equal(refused, want) {
				t.Errorf("refused builds = %v; want %v", refused, want)
			}
			if _, found, err := lymrelease.ReadRelease(releaseDirs(installDir).ReleaseDir()); found || err != nil {
				t.Errorf("ReadRelease() = found %v, %v; want no release", found, err)
			}
		})
	}
}

func TestAnUpdateHoldsOffTheMachinesProvisions(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	newMachine := func(t *testing.T) *machine {
		t.Helper()
		return &machine{toolchains: t.TempDir(), readTools: func() (string, string) { return "", "" }}
	}

	t.Run("TheHoldWaitsForTheProvisionsInProgress", func(t *testing.T) {
		t.Parallel()
		m := newMachine(t)
		if !m.enterProvision(context.Background()) {
			t.Fatal("enterProvision() = false; want the provision counted")
		}

		idle := m.holdProvisions()

		select {
		case <-idle:
			t.Fatal("the hold's channel closed while a provision ran; want it open")
		default:
		}
		m.leaveProvision()
		select {
		case <-idle:
		default:
			t.Error("the hold's channel stays open after the last provision left; want it closed")
		}
	})

	t.Run("AProvisionThatArrivesDuringTheHoldWaitsForItsEnd", func(t *testing.T) {
		t.Parallel()
		m := newMachine(t)
		synctest.Test(t, func(t *testing.T) {
			m.holdProvisions()
			done := make(chan string, 1)
			go func() {
				done <- m.provision(context.Background(), farmwire.Provision{}, nil)
			}()
			synctest.Wait()
			select {
			case got := <-done:
				t.Fatalf("provision() = %q during the hold; want it to wait", got)
			default:
			}

			m.releaseProvisions()

			if got := <-done; got != "" {
				t.Errorf("provision() = %q; want it met once the hold ended", got)
			}
		})
	})

	t.Run("AProvisionWhoseServerEndsDuringTheHoldIsRefusedAndRemovesItsStaging", func(t *testing.T) {
		t.Parallel()
		m := newMachine(t)
		staging := filepath.Join(t.TempDir(), "incoming")
		mustDo(t, os.Mkdir(staging, 0o755))
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			m.holdProvisions()
			done := make(chan string, 1)
			streams := []toolchainStream{{spool: newSpool(filepath.Join(staging, toolchainSpoolName)), staging: staging}}
			go func() {
				done <- m.provision(ctx, farmwire.Provision{}, streams)
			}()
			synctest.Wait()

			cancel()

			if got := <-done; !strings.Contains(got, "restarting into an update") {
				t.Errorf("provision() = %q; want the restarting refusal", got)
			}
			if _, err := os.Stat(staging); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("staging directory stat error = %v; want it removed", err)
			}
		})
	})
}
