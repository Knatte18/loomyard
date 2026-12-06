// export_test.go exposes the in-process creel daemon helper to the package's external tests.

package beamcli

// StartCreelDaemon runs creel's daemon in process for a hub.
// A dobby started by an external test then connects to it and leaves no daemon of its own behind.
var StartCreelDaemon = startCreelDaemon
