// skew.go makes a stop caused by a build skew an error, and every other stop a stuck result.

package weaverengine

import (
	"errors"
	"fmt"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/stencilstore"
)

// ErrBuildSkew marks an error whose cause is a build skew:
// a board stencil or a hub config written by a newer build than the running one.
// Such a stop needs a driver of the newer build, never a fix of what the stop names.
// The error wraps the skew's own error, whose message carries the skew's way forward.
var ErrBuildSkew = errors.New("weaver: build skew")

// stopOn returns the end of a call that stopped at label on err.
// A build skew in err's chain is returned as an error wrapping ErrBuildSkew and err;
// any other err is a stuck result whose reason quotes it.
func stopOn(deps RunDeps, st *State, label string, err error) (RunResult, error) {
	var newerStencil *stencilstore.NewerBoardCopyError
	var newerConfig *configengine.NewerBuildError
	if errors.As(err, &newerStencil) || errors.As(err, &newerConfig) {
		return RunResult{}, fmt.Errorf("%w: %s stopped: %w", ErrBuildSkew, label, err)
	}
	return stuck(stopReason(deps, st, label, err.Error())), nil
}
