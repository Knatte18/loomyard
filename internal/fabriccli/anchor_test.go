// anchor_test.go covers `lym fabric anchor` over fake dependencies.
// It tests what refuses a move, what a move waits for before it ends a dobby, which failed step stops it,
// and that a change record left standing starts no dobby.

package fabriccli

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// anchorFake is an in-memory hub that logs the actions in order and models the move record.
type anchorFake struct {
	calls []string

	acting, prime string
	// anchors holds the anchor of each worktree this machine holds, "." for one it lists with none.
	anchors map[string]string
	beams   map[string]bool
	goos    string

	owners       map[string]string
	upstream     string
	recordFound  bool
	reed         map[string]bool
	driverLocked bool
	battenLive   bool
	runOpen      bool
	upstreamOpen bool
	// primeCancelled and primeUnfinished are what the prime's batten status of the pair reads.
	primeCancelled  bool
	primeUnfinished bool
	dobbyPIDs       map[string]int
	hubReed         []string
	hubBatten       []string
	gates           []string
	hibernating     bool

	// passPolls is how many readings report a pass in flight before one reports none.
	passPolls int
	// viewPolls is how many further readings report a hub view action of the acting worktree.
	viewPolls int
	// runnerPolls is how many readings after those report the runner of an action under the prime's owner.
	runnerPolls int
	polls       int

	// passErr, lockErr and endErr each fail a step that comes before the move is applied.
	passErr error
	lockErr error
	endErr  error

	// applyErr and finishErr each leave the move record standing.
	applyErr  error
	finishErr error
}

// newAnchorFake returns a linux hub with the prime, the beams beam1 and beam2 and the pair pair1,
// each anchored at ".", with beam1 as the acting worktree.
func newAnchorFake() *anchorFake {
	return &anchorFake{
		acting:    "beam1",
		prime:     "prime",
		anchors:   map[string]string{"prime": ".", "beam1": ".", "beam2": ".", "pair1": "."},
		beams:     map[string]bool{"beam1": true, "beam2": true},
		goos:      "linux",
		owners:    map[string]string{},
		reed:      map[string]bool{},
		dobbyPIDs: map[string]int{},
	}
}

// log appends one action to calls, formatted as by fmt.Sprintf.
func (f *anchorFake) log(format string, args ...any) {
	f.calls = append(f.calls, fmt.Sprintf(format, args...))
}

// fakeChange is a change of an anchor in the fake hub.
type fakeChange struct {
	f    *anchorFake
	from string
	to   string
}

func (c *fakeChange) NoOp() bool   { return false }
func (c *fakeChange) From() string { return c.from }
func (c *fakeChange) To() string   { return c.to }

// Close logs the call.
func (c *fakeChange) Close() { c.f.log("close") }

// Apply logs the call and reports the change as landed, even when it returns applyErr.
func (c *fakeChange) Apply(*fabricengine.Mutations) (bool, error) {
	c.f.log("apply")
	return true, c.f.applyErr
}

// Finish logs the call and returns finishErr; when that is nil, it clears the move record.
func (c *fakeChange) Finish(*fabricengine.Mutations) error {
	c.f.log("finish")
	if c.f.finishErr == nil {
		c.f.recordFound = false
	}
	return c.f.finishErr
}

