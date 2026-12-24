// owner.go holds batten's owner checks: the seams over the owners, the start check, and the prime claim.
// It also holds the owner pre-flight of a run about to be driven, and the owner keys of the status envelope.

package battencli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/battenrecipe"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/pairteardown"
	"github.com/Knatte18/loomyard/internal/runfsm"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/state"
)

// ownerSeams carries what the owner checks need from the hub's board and this machine.
// The zero value skips every owner check, which only a receiver that calls no arm has.
type ownerSeams struct {
	// Machine returns this machine's name, the one an owner write records.
	Machine func() (string, error)
	// Identity returns this machine's identity, which every comparison of a recorded owner with this machine reads.
	// A nil Identity reads the name Machine returns alone.
	Identity func() (machinename.Identity, error)
	// Pull brings the hub's Bolt level with origin.
	// An unreachable origin returns an error wrapping boardengine.ErrOwnerOriginUnreachable.
	Pull func() error
	// Read reads the owners the local Bolt records.
	Read func() (boardengine.Owners, error)
	// ParentOf returns the slug of the pair a slug was forked from, "" for the prime.
	ParentOf func(slug string) (string, error)
	// Set records owners and a claim in one Bolt commit and pushes it.
	Set func(req boardengine.OwnerRequest) (boardengine.OwnerWrite, error)
	// ClaimStart writes a run status on the entry of a run about to start, on the local board alone.
	// claimed is false, with nothing written, when the entry is a draft task.
	// A nil ClaimStart claims nothing.
	ClaimStart func(slug, status string) (claimed bool, err error)
}

// hubOwnerSeams builds the owner seams over the Bolt of the hub location sits in.
// A hub with no Bolt checkout has no owners, so it gets the zero seams.
// The pull and each owner write go out under the context network returns at the call.
func hubOwnerSeams(location *lymcwd.Location, network func() context.Context) ownerSeams {
	boltDir := fabriclayout.BoltDir(location.HubPath)
	boardDir := fabriclayout.BoardDir(location.HubPath)
	if _, err := os.Stat(boltDir); errors.Is(err, fs.ErrNotExist) {
		return ownerSeams{}
	}
	parentOf := func(slug string) (string, error) { return hubgeom.ParentOf(location, slug) }
	return ownerSeams{
		Machine:  machinename.Name,
		Identity: machinename.ReadIdentity,
		Pull:     func() error { return boardengine.PullBolt(network(), boltDir) },
		Read:     func() (boardengine.Owners, error) { return boardengine.ReadOwners(boardDir) },
		ParentOf: parentOf,
		Set: func(req boardengine.OwnerRequest) (boardengine.OwnerWrite, error) {
			if req.ParentOf == nil {
				req.ParentOf = parentOf
			}
			identity, err := boardengine.EnsureIdentity()
			if err != nil {
				return boardengine.OwnerWrite{}, err
			}
			req.Identity, req.Machine = identity, identity.Name
			req.Context = network()
			return boardengine.SetOwners(boardDir, req)
		},
		ClaimStart: func(slug, status string) (bool, error) {
			board, err := boardengine.OpenHub(location.HubPath)
			if err != nil {
				return false, err
			}
			return board.ClaimRunStart(slug, status)
		},
	}
}

// OwnedElsewhereError is the refusal of a run another machine owns, with its own exit code.
type OwnedElsewhereError struct {
	// Slug is the task whose run is owned elsewhere.
	Slug string
	// Owner is the machine that owns it.
	Owner string
	// Subject is the beam or `root` that `lym adopt` takes to move it.
	Subject string
	// text replaces the standard refusal text when set.
	text string
}

// Error returns the refusal text, naming the owner and the way forward.
func (e *OwnedElsewhereError) Error() string {
	if e.text != "" {
		return e.text
	}
	return fmt.Sprintf(
		"battencli: %q is owned by machine %q, so this machine does not start, resume or land it; way forward: run `lym adopt %s` from this machine's prime, which takes it over and pauses its run, which `lym tender resume %s` lets go on, or records the owner when no run exists here, after which `lym batten run %s` starts it",
		e.Slug, e.Owner, e.Subject, e.Slug, e.Slug,
	)
}

