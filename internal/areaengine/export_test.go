// export_test.go exposes the supervisor's pure steps to the external tests.

package areaengine

import "time"

// ServedVerbs is every verb a supervisor serves.
var ServedVerbs = servedVerbs

// RefreshTimes runs the supervisor's refresh of the creel directories' times at now, last refreshed at last.
func RefreshTimes(creelRoot, hubCreelDir string, last, now time.Time) error {
	super := &supervisor{
		cfg:         SuperviseConfig{CreelRoot: creelRoot, HubCreelDir: hubCreelDir},
		lastRefresh: last,
	}
	return super.refreshTimes(now)
}

// BeamStartArgv answers the command line of the beam start req asks for, with lymBinary as its program.
func BeamStartArgv(lymBinary string, req Request) ([]string, error) {
	return beamStartArgv(lymBinary, req)
}

// WorktreeUnderHub resolves worktree as a boot does, answering its canonical path and its name under hubRoot.
func WorktreeUnderHub(hubRoot, worktree string) (canonical, name string, err error) {
	return worktreeUnderHub(hubRoot, worktree)
}
