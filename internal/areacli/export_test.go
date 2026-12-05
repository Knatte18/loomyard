// export_test.go exposes the host exit functions to the package's external tests.

package areacli

// OpenHostWindow is openHostWindow, which the supervisor's window verb runs.
var OpenHostWindow = openHostWindow

// EnvironmentWithoutHubPaths is environmentWithoutHubPaths, which filters the environment of the deploy command.
var EnvironmentWithoutHubPaths = environmentWithoutHubPaths
