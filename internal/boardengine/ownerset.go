// `ownerset.go` holds the owner write, which records a beam project's owner machine and the hub's prime owner.
// It also reads those owners back from a board directory's `board.json`, and brings the Bolt level with its upstream.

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
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/state"
)

// OwnerWritePrime is the key of the hub's prime owner in an owner write's results.
const OwnerWritePrime = "prime"

// ownerPushRetryWait is how long a board write waits between pushes while a held lock defers them.
// Each board sync attempt also waits this long for a lock, and so does a rejected push for the board write lock.
const ownerPushRetryWait = time.Second

// ownerPushAttempts bounds the pushes of a board write other than a claim while a held lock keeps deferring them.
const ownerPushAttempts = 20

// ErrOwnerOriginUnreachable means origin could not be reached, so an owner write was not pushed.
// An owner write returns it wrapped, so check it with `errors.Is`.
var ErrOwnerOriginUnreachable = errors.New("board: origin is unreachable, so the owner write was not pushed")

// ErrClaimPushRefused means origin refused the push of a committed claim over a moved ref.
// The claim stays committed locally.
// A board sync or a retry of the claim can clear it.
// An owner write returns it wrapped, so check it with `errors.Is`.
var ErrClaimPushRefused = errors.New("board: the claim was committed and its push was refused")

// ErrPushDeferred means a held board lock deferred the push of a board write past every retry.
// The commit stays local, and the board's background pusher is started to carry it.
// A re-run of a write that waits for its push goes through once origin holds the commit;
// a machine registration's re-run waits for no push.
// An owner write other than a claim returns it wrapped, so check it with `errors.Is`.
var ErrPushDeferred = errors.New("board: a held board lock deferred the push of the commit, and origin does not hold it yet")

// PullBolt brings the Bolt at boardDir level with its upstream.
// It returns nil without pulling when BOARD_SKIP_GIT or BOARD_SKIP_PUSH is set to 1.
// A local change the pull loses or refuses is recorded in the hub's event record.
// Use `errors.Is` with ErrOwnerOriginUnreachable to tell an unreachable origin from other errors.
// The pull goes through the pause gate that ctx carries, or else the process's.
// A wait at that gate stops when that gate's context ends.
// The end of ctx also stops a remote git call that runs under it.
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
	// Machine is the owner to record, this machine's name.
	// It must not be empty.
	Machine string
	// When its ID is set, the write also registers the machine, in the same commit.
	// Its Name must equal Machine.
	// Without an ID, nothing is registered.
	Identity machinename.Identity
	// Slugs names the entries to write.
	// An absent, done or note entry is left alone.
	// Only a beam project records an owner, so a task or grouping project named without Claim or Beam is not written.
	Slugs []string
	// Prime records Machine as the hub's prime owner, the root project's, as well.
	Prime bool
	// Takeover writes over an owner that reads as another machine.
	// Without it, such an entry the request names is left alone and reported in OwnerWrite.Lost.
	Takeover bool
	// Replace lists this machine's former names, whose recorded owners the write takes over.
	// Replace goes with no Slugs, Prime, Claim or Takeover.
	// Empty entries select nothing.
	Replace []string
	// Claim is a run status written on the one slug in the same commit.
	// It records no owner, and needs exactly one slug.
	// Only a task or beam project takes a claim.
	// A draft task takes none and is reported in OwnerWrite.Drafts.
	// An entry another machine owns is reported in OwnerWrite.Lost.
	Claim string
	// Beam sets the beam flag and the project recipe on each project the write records, in the same commit as the owner.
	Beam bool
	// RootDriven, with Beam, marks each project the write makes a beam as root-driven, and records no owner on it.
	// A project that is a beam already keeps its mark.
	// Without Takeover or SelfDriven, a root-driven beam the request names keeps no owner.
	// With either, the write records the owner and makes the beam self-driven.
	RootDriven bool
	// SelfDriven records the owner of each named root-driven beam and makes it self-driven.
	// Unlike Takeover, it leaves an entry that reads as another machine's alone.
	SelfDriven bool
	// RootDrive clears the recorded owner of each named open beam project and marks it root-driven.
	// Such a project then reads the owner of the worktree above it, whose agents drive its tasks.
	// A named entry that is no beam, or is root-driven already, is left alone.
	// RootDrive goes with Slugs alone, with no Prime, Claim, Takeover, Replace or Beam.
	RootDrive bool
	// BeamColor picks the colour for a beam that has none, given the colours the other open beams hold.
	// Nil records no colour.
	BeamColor func(held []string) string
	// ParentOf gives an entry's parent slug, "" for the prime, as a read judges it.
	// Nil makes every entry's parent the prime.
	ParentOf func(slug string) (string, error)
	// Sleep waits between the retries of a push that a held lock deferred.
	// Nil sleeps in real time.
	Sleep func(time.Duration)
	// BackoffSleep sleeps one delay of the push backoff between the retries of a push to origin.
	// Nil sleeps in real time.
	BackoffSleep func(time.Duration)
	// BeforePush runs once, between the commit and the first push.
	// Nil skips it.
	BeforePush func()
	// Context carries the network gate the write's pull and pushes go through, ahead of the process's.
	// Nil carries none.
	// Its end also stops a wait at that gate and a remote git call running under it.
	Context context.Context
}

