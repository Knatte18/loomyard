// update_test.go covers which updates a farm refuses and how it takes and gives up an update's binary.
// It also covers what a caller of another build than the farm's is told.
// It covers how an update holds off the machine's provisions as well.

package farmserve

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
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
	return &updater{
		opts:    Options{InstallDir: installDir, Now: time.Now, UpdateEvery: DefaultUpdateEvery},
		sched:   newScheduler(1, &fakeRoot{free: 8000}, time.Now),
		machine: &machine{goDir: t.TempDir()},
		ctx:     ctx,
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

func TestUpdateRefusal(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	swapped := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	build, refused, alsoRefused := strings.Repeat("b", 64), strings.Repeat("c", 64), strings.Repeat("d", 64)
	cause := "the farm refused lymfarm build cccccccccccc: its probe failed"
	alsoCause := "the farm refused lymfarm build dddddddddddd: its start probes fail on this machine"
	afterASwap := updateRecord{Swapped: swapped, Refused: []refusedBuild{{refused, cause}, {alsoRefused, alsoCause}}}
	tests := []struct {
		name   string
		record updateRecord
		build  string
		now    time.Time
		// want is what the refusal names; empty means the update is taken.
		want      string
		wantUntil time.Time
	}{
		{"AFarmThatNeverSwappedTakesAnUpdate", updateRecord{}, build, swapped, "", time.Time{}},
		{"ARefusedBuildStaysRefusedPastTheBound", afterASwap, refused, swapped.Add(time.Hour), cause, time.Time{}},
		{"EachRefusedBuildNamesItsOwnCause", afterASwap, alsoRefused, swapped.Add(time.Hour), alsoCause, time.Time{}},
		{"AnotherBuildWithinTheBoundWaitsForIt", afterASwap, build, swapped.Add(9 * time.Minute),
			"takes at most one per 10m0s, so it keeps its build for now; way forward: it takes lymfarm build bbbbbbbbbbbb",
			swapped.Add(10 * time.Minute)},
		{"AnotherBuildOnceTheBoundPassedIsTaken", afterASwap, build, swapped.Add(10 * time.Minute), "", time.Time{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			refusal, until := updateRefusal(tt.record, tt.build, tt.now, DefaultUpdateEvery)

			if (tt.want == "" && refusal != "") || !strings.Contains(refusal, tt.want) || !until.Equal(tt.wantUntil) {
				t.Errorf("updateRefusal() = %q, %v; want a refusal naming %q until %v", refusal, until, tt.want, tt.wantUntil)
			}
		})
	}
}

func TestTheUpdateRecordKeepsEachRefusedBuildWithinItsBound(t *testing.T) {
	tiergate.Require(t, 0)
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
	tiergate.Require(t, 0)
	t.Parallel()
	own, other := strings.Repeat("a", 64), strings.Repeat("b", 64)
	lease, err := json.Marshal(farmwire.LeaseRequest{RunID: 7, Slots: 1, Tier: "tier1"})
	if err != nil {
		t.Fatal(err)
	}

	t.Run("ARefusedUpdateRefusesTheCallersLeasesAndSaysWhy", func(t *testing.T) {
		t.Parallel()
		installDir := t.TempDir()
		cause := "the farm refused lymfarm build bbbbbbbbbbbb: its probe failed"
		changeUpdateRecord(installDir, func(record *updateRecord) { record.refuse(other, cause) })
		farmEnd, callerEnd := callerPair(t)
		c := connectionOn(farmEnd, &machine{goDir: t.TempDir()})
		c.dialer.opts.BuildID = own
		c.dialer.updates = &updater{
			opts:  Options{InstallDir: installDir, Now: time.Now, UpdateEvery: DefaultUpdateEvery},
			sched: newScheduler(1, &fakeRoot{free: 8000}, time.Now),
		}

		c.requestUpdate(updateRequestBody(t, other))
		c.requestLease(lease)

		frames := receiveEach(t, callerEnd, farmwire.FrameLeaseAnswer, farmwire.FrameProvisionState)
		c.dialer.running.Wait()
		var answer farmwire.LeaseAnswer
		var state farmwire.ProvisionState
		mustDo(t, json.Unmarshal(frames[farmwire.FrameLeaseAnswer].Body, &answer))
		mustDo(t, json.Unmarshal(frames[farmwire.FrameProvisionState].Body, &state))
		if answer.Granted || answer.RunID != 7 || !strings.Contains(answer.Refusal, "lymfarm build") {
			t.Errorf("lease answer = %+v; want run 7 refused for the caller's build", answer)
		}
		if state.Ready || state.Down != cause {
			t.Errorf("provision state = %+v; want it down with the refusal %q", state, cause)
		}
	})

	t.Run("ACallerOfTheFarmsBuildLeasesOnceItsProvisionIsMet", func(t *testing.T) {
		t.Parallel()
		farmEnd, _ := callerPair(t)
		c := connectionOn(farmEnd, &machine{goDir: t.TempDir()})
		c.dialer.opts.BuildID = own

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
		c := connectionOn(farmEnd, &machine{goDir: t.TempDir()})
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
	tiergate.Require(t, 0)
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
			c := connectionOn(farmEnd, &machine{goDir: t.TempDir()})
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
			if leftovers, _ := filepath.Glob(filepath.Join(installDir, lymdirs.FarmUpdatePrefix+"*")); len(leftovers) != 0 {
				t.Errorf("files of the update left = %v; want none", leftovers)
			}
			if hold := u.sched.report().Hold; hold != "" {
				t.Errorf("queue report hold = %q; want the update's hold lifted", hold)
			}
		})
	}
}

