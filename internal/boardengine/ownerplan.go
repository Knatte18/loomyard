// ownerplan.go holds the decisions of the owner write, of the registration it carries and of the adopt hold's setters.
// None does I/O.
// A plan function changes a loaded Store in memory, and a settle function judges the owners re-read after a push.
// The push outcomes the writes turn into errors are decided here too.

package boardengine

import (
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/machinename"
)

// holdWaitWayForward is the way forward of a refusal over another machine's hold, worded so an agent may read it.
const holdWaitWayForward = "wait for that machine's adopt to finish, and if that machine has stopped, ask the operator"

// planOwnerWrite sets on store the owners req asks for, the prime and the owners its replace set selects included.
// When req carries an identity with an ID, it checks the registration against the store's registry first.
// It then registers the machine in the same change.
// It returns the names it wrote, OwnerWritePrime among them, and whether the registry changed.
// An entry left alone for an owner elsewhere is added to lost with that owner.
// A refused registration returns its refusal with the store unchanged.
// So does the beam flag of req.Beam over a named project that holds an account or run settings.
func planOwnerWrite(store *Store, req OwnerRequest, lost map[string]string) (written []string, registered bool, err error) {
	registration := Registration{Identity: req.Identity}
	registers := req.Identity.ID != ""
	if registers {
		if err := store.machines.Check(registration); err != nil {
			return nil, false, err
		}
	}
	here := req.Identity
	if here.Name == "" {
		here = machinename.Identity{Name: req.Machine}
	}
	if req.Beam {
		if err := refuseBeamFlagOverEntrySettings(store.tasks, req.Slugs); err != nil {
			return nil, false, err
		}
	}

	if req.Prime {
		if !req.Takeover && OwnedElsewhere(store.primeOwner, store.machines, here) {
			lost[OwnerWritePrime] = store.primeOwner
		} else {
			store.primeOwner = req.Machine
			written = append(written, OwnerWritePrime)
		}
	}
	for _, slug := range req.Slugs {
		index := slices.IndexFunc(store.tasks, func(task Task) bool { return task.Slug == slug })
		if index < 0 || isDone(store.tasks[index]) || (store.tasks[index].Kind != KindTask && store.tasks[index].Kind != KindProject) {
			continue
		}
		effective, err := store.effectiveOwner(slug)
		if err != nil {
			return nil, false, fmt.Errorf("entry %q: resolve its owner: %w", slug, err)
		}
		if !req.Takeover && OwnedElsewhere(effective, store.machines, here) {
			lost[slug] = effective
			continue
		}
		entry := &store.tasks[index]
		if req.Beam && entry.Kind == KindProject {
			if !entry.Beam {
				entry.RootDriven = req.RootDriven
			}
			entry.Beam = true
			entry.Recipe = ProjectRecipe
			if entry.BeamColor == "" && req.BeamColor != nil {
				entry.BeamColor = req.BeamColor(heldBeamColors(store.tasks, slug))
			}
		}
		isBeam := entry.Kind == KindProject && entry.Beam
		switch {
		// A claim writes only the run status: a task or a beam project takes it, and any other project keeps its status.
		case req.Claim != "":
			if entry.Kind != KindTask && !isBeam {
				continue
			}
			claim := req.Claim
			entry.Status = &claim
		// A root-drive write turns a self-driven beam root-driven, and leaves every other entry alone.
		case req.RootDrive:
			if !isBeam || entry.RootDriven {
				continue
			}
			entry.OwnerMachine = ""
			entry.RootDriven = true
		// A root-driven beam records no owner of its own, so it reads the owner of the worktree above it.
		case isBeam && entry.RootDriven && !req.Takeover:
		case isBeam:
			entry.OwnerMachine = req.Machine
			entry.RootDriven = false
		default:
			continue
		}
		written = append(written, slug)
	}
	// The replace set compares recorded owners, never effective ones, and skips the owned-elsewhere check:
	// its names are this machine's former names, whose owners the sweep takes over.
	replaced := func(owner string) bool { return owner != "" && slices.Contains(req.Replace, owner) }
	if replaced(store.primeOwner) {
		store.primeOwner = req.Machine
		written = append(written, OwnerWritePrime)
	}
	for i := range store.tasks {
		entry := &store.tasks[i]
		if entry.Kind == KindProject && entry.Beam && !isDone(*entry) && replaced(entry.OwnerMachine) {
			entry.OwnerMachine = req.Machine
			written = append(written, entry.Slug)
		}
	}
	if registers {
		store.machines, registered = store.machines.apply(registration)
	}
	return written, registered, nil
}

