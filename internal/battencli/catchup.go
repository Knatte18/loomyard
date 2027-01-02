// catchup.go wires the catch-up from origin over a hub, and the catch-up a pass of one run makes before it resumes.

package battencli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/desktoplauncher"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/hubregistry"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/pairteardown"
	"github.com/Knatte18/loomyard/internal/pushledger"
	"github.com/Knatte18/loomyard/internal/runpusher"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/loomyard/internal/tendercli"
)

// catchUpRefusal is the refusal of a pass whose catch-up failed or stopped before it acted on the run.
type catchUpRefusal struct {
	// text is the refusal's message, which ends in its way forward.
	text string
	// err is the catch-up's own error.
	err error
}

// Error returns the refusal's message.
func (r *catchUpRefusal) Error() string { return r.text }

// Unwrap returns the catch-up's own error.
func (r *catchUpRefusal) Unwrap() error { return r.err }

// catchUpRun runs the pass's own catch-up before the pass resumes.
// A nil catchUp seam, which only a hand-populated receiver has, catches up nothing.
// A run the catch-up left waiting on its detached code worktree is told to the run's parent and refuses nothing here.
func (c *battenCLI) catchUpRun() error {
	if c.catchUp == nil {
		return nil
	}
	report, err := c.catchUp()
	if err != nil {
		return c.catchUpFailure(err)
	}
	c.noticeDetached(slices.Contains(report.Detached, c.slug))
	if slices.Contains(report.HandedOver, c.slug) {
		return c.handedOverRefusal()
	}
	return nil
}

// wireCatchUpSeams fills the catch-up and detach seams of a pass of slug's run over the prime location.
// A seam already set is kept.
// A pass catches up over its own run alone, so a hand pass fetches only that run's branches.
// The catch-up's fetches, pulls and pushes go out under the pass's network context.
func (c *battenCLI) wireCatchUpSeams(location *lymcwd.Location, slug string) {
	if c.catchUp == nil {
		c.catchUp = func() (dobbyengine.CatchUpReport, error) {
			return dobbyengine.CatchUp(HubCatchUp(c.networkContext(), location, func() ([]string, error) { return []string{slug}, nil }))
		}
	}
	if c.detachNotice == nil {
		c.detachNotice = func(line string) (bool, error) { return notifyRunParent(location, slug, line) }
	}
	if c.codeDetached == nil {
		c.codeDetached = func() (bool, error) { return runDetachedByHand(location, slug) }
	}
}

// admitContinuePass refuses a continue pass unless dobby may continue the run,
// and tells the run's parent of a detached code worktree in a pass it lets through.
func (c *battenCLI) admitContinuePass() error {
	if err := c.refuseContinuePass(); err != nil {
		return err
	}
	c.noticeContinuePassDetach()
	return nil
}

// noticeContinuePassDetach tells the run's parent once of a detached HEAD in the run's code worktree.
// A read that fails is logged and neither tells nor forgets anything.
// A nil codeDetached seam, which only a hand-populated receiver has, reads nothing.
func (c *battenCLI) noticeContinuePassDetach() {
	if c.codeDetached == nil {
		return
	}
	detached, err := c.codeDetached()
	if err != nil {
		logger.Warn("battencli: whether the code worktree is detached does not read", "slug", c.slug, "cause", err)
		return
	}
	c.noticeDetached(detached)
}

// noticeDetached tells the run's parent, once per detach, that the run's code worktree has a detached HEAD.
// detached reports whether the latest read found it so; false forgets an earlier notice, so a later detach is told again.
// A nil detachNotice seam, which only a hand-populated receiver has, tells nothing.
func (c *battenCLI) noticeDetached(detached bool) {
	if c.detachNotice == nil {
		return
	}
	noticeOncePerDetach(c.location, c.slug, detached, func() (bool, error) {
		return c.detachNotice(detachedRunLine(c.slug))
	})
}

