// handover.go pushes a run's records synchronously.
// When origin records another machine's takeover of the run, it hands the run over.
// Its processes end, its local tips are archived and its local pair is removed.

package pairteardown

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/pushledger"
	"github.com/Knatte18/loomyard/internal/shedengine"
)

// RunPush carries what a run's synchronous push takes beyond the run it names.
type RunPush struct {
	// LockWait bounds the wait for the push lock,
	// and fabriclayout.LockWaitUnbounded blocks.
	LockWait time.Duration
	// TeardownWait bounds the wait for the pair's teardown lock;
	// a wait that runs out owes the push.
	TeardownWait time.Duration
	// OwedUnrecorded returns an owed push's error with no failed-push record, for a caller that retries the push itself.
	OwedUnrecorded bool
	// SingleAttempt makes a push that cannot reach origin fail after one transport attempt.
	// It serves a caller that retries on its own schedule.
	SingleAttempt bool
	// InsidePair says the caller runs inside the run's task pair.
	// A hand-over then leaves the pair for the parent's dobby to remove.
	InsidePair bool
	// Parent is the parent pair a Finalize merged the run into, nil otherwise.
	Parent *lymcwd.Location
	// PrimeRecords says the run's unpushed transitions sit in the prime's records.
	// A hand-over then archives the prime's local records tip under an owner archive tag.
	PrimeRecords bool
	// CodeCeiling is the newest code commit the push may send.
	// Empty derives it: a pair whose branch carries unpushed landings, recorded or not, stops below the oldest one's commit.
	CodeCeiling string
	// BackoffSleep sleeps one delay of the push's backoff;
	// nil sleeps for real.
	BackoffSleep func(time.Duration)
	// Notifier posts a failed push's notice and a hand-over's notice;
	// nil posts through the process's installed one.
	Notifier fabricengine.PushNotifier
	// Context carries a network gate that goes ahead of the process's installed one;
	// nil carries none.
	// The push's pause admission and a hand-over's remote calls go through it.
	// The end of the context also ends a remote git call that runs under it.
	Context context.Context
}

// ThisMachine returns the names that read as this machine in the hub at hubPath.
// A name recorded under any of the names of this machine's entry in the registry of the hub's local Bolt
// reads as this machine.
func ThisMachine(hubPath string) (fabriclayout.MachineNames, error) {
	here, err := machinename.ReadIdentity()
	if err != nil {
		return fabriclayout.MachineNames{}, err
	}
	owners, err := boardengine.ReadOwners(fabriclayout.BoardDir(hubPath))
	if err != nil {
		return fabriclayout.MachineNames{}, err
	}
	return machineNamesOf(here, owners.Registry), nil
}

// machineNamesOf returns the names of here that read as this machine under registry.
// Current is the current name of here.
// Former holds the former names of here, and the current and former names of the registry entry under the id of here.
// It omits the current name and duplicates.
// A former name another registered machine holds reads as that machine, so it is left out.
func machineNamesOf(here machinename.Identity, registry boardengine.Registry) fabriclayout.MachineNames {
	candidates := slices.Clone(here.Former)
	if entry, registered := registry[here.ID]; registered {
		candidates = append(candidates, entry.Name)
		candidates = append(candidates, entry.Former...)
	}
	var former []string
	for _, name := range candidates {
		if name != "" && name != here.Name && !slices.Contains(former, name) && registry.ReadsAsHere(name, here) {
			former = append(former, name)
		}
	}
	return fabriclayout.MachineNames{Current: here.Name, Former: former}
}

