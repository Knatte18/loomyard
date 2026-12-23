// ownerset.go holds the owner write, which alone records a beam project's owner machine and the hub's prime owner.
//
// SetOwners records a machine as the owner of named beam projects in one pull-first Bolt commit and pushes it;
// ReadOwners reads the owners a board directory's local board.json records;
// PullBolt brings the Bolt level with origin before a read that needs it.

package boardengine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/state"
)

// OwnerWritePrime is the key under which OwnerWrite names the hub's prime owner in Recorded and Lost.
const OwnerWritePrime = "prime"

// ownerPushRetryWait is how long a board write waits between pushes while a held lock defers them.
// Each board sync attempt also waits this long for a lock.
const ownerPushRetryWait = time.Second

// ownerPushAttempts bounds the pushes of a board write other than a claim while a held lock keeps deferring them.
// It waits out a burst of other board writes, one retry wait apart, before the write refuses.
const ownerPushAttempts = 20

// ErrOwnerOriginUnreachable is returned, wrapped, by an owner write that needs origin and found it unreachable.
// Callers match it with errors.Is.
var ErrOwnerOriginUnreachable = errors.New("board: origin is unreachable, so the owner write was not pushed")

// ErrClaimPushRefused is returned, wrapped, by a claim write committed locally and not pushed.
// Origin refused its push over a moved ref.
// A sync of the board and a retry of the claim can clear it; callers match it with errors.Is.
var ErrClaimPushRefused = errors.New("board: the claim was committed and its push was refused")

// ErrPushDeferred is returned, wrapped, by a board write whose push a held board lock deferred past every retry.
// A claim never returns it.
// The commit stands locally, so a board sync carries it and a re-run of the write goes through.
// Callers match it with errors.Is.
var ErrPushDeferred = errors.New("board: a held board lock deferred the push of the commit, and the board is still ahead of origin")

// PullBolt brings the Bolt at boardDir level with its upstream through a pull-first write of nothing.
// Each local change the pull's replay lost or refused is recorded in the hub's event record.
// BOARD_SKIP_GIT and BOARD_SKIP_PUSH skip the pull, as they skip the owner write's.
// An unreachable origin returns an error wrapping ErrOwnerOriginUnreachable.
// A Bolt that cannot be brought level returns an error naming the detail.
// The pull goes through the pause gate ctx carries, else the process's,
// and a wait there that the carried gate's context ends returns that context's error.
// The end of the context also ends a remote git call that runs under it.
func PullBolt(ctx context.Context, boardDir string) error {
	skip := ApplySkipEnv(Config{})
	if skip.SkipGit || skip.SkipPush {
		return nil
	}
	nothing := fabricengine.BoltWrite{Message: "board: pull", Write: func() ([]string, error) { return nil, nil }}
	rec := fabricengine.NewMutations(filepath.Dir(boardDir))
	result, err := fabricengine.NewBolt(boardDir).PullThenCommitWritten(ctx, []fabricengine.BoltWrite{nothing}, rec)
	AppendReplayLosses(boardDir, "", rec.TakeReplayLosses())
	if err != nil {
		return err
	}
	return boltSkipError(result.Skipped, result.SkipDetail, "the board could not be brought up to date")
}

