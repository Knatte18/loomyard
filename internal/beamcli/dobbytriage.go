// dobbytriage.go fills the seams of every dobby's triage over a hub:
// the board's notes with their triage reading, the dobby's own level, and the line to the dobby's own orch.

package beamcli

import (
	"context"
	"fmt"
	"slices"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/orchcli"
	"github.com/Knatte18/loomyard/internal/pairteardown"
	"github.com/Knatte18/loomyard/internal/runfsm"
)

// hubTriageDeps fills the triage seams of the dobby of worktree over the hub of prime.
// beam is the dobby's beam slug, the empty slug for the prime's, and dirs the dobby's config layers.
// Its lines go to the orch of worktree alone and never walk up to an ancestor orch.
// A line fails while that orch is not live, since a recorded strand does not say the orch runs,
// so a stopped orch takes none and the notes the line lists stay fresh for a later tick.
// Its triage agent runs in worktree.
func hubTriageDeps(prime, worktree *lymcwd.Location, beam, boardDir string, dirs configengine.Dirs) dobbyengine.TriageDeps {
	var reads logger.EpisodeSet
	return dobbyengine.TriageDeps{
		Notes: func() ([]dobbyengine.NoteView, error) { return triageNotes(prime, boardDir, &reads) },
		Level: autonomyReader(prime, beam),
		Agent: dobbyTriageAgentDeps(worktree, dirs),
		Post: func(_ context.Context, line string, level dobbyengine.AutonomyLevel) error {
			live, err := orchcli.OrchLive(worktree)
			if err != nil {
				return err
			}
			if !live {
				return fmt.Errorf("the orch of %s is not live, so the triage line waits for a later tick", worktree.WorktreePath())
			}
			return requirePosted(orchcli.NotifyOrchAt(worktree, dobbyProgram, orchcli.StampAutonomy(line, level)))
		},
	}
}

// triageNotes reads every open note on the board at boardDir, whatever its labels.
// Each note carries the beam it belongs to and its labels.
// It also carries the beam.autonomy, cell overrides and triage settings its board chain resolves to.
// It carries whether the run that filed it is still in flight too.
// A chain that does not read is logged once per episode in reads and marks the note ChainUnread.
// A filing run that does not read is logged there the same way.
func triageNotes(prime *lymcwd.Location, boardDir string, reads *logger.EpisodeSet) ([]dobbyengine.NoteView, error) {
	tasks, err := boardengine.ReadTasks(boardDir)
	if err != nil {
		return nil, err
	}
	parks := boardengine.NewParks(tasks)
	inFlight := filingRunsInFlight(prime, tasks, reads)
	var notes []dobbyengine.NoteView
	for _, task := range tasks {
		if task.Kind != boardengine.KindNote || boardengine.IsDoneStatus(task.Status) {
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
		notes = append(notes, dobbyengine.NoteView{
			Slug:         task.Slug,
			Handle:       task.Handle,
			Title:        task.Title,
			Created:      task.Created,
			ParentBeam:   boardengine.DrivingBeam(tasks, task.Slug),
			Labels:       slices.Clone(task.Labels),
			Sketch:       boardengine.IsSketch(task.Kind, task.Labels),
			OutsiderText: task.OutsiderText,
			Parked:       parkedBy != "",
			Level:        level,
			Cells:        cells,
			Triage:       triage,
			ChainUnread:  err != nil,
			TriageSkip:   task.TriageSkip,

			FilingRunInFlight: inFlight[task.FiledBy],
		})
	}
	return notes, nil
}

// filingRunsInFlight reports whether each run that filed an open note among tasks is still in flight.
// The map is keyed by the slug the note's FiledBy holds.
// A run is in flight while its task holds a run status and its records read no released state.
// The released states are landed, cancelled, halted and paused.
// Records that read no run keep it in flight, since this machine may lack the record of a run another one drives.
// A filer's slug that names no task, such as a beam's, holds nothing.
// A run that does not read is logged once per episode in reads and is not in flight.
func filingRunsInFlight(prime *lymcwd.Location, tasks []boardengine.Task, reads *logger.EpisodeSet) map[string]bool {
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
		if filer.Kind != boardengine.KindTask || !boardengine.IsRunStatus(filer.Status) {
			continue
		}
		if _, read := inFlight[filer.Slug]; read {
			continue
		}
		records, inputs, err := runs.Read(filer.Slug)
		if err != nil {
			reads.Fail(filer.Slug, "beamcli: the run that filed a note does not read, so its notes do not wait for it", "run", filer.Slug, "error", err)
			inFlight[filer.Slug] = false
			continue
		}
		reads.Recover(filer.Slug, "beamcli: the run that filed a note reads again", "run", filer.Slug)
		reading, _ := runfsm.Judge(records, inputs, runfsm.Aside{})
		switch reading.State {
		case runfsm.Landed, runfsm.Cancelled, runfsm.Halted, runfsm.Paused:
			inFlight[filer.Slug] = false
		default:
			inFlight[filer.Slug] = true
		}
	}
	return inFlight
}