// OwnerWrite reports the entries an owner write recorded, those that another owner keeps,
// and the draft tasks a claim left alone.
type OwnerWrite struct {
	// Recorded lists the slugs, and OwnerWritePrime, whose owner reads as the request's Machine after the push.
	// They are the slugs the request named, the prime when asked, and those its replace set selected.
	Recorded []string
	// Lost maps a slug, or OwnerWritePrime, to the owner that stands instead of the request's Machine.
	Lost map[string]string
	// Drafts lists the draft tasks a claim left alone.
	Drafts []string
}

// SetOwners records req.Machine as owner of the beam projects among req.Slugs, and of the prime if req.Prime is set.
// It writes the board at boardDir into one commit and pushes it.
// BOARD_SKIP_GIT=1 writes board.json with no pull, commit or push.
// BOARD_SKIP_PUSH=1 commits with no pull or push.
// With req.Claim it writes the run status of the one slug instead, and records no owner.
// A draft task takes no claim: it keeps its draft and is reported in OwnerWrite.Drafts.
// Without req.Takeover, a named entry another machine effectively owns is left alone and reported in OwnerWrite.Lost.
// With req.Beam, a named project that is not yet a beam and holds account or run settings
// makes the write refuse, and nothing is written.
// With req.Identity, the machine is registered in the same commit and push.
// Local changes that the pull or the push loses or refuses are recorded in the hub's event record.
// It returns the entries it recorded, those another owner keeps and the draft tasks a claim left alone.
// Check its errors with errors.Is against ErrOwnerOriginUnreachable, ErrClaimPushRefused and ErrPushDeferred.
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

	var written, drafts []string
	lost := map[string]string{}
	write := func() ([]string, error) {
		var paths []string
		var err error
		written, drafts, paths, err = writeOwners(boardDir, req, lost)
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
		if err := pushOwnerCommit(boardDir, bolt, result.Head, opts, rec, sleep, req.Claim != ""); err != nil {
			return OwnerWrite{}, err
		}
	}

	owners, err := ReadOwners(boardDir)
	if err != nil {
		return OwnerWrite{}, err
	}
	settled, err := settleOwnerWrite(owners, req, written, lost)
	if err != nil {
		return OwnerWrite{}, err
	}
	settled.Drafts = drafts
	return settled, nil
}

// writeOwners sets the owners req asks for on the board at boardDir, then saves it with its rendered outputs.
// It returns the names it wrote, OwnerWritePrime among them, the draft tasks a claim left alone,
// and the board-relative paths it changed.
// An entry left alone for an owner elsewhere is added to lost with that owner.
// With an identity it also registers the machine in the same save.
// The caller must hold the board write lock.
func writeOwners(boardDir string, req OwnerRequest, lost map[string]string) (written, drafts, paths []string, err error) {
	store := NewStore(boardDir)
	store.parentOf = req.ParentOf
	if err := store.Load(); err != nil {
		return nil, nil, nil, err
	}
	written, drafts, registered, err := planOwnerWrite(store, req, lost)
	if err != nil {
		return nil, nil, nil, err
	}
	if len(written) == 0 && !registered {
		return nil, drafts, nil, nil
	}
	paths, err = saveAndRenderOwnerWrite(boardDir, store)
	if err != nil {
		return nil, nil, nil, err
	}
	return written, drafts, paths, nil
}

