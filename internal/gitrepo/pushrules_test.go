// pushrules_test.go pins the push destination, record and tracking ref choices,
// and the errors a failed push maps to.

package gitrepo

import (
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/go-git/go-git/v5/config"

	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestPushRules(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// destination is a push of main in a repository with the remotes origin, fork and mirror.
	destination := func(set func(*pushDestinationFacts)) pushDestinationAnswer {
		facts := pushDestinationFacts{
			branchRef: "refs/heads/main",
			remoteFetch: map[string][]config.RefSpec{
				"origin": {"+refs/heads/*:refs/remotes/origin/*", "+refs/heads/*:refs/remotes/second/*"},
				"fork":   {"+refs/heads/*:refs/remotes/fork/*"},
				"mirror": {"+refs/tags/*:refs/tags/*"},
			},
		}
		set(&facts)
		return choosePushDestination(facts)
	}
	upstream := func(f *pushDestinationFacts, remote string) {
		f.upstreamRemote, f.upstreamMerge = remote, "refs/heads/main"
	}
	toFork := pushDestinationAnswer{remote: "fork", configured: true, trackingRef: "refs/remotes/fork/main"}
	const oldSHA, newSHA = "1111111111111111111111111111111111111111", "2222222222222222222222222222222222222222"

	for _, tt := range []struct {
		name string
		got  any
		want any
	}{
		{
			"a named remote is pushed to and sets no upstream",
			destination(func(f *pushDestinationFacts) { f.remote, f.pushDefault = "fork", "origin" }),
			toFork,
		},
		{
			"the branch's push remote comes before the push default and the upstream",
			destination(func(f *pushDestinationFacts) {
				f.branchPushRemote, f.pushDefault = "fork", "origin"
				upstream(f, "origin")
			}),
			toFork,
		},
		{
			"the push default comes before the upstream",
			destination(func(f *pushDestinationFacts) {
				f.pushDefault = "fork"
				upstream(f, "origin")
			}),
			toFork,
		},
		{
			"the upstream remote is used when no push remote is named",
			destination(func(f *pushDestinationFacts) { upstream(f, "fork") }),
			toFork,
		},
		{
			"a branch with no upstream goes to origin, takes it as upstream, and tracks the first matching refspec",
			destination(func(*pushDestinationFacts) {}),
			pushDestinationAnswer{remote: "origin", configured: true, setUpstream: true, trackingRef: "refs/remotes/origin/main"},
		},
		{
			"an upstream with no merge ref is set again",
			destination(func(f *pushDestinationFacts) { f.upstreamRemote = "fork" }),
			pushDestinationAnswer{remote: "fork", configured: true, setUpstream: true, trackingRef: "refs/remotes/fork/main"},
		},
		{
			"a remote that is not configured records nothing",
			destination(func(f *pushDestinationFacts) { f.pushDefault = "/srv/records.git" }),
			pushDestinationAnswer{remote: "/srv/records.git"},
		},
		{
			"a remote whose refspecs miss the branch has no tracking ref",
			destination(func(f *pushDestinationFacts) { f.remote = "mirror" }),
			pushDestinationAnswer{remote: "mirror", configured: true},
		},

		{"nothing to record", recordsPush("", false), false},
		{"a tracking ref alone is recorded", recordsPush("refs/remotes/origin/main", false), true},
		{"an upstream alone is recorded", recordsPush("", true), true},

		{
			"a deleted branch with no tracking ref",
			chooseTrackingRefMove(trackingRefFacts{absent: true}),
			trackingRefNothing,
		},
		{
			"a tracking ref already at the sha",
			chooseTrackingRefMove(trackingRefFacts{sha: newSHA, current: newSHA, keepNewer: true}),
			trackingRefNothing,
		},
		{"a deleted branch", chooseTrackingRefMove(trackingRefFacts{current: oldSHA}), trackingRefDelete},
		{
			"keep-newer reads the ancestry first",
			chooseTrackingRefMove(trackingRefFacts{sha: newSHA, current: oldSHA, keepNewer: true}),
			trackingRefReadAncestry,
		},
		{
			"keep-newer keeps a descendant",
			chooseTrackingRefMove(trackingRefFacts{
				sha: oldSHA, current: newSHA, keepNewer: true, ancestryRead: true, currentDescends: true,
			}),
			trackingRefKeep,
		},
		{
			"keep-newer moves a ref that does not descend",
			chooseTrackingRefMove(trackingRefFacts{sha: newSHA, current: oldSHA, keepNewer: true, ancestryRead: true}),
			trackingRefUpdate,
		},
		{
			"without keep-newer the ref moves",
			chooseTrackingRefMove(trackingRefFacts{sha: oldSHA, current: newSHA}),
			trackingRefUpdate,
		},
		{
			"an absent ref is created",
			chooseTrackingRefMove(trackingRefFacts{sha: newSHA, absent: true, keepNewer: true}),
			trackingRefUpdate,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if !reflect.DeepEqual(tt.got, tt.want) {
				t.Errorf("got %+v; want %+v", tt.got, tt.want)
			}
		})
	}
}

