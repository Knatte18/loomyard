// reinterpret.go applies each registered reinterpretation once to the board's base files.
// It mails the values each one rewrote or flagged to the hub's orch through the installed notifier.
// It also carries the board entries' beam settings into this machine's worktrees once per machine.
// Once per machine too, it renames beam.autonomy's unattended to full in those worktrees' local files.
// It also runs each registered reinterpretation's carry of the local layers once per machine.
// On every walk it renames beam.autonomy's retired off, false and true to halts there.

package hubreconcile

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/configreg"
	"github.com/Knatte18/loomyard/internal/configsync"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/logger"
)

// Notifier posts line to the orch of the hub whose Bolt checkout is boardDir and reports whether the mail was posted.
type Notifier func(boardDir, line string) (posted bool, err error)

var installedNotifier atomic.Pointer[Notifier]

// InstallNotifier stores n as the process's notifier, which a walk mails its reconcile notices through.
// It returns a function that reinstates the previous notifier.
func InstallNotifier(n Notifier) (restore func()) {
	previous := installedNotifier.Swap(&n)
	return func() { installedNotifier.Store(previous) }
}

// noticePrefix opens the mail a walk sends, so the orch tells it from operator input.
const noticePrefix = "[reconcile notice]"

// reinterpretationModules lists the modules whose reinterpretations a walk applies.
// It is a variable so a test can register a reinterpretation of its own.
var reinterpretationModules = configreg.Modules

// applyReinterpretations applies every reinterpretation of modules whose board marker is absent.
// It applies each one to its module's hub base file at boardDir.
// It judges the file's values against the hub's code worktrees, the prime first.
// It writes each marker after the file.
// An absent base file holds no value to carry across, so only its marker is written.
// A change that reads beyond that file runs Rewrite with no bytes instead.
// A change that judges the board's entries does so whether or not the base file is present.
// It returns the board-relative paths it wrote and one line per value rewritten or flagged.
// A line about a base file names the module's file.
// It also returns the entry carry of each change it applied that carries the board entries' run_settings.
func applyReinterpretations(modules []configreg.Module, boardDir string, worktrees []configengine.HubWorktree) (written, lines []string, entryCarries []entryCarry, err error) {
	for _, module := range modules {
		for _, change := range module.Reinterpretations {
			marker := configengine.ReinterpretedMarker(boardDir, change.ID)
			if fileExists(marker) {
				continue
			}
			if change.CarryEntrySettings != nil {
				entryCarries = append(entryCarries, change.CarryEntrySettings)
			}
			path := configengine.ConfigFile(boardDir, module.Name)
			fileError := func(err error) error { return &configsync.FileError{Module: module.Name, Path: path, Err: err} }
			existing, err := os.ReadFile(path)
			absent := errors.Is(err, fs.ErrNotExist)
			switch {
			case absent && !change.RunsWithoutFile:
			case err != nil && !absent:
				return nil, nil, nil, fileError(err)
			default:
				rewritten, rewrote, flagged, err := change.Rewrite(existing, worktrees)
				if err != nil {
					return nil, nil, nil, fileError(fmt.Errorf("reinterpretation %s: %w", change.ID, err))
				}
				if !bytes.Equal(rewritten, existing) {
					if err := fsx.AtomicWriteBytes(path, rewritten); err != nil {
						return nil, nil, nil, fileError(err)
					}
					written = append(written, configengine.ConfigFileRel(module.Name))
				}
				for _, line := range append(rewrote, flagged...) {
					lines = append(lines, module.Name+".yaml "+line)
				}
			}
			if change.FlagEntries != nil {
				lines = append(lines, change.FlagEntries(boardDir)...)
			}
			markerRel, err := writeReinterpretedMarker(boardDir, change.ID)
			if err != nil {
				return nil, nil, nil, err
			}
			written = append(written, markerRel)
		}
	}
	return written, lines, entryCarries, nil
}

// entryCarry rewrites one board entry's run_settings across a reinterpretation's change.
type entryCarry = func(settings map[string]any) (map[string]any, []string)