// TellDetachedRuns tells the parent of each run of slugs, once per detach, that the run's code worktree is detached.
// A notice that does not go out is logged and fails nothing.
func TellDetachedRuns(prime *lymcwd.Location, slugs []string) {
	for _, slug := range slugs {
		noticeOncePerDetach(prime, slug, true, func() (bool, error) {
			return notifyRunParent(prime, slug, detachedRunLine(slug))
		})
	}
}

// detachedRunLine words the notice of the run slug whose code worktree is detached.
func detachedRunLine(slug string) string {
	return fmt.Sprintf("batten: the code worktree of %[1]s has a detached HEAD, so its push or hand-over waits; way forward: check the task branch out again in that worktree; a later push of the run then sends what it owes, and `lym batten run %[1]s` hands over a run another machine owns", slug)
}

// detachedNoticeFile is the file in a run's scratch directory that stands once the notice of its detach went out.
const detachedNoticeFile = "detach-notice-posted"

// noticeOncePerDetach calls post for a detached run of slug unless a notice of this detach already went out.
// It records a notice that post reports posted.
// detached false forgets the record, so a later detach is posted again; post is then not called and may be nil.
// Every failure is logged and none is returned, and a notice that did not go out is tried again at the next call.
func noticeOncePerDetach(prime *lymcwd.Location, slug string, detached bool, post func() (posted bool, err error)) {
	marker := filepath.Join(shedrun.ScratchDir(prime, slug), detachedNoticeFile)
	if !detached {
		if err := os.Remove(marker); err != nil && !errors.Is(err, fs.ErrNotExist) {
			logger.Warn("battencli: the record of the detach notice was not removed", "slug", slug, "cause", err)
		}
		return
	}
	told, err := markerExists(marker)
	if err != nil {
		logger.Warn("battencli: the record of the detach notice is unreadable, so no notice is posted", "slug", slug, "cause", err)
		return
	}
	if told {
		return
	}
	posted, err := post()
	if err != nil {
		logger.Warn("battencli: the detach notice was not posted", "slug", slug, "cause", err)
		return
	}
	if !posted {
		return
	}
	err = os.MkdirAll(filepath.Dir(marker), 0o755)
	if err == nil {
		err = os.WriteFile(marker, nil, 0o644)
	}
	if err != nil {
		logger.Warn("battencli: the posted detach notice was not recorded, so it is posted again", "slug", slug, "cause", err)
	}
}

// catchUpFailure words the refusal of a pass whose catch-up returned err.
func (c *battenCLI) catchUpFailure(err error) error {
	kind := catchUpOther
	var registration *boardengine.RegistrationError
	switch {
	case errors.Is(err, dobbyengine.ErrOriginUnreachable):
		kind = catchUpUnreachable
	case errors.As(err, &registration):
		kind = catchUpRegistration
	}
	return &catchUpRefusal{text: catchUpRefusalOf(kind, c.slug, err.Error()), err: err}
}

// handedOverRefusal is the owned-elsewhere refusal of a run the catch-up handed over.
// It names the owner and the adopt subject the local board reads.
// When the board does not read, it says only what happened.
func (c *battenCLI) handedOverRefusal() error {
	if owner, subject, ok := c.ownerAndSubject(); ok {
		return ownedElsewhereFor(c.slug, owner, subject)
	}
	return &OwnedElsewhereError{
		Slug: c.slug,
		text: fmt.Sprintf("battencli: the catch-up handed %q over to the machine that owns it; way forward: run `lym adopt %s` from this machine's prime to take it over", c.slug, c.slug),
	}
}

// ownerAndSubject reads the slug's effective owner and its adopt subject from the local board.
// It reports whether both read.
func (c *battenCLI) ownerAndSubject() (owner, subject string, ok bool) {
	if c.owner.Read == nil {
		return "", "", false
	}
	owners, err := c.owner.Read()
	if err != nil {
		return "", "", false
	}
	owner, err = owners.Effective(c.slug, c.owner.ParentOf)
	if err != nil {
		return "", "", false
	}
	subject, err = owners.AdoptSubject(c.slug, c.owner.ParentOf)
	if err != nil {
		return "", "", false
	}
	return owner, subject, true
}

