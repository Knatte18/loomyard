// export_test.go exposes the host exit functions to the package's external tests.

package areacli

// OpenHostWindow is openHostWindow, which the supervisor's window verb runs.
var OpenHostWindow = openHostWindow

// HostPlacementRequest is hostPlacementRequest, which builds the placement of a window the supervisor opened.
var HostPlacementRequest = hostPlacementRequest

// PlacedWindow builds the window the place-window verb's flags describe.
func PlacedWindow(pid int, worktree, title, mode string) placedWindow {
	return placedWindow{pid: pid, worktree: worktree, title: title, mode: mode}
}

// EnvironmentWithoutHubPaths is environmentWithoutHubPaths, which filters the environment of the deploy command.
var EnvironmentWithoutHubPaths = environmentWithoutHubPaths

// RunSession is runSession, the body of the session verb.
var RunSession = runSession