// MarkReinterpretationsOnFirstWrite marks every registered reinterpretation on a board that has no config yet.
// That is a board at boardDir holding no registered module's config file.
// Such a hub holds no earlier value whose meaning changed, so no change is to be applied to what is written there next.
// It must therefore run before the board's first config write.
// It returns the board-relative paths of the markers it wrote, and none for a board that holds a module's config file.
func MarkReinterpretationsOnFirstWrite(boardDir string) (written []string, err error) {
	for _, module := range configreg.Modules() {
		if fileExists(configengine.ConfigFile(boardDir, module.Name)) {
			return nil, nil
		}
	}
	for _, module := range reinterpretationModules() {
		for _, change := range module.Reinterpretations {
			if fileExists(configengine.ReinterpretedMarker(boardDir, change.ID)) {
				continue
			}
			markerRel, err := writeReinterpretedMarker(boardDir, change.ID)
			if err != nil {
				return nil, err
			}
			written = append(written, markerRel)
		}
	}
	return written, nil
}

// writeReinterpretedMarker writes the board marker of the reinterpretation named id and returns its board-relative path.
func writeReinterpretedMarker(boardDir, id string) (string, error) {
	marker := configengine.ReinterpretedMarker(boardDir, id)
	if err := fsx.AtomicWriteBytes(marker, nil); err != nil {
		return "", fmt.Errorf("write reinterpretation marker %s: %w", marker, err)
	}
	return configengine.ReinterpretedMarkerRel(id), nil
}

// notifyReinterpretations logs what the walk's reinterpretations rewrote or flagged.
// It mails that as one line to the hub's orch through the installed notifier.
// With no lines, it sends nothing; with no notifier installed, or a mail not posted, the log holds the line alone.
func notifyReinterpretations(boardDir, label string, lines []string) {
	if len(lines) == 0 {
		return
	}
	line := fmt.Sprintf("%s lym build %s changed what a value in the hub's config means, and the reconcile carried the hub's files across or flagged what it left: %s", noticePrefix, label, strings.Join(lines, "; "))
	logger.Warn("hubreconcile: a reinterpretation rewrote or flagged a hub config value", "board", boardDir, "lines", lines)
	mailOrch(boardDir, line)
}

// hubWorktrees tells a reinterpretation the hub's code worktrees: each one's name in the hub and its anchor directory.
func hubWorktrees(worktrees []fabriclayout.CodeWorktree) []configengine.HubWorktree {
	told := make([]configengine.HubWorktree, 0, len(worktrees))
	for _, w := range worktrees {
		told = append(told, configengine.HubWorktree{Name: filepath.Base(w.Path), Anchor: w.Anchor, Main: w.Main})
	}
	return told
}

// carryBeamTaskSettings writes the board entries' beam settings into this machine's worktrees, once per machine.
// The local layers it writes are untracked, so the board's shared reinterpretation marker cannot guard it:
// another machine's walk would mark the hub done while this machine's worktrees still lack the settings.
// A marker beside the build stamp guards it instead.
// A board that cannot be read leaves that marker unwritten, so the next walk tries again.
// What it carried or flagged goes to the hub's orch.
func carryBeamTaskSettings(geom Geometry, worktrees []fabriclayout.CodeWorktree, label string) {
	marker := geom.carriedMarker(dobbyengine.PerTaskSettingsReinterpretationID)
	if fileExists(marker) {
		return
	}
	before := snapshotAnchors(worktrees)
	carried, flagged, err := dobbyengine.CarryBeamTaskSettings(geom.BoardDir, hubWorktrees(worktrees))
	recordAnchorChanges(geom.BoardDir, before)
	if err != nil {
		logger.Warn("hubreconcile: the beam settings of the board's entries were not carried, and the next walk tries again", "board", geom.BoardDir, "error", err)
		return
	}
	if err := fsx.AtomicWriteBytes(marker, nil); err != nil {
		logger.Warn("hubreconcile: the marker of the carried beam settings was not written, so the next walk carries them again", "marker", marker, "error", err)
	}
	notifyCarried(geom.BoardDir, label, "carried the beam settings of the board's entries into this machine's worktrees", append(carried, flagged...))
}