// refuseBeamFlagOverEntrySettings refuses the beam flag on a project slugs names that holds an account or run settings.
// A beam keeps both in its beam.yaml, so the refusal names how to clear them and where to set them.
// A project that is a beam already is left alone.
func refuseBeamFlagOverEntrySettings(tasks []Task, slugs []string) error {
	for _, task := range tasks {
		if task.Kind != KindProject || task.Beam || !slices.Contains(slugs, task.Slug) {
			continue
		}
		var held []string
		if task.Account != "" {
			held = append(held, "account")
		}
		if len(task.RunSettings) > 0 {
			held = append(held, "run_settings")
		}
		if len(held) > 0 {
			return fmt.Errorf("project %q holds %s, which a beam keeps in its beam.yaml; way forward: clear %s with `lym board upsert`, make the beam, then set the values in the beam's beam.yaml with `lym config beam --set <key>=<value>`",
				task.Slug, strings.Join(held, " and "), strings.Join(held, " and "))
		}
	}
	return nil
}

// heldBeamColors returns the colours recorded on the open beam projects among tasks other than slug.
func heldBeamColors(tasks []Task, slug string) []string {
	var held []string
	for _, task := range tasks {
		if task.Slug != slug && task.Kind == KindProject && task.Beam && task.BeamColor != "" && !isDone(task) {
			held = append(held, task.BeamColor)
		}
	}
	return held
}

// ownerWriteMessage returns the commit message of the owner write req.
// It names the machine and the slugs and prime it writes, or the names a replace set takes over when it holds any.
// A root-drive write names the slugs it makes root-driven.
func ownerWriteMessage(req OwnerRequest) string {
	if replaced := slices.DeleteFunc(slices.Clone(req.Replace), func(name string) bool { return name == "" }); len(replaced) > 0 {
		return fmt.Sprintf("board: owner %s replacing %s", req.Machine, strings.Join(replaced, ", "))
	}
	if req.RootDrive {
		return "board: make " + strings.Join(req.Slugs, ", ") + " root-driven"
	}
	subjects := slices.Clone(req.Slugs)
	if req.Prime {
		subjects = append(subjects, OwnerWritePrime)
	}
	return fmt.Sprintf("board: owner %s for %s", req.Machine, strings.Join(subjects, ", "))
}

// settleOwnerWrite judges each name an owner write wrote against owners, the board re-read after its push.
// A name whose owner reads as req.Machine is recorded, and any other is added to lost with the owner that stands.
// A claim records no owner, and neither does a root-driven beam,
// so each stands while the entry's effective owner reads, through the registry, as no other machine.
// lost must not be nil; it is returned as nil when it stays empty.
func settleOwnerWrite(owners Owners, req OwnerRequest, written []string, lost map[string]string) (OwnerWrite, error) {
	here := req.Identity
	if here.Name == "" {
		here = machinename.Identity{Name: req.Machine}
	}
	var recorded []string
	for _, slug := range written {
		standing := owners.Entries[slug].Owner
		switch {
		case slug == OwnerWritePrime:
			standing = owners.Prime
		case req.Claim != "" || owners.Entries[slug].RootDriven:
			effective, err := owners.Effective(slug, parentOfOrPrime(req.ParentOf))
			if err != nil {
				return OwnerWrite{}, fmt.Errorf("entry %q: resolve its owner: %w", slug, err)
			}
			if OwnedElsewhere(effective, owners.Registry, here) {
				lost[slug] = effective
			} else {
				recorded = append(recorded, slug)
			}
			continue
		}
		if standing == req.Machine {
			recorded = append(recorded, slug)
			continue
		}
		lost[slug] = standing
	}
	if len(lost) == 0 {
		lost = nil
	}
	return OwnerWrite{Recorded: recorded, Lost: lost}, nil
}

// boltSkipError returns the error of a pull-first Bolt write whose pull reported skipped and detail, nil for no skip.
// A failed fetch is ErrOwnerOriginUnreachable wrapped with the detail.
// Any other skip is refused, refusal naming the write and detail what stopped the pull.
func boltSkipError(skipped fabriclayout.BoltSkip, detail, refusal string) error {
	switch skipped {
	case "":
		return nil
	case fabriclayout.BoltSkipFetchFailed:
		return fmt.Errorf("%w: %s", ErrOwnerOriginUnreachable, detail)
	default:
		return fmt.Errorf("%s: %s", refusal, detail)
	}
}