// OwnerRequest describes an owner write.
// It records Machine as the owner of the root project and of beam projects, or claims one entry for it.
// With Replace it instead takes over the prime and the open beam projects recorded under the names Replace lists.
type OwnerRequest struct {
	// Machine is the owner to record, this machine's name; empty is refused.
	Machine string
	// Identity is this machine's identity.
	// When its ID is set, the write registers the machine in the same commit, after a check against the registry it pulled.
	// Its Name must equal Machine.
	// A request with no Identity registers nothing.
	Identity machinename.Identity
	// Slugs names the entries to write; an absent, done or note entry is left alone.
	// Only a beam project records an owner, so a task or grouping project named without Claim or Beam is not written.
	Slugs []string
	// Prime records Machine as the hub's prime owner, the root project's, as well.
	Prime bool
	// Takeover writes over an owner that reads as another machine.
	// Without it such an entry the request names is left alone and reported in OwnerWrite.Lost.
	// Replace takes only entries whose recorded owner it names.
	Takeover bool
	// Replace names the machine names whose recorded owners the write takes over.
	// They are this machine's former names, and only `lym machine name`'s sweep passes them.
	// After the write's pull it selects the prime and every open beam project whose recorded owner is one of the names.
	// It goes with no Slugs, Prime, Claim or Takeover.
	// Empty entries select nothing.
	Replace []string
	// Claim is a run status written on the one slug in the same commit; it records no owner and needs exactly one slug.
	// Only a task or beam project takes a claim, and an entry another machine owns is reported in OwnerWrite.Lost.
	Claim string
	// Beam sets the beam flag and the project recipe on each project the write records, in the same commit as the owner.
	Beam bool
	// RootDriven, with Beam, marks each project the write makes a beam as root-driven, and records no owner on it.
	// A project that is a beam already keeps its mark.
	// Without Takeover, a root-driven beam the request names keeps no owner;
	// with it, the write records the owner and makes the beam self-driven, as `lym adopt` of the beam does.
	RootDriven bool
	// RootDrive clears the recorded owner of each named open beam project and marks it root-driven,
	// so it reads the owner of the worktree above it, whose dobby and orch then drive its tasks.
	// A named entry that is no beam, or is root-driven already, is left alone.
	// It goes with Slugs alone: no Prime, Claim, Takeover, Replace or Beam.
	RootDrive bool
	// BeamColor picks the colour of a beam without one, given the colours the other open beams hold; nil records none.
	BeamColor func(held []string) string
	// ParentOf gives an entry's parent slug, "" for the prime, as a read judges it; nil reads every parent as the prime.
	ParentOf func(slug string) (string, error)
	// Sleep waits out the retry delay after a held lock deferred the push; nil sleeps.
	Sleep func(time.Duration)
	// BackoffSleep sleeps one delay of the push backoff between the retries of the push to origin; nil sleeps.
	BackoffSleep func(time.Duration)
	// BeforePush runs once between the commit and the first push; nil in production.
	BeforePush func()
	// Context carries the network gate the write's pull and pushes go through, ahead of the process's; nil carries none.
	// A wait there that the carried gate's context ends fails the write with that context's error.
	// The end of the context also ends a remote git call that runs under it.
	Context context.Context
}

// OwnerWrite reports the entries an owner write recorded, and those that another owner keeps.
type OwnerWrite struct {
	// Recorded lists the slugs, and OwnerWritePrime, whose owner reads as the request's Machine after the push.
	// They are the slugs the request named, the prime when asked, and those its replace set selected.
	Recorded []string
	// Lost maps a slug, or OwnerWritePrime, to the owner that stands instead of the request's Machine.
	Lost map[string]string
}