// HubCatchUp fills the catch-up's seams over the hub of prime, for the slugs runs lists.
// A pair directory that is no registered linked worktree is a run with no pair here, and no git command runs in it.
// NoticeDetachOnce keeps one record per detach of a run, which every notice of that detach in the hub shares.
// The Bolt pull, the registration, the fetches, the pushes and a hand-over go through the network gate ctx carries.
// That gate goes ahead of the installed one.
func HubCatchUp(ctx context.Context, prime *lymcwd.Location, runs func() ([]string, error)) dobbyengine.CatchUpDeps {
	shortname, _ := fabricengine.ReadShortname(fabriclayout.BoltDir(prime.HubPath))
	pushSeams := catchUpPushSeams{
		Pair:     catchUpPair,
		Held:     pushledger.HeldRecordsCommit,
		Push:     pairteardown.PushRun,
		Start:    runpusher.Start,
		LockWait: fabriclayout.StatusPushLockWait,
	}
	return dobbyengine.CatchUpDeps{
		Launcher: dobbyengine.Launcher{
			BoardDir:  fabriclayout.BoardDir(prime.HubPath),
			Shortname: shortname,
			Hubs:      func() ([]desktoplauncher.Hub, error) { return launcherHubs(prime.HubPath, shortname) },
		},
		PullBolt: func() error { return pullBoltForCatchUp(ctx, prime) },
		Register: func() error { return registerThisMachine(ctx, prime) },
		Runs:     runs,
		FetchRun: func(slug string) error { return fetchRunForCatchUp(ctx, prime, slug) },
		ReadRun:  func(slug string) (dobbyengine.CatchUpRun, error) { return readRunForCatchUp(prime, slug) },
		PushOwed: func(slug string) error { return pushOwedForCatchUp(ctx, prime, slug, pushSeams) },
		HandOver: func(slug, owner string) error {
			return pairteardown.HandOverOwnedElsewhere(prime, slug, owner, pairteardown.RunPush{Context: ctx})
		},
		ApplyPauseIntents: func(slugs []string) error { return tendercli.PauseIntentEntries(prime, slugs) },
		NoticeDetachOnce: func(slug string, detached bool, post func() (bool, error)) {
			noticeOncePerDetach(prime, slug, detached, post)
		},
	}
}

// launcherHubs lists the hub at hubPath, named shortname, and every other live hub of this machine.
// The hub at hubPath is listed even when the machine record of hubs lacks it, as before its first recording.
func launcherHubs(hubPath, shortname string) ([]desktoplauncher.Hub, error) {
	stateDir, err := standalonestate.UserStateDir()
	if err != nil {
		return nil, err
	}
	records, err := hubregistry.Open(stateDir)
	if err != nil {
		return nil, err
	}
	live, err := records.Live()
	if err != nil {
		return nil, err
	}
	hubs := []desktoplauncher.Hub{{Shortname: shortname, FullName: hubregistry.HubName(hubPath)}}
	for _, entry := range live {
		if entry.HubPath != hubPath {
			hubs = append(hubs, desktoplauncher.Hub{Shortname: entry.Shortname, FullName: hubregistry.HubName(entry.HubPath)})
		}
	}
	return hubs, nil
}