// ownerPushError returns the error of a board write's failed push, err being the push's own error.
// A transport failure is ErrOwnerOriginUnreachable.
// Any other failure keeps the commit locally and carries its way forward.
// For a claim, a push origin rejected as not a fast-forward also wraps ErrClaimPushRefused.
func ownerPushError(err error, claim bool) error {
	var failed *fabricengine.PushFailedError
	classified := errors.As(err, &failed)
	if classified && failed.Record.Class == fabriclayout.PushFailureTransport {
		return fmt.Errorf("%w: %w", ErrOwnerOriginUnreachable, err)
	}
	kept := fmt.Errorf("board: the commit was kept locally and not pushed: %w", err)
	if claim && classified && failed.Record.Class == fabriclayout.PushFailureNotFastForward {
		return fmt.Errorf("%w: %w", ErrClaimPushRefused, kept)
	}
	return kept
}

// afterOwnerPush judges the attempt-th push of a board write that returned with no error.
// ahead reports whether the board is still ahead of origin, as when a held lock deferred the push.
// It reports whether to push once more after the retry wait.
// A claim still ahead after its retry stands committed.
// startPusher then asks for the board's background pusher to carry it.
// Any other write still ahead after its retry pushes again, up to ownerPushAttempts pushes in all.
// A deferred push is the board's own pending work, and a burst of board writes ends.
// Still ahead after the last of them, it ends in the returned error, which names the way forward.
// That error wraps ErrPushDeferred.
func afterOwnerPush(attempt int, ahead, claim bool) (retry, startPusher bool, err error) {
	switch {
	case !ahead:
		return false, false, nil
	case attempt < 2:
		return true, false, nil
	case claim:
		return false, true, nil
	case attempt < ownerPushAttempts:
		return true, false, nil
	default:
		return false, false, fmt.Errorf("%w: run `lym board sync`, then re-run the verb", ErrPushDeferred)
	}
}

// sameMachine reports whether the recorded names a and b name one machine.
// Two names an entry resolves to the same id name one machine; other names name one only when they are equal.
func (r Registry) sameMachine(a, b string) bool {
	if a == b {
		return true
	}
	idA, _, foundA := r.Resolve(a)
	idB, _, foundB := r.Resolve(b)
	return foundA && foundB && idA == idB
}

// holdSubjectNames returns the subjects a hold covers, in the hold's order.
func holdSubjectNames(subjects []HoldSubject) []string {
	names := make([]string, len(subjects))
	for i, subject := range subjects {
		names[i] = subject.Subject
	}
	return names
}

// sameSubjectSet reports whether a and b name the same subjects, order ignored.
func sameSubjectSet(a, b []string) bool {
	return slices.Equal(slices.Sorted(slices.Values(a)), slices.Sorted(slices.Values(b)))
}

// otherMachineRefusal refuses a write over the hold of another machine.
// The refusal names that machine and when its hold was written.
func otherMachineRefusal(standing Hold, ownStands bool) *HoldRefusal {
	return &HoldRefusal{
		Reason:     fmt.Sprintf("machine %q holds the hub for an adopt since %s", standing.Machine, standing.At.Format(time.RFC3339)),
		Machine:    standing.Machine,
		OwnStands:  ownStands,
		WayForward: holdWaitWayForward,
	}
}

// adoptAgainWayForward is the way forward that writes the hold again and checks again.
func adoptAgainWayForward(subjects []string) string {
	return "run `lym adopt " + strings.Join(subjects, " ") + "`"
}

// adoptSubjects returns the subjects req adopts: its beam slugs, then RootSubject when the prime is one.
func adoptSubjects(req AdoptRequest) []string {
	subjects := slices.Clone(req.Slugs)
	if req.Prime {
		subjects = append(subjects, RootSubject)
	}
	return subjects
}

// adoptHoldPlan is how an adopt settles the hold: kept as it stands, replaced at index, or appended when index is -1.
type adoptHoldPlan struct {
	hold  Hold
	index int
	kept  bool
}

