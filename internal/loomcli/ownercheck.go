// ownercheck.go judges who owns a run and whether the act rule lets it act.
// It refuses a run that another machine owns, and a run the act rule waits on.
// It also holds the one check made before `lym loom start` or `lym loom resume` drives a run.
// That check refuses a paused run too.
// A `lym loom step` that no driver makes gets the owner check alone.

package loomcli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/battencli"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/pairteardown"
	"github.com/Knatte18/loomyard/internal/runfsm"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shedverbs"
	"github.com/Knatte18/loomyard/internal/state"
)

// ownerVerdict is who owns a run: Owner is the owning machine and Elsewhere reports whether that machine is another than this one.
// AdoptSubject is the beam or `root` that `lym adopt` takes to move the run, and empty when the run is owned here.
type ownerVerdict struct {
	Owner        string
	AdoptSubject string
	Elsewhere    bool
}

// primeOfHub resolves the prime worktree of the hub l sits in.
func primeOfHub(l *lymcwd.Location) (*lymcwd.Location, error) {
	primeName, err := fabricengine.PrimeName(l)
	if err != nil {
		return nil, fmt.Errorf("resolve the hub's prime: %w", err)
	}
	prime, err := lymcwd.ResolveWorktree(filepath.Join(l.HubPath, primeName))
	if err != nil {
		return nil, fmt.Errorf("locate the hub's prime %q: %w", primeName, err)
	}
	return prime, nil
}

// runOwnerVerdict judges whether another machine owns the run of slug, with identity as this machine's identity.
// It judges by origin, and with origin unreachable by the local board's effective owner.
// It writes no owner.
func runOwnerVerdict(l *lymcwd.Location, slug string, identity func() (machinename.Identity, error)) (ownerVerdict, error) {
	prime, err := primeOfHub(l)
	if err != nil {
		return ownerVerdict{}, err
	}
	teardown, err := pairteardown.New(prime)
	if err != nil {
		return ownerVerdict{}, err
	}
	options := pairteardown.HubSeamOptions(prime)
	options.Machine = identity
	report, err := fabricengine.ReconcileOrigin(prime, fabriclayout.ReconcileScope{Run: slug, JudgeOnly: true}, teardown.OriginSeams(options), fabricengine.ReconcileOptions{})
	if err != nil {
		return ownerVerdict{}, fmt.Errorf("origin reconcile of %q: %w", slug, err)
	}
	if report.Unreachable {
		return localOwnerVerdict(l, slug, identity, options.ParentOf)
	}
	for _, entry := range reportOfRun(report, slug).Entries {
		if entry.State == fabriclayout.EntryOwnedElsewhere {
			return ownerVerdict{Owner: entry.Owner, AdoptSubject: entry.AdoptSubject, Elsewhere: true}, nil
		}
	}
	return ownerVerdict{}, nil
}

// localOwnerVerdict judges the owner of slug from the hub's local board, for when origin cannot be reached.
func localOwnerVerdict(l *lymcwd.Location, slug string, identity func() (machinename.Identity, error), parentOf func(slug string) (string, error)) (ownerVerdict, error) {
	here, err := identity()
	if err != nil {
		return ownerVerdict{}, err
	}
	owners, err := boardengine.ReadOwners(fabriclayout.BoardDir(l.HubPath))
	if err != nil {
		return ownerVerdict{}, err
	}
	ownership, err := owners.OwnershipOf(slug, here, parentOf)
	return ownerVerdict{Owner: ownership.Owner, AdoptSubject: ownership.Subject, Elsewhere: ownership.Elsewhere}, err
}

