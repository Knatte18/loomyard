// crossmove.go moves keys from one config module's files into another module's files.
// The move runs ahead of any module's own reconcile.

package configsync

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/configreg"
	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

// crossLayer names one layer of one directory that a cross-module move runs over.
type crossLayer struct {
	// Layer is the layer the move's results report.
	Layer configengine.Layer
	// Path returns the module's file at this layer.
	Path func(module string) string
	// Base is true when the file is the strict load's base: the hub base file, or a standalone checkout's worktree file.
	Base bool
	// RemoveRetiredStubs makes a hub base file of a retired module that holds no key go, in place of a stub.
	RemoveRetiredStubs bool
}

// holdsHubBase reports whether the layer's files are the hub base files.
func (l crossLayer) holdsHubBase() bool {
	return l.Layer == configengine.LayerDefault
}

// pendingFiles holds the bytes a reconcile has decided for files it has not written yet, or never writes in a dry run.
// A nil entry marks a file the reconcile removes.
type pendingFiles map[string][]byte

// read returns the bytes recorded for path, fs.ErrNotExist for a path recorded as removed, and the disk's file otherwise.
func (p pendingFiles) read(path string) ([]byte, error) {
	if content, recorded := p[path]; recorded {
		if content == nil {
			return nil, fs.ErrNotExist
		}
		return content, nil
	}
	return os.ReadFile(path)
}

// retiredStub returns the comment-only file that stays in a hub's config dir for a retired module oldModule.
// It names newModule, which took the module's keys over, or says that none did when newModule is empty.
func retiredStub(oldModule, newModule string) []byte {
	fate := fmt.Sprintf("is now %[1]s; its values live in %[1]s.yaml", newModule)
	if newModule == "" {
		fate = "is gone, and nothing reads its values"
	}
	return fmt.Appendf(nil, "# %[1]s.yaml: the %[1]s config module %[2]s.\n"+
		"# The operator's \"lym config reconcile --layer default --apply\", run from the hub's prime worktree, removes this file.\n",
		oldModule, fate)
}

// commentOnly reports whether document holds no line but blank ones and comments.
func commentOnly(document []byte) bool {
	for line := range strings.SplitSeq(string(document), "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" && !strings.HasPrefix(trimmed, "#") {
			return false
		}
	}
	return true
}

// withLead returns moved, a document the keys of target were moved into, with the comments target led with kept.
// A target that held no key leads with its own comments, or at a base layer with the sparse header when it was blank.
func withLead(moved, target []byte, base bool) []byte {
	if !commentOnly(target) {
		return moved
	}
	lead := slices.Clone(target)
	if len(bytes.TrimSpace(lead)) == 0 {
		lead = nil
		if base {
			lead = []byte(configengine.SparseBaseHeader)
		}
	}
	if len(lead) > 0 && lead[len(lead)-1] != '\n' {
		lead = append(lead, '\n')
	}
	return append(lead, moved...)
}

// crossMoveLines renders one line per change, naming the old file and both full key names.
func crossMoveLines(oldFile, oldModule, newModule string, changes []yamlengine.Move) []string {
	var lines []string
	for _, change := range changes {
		oldName, newName := configengine.KeyName(oldModule, change.Old), configengine.KeyName(newModule, change.New)
		switch change.Outcome {
		case yamlengine.MoveDone:
			lines = append(lines, fmt.Sprintf("%s moved %s to %s", oldFile, oldName, newName))
		case yamlengine.MoveDroppedNull:
			lines = append(lines, fmt.Sprintf("%s dropped %s, which was null", oldFile, oldName))
		case yamlengine.MoveDroppedNewSet:
			lines = append(lines, fmt.Sprintf("%s dropped %s, since %s is set", oldFile, oldName, newName))
		case yamlengine.MoveDropped:
			lines = append(lines, fmt.Sprintf("%s dropped %s, which no loader reads", oldFile, oldName))
		}
	}
	return lines
}

