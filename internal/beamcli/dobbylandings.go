// dobbylandings.go builds the dobby's reads of the landings that name this machine,
// under its current name and every former one.

package beamcli

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/pairteardown"
)

// thisMachineNames returns a read of this machine's current name and its former names for the hub at hubPath.
func thisMachineNames(hubPath string) func() (string, []string, error) {
	return func() (string, []string, error) {
		here, err := pairteardown.ThisMachine(hubPath)
		return here.Current, here.Former, err
	}
}

// machineLandings returns a Landings seam that reads this machine's names on each call.
// It passes the current name and then the former names to read.
// A name that cannot be read fails the call with the read's own way forward,
// so no landing is told apart from another machine's by a missing name.
func machineLandings(names func() (string, []string, error), read func(machines []string) ([]string, error)) func() ([]string, error) {
	return func() ([]string, error) {
		current, former, err := names()
		if err != nil {
			return nil, fmt.Errorf("this machine's name is unknown, so its landings cannot be told apart: %w", err)
		}
		return read(append([]string{current}, former...))
	}
}