// planAdoptHold judges the holds that stand on store over the subjects req adopts and returns how the hold is settled.
// registry is the registry as it stands once this machine is registered.
func planAdoptHold(store *Store, registry Registry, req AdoptRequest, subjects []string) (adoptHoldPlan, error) {
	for i, standing := range store.holds {
		if registry.ReadsAsHere(standing.Machine, req.Identity) {
			continue
		}
		if !req.TakeHold {
			return adoptHoldPlan{}, otherMachineRefusal(standing, false)
		}
		held := holdSubjectNames(standing.Subjects)
		if !sameSubjectSet(held, subjects) {
			return adoptHoldPlan{}, &HoldRefusal{
				Reason:     fmt.Sprintf("machine %q holds the hub for an adopt of %s, not of the subjects adopted now", standing.Machine, strings.Join(held, " ")),
				Machine:    standing.Machine,
				WayForward: "run `lym adopt --take-hold " + strings.Join(held, " ") + "`",
			}
		}
		rewritten := standing
		rewritten.Machine, rewritten.At = req.Machine, req.Now
		if standing.Kind == HoldKindAdoptFix && standing.FixMachine == "" {
			rewritten.FixMachine = standing.Machine
		}
		return adoptHoldPlan{hold: rewritten, index: i}, nil
	}
	for i, standing := range store.holds {
		if sameSubjectSet(holdSubjectNames(standing.Subjects), subjects) {
			return adoptHoldPlan{hold: standing, index: i, kept: true}, nil
		}
	}
	if len(store.holds) > 0 {
		held := holdSubjectNames(store.holds[0].Subjects)
		return adoptHoldPlan{}, &HoldRefusal{
			Reason:     fmt.Sprintf("this machine's hold covers %s, not the subjects adopted now", strings.Join(held, " ")),
			WayForward: adoptAgainWayForward(held) + " first",
		}
	}

	hold := Hold{Kind: HoldKindAdopt, Machine: req.Machine, At: req.Now}
	for _, subject := range subjects {
		prior := store.primeOwner
		if subject != RootSubject {
			effective, err := store.effectiveOwner(subject)
			if err != nil {
				return adoptHoldPlan{}, fmt.Errorf("entry %q: resolve its owner: %w", subject, err)
			}
			prior = effective
		}
		hold.Subjects = append(hold.Subjects, HoldSubject{Subject: subject, PriorOwner: prior})
	}
	return adoptHoldPlan{hold: hold, index: -1}, nil
}

// planAdopt sets on store the adopt req asks for over subjects.
// It writes the hold, each subject's owner and this machine's registry entry.
// The hold names each subject's owner before the adopt.
// It returns the subjects whose owner it wrote, OwnerWritePrime for the root, and whether the store changed.
// kept reports that this machine's hold over the same subjects stood already and was kept as it stood.
// A registration the registry refuses returns its *RegistrationError, and a hold in the way its *HoldRefusal.
func planAdopt(store *Store, req AdoptRequest, subjects []string) (written []string, kept, changed bool, err error) {
	registration := Registration{Identity: req.Identity}
	if err := store.machines.Check(registration); err != nil {
		return nil, false, false, err
	}
	registry, _ := store.machines.apply(registration)
	plan, err := planAdoptHold(store, registry, req, subjects)
	if err != nil {
		return nil, false, false, err
	}
	ownerRequest := OwnerRequest{Machine: req.Machine, Identity: req.Identity, Slugs: req.Slugs, Prime: req.Prime, Takeover: true, ParentOf: req.ParentOf}
	written, registered, err := planOwnerWrite(store, ownerRequest, map[string]string{})
	if err != nil {
		return nil, false, false, err
	}
	if plan.kept {
		return written, true, len(written) > 0 || registered, nil
	}
	if plan.index >= 0 {
		store.holds[plan.index] = plan.hold
	} else {
		store.holds = append(store.holds, plan.hold)
	}
	return written, false, true, nil
}

// planFixHold rewrites this machine's hold on store to kind adopt-fix naming fixTask, with FixMachine here's name.
// Each subject's Tries comes from tries, and a subject absent from it keeps its own.
// It returns the hold as written and whether the store changed.
// A hold of another machine is refused naming that machine.
// No hold standing is refused with the adopt of the subjects tries names.
func planFixHold(store *Store, here machinename.Identity, fixTask string, tries map[string]int) (Hold, bool, error) {
	own := -1
	for i, standing := range store.holds {
		if !store.machines.ReadsAsHere(standing.Machine, here) {
			return Hold{}, false, otherMachineRefusal(standing, false)
		}
		if own < 0 {
			own = i
		}
	}
	if own < 0 {
		return Hold{}, false, &HoldRefusal{Reason: "no hold of this machine stands", WayForward: adoptAgainWayForward(slices.Sorted(maps.Keys(tries)))}
	}
	want := store.holds[own]
	want.Kind, want.FixTask, want.FixMachine = HoldKindAdoptFix, fixTask, here.Name
	want.Subjects = slices.Clone(want.Subjects)
	for i, subject := range want.Subjects {
		if count, counted := tries[subject.Subject]; counted {
			want.Subjects[i].Tries = count
		}
	}
	if reflect.DeepEqual(store.holds[own], want) {
		return want, false, nil
	}
	store.holds[own] = want
	return want, true, nil
}

