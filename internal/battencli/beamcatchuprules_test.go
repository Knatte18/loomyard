// beamcatchuprules_test.go tables the pure rules of beam land candidates and catch-up failures.

package battencli

import (
	"errors"
	"fmt"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestBeamAndCatchUpRules(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("landCandidate", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name  string
			entry landEntry
			want  bool
		}{
			{"OpenTask", landEntry{slug: "m1", task: true}, true},
			{"DoneTask", landEntry{slug: "m1", task: true, done: true}, false},
			{"PlainProject", landEntry{slug: "p1"}, false},
			{"BeamProject", landEntry{slug: "b2", beamProject: true}, true},
			{"TheBeamItself", landEntry{slug: "b1", beamProject: true}, false},
		}
		for _, tt := range tests {
			if got := landCandidate("b1", tt.entry); got != tt.want {
				t.Errorf("%s: landCandidate(b1, %+v) = %t; want %t", tt.name, tt.entry, got, tt.want)
			}
		}
	})

	t.Run("childPairCandidate", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name           string
			worktree       string
			main, prunable bool
			want           bool
		}{
			{"LinkedWorktree", "m1", false, false, true},
			{"MainWorktree", "prime", true, false, false},
			{"PrunableWorktree", "m1", false, true, false},
			{"TheBeamItself", "b1", false, false, false},
		}
		for _, tt := range tests {
			if got := childPairCandidate("b1", tt.worktree, tt.main, tt.prunable); got != tt.want {
				t.Errorf("%s: childPairCandidate(b1, %s, %t, %t) = %t; want %t", tt.name, tt.worktree, tt.main, tt.prunable, got, tt.want)
			}
		}
	})

	t.Run("AFailedFetchOrRegistration", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name        string
			kind        fetchFailure
			unreachable bool
		}{
			{"Cancelled", fetchCancelled, false},
			{"Layout", fetchLayout, false},
			{"Local", fetchLocal, false},
			{"Other", fetchOther, true},
		}
		for _, tt := range tests {
			if got := fetchEnd(tt.kind); got != tt.unreachable {
				t.Errorf("%s: fetchEnd() = %t; want %t", tt.name, got, tt.unreachable)
			}
		}

		clash := &boardengine.RegistrationError{Reason: "the name is taken"}
		registrations := []struct {
			name string
			err  error
			want error
		}{
			{"Registered", nil, nil},
			{"PushDeferredByAHeldLock", fmt.Errorf("register: %w", boardengine.ErrPushDeferred), nil},
			{"OriginUnreachable", fmt.Errorf("register: %w", boardengine.ErrOwnerOriginUnreachable), dobbyengine.ErrOriginUnreachable},
			{"Refused", clash, clash},
		}
		for _, tt := range registrations {
			if got := registrationFailure(tt.err); !errors.Is(got, tt.want) {
				t.Errorf("%s: registrationFailure() = %v; want %v", tt.name, got, tt.want)
			}
		}
	})

	t.Run("catchUpRefusalOf", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name  string
			kind  catchUpFailureKind
			cause string
			want  string
		}{
			{
				"Unreachable", catchUpUnreachable, "dial failed",
				"batten run: origin is unreachable, so the catch-up acted on no run; way forward: run lym batten run s1 again once origin answers",
			},
			{
				"Registration", catchUpRegistration, "machine registration refused: taken; way forward: rename",
				"batten run: machine registration refused: taken; way forward: rename",
			},
			{
				"Other", catchUpOther, "disk full",
				"batten run: the catch-up failed: disk full; way forward: fix the cause it names, then run lym batten run s1 again",
			},
		}
		for _, tt := range tests {
			if got := catchUpRefusalOf(tt.kind, "s1", tt.cause); got != tt.want {
				t.Errorf("%s: catchUpRefusalOf() = %q; want %q", tt.name, got, tt.want)
			}
		}
	})
}
