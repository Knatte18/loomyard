// dobbytriage.go fills the seams of every dobby's triage over a hub:
// the board's notes with their triage reading, the dobby's own level and its triage agent.

package beamcli

import (
	"cmp"
	"fmt"
	"slices"
	"sync"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubboard"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pairteardown"
	"github.com/Knatte18/loomyard/internal/runfsm"
	"github.com/Knatte18/loomyard/internal/runprofile"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// hubTriageDeps fills the triage seams of the dobby of worktree over the hub of prime, all but Post.
// beam is the dobby's beam slug, the empty slug for the prime's.
// Its triage agent runs in worktree.
// Each read of the notes reads the board's label vocabulary, its default recipe and the run profiles through worktree.
func hubTriageDeps(prime, worktree *lymcwd.Location, beam, boardDir string) dobbyengine.TriageDeps {
	var reads logger.EpisodeSet
	return dobbyengine.TriageDeps{
		Notes: func() ([]dobbyengine.NoteView, error) { return readTriageNotes(prime, worktree, boardDir, &reads) },
		Level: autonomyReader(prime, beam),
		Agent: dobbyTriageAgentDeps(worktree),
	}
}

// TriageNotes reads every open note on the board of prime's hub with its triage reading.
// It reads them as the dobby of worktree does.
// A note whose chain does not read is logged and marked ChainUnread.
func TriageNotes(prime, worktree *lymcwd.Location) ([]dobbyengine.NoteView, error) {
	var reads logger.EpisodeSet
	return readTriageNotes(prime, worktree, fabriclayout.BoardDir(prime.HubPath), &reads)
}

// readTriageNotes reads every open note on the board at boardDir with its triage reading.
// It reads the board's label vocabulary, its default recipe and the run profiles through worktree.
// A failed read of a note's chain, a filing run or its profile is logged once per episode in reads.
func readTriageNotes(prime, worktree *lymcwd.Location, boardDir string, reads *logger.EpisodeSet) ([]dobbyengine.NoteView, error) {
	cfg, err := boardengine.LoadConfig(fabricengine.ConfigDirs(worktree), "board")
	if err != nil {
		return nil, fmt.Errorf("load the board config for the notes' module labels: %w", err)
	}
	isDriverRun := driverRunMatcher(fabricengine.ConfigDirs(worktree), cfg.DefaultRecipe)
	return triageNotes(prime, boardDir, cfg.Vocabulary(), cfg.BundledFixesProject, isDriverRun, reads)
}

// triageNotes reads every open note on the board at boardDir, whatever its labels.
// It leaves out a recurring note, whose work is the tasks it files.
// Each note carries the beam it belongs to and its labels, its module labels being those vocabulary reports as no type.
// It carries its touches and the open tasks that overlap it.
// Those tasks run or stand released and do not wait on it or its project.
// A released enhancement that is to wait on the note, a bug, stands apart from those the note's task waits on.
// A started run is judged by its own paths.
// It also carries the beam.autonomy, cell overrides and triage settings its board chain resolves to.
// It carries the autonomy reading of the project bundledFixes names, the empty slug naming none.
// It carries its issues, whether a driver run's agent filed it, and whether that run is still in flight too.
// A filer counts as a driver run's agent when isDriverRun reports its task and that task's run reads or holds no status.
// A chain that does not read is logged once per episode in reads and marks the note ChainUnread.
// A filing run or its profile that does not read is logged there the same way.
func triageNotes(prime *lymcwd.Location, boardDir string, vocabulary boardengine.Vocabulary, bundledFixes string, isDriverRun func(boardengine.Task) (bool, error), reads *logger.EpisodeSet) ([]dobbyengine.NoteView, error) {
	tasks, err := boardengine.ReadTasks(boardDir)
	if err != nil {
		return nil, err
	}
	parks := boardengine.NewParks(tasks)
	inFlight := filingRunsInFlight(prime, tasks, isDriverRun, reads)
	bundledReading := bundledFixesReading(prime, tasks, bundledFixes, reads)
	goals := boardengine.NewGoals(tasks)
	dependencies := boardengine.NewDependencies(tasks)
	waitsOn := dependencies.WaitEdges()
	expectedPaths := expectedPathsReader(prime)
	var notes []dobbyengine.NoteView
	for _, task := range tasks {
		if !noteTriaged(noteFacts{kind: task.Kind, status: task.Status, recur: task.Recur}) {
			continue
		}
		level := dobbyengine.AutonomyOff
		var triage dobbyengine.TriageSetting
		var cells dobbyengine.AutonomyCells
		chain, err := hubgeom.TaskSettingChainFromBoard(prime, tasks, task.Slug)
		if err == nil {
			cells = dobbyengine.LookupAutonomyCells(chain)
			if level, err = dobbyengine.LookupAutonomy(chain); err == nil {
				triage, err = dobbyengine.LookupTriage(chain)
			}
		}
		if err != nil {
			reads.Fail(task.Slug, "beamcli: a note's triage settings do not read, so the triage leaves it out", "note", task.Slug, "error", err)
		} else {
			reads.Recover(task.Slug, "beamcli: a note's triage settings read again", "note", task.Slug)
		}
		_, parkedBy := parks.Of(task.Slug)
		var overlapping []boardengine.Task
		for _, other := range tasks {
			startable := boardengine.IsRunStatus(other.Status) || boardengine.IsEmptyStatus(other.Status)
			if other.Kind != boardengine.KindTask || !startable {
				continue
			}
			overlap := boardengine.ExpectedOverlap(task.Touches, expectedPaths(other),
				boardengine.ModuleLabels(task, vocabulary), boardengine.ModuleLabels(other, vocabulary))
			if !overlap.Found() {
				continue
			}
			// A dependency cycle is refused, and a promoted note keeps its slug and joins its project's members.
			if boardengine.Reaches(waitsOn, other.Slug, task.Slug) || boardengine.Reaches(waitsOn, other.Slug, task.Project) {
				continue
			}
			overlapping = append(overlapping, other)
		}
		moduleWaits, yielding := boardengine.SplitOverlaps(waitsOn, task, overlapping)
		filerInFlight, filedByRun := inFlight[task.FiledBy]
		notes = append(notes, dobbyengine.NoteView{
			Slug:         task.Slug,
			Handle:       task.Handle,
			Title:        task.Title,
			Created:      task.Created,
			ParentBeam:   boardengine.DrivingBeam(tasks, task.Slug),
			Labels:       slices.Clone(task.Labels),
			ModuleLabels: slices.DeleteFunc(slices.Clone(task.Labels), vocabulary.IsType),
			Touches:      slices.Clone(task.Touches),
			ModuleWaits:  moduleWaits,

			YieldingTasks: yielding,

			Sketch:       boardengine.IsSketch(task.Kind, task.Labels),
			Dossier:      boardengine.IsDossier(task.Kind, task.Labels),
			OutsiderText: task.OutsiderText,
			Parked:       parkedBy != "",
			GoalApproved: goals.Approved(task.Slug),
			WaitsForGoal: goals.WaitsForGoal(task),
			UserStep:     slices.Contains(task.Labels, boardengine.UserType),
			SetupStep:    boardengine.IsSetupStep(task),
			SetupDue:     boardengine.IsSetupStep(task) && goals.Approved(task.Slug) && len(dependencies.Pending(task)) == 0,
			Level:        level,
			Cells:        cells,
			Triage:       triage,
			ChainUnread:  err != nil,
			TriageSkip:   task.TriageSkip,

			Issues:              slices.Clone(task.Issues),
			FiledByRun:          filedByRun,
			FilerInFlight:       filerInFlight,
			BundledFixesReading: bundledReading,
		})
	}
	return notes, nil
}

// expectedPathsReader returns the reader of the paths a task is expected to change over the hub of prime.
// A task with a run status gives the paths its branch and plan name.
// Any other task, or a run whose paths do not read, gives its recorded touches.
// Each started run is read once.
func expectedPathsReader(prime *lymcwd.Location) func(boardengine.Task) []string {
	runPaths := hubboard.RunPathsReader(prime)
	read := map[string][]string{}
	return func(task boardengine.Task) []string {
		if runPaths != nil && boardengine.IsRunStatus(task.Status) {
			paths, seen := read[task.Slug]
			if !seen {
				paths = runPaths(task)
				read[task.Slug] = paths
			}
			if len(paths) > 0 {
				return paths
			}
		}
		return task.Touches
	}
}

// bundledFixesReading returns the autonomy reading of the project slug, which bundled fixes go to, nil for an empty slug.
// A chain that does not read is logged once per episode in reads and answers an unread reading.
func bundledFixesReading(prime *lymcwd.Location, tasks []boardengine.Task, slug string, reads *logger.EpisodeSet) *stopclass.Reading {
	if slug == "" {
		return nil
	}
	level := dobbyengine.AutonomyOff
	var cells dobbyengine.AutonomyCells
	chain, err := hubgeom.TaskSettingChainFromBoard(prime, tasks, slug)
	if err == nil {
		cells = dobbyengine.LookupAutonomyCells(chain)
		level, err = dobbyengine.LookupAutonomy(chain)
	}
	if err != nil {
		reads.Fail(slug, "beamcli: the bundled-fixes project's autonomy does not read, so a triage line of several notes releases no task", "project", slug, "error", err)
	} else {
		reads.Recover(slug, "beamcli: the bundled-fixes project's autonomy reads again", "project", slug)
	}
	reading := cells.Reading(level, err == nil)
	return &reading
}

// driverRunMatcher returns a report of whether the run of a task takes the driver or the evaluation run profile.
// Such a run files its notes in a burst while it goes.
// A task naming no profile takes light when it is discussed, else the default of its recipe.
// A task naming no recipe runs defaultRecipe.
// The run profiles under dirs are read once, at the first task that names no profile.
func driverRunMatcher(dirs configengine.Dirs, defaultRecipe string) func(boardengine.Task) (bool, error) {
	loadProfiles := sync.OnceValues(func() (runprofile.Profiles, error) { return runprofile.Load(dirs) })
	return func(task boardengine.Task) (bool, error) {
		if task.Profile != "" {
			return task.Profile == runprofile.DriverProfile || task.Profile == runprofile.EvaluationProfile, nil
		}
		profiles, err := loadProfiles()
		if err != nil {
			return false, err
		}
		name, err := profiles.TaskProfile(task.Profile, cmp.Or(task.Recipe, defaultRecipe), task.Discussed)
		return name == runprofile.DriverProfile, err
	}
}

// filingRunsInFlight reports whether each driver run that filed an open note among tasks is still in flight.
// isDriverRun reports whether a task's run is a driver run.
// The map is keyed by the slug the note's FiledBy holds.
// A run is in flight while its task holds a run status and its records read no released state.
// The released states are landed, cancelled, halted and paused.
// Records that read no run keep it in flight, since this machine may lack the record of a run another one drives.
// A task with no run status, such as a done one, is in the map as not in flight.
// A filer's slug that names no task, such as a beam's, is left out of the map, and so is a task of another run.
// So is a run or a profile that does not read, which is logged once per episode in reads.
func filingRunsInFlight(prime *lymcwd.Location, tasks []boardengine.Task, isDriverRun func(boardengine.Task) (bool, error), reads *logger.EpisodeSet) map[string]bool {
	entries := make(map[string]boardengine.Task, len(tasks))
	for _, task := range tasks {
		entries[task.Slug] = task
	}
	parentOf := func(slug string) (string, error) { return hubgeom.ParentOf(prime, slug) }
	runs := pairteardown.NewRunListing(prime, parentOf, entries)
	inFlight := make(map[string]bool)
	for _, note := range tasks {
		if note.Kind != boardengine.KindNote || boardengine.IsDoneStatus(note.Status) {
			continue
		}
		filer := entries[note.FiledBy]
		if filer.Kind != boardengine.KindTask {
			continue
		}
		// A slug holds no space, so the profile's episodes never share a key with the run's.
		profileEpisode := "profile of " + filer.Slug
		driver, err := isDriverRun(filer)
		if err != nil {
			reads.Fail(profileEpisode, "beamcli: the profile of the run that filed a note does not read, so its notes do not wait for it", "run", filer.Slug, "error", err)
			continue
		}
		reads.Recover(profileEpisode, "beamcli: the profile of the run that filed a note reads again", "run", filer.Slug)
		if !driver {
			continue
		}
		if !boardengine.IsRunStatus(filer.Status) {
			inFlight[filer.Slug] = filingRunInFlight(filingRunFacts{})
			continue
		}
		if _, read := inFlight[filer.Slug]; read {
			continue
		}
		records, inputs, err := runs.Read(filer.Slug)
		if err != nil {
			reads.Fail(filer.Slug, "beamcli: the run that filed a note does not read, so its notes do not wait for it", "run", filer.Slug, "error", err)
			continue
		}
		reads.Recover(filer.Slug, "beamcli: the run that filed a note reads again", "run", filer.Slug)
		reading, _ := runfsm.Judge(records, inputs, runfsm.Aside{})
		inFlight[filer.Slug] = filingRunInFlight(filingRunFacts{runStatus: true, state: reading.State})
	}
	return inFlight
}