// PushRun pushes the pair at l synchronously for the run slug, in the hub of prime.
// A rejected records push of a pair that meets another machine's takeover entry for the run hands the run over.
// It then returns that hand-over's error.
// A rejected push of the prime's records can meet the takeover entries of many batten runs.
// Each such run is handed over, with its unpushed prime commits archived and its local pair removed,
// and the rest is still pushed.
// The run's commits are then left out of every later push.
// A push that names a run among the handed-over ones returns an error wrapping fabricengine.ErrHandedOver.
// A failed hand-over there pushes nothing, and the error wraps fabricengine.ErrTakeoverPassOwed.
// When this machine's hand-over mark already names the takeover entry's machine,
// nothing more is pushed and the error wraps fabricengine.ErrHandedOver.
// It never sends a records commit held back for the pair's run.
// With push.CodeCeiling empty, it also stops short of the oldest unpushed landing's commit on the pair's branch.
// That covers a landing the push ledger records and one only the branch's own history names.
func PushRun(prime, l *lymcwd.Location, slug string, push RunPush) (fabriclayout.PushResult, error) {
	here, err := ThisMachine(prime.HubPath)
	if err != nil {
		return fabriclayout.PushResult{}, err
	}
	codeCeiling := push.CodeCeiling
	if codeCeiling == "" {
		if codeCeiling, err = landingCodeCeiling(prime.HubPath, l); err != nil {
			return fabriclayout.PushResult{}, err
		}
	}
	options := fabricengine.EnvSyncOptions()
	options.BackoffSleep = push.BackoffSleep
	options.Notifier = push.Notifier
	options.Context = push.Context
	pushPair := func() (fabriclayout.PushResult, error) {
		return fabricengine.PushPairAnchored(l, options, fabriclayout.PairPush{
			LockWait:       push.LockWait,
			TeardownWait:   push.TeardownWait,
			RunSlug:        slug,
			Here:           here,
			OwedUnrecorded: push.OwedUnrecorded,
			SingleAttempt:  push.SingleAttempt,
			CodeCeiling:    codeCeiling,
		})
	}
	result, err := pushPair()
	var takeover *fabricengine.TakeoverError
	if errors.As(err, &takeover) {
		return result, HandOver(prime, slug, takeover.Entry, push)
	}

	var namedHandOver error
	for {
		var takeovers *fabricengine.TakeoversError
		if !errors.As(err, &takeovers) {
			break
		}
		for _, pending := range takeovers.Takeovers {
			handOverErr := HandOver(prime, pending.Slug, pending.Entry, RunPush{PrimeRecords: true, BackoffSleep: push.BackoffSleep, Notifier: push.Notifier, Context: push.Context})
			if !errors.Is(handOverErr, fabricengine.ErrHandedOver) {
				return result, fmt.Errorf("%w: %w", fabricengine.ErrTakeoverPassOwed, handOverErr)
			}
			if pending.Slug == slug {
				namedHandOver = handOverErr
			}
		}
		result, err = pushPair()
	}
	if err == nil && namedHandOver != nil {
		return result, namedHandOver
	}
	return result, err
}

// landingCodeCeiling returns the newest code commit an ordinary push of the pair at l may send.
// That is the first parent of the oldest unpushed landing on the pair's branch.
// A landing counts when the push ledger records it,
// or when a landing commit of a run not yet done names it.
// It returns "" for a pair carrying no landing, and for the prime, whose code branch no run push sends.
func landingCodeCeiling(hubPath string, l *lymcwd.Location) (string, error) {
	candidates, err := pushledger.OwedTips(hubPath, pushledger.RecordsKey(fabricengine.RecordsWorktree(l)))
	if err != nil {
		return "", err
	}
	prime, err := fabricengine.IsPrimeWorktree(l)
	if err != nil || prime {
		return "", err
	}
	unsettled, err := fabricengine.UnsettledLandings(l)
	if err != nil {
		return "", err
	}
	for _, commit := range unsettled {
		candidates = append(candidates, commit)
	}
	if len(candidates) == 0 {
		return "", nil
	}
	repo := gitrepo.New(l.WorktreePath())
	oldest := candidates[0]
	for _, candidate := range candidates[1:] {
		older, err := repo.IsAncestor(candidate, oldest)
		if err != nil {
			return "", fmt.Errorf("pairteardown: order the landing commits of %s: %w", l.WorktreePath(), err)
		}
		if older {
			oldest = candidate
		}
	}
	parents, err := repo.CommitParents(oldest)
	if err != nil {
		return "", fmt.Errorf("pairteardown: read the landing commit %s of %s: %w", oldest, l.WorktreePath(), err)
	}
	if len(parents) == 0 {
		return "", fmt.Errorf("pairteardown: the landing commit %s of %s has no parent to push up to", oldest, l.WorktreePath())
	}
	return parents[0], nil
}

// RefreshOwners reconciles the run slug with origin from prime, so its owner records are origin's.
// Its network calls go through the gate ctx carries, ahead of the process's installed gate, and end with ctx.
func RefreshOwners(ctx context.Context, prime *lymcwd.Location, slug string) error {
	teardown, err := New(prime)
	if err != nil {
		return err
	}
	report, err := fabricengine.ReconcileOrigin(prime, fabriclayout.ReconcileScope{Run: slug}, teardown.OriginSeams(HubSeamOptions(prime)), fabricengine.ReconcileOptions{Context: ctx})
	if err != nil {
		return fmt.Errorf("pairteardown: reconcile the run %q with origin: %w", slug, err)
	}
	if report.Unreachable {
		return fmt.Errorf("pairteardown: reconcile the run %q: %w", slug, boardengine.ErrOwnerOriginUnreachable)
	}
	return nil
}