// SetOwners records req.Machine as owner of the beam projects among req.Slugs, and of the prime if req.Prime is set.
// It makes one commit of the board at boardDir, then pushes it.
// With req.Claim it writes the run status of the one slug instead, and records no owner.
// The commit is made after the board is brought up to date with its upstream, so a stale copy is never written over.
// Without req.Takeover, a named entry whose effective owner is another machine is neither written nor claimed,
// and it is reported in Lost; req.Replace selects only entries whose recorded owner it names.
// With req.Beam a named project that holds an account or run settings is refused, and nothing is written.
// With req.Identity it also registers the machine in the same commit and push,
// and a registration the registry refuses returns that refusal with nothing written.
// A competing write that origin already holds wins over the replay of this one,
// and the re-read after the push reports what stands.
// Each local change the pull's or the push's replay lost or refused is recorded in the hub's event record.
// An unreachable origin returns ErrOwnerOriginUnreachable, wrapped with its detail.
// A pull that cannot bring the board up to date is refused with an error naming the way forward.
// A push a held lock defers is pushed again, as a board sync pushes it, until it lands or a bound runs out.
// A push still deferred then is refused the same way, bar a claim's.
// A claim's push that stays deferred is left to the board's background pusher.
// The claim then stands as written, so a start beside another run's board write goes on.
// A claim push that origin refuses over a moved ref returns ErrClaimPushRefused, wrapped with the push's error.
// BOARD_SKIP_GIT writes board.json with no pull, commit or push, and BOARD_SKIP_PUSH commits with no pull or push.
func SetOwners(boardDir string, req OwnerRequest) (OwnerWrite, error) {
	if req.Machine == "" {
		return OwnerWrite{}, errors.New("board: the owner write names no machine: take this machine's name from internal/machinename.Name, which fails when the name cannot be read")
	}
	if req.Identity.Name != "" && req.Identity.Name != req.Machine {
		return OwnerWrite{}, fmt.Errorf("board: the owner write names the machine %q and the identity %q: pass the identity's name as the machine", req.Machine, req.Identity.Name)
	}
	if req.Claim != "" && len(req.Slugs) != 1 {
		return OwnerWrite{}, fmt.Errorf("board: a claim status goes with exactly one slug, and the owner write names %d", len(req.Slugs))
	}

	if len(req.Replace) > 0 && (len(req.Slugs) > 0 || req.Prime || req.Claim != "" || req.Takeover) {
		return OwnerWrite{}, errors.New("board: the replace set goes with no slugs, prime, claim or takeover: pass it from `lym machine name`'s sweep alone")
	}
	if req.RootDrive && (req.Prime || req.Claim != "" || req.Takeover || len(req.Replace) > 0 || req.Beam) {
		return OwnerWrite{}, errors.New("board: the root-drive write goes with slugs alone: pass no prime, claim, takeover, replace set or beam flag beside it")
	}

	cfg := ApplySkipEnv(Config{Path: boardDir})
	opts := fabricengine.SyncOptions{SkipGit: cfg.SkipGit, SkipPush: cfg.SkipPush, BackoffSleep: req.BackoffSleep, Context: req.Context}
	bolt := fabricengine.NewBolt(boardDir)

	var written []string
	lost := map[string]string{}
	write := func() ([]string, error) {
		var paths []string
		var err error
		written, paths, err = writeOwners(boardDir, req, lost)
		return paths, err
	}

	message := ownerWriteMessage(req)
	if cfg.SkipGit || cfg.SkipPush {
		if _, _, err := bolt.CommitWritten(message, write, opts); err != nil {
			return OwnerWrite{}, err
		}
	} else {
		rec := fabricengine.NewMutations(filepath.Dir(boardDir))
		result, err := bolt.PullThenCommitWritten(networkContext(req.Context), []fabricengine.BoltWrite{{Message: message, Write: write}}, rec)
		AppendReplayLosses(boardDir, "", rec.TakeReplayLosses())
		if err != nil {
			return OwnerWrite{}, err
		}
		if err := boltSkipError(result.Skipped, result.SkipDetail, "board: the owner write was refused, since the board could not be brought up to date"); err != nil {
			return OwnerWrite{}, err
		}
		if req.BeforePush != nil {
			req.BeforePush()
		}
		sleep := req.Sleep
		if sleep == nil {
			sleep = time.Sleep
		}
		if err := pushOwnerCommit(boardDir, bolt, opts, rec, sleep, req.Claim != ""); err != nil {
			return OwnerWrite{}, err
		}
	}

	owners, err := ReadOwners(boardDir)
	if err != nil {
		return OwnerWrite{}, err
	}
	return settleOwnerWrite(owners, req, written, lost)
}

// writeOwners sets the owners req asks for on the board at boardDir, then saves and renders it.
// The owners include those its replace set selects.
// It returns the names it wrote, OwnerWritePrime among them, and the board-relative paths it changed.
// An entry left alone for an owner elsewhere is added to lost with that owner.
// A request with an identity is checked against the registry before any owner is touched.
// It registers the machine in the same save.
// The caller holds the board write lock.
func writeOwners(boardDir string, req OwnerRequest, lost map[string]string) (written, paths []string, err error) {
	store := NewStore(boardDir)
	store.parentOf = req.ParentOf
	if err := store.Load(); err != nil {
		return nil, nil, err
	}
	written, registered, err := planOwnerWrite(store, req, lost)
	if err != nil || (len(written) == 0 && !registered) {
		return nil, nil, err
	}
	paths, err = saveAndRenderOwnerWrite(boardDir, store)
	if err != nil {
		return nil, nil, err
	}
	return written, paths, nil
}

// renderOwnerWrite renders the board's output files from store when its config loads.
// It returns the paths the render wrote or removed.
// A board whose config does not load is left unrendered, and the next write renders it.
func renderOwnerWrite(boardDir string, store *Store) ([]string, error) {
	tasks, primeOwner, holds := store.Tasks(), store.primeOwner, store.holds
	cfg, err := LoadConfig(configengine.Dirs{Board: boardDir}, "board")
	if err != nil {
		logger.Warn("boardengine: the owner write is not rendered, since the board config did not load", "path", boardDir, "error", err)
		return nil, nil
	}
	now := time.Now()
	files, err := Render(tasks, primeOwner, holds, cfg.Outputs(), now)
	if err != nil {
		return nil, fmt.Errorf("render: %w", err)
	}
	previous := readRenderManifest(boardDir)
	if err := RenderToDisk(boardDir, tasks, primeOwner, holds, cfg.Outputs(), now); err != nil {
		return nil, fmt.Errorf("render: %w", err)
	}
	var paths []string
	for name := range files {
		paths = append(paths, name)
	}
	for _, name := range previous {
		if _, kept := files[name]; !kept {
			paths = append(paths, name)
		}
	}
	slices.Sort(paths)
	return paths, nil
}

