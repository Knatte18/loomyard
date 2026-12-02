// seedpush_test.go tests whether a failed seed push may have landed, and what is done about one origin never answered.

package fabriccore_test

import (
	"errors"
	"fmt"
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
	const recordsKept = "the seed push of the records branch ended without origin's answer: killed; %s, so the hub at /hub is kept and origin may hold refs/lym/heads/main-weft; " +
		"way forward: list what origin holds with `git -C /hub/main-weft ls-remote origin refs/lym/heads/main-weft`, " +
		"delete each ref listed with `git -C /hub/main-weft push origin --delete <ref>`, then remove the hub at /hub and run the same clone again"
	const boardKept = "the seed push of the board ended without origin's answer: killed; %s, so the hub at /hub is kept and origin may hold refs/lym/heads/bolt and refs/lym/heads/main-weft; " +
		"way forward: list what origin holds with `git -C /hub/main-weft ls-remote origin refs/lym/heads/bolt refs/lym/heads/main-weft`, " +
		"delete each ref listed with `git -C /hub/main-weft push origin --delete <ref>`, then remove the hub at /hub and run the same clone again"
	fill := fmt.Sprintf

	tests := []struct {
		name          string
		facts         fabriccore.UnansweredSeedPush
		wantStep      fabriccore.SeedPushStep
		wantErr       string
		wantLeaseLost bool
	}{
		{"OriginIsListedFirst", push(false, func(f *fabriccore.UnansweredSeedPush) { f.ListRead = false }), fabriccore.SeedPushListOrigin, "", false},
		{"UnreadOriginKeepsTheHub", push(false, func(f *fabriccore.UnansweredSeedPush) { f.ListError = errors.New("offline") }),
			fabriccore.SeedPushKeep, fill(recordsKept, "origin's records branch could not be read afterwards (offline)"), false},
		{"PushedTipIsWithdrawn", push(false, listed("pushed")), fabriccore.SeedPushWithdraw, "", false},
		{"FailedWithdrawalKeepsTheHub", push(false, withdrawn(errors.New("denied"))),
			fabriccore.SeedPushKeep, fill(recordsKept, "origin took the records branch, and withdrawing it failed (denied)"), false},
		{"WithdrawnRecordsRollBack", push(false, withdrawn(nil)), fabriccore.SeedPushRollBack,
			"origin took the records branch after its push ended without an answer, and the seed withdrew it: killed", false},
		{"WithdrawnBoardRollsBack", push(true, withdrawn(nil)), fabriccore.SeedPushRollBack,
			"origin took the records branch and, after its push ended without an answer, the board; the seed deleted the board: killed", false},
		{"RecordsAtTheLeasedTipKeepTheHub", push(false, listed("observed")),
			fabriccore.SeedPushKeep, fill(recordsKept, "origin does not hold the pushed records branch yet, and may still take it"), false},
		{"AbsentBoardKeepsTheHub", push(true, listed("")),
			fabriccore.SeedPushKeep, fill(boardKept, "origin does not hold the pushed board yet, and may still take it"), false},
		{"RecordsOfAnotherCloneRollBack", push(false, listed("other")), fabriccore.SeedPushRollBack, "killed", false},
		{"BoardOfAnotherCloneIsALostLease", push(true, listed("other")), fabriccore.SeedPushRollBack,
			"origin's board stands at another tip after the board's push ended without an answer (killed)", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := fabriccore.JudgeUnansweredSeedPush(tt.facts)
			gotErr := ""
			if got.Err != nil {
				gotErr = got.Err.Error()
			}
			if got.Step != tt.wantStep || gotErr != tt.wantErr || got.LeaseLost != tt.wantLeaseLost {
				t.Errorf("JudgeUnansweredSeedPush() = step %d, lease lost %v, error\n%s\nwant step %d, lease lost %v, error\n%s",
					got.Step, got.LeaseLost, gotErr, tt.wantStep, tt.wantLeaseLost, tt.wantErr)
			}
			if got.Step == fabriccore.SeedPushKeep && !errors.Is(got.Err, cause) {
				t.Errorf("JudgeUnansweredSeedPush() kept error %v does not wrap the push's cause", got.Err)
			}
		})
	}
}
