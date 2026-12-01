// support_test.go names the listener support the tests of this package share with other packages.

package farmlisten_test

import "github.com/Knatte18/loomyard/internal/testkit/farmkit"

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
