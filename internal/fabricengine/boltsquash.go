// boltsquash.go is the one file that rewrites the board branch's history: the daily squash that folds its old days.
// It reads the facts the squash rule asks for and runs the rule's squash actions.
//
// The prime dobby runs the squash once a day.
// It does so only with `fabric.bolt_squash` on and where the hub's root is not read as owned elsewhere.
// The rebuild reuses every tree of the chain it folds, and is checked against that chain before anything is pushed.
// The push is leased on the tip the squash read,
// so a branch that moved since is refused and nothing is overwritten.

package fabricengine

import (
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
)

// BoltSquashKey is the key, under the fabric module, of the switch that turns the board's daily squash on.
const BoltSquashKey = "bolt_squash"

// BoltSquashOutcome is how a squash attempt ended.
type BoltSquashOutcome string

// The ways a squash attempt ends.
const (
	// BoltSquashed is a squash that was pushed to origin.
	BoltSquashed BoltSquashOutcome = "squashed"
	// BoltSquashNothing is a board branch with no unfolded commit before the cutoff.
	BoltSquashNothing BoltSquashOutcome = "nothing to fold"
	// BoltSquashLeaseRefused is a push origin rejected because the board branch moved off the tip the squash read.
	BoltSquashLeaseRefused BoltSquashOutcome = "lease refused"
	// BoltSquashRefused is a push origin refused for any other reason.
	BoltSquashRefused BoltSquashOutcome = "refused"
	// BoltSquashFailed is an attempt that stopped before its push.
	BoltSquashFailed BoltSquashOutcome = "failed"
)

// BoltSquashFold is one group of commits a squash folded into a single commit.
type BoltSquashFold struct {
	// Value is the yyyy-mm-dd day the group folds, or the baseline's name for the baseline.
	Value string
	// Commits is how many commits the group folded.
	Commits int
}

// BoltSquashResult is what a squash attempt did.
type BoltSquashResult struct {
	fabriclayout.MutationRecord
	// Outcome is how the attempt ended.
	Outcome BoltSquashOutcome
	// Folds are the groups a pushed squash folded, oldest first; empty for any other outcome.
	Folds []BoltSquashFold
	// OldTip is the board branch's tip the attempt read, empty when it stopped before reading one.
	OldTip string
	// NewTip is the tip a pushed squash moved origin's board branch to, empty when none was pushed.
	NewTip string
	// Losses are the local changes the attempt's push and pulls lost or refused in their replays.
	Losses []ReplayLoss
}

// squashHooks are the points a test reaches into a squash attempt;
// every field is nil in production.
type squashHooks struct {
	// afterPull runs after the attempt's pull, before it fetches and reads the tips.
	afterPull func()
	// beforeImport rewrites the chain the attempt is about to write.
	beforeImport func(chain []fabriccore.ChainCommit) []fabriccore.ChainCommit
	// beforePush runs before the attempt's leased push.
	beforePush func()
}

// Squash folds the old days of the board branch's history, as of now, and pushes the result to origin.
// It first pushes what the board owes origin and pulls.
// The folded history is new commits over trees the old history already holds.
// It moves origin's board branch only from the tip it read, and only after the rebuilt history matched the one read.
// The board checkout then realigns onto the squashed history through a closing pull.
// When the tip the squash read is itself folded,
// a board commit made before the closing pull gets the ordinary handling of a diverged board, which drops no commit;
// that needs a board with no commit for over seven days and a board write during the attempt.
// Up to the push it holds no board write lock and no push lock; the pulls and the push take their own.
// A squash held by opts.SkipGit or opts.SkipPush reads nothing and pushes nothing.
// The result's error names the way forward of every outcome but a squash and a branch with nothing to fold;
// a pushed squash whose closing pull failed returns that failure, with its way forward, beside its outcome.
func (b *Bolt) Squash(now time.Time, opts SyncOptions) (BoltSquashResult, error) {
	rec := NewMutations(filepath.Dir(b.path))
	read := &boltSquashRead{b: b, facts: fabriccore.BoltSquashFacts{
		SkipGit:   opts.SkipGit,
		SkipPush:  opts.SkipPush,
		SwitchKey: configengine.KeyName("fabric", BoltSquashKey),
		Now:       now,
		BoardPath: b.path,
	}}
	reader := newSnapshotReader()
	read.register(reader)
	env := newRunEnv(nil, nil, rec, reader)
	env.sync, env.squash = opts, b.squash

	// The empty phase request publishes the facts above to the rule before it answers.
	start := fabriccore.Answer{Phase: fabriccore.PhaseUnderLock}
	snapshot, err := runRule(fabriccore.BoltSquashRule, start, reader, nil, env, nil)

	result := BoltSquashResult{OldTip: snapshot.BoltSquash.LocalTip, Losses: rec.TakeReplayLosses()}
	result.Mutations = rec.Snapshot()
	if err != nil {
		result.Outcome = BoltSquashFailed
		return result, err
	}
	end := fabriccore.BoltSquashVerdict(snapshot)
	result.Outcome = BoltSquashOutcome(end.Outcome)
	if result.Outcome == BoltSquashed {
		result.NewTip = snapshot.BoltSquash.NewTip
		for _, group := range end.Plan.Groups {
			result.Folds = append(result.Folds, BoltSquashFold{Value: group.Value, Commits: group.Commits})
		}
	}
	return result, end.Err
}