func TestASecondCallerAskingForAnUpdateWhileOneIsPendingIsRefusedAndClosedOnceItEnds(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	first, second := strings.Repeat("b", 64), strings.Repeat("c", 64)
	u := updaterIn(t, t.TempDir())
	firstFarmEnd, _ := callerPair(t)
	secondFarmEnd, secondCallerEnd := callerPair(t)
	firstConn := connectionOn(firstFarmEnd, &machine{goDir: t.TempDir()})
	secondConn := connectionOn(secondFarmEnd, &machine{goDir: t.TempDir()})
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

func TestACallerRefusedForAWhileIsClosedWhenTheRefusalLifts(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	tests := []struct {
		name string
		// installDir returns the farm's install directory.
		installDir func(t *testing.T) string
		wantWait   time.Duration
	}{
		{"WithinTheBoundOfTheLastSwap", func(t *testing.T) string {
			installDir := t.TempDir()
			changeUpdateRecord(installDir, func(record *updateRecord) { record.Swapped = now.Add(-9 * time.Minute) })
			return installDir
		}, time.Minute},
		{"WhoseUpdateTheFarmCannotReceive", func(t *testing.T) string {
			return filepath.Join(t.TempDir(), "absent")
		}, updateRetryAfter},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			u := updaterIn(t, tt.installDir(t))
			u.opts.Now = func() time.Time { return now }
			farmEnd, callerEnd := callerPair(t)
			c := connectionOn(farmEnd, &machine{goDir: t.TempDir()})
			c.dialer.updates = u
			c.dialer.opts.BuildID = strings.Repeat("a", 64)
			c.dialer.opts.Now = u.opts.Now
			lifted, waits := make(chan time.Time), make(chan time.Duration, 1)
			c.dialer.opts.After = func(wait time.Duration) <-chan time.Time {
				waits <- wait
				return lifted
			}
			closed := closedBy(callerEnd)

			c.requestUpdate(updateRequestBody(t, strings.Repeat("b", 64)))

			if wait := awaited(t, waits, "wait for the refusal to lift"); wait != tt.wantWait {
				t.Errorf("wait for the refusal to lift = %v; want %v", wait, tt.wantWait)
			}
			select {
			case <-closed:
				t.Fatal("the caller's connection closed before the refusal lifted; want it open")
			default:
			}
			lifted <- now.Add(tt.wantWait)
			awaited(t, closed, "close of the caller's connection")
		})
	}
}

func TestBeginRefusesWhileTheFarmDrains(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	u := updaterIn(t, t.TempDir())
	u.sched.drain()
	farmEnd, _ := callerPair(t)
	c := connectionOn(farmEnd, &machine{goDir: t.TempDir()})

	p, refusal := u.begin(c, strings.Repeat("b", 64))

	if p != nil || refusal != drainRefusal {
		t.Errorf("begin() = %v, %q; want the drain's refusal %q", p, refusal, drainRefusal)
	}
}

func TestRestorePreviousWithNoPreviousBinaryRestoresNothing(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	installDir := t.TempDir()
	opts := Options{
		InstallDir: installDir, RunnerBinary: filepath.Join(installDir, "lymfarm"), BuildID: strings.Repeat("b", 64),
	}

	binary, err := restorePrevious(opts, errors.New("a probe failed"))

	if binary != "" || err != nil {
		t.Errorf("restorePrevious() = %q, %v; want no binary and no error", binary, err)
	}
	if refused := readUpdateRecord(installDir).Refused; len(refused) != 0 {
		t.Errorf("refused builds = %v; want none recorded", refused)
	}
}

func TestAnUpdateHoldsOffTheMachinesProvisions(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	newMachine := func(t *testing.T) *machine {
		t.Helper()
		return &machine{goDir: t.TempDir(), readTools: func() (string, string) { return "", "" }}
	}
	type provided struct {
		installed []string
		down      string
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
			done := make(chan provided, 1)
			go func() {
				installed, down := m.provision(context.Background(), farmwire.Provision{}, nil, "")
				done <- provided{installed, down}
			}()
			synctest.Wait()
			select {
			case got := <-done:
				t.Fatalf("provision() = %+v during the hold; want it to wait", got)
			default:
			}

			m.releaseProvisions()

			if got := <-done; got.down != "" || got.installed == nil {
				t.Errorf("provision() = %+v; want it met once the hold ended", got)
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
			done := make(chan provided, 1)
			go func() {
				installed, down := m.provision(ctx, farmwire.Provision{}, nil, staging)
				done <- provided{installed, down}
			}()
			synctest.Wait()

			cancel()

			got := <-done
			if got.installed != nil || !strings.Contains(got.down, "restarting into an update") {
				t.Errorf("provision() = %+v; want the restarting refusal", got)
			}
			if _, err := os.Stat(staging); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("staging directory stat error = %v; want it removed", err)
			}
		})
	})
}
