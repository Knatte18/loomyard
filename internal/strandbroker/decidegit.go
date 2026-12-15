// decidegit.go decides the git request: who may ask, and which request shape is taken.
// It also decides which stage, commit and reset the facts of the caller's own worktree admit.
// It decides which records commit and records pull the facts of its records worktree admit too.
// It decides which board commit and board pull the facts of the hub's Bolt checkout admit as well.

package strandbroker

import (
	"encoding/hex"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabricengine"
)

// The ways forward several git refusals share.
const (
	gitHostShell     = "work from a host shell"
	gitMergeContinue = "lym fabric merge --continue"
	gitMergeAbort    = "lym fabric merge --abort"
)

// gitCallerScope scopes the caller of a git request, which acts in its own worktree alone.
// It refuses a platform that cannot place callers, a program sender and any caller placed in the prime.
// It then applies the refusals every broker verb's caller is subject to.
func gitCallerScope(caller Record, facts Facts) (callerScope, error) {
	if err := checkBrokerPeer(facts); err != nil {
		return callerScope{}, err
	}
	// The prime is refused first, since the role rule would tell its caller to ask from elsewhere.
	if slices.ContainsFunc(facts.Worktrees, func(worktree Worktree) bool {
		return worktree.Path == caller.Worktree && worktree.Slug == ""
	}) {
		return callerScope{}, refuse(RuleGitPrime,
			"the prime's git dir is the common dir itself, so the broker runs no git operation in it", gitHostShell)
	}
	return newCallerScope(caller, facts)
}

// checkGitRequest refuses a request whose git body no operation takes, or whose pathspec leaves the worktree.
// It reads no facts.
func checkGitRequest(req Request) error {
	git := req.Git
	if git == nil {
		return malformedGitRequest("the request holds no git body")
	}
	switch git.Op {
	case string(fabricengine.HostGitStage):
		if git.Message != "" || git.AllowEmpty || git.Mode != "" || git.Target != "" {
			return malformedGitRequest("a stage takes pathspecs, all and update alone")
		}
		if git.All && git.Update {
			return malformedGitRequest("a stage takes all or update, not both")
		}
	case string(fabricengine.HostGitCommit):
		if len(git.Pathspecs) > 0 || git.All || git.Update || git.Mode != "" || git.Target != "" {
			return malformedGitRequest("a commit takes a message and allow-empty alone")
		}
	case string(fabricengine.HostGitReset):
		if len(git.Pathspecs) > 0 || git.All || git.Update || git.Message != "" || git.AllowEmpty {
			return malformedGitRequest("a reset takes a mode and a target alone")
		}
		switch fabricengine.ResetMode(git.Mode) {
		case fabricengine.ResetModeSoft, fabricengine.ResetModeMixed, fabricengine.ResetModeHard:
		default:
			return malformedGitRequest(fmt.Sprintf("%q is no reset mode", git.Mode))
		}
		if !isFullCommitID(git.Target) {
			return malformedGitRequest(fmt.Sprintf("the reset target %q is no full lowercase commit id", git.Target))
		}
	case string(fabricengine.HostGitRecordsCommit):
		if git.All || git.Update || git.Mode != "" || git.Target != "" {
			return malformedGitRequest("a records commit takes pathspecs, a message and allow-empty alone")
		}
		if git.Message == "" {
			return malformedGitRequest("a records commit takes a message")
		}
		if len(git.Pathspecs) == 0 && !git.AllowEmpty {
			return malformedGitRequest("a records commit takes pathspecs, or allow-empty for a commit that changes no file")
		}
	case string(fabricengine.HostGitBoardCommit):
		if git.All || git.Update || git.AllowEmpty || git.Mode != "" || git.Target != "" {
			return malformedGitRequest("a board commit takes pathspecs and a message alone")
		}
		if git.Message == "" || len(git.Pathspecs) == 0 {
			return malformedGitRequest("a board commit takes a message and pathspecs")
		}
	case string(fabricengine.HostGitRecordsPull), string(fabricengine.HostGitBoardPull):
		if len(git.Pathspecs) > 0 || git.All || git.Update || git.Message != "" || git.AllowEmpty || git.Mode != "" || git.Target != "" {
			return malformedGitRequest("a pull takes no field beside its operation")
		}
	default:
		return malformedGitRequest(fmt.Sprintf("%q is no git operation", git.Op))
	}
	for _, pathspec := range git.Pathspecs {
		// A leading colon is git's magic, which no read of the facts can follow.
		if strings.HasPrefix(pathspec, ":") || !filepath.IsLocal(filepath.Clean(pathspec)) {
			return refuse(RuleGitPathspec, fmt.Sprintf("the pathspec %q is no plain path inside the worktree", pathspec),
				"name a path plainly, inside the worktree")
		}
	}
	return nil
}

// malformedGitRequest refuses a git request of a shape no operation takes.
func malformedGitRequest(detail string) error {
	return refuse(RuleGitRequest, detail, "run the command through the git shim or a lym verb, which send the requests lym takes")
}

