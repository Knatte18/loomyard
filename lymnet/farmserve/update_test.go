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
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/testkit/netkit"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

// awaitDeadline bounds how long a test waits for what a server that works answers at once.
// It only ends a test of a broken server, which would otherwise wait forever.
const awaitDeadline = 10 * time.Second

// awaited returns what ch yields, and fails the test when it yields nothing within awaitDeadline.
func awaited[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case got := <-ch:
		return got
	case <-time.After(awaitDeadline):
		t.Fatalf("no %s within %v; want one", what, awaitDeadline)
		panic("unreachable")
	}
}

// closedBy returns a channel that closes once the caller's end reads its connection as closed.
// It reads every frame the farm sends meanwhile.
func closedBy(callerEnd *farmwire.Conn) <-chan struct{} {
	closed := make(chan struct{})
	go func() {
		defer close(closed)
		for {
			if _, err := callerEnd.Receive(); err != nil {
				return
			}
		}
	}()
	return closed
}

// updaterIn returns an updater over installDir and a scheduler of one slot, whose server ends with the test.
// A restart fails the test, since no update here is put in place.
func updaterIn(t *testing.T, installDir string) *updater {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	goroutines := &sync.WaitGroup{}
	t.Cleanup(func() {
		cancel()
		goroutines.Wait()
	})
	temp := t.TempDir()
	opts := Options{
		InstallDir: installDir, Now: time.Now, After: time.After,
		TempDir: func() (string, error) { return temp, nil },
	}
	return &updater{
		opts:     opts,
		releases: newReleaseStore(opts.InstallDir, opts.BuildID),
		sched:    newScheduler(1, &fakeRoot{free: 8000}, time.Now),
		machine:  &machine{toolchains: t.TempDir()},
		ctx:      ctx,
		restart: func(binary string) {
			t.Errorf("restart(%q); want no restart", binary)
		},
		goroutines: goroutines,
	}
}