// boltStands reports whether the hub of prime has a Bolt checkout, which a hub with no board does not.
func boltStands(prime *lymcwd.Location) (bool, error) {
	if _, err := os.Stat(fabriclayout.BoltDir(prime.HubPath)); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// pullBoltForCatchUp brings the hub's Bolt level with origin.
// Each local change the pull's replay lost or refused is recorded in the hub's event record.
// BOARD_SKIP_GIT and BOARD_SKIP_PUSH skip the pull.
// The pull goes through the network gate ctx carries.
// It gives up with an error after a bounded time, so a lock that stays held does not hold the caller.
func pullBoltForCatchUp(ctx context.Context, prime *lymcwd.Location) error {
	ctx, cancel := context.WithTimeout(ctx, dobbyengine.BoltPullBound)
	defer cancel()
	stands, err := boltStands(prime)
	if err != nil || !stands {
		return err
	}
	if skip := boardengine.ApplySkipEnv(boardengine.Config{}); skip.SkipGit || skip.SkipPush {
		return nil
	}
	rec := fabricengine.NewMutations(prime.HubPath)
	skipped, detail, err := fabricengine.NewBolt(fabriclayout.BoltDir(prime.HubPath)).Pull(fabricengine.SyncOptions{Context: ctx}, rec)
	boardengine.AppendReplayLosses(fabriclayout.BoardDir(prime.HubPath), "", rec.TakeReplayLosses())
	if err != nil {
		return err
	}
	switch skipped {
	case "":
		return nil
	case fabriclayout.BoltSkipFetchFailed:
		return fmt.Errorf("%w: %s", dobbyengine.ErrOriginUnreachable, detail)
	default:
		return fmt.Errorf("the board could not be brought up to date (%s): %s", skipped, detail)
	}
}

// registerThisMachine registers this machine in the hub's registry.
// It writes the machine's id into the machine file first when the file has none.
// The registration's pull and push go through the network gate ctx carries.
// A registration whose push a held board lock deferred counts as made.
func registerThisMachine(ctx context.Context, prime *lymcwd.Location) error {
	stands, err := boltStands(prime)
	if err != nil || !stands {
		return err
	}
	identity, err := boardengine.EnsureIdentity()
	if err != nil {
		return err
	}
	_, err = boardengine.RegisterMachine(fabriclayout.BoardDir(prime.HubPath), boardengine.Registration{Identity: identity, Context: ctx})
	return registrationFailure(err)
}

// registrationFailure returns how a machine registration that ended with err fails its catch-up, nil when it does not.
// A registration whose push a held board lock deferred stands committed for the board's next push, so it fails nothing.
// An unreachable origin wraps dobbyengine.ErrOriginUnreachable, and any other error is returned as is.
func registrationFailure(err error) error {
	switch {
	case errors.Is(err, boardengine.ErrPushDeferred):
		logger.Info("battencli: the machine registration is committed and its push waits for a held board lock", "cause", err)
		return nil
	case errors.Is(err, boardengine.ErrOwnerOriginUnreachable):
		return fmt.Errorf("%w: %v", dobbyengine.ErrOriginUnreachable, err)
	default:
		return err
	}
}

// catchUpPair returns the location of the pair of slug and whether it stands here.
// A pair stands when its task worktree is a registered linked worktree of the prime's repository.
func catchUpPair(prime *lymcwd.Location, slug string) (*lymcwd.Location, bool, error) {
	teardown, err := pairteardown.New(prime)
	if err != nil {
		return nil, false, err
	}
	gone, err := teardown.TaskWorktreeGone(slug)
	if err != nil || gone {
		return nil, false, err
	}
	pair, err := lymcwd.ResolveWorktree(fabricengine.WorktreePath(prime, slug))
	if err != nil {
		return nil, false, err
	}
	return pair, true, nil
}

// fetchRunForCatchUp fetches the branches of the run of slug from origin.
// A fetch that fails in the local repository is returned as is.
// A records layout the fetch cannot read is returned as is.
// A fetch a cancel ended is returned as is.
// Any other failed fetch reads as an unreachable origin.
func fetchRunForCatchUp(ctx context.Context, prime *lymcwd.Location, slug string) error {
	pair, stands, err := catchUpPair(prime, slug)
	if err != nil {
		return err
	}
	if stands {
		err = fabricengine.FetchPairTips(ctx, pair)
	} else {
		err = fabricengine.FetchRecords(ctx, prime)
	}
	if err == nil {
		return nil
	}
	kind := fetchOther
	switch {
	case errors.Is(err, context.Canceled):
		kind = fetchCancelled
	case errors.Is(err, fabricengine.ErrRecordsLayout):
		kind = fetchLayout
	case errors.Is(err, fabricengine.ErrFetchFailedLocally):
		kind = fetchLocal
	}
	if fetchEnd(kind) {
		return fmt.Errorf("%w: %v", dobbyengine.ErrOriginUnreachable, err)
	}
	return err
}

// readRunForCatchUp reads the owner of the run of slug and whether this machine holds commits of it origin lacks.
// A pair here whose code worktree has a detached HEAD and no detach marker reads Detached:
// a detach marker means lym's own detach.
func readRunForCatchUp(prime *lymcwd.Location, slug string) (dobbyengine.CatchUpRun, error) {
	_, inputs, err := pairteardown.ReadRun(prime, slug)
	if err != nil {
		return dobbyengine.CatchUpRun{}, err
	}
	run := dobbyengine.CatchUpRun{Owner: inputs.Owner, OwnedElsewhere: inputs.OwnedElsewhere}
	pair, stands, err := catchUpPair(prime, slug)
	if err != nil {
		return dobbyengine.CatchUpRun{}, err
	}
	sides := []string{fabricengine.RecordsWorktree(prime)}
	if stands {
		sides = append(sides, fabricengine.RecordsWorktree(pair), pair.WorktreePath())
		if run.Detached, err = detachedByHand(pair); err != nil {
			return dobbyengine.CatchUpRun{}, err
		}
	}
	for _, side := range sides {
		ahead, err := gitrepo.New(side).HasUnpushed()
		if err != nil {
			return dobbyengine.CatchUpRun{}, fmt.Errorf("read whether %s holds commits origin lacks: %w", side, err)
		}
		if ahead {
			run.Ahead = true
			return run, nil
		}
	}
	return run, nil
}

// detachedByHand reports whether the code worktree of pair has a detached HEAD with no detach marker.
func detachedByHand(pair *lymcwd.Location) (bool, error) {
	detached, marker, err := fabricengine.ReadHeadDetached(pair)
	if err != nil {
		return false, err
	}
	return detached && !marker, nil
}

// runDetachedByHand reports whether the pair of slug stands here with a code worktree detached by hand.
func runDetachedByHand(prime *lymcwd.Location, slug string) (bool, error) {
	pair, stands, err := catchUpPair(prime, slug)
	if err != nil || !stands {
		return false, err
	}
	return detachedByHand(pair)
}

// catchUpPushSeams carries the reads, the push and the pusher start the catch-up's push step goes through.
type catchUpPushSeams struct {
	// Pair returns the location of the run's pair and whether it stands here.
	Pair func(prime *lymcwd.Location, slug string) (*lymcwd.Location, bool, error)
	// Held reports whether a landing holds a records commit of the run back.
	Held func(hubPath, slug string) (commit string, held bool, err error)
	// Push pushes the records and code of the worktree l for the run slug.
	Push func(prime, l *lymcwd.Location, slug string, push pairteardown.RunPush) (fabriclayout.PushResult, error)
	// Start starts the pusher of a target.
	Start func(target runpusher.Target) (bool, error)
	// LockWait bounds each push's wait for the push lock.
	LockWait time.Duration
	// BackoffSleep sleeps one delay of a push's backoff; nil sleeps for real.
	BackoffSleep func(time.Duration)
}

// pushOwedForCatchUp pushes the prime's records and then the pair of slug when it stands here, records side first.
// A push that stays owed starts that worktree's pusher and counts as done, so the run still starts.
// So does the pair of a run whose records a landing holds back.
// A push that meets another machine's takeover entry hands the run over, and ends the call with nil.
func pushOwedForCatchUp(ctx context.Context, prime *lymcwd.Location, slug string, seams catchUpPushSeams) error {
	push := pairteardown.RunPush{LockWait: seams.LockWait, BackoffSleep: seams.BackoffSleep, OwedUnrecorded: true, Context: ctx}
	start := func(target runpusher.Target) {
		runpusher.RestartPusher(func() (bool, error) { return seams.Start(target) }, target.Location.WorktreePath())
	}
	if _, err := seams.Push(prime, prime, slug, push); err != nil {
		if !fabricengine.IsPushOwed(err) {
			return handedOverIsDone(err)
		}
		start(runpusher.Target{Location: prime})
	}
	pair, stands, err := seams.Pair(prime, slug)
	if err != nil || !stands {
		return err
	}
	// The board and the run record answer for a review pair whose add was killed before its own record was written.
	if review, err := pairteardown.IsReview(prime, slug); err != nil || review {
		return err
	}
	target := runpusher.Target{Location: pair, Slug: slug, Pair: true}
	if _, err := seams.Push(prime, pair, slug, push); err != nil {
		if !fabricengine.IsPushOwed(err) {
			return handedOverIsDone(err)
		}
		start(target)
		return nil
	}
	_, held, err := seams.Held(prime.HubPath, slug)
	if err != nil {
		return err
	}
	if held {
		start(target)
	}
	return nil
}

// handedOverIsDone reads an error wrapping fabricengine.ErrHandedOver as nil.
// The run left this machine, so nothing is owed.
func handedOverIsDone(err error) error {
	if errors.Is(err, fabricengine.ErrHandedOver) {
		return nil
	}
	return err
}

// unlocatablePair keeps one failure episode per pair that an invalid anchor marker hides, itself or its owner.
// It is keyed by slug, so a persistent failure logs one Warn, not one line per listing.
var unlocatablePair logger.EpisodeSet

// DobbyPairSlugs lists the slugs of the runs the dobby's worktree drives and whose pair stands here.
// A pair stands when its worktree path exists.
// The prime's dobby also lists every local pair whose parent beam reads owned elsewhere.
// A pair that holds an invalid anchor marker is left out.
// So is a pair whose owner an invalid marker above it hides.
func DobbyPairSlugs(prime *lymcwd.Location, geom dobbyengine.Geometry, parents *DobbyParents) ([]string, error) {
	runs, err := dobbyParentRuns(prime, geom, parents)
	if err != nil {
		return nil, err
	}
	var candidates []string
	for _, run := range runs {
		candidates = append(candidates, run.slug)
	}
	if geom.Slug == "" {
		foreign, err := pairsUnderForeignBeams(prime, geom, parents)
		if err != nil {
			return nil, err
		}
		candidates = append(candidates, foreign...)
	}
	owners, err := boardengine.ReadOwners(geom.BoardDir)
	if err != nil {
		return nil, err
	}
	// A cached parent would hide an invalid marker above the pair, so each step of an owner climb checks the marker.
	climb := func(step string) (string, error) {
		if _, err := lymcwd.NamedWorktree(prime.HubPath, step); err != nil {
			return "", err
		}
		return parents.Of(step)
	}
	var slugs []string
	for _, slug := range candidates {
		if slices.Contains(slugs, slug) {
			continue
		}
		stands, err := pairStands(prime, slug)
		if err == nil && stands {
			if _, err = owners.Effective(slug, climb); err == nil {
				_, err = owners.AdoptSubject(slug, climb)
			}
		}
		// A merge task's merge is also judged against its parent's records,
		// so its parent's marker counts even when the owner climb stops below it.
		if err == nil && stands && fabriclayout.IsMergeTaskSlug(slug) {
			var parent string
			if parent, err = climb(slug); err == nil && parent != "" {
				_, err = climb(parent)
			}
		}
		if errors.Is(err, lymcwd.ErrInvalidAnchor) {
			unlocatablePair.Fail(slug, "battencli: a pair does not read and is left out of the catch-up scope", "slug", slug, "error", err)
			continue
		}
		if err != nil {
			return nil, err
		}
		unlocatablePair.Recover(slug, "battencli: a pair reads again", "slug", slug)
		if stands {
			slugs = append(slugs, slug)
		}
	}
	return slugs, nil
}

// HubRunSlugs lists the slugs of every run of the hub whose pair stands here, sorted and without duplicates.
// It covers the runs under the prime and under each local beam that reads.
// A pair that an invalid anchor marker hides, itself or its owner, is left out.
// parents answers the parent of each run.
func HubRunSlugs(prime *lymcwd.Location, parents *DobbyParents) ([]string, error) {
	beams, err := hubgeom.DobbyStart(prime).Beams()
	if err != nil {
		return nil, err
	}
	worktrees := []string{prime.WorktreeName}
	for _, beam := range beams {
		worktrees = append(worktrees, beam.Slug)
	}
	var slugs []string
	for _, worktree := range worktrees {
		geom, err := hubgeom.DobbyGeometry(prime, worktree)
		if err != nil {
			return nil, err
		}
		listed, err := DobbyPairSlugs(prime, geom, parents)
		if err != nil {
			return nil, err
		}
		slugs = append(slugs, listed...)
	}
	slices.Sort(slugs)
	return slices.Compact(slugs), nil
}

// pairStands reports whether the pair worktree of slug exists on disk.
func pairStands(prime *lymcwd.Location, slug string) (bool, error) {
	pair, err := lymcwd.NamedWorktree(prime.HubPath, slug)
	if err != nil {
		return false, fmt.Errorf("locate the pair %s: %w", slug, err)
	}
	return markerExists(pair.WorktreePath())
}

// unreadableForeignParent keeps one failure episode per local pair left out because its parent does not read.
// It is keyed by slug.
var unreadableForeignParent logger.EpisodeSet

// unreadableForeignOwner keeps one failure episode per local pair whose parent beam's owner does not read.
// It is keyed by slug.
var unreadableForeignOwner logger.EpisodeSet

// pairsUnderForeignBeams lists the slugs of the local pairs whose parent is a beam another machine owns.
// A pair whose parent or parent's owner does not read is left out with one Warn per episode.
// One broken pair therefore never stops the rest.
func pairsUnderForeignBeams(prime *lymcwd.Location, geom dobbyengine.Geometry, parents *DobbyParents) ([]string, error) {
	worktrees, err := fabricengine.List(prime.WorktreePath())
	if err != nil {
		return nil, err
	}
	owners, err := boardengine.ReadOwners(geom.BoardDir)
	if err != nil {
		return nil, err
	}
	here, err := machinename.ReadIdentity()
	if err != nil {
		return nil, err
	}
	var slugs []string
	for _, worktree := range worktrees {
		if worktree.Main || worktree.Prunable {
			continue
		}
		slug := filepath.Base(worktree.Path)
		parent, err := parents.Of(slug)
		if err != nil {
			unreadableForeignParent.Fail(slug, "battencli: a local pair's parent is unreadable, so it is left out of the catch-up scope", "slug", slug, "error", err)
			continue
		}
		unreadableForeignParent.Recover(slug, "battencli: a local pair's parent reads again", "slug", slug)
		if parent == "" {
			continue
		}
		_, elsewhere, err := readTaskPlacement(prime, parents, nil, owners, here, parent)
		if err != nil {
			unreadableForeignOwner.Fail(slug, "battencli: the owner of a local pair's parent beam is unreadable, so the pair is left out of the catch-up scope", "slug", slug, "error", err)
			continue
		}
		unreadableForeignOwner.Recover(slug, "battencli: the owner of a local pair's parent beam reads again", "slug", slug)
		if elsewhere {
			slugs = append(slugs, slug)
		}
	}
	return slugs, nil
}
