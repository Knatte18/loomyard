// looparm.go builds the step-loop arming of a batten run.

package battencli

import (
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/selfexec"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shedverbs"
)

// battenLoopSpec builds the loop arming of the batten run slug under location.
// It leaves IdleTimeout zero and Activity nil:
// the step that runs the task's shed waits idle by design, so the watchdog stays disarmed.
// A wedged step is ended only by the operator's pause or by ending the detached loop job.
// OnStart registers the loop process and the keeper that starts it in the hub's owner record.
// They register under slug with the role loop.
// A failed registration is logged and the loop runs on.
func battenLoopSpec(location *lymcwd.Location, slug string) shedverbs.LoopSpec {
	executable, err := selfexec.LymBinary()
	if err != nil {
		logger.Warn("battencli: could not resolve the running binary, so the loop has no executable", "error", err.Error())
	}
	return shedverbs.LoopSpec{
		LockPath:     shedrun.LoopLock(location, slug),
		PIDPath:      shedrun.LoopPIDFile(location, slug),
		LogPath:      shedrun.LoopLog(location, slug),
		EnvelopePath: shedrun.LoopEnvelope(location, slug),
		JobName:      shedrun.LoopJobName(location, slug),
		Delivered:    func(loopID string) string { return shedrun.LoopDelivered(location, slug, loopID) },
		StopFiles: func(traceID string) (string, string) {
			return shedrun.StepTraceCopy(location, slug, traceID), shedrun.StepStderr(location, slug, traceID)
		},
		TraceFiles: func(traceID string) ([]string, error) { return logger.TraceFilesFor(logger.TraceDir(), traceID) },
		LiveTraceFiles: func(traceID string) ([]string, error) {
			return logger.ProcessTraceFilesFor(logger.TraceDir(), traceID)
		},
		LoopTraceFile: logger.TraceFile,
		Executable:    executable,
		// A pass a dobby runs in process shares the dobby's working directory, which is no worktree.
		Dir: location.AnchorPath(),
		// Batten's own run is always Go-driven.
		LeavesToDriver: shedengine.TransientClass.DriverBounded,
		OnStart: func() {
			if err := runproc.Register(fabriclayout.RunProcDir(location.HubPath), slug, runproc.SelfRecord(runproc.RoleLoop)); err != nil {
				logger.Warn("battencli: could not register the loop process", "slug", slug, "error", err.Error())
			}
		},
		EndedBy: func() (shedverbs.LoopEnder, bool) {
			notice, found := runproc.ReadOwnEndNotice(fabriclayout.RunProcDir(location.HubPath), slug)
			return shedverbs.LoopEnder{By: notice.String(), Resumes: notice.Resumes}, found
		},
	}
}
