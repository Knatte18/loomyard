// hubpaths.go holds the hub's directory and file names and the pure functions that build paths from them.
// It also holds the predicates over hub-level entry names.

package fabriclayout

import (
	"path"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/weftname"
)

// BoardWriteLockFile is the name of the lock file that serialises every write to the board directory.
const BoardWriteLockFile = "board.lock"

// BoardPushLockFile is the name of the Bolt checkout's absorbing push lock.
// It is held across a board sync's whole commit-and-push.
const BoardPushLockFile = "board.push.lock"

// BoardRenderManifestFile is the name of the file in the board directory that records the last render's files.
// It is never tracked.
const BoardRenderManifestFile = ".board-rendered.json"

// BoltDirName is the name of the Bolt checkout inside a hub.
// Use BoltDir(hub) to obtain the full path.
const BoltDirName = lymdirs.BoltDirName

// BoardDirName is the name of the directory holding the board's own data inside the hub.
// The board lives in the Bolt checkout, so the name is the Bolt checkout's name.
// Use BoardDir(hub) to obtain the full path.
const BoardDirName = BoltDirName

// HubSuffix is the suffix appended to a repo name to form the hub container directory:
// "loomyard" becomes "loomyard-LYMHUB".
// Use HubPath(parent, name) to obtain the full path.
const HubSuffix = "-LYMHUB"

// WorktreeStagingPrefix prefixes the name of a worktree staging directory.
// A new worktree is created in such a directory before it moves to its final path.
const WorktreeStagingPrefix = ".fabric-wt-staging-"

// RecordsLockDirName is the name of the lock directory inside a records worktree.
const RecordsLockDirName = ".weft"

// TeardownLockDirName is the directory under the hub scratch directory that holds one teardown lock file per pair slug.
const TeardownLockDirName = "teardown"

// BoltDir returns the absolute path to the Bolt checkout inside hub.
func BoltDir(hub string) string {
	return filepath.Join(hub, BoltDirName)
}

// CommandPath returns path as one argument of a printed command:
// in double quotes when it holds a space, else as it is.
func CommandPath(path string) string {
	if strings.Contains(path, " ") {
		return `"` + path + `"`
	}
	return path
}

// BoardDir returns the absolute path to the board's own data inside hub:
// board.json, its overview and design files, and its decision records.
// Everything else the Bolt checkout holds lives under BoltDir.
func BoardDir(hub string) string {
	return filepath.Join(hub, BoardDirName)
}

// stencilsDirName is the name of the stencils directory nested under the Bolt checkout's `_lym` component.
// It stays unexported: "stencils" is not a policed geometry token.
const stencilsDirName = "stencils"

// StencilsDir returns the hub-wide stencils directory, shared by every worktree, under the Bolt checkout's `_lym`.
func StencilsDir(hub string) string {
	return filepath.Join(BoltDir(hub), lymdirs.LymDirName, stencilsDirName)
}

// specsDirName is the name of the deployed-specs directory nested under the Bolt checkout's `_lym` component.
// It stays unexported: "specs" is not a policed geometry token.
const specsDirName = "specs"

// SpecsDir returns the hub-wide deployed-specs directory, shared by every worktree, under the Bolt checkout's `_lym`.
// It holds the normative docs that producer prompts point at.
func SpecsDir(hub string) string {
	return filepath.Join(BoltDir(hub), lymdirs.LymDirName, specsDirName)
}

// StencilsSubtreeRel returns the slash-separated, board-repo-relative prefix of the stencils subtree.
func StencilsSubtreeRel() string {
	return path.Join(lymdirs.LymDirName, stencilsDirName)
}

// SpecsSubtreeRel returns the slash-separated, board-repo-relative prefix of the deployed-specs subtree.
func SpecsSubtreeRel() string {
	return path.Join(lymdirs.LymDirName, specsDirName)
}

// HubScratchDir returns the hub-wide, machine-local scratch tree shared by every worktree in the hub:
// the Bolt checkout's `.lym`.
// It is the ephemeral counterpart of the durable `_lym` tree in the Bolt checkout.
// It is always a real directory, never a junction.
func HubScratchDir(hub string) string {
	return filepath.Join(BoltDir(hub), lymdirs.DotLymDirName)
}

// AdoptScratchDir returns the directory that holds the adopt check's files.
// It sits beside the log of the test suite an adopt starts.
// It is `.lym/adopt` in the Bolt checkout.
func AdoptScratchDir(hub string) string {
	return filepath.Join(HubScratchDir(hub), lymdirs.AdoptDirName)
}

// TentFilesDir returns the folder of the files that pass into and out of the tents of one worktree.
// worktree is that worktree's name.
// It is `.lym/tent/gates/<worktree>` in the Bolt checkout.
func TentFilesDir(hub, worktree string) string {
	return filepath.Join(HubScratchDir(hub), lymdirs.TentDirName, lymdirs.TentGatesDirName, worktree)
}

