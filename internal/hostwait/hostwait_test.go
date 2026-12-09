// hostwait_test.go pins the machine's wait on a host over a temp state directory and a fake clock,
// and the host a remote URL reaches.

package hostwait_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/hostwait"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

var epoch = time.Date(2026, 12, 1, 13, 15, 0, 0, time.UTC)

const host = "github.com"

// fakeClock is the machine's clock, shared by every gate over it; a sleep advances it.
type fakeClock struct {
	now time.Time
}

// gate returns a gate over dir on the fake clock, as one hub's process on the machine holds it.
func (c *fakeClock) gate(dir string) hostwait.Gate {
	return hostwait.Gate{
		Dir:   dir,
		Now:   func() time.Time { return c.now },
		Sleep: func(d time.Duration) { c.now = c.now.Add(d) },
	}
}

// failOnce waits out the wait on host, then notes a call to it that started then failing a second later.
func failOnce(t *testing.T, g hostwait.Gate, c *fakeClock) {
	t.Helper()
	if _, _, err := g.Wait(host, nil); err != nil {
		t.Fatalf("Wait() = %v; want nil", err)
	}
	started := c.now
	c.now = c.now.Add(time.Second)
	if err := g.NoteNetworkFailure(host, started); err != nil {
		t.Fatalf("NoteNetworkFailure() = %v; want nil", err)
	}
}

