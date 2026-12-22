// pushretry_integration_test.go pins push-retry behavior against a real bare remote.
// The remote refuses every pushed ref and reports "cannot lock ref" for each.
// It checks that the retry exhausts before the rebase-retry or the ErrPushRejected mapping is consulted,
// and that a tag pushed by its full ref is retried on the short name git prints for it.

package gitrepo

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// hookRuns returns how many pushes the refusing hook logged at hookLog.
func hookRuns(t *testing.T, hookLog string) int {
	t.Helper()

	logged, err := os.ReadFile(hookLog)
	if err != nil {
		t.Fatalf("read hook log: %v", err)
	}
	return strings.Count(string(logged), "run")
}

func TestPlainPushPrimitives_ExhaustedRetryWrapsSentinelAndNeverRebases(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	for _, tc := range []struct {
		name string
		push func(r *Repo) error
	}{
		{"Push", func(r *Repo) error { return r.Push(RefNamespace{}) }},
		{"PushRebaseFree", func(r *Repo) error { return r.PushRebaseFree(RefNamespace{}) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			clonePath, hookLog := NewRefusingRemoteClone(t, "refs/heads")

			gitkit.CommitFile(t, clonePath, "second.txt", "second", "second commit")
			headBefore := gitkit.RevParse(t, clonePath, "HEAD")

			var sleeps []time.Duration
			repo := New(clonePath)
			repo.pushSleep = func(delay time.Duration) { sleeps = append(sleeps, delay) }

			err := tc.push(repo)

			if !errors.Is(err, ErrPushRetriesExhausted) {
				t.Errorf("err = %v; want it to wrap ErrPushRetriesExhausted", err)
			}
			if errors.Is(err, ErrPushRejected) {
				t.Errorf("err = %v; must not map to ErrPushRejected", err)
			}
			if runs := hookRuns(t, hookLog); runs != pushMaxAttempts {
				t.Errorf("hook ran %d times; want %d", runs, pushMaxAttempts)
			}
			wantSleeps := []time.Duration{time.Second, 2 * time.Second, 4 * time.Second}
			if !reflect.DeepEqual(sleeps, wantSleeps) {
				t.Errorf("sleeps = %v; want %v", sleeps, wantSleeps)
			}
			if headAfter := gitkit.RevParse(t, clonePath, "HEAD"); headAfter != headBefore {
				t.Errorf("HEAD moved from %s to %s; the retry must not rebase", headBefore, headAfter)
			}
			for _, rebaseDir := range []string{"rebase-merge", "rebase-apply"} {
				if _, statErr := os.Stat(filepath.Join(clonePath, ".git", rebaseDir)); statErr == nil {
					t.Errorf("a rebase is in progress (%s exists)", rebaseDir)
				}
			}
		})
	}
}

func TestPushWithRetry_RetriesARealRefusalOfATagPushedByItsFullRef(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	clonePath, hookLog := NewRefusingRemoteClone(t, "refs/tags")
	const tagRef = "refs/tags/archive/slug/0123456789ab"
	gitkit.Git(t, clonePath, "tag", strings.TrimPrefix(tagRef, "refs/tags/"))
	delays := []time.Duration{time.Millisecond, 2 * time.Millisecond}

	var sleeps []time.Duration
	err := PushWithRetry(func() error {
		_, err := gitexec.Run([]string{"push", "origin", tagRef}, clonePath)
		return err
	}, tagRef, RefNamespace{}, delays, func(delay time.Duration) { sleeps = append(sleeps, delay) })

	if !errors.Is(err, ErrPushRetriesExhausted) {
		t.Errorf("err = %v; want it to wrap ErrPushRetriesExhausted", err)
	}
	if runs := hookRuns(t, hookLog); runs != len(delays)+1 {
		t.Errorf("hook ran %d times; want %d", runs, len(delays)+1)
	}
	if !reflect.DeepEqual(sleeps, delays) {
		t.Errorf("sleeps = %v; want %v", sleeps, delays)
	}
}