// carryAutonomyFull renames beam.autonomy's unattended to full in this machine's local beam.yaml files, once per machine.
// Those files are untracked, so the board's shared reinterpretation marker cannot guard the rename,
// and a marker beside the build stamp guards it instead.
// What it rewrote or flagged goes to the hub's orch.
func carryAutonomyFull(geom Geometry, worktrees []fabriclayout.CodeWorktree, label string) {
	marker := geom.carriedMarker(dobbyengine.AutonomyFullReinterpretationID)
	if fileExists(marker) {
		return
	}
	before := snapshotAnchors(worktrees)
	carried, flagged := dobbyengine.CarryAutonomyFull(hubWorktrees(worktrees))
	recordAnchorChanges(geom.BoardDir, before)
	if err := fsx.AtomicWriteBytes(marker, nil); err != nil {
		logger.Warn("hubreconcile: the marker of the renamed autonomy level was not written, so the next walk renames it again", "marker", marker, "error", err)
	}
	notifyCarried(geom.BoardDir, label, "carried the renaming of beam.autonomy's unattended to full into this machine's worktrees,"+
		" so an earlier notice's flag on a file rewritten here needs no step", append(carried, flagged...))
}

// carryAutonomyLevels renames beam.autonomy's retired off, false and true to halts.
// It rewrites this machine's local beam.yaml files.
// It runs on every walk with no marker, so a value an older build writes into a local file later is carried too.
// What it rewrote or flagged goes to the hub's orch.
func carryAutonomyLevels(geom Geometry, worktrees []fabriclayout.CodeWorktree, label string) {
	before := snapshotAnchors(worktrees)
	carried, flagged := dobbyengine.CarryAutonomyLevels(hubWorktrees(worktrees))
	recordAnchorChanges(geom.BoardDir, before)
	notifyCarried(geom.BoardDir, label, "carried the renaming of beam.autonomy's off, false and true to halts into this machine's worktrees,"+
		" so an earlier notice's flag on a file rewritten here needs no step", append(carried, flagged...))
}

// carryLocalLayers runs each registered reinterpretation's carry of the local layers in this machine's worktrees.
// Each runs once per machine, behind a marker of its own beside the build stamp.
// What each rewrote or flagged goes to the hub's orch.
func carryLocalLayers(geom Geometry, worktrees []fabriclayout.CodeWorktree, label string) {
	for _, module := range reinterpretationModules() {
		for _, change := range module.Reinterpretations {
			marker := geom.carriedMarker(change.ID)
			if change.CarryLocal == nil || fileExists(marker) {
				continue
			}
			before := snapshotAnchors(worktrees)
			carried, flagged := change.CarryLocal(hubWorktrees(worktrees))
			recordAnchorChanges(geom.BoardDir, before)
			if err := fsx.AtomicWriteBytes(marker, nil); err != nil {
				logger.Warn("hubreconcile: the marker of a carried local-layer change was not written, so the next walk carries it again", "marker", marker, "error", err)
			}
			notifyCarried(geom.BoardDir, label, fmt.Sprintf("carried the change %s into this machine's worktrees' local %s files", change.ID, module.Name),
				append(carried, flagged...))
		}
	}
}

// notifyCarried logs what a once-per-machine carry, described by what, wrote or flagged.
// It mails that as one line to the hub's orch through the installed notifier; with no lines, it sends nothing.
func notifyCarried(boardDir, label, what string, lines []string) {
	if len(lines) == 0 {
		return
	}
	line := fmt.Sprintf("%s lym build %s %s: %s", noticePrefix, label, what, strings.Join(lines, "; "))
	logger.Info("hubreconcile: a change was carried into this machine's worktrees", "board", boardDir, "change", what, "lines", lines)
	mailOrch(boardDir, line)
}

// mailOrch mails line to the orch of the hub whose Bolt checkout is boardDir through the installed notifier;
// with no notifier installed, a failed mail or no orch recorded, the log holds the line alone.
func mailOrch(boardDir, line string) {
	notifier := installedNotifier.Load()
	if notifier == nil {
		logger.Warn("hubreconcile: no notifier is installed, so the orch is not mailed", "line", line)
		return
	}
	posted, err := (*notifier)(boardDir, line)
	switch {
	case err != nil:
		logger.Warn("hubreconcile: mailing the orch failed", "line", line, "error", err)
	case !posted:
		logger.Warn("hubreconcile: the hub records no orch to mail", "line", line)
	}
}
