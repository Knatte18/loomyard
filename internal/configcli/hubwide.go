// hubwide.go — the board-dir branch of the config verbs.
//
// A hub-wide module's file, and any module's repo default (--layer default), is read and written at the board dir.
// Its edits are committed in the Bolt checkout through a commit seam, where a worktree-layer write syncs fabric.

package configcli

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/configreg"
	"github.com/Knatte18/loomyard/internal/configsync"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

// configDirs holds what a config verb addresses:
// the worktree's base dir, the hub's board dir, and the layer --layer selected.
type configDirs struct {
	worktree string
	board    string
	// root is the worktree root, which a hub-wide write's check of a command dir resolves a relative dir against.
	root string
	// location is the worktree's place in its hub, which a write that depends on the worktree's kind reads.
	location *lymcwd.Location

	// layer is the --layer value: empty, or one of the four layer names.
	// Empty selects the module's own default, the worktree file of a per-worktree module and the hub file of a hub-wide one.
	layer string

	// hubWriteGuard, when set, is called before a hub-wide write and returns a refusal message, or "" to allow it.
	// A print or a per-worktree write never calls it, so those spawn no git.
	hubWriteGuard func() (string, error)

	// afterWrite, when set, is called with the module's name after the menu's editor save of that module succeeds.
	afterWrite func(module string)

	// why is the --why text, the reason recorded with each event a write makes; empty when none was given.
	why string
}

// hubWriteRefusal returns a refusal message when a hub-wide write from l must not go through, and "" when it may.
// A write is refused from a worktree that is not the hub's prime.
// It is refused from a session whose strandName parses as a name carrying a slug, wherever its worktree resolves.
// The hub orch's slug-free name and an empty name pass.
// The refusal guards a mistaken write, not a determined agent:
// it reads the strand name the caller passes and nothing else about the session.
func hubWriteRefusal(l *lymcwd.Location, strandName string) (string, error) {
	if agentname.TaskSlug(strandName) != "" {
		return fmt.Sprintf("a hub-wide config write is refused from the task session %s; way forward: the operator or the hub orch runs the write from the prime worktree", strandName), nil
	}
	isPrime, err := fabricengine.IsPrimeWorktree(l)
	if err != nil {
		return "", fmt.Errorf("resolve the hub's prime worktree: %w", err)
	}
	if !isPrime {
		return fmt.Sprintf("a hub-wide config write is refused from the task worktree %s; way forward: the operator or the hub orch runs the write from the hub's prime worktree", l.WorktreeName), nil
	}
	return "", nil
}

// refuseHubWrite runs the hub-wide write guard.
// When the guard refuses or fails, it writes the JSON error to out and reports true with the exit code to return.
// A nil guard allows the write.
func (d configDirs) refuseHubWrite(out io.Writer) (exitCode int, refused bool) {
	if d.hubWriteGuard == nil {
		return 0, false
	}
	refusal, err := d.hubWriteGuard()
	if err != nil {
		return output.Err(out, err.Error()), true
	}
	if refusal != "" {
		return output.Err(out, refusal), true
	}
	return 0, false
}

// dirsOf returns the config base dirs for the worktree l resolves to.
// The board is empty when the hub's board dir does not exist, as for a worktree that belongs to no hub.
func dirsOf(l *lymcwd.Location) configDirs {
	return configDirs{worktree: baseDirOf(l), board: fabricengine.ConfigDirs(l).Board, root: l.WorktreePath(), location: l}
}

// layerNames are the values --layer takes.
var layerNames = []configengine.Layer{configengine.LayerDefault, configengine.LayerWorktree, configengine.LayerMachine, configengine.LayerLocal}

// validLayer reports whether layer is empty or one of the four layer names.
func validLayer(layer string) bool {
	return layer == "" || slices.Contains(layerNames, configengine.Layer(layer))
}

// engineDirs returns the directories configengine addresses a layer file by.
func (d configDirs) engineDirs() configengine.Dirs {
	return configengine.Dirs{Anchor: d.worktree, Board: d.board}
}

