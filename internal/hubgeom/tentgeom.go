// tentgeom.go builds the geometry the tent engine is told for one hub.

package hubgeom

import (
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/tentengine"
)

// TentGeometry builds the tentengine.Geometry of the hub at hubPath.
func TentGeometry(hubPath string) tentengine.Geometry {
	return tentengine.Geometry{
		HubPath:    hubPath,
		ScratchDir: filepath.Join(fabriclayout.HubScratchDir(hubPath), lymdirs.TentDirName),
	}
}
