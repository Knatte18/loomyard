// export_linux_test.go exposes to the external tests how the test-only mode starts a runner.

package farmserve

import "syscall"

// RunnerAttributes returns the attributes with which the test-only mode starts a runner in namespaces of its own.
func RunnerAttributes() *syscall.SysProcAttr { return runnerAttributes(true, runIdentity{}) }

// StandInsRunnerFlag is the runner argument with which the test-only mode starts a runner.
const StandInsRunnerFlag = "-" + runnerFlagStandIns

// WritableRunnerFlag is the runner argument that names a directory the runner leaves writable.
const WritableRunnerFlag = "-" + runnerFlagWritable
