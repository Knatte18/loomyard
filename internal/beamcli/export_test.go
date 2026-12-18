// export_test.go exposes the hub-template registrations to the package's external tests.
// It also exposes the in-process creel daemon helper.

package beamcli

// BeamHub is the registration of the prime-anchored hub with the unpushed beam "b".
var BeamHub = &beamHub

// TaskHub is the registration of the prime-anchored hub with the pushed task pair "task1".
var TaskHub = &taskHub

// StartCreelDaemon runs creel's daemon in process for a hub.
// A dobby started by an external test then connects to it and leaves no daemon of its own behind.
var StartCreelDaemon = startCreelDaemon
