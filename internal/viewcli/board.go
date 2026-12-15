// board.go opens the board of one hub for the hub view.

package viewcli

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/hubboard"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// boardOf returns the opener of the board of the hub whose prime is prime.
// The board carries no strand name, so every write it makes is the operator's.
func boardOf(prime *lymcwd.Location) func() (*boardengine.Board, error) {
	return func() (*boardengine.Board, error) {
		cfg, err := hubboard.Config(prime)
		if err != nil {
			return nil, fmt.Errorf("load the board config: %w", err)
		}
		return boardengine.New(cfg), nil
	}
}