// TentRunsDir returns the folder of the detached gate runs that calls from inside the tents of one worktree start.
// worktree is that worktree's name.
// It is `.lym/tent/runs/<worktree>` in the Bolt checkout.
func TentRunsDir(hub, worktree string) string {
	return filepath.Join(HubScratchDir(hub), lymdirs.TentDirName, lymdirs.TentRunsDirName, worktree)
}

// ClaudeAccountsDir returns the directory that holds the Claude account file.
// It is `.lym/claude` in the Bolt checkout, a cache a fresh machine starts without.
func ClaudeAccountsDir(hub string) string {
	return filepath.Join(HubScratchDir(hub), lymdirs.ClaudeAccountsDirName)
}

// HubOfClaudeAccountsDir returns the hub whose ClaudeAccountsDir is accountDir.
// It returns an empty path for an empty accountDir.
func HubOfClaudeAccountsDir(accountDir string) string {
	if accountDir == "" {
		return ""
	}
	return filepath.Dir(filepath.Dir(filepath.Dir(accountDir)))
}

// ReportReadsDir returns the directory that holds what reports read from the archive tags.
// It is `.lym/report-reads` in the Bolt checkout, a cache a fresh machine starts without.
func ReportReadsDir(hub string) string {
	return filepath.Join(HubScratchDir(hub), lymdirs.ReportReadsDirName)
}

// FrontTaskScratchDir returns the directory that holds the front-task record and its lock.
// It also holds the output of the actions a front task runs.
// It is `.lym/fronttask` in the Bolt checkout.
func FrontTaskScratchDir(hub string) string {
	return filepath.Join(HubScratchDir(hub), lymdirs.FrontTaskDirName)
}

// ActionRunsDir returns the directory that holds the run records and logs of the board's actions.
// It is `.lym/action` in the Bolt checkout.
func ActionRunsDir(hub string) string {
	return filepath.Join(HubScratchDir(hub), lymdirs.ActionRunsDirName)
}

// ForeignWaitsFile returns the cache of this machine's reads of the other hubs' boards the hub's own entries wait on.
// It is `.lym/foreign-waits.json` in the Bolt checkout, which a fresh machine starts without.
func ForeignWaitsFile(hub string) string {
	return filepath.Join(HubScratchDir(hub), lymdirs.ForeignWaitsFileName)
}

// UnfinishedMoveFile returns the record of a move of the hub that has not ended.
// It is `.lym/unfinished-move.json` in the Bolt checkout, so it goes where the hub's folder goes.
func UnfinishedMoveFile(hub string) string {
	return filepath.Join(HubScratchDir(hub), lymdirs.UnfinishedMoveFileName)
}

// RewriteFormatLockPath returns the lock file whose holder alone formats a rewritten block in the hub.
// It is `.lym/rewrite-format.lock` in the Bolt checkout.
func RewriteFormatLockPath(hub string) string {
	return filepath.Join(HubScratchDir(hub), lymdirs.RewriteFormatLockName)
}

// HubStopLockPath returns the lock file that is held exclusively for as long as a stop of the whole hub runs.
// It is `.lym/hub-stop.lock` in the Bolt checkout.
func HubStopLockPath(hub string) string {
	return filepath.Join(HubScratchDir(hub), lymdirs.HubStopLockName)
}

// HubLogsDir returns the hub-level directory where the shared per-hub reed server writes its runtime log.
// It is `logs` in the Bolt checkout's `.lym`.
func HubLogsDir(hub string) string {
	return filepath.Join(HubScratchDir(hub), "logs")
}

// LogArchiveDir returns the hub-level directory where a torn-down pair's logs are archived and pruned.
// It is `log-archive` in the Bolt checkout's `.lym`.
// It is never tracked.
func LogArchiveDir(hub string) string {
	return filepath.Join(HubScratchDir(hub), "log-archive")
}

// RunProcDir returns the hub-level directory holding the owner record of the processes a run starts.
// It is `runproc` in the Bolt checkout's `.lym`.
// It is never tracked.
func RunProcDir(hub string) string {
	return filepath.Join(HubScratchDir(hub), lymdirs.RunProcDirName)
}

// PusherStderrSuffix ends the name of the file a target's detached pushers append their standard error to.
const PusherStderrSuffix = ".stderr"

