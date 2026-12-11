// paths.go — the drift module's durable and ephemeral paths, declared once.

package driftengine

import (
	"path"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/lymdirs"
)

// JudgeSnapshotDir returns the directory the judge snapshot of the worktree worktreeName is kept in.
// hubScratch is the hub's scratch directory.
func JudgeSnapshotDir(hubScratch, worktreeName string) string {
	return filepath.Join(hubScratch, lymdirs.DriftJudgeDirName, worktreeName)
}

// driftDirName is the directory segment both the durable and the ephemeral drift directory carry.
const driftDirName = "drift"

// logsDirName is the directory segment of the durable drift logs, which the judge guard leaves out.
const logsDirName = "logs"

// The names of the durable files the records guard, the seal and the judge read.
// findingsFileName is the findings file, which lies under the logs directory.
const (
	scopeFileName     = "scope.json"
	judgedFileName    = "judged.json"
	expectedFileName  = "expected.yaml"
	judgementFileName = "judgement.yaml"
	findingsFileName  = "verify-findings.md"
)

// Paths holds every path the drift module reads or writes, joined onto one anchor root.
// The durable files lie under _lym/drift and are fabric-synced;
// the ephemeral files lie under .lym/drift and are never tracked.
type Paths struct {
	// Scope is the durable scope record.
	Scope string
	// Judged is the durable record of the judge's stored rulings; the records guard covers it with the scope record.
	Judged string
	// Expected is the expectation the expect agent writes, which Drift-Expect seals.
	Expected string
	// Judgement is the file the judge writes its rulings to, outside the records guard;
	// Drift-Verify removes it once the rulings are stored.
	Judgement string
	// LogsDir holds the log of every capture, compare and child run.
	LogsDir string
	// Findings is the file under LogsDir a Stuck over judge rulings writes every finding to; the halt names it.
	Findings string
	// Capture is the ephemeral capture record.
	Capture string
	// CaptureLock is the lock a running capture holds.
	CaptureLock string
	// CaptureMarker is the lock every capture holds shared from before it waits for its gate slot until it ends.
	CaptureMarker string
	// CompareMarker is the lock a running compare holds.
	CompareMarker string
	// Listing is the ephemeral identity listing of the baseline's cases, which Drift-Expect writes for the expect agent to read.
	Listing string
	// JudgeRequest is the ephemeral request Drift-Verify writes before each judge spawn.
	JudgeRequest string
	// BaselineDir is the directory the capture writes its profile files to.
	BaselineDir string
	// BaselineMetaDir is the directory the capture writes its metadata to, such as its provenance; drift never compares it.
	BaselineMetaDir string
	// CurrentDir holds the directory and log of every current capture a check ran.
	CurrentDir string
}

// NewPaths returns the drift paths joined onto the anchor root it is given.
func NewPaths(anchorRoot string) Paths {
	durable := filepath.Join(anchorRoot, lymdirs.LymDirName, driftDirName)
	ephemeral := filepath.Join(anchorRoot, lymdirs.DotLymDirName, driftDirName)
	baselineDir := filepath.Join(ephemeral, "baseline")
	logsDir := filepath.Join(durable, logsDirName)
	return Paths{
		Scope:           filepath.Join(durable, scopeFileName),
		Judged:          filepath.Join(durable, judgedFileName),
		Expected:        filepath.Join(durable, expectedFileName),
		Judgement:       filepath.Join(durable, judgementFileName),
		LogsDir:         logsDir,
		Findings:        filepath.Join(logsDir, findingsFileName),
		Capture:         filepath.Join(ephemeral, "capture.json"),
		CaptureLock:     filepath.Join(ephemeral, "capture.lock"),
		CaptureMarker:   filepath.Join(ephemeral, "capture-marker.lock"),
		CompareMarker:   filepath.Join(ephemeral, "compare.lock"),
		Listing:         filepath.Join(ephemeral, "listing.yaml"),
		JudgeRequest:    filepath.Join(ephemeral, "judge-request.json"),
		BaselineDir:     baselineDir,
		BaselineMetaDir: metaDirFor(baselineDir),
		CurrentDir:      filepath.Join(ephemeral, "current"),
	}
}

// metaDirFor returns the metadata directory of the capture directory dir: a sibling, so no capture lists its files.
func metaDirFor(dir string) string {
	return dir + ".meta"
}

// DirRel returns the durable drift directory relative to the anchor root, always forward-slashed.
// It is `_lym/drift`, the form a commit pathspec takes.
func DirRel() string {
	return path.Join(lymdirs.LymDirName, driftDirName)
}

// durableRel returns the anchor-relative, forward-slashed path of the durable drift file called name.
func durableRel(name string) string {
	return path.Join(DirRel(), name)
}
