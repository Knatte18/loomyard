// dobbyintake.go fills the seams of the prime's dobby's issue intake and recurring filing over a hub.
// It also holds the read of a worktree's autonomy level that the intake and every dobby's triage take.

package beamcli

import (
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/battencli"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/hubissues"
	"github.com/Knatte18/loomyard/internal/intakeagent"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// hubIntakeDeps fills the intake seams of the prime's dobby over the hub of prime, all but Post.
// A model or shuttle that does not resolve is an error, which leaves the intake off.
func hubIntakeDeps(prime *lymcwd.Location, boardDir string) (dobbyengine.IntakeDeps, error) {
	model, err := resolveModel(fabricengine.ConfigDirs(prime), intakeagent.ModelSpec)
	if err != nil {
		return dobbyengine.IntakeDeps{}, fmt.Errorf("resolve the intake agent's model %s: %w", intakeagent.ModelSpec, err)
	}
	shuttle, err := battencli.IntakeShuttle(prime)
	if err != nil {
		return dobbyengine.IntakeDeps{}, fmt.Errorf("open the shuttle the intake agent runs through: %w", err)
	}
	return dobbyengine.IntakeDeps{
		Level: autonomyReader(prime, ""),
		Cells: autonomyCellsReader(prime, ""),
		List:  func() ([]intakeagent.ListedIssue, error) { return unrecordedOpenIssues(prime, boardDir) },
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
		RecordedIssues: func() (map[int][]string, error) {
			store := boardengine.NewStore(boardDir)
			if err := store.Load(); err != nil {
				return nil, err
			}
			return store.RecordedIssues(), nil
		},
		Shuttle: shuttle,
		Model:   model,
	}, nil
}

// hubFileRecurring returns the recurring filing of the prime's dobby over the hub of prime:
// each call opens the hub's board and files the tasks its recurring notes owe the period at now.
func hubFileRecurring(prime *lymcwd.Location) func(now time.Time) ([]string, error) {
	return func(now time.Time) ([]string, error) {
		board, err := boardengine.OpenHub(prime.HubPath)
		if err != nil {
			return nil, err
		}
		return board.FileRecurring(now)
	}
}

// autonomyReader returns a read of the beam.autonomy the worktree of slug resolves to over the hub of prime.
// The empty slug means the prime.
// A failed read is an error, never a level.
func autonomyReader(prime *lymcwd.Location, slug string) func() (dobbyengine.AutonomyLevel, error) {
	return func() (dobbyengine.AutonomyLevel, error) {
		reading, refusal := hubgeom.AutonomyWithRefusal(prime, slug)
		level := reading.Level
		switch {
		case refusal != nil:
			return level, refusal
		case !reading.Read:
			return level, fmt.Errorf("the %s of %s does not read", autonomyName(), autonomySubject(slug))
		}
		return level, nil
	}
}

// autonomySubject names the worktree of slug for a message, the prime for the empty slug.
func autonomySubject(slug string) string {
	if slug == "" {
		return "the prime"
	}
	return "beam " + slug
}

// autonomyCellsReader returns a read of the beam.autonomy_cells overrides the worktree of slug resolves to.
// It reads over the hub of prime.
// The empty slug means the prime.
// A place that does not read is held as unread, so each overridable cell answers the narrowest verdict it allows.
// A chain whose level does not read is one such place, since it holds no override to apply.
func autonomyCellsReader(prime *lymcwd.Location, slug string) func() dobbyengine.AutonomyCells {
	return func() dobbyengine.AutonomyCells {
		reading, _ := hubgeom.AutonomyWithRefusal(prime, slug)
		if !reading.Read {
			return dobbyengine.AutonomyCells{Unread: []stopclass.UnreadPlace{{
				Place:      fmt.Sprintf("the %s chain of %s", autonomyName(), autonomySubject(slug)),
				WayForward: "fix the beam.yaml the lym log names",
			}}}
		}
		return dobbyengine.AutonomyCells{Overrides: reading.Overrides, Refused: reading.Refused, Unread: reading.Unread}
	}
}

// unrecordedOpenIssues reads every open issue of the hub's repository that no entry of the board at boardDir records.
// Each issue carries the trust verdict of this one fresh read.
// The trusted logins are read from the hub's board config at each call, so a changed list applies with no daemon restart.
func unrecordedOpenIssues(prime *lymcwd.Location, boardDir string) ([]intakeagent.ListedIssue, error) {
	url, err := fabricengine.HubRepoURL(prime)
	if err != nil {
		return nil, err
	}
	config, err := boardengine.HubConfig(prime.HubPath)
	if err != nil {
		return nil, err
	}
	repo, err := hubissues.Open(url, config.IntakeTrustedLogins...)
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
