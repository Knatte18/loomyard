// foreignhub.go resolves the hub that a dependency on another hub's board entry names, and reads its board.

package boardcli

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubregistry"
	"github.com/Knatte18/loomyard/internal/standalonestate"
)

// setForeignHubSeams gives cfg the judge and the board reader of the hubs that dependencies name.
func setForeignHubSeams(cfg *boardengine.Config) {
	cfg.ForeignHub, cfg.ForeignEntries = listedHub, hubEntries
}

// listedHub refuses a hub shortname that `lym creel hubs` does not list:
// one no hub of this machine recorded, one several hubs recorded, or one whose hub's Bolt record no longer reads it.
func listedHub(shortname string) error {
	_, err := hubPathOf(shortname)
	return err
}

// hubEntries reads the entries of the board of the listed hub that shortname names.
func hubEntries(shortname string) ([]boardengine.Task, error) {
	hubPath, err := hubPathOf(shortname)
	if err != nil {
		return nil, err
	}
	return boardengine.ReadTasks(fabriclayout.BoardDir(hubPath))
}

// hubPathOf returns the path of the one hub of this machine that recorded shortname.
func hubPathOf(shortname string) (string, error) {
	stateDir, err := standalonestate.UserStateDir()
	if err != nil {
		return "", fmt.Errorf("the per-user state directory cannot be read: %w", err)
	}
	records, err := hubregistry.Open(stateDir)
	if err != nil {
		return "", err
	}
	return records.Lookup(shortname)
}