// planClearHold removes this machine's hold from store and returns the subjects it covered and whether a hold stood.
// A hold of another machine is refused naming that machine, with the store unchanged.
func planClearHold(store *Store, here machinename.Identity) (subjects []string, cleared bool, err error) {
	for _, standing := range store.holds {
		if !store.machines.ReadsAsHere(standing.Machine, here) {
			return nil, false, otherMachineRefusal(standing, false)
		}
	}
	if len(store.holds) == 0 {
		return nil, false, nil
	}
	subjects = holdSubjectNames(store.holds[0].Subjects)
	store.holds = nil
	return subjects, true, nil
}

// holdsOf splits the holds of owners into those that read as here and the first hold of another machine.
// other is nil when no other machine's hold stands.
func holdsOf(owners Owners, here machinename.Identity) (own []Hold, other *Hold) {
	for _, hold := range owners.Holds {
		switch {
		case owners.Registry.ReadsAsHere(hold.Machine, here):
			own = append(own, hold)
		case other == nil:
			standing := hold
			other = &standing
		}
	}
	return own, other
}

// settleAdopt judges an adopt over subjects against owners, the board re-read after its push.
// written is the subjects whose owner the adopt wrote, and kept whether this machine's hold stood already.
// It refuses, naming the winner, when another machine's hold stands.
// It refuses the same way when a written subject's owner reads as another machine.
// It refuses with the adopt to run again when this machine's hold over the subjects no longer stands.
func settleAdopt(owners Owners, here machinename.Identity, subjects, written []string, kept bool) (AdoptWrite, error) {
	own, other := holdsOf(owners, here)
	if other != nil {
		return AdoptWrite{}, otherMachineRefusal(*other, len(own) > 0)
	}
	for _, subject := range written {
		standing := owners.Prime
		if subject != OwnerWritePrime {
			standing = owners.Entries[subject].Owner
		}
		if OwnedElsewhere(standing, owners.Registry, here) {
			return AdoptWrite{}, &HoldRefusal{
				Reason:     fmt.Sprintf("machine %q owns %s after the push", standing, subject),
				Machine:    standing,
				OwnStands:  len(own) > 0,
				WayForward: holdWaitWayForward,
			}
		}
	}
	for _, hold := range own {
		if sameSubjectSet(holdSubjectNames(hold.Subjects), subjects) {
			return AdoptWrite{Hold: hold, Kept: kept, Recorded: written}, nil
		}
	}
	return AdoptWrite{}, &HoldRefusal{
		Reason:     "this machine's hold no longer stands after the push",
		OwnStands:  len(own) > 0,
		WayForward: adoptAgainWayForward(subjects),
	}
}

// settleFixHold judges a fix-hold write of want against owners, the board re-read after its push.
// It returns the hold when this machine's hold stands as written.
// Another machine's hold standing is refused naming that machine.
// A hold that does not stand as written is refused with the adopt of want's subjects.
func settleFixHold(owners Owners, here machinename.Identity, want Hold) (Hold, error) {
	own, other := holdsOf(owners, here)
	if other != nil {
		return Hold{}, otherMachineRefusal(*other, len(own) > 0)
	}
	for _, hold := range own {
		if hold.Kind == want.Kind && hold.FixTask == want.FixTask && hold.FixMachine == want.FixMachine && slices.Equal(hold.Subjects, want.Subjects) {
			return hold, nil
		}
	}
	return Hold{}, &HoldRefusal{
		Reason:     fmt.Sprintf("the %s hold of this machine does not stand as written after the push", HoldKindAdoptFix),
		OwnStands:  len(own) > 0,
		WayForward: adoptAgainWayForward(holdSubjectNames(want.Subjects)),
	}
}

// settleClearHold judges the removal of this machine's hold over subjects against owners.
// owners is the board re-read after the removal's push.
// Another machine's hold standing is refused naming that machine.
// This machine's hold still standing is refused with the adopt of subjects.
func settleClearHold(owners Owners, here machinename.Identity, subjects []string) error {
	own, other := holdsOf(owners, here)
	if other != nil {
		return otherMachineRefusal(*other, len(own) > 0)
	}
	if len(own) > 0 {
		return &HoldRefusal{
			Reason:     "this machine's hold still stands after the push",
			OwnStands:  true,
			WayForward: adoptAgainWayForward(subjects),
		}
	}
	return nil
}
