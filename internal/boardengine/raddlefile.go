// raddlefile.go holds the board writes of a raddle run.
// It files a Sketch's approved entries with the raddle store, releases its tasks, and can end the run's entry.
// Every filing moves the dependencies on the run's entry onto the filed parts.

package boardengine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
)

// The staged files of a raddle store directory, beside its store.json.
const (
	raddleProposalFileName     = "proposal.yaml"
	raddleColdProposalFileName = "cold-proposal.yaml"
	raddleRecordFileName       = "decision-record.md"
)

// RaddleFileProducer is the producer half of the run status the Raddle-File row writes on its run's entry.
// The name is duplicated here, since this package imports no recipe package; loomshed's test pins it to its row.
const RaddleFileProducer = "Raddle-File"

// ErrRaddleRecheck is the error a raddle filing wraps when its re-check refuses the write.
// A caller matches it with errors.Is to tell that refusal from a failed write.
var ErrRaddleRecheck = errors.New("the board moved since the raddle proposal was checked")

// ErrRaddleRepointRefused is wrapped by a raddle filing that the board refused.
// The refused part is moving an entry's dependency off the run's entry; the wrapped refusal names the entry.
// A caller matches it with errors.Is to tell that refusal, which no new split settles, from a failed write.
var ErrRaddleRepointRefused = errors.New("the board refuses to move an entry's dependency off the raddle run's entry")

// RaddleEntry is one entry a raddle run files: a task, or the project that groups the run's tasks.
type RaddleEntry struct {
	Slug  string
	Title string
	// Kind is KindTask or KindProject.
	Kind string
	// Labels holds the entry's type label and its module labels; a filed entry never carries the sketch label.
	Labels []string
	// Recipe and Profile are the task's run recipe and run profile; both are empty for a project.
	Recipe  string
	Profile string
	// DependsOn lists the slugs the entry waits on; a slug that is no longer on the board when the entry is filed is dropped.
	// A `<hub shortname>:<slug>` wait on another hub's entry is kept, for the write's check of such waits to judge.
	DependsOn []string
	Body      string
	// Record is the entry's decision record, written as decision-<slug>.md in the write that files the entry.
	Record []byte
}

// RaddleFiling holds the board and store writes that file a Sketch whose raddle proposal was approved.
type RaddleFiling struct {
	// Sketch is the Sketch's slug, which names the store directory, and Created is the Sketch's created stamp.
	Sketch  string
	Created time.Time
	// Project is the Sketch's own project field, the level the entries are filed at; empty for the top level.
	Project string
	// Hash is the hash of the approved proposal.
	Hash string
	// RunEntry is the slug of the raddle run's own entry, which the filing leaves open and which no filed entry depends on.
	RunEntry string
	// ProjectEntry is the new project the run files for the project and beam shapes, nil for the others.
	// Its parts are members of it.
	ProjectEntry *RaddleEntry
	// Parts are the filed tasks, in dependency order: a part depends only on entries on the board or filed before it.
	Parts []RaddleEntry
	// Proposal, ColdProposal and SketchRecord are the staged files.
	// They are stored as proposal.yaml, cold-proposal.yaml and decision-record.md.
	Proposal     []byte
	ColdProposal []byte
	SketchRecord []byte
	// Check is the re-check run inside the write over the entries and the store as they stand; a refusal stops the write.
	Check func(tasks []Task, store RaddleStore) error
	// ReleaseParts has the write release every part that stands under no park.
	// False files every part draft, for a caller that releases them later.
	ReleaseParts bool
}

// releasedFiling is the result of a write that files tasks and may release them in the same write;
// released lists the slugs of those it releases.
// Every dependency such a write moves on an entry the board held is the board's own rewrite, not its session's.
type releasedFiling struct {
	released []string
}