// PusherStatePath returns the file ending in suffix that belongs to the target of the pusher flags name.
// Every such file of one target shares its name up to the suffix: `board`, `landing`,
// or the name of the records worktree paired with the code worktree in flags.
// It lies in `pusher` in the Bolt checkout's `.lym`.
// It is never tracked.
func PusherStatePath(hub string, flags PusherFlags, suffix string) string {
	var name string
	switch {
	case flags.Board:
		name = "board"
	case flags.Landing:
		name = "landing"
	default:
		name = filepath.Base(flags.Worktree) + weftname.Suffix
	}
	return filepath.Join(HubScratchDir(hub), lymdirs.PusherDirName, name+suffix)
}

// HubPath returns the absolute path to the hub container directory for the given repo name inside parent.
func HubPath(parent, name string) string {
	return filepath.Join(parent, name+HubSuffix)
}

// portalsDirName and launchersDirName are hub-level container names that no verb writes.
// They stay reserved, so no pair can claim the name of an entry a hub may hold.
const (
	portalsDirName   = "_portals"
	launchersDirName = "_launchers"
)

// HubReservedNames returns the hub-structural names that must never wire a per-worktree junction:
// the Bolt checkout, `_portals` and `_launchers`.
// `.lym` is not a member: listing it would keep it from being wired into each worktree.
// It would also keep it from ever being torn down.
// It is reserved through a separate structural set.
func HubReservedNames() []string {
	return []string{BoltDirName, portalsDirName, launchersDirName}
}

// IsReservedHubName reports whether name is a hub-level entry name that a worktree slug must never claim.
// It covers the hub-structural names and the structural directory names.
// The caller's junctionNames, which come from fabric config, are reserved too.
// It refuses `_lym` and `.lym` even when the config names neither.
func IsReservedHubName(name string, junctionNames []string) bool {
	for _, reserved := range HubReservedNames() {
		if name == reserved {
			return true
		}
	}
	for _, structuralName := range StructuralCommittedDirs() {
		if name == structuralName {
			return true
		}
	}
	for _, structuralName := range StructuralNeverCommittedDirs() {
		if name == structuralName {
			return true
		}
	}
	for _, junctionName := range junctionNames {
		if name == junctionName {
			return true
		}
	}
	return false
}

// orphanFirstSightFileName is the file under the hub's orphan directory that holds the record of orphan pairs.
const orphanFirstSightFileName = "first-sight.json"

// OrphanFirstSightPath returns the machine-local record of when the dobby saw and noticed each orphan pair of the hub:
// <HubScratchDir(hubPath)>/<lymdirs.OrphanDirName>/first-sight.json.
// A pair removal does not take it, since it sits under the hub's `.lym` and never in a pair.
func OrphanFirstSightPath(hubPath string) string {
	return filepath.Join(HubScratchDir(hubPath), lymdirs.OrphanDirName, orphanFirstSightFileName)
}

// TeardownLockPath returns the lock file that orders slug's pair against its pushes:
// <HubScratchDir(hubPath)>/teardown/<slug>.lock.
// A push of the pair takes it shared; a mutation of the pair takes it exclusive.
func TeardownLockPath(hubPath, slug string) string {
	return filepath.Join(HubScratchDir(hubPath), TeardownLockDirName, slug+".lock")
}

// HandOverMarkPath returns the file that holds this machine's hand-over mark of slug:
// <HubScratchDir(hubPath)>/<lymdirs.HandOverDirName>/<slug>.json.
func HandOverMarkPath(hubPath, slug string) string {
	return filepath.Join(HubScratchDir(hubPath), lymdirs.HandOverDirName, slug+".json")
}

// RecordsLockDirPath returns the lock directory path inside the records worktree at recordsWorktreePath.
// It builds the path only and does not create the directory.
func RecordsLockDirPath(recordsWorktreePath string) string {
	return filepath.Join(recordsWorktreePath, RecordsLockDirName)
}

// moveRecordFile is the name of the move record file in a records worktree's lock directory.
const moveRecordFile = "anchor-move.json"

// MoveRecordPath returns where the move record of the weft worktree at weftPath lives.
// It sits in the weft's lock directory, which git excludes and no move touches.
func MoveRecordPath(weftPath string) string {
	return filepath.Join(RecordsLockDirPath(weftPath), moveRecordFile)
}

// originRecordDirName and originRecordFileName are the origin record's path segments under the durable lym directory.
// This package declares them alone.
const (
	originRecordDirName  = "fabric"
	originRecordFileName = "origin.json"
)

// OriginRecordRel returns the origin record's path relative to a worktree's anchor.
func OriginRecordRel() string {
	return filepath.Join(lymdirs.LymDirName, originRecordDirName, originRecordFileName)
}

// InWorktreeStaging reports whether path lies under a worktree staging directory.
// A worktree being created sits in such a directory until it moves to its final path.
func InWorktreeStaging(path string) bool {
	for _, part := range strings.Split(filepath.ToSlash(path), "/") {
		if strings.HasPrefix(part, WorktreeStagingPrefix) {
			return true
		}
	}
	return false
}