// pushOwnerCommit pushes the committed board write, an owner, a claim or a status, of the Bolt at boardDir.
// When a held lock deferred the first push, it pushes once more after sleep.
// A claim whose second push is still deferred is committed all the same:
// it starts the board's background pusher to carry the commit and returns nil.
// Any other write still deferred runs a board sync after each sleep, until the board is level or the attempts run out.
// That sync commits what other writers left uncommitted, then pushes.
// Each local change a push's replay lost or refused is recorded in the hub's event record, the push's error or not.
// An unreachable origin is ErrOwnerOriginUnreachable wrapped with the push's error,
// and any other failed push is returned wrapped with its way forward.
// For a claim, a push rejected over a moved ref also wraps ErrClaimPushRefused.
// A push that the end of its context stopped starts the board's background pusher to carry the commit,
// and it still returns its error.
// A push that leaves the board level with origin removes the board's entry from the hub's push ledger.
func pushOwnerCommit(boardDir string, bolt *fabricengine.Bolt, opts fabricengine.SyncOptions, rec *fabricengine.Mutations, sleep func(time.Duration), claim bool) error {
	startBoardPusher := func() {
		if err := SpawnSync(boardDir); err != nil {
			logger.Warn("boardengine: the board pusher did not start, so the commit stays for the board's next push", "path", boardDir, "error", err)
		}
	}
	for attempt := 1; ; attempt++ {
		if err := pushOwnerAttempt(boardDir, bolt, opts, rec, attempt); err != nil {
			AppendReplayLosses(boardDir, "", rec.TakeReplayLosses())
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				logger.Info("boardengine: the context of the push ended, so the board pusher is started", "path", boardDir)
				startBoardPusher()
			}
			return ownerPushError(err, claim)
		}
		ahead, err := bolt.HasUnpushed()
		// Appended after the read, since the append's own commit leaves the board ahead until the pusher it starts pushes it.
		AppendReplayLosses(boardDir, "", rec.TakeReplayLosses())
		if err != nil {
			return fmt.Errorf("board: read whether the owner commit was pushed: %w", err)
		}
		if !ahead {
			SettleOwedPush(boardDir)
		}
		retry, startPusher, err := afterOwnerPush(attempt, ahead, claim)
		if startPusher {
			logger.Info("boardengine: the claim's push stays deferred after its retry, so the board pusher is started", "path", boardDir)
			startBoardPusher()
		}
		if !retry {
			return err
		}
		sleep(ownerPushRetryWait)
	}
}

// pushOwnerAttempt makes the attempt-th push of a board write's commit.
// The first two push the Bolt's commits, and a later one runs a board sync that waits a bounded time for its locks.
// A sync whose locks stay held returns nil, so the caller reads the board as still ahead.
func pushOwnerAttempt(boardDir string, bolt *fabricengine.Bolt, opts fabricengine.SyncOptions, rec *fabricengine.Mutations, attempt int) error {
	if attempt <= 2 {
		return bolt.PushRecorded(opts, rec)
	}
	err := syncBoard(boardDir, opts.SkipGit, opts.SkipPush, ownerPushRetryWait, fabricengine.SyncOptions{BackoffSleep: opts.BackoffSleep, Context: opts.Context})
	if errors.Is(err, fabricengine.ErrPushLockBusy) {
		return nil
	}
	return err
}

// ReadOwners reads the owners the local board.json at boardDir records, and an empty Owners when the board has none.
func ReadOwners(boardDir string) (Owners, error) {
	path := filepath.Join(boardDir, boardFile)
	if !fileExists(path) {
		return Owners{}, nil
	}
	raw, found, err := state.ReadJSON[json.RawMessage](path, swapLockPath(path))
	if err != nil {
		return Owners{}, fmt.Errorf("read owners: %w", err)
	}
	if !found {
		return Owners{}, nil
	}
	return ParseOwners(raw)
}