// FileRaddle files the entries of f and its raddle store in one write under the board lock.
// It writes nothing when the store already holds a directory for the Sketch with the filing's created stamp and hash.
// That record is the done marker of the filing.
// When the board already holds every filed entry of the Sketch, it skips the check and the entry writes.
// That is the state a crash or a failed store write leaves after board.json was saved.
// The write then only writes the store.
// Otherwise it runs f.Check, wrapping a refusal in ErrRaddleRecheck.
// It then adds the project and the parts as discussed entries.
// Every open entry that depends on the run's entry is moved onto the filed parts no other part depends on;
// a refusal of that move, such as a run lock on the entry, is wrapped in ErrRaddleRepointRefused.
// Each entry's decision-<slug>.md is written before board.json is saved.
// When the write fails, those record files are removed.
// After the save it writes the store directory, store.json last, so the write leaves its own done marker.
// With f.ReleaseParts the write releases every part that stands under no park,
// and a parked part stays draft until the write that lifts its park releases it;
// without it every part is filed draft.
// A filing with a project and without f.ReleaseParts holds its parts for a beam:
// no lifted park releases one before that project is a beam.
// The run's entry stays open.
// It returns the steps warning of the filing, one line per kind and filed task.
// A line names steps a run's session is refused, or gate calls the hub's gate refuses a run's agents.
// A retry that finds every entry filed returns it too, so a failed store write does not lose it;
// a filing whose done marker is present returns none.
func (b *Board) FileRaddle(f RaddleFiling) (string, error) {
	var recordFiles []string
	var filed []string
	var stepsWarning string
	saved := false
	_, _, err := b.boardCriticalSection(func(store *Store) (any, error) {
		held, err := ReadRaddleStore(b.boardPath)
		if err != nil {
			return nil, err
		}
		if entry, isHeld := held.Holds(f.Sketch); isHeld && entry.Sketch == f.Sketch && entry.Hash == f.Hash && entry.Created.Equal(entryTime(f.Created)) {
			return noWrite{}, nil
		}
		getTask := func(slug string) (Task, bool) { return store.GetTask(slug) }
		if slugs := raddleFilingSlugs(f); raddleFilingHeld(getTask, f.Sketch, slugs) {
			filed = slugs
			stepsWarning = b.filedStepsWarning(store, filed)
			return nil, nil
		}
		if f.Check != nil {
			if err := f.Check(store.Tasks(), held); err != nil {
				return nil, fmt.Errorf("%w: %w", ErrRaddleRecheck, err)
			}
		}

		partProject := f.Project
		if f.ProjectEntry != nil {
			if err := b.fileRaddleEntry(store, f, *f.ProjectEntry, f.Project, &recordFiles); err != nil {
				return nil, err
			}
			filed = append(filed, f.ProjectEntry.Slug)
			partProject = f.ProjectEntry.Slug
		}
		for _, part := range f.Parts {
			if err := b.fileRaddleEntry(store, f, part, partProject, &recordFiles); err != nil {
				return nil, err
			}
			filed = append(filed, part.Slug)
		}
		if err := repointDependents(store, f.RunEntry, raddleSinkParts(f.Parts)); err != nil {
			return nil, err
		}
		stepsWarning = b.filedStepsWarning(store, filed)
		if f.ReleaseParts {
			return releasedFiling{released: unparkedParts(store, f.Parts)}, nil
		}
		return releasedFiling{}, nil
	}, func() error {
		saved = true
		return b.writeRaddleStore(f, filed)
	})
	if err != nil && !saved {
		for _, path := range recordFiles {
			_ = os.Remove(path)
		}
	}
	if err != nil {
		return "", err
	}
	return stepsWarning, nil
}

// fileRaddleEntry adds one filed entry to store as a discussed entry, under project when project is not empty.
// It writes the entry's decision record file and appends the file's path to recordFiles,
// and it stamps the entry's record_body_sha256 with the sha256 of the filed body.
// A dependency on the run's entry or on a slug the store does not hold is dropped;
// a dependency on another hub's entry is kept.
func (b *Board) fileRaddleEntry(store *Store, f RaddleFiling, entry RaddleEntry, project string, recordFiles *[]string) error {
	fields := map[string]any{"slug": entry.Slug, "title": entry.Title, "kind": entry.Kind, "labels": entry.Labels, "body": entry.Body}
	if project != "" {
		fields["project"] = project
	}
	if entry.Recipe != "" {
		fields["recipe"] = entry.Recipe
	}
	if entry.Profile != "" {
		fields["profile"] = entry.Profile
	}
	var dependsOn []string
	for _, dep := range entry.DependsOn {
		_, onBoard := store.index(dep)
		_, _, foreign := ParseForeignRef(dep)
		if (onBoard || foreign) && dep != f.RunEntry {
			dependsOn = append(dependsOn, dep)
		}
	}
	if len(dependsOn) > 0 {
		fields["depends_on"] = dependsOn
	}
	if _, err := store.UpsertTask(fields); err != nil {
		return fmt.Errorf("file entry %q: %w", entry.Slug, err)
	}

	name := DecisionFileName(entry.Slug)
	if err := fsx.AtomicWrite(b.boardPath, name, string(entry.Record)); err != nil {
		return fmt.Errorf("write decision record %s: %w", name, err)
	}
	*recordFiles = append(*recordFiles, filepath.Join(b.boardPath, name))
	i, _ := store.index(entry.Slug)
	store.tasks[i].Discussed = true
	store.tasks[i].RecordBodySHA256 = bodySHA256(store.tasks[i].Body)
	return nil
}

