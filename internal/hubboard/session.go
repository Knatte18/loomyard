// session.go opens the board for the calling session, whose writes the board judges by the session's strand name.

package hubboard

import (
	"errors"
	"os"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/intakeagent"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/sandboxhub"
	"github.com/Knatte18/loomyard/internal/triageagent"
)

// OpenSession opens the board of layout's hub for what a person or an agent asks for.
// The board judges every write as one of the calling session, with every check it makes of a session's writes.
func OpenSession(layout *lymcwd.Location) (*boardengine.Board, error) {
	cfg, err := SessionConfig(layout)
	if err != nil {
		return nil, err
	}
	return boardengine.New(cfg), nil
}

// SessionConfig loads the board config of layout's hub for the writes of the calling session.
// It carries the checks the board itself makes of a write, not those a command makes of its payload first.
func SessionConfig(layout *lymcwd.Location) (boardengine.Config, error) {
	cfg, err := Config(layout)
	if err != nil {
		return boardengine.Config{}, err
	}
	SetSessionSeams(&cfg, layout)
	return cfg, nil
}

// SetSessionSeams gives cfg the calling session's strand name and the seams that judge that session's writes.
// It also sets the readers of the paths a started run changes and of which paths are files.
// layout is nil where no hub worktree resolves.
// The agent listings then return an error, and the other seams stay unset.
func SetSessionSeams(cfg *boardengine.Config, layout *lymcwd.Location) {
	strandName := os.Getenv(agentname.StrandNameEnv)
	cfg.StrandName = strandName
	if layout != nil {
		cfg.SandboxOwnerRun = func() (bool, error) { return sandboxhub.RunMayWrite(strandName, layout.HubPath) }
	}
	cfg.IntakeListing = intakeListing(strandName, layout)
	cfg.TriageListing = triageListing(strandName, layout)
	cfg.RunPaths = RunPathsReader(layout)
	cfg.IsFile = PrimeFileReader(layout)
}

// intakeListing returns the reader of the intake record that bounds an intake session's board writes.
// It returns nil when strandName is no session of the intake agent's role.
func intakeListing(strandName string, layout *lymcwd.Location) func() (boardengine.IntakeListing, bool, error) {
	if !intakeagent.IsStrand(strandName) {
		return nil
	}
	return func() (boardengine.IntakeListing, bool, error) {
		if layout == nil {
			return boardengine.IntakeListing{}, false, errors.New("the intake record is resolved only from a hub worktree, not under --board-path: run the verb from a worktree of the hub")
		}
		recordPath, err := hubgeom.IntakeRecordPath(layout)
		if err != nil {
			return boardengine.IntakeListing{}, false, err
		}
		return intakeagent.BoardListing(recordPath)()
	}
}

// triageListing returns the reader of the triage record that bounds a triage session's board writes.
// It returns nil when strandName is no session of the triage agent's role.
func triageListing(strandName string, layout *lymcwd.Location) func() (boardengine.TriageRecord, bool, error) {
	slug, isTriage := triageagent.StrandSlug(strandName)
	if !isTriage {
		return nil
	}
	return func() (boardengine.TriageRecord, bool, error) {
		if layout == nil {
			return boardengine.TriageRecord{}, false, errors.New("the triage record is resolved only from a hub worktree, not under --board-path: run the verb from a worktree of the hub")
		}
		recordPath, err := hubgeom.TriageRecordPath(layout, slug)
		if err != nil {
			return boardengine.TriageRecord{}, false, err
		}
		return triageagent.BoardListing(recordPath)()
	}
}