// corruptRecord writes a record of the host that no JSON decoder reads.
func corruptRecord(t *testing.T, g hostwait.Gate) {
	t.Helper()
	if err := os.MkdirAll(g.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(g.Dir, host+".json"), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestGate_ANetworkFailureHoldsAnotherHubsCallToTheHostUntilTheWaitEnds(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	clock := &fakeClock{now: epoch}
	dir := t.TempDir()
	firstHub, secondHub := clock.gate(dir), clock.gate(dir)

	failOnce(t, firstHub, clock)

	if waited, _, err := secondHub.Wait("gitlab.com", nil); err != nil || waited != 0 {
		t.Errorf("Wait(gitlab.com) = %v, %v; want 0, nil, since the failure was against another host", waited, err)
	}
	if waited, _, err := secondHub.Wait(host, nil); err != nil || waited != 2*time.Minute {
		t.Errorf("Wait(%s) = %v, %v; want %v, nil", host, waited, err, 2*time.Minute)
	}
	if waited, _, err := secondHub.Wait(host, nil); err != nil || waited != 0 {
		t.Errorf("Wait(%s) once the wait ended = %v, %v; want 0, nil", host, waited, err)
	}
}

func TestGate_TheWaitGrowsOnFurtherFailuresAndASuccessClearsIt(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		act  func(t *testing.T, g hostwait.Gate, c *fakeClock)
		want time.Duration
	}{
		{name: "AFurtherFailureDoublesTheWait", want: 4 * time.Minute, act: func(t *testing.T, g hostwait.Gate, c *fakeClock) {
			failOnce(t, g, c)
			failOnce(t, g, c)
		}},
		{name: "TheWaitStopsGrowingAtTheLongest", want: 30 * time.Minute, act: func(t *testing.T, g hostwait.Gate, c *fakeClock) {
			for range 6 {
				failOnce(t, g, c)
			}
		}},
		{name: "AFailureOfACallStartedBeforeTheWaitIsAlreadyCounted", want: 2 * time.Minute, act: func(t *testing.T, g hostwait.Gate, c *fakeClock) {
			started := c.now
			failOnce(t, g, c)
			if err := g.NoteNetworkFailure(host, started); err != nil {
				t.Fatalf("NoteNetworkFailure() = %v; want nil", err)
			}
		}},
		{name: "ASuccessClearsTheWait", want: 2 * time.Minute, act: func(t *testing.T, g hostwait.Gate, c *fakeClock) {
			failOnce(t, g, c)
			failOnce(t, g, c)
			if err := g.NoteSuccess(host); err != nil {
				t.Fatalf("NoteSuccess() = %v; want nil", err)
			}
			if waited, _, err := g.Wait(host, nil); err != nil || waited != 0 {
				t.Errorf("Wait() after the success = %v, %v; want 0, nil", waited, err)
			}
			failOnce(t, g, c)
		}},
		{name: "ACorruptRecordIsReplacedByTheNextFailure", want: 2 * time.Minute, act: func(t *testing.T, g hostwait.Gate, c *fakeClock) {
			corruptRecord(t, g)
			if err := g.NoteNetworkFailure(host, c.now); err != nil {
				t.Fatalf("NoteNetworkFailure() = %v; want nil", err)
			}
		}},
		{name: "ACorruptRecordIsClearedByASuccess", want: 2 * time.Minute, act: func(t *testing.T, g hostwait.Gate, c *fakeClock) {
			corruptRecord(t, g)
			if err := g.NoteSuccess(host); err != nil {
				t.Fatalf("NoteSuccess() = %v; want nil", err)
			}
			failOnce(t, g, c)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			clock := &fakeClock{now: epoch}
			g := clock.gate(t.TempDir())

			tt.act(t, g, clock)

			if waited, _, err := g.Wait(host, nil); err != nil || waited != tt.want {
				t.Errorf("Wait() = %v, %v; want %v, nil", waited, err, tt.want)
			}
		})
	}
}

func TestGate_AWaitThatOutlastsTheLimitIsRefusedWithoutSleeping(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name        string
		limit       time.Duration
		wantRefused bool
	}{
		{name: "ALimitBelowTheWaitRefuses", limit: time.Minute, wantRefused: true},
		{name: "ALimitAtTheWaitLetsItEnd", limit: 2 * time.Minute},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			clock := &fakeClock{now: epoch}
			g := clock.gate(t.TempDir())
			failOnce(t, g, clock)
			before := clock.now

			waited, readAt, err := g.Wait(host, func() time.Duration { return tt.limit })

			var outlasts *hostwait.OutlastsLimitError
			if refused := errors.As(err, &outlasts); refused != tt.wantRefused {
				t.Fatalf("Wait() error = %v; want refused %v", err, tt.wantRefused)
			}
			if tt.wantRefused {
				if waited != 0 || !clock.now.Equal(before) || outlasts.Remaining != 2*time.Minute {
					t.Errorf("Wait() = %v, remaining %v, clock moved %v; want 0, 2m, 0", waited, outlasts.Remaining, clock.now.Sub(before))
				}
				return
			}
			if err != nil || waited != 2*time.Minute || !readAt.Equal(clock.now) {
				t.Errorf("Wait() = %v, %v, %v; want 2m, the clock's now %v, nil", waited, readAt, err, clock.now)
			}
		})
	}
}

func TestHostOf(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		url  string
		want string
	}{
		{"HTTPS", "https://github.com/org/repo.git", "github.com"},
		{"HTTPSWithUserAndPort", "https://user@GitHub.com:443/org/repo", "github.com"},
		{"SSHURL", "ssh://git@github.com/org/repo.git", "github.com"},
		{"SCPLike", "git@github.com:org/repo.git", "github.com"},
		{"AbsolutePath", "/srv/git/repo.git", ""},
		{"RelativePath", "../origin.git", ""},
		{"WindowsPath", `C:\repos\repo.git`, ""},
		{"FileURL", "file:///srv/git/repo.git", ""},
		{"LoopbackAddress", "http://127.0.0.1:1/x.git", ""},
		{"RemoteHelper", "ext::/tmp/remote.sh", ""},
		{"Localhost", "http://localhost:8080/x.git", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := hostwait.HostOf(tt.url); got != tt.want {
				t.Errorf("HostOf(%q) = %q; want %q", tt.url, got, tt.want)
			}
		})
	}
}
