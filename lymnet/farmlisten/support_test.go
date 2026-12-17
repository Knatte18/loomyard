// support_test.go names the listener support the tests of this package share with other packages.

package farmlisten_test

import (
	"testing"

	"github.com/Knatte18/lymnet/testkit/farmkit"
)

var (
	releaseOf         = farmkit.ReleaseOf
	offerOf           = farmkit.OfferOf
	listenForReleases = farmkit.ListenForReleases
	askLease          = farmkit.AskLease
)

// outcomeOf waits for what a call running aside returns.
func outcomeOf[T any](t *testing.T, outcome <-chan T) T {
	t.Helper()
	return farmkit.OutcomeOf(t, outcome)
}

var (
	farmToken       = farmkit.Token
	freeAddress     = farmkit.FreeAddress
	listenerOptions = farmkit.ListenerOptions
)

var (
	startListener   = farmkit.StartListener
	startOnFreePort = farmkit.StartOnFreePort
	waitState       = farmkit.WaitState
)

var (
	greetAs = farmkit.GreetAs
	frameOf = farmkit.FrameOf
)
