// doc.go carries the package-level doc comment for lymnet/testkit/farmstart.

// Package farmstart starts the farm's programs for tests, with no `lym` built.
// The farm server a test starts is a copy of the test binary, which Install makes under the server's name.
// The test binary's TestMain calls ServeRole, so that the copy serves the farm modes TestMain passes in.
// Jobs stands in for the job interface and runs a job's commands directly.
// StartSSHD runs a real sshd in an unprivileged container, for tests of a peer's SSH login.
// The container holds the farm user's login and the keys command that sshd runs as the farm user for its authorized keys.
//
// It is exempt from the module test support's ban on `os/exec` and the spawn package, within these bounds.
// It runs an installed copy of the test binary, or a program that starts one, and ends it at cleanup or at a timeout.
// It runs a job's shell commands in process groups of their own.
// For the sshd container it runs `newuidmap`, `newgidmap` and `sshd`, and ends the container at cleanup.
// No production file of the test support of either module may import it.
package farmstart
