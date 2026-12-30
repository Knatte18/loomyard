// paths.go — the drift module's durable and ephemeral paths, declared once.

package driftengine

import (
	"path"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/agentdirs"
	"github.com/Knatte18/loomyard/internal/lymdirs"
)

// JudgeSnapshotDir returns the directory the snapshot of the worktree worktreeName is kept in.
// hubScratch is the hub's scratch directory.
func JudgeSnapshotDir(hubScratch, worktreeName string) string {
	return filepath.Join(hubScratch, lymdirs.DriftJudgeDirName, worktreeName)
}

// driftDirName is the directory segment both the durable and the ephemeral drift directory carry.
const driftDirName = "drift"

// logsDirName is the directory segment of the durable drift logs.
const logsDirName = "logs"

// The names of the durable files.
// findingsFileName is the findings file, which lies under the logs directory.
const (
	scopeFileName     = "scope.json"
	judgedFileName    = "judged.json"
	expectedFileName  = "expected.yaml"
	judgementFileName = "judgement.yaml"
	findingsFileName  = "verify-findings.md"
)

// Paths holds every path the drift module reads or writes, joined onto one anchor root.
// The durable files lie under `_lym/drift` and are fabric-synced.
// The expectation and the judgement each lie in a folder there of the agent that writes it, and the rest is lym's.
// The ephemeral files lie under `.lym/drift` and are never tracked.
type Paths struct {
	// Scope is the durable scope record.
	Scope string
	// Judged is the durable record of the stored rulings.
	Judged string
	// Expected is the expectation, which is sealed once written.
	Expected string
	// Judgement is the file the rulings are written to;
	// it is removed once the rulings are stored.
	Judgement string
	// LogsDir holds the log of every capture, compare and child run.
	LogsDir string
	// Findings is the file under `LogsDir` that every finding is written to on a halt over the rulings.
	Findings string
	// Capture is the ephemeral capture record.
	Capture string
	// CaptureLock is the lock a running capture holds.
	CaptureLock string
	// CaptureMarker is the lock every capture holds shared from before it waits for its gate slot until it ends.
	CaptureMarker string
	// CompareMarker is the lock a running compare holds.
	CompareMarker string
	// Listing is the ephemeral identity listing of the baseline's cases.
	Listing string
	// JudgeRequest is the ephemeral request written before each ruling.
	JudgeRequest string
	// RecordsStageDir holds the copies of a records write from before it touches the durable files until its commit.
	RecordsStageDir string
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
		Expected:        filepath.Join(agentdirs.DriftExpectation(durable), expectedFileName),
		Judgement:       filepath.Join(agentdirs.DriftJudgement(durable), judgementFileName),
		LogsDir:         logsDir,
		Findings:        filepath.Join(logsDir, findingsFileName),
		Capture:         filepath.Join(ephemeral, "capture.json"),
		CaptureLock:     filepath.Join(ephemeral, "capture.lock"),
		CaptureMarker:   filepath.Join(ephemeral, "capture-marker.lock"),
		CompareMarker:   filepath.Join(ephemeral, "compare.lock"),
		Listing:         filepath.Join(ephemeral, "listing.yaml"),
		JudgeRequest:    filepath.Join(ephemeral, "judge-request.json"),
		RecordsStageDir: filepath.Join(ephemeral, "records-stage"),
		BaselineDir:     baselineDir,
		BaselineMetaDir: metaDirFor(baselineDir),
		CurrentDir:      filepath.Join(ephemeral, "current"),
	}
}

// metaDirFor returns the metadata directory of the capture directory dir: a sibling of it, so no capture lists its files.
func metaDirFor(dir string) string {
	return dir + ".meta"
}

// DirRel returns the durable drift directory relative to the anchor root, always forward-slashed.
// It is `_lym/drift`.
func DirRel() string {
	return path.Join(lymdirs.LymDirName, driftDirName)
}

// durableRel returns the anchor-relative, forward-slashed path of the file name directly in the durable drift directory.
func durableRel(name string) string {
	return path.Join(DirRel(), name)
}

// expectedRel returns the anchor-relative, forward-slashed path of the expectation.
func expectedRel() string {
	return filepath.ToSlash(filepath.Join(agentdirs.DriftExpectation(DirRel()), expectedFileName))
}
