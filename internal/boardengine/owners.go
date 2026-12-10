// owners.go — the owner records of a board.json and the effective owner of an entry.
//
// An entry's owner is the machine that may start, resume and land its run;
// ParseOwners reads the records from board bytes, and Effective resolves the owner an entry reads as.

package boardengine

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"

	"github.com/Knatte18/loomyard/internal/machinename"
)

// EntryOwnedElsewhere reports whether another machine owns the entry slug, as the machine here judges it.
// An entry the board does not hold yet reads as owned by the owner of project when the board holds that.
// Otherwise it reads as owned by the owner of the prime.
// An owner of "" is no other machine's, and so is every entry of a board directory that does not exist yet.
func (b *Board) EntryOwnedElsewhere(slug, project string, here machinename.Identity) (bool, error) {
	if _, err := os.Stat(b.boardPath); os.IsNotExist(err) {
		return false, nil
	}
	store, err := b.loadStore()
	if err != nil {
		return false, err
	}
	owner := store.primeOwner
	switch {
	case store.hasEntry(slug):
		owner, err = store.effectiveOwner(slug)
	case project != "" && store.hasEntry(project):
		owner, err = store.effectiveOwner(project)
	}
	if err != nil {
		return false, fmt.Errorf("entry %q: resolve its owner: %w", slug, err)
	}
	return OwnedElsewhere(owner, store.machines, here), nil
}

// hasEntry reports whether the store holds an entry of slug.
func (s *Store) hasEntry(slug string) bool {
	_, found := s.GetTask(slug)
	return found
}

// RootSubject is what `lym adopt` takes to move the ownership of the root project.
// The board's prime owner records that project.
const RootSubject = "root"

// ProjectRecipe is the recipe of a beam project's run, the only recipe a project carries.
const ProjectRecipe = "pawl"

// OwnerEntry is what the owner rules read of one board entry.
type OwnerEntry struct {
	// Owner is the recorded owner machine of a beam project, empty when none is recorded and for every other entry.
	Owner string
	// IsTask reports whether the entry is a task and not a note or a project.
	IsTask bool
	// IsProject reports whether the entry is a project.
	IsProject bool
	// Beam reports whether the entry is marked as a beam.
	Beam bool
	// BeamColor is the colour a beam project records, empty when none is recorded and for every other entry.
	BeamColor string
	// RootDriven reports whether the entry is a beam project marked root-driven, which records no owner of its own.
	RootDriven bool
	// Done reports whether the entry is marked done.
	Done bool
	// RunHeld reports whether a run status stands on the entry; it does not change whose owner the entry reads.
	RunHeld bool
}

// isBeamProject reports whether the entry is a project that is a beam.
func (e OwnerEntry) isBeamProject() bool {
	return e.IsProject && e.Beam
}

// Owners is the owner records of one board.json: the hub's prime owner and each entry's owner facts by slug.
// The zero value is a board with no prime owner and no entry.
type Owners struct {
	// Prime is the machine that owns the hub's prime, empty when none is recorded.
	Prime string
	// Entries maps a slug to its owner facts.
	Entries map[string]OwnerEntry
	// Registry is the board's machine registry, empty when none is recorded.
	Registry Registry
	// Holds is the board's adopt holds, empty when none stands.
	Holds []Hold
}

// ParseOwners decodes board.json bytes into Owners.
// Empty input is a board with no entry, and undecodable input is an error.
func ParseOwners(boardJSON []byte) (Owners, error) {
	if len(bytes.TrimSpace(boardJSON)) == 0 {
		return Owners{}, nil
	}
	tasks, err := ParseBoardTasks(boardJSON)
	if err != nil {
		return Owners{}, err
	}
	var record struct {
		PrimeOwner string   `json:"prime_owner"`
		Machines   Registry `json:"machines"`
		Holds      []Hold   `json:"holds"`
	}
	if err := json.Unmarshal(boardJSON, &record); err != nil {
		return Owners{}, fmt.Errorf("read prime_owner, machines and holds: %w", err)
	}
	owners := ownersOf(record.PrimeOwner, tasks)
	owners.Registry, owners.Holds = record.Machines, record.Holds
	return owners, nil
}