// `renderOwnerWrite` renders the board's output files from `store` when its config loads.
// It returns the paths the render wrote or removed.
// When the board's config does not load, nothing is rendered and the failure is only logged.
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

// pushOwnerCommit pushes the committed board write of the Bolt at boardDir, an owner, a claim or a status.
// commit is the board's head once the write ran.
// The write has landed once origin holds commit, whichever process pushed it and whatever was committed after it.
// A claim's commit may be left for a later push of the board,
// and so may one whose context ends before origin is seen to hold it.
// Each local change the push loses or refuses is recorded in the hub's event record, whether or not the push fails.
// A push that leaves the board level with origin removes the board's entry from the hub's push ledger.
// Check its errors with errors.Is against ErrOwnerOriginUnreachable, and for a claim against ErrClaimPushRefused.
func pushOwnerCommit(boardDir string, bolt *fabricengine.Bolt, commit string, opts fabricengine.SyncOptions, rec *fabricengine.Mutations, sleep func(time.Duration), claim bool) error {
	opts.WriteLockWait = ownerPushRetryWait
	startPusherIfContextEnded := func(err error) {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			logger.Info("boardengine: the context of the write's push ended, so the board pusher is started", "path", boardDir)
			startBoardPusher(boardDir)
		}
	}
	for attempt := 1; ; attempt++ {
		recorded := rec.Len()
		err := pushOwnerAttempt(boardDir, bolt, opts, rec, attempt)
		if err != nil {
			AppendReplayLosses(boardDir, "", rec.TakeReplayLosses())
			startPusherIfContextEnded(err)
			return ownerPushError(err, claim)
		}
		// A replay of this attempt wrote the commit anew, and the tip it ended on holds no later writer's commit.
		if tip := newestAdvance(rec.Entries()[recorded:]); tip != "" {
			commit = tip
		}
		commit, err = bolt.OwedCommit(networkContext(opts.Context), commit)
		// The read must come before the append, since the append's own commit would then count as owed.
		AppendReplayLosses(boardDir, "", rec.TakeReplayLosses())
		if err != nil {
			startPusherIfContextEnded(err)
			return fmt.Errorf("board: read whether the owner commit was pushed: %w", err)
		}
		if commit == "" {
			SettleOwedPush(boardDir)
		}
		retry, startPusher, err := afterOwnerPush(attempt, commit != "", claim)
		if startPusher {
			logger.Info("boardengine: the write's push stays deferred after its retries, so the board pusher is started", "path", boardDir)
			startBoardPusher(boardDir)
		}
		if !retry {
			return err
		}
		sleep(ownerPushRetryWait)
	}
}

// startBoardPusher starts the background pusher of the board at boardDir, and only logs a failure to start it.
func startBoardPusher(boardDir string) {
	if err := SpawnSync(boardDir); err != nil {
		logger.Warn("boardengine: the board pusher did not start, so the commit stays for the board's next push", "path", boardDir, "error", err)
	}
}

// newestAdvance returns the tip the newest branch advance among entries moved to, and "" when they hold none.
func newestAdvance(entries []fabriclayout.Mutation) string {
	for _, entry := range slices.Backward(entries) {
		if entry.Kind == fabriclayout.KindRepoAdvanced {
			return entry.Detail
		}
	}
	return ""
}

// `pushOwnerAttempt` makes the attempt-th push of a board write's commit.
// After the second attempt, a held lock that defers the board sync makes it return nil.
// The board may then still be ahead of origin.
func pushOwnerAttempt(boardDir string, bolt *fabricengine.Bolt, opts fabricengine.SyncOptions, rec *fabricengine.Mutations, attempt int) error {
	if attempt <= 2 {
		return bolt.PushRecorded(opts, rec)
	}
	push := fabricengine.SyncOptions{BackoffSleep: opts.BackoffSleep, WriteLockWait: opts.WriteLockWait, Context: opts.Context}
	err := syncBoard(boardDir, opts.SkipGit, opts.SkipPush, ownerPushRetryWait, push)
	if errors.Is(err, fabricengine.ErrPushLockBusy) {
		return nil
	}
	return err
}

// `ReadOwners` reads the owners the local `board.json` at `boardDir` records.
// It returns an empty `Owners` when the board has none.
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
