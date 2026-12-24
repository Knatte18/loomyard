// shuttle.go declares Handle, the interface of a live half of a round.

package burlerengine

import "github.com/Knatte18/loomyard/internal/shuttleengine"

// Handle is one live half of a round.
// A caller that will not resume the round stops it through Stop, which records the stop.
type Handle interface {
	StrandGUID() string
	RunDir() string
	Wait() (shuttleengine.Result, error)
	Stop() error
}

var _ Handle = (*shuttleengine.Run)(nil)