// ownersOf builds the Owners of a board holding tasks and recording primeOwner.
// Only a beam project's recorded owner is read, so a stray owner recorded on any other entry is never judged.
func ownersOf(primeOwner string, tasks []Task) Owners {
	owners := Owners{Prime: primeOwner, Entries: make(map[string]OwnerEntry, len(tasks))}
	for _, task := range tasks {
		entry := OwnerEntry{
			IsTask:    task.Kind == KindTask,
			IsProject: task.Kind == KindProject,
			Beam:      task.Beam,
			Done:      isDone(task),
			RunHeld:   IsRunStatus(task.Status),
		}
		if entry.isBeamProject() {
			entry.Owner = task.OwnerMachine
			entry.BeamColor = task.BeamColor
			entry.RootDriven = task.RootDriven
		}
		owners.Entries[task.Slug] = entry
	}
	return owners
}

// parentOfOrPrime returns parentOf, or a resolver that reads every parent as the prime when parentOf is nil.
func parentOfOrPrime(parentOf func(slug string) (string, error)) func(slug string) (string, error) {
	if parentOf != nil {
		return parentOf
	}
	return func(string) (string, error) { return "", nil }
}

// effectiveOwner returns the owner the entry slug reads as over the store's own entries and prime owner.
func (s *Store) effectiveOwner(slug string) (string, error) {
	return ownersOf(s.primeOwner, s.tasks).Effective(slug, parentOfOrPrime(s.parentOf))
}

// checkOwnerPayload judges the owner_machine key of an upsert payload against the entry's effective owner.
// A value equal to it is a no-op and is dropped from fields;
// any other value is refused, since an upsert never writes an owner.
// A payload without the key passes untouched.
func checkOwnerPayload(s *Store, fields map[string]any) error {
	value, carried := fields["owner_machine"]
	if !carried {
		return nil
	}
	slug, _ := fields["slug"].(string)
	effective, err := s.effectiveOwner(slug)
	if err != nil {
		return fmt.Errorf("entry %q: resolve its owner: %w", slug, err)
	}
	if proposed, isString := value.(string); isString && proposed == effective {
		delete(fields, "owner_machine")
		return nil
	}
	subject, err := ownersOf(s.primeOwner, s.tasks).AdoptSubject(slug, parentOfOrPrime(s.parentOf))
	if err != nil {
		return fmt.Errorf("entry %q: resolve what adopt takes: %w", slug, err)
	}
	return fmt.Errorf("entry %q is owned by %q, and an upsert never changes an owner: run `lym adopt %s` from this machine's prime to take it over", slug, effective, subject)
}

// Effective returns the owner machine the entry slug reads as, where "" means owned by no other machine.
// A slug the board does not hold reads as "".
// A beam project reads its recorded owner, else its parent's;
// every other entry reads its parent's owner, and a task or grouping project records none.
// parentOf names the slug of the entry's parent pair, or "" for the root, whose owner is the prime owner;
// an error from it is returned.
func (o Owners) Effective(slug string, parentOf func(slug string) (string, error)) (string, error) {
	entry, held := o.Entries[slug]
	if !held {
		return "", nil
	}
	if entry.isBeamProject() && entry.Owner != "" {
		return entry.Owner, nil
	}
	parent, err := parentOf(slug)
	if err != nil {
		return "", err
	}
	if parent == "" {
		return o.Prime, nil
	}
	return o.Effective(parent, parentOf)
}

// AdoptSubject returns what `lym adopt` takes to move the ownership of the entry slug:
// the slug itself for a self-driven beam project, else the nearest self-driven beam project above it, else RootSubject.
// An open root-driven beam records no owner and moves with the worktree above it.
// So it and every entry under it take the subject above it.
// A slug the board does not hold is its own subject.
// parentOf names the entry's parent slug, or "" for the root, and an error from it is returned.
func (o Owners) AdoptSubject(slug string, parentOf func(slug string) (string, error)) (string, error) {
	entry, held := o.Entries[slug]
	if !held || (entry.isBeamProject() && !(entry.RootDriven && !entry.Done)) {
		return slug, nil
	}
	parent, err := parentOf(slug)
	if err != nil {
		return "", err
	}
	if parent == "" {
		return RootSubject, nil
	}
	return o.AdoptSubject(parent, parentOf)
}

// OwnedElsewhere reports whether owner names a machine other than here, reading the name through registry.
// An owner recorded under a former name of the machine here reads as here; an empty owner is owned by no other machine.
func OwnedElsewhere(owner string, registry Registry, here machinename.Identity) bool {
	return owner != "" && !registry.ReadsAsHere(owner, here)
}
