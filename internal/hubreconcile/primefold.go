// primefold.go folds the config files in the prime's own tracked layer into the board's files and removes them.
// The board's file is the prime's tracked config.

package hubreconcile

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/configreg"
	"github.com/Knatte18/loomyard/internal/configsync"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

// PrimeFoldCommitSubjectPrefix opens the subject of the prime's commit that removes the config files a walk folded.
// The build's label follows it.
const PrimeFoldCommitSubjectPrefix = "lym: move the prime's config into the hub's for build "

// primeFold is what the fold of the prime's config files did inside the board's write.
type primeFold struct {
	// boardFiles are the board's config files the fold rewrote, relative to the board dir.
	boardFiles []string
	// primeFiles are the prime's config files whose removal the prime commits, relative to its records checkout.
	primeFiles []string
	// lines name each prime file folded into its board file.
	lines []string
	// deferred reports that a prime config file was held back:
	// it had uncommitted changes, did not parse, or held an account number whose rename waits for its letter.
	deferred bool
}

// perWorktreeModules returns the registered modules with a worktree layer, the ones the prime may hold a file of.
func perWorktreeModules() []configreg.Module {
	var modules []configreg.Module
	for _, module := range configreg.Modules() {
		if !module.HubWide {
			modules = append(modules, module)
		}
	}
	return modules
}

// snapshotPrimeConfig records in prior the prime's config file of every per-worktree module.
// A restore then puts back a fold.
func snapshotPrimeConfig(prior map[string][]byte, prime fabriclayout.CodeWorktree) error {
	for _, module := range perWorktreeModules() {
		if err := snapshotFile(prior, configengine.ConfigFile(prime.Anchor, module.Name)); err != nil {
			return err
		}
	}
	return nil
}

// foldPrimeConfig folds each per-worktree module's file in the prime's anchor into the board's file of that module.
// The prime's file is laid over the board's, so a key both set takes the prime's value, the one the prime ran on,
// and the prime's file is removed.
// A prime mid-merge is left as it is, and its worktree step leaves the build stamp stale.
// A prime file with uncommitted changes, staged or untracked included, is left as it is too,
// so the removal commit never takes in an operator's edit; deferred reports it.
// So is a prime file that does not parse, and a beam.yaml holding an account number whose rename waits for its letter.
// A removal an earlier walk left uncommitted joins primeFiles, so this walk commits it.
// A board file that does not parse fails the fold with a *configsync.FileError naming it.
func foldPrimeConfig(boardDir string, prime fabriclayout.CodeWorktree) (primeFold, error) {
	var fold primeFold
	anchorRel, err := filepath.Rel(prime.Path, prime.Anchor)
	if err != nil {
		return fold, fmt.Errorf("locate the prime's config in %s: %w", prime.Path, err)
	}
	var files []primeConfigFile
	for _, module := range perWorktreeModules() {
		path := configengine.ConfigFile(prime.Anchor, module.Name)
		_, statErr := os.Stat(path)
		if statErr != nil && !errors.Is(statErr, fs.ErrNotExist) {
			return fold, fmt.Errorf("stat %s: %w", path, statErr)
		}
		files = append(files, primeConfigFile{module: module.Name, rel: filepath.Join(anchorRel, configengine.ConfigFileRel(module.Name)), present: statErr == nil})
	}

	f, err := fabricengine.OpenCodeWorktree(prime.Path)
	if err != nil {
		return fold, fmt.Errorf("open the prime %s: %w", prime.Path, err)
	}
	midMerge, err := f.MergeBlocked()
	if err != nil {
		return fold, fmt.Errorf("check the prime %s for a merge: %w", prime.Path, err)
	}
	if !midMerge {
		changed, err := f.RecordsUncommittedFiles()
		if err != nil {
			return fold, fmt.Errorf("read the prime's uncommitted changes in %s: %w", prime.Path, err)
		}
		uncommitted := map[string]bool{}
		for _, path := range changed {
			uncommitted[filepath.FromSlash(path)] = true
		}
		for i := range files {
			files[i].uncommitted = uncommitted[files[i].rel]
		}
	}

	plan := planPrimeFold(midMerge, files)
	fold.primeFiles = plan.commitOnly
	if len(plan.held) > 0 {
		fold.deferred = true
		logger.Info("hubreconcile: prime config files with uncommitted changes stay out of the hub's config until a later walk", "worktree", prime.Path, "files", plan.held,
			"way_forward", "commit or discard the changes to those files; the next verb that loads a reconciled config folds them")
	}
	for _, file := range plan.fold {
		module, _ := configreg.Lookup(file.module)
		primeFile := configengine.ConfigFile(prime.Anchor, module.Name)
		data, err := os.ReadFile(primeFile)
		if err != nil {
			return fold, fmt.Errorf("read %s: %w", primeFile, err)
		}
		spec := module.Spec()
		if _, err := yamlengine.LeafPaths(data, spec.OpenMaps, spec.WholeEntries); err != nil {
			fold.deferred = true
			logger.Warn("hubreconcile: a prime config file that does not parse stays out of the hub's config", "file", primeFile, "error", err,
				"way_forward", "fix or delete "+primeFile+"; the next verb that loads a reconciled config folds it")
			continue
		}
		if module.Name == dobbyengine.ConfigSpec().Name {
			renamed, held, err := renamePrimeBeamValues(boardDir, prime.Anchor)
			if err != nil {
				return fold, err
			}
			if held {
				fold.deferred = true
				logger.Info("hubreconcile: the prime's beam.yaml stays out of the hub's config until the hub's committed account letter list holds the letter of each account number in it",
					"file", primeFile, "list", accountLettersKeyName)
				continue
			}
			fold.lines = append(fold.lines, renamed...)
		}
		boardFile, changed, err := foldPrimeFile(boardDir, prime.Anchor, module)
		if err != nil {
			return fold, err
		}
		if changed {
			fold.boardFiles = append(fold.boardFiles, configengine.ConfigFileRel(module.Name))
		}
		fold.primeFiles = append(fold.primeFiles, file.rel)
		fold.lines = append(fold.lines, fmt.Sprintf("%s.yaml: the prime's %s folded into %s", module.Name, configengine.ConfigFile(prime.Anchor, module.Name), boardFile))
	}
	return fold, nil
}