// selectedLayer returns the layer a verb addresses for module.
// An empty --layer selects the module's own default.
// --layer worktree on a hub-wide module is refused with the ways forward.
// A hub-wide module's default with no board is the worktree layer, the one file a standalone worktree has.
// --layer machine is refused on a module that classifies no machine key.
func (d configDirs) selectedLayer(module configreg.Module) (configengine.Layer, error) {
	switch {
	case d.layer == "" && module.HubWide && d.board == "":
		return configengine.LayerWorktree, nil
	case d.layer == "" && module.HubWide:
		return configengine.LayerDefault, nil
	case d.layer == "":
		return configengine.LayerWorktree, nil
	case d.layer == string(configengine.LayerWorktree) && module.HubWide:
		return "", fmt.Errorf("%s is a hub-wide module and has no worktree file; way forward: --layer default from the hub's prime worktree, or --layer local", module.Name)
	case d.layer == string(configengine.LayerMachine) && !module.HubWide && !configengine.HasMachineLayer(module.Spec()):
		return "", fmt.Errorf("%s is a per-worktree module with no machine key, so it has no machine file; way forward: --layer local", module.Name)
	case d.layer == string(configengine.LayerMachine) && !configengine.HasMachineLayer(module.Spec()):
		return "", fmt.Errorf("%s has no machine key; way forward: \"lym config %s\" from the hub's prime worktree", module.Name, module.Name)
	}
	return configengine.Layer(d.layer), nil
}

// layerFile returns the selected layer's file of module and the layer.
func (d configDirs) layerFile(module configreg.Module) (string, configengine.Layer, error) {
	layer, err := d.selectedLayer(module)
	if err != nil {
		return "", "", err
	}
	path, applies := configengine.LayerFile(d.engineDirs(), module.Spec(), layer)
	if !applies {
		return "", "", fmt.Errorf("the %s layer of %s does not apply here", layer, module.Name)
	}
	return path, layer, nil
}

// hubCommitFunc runs write under the board write lock and commits the one module file it wrote in the Bolt checkout.
// It returns write's own error unwrapped when write fails, and any commit or push failure otherwise.
type hubCommitFunc func(module string, write func() error) error

// errHubFileChanged marks an editor edit refused because the hub file changed while the editor was open.
var errHubFileChanged = errors.New("hub config file changed while the editor was open")

// errHubFileLoad marks an editor edit refused because the module's loader rejects the hub file with the edit.
var errHubFileLoad = errors.New("hub config file would not load with the edit")

// newHubCommit returns the hub-commit seam over the board repo at boardDir:
// a scoped commit of the module file under the board write lock, then a push.
func newHubCommit(boardDir string) hubCommitFunc {
	return func(module string, write func() error) error {
		bolt := fabricengine.NewBolt(boardDir)
		opts := fabricengine.EnvSyncOptions()
		_, _, err := bolt.CommitWritten("config: edit "+module, func() ([]string, error) {
			if err := write(); err != nil {
				return nil, err
			}
			return []string{configengine.ConfigFileRel(module)}, nil
		}, opts)
		if err != nil {
			return err
		}
		if _, err := bolt.Push(opts); err != nil {
			return err
		}
		boardengine.SettleOwedPush(boardDir)
		return nil
	}
}