// moveAcrossModules moves, over layer's files, every key a registered module claims from another into that module.
// Each old leaf lands at the same leaf path in the owning module's file at the same layer;
// the leaves of a key claimed as a drop are removed from the old file and land nowhere.
// When that file is absent and a value lands, it starts as the sparse header at a base layer and empty elsewhere.
// An old file the move empties becomes the retired stub, the sparse header or nothing, as the layer and module decide.
// It returns one Result per file it creates, rewrites, stubs or removes, with the Moved lines on the old file's result.
// It records the bytes it leaves in pending, a nil entry for each file it removes.
// It writes them only when apply is set.
// A second run over its result moves nothing.
func moveAcrossModules(layer crossLayer, apply bool, pending pendingFiles) ([]Result, error) {
	retired := configreg.RetiredModules()
	// A retired module is no registered module's, so a failure on its file names no module.
	errorModule := func(module string) string {
		if _, isRetired := retired[module]; isRetired {
			return ""
		}
		return module
	}

	results := map[string]*Result{}
	var order []string
	sources := map[string]bool{}
	touch := func(path, module string) *Result {
		if result, found := results[path]; found {
			return result
		}
		result := &Result{Module: module, Layer: layer.Layer}
		results[path] = result
		order = append(order, path)
		return result
	}

	for _, owner := range configreg.Modules() {
		for _, entry := range owner.Spec().CrossMoves {
			oldPath, newPath := layer.Path(entry.Module), layer.Path(owner.Name)
			oldDocument, err := pending.read(oldPath)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return nil, &FileError{Module: errorModule(entry.Module), Path: oldPath, Err: fmt.Errorf("read config for %s: %w", entry.Module, err)}
			}
			table, err := entry.Leaves(oldDocument, nil, entry.Key, entry.Path)
			if err != nil {
				return nil, &FileError{Module: errorModule(entry.Module), Path: oldPath, Err: fmt.Errorf("move the keys of %s to %s: %w", entry.Module, owner.Name, err)}
			}
			if len(table) == 0 {
				continue
			}

			target, err := pending.read(newPath)
			if errors.Is(err, fs.ErrNotExist) {
				target, err = nil, nil
			}
			if err != nil {
				return nil, &FileError{Module: owner.Name, Path: newPath, Err: fmt.Errorf("read config for %s: %w", owner.Name, err)}
			}
			movedOld, movedNew, changes, err := yamlengine.MoveBetween(oldDocument, target, table)
			if err != nil {
				return nil, &FileError{Module: owner.Name, Path: newPath, Err: fmt.Errorf("move the keys of %s to %s: %w", entry.Module, owner.Name, err)}
			}
			if len(changes) == 0 {
				continue
			}

			source := touch(oldPath, entry.Module)
			sources[oldPath] = true
			source.Moved = append(source.Moved, crossMoveLines(oldPath, entry.Module, owner.Name, changes)...)
			pending[oldPath] = movedOld
			if movedNew != nil && !bytes.Equal(movedNew, target) {
				touch(newPath, owner.Name)
				pending[newPath] = withLead(movedNew, target, layer.Base)
			}
		}
	}

	for _, path := range order {
		if !sources[path] || !commentOnly(pending[path]) {
			continue
		}
		module := results[path].Module
		newModule, isRetired := retired[module]
		switch {
		case isRetired && layer.holdsHubBase() && !layer.RemoveRetiredStubs:
			pending[path] = retiredStub(module, newModule)
		case isRetired || !layer.Base:
			pending[path] = nil
		default:
			pending[path] = []byte(configengine.SparseBaseHeader)
		}
	}

	if layer.RemoveRetiredStubs && layer.holdsHubBase() {
		for _, module := range slices.Sorted(maps.Keys(retired)) {
			path := layer.Path(module)
			if _, touched := results[path]; touched {
				continue
			}
			document, err := pending.read(path)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return nil, &FileError{Path: path, Err: fmt.Errorf("read config for %s: %w", module, err)}
			}
			if commentOnly(document) {
				touch(path, module)
				pending[path] = nil
			}
		}
	}

	if apply {
		// A new file is written before the old file that handed it its values is stubbed or removed.
		for _, writeSources := range []bool{false, true} {
			for _, path := range order {
				if sources[path] != writeSources {
					continue
				}
				if err := writePending(path, pending[path]); err != nil {
					return nil, &FileError{Module: errorModule(results[path].Module), Path: path, Err: err}
				}
				results[path].Applied = true
			}
		}
	}

	out := make([]Result, 0, len(order))
	for _, path := range order {
		out = append(out, *results[path])
	}
	return out, nil
}

// writePending writes content to path, creating its directory, and removes path when content is nil.
func writePending(path string, content []byte) error {
	if content == nil {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("remove the config file: %w", err)
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("mkdir for the config file: %w", err)
	}
	if err := fsx.AtomicWriteBytes(path, content); err != nil {
		return fmt.Errorf("write the config file: %w", err)
	}
	return nil
}
