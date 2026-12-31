// ownerplan.go holds the decisions of the owner write, its registration and the adopt hold's setters, none doing I/O.
// Plan functions work on a loaded Store in memory, and settle functions judge the owners re-read after a push.
// Which push outcomes become errors is decided here too.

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
// When req.Identity has an ID, the machine is registered in the same change.
// It returns the names it wrote, OwnerWritePrime among them, the draft tasks a claim left alone,
// and whether the registry changed.
// Unless req.Takeover is set, an entry that another machine owns is left alone and added to lost with that owner.
// A refused registration or beam flag leaves store unchanged.
// With req.Beam set, no named project that is not yet a beam may hold an account or run settings.
func planOwnerWrite(store *Store, req OwnerRequest, lost map[string]string) (written, drafts []string, registered bool, err error) {
	registration := Registration{Identity: req.Identity}
	registers := req.Identity.ID != ""
	if registers {
		if err := store.machines.Check(registration); err != nil {
			return nil, nil, false, err
		}
	}
	here := req.Identity
	if here.Name == "" {
		here = machinename.Identity{Name: req.Machine}
	}
	if req.Beam {
		if err := refuseBeamFlagOverEntrySettings(store.tasks, req.Slugs); err != nil {
			return nil, nil, false, err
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
			return nil, nil, false, fmt.Errorf("entry %q: resolve its owner: %w", slug, err)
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
		case req.Claim != "":
			if entry.Kind != KindTask && !isBeam {
				continue
			}
			if isDraftTask(*entry) {
				drafts = append(drafts, slug)
				continue
			}
			claim := req.Claim
			entry.Status = &claim
		case req.RootDrive:
			if !isBeam || entry.RootDriven {
				continue
			}
			entry.OwnerMachine = ""
			entry.RootDriven = true
		// A root-driven beam records no owner of its own, so it reads the owner of the worktree above it.
		case isBeam && entry.RootDriven && !req.Takeover && !req.SelfDriven:
		case isBeam:
			entry.OwnerMachine = req.Machine
			entry.RootDriven = false
		default:
			continue
		}
		written = append(written, slug)
	}
	// The replace names are this machine's former names, whose recorded owners are taken over.
	// They match recorded owners, never effective ones, and skip the owned-elsewhere check.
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
	return written, drafts, registered, nil
}

// refuseBeamFlagOverEntrySettings checks that the projects in slugs can take the beam flag,
// given their account and run settings.
// A beam keeps its account and run settings in its beam.yaml, so a project already a beam is not checked.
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

// settleOwnerWrite judges the names written against owners, the board re-read after its push.
// It returns the OwnerWrite that records the names that stand with this machine and reports the others in lost, each with the owner that stands.
// A claim or a root-driven beam is judged by its effective owner, and any other name by its recorded owner.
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
// owed reports whether origin still lacks the write's commit, such as after a held lock deferred the push.
// retry reports whether to push once more.
// startPusher reports whether the commit is handed to the background pusher.
// A claim still owed after its retry is handed over and stands committed.
// Any other write still owed is pushed again, up to ownerPushAttempts pushes in all;
// after the last of them it is handed over with an error wrapping ErrPushDeferred, which names the way forward.
func afterOwnerPush(attempt int, owed, claim bool) (retry, startPusher bool, err error) {
	switch {
	case !owed:
		return false, false, nil
	case attempt < 2:
		return true, false, nil
	case claim:
		return false, true, nil
	case attempt < ownerPushAttempts:
		return true, false, nil
	default:
		return false, true, fmt.Errorf("%w: run `lym board sync`, then re-run the verb", ErrPushDeferred)
	}
}

// sameMachine reports whether the recorded names a and b name one machine.
// Two names that resolve to the same id name one machine.
// Other names name one machine only when they are equal.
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

// otherMachineRefusal returns the refusal of a write over the hold of another machine.
// The refusal names that machine and when its hold was written.
func otherMachineRefusal(standing Hold, ownStands bool) *HoldRefusal {
	return &HoldRefusal{
		Reason:     fmt.Sprintf("machine %q holds the hub for an adopt since %s", standing.Machine, standing.At.Format(time.RFC3339)),
		Machine:    standing.Machine,
		OwnStands:  ownStands,
		WayForward: holdWaitWayForward,
	}
}

// adoptAgainWayForward returns the way forward of running the adopt over subjects again.
func adoptAgainWayForward(subjects []string) string {
	return "run `" + AdoptCommand(subjects) + "`"
}