// renamePrimeBeamValues renames the retired values and an older build's account values in the prime's beam.yaml.
// The rename runs before the fold, since the board's file takes no such rename once a once-per-hub marker is set.
// held reports an account number whose letter the hub's committed account letter list lacks,
// or any number while the board file holding that list has uncommitted changes.
// A held file is put back as it was, so it stays committed and a later walk renames it whole before its fold.
func renamePrimeBeamValues(boardDir, primeAnchor string) (lines []string, held bool, err error) {
	letters, holdNumbers, err := accountLettersForRename(boardDir)
	if err != nil {
		return nil, false, err
	}
	beamFile := configengine.ConfigFile(primeAnchor, dobbyengine.ConfigSpec().Name)
	before, err := os.ReadFile(beamFile)
	if err != nil {
		return nil, false, fmt.Errorf("read %s: %w", beamFile, err)
	}
	lines, held, err = dobbyengine.RenameWorktreeValues(boardDir, primeAnchor, letters, holdNumbers)
	if err != nil {
		return nil, false, fmt.Errorf("rename the retired values of the prime's beam.yaml before its fold: %w", err)
	}
	if !held {
		return lines, false, nil
	}
	if err := fsx.AtomicWriteBytes(beamFile, before); err != nil {
		return nil, true, fmt.Errorf("put back %s, whose account number waits for its letter: %w", beamFile, err)
	}
	return nil, true, nil
}

// foldPrimeFile lays the prime's file of module over the board's file of it.
// It writes the board's file and removes the prime's.
// A board file the fold leaves with no unit holds the sparse header.
// It returns the board's file and whether its bytes changed.
func foldPrimeFile(boardDir, primeAnchor string, module configreg.Module) (boardFile string, changed bool, err error) {
	spec := module.Spec()
	primeFile := configengine.ConfigFile(primeAnchor, module.Name)
	boardFile = configengine.ConfigFile(boardDir, module.Name)
	upper, err := os.ReadFile(primeFile)
	if err != nil {
		return boardFile, false, fmt.Errorf("read %s: %w", primeFile, err)
	}
	lower, err := os.ReadFile(boardFile)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return boardFile, false, fmt.Errorf("read %s: %w", boardFile, err)
	}
	if _, err := yamlengine.LeafPaths(lower, spec.OpenMaps, spec.WholeEntries); err != nil {
		return boardFile, false, &configsync.FileError{Module: module.Name, Path: boardFile, Err: err}
	}
	merged, err := yamlengine.Merge(lower, upper, spec.OpenMaps, spec.WholeEntries)
	if err != nil {
		return boardFile, false, fmt.Errorf("fold %s into %s: %w", primeFile, boardFile, err)
	}
	if len(bytes.TrimSpace(merged)) == 0 {
		merged = []byte(configengine.SparseBaseHeader)
	}
	if changed = !bytes.Equal(merged, lower); changed {
		if err := os.MkdirAll(filepath.Dir(boardFile), 0o755); err != nil {
			return boardFile, false, fmt.Errorf("create %s: %w", filepath.Dir(boardFile), err)
		}
		if err := fsx.AtomicWriteBytes(boardFile, merged); err != nil {
			return boardFile, false, fmt.Errorf("write %s: %w", boardFile, err)
		}
	}
	if err := os.Remove(primeFile); err != nil {
		return boardFile, changed, fmt.Errorf("remove %s: %w", primeFile, err)
	}
	return boardFile, changed, nil
}

// commitPrimeFold commits the removal of the prime's folded config files once the board's commit holds their keys.
// A failed commit unstages the files and is returned; their removal stays on disk for the next walk to commit.
// An error after the commit landed is logged and not returned, since the removal is committed.
func commitPrimeFold(prime fabriclayout.CodeWorktree, files []string, label string) error {
	if len(files) == 0 {
		return nil
	}
	f, err := fabricengine.OpenCodeWorktree(prime.Path)
	if err != nil {
		return fmt.Errorf("open the prime %s: %w", prime.Path, err)
	}
	res, err := f.Commit(files, PrimeFoldCommitSubjectPrefix+label, nil, fabricengine.SyncOptions{})
	if err == nil {
		return nil
	}
	if res.Committed() {
		logger.Warn("hubreconcile: the prime's removal of its folded config files is committed, but a step after the commit failed", "worktree", prime.Path, "files", files, "error", err,
			"way_forward", "fix the cause the error names")
		return nil
	}
	// A commit that failed after staging would read as the operator's uncommitted change on every later walk.
	if unstageErr := f.UnstageRecords(files); unstageErr != nil {
		err = errors.Join(err, unstageErr)
	}
	return fmt.Errorf("commit the removal of the prime's folded config files %s: %w", strings.Join(files, ", "), err)
}
