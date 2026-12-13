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
)

// hubTriageDeps fills the triage seams of the dobby of worktree over the hub of prime.
// beam is the dobby's beam slug, the empty slug for the prime's, and dirs the dobby's config layers.
// Its lines go to the orch of worktree alone and never walk up to an ancestor orch.
// A line fails while that orch is not live, since a recorded strand does not say the orch runs,
// so a stopped orch takes none and the notes the line lists stay fresh for a later tick.
// Its triage agent runs in worktree.
func hubTriageDeps(prime, worktree *lymcwd.Location, beam, boardDir string, dirs configengine.Dirs) dobbyengine.TriageDeps {
	var chainReads logger.EpisodeSet
	return dobbyengine.TriageDeps{
		Notes: func() ([]dobbyengine.NoteView, error) { return triageNotes(prime, boardDir, &chainReads) },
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
// A chain that does not read is logged once per episode in chainReads and marks the note ChainUnread.
func triageNotes(prime *lymcwd.Location, boardDir string, chainReads *logger.EpisodeSet) ([]dobbyengine.NoteView, error) {
	tasks, err := boardengine.ReadTasks(boardDir)
	if err != nil {
		return nil, err
	}
	parks := boardengine.NewParks(tasks)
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
			chainReads.Fail(task.Slug, "beamcli: a note's triage settings do not read, so the triage leaves it out", "note", task.Slug, "error", err)
		} else {
			chainReads.Recover(task.Slug, "beamcli: a note's triage settings read again", "note", task.Slug)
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
		})
	}
	return notes, nil
}
