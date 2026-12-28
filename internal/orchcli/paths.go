// paths.go derives the orch paths for a prime: every file orch writes lives under the prime's `<anchor>/.lym/orch/`.

package orchcli

import (
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/orchengine"
	"github.com/Knatte18/loomyard/internal/orchroute"
)

// orchDirName is the module's own subdirectory name, beneath the anchor's .lym directory.
const orchDirName = orchroute.DirName

// PrimePaths returns the orch paths for the prime at location.
func PrimePaths(location *lymcwd.Location) orchengine.Paths {
	return orchPaths(location)
}

// orchPaths returns every path orch operates on, rooted at location's anchor.
// The result also holds the hub's away record and the orch's creel name.
// Both are empty for a hub whose Slack geometry or orch name cannot be formed.
func orchPaths(location *lymcwd.Location) orchengine.Paths {
	paths := orchroute.Paths(location)
	geometry, geometryErr := hubgeom.SlackGeometry(location.HubPath)
	name, nameErr := orchroute.FixedStrandName(location)
	if geometryErr == nil && nameErr == nil {
		paths.Away, paths.CreelName = geometry.Away, name
	}
	return paths
}