// ownedElsewhereFor builds the refusal of a run another machine owns.
// The refusal names the subject that `lym adopt` takes to move the run, or the slug when subject is empty.
func ownedElsewhereFor(slug, owner, subject string) error {
	return &OwnedElsewhereError{Slug: slug, Owner: owner, Subject: subjectOrSlug(subject, slug)}
}

// subjectOrSlug returns the adopt subject, or the slug when that subject is empty.
func subjectOrSlug(subject, slug string) string {
	if subject == "" {
		return slug
	}
	return subject
}

// unknownMachineRefusal words the refusal of an ownership judgment whose machine name could not be read.
func (c *battenCLI) unknownMachineRefusal(err error) error {
	return fmt.Errorf("battencli: this machine's name is unknown, so ownership cannot be judged: %w; once the name reads, re-run lym batten run %s", err, c.slug)
}

// thisMachine returns this machine's name.
func (c *battenCLI) thisMachine() (string, error) {
	machine, err := c.owner.Machine()
	if err != nil {
		return "", c.unknownMachineRefusal(err)
	}
	return machine, nil
}

// readIdentity returns this machine's identity from the Identity seam, or the name Machine returns alone when it is nil.
func (c *battenCLI) readIdentity() (machinename.Identity, error) {
	if c.owner.Identity != nil {
		return c.owner.Identity()
	}
	name, err := c.owner.Machine()
	if err != nil {
		return machinename.Identity{}, err
	}
	return machinename.Identity{Name: name}, nil
}

// thisIdentity returns this machine's identity.
func (c *battenCLI) thisIdentity() (machinename.Identity, error) {
	identity, err := c.readIdentity()
	if err != nil {
		return machinename.Identity{}, c.unknownMachineRefusal(err)
	}
	return identity, nil
}

// refuseStartOwnedElsewhere refuses a run about to start when another machine is the effective owner
// of the slug's task on the Bolt it just pulled.
// It pulls the Bolt, which needs origin.
// It claims the prime when the Bolt records no prime owner.
// A slug with no board entry has no owner and passes, and a receiver with no owner seams passes unchecked.
func (c *battenCLI) refuseStartOwnedElsewhere() error {
	if c.owner.Machine == nil {
		return nil
	}
	identity, err := c.thisIdentity()
	if err != nil {
		return err
	}
	if err := c.owner.Pull(); err != nil {
		return c.startRefusal(err)
	}
	// A cancel that began while the pull ran claims nothing for the prime.
	if err := c.refuseCancelMarker(); err != nil {
		return err
	}
	if err := c.claimPrimeOwner(); err != nil {
		return c.startRefusal(err)
	}
	owners, err := c.owner.Read()
	if err != nil {
		return fmt.Errorf("battencli: cannot read the owner of %q from the board: %w", c.slug, err)
	}
	owner, err := owners.Effective(c.slug, c.owner.ParentOf)
	if err != nil {
		return fmt.Errorf("battencli: cannot resolve the owner of %q: %w", c.slug, err)
	}
	if boardengine.OwnedElsewhere(owner, owners.Registry, identity) {
		subject, err := owners.AdoptSubject(c.slug, c.owner.ParentOf)
		if err != nil {
			return fmt.Errorf("battencli: cannot resolve what adopt takes for %q: %w", c.slug, err)
		}
		return ownedElsewhereFor(c.slug, owner, subject)
	}
	return nil
}

// startRefusal words the refusal of a start whose pull or prime claim failed with err.
func (c *battenCLI) startRefusal(err error) error {
	if errors.Is(err, boardengine.ErrOwnerOriginUnreachable) {
		return fmt.Errorf("battencli: a start records this machine as the task's owner, which needs origin (%w); re-run `lym batten run %s` once origin answers", err, c.slug)
	}
	return fmt.Errorf("battencli: cannot start %q: %w", c.slug, err)
}

