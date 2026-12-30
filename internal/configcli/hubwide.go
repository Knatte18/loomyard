// hubwide.go — the board-dir branch of the config verbs.
//
// A hub-wide module's file, and any module's repo default (--layer default), is read and written at the board dir.
// Its edits are committed in the Bolt checkout.

package configcli

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/actionconfig"
	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/configreg"
	"github.com/Knatte18/loomyard/internal/configsync"
	"github.com/Knatte18/loomyard/internal/creelconfig"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/tentconfig"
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

	// prime marks the hub's prime, whose tracked config is the board dir's file;
	// it is false with no board dir.
	prime bool

	// layer is the --layer value: empty, or one of the four layer names.
	// Empty selects the module's own default:
	// the hub file of a hub-wide module or in the prime, else the worktree file.
	layer string

	// hubWriteGuard, when set, is called with the written module's name before a hub-wide write.
	// It returns a refusal message, or "" to allow the write.
	// A print or a per-worktree write never calls it.
	hubWriteGuard func(module string) (string, error)

	// why is the --why text, the reason recorded with each event a write makes; empty when none was given.
	why string
}

// hubWriteRefusal returns a refusal message when a hub-wide write of module from l must not go through.
// It returns "" when the write may go through.
// A write is refused from a worktree that is not the hub's prime.
// It is refused from a session whose strandName carries a slug, wherever its worktree resolves.
// Such a session passes when sandboxWrite reports it a run of another hub that owns l's hub as a sandbox.
// It is still refused a write of the creel module, whose sandbox and trusted hub lists it could otherwise extend:
// an owner run listing its own hub there would write that hub through the sandbox's runs.
// A refusal of a creel write therefore names only the write from the prime worktree as its way forward.
// A write of every module to its template sets no value of its caller's choosing.
// It passes an empty module.
// A sandboxWrite that fails refuses the write.
// The refusal names the cause, except for a creel write, which resolving the cause would not permit.
// The hub orch's slug-free name and an empty name pass.
// The refusal guards a mistaken write, not a determined agent:
// it reads the strand name the caller passes and nothing else about the session.
func hubWriteRefusal(l *lymcwd.Location, module, strandName string, sandboxWrite func(strandName, hubPath string) (bool, error)) (string, error) {
	if agentname.TaskSlug(strandName) != "" {
		permitted, err := sandboxWrite(strandName, l.HubPath)
		if module == creelconfig.Module && (err != nil || !permitted) {
			return fmt.Sprintf("a hub-wide config write is refused from the task session %s; way forward: the operator or the hub orch runs the write from the prime worktree", strandName), nil
		}
		if err != nil {
			return fmt.Sprintf("a hub-wide config write is refused from the task session %s, since whether its hub owns this hub as a sandbox cannot be settled: %v; way forward: resolve the cause above and re-run, or have the operator or the hub orch run the write from the prime worktree", strandName, err), nil
		}
		if !permitted {
			return fmt.Sprintf("a hub-wide config write is refused from the task session %s; way forward: the operator or the hub orch runs the write from the prime worktree, or lists this hub in %s of the session's own hub so its runs may write it",
				strandName, creelconfig.KeyName(creelconfig.SandboxHubsKey)), nil
		}
		if module == creelconfig.Module {
			return fmt.Sprintf("a write of the %s config is refused from the task session %s, which writes this hub only as a sandbox of its own hub, since %s and %s say which hubs this hub owns and obeys; way forward: the operator or the hub orch runs the write from the prime worktree",
				creelconfig.Module, strandName, creelconfig.KeyName(creelconfig.SandboxHubsKey), creelconfig.KeyName(creelconfig.TrustedHubsKey)), nil
		}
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

// touchesAutonomyCells reports whether keys of module hold beam.autonomy_cells or an entry under it.
func touchesAutonomyCells(module string, keys []string) bool {
	return module == beamsetting.Module && slices.ContainsFunc(keys, func(key string) bool {
		return key == beamsetting.AutonomyCellsKey || strings.HasPrefix(key, beamsetting.AutonomyCellsKey+".")
	})
}

// admitCellWrite prepares a write of keys of module that touches beam.autonomy_cells, and does nothing for any other.
// It carries the hub's and the worktree's beam.yaml to the current names of the autonomy levels.
// A hub-wide write the calling session may not make is refused first.
// It returns the file such a write addresses, and "" for keys that do not touch the cells.
func admitCellWrite(dirs configDirs, module string, keys []string) (path string, err error) {
	if !touchesAutonomyCells(module, keys) {
		return "", nil
	}
	// The module is the beam's, which is registered.
	mod, _ := configreg.Lookup(module)
	path, layer, err := dirs.layerFile(mod)
	if err != nil {
		return "", err
	}
	hubWide := layer == configengine.LayerDefault || layer == configengine.LayerMachine
	if hubWide && dirs.hubWriteGuard != nil {
		refusal, err := dirs.hubWriteGuard(module)
		if err != nil {
			return "", err
		}
		if refusal != "" {
			return "", errors.New(refusal)
		}
	}
	return path, hubgeom.ReconcileCellNames(dirs.location)
}

// refuseUncarriedOffCells refuses an editor save that adds or changes an autonomy cell that may not count:
// one at off in a beam module file that is not yet carried to the current level names.
// dir is the board dir or the anchor that holds the file.
// before and after are the file's bytes around the save.
// A save of another module, or in a worktree with no board, passes.
func refuseUncarriedOffCells(dirs configDirs, module, dir string, before, after []byte) error {
	if module != beamsetting.Module || dirs.board == "" {
		return nil
	}
	names := hubgeom.FindUncarriedOffCells(dir, before, after)
	if len(names) == 0 {
		return nil
	}
	layerFlag := ""
	if dir == dirs.board {
		layerFlag = " --layer default"
	}
	commands := make([]string, 0, len(names))
	for _, name := range names {
		commands = append(commands, fmt.Sprintf(`"lym config %s%s --set %s.%s=<verdict>"`, module, layerFlag, beamsetting.AutonomyCellsKey, name))
	}
	return fmt.Errorf("%s may not count, since the file is not yet carried to the current autonomy level names; way forward: set it with %s, which carries the file first",
		strings.Join(names, ", "), strings.Join(commands, " and "))
}

// refuseTaskStrandAutonomyWrite refuses a write of beam.autonomy or beam.autonomy_cells from a task strand.
// The two decide which steps agents take without asking, so a run's agents must not widen their own calls there.
// It refuses when the write lands in the worktree or the local layer,
// and the strand name in the environment carries a slug and is no orch strand.
// A write to either hub-wide layer passes, since the hub-wide write guard judges it.
// The refusal guards a mistaken write, not a determined agent: it reads the strand name the environment holds.
func refuseTaskStrandAutonomyWrite(dirs configDirs, module string, keys []string) error {
	key := beamsetting.AutonomyKey
	switch {
	case touchesAutonomyCells(module, keys):
		key = beamsetting.AutonomyCellsKey
	case module != beamsetting.Module || !slices.Contains(keys, key):
		return nil
	}
	// The module is the beam's, which is registered.
	mod, _ := configreg.Lookup(module)
	// A layer that does not resolve passes here; resolving it for the write refuses with its own way forward.
	_, layer, err := dirs.layerFile(mod)
	if err != nil || (layer != configengine.LayerWorktree && layer != configengine.LayerLocal) {
		return nil
	}
	strandName := os.Getenv(agentname.StrandNameEnv)
	if agentname.TaskSlug(strandName) == "" || creelengine.IsOrchStrand(strandName) {
		return nil
	}
	return fmt.Errorf("a %s-layer write of %s is refused from the task session %s, since only the operator decides what agents may do without asking; "+
		"way forward: the operator runs the write in a shell outside any lym session",
		layer, configengine.KeyName(module, key), strandName)
}

// refuseAgentTrustedLoginsWrite refuses a write of board.intake_trusted_logins, or an entry under it,
// from an agent session.
// The list says whose GitHub issues reach the board with no vetting by the operator.
// It also says whose pull request comments a run's review session acts on.
// Every agent is thus refused, the hub's orch and a run that may write the hub as a sandbox included.
// The refusal guards a mistaken write, not a determined agent: it reads the marks the environment holds.
func refuseAgentTrustedLoginsWrite(module string, keys []string) error {
	if module != boardengine.ConfigSpec().Name || !slices.ContainsFunc(keys, func(key string) bool {
		return key == boardengine.IntakeTrustedLoginsKey || strings.HasPrefix(key, boardengine.IntakeTrustedLoginsKey+".")
	}) {
		return nil
	}
	strandName := os.Getenv(agentname.StrandNameEnv)
	if strandName == "" {
		return nil
	}
	return fmt.Errorf("a write of %s is refused from the agent session %s, since the list says whose GitHub issues reach the board with no vetting by the operator and whose pull request comments a run's PR-Review session acts on; "+
		"way forward: the operator runs the write from the hub's prime worktree, in a shell outside any lym session",
		configengine.KeyName(module, boardengine.IntakeTrustedLoginsKey), strandName)
}

// refuseAgentModuleWrite refuses a write, in any layer, of a module only the operator writes, from an agent session.
// Such a module names the commands lym runs for a board entry, or decides which programs lym confines,
// so every agent is refused, the hub's orch and a run that may write the hub as a sandbox included.
// The refusal guards a mistaken write, not a determined agent: it reads the marks the environment holds.
func refuseAgentModuleWrite(module string) error {
	strandName := os.Getenv(agentname.StrandNameEnv)
	if strandName == "" {
		return nil
	}
	var reason string
	switch module {
	case actionconfig.ModuleName:
		reason = configengine.KeyName(module, actionconfig.ScriptsKey) + " names the commands lym runs for an action"
	case tentconfig.ModuleName:
		reason = "it decides which programs lym confines in a tent"
	default:
		return nil
	}
	return fmt.Errorf("a write of the %s config is refused from the agent session %s, since %s; "+
		"way forward: the operator runs the write from the hub's prime worktree, in a shell outside any lym session",
		module, strandName, reason)
}

// refuseHubWrite runs the hub-wide write guard on a write of module.
// When the guard refuses or fails, it writes the JSON error to out and reports true with the exit code to return.
// A nil guard allows the write.
func (d configDirs) refuseHubWrite(out io.Writer, module string) (exitCode int, refused bool) {
	if d.hubWriteGuard == nil {
		return 0, false
	}
	refusal, err := d.hubWriteGuard(module)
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
	engine := fabricengine.ConfigDirs(l)
	return configDirs{worktree: baseDirOf(l), board: engine.Board, prime: engine.Prime, root: l.WorktreePath(), location: l}
}

// layerNames are the values --layer takes.
var layerNames = []configengine.Layer{configengine.LayerDefault, configengine.LayerWorktree, configengine.LayerMachine, configengine.LayerLocal}

// validLayer reports whether layer is empty or one of the four layer names.
func validLayer(layer string) bool {
	return layer == "" || slices.Contains(layerNames, configengine.Layer(layer))
}

// engineDirs returns the directories a layer file is addressed by.
func (d configDirs) engineDirs() configengine.Dirs {
	return configengine.Dirs{Anchor: d.worktree, Board: d.board, Prime: d.prime}
}

// selectedLayer returns the layer a verb addresses for module.
// An empty --layer selects the module's own default.
// A hub-wide module's default with no board is the worktree layer, the one file a standalone worktree has.
// In the prime every module's default is the hub file, since the prime has no worktree file.
func (d configDirs) selectedLayer(module configreg.Module) (configengine.Layer, error) {
	switch {
	case d.layer == "" && module.HubWide && d.board == "":
		return configengine.LayerWorktree, nil
	case d.layer == "" && (module.HubWide || d.prime):
		return configengine.LayerDefault, nil
	case d.layer == "":
		return configengine.LayerWorktree, nil
	case d.layer == string(configengine.LayerWorktree) && module.HubWide:
		return "", fmt.Errorf("%s is a hub-wide module and has no worktree file; way forward: --layer default from the hub's prime worktree, or --layer local", module.Name)
	case d.layer == string(configengine.LayerWorktree) && d.prime:
		return "", fmt.Errorf("the hub's prime has no worktree file of %s, since its tracked config is the Bolt checkout's file; way forward: --layer default, or no --layer, or --layer local", module.Name)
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
// It returns write's own error unwrapped when write fails, and any commit failure otherwise.
type hubCommitFunc func(module string, write func() error) error

// errHubFileChanged marks an editor edit refused because the hub file changed while the editor was open.
var errHubFileChanged = errors.New("hub config file changed while the editor was open")

// errHubFileLoad marks an editor edit refused because the module's loader rejects the hub file with the edit.
var errHubFileLoad = errors.New("hub config file would not load with the edit")

// errHubUncarriedCells marks an editor edit refused because it adds autonomy cells the hub file may not count.
var errHubUncarriedCells = errors.New("hub config file may not count the edit's autonomy cells")

// newHubCommit returns the hub-commit seam over the board repo at boardDir:
// a scoped commit of the module file under the board write lock.
// It does not wait for the push, which runs in the background once the commit is made.
func newHubCommit(boardDir string) hubCommitFunc {
	return func(module string, write func() error) error {
		_, committed, err := fabricengine.NewBolt(boardDir).CommitWritten("config: edit "+module, func() ([]string, error) {
			if err := write(); err != nil {
				return nil, err
			}
			return []string{configengine.ConfigFileRel(module)}, nil
		}, fabricengine.EnvSyncOptions())
		if err != nil {
			return err
		}
		if committed {
			startBoardPusher(boardDir)
		}
		return nil
	}
}

// startBoardPusher starts the board's background pusher to push a config commit in the Bolt checkout at boardDir.
// A config write never pushes itself.
// A push waits on the records store's push locks and on the machine's wait on the remote host.
// Another pusher can hold those for many minutes through a network failure.
// A pusher that does not start is logged, since the commit stays for the next board push.
func startBoardPusher(boardDir string) {
	if err := boardengine.SpawnSync(boardDir); err != nil {
		logger.Warn("configcli: the board pusher did not start, so the config commit waits for the next board push", "boardDir", boardDir, "error", err)
	}
}

// reconcileDefaultLayer reconciles every module's file under the hub's board dir and reports the reconcile envelope.
// It seeds absent bases sparse from the prime's anchor and never fills a present base that is not seed-only;
// a present seed-only file follows its template against the template base kept beside it.
// A dry run writes nothing and takes no guard.
// An apply holds the board write lock, commits the files it wrote in the Bolt checkout
// and has the commit pushed in the background.
// A file that fails to parse leaves every file unwritten.
// A write that fails part-way is undone, restoring every config file of the board dir.
// A write that succeeded but was not committed leaves its files for the next board sync.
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
	var results []configsync.Result
	var written []string
	_, committed, commitErr := fabricengine.NewBolt(board).CommitWritten("config: reconcile the board dir's files", func() ([]string, error) {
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
	}, fabricengine.EnvSyncOptions())
	switch {
	case commitErr != nil && results == nil:
		return output.Err(out, fmt.Sprintf("reconcile: %v", commitErr))
	case commitErr != nil:
		return output.Err(out, fmt.Sprintf("reconciled %s in %s but did not commit them: %v; the next board sync commits them", strings.Join(written, ", "), board, commitErr))
	}
	if committed {
		startBoardPusher(board)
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

// snapshotFile returns a snapshot of the file at path, which records its absence when there is no file.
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

// refuseMovedAwayEdit refuses an editor save holding a key the spec's MovedAway names.
// The refusal names the first such key, in path order, and the new full key, and gives the new module as its way forward.
// A spec with no MovedAway passes every document.
// So does a document that does not parse.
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
// A module that has a hub check is checked against the places of the hub that check reads.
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

// hubWrite is the outcome of one write to a module's file at the board dir and of its commit.
type hubWrite struct {
	path string
	// writeErr is the write's own error, which tells a refused write from a failed commit.
	writeErr  error
	commitErr error
}

// failure returns the refusal of a write that did not go through or was not committed, and "" for one that was.
func (w hubWrite) failure() string {
	switch {
	case w.writeErr != nil:
		return fmt.Sprintf("%v; %s unchanged", w.writeErr, w.path)
	case w.commitErr != nil:
		return fmt.Sprintf("edited %s but it is uncommitted: %v; the next board sync commits it", w.path, w.commitErr)
	}
	return ""
}

// reportHubWrite turns the outcome of a hub-commit round trip into the command's envelope.
func reportHubWrite(out io.Writer, module configreg.Module, result hubWrite) int {
	if failure := result.failure(); failure != "" {
		return output.Err(out, failure)
	}
	return output.Ok(out, map[string]any{
		"module":  module.Name,
		"message": fmt.Sprintf("edited and committed %s in %s", result.path, fabriclayout.BoltDirName),
	})
}

// setHubWide applies write to a hub-wide module's file at the board dir, commits it and reports the outcome.
func setHubWide(dirs configDirs, out io.Writer, module configreg.Module, write layerWrite, commit hubCommitFunc) int {
	return reportHubWrite(out, module, writeHubWide(dirs, module, write, commit))
}

// writeHubWide applies write to a module's file at the board dir and commits it in the Bolt checkout.
// The file is validated strictly before the commit, then loaded alone through the module's own loader.
// Its command dirs are checked against the prime, and the file is restored on any failure.
// The check refuses the write only with a failure the file did not already have.
func writeHubWide(dirs configDirs, module configreg.Module, write layerWrite, commit hubCommitFunc) hubWrite {
	result := hubWrite{path: configengine.ConfigFile(dirs.board, module.Name)}
	boardDirs := configengine.Dirs{Board: dirs.board}
	var before fileSnapshot
	snapshotted := false
	result.commitErr = commit(module.Name, func() error {
		snap, err := snapshotFile(result.path)
		if err == nil {
			before, snapshotted = snap, true
			before := checkHubModule(dirs, module)
			err = write(boardDirs, module.Spec(), configengine.LayerDefault)
			if err == nil {
				err = validateHubFile(dirs.board, module)
			}
			if err == nil {
				err = newLoadFailure(module, before, checkHubModule(dirs, module))
			}
			if err == nil {
				err = resultRefusal(module, boardDirs)
			}
			if err != nil {
				err = rollBack(result.path, snap, err)
			}
		}
		result.writeErr = err
		return err
	})
	if snapshotted && result.writeErr == nil {
		dirs.layerEvents(module.Name, configengine.LayerDefault).record(before, result.path)
	}
	return result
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
	if errors.Is(writeErr, errHubUncarriedCells) {
		return output.Err(out, fmt.Sprintf("%v; %s unchanged; your edit is kept at %s; copy it out of that path before you re-open the editor, and re-apply only your other changes, since the cells at off in the copy may read as ones of an earlier level that is gone",
			writeErr, path, staging))
	}
	_ = os.Remove(staging)
	if writeErr == nil {
		dirs.layerEvents(module.Name, configengine.LayerDefault).record(snap, path)
	}
	return reportHubWrite(out, module, hubWrite{path: path, writeErr: writeErr, commitErr: commitErr})
}

// copyStagedToHub writes the staged bytes to the hub file when it still holds the bytes the staging copy came from.
// It validates the written file strictly and restores the previous file on failure.
// It then loads the board file alone through the module's own loader and checks its command dirs against the prime.
// When that check names a fault the file did not already have, it restores the previous file.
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
	if err := refuseMovedAwayEdit(module.Spec(), staged); err != nil {
		return fmt.Errorf("%w: %w", errHubFileLoad, err)
	}
	if err := refuseUncarriedOffCells(dirs, module.Name, dirs.board, current, staged); err != nil {
		return fmt.Errorf("%w: %w", errHubUncarriedCells, err)
	}
	before := checkHubModule(dirs, module)
	if err := fsx.AtomicWriteBytes(path, staged); err != nil {
		return rollBack(path, snap, err)
	}
	if err := validateHubFile(dirs.board, module); err != nil {
		return rollBack(path, snap, err)
	}
	if after := checkHubModule(dirs, module); configengine.AddsFault(before, after) {
		return rollBack(path, snap, fmt.Errorf("%w: %w", errHubFileLoad, after))
	}
	return nil
}

// hubFileLoadRefusal returns the editor's refusal of a save the module's loader newly rejects, which keeps the staging copy.
// The refusal tells the operator to copy the staging copy out, since every open of the editor overwrites it with the hub file's bytes.
func hubFileLoadRefusal(loadErr error, module configreg.Module, path, staging string) string {
	return fmt.Sprintf("%v; %s unchanged; your edit is kept at %s; way forward: copy it out of that path, re-open \"lym config %s\" and re-apply the edit from the copy with the named key fixed, since every open of the editor overwrites that path with the hub file's bytes", loadErr, path, staging, module.Name)
}