// reconcileDefaultLayer reconciles every module's file under the hub's board dir and reports the reconcile envelope.
// It seeds absent bases sparse from the prime's anchor and never fills a present base that is not seed-only;
// a present seed-only file follows its template against the template base kept beside it.
// A dry run writes nothing and takes no guard.
// apply is refused when guard refuses.
// Otherwise it holds the board write lock and runs a dry run first,
// so a file that fails to parse leaves every file unwritten.
// Then the reconcile writes, its files are committed in the Bolt checkout and the commit is pushed.
// A write that fails part-way is undone, restoring every config file of the board dir.
// A write that succeeded but was not committed, or was committed but not pushed, is reported as an error.
// The error names the files left for the next board sync.
// A successful apply that rewrote a file of a module holding a setting the board shows re-renders the board.
func reconcileDefaultLayer(l *lymcwd.Location, out io.Writer, apply bool, guard func() (string, error)) int {
	board := fabricengine.ConfigDirs(l).Board
	if board == "" {
		return output.Err(out, "reconcile --layer default needs a hub's board dir, and this checkout is not a hub; way forward: run it with no --layer")
	}
	worktrees, err := fabricengine.CodeWorktrees(l.WorktreePath())
	if err != nil {
		return output.Err(out, fmt.Sprintf("list the hub's code worktrees: %v", err))
	}
	primeAnchor := ""
	for _, w := range worktrees {
		if w.Main {
			primeAnchor = w.Anchor
		}
	}
	opts := configsync.HubWideOptions{SeedDefaults: true, PruneUnknown: true, RemoveRetiredStubs: true}

	if !apply {
		results, err := configsync.ReconcileHubWideAt(board, primeAnchor, opts)
		if err != nil {
			return output.Err(out, fmt.Sprintf("reconcile: %v", err))
		}
		return output.Ok(out, reconcileEnvelope(false, results))
	}

	refusal, err := guard()
	if err != nil {
		return output.Err(out, err.Error())
	}
	if refusal != "" {
		return output.Err(out, refusal)
	}
	bolt := fabricengine.NewBolt(board)
	syncOpts := fabricengine.EnvSyncOptions()
	var results []configsync.Result
	var written []string
	_, committed, commitErr := bolt.CommitWritten("config: reconcile the board dir's files", func() ([]string, error) {
		if _, err := configsync.ReconcileHubWideAt(board, primeAnchor, opts); err != nil {
			return nil, err
		}
		prior, err := snapshotBoardConfig(board)
		if err != nil {
			return nil, err
		}
		applyOpts := opts
		applyOpts.Apply = true
		results, err = configsync.ReconcileHubWideAt(board, primeAnchor, applyOpts)
		if err != nil {
			results = nil
			return nil, restoreBoardConfig(prior, err)
		}
		for _, result := range results {
			written = append(written, result.ChangedFilesRel()...)
		}
		return written, nil
	}, syncOpts)
	switch {
	case commitErr != nil && results == nil:
		return output.Err(out, fmt.Sprintf("reconcile: %v", commitErr))
	case commitErr != nil:
		return output.Err(out, fmt.Sprintf("reconciled %s in %s but did not commit them: %v; the next board sync commits them", strings.Join(written, ", "), board, commitErr))
	}
	if committed {
		if _, pushErr := bolt.Push(syncOpts); pushErr != nil {
			return output.Err(out, fmt.Sprintf("reconciled %s in %s and committed them in %s but did not push: %v; the next board push carries them", strings.Join(written, ", "), board, fabriclayout.BoltDirName, pushErr))
		}
		boardengine.SettleOwedPush(board)
	}
	refreshBoardAfterReconcile(l, results)
	return output.Ok(out, reconcileEnvelope(true, results))
}

// snapshotBoardConfig reads every file in the board's config dir and each registry module's config file there.
// It also reads each seed-only module's template base.
// An absent module file or base maps to a snapshot of absence.
func snapshotBoardConfig(board string) (map[string]fileSnapshot, error) {
	prior := make(map[string]fileSnapshot)
	configDir := configengine.ConfigDir(board)
	entries, err := os.ReadDir(configDir)
	if err != nil && !os.IsNotExist(err) {
		return nil, fmt.Errorf("snapshot config dir %s: %w", configDir, err)
	}
	paths := make([]string, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() {
			paths = append(paths, filepath.Join(configDir, entry.Name()))
		}
	}
	for _, module := range configreg.Modules() {
		paths = append(paths, configengine.ConfigFile(board, module.Name))
		if module.SeedOnly {
			paths = append(paths, configengine.TemplateBaseFile(board, module.Name))
		}
	}
	for _, path := range paths {
		snap, err := snapshotFile(path)
		if err != nil {
			return nil, err
		}
		prior[path] = snap
	}
	return prior, nil
}