// isFullCommitID reports whether id is a whole SHA-1 or SHA-256 object id in lowercase hex.
func isFullCommitID(id string) bool {
	if len(id) != 40 && len(id) != 64 {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil && id == strings.ToLower(id)
}

// decideGit answers the git operation over the facts read of the checkout it acts in.
// That is the caller's own worktree, or its records worktree for a records commit or pull.
// For a board commit or pull it is the hub's Bolt checkout, whose own branch is the one its HEAD names.
func (s callerScope) decideGit(req Request) (Action, error) {
	if err := checkGitRequest(req); err != nil {
		return Action{}, err
	}
	git, facts := req.Git, s.facts.Git
	if facts.OwnRefusal != "" {
		return Action{}, refuse(RuleGitOwnBranch, facts.OwnRefusal, gitHostShell)
	}
	var err error
	switch git.Op {
	case string(fabricengine.HostGitStage):
		err = refuseEmbedded(git.Op, facts)
	case string(fabricengine.HostGitCommit):
		err = admitOwnBranchMove(facts)
	case string(fabricengine.HostGitReset):
		err = admitReset(fabricengine.ResetMode(git.Mode), facts)
	case string(fabricengine.HostGitRecordsCommit), string(fabricengine.HostGitBoardCommit):
		if err = refuseEmbedded(git.Op, facts); err == nil {
			err = admitOwnBranchMove(facts)
		}
	case string(fabricengine.HostGitRecordsPull), string(fabricengine.HostGitBoardPull):
		err = admitOwnBranchMove(facts)
	}
	if err != nil {
		return Action{}, err
	}
	return Action{Verb: VerbGit, Worktree: s.own, Starter: s.record.Name, Owner: ownerOf(s.own), Git: git}, nil
}

// refuseEmbedded refuses the stage, records commit or board commit op when it reaches a nested repository or gitlink.
// A stage's way forward is to stage the other paths by name;
// a records or board commit comes from a lym verb whose paths the caller does not choose,
// so its way forward is removing the repository.
func refuseEmbedded(op string, facts fabricengine.HostGitFacts) error {
	if len(facts.Embedded) == 0 {
		return nil
	}
	embedded := strings.Join(facts.Embedded, ", ")
	if op == string(fabricengine.HostGitStage) {
		return refuse(RuleGitEmbedded,
			fmt.Sprintf("the stage reaches a nested repository or gitlink: %s", embedded),
			"stage the other paths by name")
	}
	return refuse(RuleGitEmbedded,
		fmt.Sprintf("the %s reaches a nested repository or gitlink: %s", strings.ReplaceAll(op, "-", " "), embedded),
		"remove that repository or gitlink from the checkout the commit acts in")
}

// admitOwnBranchMove refuses a move of the own branch while the worktree is mid-operation or HEAD is off that branch.
func admitOwnBranchMove(facts fabricengine.HostGitFacts) error {
	// A rebase detaches HEAD, so the unfinished operation is named before the branch HEAD is on.
	if err := RefuseUnfinishedOperation(facts); err != nil {
		return err
	}
	if facts.HeadRef != facts.OwnName {
		return refuse(RuleGitHead, fmt.Sprintf("HEAD is not on the own branch %s", facts.OwnName),
			"git switch "+facts.OwnName)
	}
	return nil
}

// RefuseUnfinishedOperation refuses a worktree with an unfinished git operation, and names how that one is ended.
// It reads the InProgress and MergeInProgress fields of facts alone.
func RefuseUnfinishedOperation(facts fabricengine.HostGitFacts) error {
	if len(facts.InProgress) == 0 {
		return nil
	}
	return refuse(RuleGitInProgress,
		fmt.Sprintf("an operation is unfinished in the worktree: %s", strings.Join(facts.InProgress, ", ")),
		inProgressWayForward(facts))
}

// inProgressWayForward answers how the unfinished operation of facts is ended.
func inProgressWayForward(facts fabricengine.HostGitFacts) string {
	if slices.Contains(facts.InProgress, "rebase-merge") || slices.Contains(facts.InProgress, "rebase-apply") {
		return "the operator ends the rebase from a host shell"
	}
	discard := "git reset --hard with no commit, which drops the operation with the worktree's changes"
	if facts.MergeInProgress {
		return fmt.Sprintf("%s or %s, or %s", gitMergeContinue, gitMergeAbort, discard)
	}
	return discard
}

// admitReset refuses a reset in mode to the target the facts describe.
// A reset to the own tip or to HEAD's commit moves no ref.
func admitReset(mode fabricengine.ResetMode, facts fabricengine.HostGitFacts) error {
	if !facts.TargetIsCommit {
		return refuse(RuleGitRequest, "the reset target names no commit of the code store",
			"name a commit of the code store, as git log lists it")
	}
	moves := !facts.TargetIsOwnTip && !facts.TargetIsHead
	if moves {
		if err := admitOwnBranchMove(facts); err != nil {
			return err
		}
	} else if facts.HeadRef != "" && !facts.TargetIsHead {
		return refuse(RuleGitHead, fmt.Sprintf("the reset would move %s, the branch HEAD names", facts.HeadRef),
			fmt.Sprintf("git switch %s or git checkout --detach first", facts.OwnName))
	}
	if mode == fabricengine.ResetModeSoft && (facts.MergeInProgress || facts.Unmerged) {
		return refuse(RuleGitSoft, "a soft reset keeps the index, which holds an unfinished merge or an unresolved conflict",
			fmt.Sprintf("%s or %s, or a --mixed or --hard reset", gitMergeContinue, gitMergeAbort))
	}
	if !moves {
		return nil
	}
	if facts.Floor == "" || !facts.TargetHoldsFloor {
		return refuse(RuleGitFloor,
			fmt.Sprintf("the target does not hold the floor of %s, below which the branch may not move", facts.OwnName),
			"the operator resets from a host shell")
	}
	if !facts.TargetOnOwn && !facts.TargetInTrustedReflog {
		return refuse(RuleGitHistory, fmt.Sprintf("the target is no commit of the history of %s", facts.OwnName),
			"reset to a commit of the own branch's history")
	}
	return nil
}
