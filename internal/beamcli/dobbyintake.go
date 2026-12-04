// dobbyintake.go fills the seams of the prime's dobby's issue intake and bug-note triage over a hub.

package beamcli

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/battencli"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/hubissues"
	"github.com/Knatte18/loomyard/internal/intakeagent"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/orchcli"
)

// hubIntakeDeps fills the intake and triage seams of the prime's dobby over the hub of prime.
// The dobby's lines go from prime to the nearest live orch, stamped with the level each post names.
// A model or shuttle that does not resolve is an error, which leaves the intake and the triage off.
func hubIntakeDeps(prime *lymcwd.Location, boardDir string) (dobbyengine.IntakeDeps, error) {
	model, err := resolveModel(fabricengine.ConfigDirs(prime), intakeagent.ModelSpec)
	if err != nil {
		return dobbyengine.IntakeDeps{}, fmt.Errorf("resolve the intake agent's model %s: %w", intakeagent.ModelSpec, err)
	}
	shuttle, err := battencli.IntakeShuttle(prime)
	if err != nil {
		return dobbyengine.IntakeDeps{}, fmt.Errorf("open the shuttle the intake agent runs through: %w", err)
	}
	var levelReads logger.EpisodeSet
	return dobbyengine.IntakeDeps{
		Level: func() (dobbyengine.AutonomyLevel, error) {
			level, refusal, read := hubgeom.AutonomyWithRefusal(prime, "")
			switch {
			case refusal != nil:
				return level, refusal
			case !read:
				return level, fmt.Errorf("the prime's %s does not read", autonomyName())
			}
			return level, nil
		},
		List:  func() ([]intakeagent.ListedIssue, error) { return unrecordedOpenIssues(prime, boardDir) },
		Notes: func() ([]dobbyengine.NoteView, error) { return bugNotes(prime, boardDir, &levelReads) },
		EntriesCreated: func() (map[string]time.Time, error) {
			tasks, err := boardengine.ReadTasks(boardDir)
			if err != nil {
				return nil, err
			}
			created := make(map[string]time.Time, len(tasks))
			for _, task := range tasks {
				created[task.Slug] = task.Created
			}
			return created, nil
		},
		Post: func(_ context.Context, line string, level dobbyengine.AutonomyLevel) error {
			return requirePosted(orchcli.NotifyFromScoped(prime, "", dobbyProgram, orchcli.StampAutonomy(line, level)))
		},
		Shuttle: shuttle,
		Model:   model,
	}, nil
}

// unrecordedOpenIssues reads every open issue of the hub's repository that no entry of the board at boardDir records.
// Each issue carries the trust verdict of this one fresh read.
func unrecordedOpenIssues(prime *lymcwd.Location, boardDir string) ([]intakeagent.ListedIssue, error) {
	url, err := fabricengine.HubRepoURL(prime)
	if err != nil {
		return nil, err
	}
	repo, err := hubissues.Open(url)
	if err != nil {
		return nil, err
	}
	return unrecordedOpenIssuesOf(repo, boardDir)
}

// unrecordedOpenIssuesOf reads every open issue of repo that no entry of the board at boardDir records.
// Each issue carries the trust verdict of this one fresh read.
func unrecordedOpenIssuesOf(repo *hubissues.Repo, boardDir string) ([]intakeagent.ListedIssue, error) {
	store := boardengine.NewStore(boardDir)
	if err := store.Load(); err != nil {
		return nil, err
	}
	recorded := store.RecordedIssues()
	reads, err := repo.ReadOpenIssues()
	if err != nil {
		return nil, err
	}
	var issues []intakeagent.ListedIssue
	for _, read := range reads {
		if _, found := recorded[read.Issue.Number]; !found {
			issues = append(issues, intakeagent.ListedIssue{Number: read.Issue.Number, Untrusted: read.Untrusted})
		}
	}
	return issues, nil
}

// bugNotes reads every open note labelled bug on the board at boardDir.
// Each note carries the beam.autonomy its board chain resolves to, and whether it stands under a park.
// A level that does not read is logged once per episode in levelReads and marks the note LevelUnread.
// Such a note is not listed.
func bugNotes(prime *lymcwd.Location, boardDir string, levelReads *logger.EpisodeSet) ([]dobbyengine.NoteView, error) {
	tasks, err := boardengine.ReadTasks(boardDir)
	if err != nil {
		return nil, err
	}
	parks := boardengine.NewParks(tasks)
	var notes []dobbyengine.NoteView
	for _, task := range tasks {
		if task.Kind != boardengine.KindNote || boardengine.IsDoneStatus(task.Status) || !slices.Contains(task.Labels, gateslot.BugLabel) {
			continue
		}
		level := dobbyengine.AutonomyOff
		unread := false
		chain, err := hubgeom.TaskSettingChainFromBoard(prime, tasks, task.Slug)
		if err == nil {
			level, err = dobbyengine.LookupAutonomy(chain)
		}
		if err != nil {
			unread = true
			levelReads.Fail(task.Slug, "beamcli: a bug note's "+autonomyName()+" does not read, so the triage leaves it out", "note", task.Slug, "error", err)
		} else {
			levelReads.Recover(task.Slug, "beamcli: a bug note's "+autonomyName()+" reads again", "note", task.Slug)
		}
		_, parkedBy := parks.Of(task.Slug)
		notes = append(notes, dobbyengine.NoteView{
			Slug:         task.Slug,
			Handle:       task.Handle,
			Created:      task.Created,
			ModuleLabels: slices.DeleteFunc(slices.Clone(task.Labels), func(label string) bool { return label == gateslot.BugLabel }),
			Sketch:       boardengine.IsSketch(task.Kind, task.Labels),
			OutsiderText: task.OutsiderText,
			Parked:       parkedBy != "",
			Level:        level,
			LevelUnread:  unread,
		})
	}
	return notes, nil
}
