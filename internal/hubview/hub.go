// hub.go defines Hub, one hub of the machine as the hub view is handed it.

package hubview

import (
	"errors"
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/farmserve"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// Hub is one hub of the machine as the hub view's pages show it.
type Hub struct {
	// Shortname names the hub in a page's URL.
	// It is empty for a value that stands for a machine record of hubs that cannot be read.
	Shortname string
	// Path is the hub's absolute path.
	Path string
	// Handed reports that the hub is reached only through the path the open command handed the server.
	Handed bool
	// ConfigDirs are the config directories of the hub's prime, whose Board names the hub's Bolt checkout.
	// It is zero when Cause is set.
	ConfigDirs configengine.Dirs
	// Cause is the one-line cause of a hub that cannot be read, and empty when the hub reads.
	Cause string
	// ReadRuns reads the hub's runs as they stand now, with the asking sessions of its prime.
	// It is nil for a hub whose runs are not read, such as one that cannot be read.
	ReadRuns func() ([]HubRun, error)
	// Prime is the anchor path of the hub's prime.
	Prime string
	// WorktreeOf returns the anchor path of a run's task worktree when it stands on this machine.
	WorktreeOf func(slug string) (string, bool)
	// ReadHeader reads what the header shows of the hub's prime; a hub that reads has one.
	ReadHeader func() (HeaderFacts, error)
	// SetAutonomy writes the autonomy level of the hub's prime through a child process with env as its environment.
	// It calls started with the child's process id once it runs, and returns once the child ended.
	// A hub that reads has one.
	SetAutonomy func(level stopclass.Level, env []string, started func(pid int)) error
	// ReadFarm reads the hub's farm settings and paired farm machines.
	// It is nil for a hub no farm is read of, which shows as one with no paired machine.
	ReadFarm func() (FarmFacts, error)
	// ReadPeerRuns reads what this machine's farm server runs for its peers, which is the same for every hub.
	// It is nil for a hub whose page shows no such run.
	ReadPeerRuns func() ([]farmserve.PeerRun, error)
	// ReadRecords reads the tracked records of the hub's run of a slug.
	// They are the records the run wrote and those its recipe has yet to write.
	// It refuses a run whose task worktree does not stand on this machine.
	// It is nil for a hub whose runs are not read.
	ReadRecords func(slug string) ([]RunRecord, error)
	// OpenBoard opens the hub's board with no strand name, so every write is the operator's.
	// It is nil for a hub whose board is not read.
	OpenBoard func() (*boardengine.Board, error)
	// ReadCosts reads the hub's costs from the UTC instant since on, with the runs of live counted by their sessions so far.
	// It is nil for a hub whose costs are not read.
	ReadCosts func(since time.Time, live []string) (CostFacts, error)
}

// board opens the hub's board and reads its view.
// It refuses a hub whose board is not read, and returns the cause when the board does not open or read.
func (h Hub) board() (*boardengine.Board, boardengine.BoardView, error) {
	if h.OpenBoard == nil {
		return nil, boardengine.BoardView{}, errors.New("this hub's board is not read here")
	}
	board, err := h.OpenBoard()
	if err != nil {
		return nil, boardengine.BoardView{}, err
	}
	view, err := board.View()
	if err != nil {
		return nil, boardengine.BoardView{}, fmt.Errorf("read the board's view: %w", err)
	}
	return board, view, nil
}

// runs reads the hub's runs, none for a hub whose runs are not read.
func (h Hub) runs() ([]HubRun, error) {
	if h.ReadRuns == nil {
		return nil, nil
	}
	return h.ReadRuns()
}

// records reads the tracked records of the hub's run of slug, none for a hub whose runs are not read.
func (h Hub) records(slug string) ([]RunRecord, error) {
	if h.ReadRecords == nil {
		return nil, nil
	}
	return h.ReadRecords(slug)
}