// claimPrimeOwner records this machine as the hub's prime owner when the local Bolt records none.
// A write lost to another machine's claim leaves that claim standing and is no error.
func (c *battenCLI) claimPrimeOwner() error {
	machine, err := c.thisMachine()
	if err != nil {
		return err
	}
	owners, err := c.owner.Read()
	if err != nil {
		return fmt.Errorf("read the prime owner: %w", err)
	}
	if owners.Prime != "" {
		return nil
	}
	if _, err := c.owner.Set(boardengine.OwnerRequest{Machine: machine, Prime: true}); err != nil {
		return fmt.Errorf("record this machine as the prime owner: %w", err)
	}
	return nil
}

// worktreeCreateClaim returns the run status a start claims its board entry with.
func worktreeCreateClaim() string {
	display := runfsm.TransitionState(shedengine.StateRunning, false, false)
	return boardengine.RunStatus(string(display), battenrecipe.NameWorktreeCreate)
}

// claimBoardEntry records this machine as slug's owner together with the Worktree-Create run claim, in one Bolt commit.
// An absent entry writes nothing, and a receiver with no owner seams writes no claim.
// An entry another machine owns is never taken, so the claim of a start cannot move a run.
// A draft task keeps its draft and is refused.
func (c *battenCLI) claimBoardEntry(slug string) error {
	if c.owner.Set == nil {
		return nil
	}
	machine, err := c.thisMachine()
	if err != nil {
		return err
	}
	write, err := c.owner.Set(boardengine.OwnerRequest{Machine: machine, Slugs: []string{slug}, Claim: worktreeCreateClaim()})
	if err != nil {
		return fmt.Errorf("battencli: claim the board entry of %q: %w", slug, err)
	}
	if owner, lost := write.Lost[slug]; lost {
		owners, err := c.owner.Read()
		if err != nil {
			return fmt.Errorf("battencli: cannot read the owner of %q from the board: %w", slug, err)
		}
		subject, err := owners.AdoptSubject(slug, c.owner.ParentOf)
		if err != nil {
			return fmt.Errorf("battencli: cannot resolve what adopt takes for %q: %w", slug, err)
		}
		return ownedElsewhereFor(slug, owner, subject)
	}
	if slices.Contains(write.Drafts, slug) {
		return fmt.Errorf("battencli: %s was set to draft while its run was being started, so the start gave way; way forward: run %s once it may start, then \"lym batten run %s\"", slug, releaseCommand(slug), slug)
	}
	return nil
}

// ownerPreflight is the owner check of a run about to be driven, and returns nil or the refusal.
// A status at Worktree-Teardown whose task worktree is gone takes no run-scope reconcile,
// which refuses a slug with no pair worktree;
// the teardown only finishes what is left of the pair, and the local board alone judges its owner.
// A status at any row but Worktree-Create or Worktree-Teardown whose task worktree is gone re-adopts the pair,
// or takes the resume reconcile on a receiver without the re-adoption seams.
// With owner seams, a run with no status file, or at Worktree-Create with no task worktree, is checked as a start,
// which pulls the Bolt, claims the prime when none is recorded, and refuses a run another machine owns.
// Any other status takes the resume reconcile, which also judges the owner.
// A receiver with no owner seams checks nothing for an absent status, and its routes run without owner judgment.
func (c *battenCLI) ownerPreflight(found bool, status shedengine.Status) error {
	if found && status.CurrentProducer == battenrecipe.NameWorktreeTeardown {
		present, err := taskWorktreePresent(c.location, c.slug)
		if err != nil {
			return err
		}
		if !present {
			logger.Info("battencli: teardown resume with its pair gone, judging the owner on the local board only", "slug", c.slug)
			return c.refuseOwnedElsewhereOnLocalBoard("")
		}
	}
	if found && c.readopt.Add != nil && status.CurrentProducer != battenrecipe.NameWorktreeCreate && status.CurrentProducer != battenrecipe.NameWorktreeTeardown {
		gone, err := c.readopt.Gone(c.slug)
		if err != nil {
			return fmt.Errorf("battencli: whether the task worktree of %q is gone could not be read: %w; fix the cause it names, then re-run lym batten run %s", c.slug, err, c.slug)
		}
		if gone {
			return c.readoptGonePair()
		}
	}
	if c.owner.Machine == nil {
		if !found {
			return nil
		}
		return c.reconcileResume()
	}
	if !found {
		return c.refuseStartOwnedElsewhere()
	}
	if status.CurrentProducer == battenrecipe.NameWorktreeCreate {
		present, err := taskWorktreePresent(c.location, c.slug)
		if err != nil {
			return err
		}
		if !present {
			return c.refuseStartOwnedElsewhere()
		}
	}
	return c.reconcileResume()
}