// boltSquashRead reads what the squash rule asks for.
type boltSquashRead struct {
	b     *Bolt
	facts fabriccore.BoltSquashFacts
}

// register registers the squash's fields on reader, and has the snapshot carry the facts they read.
// A failed read is kept in the facts, so it never ends the rule here.
func (s *boltSquashRead) register(reader *snapshotReader) {
	repo := func() *gitrepo.Repo { return reader.repo(s.b.path) }
	reader.field(fabriccore.FieldBoltSquashTips, func(*fabriccore.Snapshot) error {
		if s.b.squash.afterPull != nil {
			s.b.squash.afterPull()
		}
		s.facts.TipsRead = true
		s.facts.LocalTip, s.facts.UpstreamTip, s.facts.TipsErr = readBoltSquashTips(repo())
		return nil
	})
	reader.field(fabriccore.FieldBoltSquashChain, func(*fabriccore.Snapshot) error {
		s.facts.ChainRead = true
		s.facts.Chain, s.facts.ChainErr = firstParentChain(repo(), s.facts.LocalTip)
		return nil
	})
	reader.field(fabriccore.FieldBoltSquashNewTip, func(snapshot *fabriccore.Snapshot) error {
		s.facts.NewTipRead = true
		s.facts.NewTip, s.facts.NewTipErr = importedBoltSquashTip(snapshot.Outcomes)
		return nil
	})
	reader.field(fabriccore.FieldBoltSquashRebuilt, func(*fabriccore.Snapshot) error {
		s.facts.RebuiltRead = true
		s.facts.Rebuilt, s.facts.RebuiltErr = firstParentChain(repo(), s.facts.NewTip)
		return nil
	})
	reader.publishing(func(snapshot *fabriccore.Snapshot) {
		snapshot.BoltSquash = s.facts
	})
}

// readBoltSquashTips fetches origin into repo and returns the board branch's tip and its upstream's.
func readBoltSquashTips(repo *gitrepo.Repo) (local, upstream string, err error) {
	if err := repo.Fetch(); err != nil {
		return "", "", fmt.Errorf("fetch origin before the board squash: %w", err)
	}
	if local, err = repo.CurrentSHA(); err != nil {
		return "", "", fmt.Errorf("read the board branch's tip: %w", err)
	}
	if upstream, err = repo.UpstreamSHA(); err != nil {
		return "", "", fmt.Errorf("read the board branch's upstream tip: %w", err)
	}
	return local, upstream, nil
}

// importedBoltSquashTip returns the tip the squash's import produced.
func importedBoltSquashTip(outcomes []fabriccore.Outcome) (string, error) {
	for _, outcome := range outcomes {
		if outcome.Action.Kind == fabriccore.ActionBoltSquashImport && outcome.Produced.Commit != "" {
			return outcome.Produced.Commit, nil
		}
	}
	return "", errors.New("the squash's import produced no tip")
}

// runBoltSquashOwedPush pushes the commits the board checkout at the action's Path owes origin.
// The push takes its own locks.
func runBoltSquashOwedPush(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	return fabriccore.Produced{}, NewBolt(action.Path).PushRecorded(env.sync, env.rec)
}

// runBoardPull pulls Bolt at the action's Path with the run's sync options, extending the run's record with what moved.
func runBoardPull(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	skip, detail, err := NewBolt(action.Path).Pull(env.sync, env.rec)
	return fabriccore.Produced{Pulled: &fabriccore.BoardPull{Skip: skip, SkipDetail: detail, Err: err}}, err
}

// runBoltSquashImport writes the action's Chain as new commits on top of its KeptTip, or as a root when that is empty.
// It produces the last commit written, and moves no ref.
func runBoltSquashImport(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	chain := action.Chain
	if env.squash.beforeImport != nil {
		chain = env.squash.beforeImport(chain)
	}
	commits := make([]gitrepo.ChainCommit, len(chain))
	for i, commit := range chain {
		commits[i] = gitrepo.ChainCommit(commit)
	}
	shas, err := env.reader.repo(action.Path).ImportChain(action.KeptTip, commits)
	if err != nil {
		return fabriccore.Produced{}, fmt.Errorf("write the squashed board history: %w", err)
	}
	return fabriccore.Produced{Commit: shas[len(shas)-1]}, nil
}

// runBoltSquashPush moves origin's board branch to the action's SHA, leased on its Expect, from the checkout at Path.
// It handles both layouts of the checkout's origin.
// It records the moved ref once the push landed.
func runBoltSquashPush(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	if env.squash.beforePush != nil {
		env.squash.beforePush()
	}
	repo := env.reader.repo(action.Path)
	branch, _, err := repo.HeadRef()
	if err != nil {
		return fabriccore.Produced{}, fmt.Errorf("read the board branch: %w", err)
	}
	ns, err := originNamespaceAt(repo, action.Path)
	if err != nil {
		return fabriccore.Produced{}, err
	}
	if err := repo.UpdateRemoteBranchLeased(originRemoteName, branch, action.SHA, action.Expect, ns); err != nil {
		return fabriccore.Produced{}, err
	}
	env.rec.AppendRef(fabriclayout.KindRemoteBranchUpdated, originRemoteName+"/"+branch, action.SHA)
	return fabriccore.Produced{}, nil
}