// refuseRestart writes the refusal envelope when verb may not put the run back to work:
// a pause covers it, another machine owns it, or the act rule does not let it act.
// verb is the command the refusal names for the retry.
// A pause's refusal carries the kind shedrun.StartPausedKind.
// It returns true when it wrote a refusal, and false when the run may go on.
func (c *loomCLI) refuseRestart(ctx context.Context, out io.Writer, verb string) bool {
	again := `run "` + verb + `" again`
	if err := c.refuseCovered(again); err != nil {
		clihelp.SetExit(ctx, output.ErrFields(out, err.Error(), map[string]any{"kind": shedrun.StartPausedKind}))
		return true
	}
	return c.refuseOwnedElsewhere(ctx, out, again) || c.refuseByAct(ctx, out, `"`+verb+`"`)
}

// judgeOwner returns who owns the run.
// It judges only a run whose status file exists.
// A run with no status file is the fresh bootstrap, already judged, and reads as owned here.
// A receiver with no ownerOf reads as owned here too.
func (c *loomCLI) judgeOwner() (ownerVerdict, error) {
	if c.ownerOf == nil {
		return ownerVerdict{}, nil
	}
	if _, err := os.Stat(c.shedPaths.StatusPath); err != nil {
		return ownerVerdict{}, nil
	}
	return c.ownerOf(c.location, seedSlug(c.location.WorktreeName))
}

// stepOwnerRefusal returns the kind and the error that refuse a step, and a nil error when the step may go on.
// It refuses a run that another machine owns and a run whose owner cannot be judged.
// While a driver holds the run's driver lock nothing is judged, since the run was judged before that driver started.
func (c *loomCLI) stepOwnerRefusal() (string, error) {
	driven, err := c.driverLockHeld()
	if err != nil {
		return shedverbs.KindBootstrap, err
	}
	if driven {
		return "", nil
	}
	verdict, err := c.judgeOwner()
	if err != nil {
		return shedverbs.KindBootstrap, fmt.Errorf(`loom: could not judge who owns this run: %w; way forward: fix the cause it names, then run the same "lym loom step" call again`, err)
	}
	if verdict.Elsewhere {
		return shedverbs.KindBusy, errors.New(ownedElsewhereMessage(seedSlug(c.location.WorktreeName), verdict.Owner, verdict.AdoptSubject))
	}
	return "", nil
}

// refuseOwnedElsewhere writes the refusal envelope when another machine owns the run or its owner cannot be judged.
// It returns true when it wrote a refusal, and false when the run may go on.
// An owner elsewhere is the kind shedrun.StartOwnedElsewhereKind with the owner's name.
// retry is the instruction to run again, which the refusal for an owner that cannot be judged ends with.
func (c *loomCLI) refuseOwnedElsewhere(ctx context.Context, out io.Writer, retry string) bool {
	verdict, err := c.judgeOwner()
	if err != nil {
		clihelp.SetExit(ctx, output.Err(out, fmt.Sprintf("loom: could not judge who owns this run: %v; fix the cause it names, then %s", err, retry)))
		return true
	}
	if !verdict.Elsewhere {
		return false
	}
	writeOwnedElsewhere(ctx, out, seedSlug(c.location.WorktreeName), verdict.Owner, verdict.AdoptSubject)
	return true
}

// ownedElsewhereMessage returns the refusal of the run of slug, owned by owner and moved by `lym adopt` of subject.
// An empty subject names the slug.
func ownedElsewhereMessage(slug, owner, subject string) string {
	if subject == "" {
		subject = slug
	}
	return fmt.Sprintf("loom: this run is owned by machine %q, so this machine does not drive it; way forward: run `lym adopt %s` from this machine's prime", owner, subject)
}

// writeOwnedElsewhere writes the owned_elsewhere refusal for slug, owned by owner and moved by `lym adopt` of subject.
// An empty subject names the slug.
func writeOwnedElsewhere(ctx context.Context, out io.Writer, slug, owner, subject string) {
	clihelp.SetExit(ctx, output.ErrFields(out, ownedElsewhereMessage(slug, owner, subject), map[string]any{"kind": shedrun.StartOwnedElsewhereKind, "owner": owner}))
}