// preflightRunOwner reads the run's status file and returns the refusal the owner check gives, or nil.
// A refusal that names `lym fabric remove` ends in the step that settles the run's batten record, not in the re-run.
// The re-run would reach a pair that is gone, since the removal leaves the record standing.
// The refusal is unchanged when it names no removal, or the follow-up is empty.
func (c *battenCLI) preflightRunOwner() error {
	status, found, err := state.ReadJSON[shedengine.Status](c.shedPaths.StatusPath, c.shedPaths.StatusLockPath)
	if err != nil {
		return errors.New("battencli: decode status file " + c.shedPaths.StatusPath + ": " + err.Error())
	}
	refusal := c.ownerPreflight(found, status)
	if refusal == nil || !strings.Contains(refusal.Error(), fabricRemoveCommand) {
		return refusal
	}
	followUp := pairteardown.BattenFollowUp(c.slug, status, found)
	if followUp == "" {
		return refusal
	}
	return withFollowUp(refusal, resumeReentry(c.slug), followUp)
}

// refuseOwnedElsewhereOnLocalBoard judges a resume that ran no origin reconcile against the local Bolt.
// The refusal for a task the local board shows owned elsewhere names its owner.
// It puts the retry clause, empty or ending in ", or ", before the `lym adopt` command that takes the task over.
// A task owned here, a run-held entry with no owner, or an unreadable board or owner resumes with no owner write.
func (c *battenCLI) refuseOwnedElsewhereOnLocalBoard(retry string) error {
	if c.owner.Machine == nil {
		return nil
	}
	identity, err := c.thisIdentity()
	if err != nil {
		return err
	}
	owners, err := c.owner.Read()
	if err != nil {
		logger.Warn("battencli: local board unreadable, resuming without judging the owner", "slug", c.slug, "cause", err)
		return nil
	}
	owner, err := owners.Effective(c.slug, c.owner.ParentOf)
	if err != nil {
		logger.Warn("battencli: local owner unresolvable, resuming without judging the owner", "slug", c.slug, "cause", err)
		return nil
	}
	if boardengine.OwnedElsewhere(owner, owners.Registry, identity) {
		subject, err := owners.AdoptSubject(c.slug, c.owner.ParentOf)
		if err != nil {
			logger.Warn("battencli: local adopt subject unresolvable, naming the slug", "slug", c.slug, "cause", err)
			subject = c.slug
		}
		return &OwnedElsewhereError{
			Slug:    c.slug,
			Owner:   owner,
			Subject: subject,
			text:    fmt.Sprintf("battencli: the local board shows %q owned by %q; %srun `lym adopt %s` from this machine's prime to take it over", c.slug, owner, retry, subject),
		}
	}
	return nil
}

// ownerExtras returns the status keys naming the slug's effective owner on the local Bolt: owner_machine and owned_here.
// It returns nil when the owner seams are absent, and when the machine name, the board or the owner cannot be read.
// Each failed read logs a Warn, so a status read never fails on the board.
func (c *battenCLI) ownerExtras() map[string]any {
	if c.owner.Machine == nil {
		return nil
	}
	identity, err := c.readIdentity()
	if err != nil {
		logger.Warn("battencli: machine name unreadable, status omits the owner", "slug", c.slug, "cause", err)
		return nil
	}
	owners, err := c.owner.Read()
	if err != nil {
		logger.Warn("battencli: local board unreadable, status omits the owner", "slug", c.slug, "cause", err)
		return nil
	}
	owner, err := owners.Effective(c.slug, c.owner.ParentOf)
	if err != nil {
		logger.Warn("battencli: owner unresolvable, status omits the owner", "slug", c.slug, "cause", err)
		return nil
	}
	return map[string]any{
		"owner_machine": owner,
		"owned_here":    !boardengine.OwnedElsewhere(owner, owners.Registry, identity),
	}
}
