// seedpush_test.go tests whether a failed seed push may have landed, and what is done about one origin never answered.

package fabriccore_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestSeedPushMayHaveLanded(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name    string
		failure fabriccore.SeedPushFailure
		want    bool
	}{
		{"KilledGitMayHaveLanded", fabriccore.SeedPushFailure{GitRan: true, Killed: true}, true},
		{"ExitWithoutARejectionLineMayHaveLanded", fabriccore.SeedPushFailure{GitRan: true, Stderr: "fatal: the remote end hung up unexpectedly"}, true},
		{"RemoteRejectionLeftOriginAsItWas", fabriccore.SeedPushFailure{GitRan: true, Stderr: " ! [remote rejected] main (hook declined)"}, false},
		{"RejectionLeftOriginAsItWas", fabriccore.SeedPushFailure{GitRan: true, Stderr: " ! [rejected] main (stale info)"}, false},
		{"LostLeaseLeftOriginAsItWas", fabriccore.SeedPushFailure{LeaseLost: true, GitRan: true, Killed: true}, false},
		{"RefusedCredentialLeftOriginAsItWas", fabriccore.SeedPushFailure{AuthRefused: true, GitRan: true}, false},
		{"StallLeftOriginAsItWas", fabriccore.SeedPushFailure{GitRan: true, Stalled: true, Killed: true}, false},
		{"GitThatNeverRanLeftOriginAsItWas", fabriccore.SeedPushFailure{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := fabriccore.SeedPushMayHaveLanded(tt.failure); got != tt.want {
				t.Errorf("SeedPushMayHaveLanded(%+v) = %v; want %v", tt.failure, got, tt.want)
			}
		})
	}
}

func TestJudgeUnansweredSeedPush(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	cause := errors.New("killed")
	push := func(board bool, change func(*fabriccore.UnansweredSeedPush)) fabriccore.UnansweredSeedPush {
		f := fabriccore.UnansweredSeedPush{
			Ref: "refs/lym/heads/main-weft", RecordsRef: "refs/lym/heads/main-weft", HubPath: "/hub", RecordsPath: "/hub/main-weft",
			PushedTip: "pushed", ObservedTip: "observed", Cause: cause, ListRead: true,
		}
		if board {
			f.Board, f.Ref = true, "refs/lym/heads/bolt"
		}
		if change != nil {
			change(&f)
		}
		return f
	}
	listed := func(tip string) func(*fabriccore.UnansweredSeedPush) {
		return func(f *fabriccore.UnansweredSeedPush) { f.ListedTip = tip }
	}
	withdrawn := func(err error) func(*fabriccore.UnansweredSeedPush) {
		return func(f *fabriccore.UnansweredSeedPush) {
			f.ListedTip, f.WithdrawRan, f.WithdrawError = "pushed", true, err
		}
	}
	const boardKept = "way forward: list what origin holds with `git -C /hub/main-weft ls-remote origin refs/lym/heads/bolt refs/lym/heads/main-weft`, " +
		"delete each ref listed with `lym fabric git-push --dir /hub/main-weft -- origin --delete <ref>`" +
		" (the orch's or the operator's step, since any other agent session is refused a push by hand and asks the orch to run it)" +
		", then remove the hub at /hub and run the same clone again"

	tests := []struct {
		name          string
		facts         fabriccore.UnansweredSeedPush
		wantStep      fabriccore.SeedPushStep
		wantErrPart   string
		wantLeaseLost bool
	}{
		{"OriginIsListedFirst", push(false, func(f *fabriccore.UnansweredSeedPush) { f.ListRead = false }), fabriccore.SeedPushListOrigin, "", false},
		{"UnreadOriginKeepsTheHub", push(false, func(f *fabriccore.UnansweredSeedPush) { f.ListError = errors.New("offline") }), fabriccore.SeedPushKeep, "offline", false},
		{"PushedTipIsWithdrawn", push(false, listed("pushed")), fabriccore.SeedPushWithdraw, "", false},
		{"FailedWithdrawalKeepsTheHub", push(false, withdrawn(errors.New("denied"))), fabriccore.SeedPushKeep, "denied", false},
		{"WithdrawnRecordsRollBack", push(false, withdrawn(nil)), fabriccore.SeedPushRollBack, "killed", false},
		{"RecordsAtTheLeasedTipKeepTheHub", push(false, listed("observed")), fabriccore.SeedPushKeep, "killed", false},
		{"AbsentBoardKeepsTheHub", push(true, listed("")), fabriccore.SeedPushKeep, boardKept, false},
		{"RecordsOfAnotherCloneRollBack", push(false, listed("other")), fabriccore.SeedPushRollBack, "killed", false},
		{"BoardOfAnotherCloneIsALostLease", push(true, listed("other")), fabriccore.SeedPushRollBack, "killed", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := fabriccore.JudgeUnansweredSeedPush(tt.facts)
			gotErr := ""
			if got.Err != nil {
				gotErr = got.Err.Error()
			}
			if got.Step != tt.wantStep || (gotErr == "") != (tt.wantErrPart == "") || !strings.Contains(gotErr, tt.wantErrPart) || got.LeaseLost != tt.wantLeaseLost {
				t.Errorf("JudgeUnansweredSeedPush() = step %d, lease lost %v, error\n%s\nwant step %d, lease lost %v, error with\n%s",
					got.Step, got.LeaseLost, gotErr, tt.wantStep, tt.wantLeaseLost, tt.wantErrPart)
			}
			if got.Step == fabriccore.SeedPushKeep && !errors.Is(got.Err, cause) {
				t.Errorf("JudgeUnansweredSeedPush() kept error %v does not wrap the push's cause", got.Err)
			}
		})
	}
}
