// export_linux_test.go exposes to the external tests how the test-only mode starts a runner,
// and the process match and wait the run session tests use.

package farmserve

import "syscall"

// RunnerAttributes returns the attributes with which the test-only mode starts a runner in namespaces of its own.
func RunnerAttributes() *syscall.SysProcAttr { return runnerAttributes(true, runIdentity{}) }

// StandInsRunnerFlag is the runner argument with which the test-only mode starts a runner.
const StandInsRunnerFlag = "-" + runnerFlagStandIns

var (
	StartedAs = startedAs
	WaitUntil = waitUntil
)