// restoreBoardConfig puts back every file of prior that differs from its snapshot and returns cause, joined with any restore failure.
// A file already as snapshotted is left alone, so a failure before any write reports no restore failure.
func restoreBoardConfig(prior map[string]fileSnapshot, cause error) error {
	for path, snap := range prior {
		current, err := snapshotFile(path)
		if err == nil && current.existed == snap.existed && bytes.Equal(current.data, snap.data) {
			continue
		}
		cause = rollBack(path, snap, cause)
	}
	return cause
}

// fileSnapshot is a file's bytes, or its absence, taken so a failed write can put the file back.
type fileSnapshot struct {
	data    []byte
	existed bool
}

func snapshotFile(path string) (fileSnapshot, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return fileSnapshot{}, nil
	}
	if err != nil {
		return fileSnapshot{}, fmt.Errorf("read config file: %w", err)
	}
	return fileSnapshot{data: data, existed: true}, nil
}

// rollBack puts path back to snap and returns cause.
// A failed restore is joined into the returned error, which then names path as possibly invalid.
func rollBack(path string, snap fileSnapshot, cause error) error {
	var restoreErr error
	if snap.existed {
		restoreErr = fsx.AtomicWriteBytes(path, snap.data)
	} else if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		restoreErr = err
	}
	if restoreErr != nil {
		return errors.Join(cause, fmt.Errorf("restoring %s failed, it may be invalid: %w", path, restoreErr))
	}
	return cause
}

// defaultDeniedError words the refusal of a write of key, which module's board file never takes.
// The way forward is the prime's own worktree file, whose value every worktree below the prime inherits.
func defaultDeniedError(module configreg.Module, key string) error {
	return fmt.Errorf("%s takes no value from the hub's default file: a task's value is read up the board's project chain to the prime, and the prime's own value is the hub's; way forward: run \"lym config %s --set %s=<value>\" from the hub's prime worktree",
		configengine.KeyName(module.Name, key), module.Name, key)
}

// refuseDefaultDeniedSet refuses a set naming a key the module's DefaultDenied names, whatever value the file holds.
func refuseDefaultDeniedSet(module configreg.Module, setKeys []string) error {
	for _, key := range setKeys {
		if slices.Contains(module.DefaultDenied, key) {
			return defaultDeniedError(module, key)
		}
	}
	return nil
}

// refuseDefaultDeniedEdit refuses an editor save that adds a key the module's DefaultDenied names, or changes its value.
// A save that keeps such a key at its existing value passes, so a file that still holds one stays editable.
// A document that does not parse is left to the strict load that follows.
func refuseDefaultDeniedEdit(module configreg.Module, before, after []byte) error {
	if len(module.DefaultDenied) == 0 {
		return nil
	}
	var was, now map[string]any
	if yaml.Unmarshal(after, &now) != nil {
		return nil
	}
	if yaml.Unmarshal(before, &was) != nil {
		was = nil
	}
	for _, key := range module.DefaultDenied {
		value, set := now[key]
		if !set {
			continue
		}
		if old, held := was[key]; held && reflect.DeepEqual(old, value) {
			continue
		}
		return defaultDeniedError(module, key)
	}
	return nil
}

// refuseMovedAwayEdit refuses an editor save holding a key the spec's MovedAway names.
// The refusal names the first such key, in path order, and the new full key, and gives the new module as its way forward.
// A spec with no MovedAway passes every document.
// So does a document that does not parse, which the strict load that follows refuses.
func refuseMovedAwayEdit(spec configengine.Spec, saved []byte) error {
	if len(spec.MovedAway) == 0 {
		return nil
	}
	paths, err := yamlengine.LeafPaths(saved, nil, false)
	if err != nil {
		return nil
	}
	for _, path := range paths {
		newName, moved := configengine.MovedAwayName(spec, path)
		if !moved {
			continue
		}
		newModule, _, _ := strings.Cut(newName, ".")
		return fmt.Errorf("key %s was moved to %s; way forward: set it with \"lym config %s\"", configengine.KeyName(spec.Name, path), newName, newModule)
	}
	return nil
}

