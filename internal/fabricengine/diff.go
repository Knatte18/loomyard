// diff.go implements Fabric.Diff, Fabric.Status and the dirty-path reads, which label each changed path with its side.

package fabricengine

import (
	"fmt"
	"path/filepath"
	"slices"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// weftAnchorForWarpSHA returns the weft commit whose trailer names warpSHA.
// When none does, it returns the one that names the nearest first-parent ancestor of warpSHA.
// A warpSHA older than every named commit is reported as found=false rather than an error.
func (f *Fabric) weftAnchorForWarpSHA(warpSHA string) (weftSHA string, found bool, err error) {
	line, err := f.code.FirstParentSHAs(warpSHA)
	if err != nil {
		return "", false, err
	}
	scanned, err := f.scanWarpSHATrailers()
	if err != nil {
		return "", false, err
	}
	weftSHA, found = fabriccore.NamedWeftCommit(line, scanned)
	return weftSHA, found, nil
}

// Diff reports what changed on both sides of the warp<->weft pair since sinceWarpSHA.
// The weft side starts from the weft commit whose trailer names sinceWarpSHA or its nearest named first-parent ancestor.
// When there is none, the weft side is empty and DiffResult.NoWeftCorrespondence is true rather than an error.
func (f *Fabric) Diff(sinceWarpSHA string) (fabriclayout.DiffResult, error) {
	warpFiles, err := f.code.ChangedFilesSince(sinceWarpSHA)
	if err != nil {
		return fabriclayout.DiffResult{}, fmt.Errorf("fabricengine: diff warp side: %w", err)
	}

	var entries []fabriclayout.ChangeEntry
	for _, path := range warpFiles {
		entries = append(entries, fabriclayout.ChangeEntry{Path: path, Side: fabriclayout.SideWarp})
	}

	weftAnchor, found, err := f.weftAnchorForWarpSHA(sinceWarpSHA)
	if err != nil {
		return fabriclayout.DiffResult{}, fmt.Errorf("fabricengine: resolve weft anchor: %w", err)
	}
	if !found {
		return fabriclayout.DiffResult{Entries: entries, NoWeftCorrespondence: true}, nil
	}

	weftFiles, err := f.records.ChangedFilesSince(weftAnchor)
	if err != nil {
		return fabriclayout.DiffResult{}, fmt.Errorf("fabricengine: diff weft side: %w", err)
	}
	for _, path := range weftFiles {
		entries = append(entries, fabriclayout.ChangeEntry{Path: path, Side: fabriclayout.SideWeft})
	}

	return fabriclayout.DiffResult{Entries: entries}, nil
}

// DirtyPaths returns the tracked uncommitted paths of both checkouts of the pair, with no side label.
// Each path is absolute, under its own checkout; untracked files are not listed.
func (f *Fabric) DirtyPaths() ([]string, error) {
	warpPaths, err := trackedDirtyPaths(f.code, f.warpPath)
	if err != nil {
		return nil, fmt.Errorf("fabricengine: dirty paths warp side: %w", err)
	}
	weftPaths, err := trackedDirtyPaths(f.records, f.weftPath)
	if err != nil {
		return nil, fmt.Errorf("fabricengine: dirty paths weft side: %w", err)
	}
	return append(warpPaths, weftPaths...), nil
}

// CodeDirtyPaths returns the code checkout's absolute path and its tracked uncommitted paths.
// The paths are relative to that checkout, slash-separated and sorted.
func (f *Fabric) CodeDirtyPaths() (checkout string, paths []string, err error) {
	paths, err = codeDirtyPaths(f)
	if err != nil {
		return "", nil, fmt.Errorf("fabricengine: code checkout dirty paths: %w", err)
	}
	return f.warpPath, paths, nil
}

// CodeWorktreeChanges returns every uncommitted path of the code checkout's live worktree, untracked files included.
// The paths are relative to that checkout and slash-separated.
func (f *Fabric) CodeWorktreeChanges() ([]string, error) {
	paths, err := f.code.WorktreeChangedFiles()
	if err != nil {
		return nil, fmt.Errorf("fabricengine: code checkout worktree changes: %w", err)
	}
	return paths, nil
}

// RecordsFileUncommitted reports whether the records checkout holds an uncommitted change to file, untracked included.
// file is relative to the checkout root.
func (f *Fabric) RecordsFileUncommitted(file string) (bool, error) {
	paths, err := f.RecordsUncommittedFiles()
	if err != nil {
		return false, err
	}
	return slices.Contains(paths, filepath.ToSlash(file)), nil
}

// RecordsUncommittedFiles returns every path of the records checkout with an uncommitted change, untracked included.
// Each path is relative to the checkout root, with forward slashes.
func (f *Fabric) RecordsUncommittedFiles() ([]string, error) {
	paths, err := f.records.WorktreeChangedFiles()
	if err != nil {
		return nil, fmt.Errorf("fabricengine: records checkout worktree changes: %w", err)
	}
	return paths, nil
}

// Status reports every uncommitted path on both sides of the warp<->weft pair, merged into one side-labelled slice.
func (f *Fabric) Status() ([]fabriclayout.ChangeEntry, error) {
	warpFiles, err := f.code.WorktreeChangedFiles()
	if err != nil {
		return nil, fmt.Errorf("fabricengine: status warp side: %w", err)
	}

	weftFiles, err := f.records.WorktreeChangedFiles()
	if err != nil {
		return nil, fmt.Errorf("fabricengine: status weft side: %w", err)
	}

	var entries []fabriclayout.ChangeEntry
	for _, path := range warpFiles {
		entries = append(entries, fabriclayout.ChangeEntry{Path: path, Side: fabriclayout.SideWarp})
	}
	for _, path := range weftFiles {
		entries = append(entries, fabriclayout.ChangeEntry{Path: path, Side: fabriclayout.SideWeft})
	}
	return entries, nil
}
