// export_test.go exposes test seams and helpers to this package's external tests.
// They cover the add verb's pair-push seam, the two pull request lookup seams and the required-seam adapters.
// They also cover the hub pull runner, the parent lock take and the hibernate request reader.

package fabriccli

import (
	"context"
	"io"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// RunRecordPathsForTest returns the run-records paths the seam installer installs.
var RunRecordPathsForTest = runRecordPaths

// StatusCodecForTest returns the status codec the seam installer installs.
func StatusCodecForTest() *fabricengine.StatusCodec {
	return statusCodec()
}

// RunLocksForTest returns the run locks the seam installer installs.
func RunLocksForTest() *fabricengine.RunLocks {
	return runLocks()
}

// LiveUnsparedChildForTest exposes the anchor verb's scan of a dobby's children for a pass in flight.
func LiveUnsparedChildForTest(runProcDir string, parents []int) (int, bool, error) {
	return liveUnsparedChild(runProcDir, parents)
}

// InProcessPassOfForTest exposes the anchor verb's scan of the run-process registry for a pass a dobby runs in itself.
func InProcessPassOfForTest(runProcDir string, parents []int) (string, bool, error) {
	return inProcessPassOf(runProcDir, parents)
}

// SetOpenPRHeadsForTest replaces the open-PR lookup with lookup for the test's lifetime.
func SetOpenPRHeadsForTest(t *testing.T, lookup func(ctx context.Context, remoteURL string) (map[string]bool, error)) {
	t.Helper()
	prev := listOpenPRHeads
	listOpenPRHeads = lookup
	t.Cleanup(func() { listOpenPRHeads = prev })
}

// SetMergedPRForTest replaces the merged-PR lookup with lookup for the test's lifetime.
func SetMergedPRForTest(t *testing.T, lookup func(ctx context.Context, remoteURL, branch, tip string) (int, error)) {
	t.Helper()
	prev := findMergedPR
	findMergedPR = lookup
	t.Cleanup(func() { findMergedPR = prev })
}

// SetPairPushForTest makes "lym fabric add" push a new pair through push instead of a detached child.
// The override holds for the whole test binary.
// It returns the previous seam so a test can restore it.
func SetPairPushForTest(push func(*lymcwd.Location) error) (previous func(*lymcwd.Location) error) {
	previous = spawnPairPush
	spawnPairPush = push
	return previous
}

// HibernateDaemonLiveForTest reads the hibernate request of hub the way the anchor verb's refusal does.
func HibernateDaemonLiveForTest(hub string) (bool, error) {
	return hibernateDaemonLive(hub)
}

// HibernateEndedPhasesForTest returns a copy of the request phases the anchor verb reads as ended.
func HibernateEndedPhasesForTest() []string {
	return slices.Clone(hibernateEndedPhases)
}

// AcquireBranchLockForTest takes the parent lock of location's branch the way a fabric verb does.
func AcquireBranchLockForTest(ctx context.Context, location *lymcwd.Location, boltDir, verb string) (func(), error) {
	return acquireBranchLock(ctx, location, boltDir, verb)
}

// RunHubPullForTest runs the hub pull of the acting location l under ctx, so a test can cancel a wait on a parent lock.
func RunHubPullForTest(ctx context.Context, out io.Writer, l *lymcwd.Location) int {
	return runHubPull(ctx, out, l)
}
