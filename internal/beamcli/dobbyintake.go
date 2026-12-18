// dobbyintake.go fills the seams of the prime's dobby's issue intake conclusion and recurring filing over a hub.
// It also holds the read of a worktree's autonomy level that the intake and every dobby's triage take.

package beamcli

import (
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/battencli"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// hubIntakeDeps fills the intake seams of the prime's dobby over the hub of prime, all but Post.
// A shuttle that does not open is an error, which leaves the intake off.
func hubIntakeDeps(prime *lymcwd.Location, boardDir string) (dobbyengine.IntakeDeps, error) {
	shuttle, err := battencli.IntakeShuttle(prime)
	if err != nil {
		return dobbyengine.IntakeDeps{}, fmt.Errorf("open the shuttle the intake agent runs through: %w", err)
	}
	return dobbyengine.IntakeDeps{
		Level: autonomyReader(prime, ""),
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