// hubRunVerdict judges whether the run of slug may act, over the hub of l, with what aside names set aside.
// The verdict is judged over the run's tracked records and this machine's inputs.
// It pulls the hub's Bolt, so a hold another machine wrote is read.
func hubRunVerdict(l *lymcwd.Location, slug string, aside runfsm.Aside) (runfsm.Verdict, error) {
	prime, err := primeOfHub(l)
	if err != nil {
		return runfsm.Verdict{}, err
	}
	records, inputs, err := pairteardown.ReadRunPulled(prime, slug)
	if err != nil {
		return runfsm.Verdict{}, err
	}
	_, verdict := runfsm.Judge(records, inputs, aside)
	return verdict, nil
}

// restartAside returns what a restart of the run sets aside before the act rule decides.
// That is the child's own shed pause, which a restart resumes.
// The dobby's resume pass of a parked run, a start under --resume-parked, sets the park aside too.
func (c *loomCLI) restartAside() runfsm.Aside {
	return runfsm.Aside{ShedPause: true, Park: c.resumeParked}
}

// refuseUndrivenResume writes the refusal envelope when the parent's dobby does not drive a run started under --resume-parked.
// The flag is the dobby's own.
// It returns true when it wrote a refusal, and false when the run may go on.
func (c *loomCLI) refuseUndrivenResume(ctx context.Context, out io.Writer) bool {
	slug := seedSlug(c.location.WorktreeName)
	var reason string
	if prime, err := primeOfHub(c.location); err != nil {
		reason = fmt.Sprintf("the hub's prime does not resolve: %v", err)
	} else {
		reason = battencli.UndrivenReason(prime, slug)
	}
	if reason == "" {
		return false
	}
	clihelp.SetExit(ctx, output.Err(out, battencli.ResumeParkedRefusal("loom", slug, reason).Error()))
	return true
}

// refuseByAct writes the refusal envelope when the act rule does not let this run act or its state cannot be read.
// It returns true when it wrote a refusal, and false when the run may go on.
// It asks only for a run whose status file exists.
// A spawn with no status file is the fresh bootstrap, already judged.
// A hand-over is the kind shedrun.StartOwnedElsewhereKind with the owner's name.
// A park is the kind shedrun.StartParkedKind, on which no driver is to be started: the run waits for the dobby's resume.
// Any other wait carries the rule's refusal, with retry as the quoted command to run again.
// A record that does not decode is not refused.
// A receiver with no runVerdict checks nothing.
func (c *loomCLI) refuseByAct(ctx context.Context, out io.Writer, retry string) bool {
	if c.runVerdict == nil {
		return false
	}
	if _, err := os.Stat(c.shedPaths.StatusPath); err != nil {
		return false
	}
	slug := seedSlug(c.location.WorktreeName)
	verdict, err := c.runVerdict(c.location, slug, c.restartAside())
	if errors.Is(err, state.ErrDecode) {
		// A record that does not decode is diagnosed by the spawned driver's own read of the status file.
		// Refusing here would fail before any driver ran.
		return false
	}
	if err != nil {
		clihelp.SetExit(ctx, output.Err(out, fmt.Sprintf("loom: could not read the state of this run to decide whether it may act: %v; way forward: fix the cause it names, then run %s again", err, retry)))
		return true
	}
	if verdict.Answer == runfsm.AnswerHandOver {
		writeOwnedElsewhere(ctx, out, slug, verdict.Owner, verdict.AdoptSubject)
		return true
	}
	refusal := verdict.Refusal(slug, retry)
	if refusal == nil {
		return false
	}
	if verdict.Reason == runfsm.ReasonParked {
		clihelp.SetExit(ctx, output.ErrFields(out, refusal.Error(), map[string]any{"kind": shedrun.StartParkedKind}))
		return true
	}
	clihelp.SetExit(ctx, output.Err(out, refusal.Error()))
	return true
}