// adoptSubjects returns the subjects req adopts: its beam slugs, then the root subject when the prime is one.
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
// A landed subject counts neither among the subjects nor in a hold.
// A hold with no other subject left is replaced by a new one, another machine's only when req.TakeHold is set.
// registry is the registry as it stands once this machine is registered.
func planAdoptHold(store *Store, registry Registry, req AdoptRequest, subjects []string) (adoptHoldPlan, error) {
	owners := ownersOf(store.primeOwner, store.tasks)
	owners.Holds = store.holds
	holds := owners.withOpenHolds().Holds
	open := owners.OpenSubjects(subjects)
	if len(open) == 0 {
		return adoptHoldPlan{}, &HoldRefusal{
			Reason:     fmt.Sprintf("%s landed already, so there is nothing to adopt", strings.Join(subjects, " ")),
			WayForward: "name an open beam or `root`, which `lym board list` shows",
		}
	}
	subjects = open

	for i, standing := range holds {
		if registry.ReadsAsHere(standing.Machine, req.Identity) {
			continue
		}
		if !req.TakeHold {
			return adoptHoldPlan{}, otherMachineRefusal(standing, false)
		}
		held := holdSubjectNames(standing.Subjects)
		if len(held) == 0 {
			continue
		}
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
	for i, standing := range holds {
		if sameSubjectSet(holdSubjectNames(standing.Subjects), subjects) {
			return adoptHoldPlan{hold: standing, index: i, kept: true}, nil
		}
	}
	index := -1
	for i, standing := range holds {
		if held := holdSubjectNames(standing.Subjects); len(held) > 0 {
			return adoptHoldPlan{}, &HoldRefusal{
				Reason:     fmt.Sprintf("this machine's hold covers %s, not the subjects adopted now", strings.Join(held, " ")),
				WayForward: adoptAgainWayForward(held) + " first",
			}
		}
		index = i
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
	return adoptHoldPlan{hold: hold, index: index}, nil
}

// planAdopt sets on store the adopt req asks for over subjects.
// It writes the hold, the owner of each subject and this machine's registry entry.
// The hold records each subject's owner from before the adopt.
// It returns the subjects whose owner it wrote, OwnerWritePrime for the root, and whether the store changed.
// kept reports that this machine's hold over the same subjects already stood and was kept as it was.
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
	primeBefore, tasksBefore := store.primeOwner, cloneTasks(store.tasks)
	written, _, registered, err := planOwnerWrite(store, ownerRequest, map[string]string{})
	if err != nil {
		return nil, false, false, err
	}
	if plan.kept {
		// written also names each owner that already stood, so it does not tell whether one moved.
		moved := store.primeOwner != primeBefore || !reflect.DeepEqual(store.tasks, tasksBefore)
		return written, true, moved || registered, nil
	}
	if plan.index >= 0 {
		store.holds[plan.index] = plan.hold
	} else {
		store.holds = append(store.holds, plan.hold)
	}
	return written, false, true, nil
}

// planFixHold rewrites this machine's hold on store to kind adopt-fix naming fixTask, with FixMachine here's name.
// Each subject's Tries comes from tries,
// and a subject absent from it keeps its own.
// A landed subject leaves the hold.
// It returns the hold as written and whether the store changed.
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
	want := ownersOf(store.primeOwner, store.tasks).openHold(store.holds[own])
	want.Kind, want.FixTask, want.FixMachine = HoldKindAdoptFix, fixTask, here.Name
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

// planClearHold removes this machine's hold from store.
// It returns the subjects the hold covered that have not landed, and whether a hold stood.
func planClearHold(store *Store, here machinename.Identity) (subjects []string, cleared bool, err error) {
	for _, standing := range store.holds {
		if !store.machines.ReadsAsHere(standing.Machine, here) {
			return nil, false, otherMachineRefusal(standing, false)
		}
	}
	if len(store.holds) == 0 {
		return nil, false, nil
	}
	subjects = ownersOf(store.primeOwner, store.tasks).OpenSubjects(holdSubjectNames(store.holds[0].Subjects))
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
// The holds of owners must cover no landed subject.
// It returns the AdoptWrite of this machine's hold over the subjects that have not landed.
// Its Kept reports whether that hold stood already,
// and its Recorded is the subjects written.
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
	subjects = owners.OpenSubjects(subjects)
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
// The holds of owners must cover no landed subject.
// It returns this machine's hold when it stands as written, less the landed subjects.
func settleFixHold(owners Owners, here machinename.Identity, want Hold) (Hold, error) {
	want = owners.openHold(want)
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

// settleClearHold judges the removal of this machine's hold over subjects against owners, the board re-read after the removal's push.
// It returns nil when no hold stands.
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