// updateRequestBody returns the body of a request to update the farm to build.
func updateRequestBody(t *testing.T, build string) []byte {
	t.Helper()
	body, err := json.Marshal(farmwire.UpdateRequest{SHA256: build})
	if err != nil {
		t.Fatal(err)
	}
	return body
}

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
	// push returns the push of signed by key of a release with serial, and the release's plugin tar.
	push := func(t *testing.T, key ed25519.PrivateKey, serial uint64) (farmwire.ReleasePush, []byte) {
		t.Helper()
		lym := filepath.Join(t.TempDir(), "lym")
		mustDo(t, os.WriteFile(lym, []byte("pushed lym"), 0o600))
		ref, tar := netkit.Plugin(t, "plugin")
		signed := netkit.Release(t, key, serial, "commit", lym, ref, tar)
		return farmwire.ReleasePush{Manifest: signed.Manifest, Signature: signed.Signature}, tar
	}

	t.Run("AnUpdateRequestOfAnotherBuildIsRefusedAndNamesTheRelease", func(t *testing.T) {
		t.Parallel()
		c, callerEnd, u := farm(t)

		c.requestUpdate(updateRequestBody(t, other))
		c.requestLease(lease)

		frames := receiveEach(t, callerEnd, farmwire.FrameLeaseAnswer, farmwire.FrameProvisionState)
		c.dialer.running.Wait()
		var answer farmwire.LeaseAnswer
		var state farmwire.ProvisionState
		mustDo(t, json.Unmarshal(frames[farmwire.FrameLeaseAnswer].Body, &answer))
		mustDo(t, json.Unmarshal(frames[farmwire.FrameProvisionState].Body, &state))
		if answer.Granted || answer.RunID != 7 || !strings.Contains(answer.Refusal, "lym build") {
			t.Errorf("lease answer = %+v; want run 7 refused for the caller's build", answer)
		}
		if state.Ready || !strings.Contains(state.Down, "release signed by the key it pins") {
			t.Errorf("provision state = %+v; want it down with the release way forward", state)
		}
		if refused := readUpdateRecord(u.opts.InstallDir).Refused; len(refused) != 0 {
			t.Errorf("refused builds = %v; want none recorded", refused)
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
			message, _ := push(t, tt.key, tt.serial)

			farmFrame(t, c, farmwire.FrameReleasePush, message)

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

	t.Run("APushWhosePluginTarDoesNotMatchTheTreeHashClosesTheConnection", func(t *testing.T) {
		t.Parallel()
		c, callerEnd, u := farm(t)
		message, _ := push(t, signer, 30)
		_, otherTar := netkit.Plugin(t, "another plugin")
		closed := closedBy(callerEnd)

		farmFrame(t, c, farmwire.FrameReleasePush, message)
		farmFrame(t, c, farmwire.FrameReleasePushChunk,
			farmwire.ReleaseChunk{Part: farmwire.ReleasePartPlugin, Data: otherTar, Last: true})

		awaited(t, closed, "close of the caller's connection")
		if pending := u.pendingSerial(); pending != 0 || c.incoming != nil {
			t.Errorf("pending serial %d, update %v; want no update begun", pending, c.incoming)
		}
		if got := storedSerial(t, releaseDirs(u.opts.InstallDir).ReleaseDir()); got != 20 {
			t.Errorf("stored serial = %d; want the running release's 20", got)
		}
	})

	t.Run("APushOfTheReleaseTakenFromAnotherCallerIsClosedOnceThatUpdateEnds", func(t *testing.T) {
		t.Parallel()
		first, _, u := farm(t)
		message, tar := push(t, signer, 30)
		farmFrame(t, first, farmwire.FrameReleasePush, message)
		farmFrame(t, first, farmwire.FrameReleasePushChunk,
			farmwire.ReleaseChunk{Part: farmwire.ReleasePartPlugin, Data: tar, Last: true})
		farmEnd, callerEnd := callerPair(t)
		second := connectionOn(farmEnd, &machine{toolchains: t.TempDir()})
		second.dialer.opts.BuildID, second.dialer.updates = first.dialer.opts.BuildID, u

		farmFrame(t, second, farmwire.FrameReleasePush, message)

		var state farmwire.ProvisionState
		frame := receiveEach(t, callerEnd, farmwire.FrameProvisionState)[farmwire.FrameProvisionState]
		mustDo(t, json.Unmarshal(frame.Body, &state))
		second.dialer.running.Wait()
		if state.Ready || !strings.Contains(state.Down, "from another caller") {
			t.Errorf("provision state = %+v; want it down while the other caller's update is taken", state)
		}
		closed := closedBy(callerEnd)
		u.leave(first)
		awaited(t, closed, "close of the second caller's connection")
	})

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

func TestASecondCallerAskingForAnUpdateWhileOneIsPendingIsRefusedAndClosedOnceItEnds(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	first, second := strings.Repeat("b", 64), strings.Repeat("c", 64)
	u := updaterIn(t, t.TempDir())
	firstFarmEnd, _ := callerPair(t)
	secondFarmEnd, secondCallerEnd := callerPair(t)
	firstConn := connectionOn(firstFarmEnd, &machine{toolchains: t.TempDir()})
	secondConn := connectionOn(secondFarmEnd, &machine{toolchains: t.TempDir()})
	firstConn.dialer.updates, secondConn.dialer.updates = u, u
	closed := closedBy(secondCallerEnd)
	pending, refusal := u.begin(firstConn, first)
	if pending == nil {
		t.Fatalf("begin() of the first caller refused: %q; want the update taken", refusal)
	}

	got, refusal := u.begin(secondConn, second)

	if got != nil || !strings.Contains(refusal, shortBuild(first)) {
		t.Fatalf("begin() of the second caller = %v, %q; want a refusal naming build %s", got, refusal, shortBuild(first))
	}
	select {
	case <-closed:
		t.Fatal("the second caller's connection closed while the first update was pending; want it open")
	default:
	}

	u.giveUp(pending, "")

	awaited(t, closed, "close of the second caller's connection")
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
