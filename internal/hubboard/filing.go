// filing.go opens the board for what a run itself files there, which no session's checks judge.

package hubboard

import (
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/gatecli"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// OpenFiling opens the board of location's hub for what a run itself files, such as the parts of an approved proposal.
// It names no session, so the board makes none of the checks of a session's writes.
// Its writes judge the gate calls a task body asks against the gate of that hub.
// They take a wait on an entry of another hub that this machine has recorded.
func OpenFiling(location *lymcwd.Location) (*boardengine.Board, error) {
	cfg, err := boardengine.HubConfig(location.HubPath)
	if err != nil {
		return nil, err
	}
	cfg.GateCallRefused = gatecli.RunAgentCallJudge(location)
	setForeignHubSeams(&cfg)
	return boardengine.New(cfg), nil
}