// filedStepsWarning returns the steps warning of the filed entries of store, one line per kind and warning task.
func (b *Board) filedStepsWarning(store *Store, filed []string) string {
	var tasks []Task
	for _, slug := range filed {
		if task, found := store.GetTask(slug); found {
			tasks = append(tasks, task)
		}
	}
	return addedStepsWarnings(nil, tasks, b.stepsWarning)
}

// unparkedParts returns, in filed order, the slug of every part of parts that stands under no park in store.
func unparkedParts(store *Store, parts []RaddleEntry) []string {
	parks := NewParks(store.tasks)
	var slugs []string
	for _, part := range parts {
		if _, parkedBy := parks.Of(part.Slug); parkedBy == "" {
			slugs = append(slugs, part.Slug)
		}
	}
	return slugs
}

// releaseUnparkedRaddleParts releases each raddle-filed draft task whose park the write from loaded to after lifts.
// Such a task is a draft in both with no release stamp in either.
// It stands under a park in loaded and under none in after, and store lists it as filed.
// A released task keeps its stamp, so one set back to draft stays draft.
// A part held for a beam stays draft while its filing's project is no beam in after.
// So none starts before its beam exists.
// It returns the released slugs in after's order.
// A raddle filing holds a part under a park draft, since the board refuses to release a parked task,
// so the write that lifts the park releases the part in the filing's place.
// While the store is unreadable, a write that lifts a park over a never-released draft task is refused.
// The refusal wraps storeErr, since whether the write owes a release cannot be judged.
func releaseUnparkedRaddleParts(loaded, after []Task, store RaddleStore, storeErr error) ([]string, error) {
	loadedBySlug := make(map[string]Task, len(loaded))
	for _, task := range loaded {
		loadedBySlug[task.Slug] = task
	}
	loadedParks, afterParks := NewParks(loaded), NewParks(after)
	var released []string
	for i, task := range after {
		before, existed := loadedBySlug[task.Slug]
		if task.Kind != KindTask || !isDraft(task) || !task.Released.IsZero() || !existed || !isDraft(before) || !before.Released.IsZero() {
			continue
		}
		if _, parkedBy := loadedParks.Of(task.Slug); parkedBy == "" {
			continue
		}
		if _, parkedBy := afterParks.Of(task.Slug); parkedBy != "" {
			continue
		}
		if storeErr != nil {
			return nil, fmt.Errorf("the park over draft task %q cannot be lifted while the raddle store is unreadable, "+
				"since the store decides whether the lift releases the task: %w", task.Slug, storeErr)
		}
		entry, held := store.Holds(task.Slug)
		if !held || !slices.Contains(entry.Filed, task.Slug) {
			continue
		}
		isProjectBeam := func(other Task) bool { return other.Slug == entry.Project && other.Beam }
		if entry.HeldForBeam && !slices.ContainsFunc(after, isProjectBeam) {
			continue
		}
		after[i].Status = nil
		released = append(released, task.Slug)
	}
	return released, nil
}