// deps returns dependencies that read and change the fake hub.
func (f *anchorFake) deps() anchorDeps {
	return anchorDeps{
		GOOS:   f.goos,
		Acting: f.acting,
		Prime:  f.prime,
		Worktree: func(slug string) (*lymcwd.Location, bool, error) {
			anchor, held := f.anchors[slug]
			return &lymcwd.Location{RepoName: "repo", HubPath: "/hub", WorktreeName: slug, AnchorRel: anchor}, held, nil
		},
		IsBeam: func(slug string) (bool, error) { return f.beams[slug], nil },
		LocalBeams: func() ([]string, error) {
			var beams []string
			for slug := range f.beams {
				beams = append(beams, slug)
			}
			slices.Sort(beams)
			return beams, nil
		},
		ForeignOwner: func(slug string) (string, error) { return f.owners[slug], nil },
		AdoptSubject: func(slug string) (string, error) { return slug, nil },
		UpstreamAnchor: func(*lymcwd.Location) (string, bool, error) {
			return f.upstream, f.upstream != "", nil
		},
		MoveRecord: func(*lymcwd.Location) (fabriclayout.MoveRecord, bool, error) {
			return fabriclayout.MoveRecord{A: ".", B: "sub", Kind: fabriclayout.MoveKindMove}, f.recordFound, nil
		},
		ReedHeld:              func(l *lymcwd.Location) (bool, error) { return f.reed[l.WorktreeName], nil },
		DriverLockHeld:        func(*lymcwd.Location) (bool, error) { return f.driverLocked, nil },
		BattenLive:            func(*lymcwd.Location) (bool, error) { return f.battenLive, nil },
		RunUnfinished:         func(*lymcwd.Location) (bool, error) { return f.runOpen, nil },
		UpstreamRunUnfinished: func(*lymcwd.Location) (bool, error) { return f.upstreamOpen, nil },
		PrimeRun:              func(string) (bool, bool, error) { return f.primeCancelled, f.primeUnfinished, nil },
		DobbyPID: func(worktree string) (int, bool, error) {
			pid, live := f.dobbyPIDs[worktree]
			return pid, live, nil
		},
		HubReedHeld:   func() ([]string, error) { return f.hubReed, nil },
		HubBattenLive: func() ([]string, error) { return f.hubBatten, nil },
		GateHolders:   func() ([]string, error) { return f.gates, nil },
		HibernateLive: func() (bool, error) { return f.hibernating, nil },
		PassInFlight: func(worktree string) (string, error) {
			if f.polls < f.passPolls && worktree == f.acting {
				return "a pass of the dobby of " + worktree, f.passErr
			}
			return "", f.passErr
		},
		ViewActions: func(worktrees []string) ([]string, error) {
			if f.polls >= f.passPolls && f.polls < f.passPolls+f.viewPolls && slices.Contains(worktrees, f.acting) {
				return []string{"config of " + f.acting}, nil
			}
			return nil, nil
		},
		ActionRunners: func(worktrees []string) ([]string, error) {
			start := f.passPolls + f.viewPolls
			if f.polls >= start && f.polls < start+f.runnerPolls && slices.Contains(worktrees, f.prime) {
				return []string{"action run ship of hub"}, nil
			}
			return nil, nil
		},
		Sleep: func(ctx context.Context, d time.Duration) error {
			f.polls++
			f.log("wait")
			return ctx.Err()
		},
		Note: func(string) {},
		AcquireParentLock: func(context.Context, *lymcwd.Location) (func(), error) {
			f.log("parent-lock")
			if f.lockErr != nil {
				return nil, f.lockErr
			}
			return func() { f.log("release-parent-lock") }, nil
		},
		EndDobbies: func(worktrees []string, spare ...string) ([]string, error) {
			f.log("end-dobbies %s spare %s", strings.Join(worktrees, ","), strings.Join(spare, ","))
			if f.endErr != nil {
				return nil, f.endErr
			}
			return worktrees, nil
		},
		EnsureDobbies: func(worktrees []string) error {
			f.log("ensure-dobbies %s", strings.Join(worktrees, ","))
			return nil
		},
		StartRelay: func() error {
			f.log("start-relay")
			return nil
		},
		Begin: func(l *lymcwd.Location, target string) (anchorChange, error) {
			f.log("begin %s", target)
			f.recordFound = true
			return &fakeChange{f: f, from: l.AnchorRel, to: target}, nil
		},
		ReopenLog: func(string) error { return nil },
	}
}