// validateHubFile loads module's board file strictly, alone, so a malformed edit never reaches the Bolt checkout.
func validateHubFile(boardDir string, module configreg.Module) error {
	_, err := configengine.Load(configengine.Dirs{Board: boardDir}, module.Spec())
	return err
}

// checkHubModule loads module's board file alone through its own loader.
// For a module that declares commands, it checks each command dir, resolving relative dirs against the worktree root.
// A hub-wide write runs only from the prime, so a dir is checked against the prime.
// A module with a hub check in hubgeom.HubConfigChecks is checked against the places of the hub that check reads.
func checkHubModule(dirs configDirs, module configreg.Module) error {
	boardDirs := configengine.Dirs{Board: dirs.board}
	if err := checkModuleWrite(module, boardDirs); err != nil {
		return err
	}
	if check, held := hubgeom.HubConfigChecks()[module.Name]; held {
		if err := check(dirs.board); err != nil {
			return err
		}
	}
	if module.CheckDirs == nil {
		return nil
	}
	return module.CheckDirs(boardDirs, dirs.root, dirs.worktree)
}

// reportHubWrite turns the outcome of a hub-commit round trip into the command's envelope.
// writeErr is the write closure's own error, which tells a refused write from a failed commit.
// A written module with a write notice carries it in the envelope's notice field.
func reportHubWrite(out io.Writer, module configreg.Module, path string, commitErr, writeErr error, extra map[string]any) int {
	switch {
	case writeErr != nil:
		return output.Err(out, fmt.Sprintf("%v; %s unchanged", writeErr, path))
	case commitErr != nil:
		return output.Err(out, fmt.Sprintf("edited %s but it is uncommitted: %v; the next board sync commits it", path, commitErr))
	}
	fields := map[string]any{
		"module":  module.Name,
		"message": fmt.Sprintf("edited and committed %s in %s", path, fabriclayout.BoltDirName),
	}
	if module.WriteNotice != "" {
		fields["notice"] = module.WriteNotice
	}
	for key, value := range extra {
		fields[key] = value
	}
	return output.Ok(out, fields)
}

// setHubWide applies write to a hub-wide module's file at the board dir and commits it in the Bolt checkout.
// The file is validated strictly before the commit, then loaded alone through the module's own loader.
// Its command dirs are checked against the prime, and the file is restored on any failure.
// The check refuses the write only with a failure the file did not already have.
// setKeys are the keys a set names, nil for an unset; one the board file never takes is refused before the write.
func setHubWide(dirs configDirs, out io.Writer, module configreg.Module, write layerWrite, setKeys []string, commit hubCommitFunc) int {
	path := configengine.ConfigFile(dirs.board, module.Name)
	boardDirs := configengine.Dirs{Board: dirs.board}
	var preserved []string
	var writeErr error
	var before fileSnapshot
	snapshotted := false
	commitErr := commit(module.Name, func() error {
		snap, err := snapshotFile(path)
		if err == nil {
			before, snapshotted = snap, true
			before := checkHubModule(dirs, module)
			if err = refuseDefaultDeniedSet(module, setKeys); err == nil {
				preserved, err = write(boardDirs, module.Spec(), configengine.LayerDefault)
			}
			if err == nil {
				err = validateHubFile(dirs.board, module)
			}
			if err == nil {
				err = newLoadFailure(module, before, checkHubModule(dirs, module))
			}
			if err != nil {
				err = rollBack(path, snap, err)
			}
		}
		writeErr = err
		return err
	})
	if snapshotted && writeErr == nil {
		dirs.layerEvents(module.Name, configengine.LayerDefault).record(before, path)
	}
	extra := map[string]any{}
	if len(preserved) > 0 {
		extra["preserved"] = preserved
	}
	return reportHubWrite(out, module, path, commitErr, writeErr, extra)
}