// releaseReplayedRaddleParts releases each raddle-filed draft task whose park a board replay lifted.
// It stamps each release with now.
// The park lift and the filing may each come from either side of the replay,
// so a task counts as parked before when origin's pre-replay entries or the commit's entries put it under a park.
// A park on the commit's side counts only when the commit's parent held it.
// A park the commit adds may not land, and then it lifts nothing.
// after is the board the replay leaves, changed in place.
// The raddle store is read from boardDir, where the replay has already applied the commit's store files.
// It returns the released slugs.
// A lifted park over such a task while the store is unreadable releases nothing.
// It returns the read error wrapped then.
func releaseReplayedRaddleParts(origin, parent, commit, after []Task, boardDir string, now time.Time) ([]string, error) {
	store, storeErr := ReadRaddleStore(boardDir)
	parentParked := make(map[string]string, len(parent))
	for _, task := range parent {
		parentParked[task.Slug] = task.Parked
	}
	commitBefore := cloneTasks(commit)
	for i := range commitBefore {
		if parentParked[commitBefore[i].Slug] == "" {
			commitBefore[i].Parked = ""
		}
	}
	var released []string
	for _, loaded := range [][]Task{origin, commitBefore} {
		slugs, err := releaseUnparkedRaddleParts(loaded, after, store, storeErr)
		if err != nil {
			return nil, err
		}
		released = append(released, slugs...)
	}
	stamp := entryTime(now)
	for i := range after {
		if slices.Contains(released, after[i].Slug) {
			after[i].Released = stamp
		}
	}
	return released, nil
}

// ReleaseRaddleParts releases, in one write, every draft task among slugs that stands under no park.
// A raddle filing that holds its tasks draft until its project is made a beam releases them through it.
// It writes nothing when no such task is left, so a retry after a landed release is a no-op.
func (b *Board) ReleaseRaddleParts(slugs []string) error {
	_, _, err := b.boardCriticalSection(func(store *Store) (any, error) {
		parks := NewParks(store.tasks)
		released := false
		for _, slug := range slugs {
			i, found := store.index(slug)
			if !found || !isDraft(store.tasks[i]) {
				continue
			}
			if _, parkedBy := parks.Of(slug); parkedBy != "" {
				continue
			}
			store.tasks[i].Status = nil
			released = true
		}
		if !released {
			return noWrite{}, nil
		}
		return nil, nil
	}, nil)
	return err
}

// raddleSinkParts returns, in filed order, the slug of every part no other part depends on.
func raddleSinkParts(parts []RaddleEntry) []string {
	var sinks []string
	for _, part := range parts {
		dependedOn := slices.ContainsFunc(parts, func(other RaddleEntry) bool { return slices.Contains(other.DependsOn, part.Slug) })
		if !dependedOn {
			sinks = append(sinks, part.Slug)
		}
	}
	return sinks
}

// repointDependents moves every open entry's dependency on runEntry onto sinks, in place.
// Each entry keeps its other dependencies in their order and names each slug once.
// An open raddle task only drops its dependency on runEntry, since a raddle task takes no new wait.
// A dependent a run holds, or one the board refuses as written, refuses the move with ErrRaddleRepointRefused naming it.
func repointDependents(store *Store, runEntry string, sinks []string) error {
	for i, task := range store.tasks {
		if task.Slug == runEntry || isDone(task) || !slices.Contains(task.DependsOn, runEntry) {
			continue
		}
		if RunHolds(task) {
			return fmt.Errorf("%w: %w", ErrRaddleRepointRefused, &RunLockedError{Slug: task.Slug, Status: *task.Status})
		}
		replacement := sinks
		if task.Kind == KindTask && task.Recipe == shedrun.RecipeRaddle {
			replacement = nil
		}
		incoming := task
		incoming.DependsOn = repointedDependencies(task.DependsOn, runEntry, replacement)
		if err := store.validateWrite(store.tasks, incoming); err != nil {
			return fmt.Errorf("%w: entry %q: %w", ErrRaddleRepointRefused, task.Slug, err)
		}
		store.tasks[i] = incoming
	}
	return nil
}

// repointedDependencies returns dependsOn with runEntry replaced, in its place, by sinks, naming each slug once.
func repointedDependencies(dependsOn []string, runEntry string, sinks []string) []string {
	var repointed []string
	for _, dep := range dependsOn {
		replacement := []string{dep}
		if dep == runEntry {
			replacement = sinks
		}
		for _, slug := range replacement {
			if !slices.Contains(repointed, slug) {
				repointed = append(repointed, slug)
			}
		}
	}
	return repointed
}

