// ownercheck.go judges who owns a run and whether the act rule lets it act.
// It runs before `lym loom start` or `lym loom resume` drives the run.
// It refuses a run that another machine owns, and a run the act rule waits on.
// It also holds the one check both verbs make before they drive a run, which refuses a paused run too.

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

// runOwnerVerdict judges whether another machine owns the run of slug.
// It runs a judge-only origin reconcile of the run from the hub's prime, with identity as this machine's identity.
// It then reads the run's owned_elsewhere entry.
// With origin unreachable it reads the local board's effective owner instead.
// It writes no owner.
// A reconcile or read error is returned.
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

// localOwnerVerdict judges the owner of slug from the hub's local board, for a reconcile that could not reach origin.
func localOwnerVerdict(l *lymcwd.Location, slug string, identity func() (machinename.Identity, error), parentOf func(slug string) (string, error)) (ownerVerdict, error) {
	here, err := identity()
	if err != nil {
		return ownerVerdict{}, err
	}
	owners, err := boardengine.ReadOwners(fabriclayout.BoardDir(l.HubPath))
	if err != nil {
		return ownerVerdict{}, err
	}
	owner, err := owners.Effective(slug, parentOf)
	if err != nil {
		return ownerVerdict{}, err
	}
	subject, err := owners.AdoptSubject(slug, parentOf)
	if err != nil {
		return ownerVerdict{}, err
	}
	return ownerVerdict{Owner: owner, AdoptSubject: subject, Elsewhere: boardengine.OwnedElsewhere(owner, owners.Registry, here)}, nil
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

// refuseOwnedElsewhere writes the refusal envelope when another machine owns the run or its owner cannot be judged.
// It returns true when it wrote a refusal, and false when the run may go on.
// It judges only a run whose status file exists.
// A spawn with no status file is the fresh bootstrap that a start batten already judged.
// An owner elsewhere is the kind shedrun.StartOwnedElsewhereKind with the owner's name.
// A verdict error names its cause and the retry the caller passes.
// A receiver with no ownerOf reads as owned here.
func (c *loomCLI) refuseOwnedElsewhere(ctx context.Context, out io.Writer, retry string) bool {
	if c.ownerOf == nil {
		return false
	}
	if _, err := os.Stat(c.shedPaths.StatusPath); err != nil {
		return false
	}
	slug := seedSlug(c.location.WorktreeName)
	verdict, err := c.ownerOf(c.location, slug)
	if err != nil {
		clihelp.SetExit(ctx, output.Err(out, fmt.Sprintf("loom: could not judge who owns this run: %v; fix the cause it names, then %s", err, retry)))
		return true
	}
	if !verdict.Elsewhere {
		return false
	}
	writeOwnedElsewhere(ctx, out, slug, verdict.Owner, verdict.AdoptSubject)
	return true
}

// writeOwnedElsewhere writes the owned_elsewhere refusal for slug, owned by owner and moved by `lym adopt` of subject.
// An empty subject names the slug.
func writeOwnedElsewhere(ctx context.Context, out io.Writer, slug, owner, subject string) {
	if subject == "" {
		subject = slug
	}
	message := fmt.Sprintf("loom: this run is owned by machine %q, so this machine does not resume it; way forward: run `lym adopt %s` from this machine's prime", owner, subject)
	clihelp.SetExit(ctx, output.ErrFields(out, message, map[string]any{"kind": shedrun.StartOwnedElsewhereKind, "owner": owner}))
}

// hubRunVerdict judges whether the run of slug may act, over the hub of l, with what aside names set aside.
// The verdict is judged over the run's tracked records and this machine's inputs.
// The hub's Bolt is pulled first, so a hold another machine wrote is read.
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

// restartAside is what start and resume set aside before the act rule decides.
// Both resume the child's own shed pause.
// The dobby's resume pass of a parked run, a start under --resume-parked, sets the park aside too.
func (c *loomCLI) restartAside() runfsm.Aside {
	return runfsm.Aside{ShedPause: true, Park: c.resumeParked}
}

// refuseUndrivenResume refuses a start under --resume-parked when the parent's dobby does not drive the run.
// It writes the refusal envelope.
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
// A spawn with no status file is the fresh bootstrap that a start batten already judged.
// A hand-over is the kind shedrun.StartOwnedElsewhereKind with the owner's name, as the owner refusal writes it.
// A park is the kind shedrun.StartParkedKind, so a caller that would start the driver waits for the dobby's resume.
// Any other wait carries the rule's refusal, with retry as the quoted command to run again.
// A read error names its cause and retry, except a record that does not decode, which goes on for the driver to diagnose.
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
		// The seed step defers it the same way.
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