func TestChangeAnchor(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("Each refusal says what holds the worktree and touches nothing", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name   string
			slug   string
			mutate func(f *anchorFake)
			// want is the part of the refusal that tells it from the others.
			want string
		}{
			{"ThisMachineHoldsNoSuchWorktree", "nobody", func(f *anchorFake) {}, "lym fabric pairs"},
			{"AnotherMachineOwnsIt", "pair1", func(f *anchorFake) { f.owners["pair1"] = "elsewhere" }, "names elsewhere as the owner"},
			{"ReedHoldsAStrand", "pair1", func(f *anchorFake) { f.reed["pair1"] = true }, "reed state"},
			{"TheDriverLockIsHeld", "pair1", func(f *anchorFake) { f.driverLocked = true }, "driver lock"},
			{"ABattenRunIsLive", "pair1", func(f *anchorFake) { f.battenLive = true }, "batten run of pair1 is live"},
			{"TheRunStatusIsUnfinished", "pair1", func(f *anchorFake) { f.runOpen = true }, "has an unfinished run"},
			{"ThePrimesBattenStatusOfThePairIsUnfinished", "pair1", func(f *anchorFake) { f.primeUnfinished = true }, "unfinished in the prime"},
			{
				"ARunOfAForeignWorktreeReadsUnfinishedAtTheUpstreamTip", "pair1",
				func(f *anchorFake) {
					f.owners["pair1"], f.upstream, f.upstreamOpen = "elsewhere", "sub", true
				},
				"unfinished at the fetched upstream tip",
			},
			{
				"ALiveDobbyOnWindows", "beam1",
				func(f *anchorFake) { f.goos, f.dobbyPIDs["beam1"] = "windows", 4321 },
				"taskkill /PID 4321",
			},
			{"ReedHoldsAStrandInTheHubOfThePrime", "prime", func(f *anchorFake) { f.hubReed = []string{"orch", "beam2"} }, "orch, beam2"},
			{"ABattenRunIsLiveInTheHubOfThePrime", "prime", func(f *anchorFake) { f.hubBatten = []string{"task-a"} }, "batten runs are live: task-a"},
			{"AGateSlotIsHeldInTheHubOfThePrime", "prime", func(f *anchorFake) { f.gates = []string{"slot 1"} }, "gate slots are held: slot 1"},
			{"AHibernateRequestIsPendingInThePrimesDobby", "prime", func(f *anchorFake) { f.hibernating = true }, "lym hibernate cancel"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				f := newAnchorFake()
				tt.mutate(f)

				_, err := changeAnchor(context.Background(), f.deps(), anchorRequest{Slug: tt.slug, Set: "sub"})

				if err == nil || !strings.Contains(err.Error(), tt.want) {
					t.Errorf("changeAnchor() error = %v; want a refusal containing %q", err, tt.want)
				}
				if len(f.calls) != 0 {
					t.Errorf("calls = %v; want none after a refusal", f.calls)
				}
			})
		}
	})

	t.Run("A worktree another machine owns moves to its upstream tip's anchor, and finishes a standing move", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name   string
			mutate func(f *anchorFake)
		}{
			{"TheUpstreamTipRecordsTheAnchorAndAFinishedRun", func(f *anchorFake) { f.upstream, f.runOpen = "sub", true }},
			{"TheRunWasCancelledAndItsPairKept", func(f *anchorFake) {
				f.upstream, f.upstreamOpen, f.primeCancelled = "sub", true, true
			}},
			{"AMoveRecordStands", func(f *anchorFake) { f.upstream, f.recordFound = "backend", true }},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				f := newAnchorFake()
				f.owners["pair1"] = "elsewhere"
				tt.mutate(f)

				result, err := changeAnchor(context.Background(), f.deps(), anchorRequest{Slug: "pair1", Set: "sub"})

				if err != nil || !result.Changed {
					t.Errorf("changeAnchor() = (%+v, %v); want the move to go through", result, err)
				}
			})
		}
	})

	t.Run("A move waits out passes, view actions and action runners and takes the parent lock before it ends a dobby", func(t *testing.T) {
		t.Parallel()
		f := newAnchorFake()
		f.passPolls, f.viewPolls, f.runnerPolls = 2, 1, 1

		result, err := changeAnchor(context.Background(), f.deps(), anchorRequest{Slug: "prime", Set: "sub"})

		if err != nil || !result.Changed || result.Anchor != "sub" {
			t.Fatalf("changeAnchor() = (%+v, %v); want the prime moved to sub", result, err)
		}
		want := []string{
			"begin sub", "wait", "wait", "wait", "wait", "parent-lock",
			"end-dobbies prime,beam1,beam2 spare push,sync,orch",
			"apply", "finish", "release-parent-lock", "close",
			"ensure-dobbies prime,beam1,beam2", "start-relay",
		}
		if !slices.Equal(f.calls, want) {
			t.Errorf("calls =\n%s\nwant\n%s", strings.Join(f.calls, "\n"), strings.Join(want, "\n"))
		}
	})

	t.Run("A failed pass read, parent lock or dobby end stops the move before it is applied", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name   string
			mutate func(f *anchorFake, cause error)
		}{
			{"ThePassReadFails", func(f *anchorFake, cause error) { f.passErr = cause }},
			{"TheParentLockFails", func(f *anchorFake, cause error) { f.lockErr = cause }},
			{"TheDobbyEndFails", func(f *anchorFake, cause error) { f.endErr = cause }},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				f := newAnchorFake()
				cause := errors.New("step failed")
				tt.mutate(f, cause)

				_, err := changeAnchor(context.Background(), f.deps(), anchorRequest{Set: "sub"})

				if !errors.Is(err, cause) {
					t.Errorf("changeAnchor() error = %v; want %v", err, cause)
				}
				if slices.Contains(f.calls, "apply") {
					t.Errorf("calls = %v; want no apply", f.calls)
				}
			})
		}
	})

	t.Run("A failure that leaves the change record standing starts no dobby", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name   string
			mutate func(f *anchorFake, cause error)
		}{
			{"ApplyFails", func(f *anchorFake, cause error) { f.applyErr = cause }},
			{"FinishFails", func(f *anchorFake, cause error) { f.finishErr = cause }},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				f := newAnchorFake()
				cause := errors.New("wiring failed")
				tt.mutate(f, cause)

				_, err := changeAnchor(context.Background(), f.deps(), anchorRequest{Set: "sub"})

				if !errors.Is(err, cause) {
					t.Errorf("changeAnchor() error = %v; want %v", err, cause)
				}
				if slices.Contains(f.calls, "ensure-dobbies beam1") || !slices.Contains(f.calls, "release-parent-lock") {
					t.Errorf("calls = %v; want no dobby started and the parent lock released", f.calls)
				}
			})
		}
	})
}