// editHubWide edits a hub-wide module's file through a staging copy under the worktree's .lym,
// so the editor never holds the board write lock.
// Only the copy into the board dir, its validation and its commit run under the lock.
// An absent file is staged as the sparse header, or as the template for a seed-only module.
func editHubWide(dirs configDirs, out io.Writer, module configreg.Module, edit configengine.EditorFunc, commit hubCommitFunc) int {
	template := configengine.BaseScaffold(configengine.Dirs{Board: dirs.board}, module.Spec())
	path := configengine.ConfigFile(dirs.board, module.Name)
	staging := configengine.StagingFile(dirs.worktree, module.Name)

	snap, err := snapshotFile(path)
	if err != nil {
		return output.Err(out, err.Error())
	}
	base := []byte(template)
	if snap.existed {
		base = snap.data
	}
	if err := os.MkdirAll(filepath.Dir(staging), 0o755); err != nil {
		return output.Err(out, fmt.Errorf("create staging directory: %w", err).Error())
	}
	if err := os.WriteFile(staging, base, 0o644); err != nil {
		return output.Err(out, fmt.Errorf("write staging copy: %w", err).Error())
	}

	if err := configengine.EditPath(staging, template, edit); err != nil {
		_ = os.Remove(staging)
		if errors.Is(err, configengine.ErrAborted) {
			return output.Err(out, fmt.Sprintf("aborted: %s unchanged", path))
		}
		return output.Err(out, err.Error())
	}

	var writeErr error
	commitErr := commit(module.Name, func() error {
		writeErr = copyStagedToHub(path, staging, base, template, dirs, module)
		return writeErr
	})
	if errors.Is(writeErr, errHubFileChanged) {
		return output.Err(out, fmt.Sprintf("%s changed while the editor was open; your edit is kept at %s, re-apply it", path, staging))
	}
	if errors.Is(writeErr, errHubFileLoad) {
		return output.Err(out, hubFileLoadRefusal(writeErr, module, path, staging))
	}
	_ = os.Remove(staging)
	if writeErr == nil {
		dirs.layerEvents(module.Name, configengine.LayerDefault).record(snap, path)
	}
	return reportHubWrite(out, module, path, commitErr, writeErr, nil)
}

// copyStagedToHub writes the staged bytes to the hub file when it still holds the bytes the staging copy came from.
// It validates the written file strictly and restores the previous file on failure.
// It then loads the board file alone through the module's own loader and checks its command dirs against the prime.
// When that check fails with an error other than the one the file already had, it restores the previous file.
// The returned error wraps errHubFileLoad and the check's error.
func copyStagedToHub(path, staging string, base []byte, template string, dirs configDirs, module configreg.Module) error {
	snap, err := snapshotFile(path)
	if err != nil {
		return err
	}
	current := []byte(template)
	if snap.existed {
		current = snap.data
	}
	if !bytes.Equal(current, base) {
		return errHubFileChanged
	}
	staged, err := os.ReadFile(staging)
	if err != nil {
		return fmt.Errorf("read staging copy: %w", err)
	}
	if err := refuseDefaultDeniedEdit(module, current, staged); err != nil {
		return err
	}
	if err := refuseMovedAwayEdit(module.Spec(), staged); err != nil {
		return fmt.Errorf("%w: %w", errHubFileLoad, err)
	}
	before := checkHubModule(dirs, module)
	if err := fsx.AtomicWriteBytes(path, staged); err != nil {
		return rollBack(path, snap, err)
	}
	if err := validateHubFile(dirs.board, module); err != nil {
		return rollBack(path, snap, err)
	}
	if after := checkHubModule(dirs, module); after != nil && (before == nil || before.Error() != after.Error()) {
		return rollBack(path, snap, fmt.Errorf("%w: %w", errHubFileLoad, after))
	}
	return nil
}

// hubFileLoadRefusal returns the editor's refusal of a save the module's loader newly rejects, which keeps the staging copy.
// The refusal tells the operator to copy the staging copy out, since every open of the editor overwrites it with the hub file's bytes.
func hubFileLoadRefusal(loadErr error, module configreg.Module, path, staging string) string {
	return fmt.Sprintf("%v; %s unchanged; your edit is kept at %s; way forward: copy it out of that path, re-open \"lym config %s\" and re-apply the edit from the copy with the named key fixed, since every open of the editor overwrites that path with the hub file's bytes", loadErr, path, staging, module.Name)
}