// HandOver hands the run slug over to the machine of entry.
// It ends the processes this machine runs for the run, pushes the owed code tip and archives the local tips.
// The pause and cancel intents origin lacks are named in the notice.
// Unless push.InsidePair, it then removes the local pair, whose uncommitted files the archive holds by then;
// inside the pair the removal is left to the parent's dobby.
// While the run's landing is still owed the pair also stays, until that landing is dropped.
// It also stays, with a warning, while its submodules hold work found nowhere else.
// It returns an error wrapping fabricengine.ErrHandedOver naming the new owner, so its caller stops.
// After a failed step, the next rejected push hands over again.
func HandOver(prime *lymcwd.Location, slug string, entry fabriclayout.TakeoverEntry, push RunPush) error {
	if err := EndSubjectProcesses(prime, slug, false); err != nil {
		return fmt.Errorf("pairteardown: hand over the run %q: end its processes: %w", slug, err)
	}

	local, _, err := ReadBattenRecord(prime, slug)
	if err != nil {
		return fmt.Errorf("pairteardown: hand over the run %q: read its local batten record: %w", slug, err)
	}
	origin, err := readOriginBattenStatus(push.Context, prime, slug)
	if err != nil {
		return fmt.Errorf("pairteardown: hand over the run %q: read its batten record on origin: %w", slug, err)
	}

	td, err := New(prime)
	if err != nil {
		return err
	}
	gone, err := td.TaskWorktreeGone(slug)
	if err != nil {
		return fmt.Errorf("pairteardown: hand over the run %q: look for its pair: %w", slug, err)
	}
	var pair *lymcwd.Location
	if !gone {
		if pair, err = td.taskLocation(slug); err != nil {
			return fmt.Errorf("pairteardown: hand over the run %q: resolve its pair: %w", slug, err)
		}
	}
	request := fabricengine.HandOverRequest{
		Slug:           slug,
		Pair:           pair,
		Parent:         push.Parent,
		Entry:          entry,
		DroppedIntents: droppedIntents(local, origin),
		Notifier:       push.Notifier,
		Context:        push.Context,
	}
	if push.PrimeRecords {
		request.PrimeRecords = prime
	}
	_, err = fabricengine.HandOverTips(prime, request)
	if err != nil {
		return fmt.Errorf("pairteardown: hand over the run %q: archive its tips: %w", slug, err)
	}

	if pair == nil {
		return fmt.Errorf("%w: machine %q holds the run %q now", fabricengine.ErrHandedOver, entry.Machine, slug)
	}
	if push.InsidePair {
		return fmt.Errorf("%w: machine %q holds the run %q now; its pair is left standing for its parent's dobby to remove", fabricengine.ErrHandedOver, entry.Machine, slug)
	}
	stands, err := td.standingLanding(slug)
	if err != nil {
		return fmt.Errorf("pairteardown: hand over the run %q: read its landing: %w", slug, err)
	}
	if stands {
		return fmt.Errorf("%w: machine %q holds the run %q now; its pair stays until its landing is dropped", fabricengine.ErrHandedOver, entry.Machine, slug)
	}
	work, err := submoduleWork(prime, slug)
	if err != nil {
		return err
	}
	if work != "" {
		logger.Warn("pairteardown: a handed-over pair is left standing, since removing it would lose work only its submodules hold", "slug", slug, "work", work)
		return fmt.Errorf("%w: machine %q holds the run %q now; its pair stays, since its removal would lose work: %s", fabricengine.ErrHandedOver, entry.Machine, slug, work)
	}
	if _, err := td.RemovePair(Request{Slug: slug, Local: true, Force: true, Verdict: fabriclayout.EntryOwnedElsewhere}); err != nil {
		return fmt.Errorf("pairteardown: hand over the run %q: remove its local pair: %w", slug, err)
	}
	return fmt.Errorf("%w: machine %q holds the run %q now", fabricengine.ErrHandedOver, entry.Machine, slug)
}