func TestPushErrorMapping(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// Recorded from `git push <bare> refs/heads/main:refs/heads/main` against a remote that had moved on.
	// The recording is from 2026-12-20, with git version 2.53.0.
	fetchFirst := pushRejection("To /tmp/lym-1000/rbe5w/TestPush2965341895/001/remote.git\n" +
		" ! [rejected]        main -> main (fetch first)\n" +
		"error: failed to push some refs to '/tmp/lym-1000/rbe5w/TestPush2965341895/001/remote.git'\n" +
		"hint: Updates were rejected because the remote contains work that you do not\n" +
		"hint: have locally. This is usually caused by another repository pushing to\n" +
		"hint: the same ref. If you want to integrate the remote changes, use\n" +
		"hint: 'git pull' before pushing again.\n" +
		"hint: See the 'Note about fast-forwards' in 'git push --help' for details.\n")
	// Recorded against a remote whose pre-receive hook exits 1, on 2026-12-20 with git version 2.53.0.
	// The command was `git push --force-with-lease=refs/heads/main:<tip> <bare> <sha>:refs/heads/main`.
	hookDeclined := pushRejection("To /tmp/lym-1000/rbe5w/TestUpdateRemoteBranchLeased427563037/001/remote.git\n" +
		" ! [remote rejected] 8fbe47814fcdc125e4e65c5be6dbbd5a4abd8b87 -> main (pre-receive hook declined)\n" +
		"error: failed to push some refs to '/tmp/lym-1000/rbe5w/TestUpdateRemoteBranchLeased427563037/001/remote.git'\n")
	// Recorded against a remote whose branch had left the leased commit, on 2026-12-20 with git version 2.53.0.
	// The command was `git push --force-with-lease=refs/heads/main:<stale> <bare> <sha>:refs/heads/main`.
	staleLease := pushRejection("To /tmp/lym-1000/rbe5w/TestUpdateRemoteBranchLeased427563037/001/remote.git\n" +
		" ! [rejected]        8fbe47814fcdc125e4e65c5be6dbbd5a4abd8b87 -> main (stale info)\n" +
		"error: failed to push some refs to '/tmp/lym-1000/rbe5w/TestUpdateRemoteBranchLeased427563037/001/remote.git'\n")
	exhausted := fmt.Errorf("%w: after 3 attempts", ErrPushRetriesExhausted)
	noGit := errors.New("exec: git not found")

	// mapped is what a caller can tell about a mapped error.
	type mapped struct {
		failed, rejected, leaseLost, exhausted, wrapsInput bool
	}
	classify := func(got, input error) mapped {
		return mapped{
			failed:     got != nil,
			rejected:   errors.Is(got, ErrPushRejected),
			leaseLost:  errors.Is(got, ErrLeaseRejected),
			exhausted:  errors.Is(got, ErrPushRetriesExhausted),
			wrapsInput: got != nil && errors.Is(got, input),
		}
	}
	plain := func(input error) mapped { return classify(mapPlainPushError(input), input) }
	leased := func(input error) mapped {
		return classify(leasedPushError(input, "1111111111111111111111111111111111111111"), input)
	}
	pickedLine := func(stderr error, triggers []string) string {
		var gitErr *gitexec.GitError
		if !errors.As(stderr, &gitErr) {
			t.Fatalf("%v holds no git error", stderr)
		}
		line, _ := lastLineHolding(gitErr.Stderr, triggers)
		return line
	}

	for _, tt := range []struct {
		name string
		got  any
		want any
	}{
		{"a landed plain push", plain(nil), mapped{}},
		{"a plain non-fast-forward", plain(fetchFirst), mapped{failed: true, rejected: true}},
		{"a plain push a hook declines", plain(hookDeclined), mapped{failed: true, rejected: true}},
		{"a plain push out of retries", plain(exhausted), mapped{failed: true, exhausted: true, wrapsInput: true}},
		{"a plain push that ran no git", plain(noGit), mapped{failed: true, wrapsInput: true}},

		{"a stale lease", leased(staleLease), mapped{failed: true, leaseLost: true}},
		{"a leased push a hook declines", leased(hookDeclined), mapped{failed: true, wrapsInput: true}},
		{"a leased push that ran no git", leased(noGit), mapped{failed: true, wrapsInput: true}},

		{
			"the picked line is the refused ref's",
			pickedLine(hookDeclined, rebaseRetryTriggers),
			"! [remote rejected] 8fbe47814fcdc125e4e65c5be6dbbd5a4abd8b87 -> main (pre-receive hook declined)",
		},
		{"no line holds a trigger", pickedLine(hookDeclined, authRefusalTriggers), ""},

		{"the round of a landed push", roundOutcomeOf(nil), roundOutcome{}},
		{
			"the round of a git failure",
			roundOutcomeOf(&gitexec.GitError{Args: []string{"push"}, Dir: "/repo", ExitCode: 1, Stderr: "refused", Stalled: true}),
			roundOutcome{Git: &roundGitError{Args: []string{"push"}, Dir: "/repo", ExitCode: 1, Stderr: "refused", Stalled: true}},
		},
		{"the round of another failure", roundOutcomeOf(noGit), roundOutcome{Failure: "exec: git not found"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if !reflect.DeepEqual(tt.got, tt.want) {
				t.Errorf("got %+v; want %+v", tt.got, tt.want)
			}
		})
	}
}
