// skew.go turns a stop whose cause is a build skew into Run's error, so the row's halt keeps the skew's class.

package weaverengine

import (
	"errors"
	"fmt"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/stencilstore"
)

// ErrBuildSkew marks a Run error whose cause is a build skew:
// a board stencil or a hub config that a lym build newer than the running one wrote.
// Such a stop needs a driver of the newer build, never a fix of what the stop names, so Run returns it as an error.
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