// HandOverOwnedElsewhere hands the run slug over to owner, the machine that owns it now, from this machine's side.
// With no takeover entry on the run's batten record on origin, it first pushes the run's owed commits.
// Those are the prime's records and then the run's pair when it stands here,
// so this machine's transitions reach origin before it lets go.
// When that push meets a takeover entry, the run is handed over and the call returns nil.
// It then ends this machine's processes for the run, archives the local tips and removes the local pair.
// A run past its parent-side merge is handed over the same way, so its owner finishes the Finalize.
// It pushes only commits origin lacks, never force-pushes and writes no board.
// Nothing is archived before a failed push.
// A push refused over a secret does not stop the hand-over, which leaves that tip on this machine.
// Of push it reads only BackoffSleep, Notifier and Context.
// BackoffSleep serves the pushes of the owed commits.
// Context serves those pushes, the read of the record on origin and the hand-over's remote calls.
// Notifier serves the failed-push notices and the hand-over notice.
func HandOverOwnedElsewhere(prime *lymcwd.Location, slug, owner string, push RunPush) error {
	seams := RunPush{BackoffSleep: push.BackoffSleep, Notifier: push.Notifier, Context: push.Context}
	origin, err := readOriginBattenStatus(push.Context, prime, slug)
	if err != nil {
		return fmt.Errorf("pairteardown: hand over the run %q to %q: read its batten record on origin: %w", slug, owner, err)
	}
	if origin.Takeover == nil {
		if err := pushOwedRunCommits(prime, slug, seams); err != nil {
			if errors.Is(err, fabricengine.ErrHandedOver) {
				return nil
			}
			if !errors.Is(err, fabricengine.ErrSecretFile) {
				return fmt.Errorf("pairteardown: hand over the run %q to %q: push its owed commits: %w", slug, owner, err)
			}
		}
	}
	if err := HandOver(prime, slug, fabriclayout.TakeoverEntry{Machine: owner}, seams); err != nil && !errors.Is(err, fabricengine.ErrHandedOver) {
		return err
	}
	return nil
}

// readOriginBattenStatus returns the batten run record of slug on origin.
// A record origin does not hold reads as the zero status.
// Its network calls go through the gate ctx carries,
// and a nil ctx carries none.
// The end of ctx also ends a remote git call that runs under it.
func readOriginBattenStatus(ctx context.Context, prime *lymcwd.Location, slug string) (shedengine.Status, error) {
	data, at, found, err := fabricengine.OriginBattenStatus(ctx, prime, slug)
	if err != nil || !found {
		return shedengine.Status{}, err
	}
	status, err := shedengine.ParseStatusTolerant(data)
	if err != nil {
		return shedengine.Status{}, fmt.Errorf("parse %s: %w", at, err)
	}
	return status, nil
}

// pushOwedRunCommits pushes the prime's records and then the pair of slug when it stands here.
// It ignores push.LockWait and waits for the push lock as long as a status push does.
// A push of the prime's records refused over a secret does not hold back the pair's push.
// That refusal is returned when nothing else failed, and any other failure is returned alone.
func pushOwedRunCommits(prime *lymcwd.Location, slug string, push RunPush) error {
	push.LockWait = fabriclayout.StatusPushLockWait
	_, refused := PushRun(prime, prime, slug, push)
	if refused != nil && !errors.Is(refused, fabricengine.ErrSecretFile) {
		return refused
	}
	err := pushStandingPair(prime, slug, push)
	if refused != nil && (err == nil || errors.Is(err, fabricengine.ErrSecretFile)) {
		return refused
	}
	return err
}

// pushStandingPair pushes the pair of slug when it stands here.
func pushStandingPair(prime *lymcwd.Location, slug string, push RunPush) error {
	td, err := New(prime)
	if err != nil {
		return err
	}
	gone, err := td.TaskWorktreeGone(slug)
	if err != nil || gone {
		return err
	}
	pair, err := td.taskLocation(slug)
	if err != nil {
		return err
	}
	_, err = PushRun(prime, pair, slug, push)
	return err
}

// droppedIntents names the pause intent and unfinished cancel intent the local batten record holds and origin's lacks.
// Such an intent never reached origin, so the machine that took the run over cannot see it.
func droppedIntents(local, origin shedengine.Status) []string {
	var dropped []string
	if local.PauseIntent != nil && origin.PauseIntent == nil {
		dropped = append(dropped, "pause intent")
	}
	if local.Cancel != nil && local.Cancel.Finish == nil && origin.Cancel == nil {
		dropped = append(dropped, "cancel intent")
	}
	return dropped
}
