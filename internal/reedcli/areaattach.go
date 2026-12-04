// areaattach.go tells whether an attach is of an area hub, which the area module then carries out.

package reedcli

import (
	"fmt"
	"path/filepath"
	"runtime"

	"github.com/Knatte18/loomyard/internal/areacli"
	"github.com/Knatte18/loomyard/internal/areaengine"
)

// areaAttachment is an attach of an area hub from outside every area.
type areaAttachment struct {
	hubPath      string
	canonicalCwd string
}

// findAreaAttachment answers the area attach that an attach run in cwd is, and nil for an attach reed carries out itself.
// That is one under no area hub, one run inside an area, and every one off Linux, where no area runs.
func findAreaAttachment(cwd string) (*areaAttachment, error) {
	if runtime.GOOS != "linux" {
		return nil, nil
	}
	_, inside, err := areaengine.HostProc().Self()
	if err != nil {
		return nil, fmt.Errorf("reed: tell whether this process runs inside an area: %w", err)
	}
	if inside {
		return nil, nil
	}
	canonical, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return nil, fmt.Errorf("reed: the directory %s does not resolve: %w", cwd, err)
	}
	hubPath, found, err := areacli.FindAreaHub(canonical)
	if err != nil || !found {
		return nil, err
	}
	return &areaAttachment{hubPath: hubPath, canonicalCwd: canonical}, nil
}
