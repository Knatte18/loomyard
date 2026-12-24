// seed.go implements Seed, the production writer of loom's initial status file at _lym/loom/status.json.

package loomshed

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/state"
)

// ErrSeedExists marks Seed's refusal to overwrite an existing status file.
// A caller that runs Seed on every invocation can match this one case with errors.Is and treat it as success.
var ErrSeedExists = errors.New("loomshed: status file already exists")

// Seed writes the initial status file at statusPath, guarded by statusLockPath.
// The file holds a shedengine.Status with an empty CurrentProducer, State running, and an empty non-nil History.
// PauseRequested is false.
// Product is a marshalled loomengine.Status with the given slug and parent and a nil StartSha.
// The empty CurrentProducer starts the run at the recipe's first row,
// so one seed serves every loom recipe and never names a row a recipe lacks.
// Seed never overwrites an existing file, since that destroys an in-flight run's history, which resuming rests on;
// it returns ErrSeedExists instead, and a deliberate re-seed is an explicit operator act.
func Seed(statusPath, statusLockPath, slug, parent string) error {
	// Only the lock file's parent directory needs creating here:
	// the status file's is created when the file is written.
	if err := os.MkdirAll(filepath.Dir(statusLockPath), 0o755); err != nil {
		return fmt.Errorf("loomshed: create status lock parent dir: %w", err)
	}

	product, err := json.Marshal(loomengine.Status{Slug: slug, Parent: parent, StartSha: nil})
	if err != nil {
		return fmt.Errorf("loomshed: marshal seed product: %w", err)
	}

	// Decide refuse-if-exists under the held lock,
	// never with a stat followed by a write, which would leave a TOCTOU window between the check and the write.
	err = state.UpdateJSON(statusPath, statusLockPath, func(_ shedengine.Status, found bool) (shedengine.Status, error) {
		if found {
			return shedengine.Status{}, fmt.Errorf("%w: %q already exists; Seed refuses to overwrite an in-flight run's history", ErrSeedExists, statusPath)
		}
		return shedengine.Status{
			State:          shedengine.StateRunning,
			History:        []shedengine.HistoryEntry{},
			PauseRequested: false,
			Product:        product,
		}, nil
	})
	if err != nil && errors.Is(err, state.ErrDecode) {
		// A present but undecodable status file (malformed JSON) still counts as present and is left untouched:
		// it may be the only record of what an in-flight run was doing when it broke.
		// Reporting it as ErrSeedExists defers the decode diagnosis to the next read of the file,
		// instead of failing here at bootstrap.
		return fmt.Errorf("%w: %q already exists but does not decode; Seed refuses to overwrite it, deferring the decode diagnosis to the driver's own preflight read", ErrSeedExists, statusPath)
	}
	return err
}