// writeRaddleStore writes the staged files of f's store directory, then its store.json.
// store.json records the filed slugs and is the done marker.
func (b *Board) writeRaddleStore(f RaddleFiling, filed []string) error {
	dir := RaddleStoreDir(b.boardPath, f.Sketch)
	staged := []struct {
		name    string
		content []byte
	}{
		{raddleProposalFileName, f.Proposal},
		{raddleColdProposalFileName, f.ColdProposal},
		{raddleRecordFileName, f.SketchRecord},
	}
	for _, file := range staged {
		if err := fsx.AtomicWrite(dir, file.name, string(file.content)); err != nil {
			return fmt.Errorf("write raddle store file %s: %w", file.name, err)
		}
	}
	record := RaddleStoreEntry{Created: entryTime(f.Created), Hash: f.Hash, Filed: filed}
	if f.ProjectEntry != nil {
		record.Project = f.ProjectEntry.Slug
		record.HeldForBeam = !f.ReleaseParts
	}
	path := filepath.Join(dir, raddleStoreFileName)
	lockPath := lock.TrackedLockPath(b.boardPath, "raddle-"+f.Sketch+"-"+raddleStoreFileName+swapLockSuffix)
	if err := state.WriteJSON(path, lockPath, record); err != nil {
		return fmt.Errorf("write raddle store file %s: %w", raddleStoreFileName, err)
	}
	return nil
}

// RaddlePartBodyPrefix returns the text a filed part's body begins with, which names the Sketch the part is filed from.
func RaddlePartBodyPrefix(sketch string) string {
	return fmt.Sprintf("Filed from the Sketch `%s`", sketch)
}

// RaddleProjectBodyPrefix returns the text a filed project's body begins with.
// The text names the Sketch whose entries the project groups.
func RaddleProjectBodyPrefix(sketch string) string {
	return fmt.Sprintf("Groups the entries filed from the Sketch `%s`", sketch)
}

// raddleFilingSlugs returns the slug of the filing's project, when it has one, followed by the slug of each part.
func raddleFilingSlugs(f RaddleFiling) []string {
	var slugs []string
	if f.ProjectEntry != nil {
		slugs = append(slugs, f.ProjectEntry.Slug)
	}
	for _, part := range f.Parts {
		slugs = append(slugs, part.Slug)
	}
	return slugs
}

// isRaddleFiledFrom reports whether task is a discussed entry whose body marks it as filed from the Sketch named sketch.
func isRaddleFiledFrom(task Task, sketch string) bool {
	return task.Discussed && (strings.HasPrefix(task.Body, RaddlePartBodyPrefix(sketch)) || strings.HasPrefix(task.Body, RaddleProjectBodyPrefix(sketch)))
}

// raddleFilingHeld reports whether get finds every slug of slugs as an entry filed from the Sketch named sketch.
// With no slugs it reports false.
func raddleFilingHeld(get func(slug string) (Task, bool), sketch string, slugs []string) bool {
	if len(slugs) == 0 {
		return false
	}
	for _, slug := range slugs {
		task, found := get(slug)
		if !found || !isRaddleFiledFrom(task, sketch) {
			return false
		}
	}
	return true
}

// HoldsRaddleFiling reports whether the board holds every slug of slugs as a discussed entry.
// Each such entry's body must mark it as filed from the Sketch named sketch.
// A retry uses it to tell a filing whose board write landed from one that did not.
// With no slugs it reports false, and it returns an error when a board read fails.
func (b *Board) HoldsRaddleFiling(sketch string, slugs []string) (bool, error) {
	if len(slugs) == 0 {
		return false, nil
	}
	for _, slug := range slugs {
		task, found, err := b.GetTask(slug)
		if err != nil {
			return false, err
		}
		if !found || !isRaddleFiledFrom(task, sketch) {
			return false, nil
		}
	}
	return true, nil
}

// EndRaddleEntry marks the entry slug done in one write.
// The run lock admits the write since status is no scope.
// It writes nothing for an absent or done entry.
func (b *Board) EndRaddleEntry(slug string) error {
	_, _, err := b.boardCriticalSection(func(store *Store) (any, error) {
		i, found := store.index(slug)
		if !found || isDone(store.tasks[i]) {
			return noWrite{}, nil
		}
		done := StatusDone
		store.tasks[i].Status = &done
		clearEndedRunFacts(&store.tasks[i])
		return nil, nil
	}, nil)
	return err
}
