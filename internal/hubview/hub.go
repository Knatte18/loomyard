// hub.go defines Hub, one hub of the machine as the hub view is handed it.

package hubview

import "github.com/Knatte18/loomyard/internal/configengine"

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
}

// runs reads the hub's runs, none for a hub whose runs are not read.
func (h Hub) runs() ([]HubRun, error) {
	if h.ReadRuns == nil {
		return nil, nil
	}
	return h.ReadRuns()
}
