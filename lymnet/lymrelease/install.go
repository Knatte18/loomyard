// install.go checks a fetched release's parts against its manifest and installs them.

package lymrelease

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"

	"github.com/Knatte18/lymnet/internal/filelock"
	"github.com/Knatte18/lymnet/internal/tempdir"
	"github.com/Knatte18/lymnet/netdirs"
)

// Parts names the files that hold the fetched parts of a release.
type Parts struct {
	Lym string
	// Plugin is the tar of the plugin's tracked files.
	Plugin string
}

// ProbeError reports a release whose lym failed its probe on this machine, which records it as refused.
type ProbeError struct {
	// Cause says why the probe failed.
	Cause string
}

// Error implements error.
func (e *ProbeError) Error() string {
	return "lymrelease: the release is refused: " + e.Cause
}

// ErrProbeInterrupted reports a probe that was ended or never started.
// The reason says nothing about the probed binary.
var ErrProbeInterrupted = errors.New("lymrelease: the probe was interrupted")

// LockInstall waits until no one else holds the install lock of the release directory dir, which it makes when missing.
// It holds the lock until the returned function is called.
func LockInstall(dir string) (func(), error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("make the release directory: %w", err)
	}
	held, err := filelock.Acquire(filepath.Join(dir, netdirs.ReleaseInstallLockName))
	if err != nil {
		return nil, fmt.Errorf("lock the release install: %w", err)
	}
	return func() { _ = held.Release() }, nil
}

// Install installs the offered release signed on machine from parts, when the decision on it is to install.
// One install runs at a time on a machine, and each decides on what the ones before it left.
// A refused release returns a *ProbeError, and every other decision but installing returns nil with no file touched.
// A failed probe leaves the installed lym in place, records the release as refused and returns a *ProbeError.
// An install that dies part way is completed by the next one.
func Install(ctx context.Context, machine Machine, signed Signed, parts Parts) error {
	unlock, err := LockInstall(machine.Dirs.ReleaseDir())
	if err != nil {
		return err
	}
	defer unlock()

	verdict, err := Decide(machine, signed)
	if err != nil {
		return err
	}
	switch verdict.Decision {
	case DecisionRefused:
		return &ProbeError{Cause: verdict.Cause}
	case DecisionInstall:
		return installParts(ctx, machine, verdict.Manifest, signed, parts)
	default:
		return nil
	}
}

// installParts checks every part against manifest and then replaces each installed file that differs, lym last.
func installParts(ctx context.Context, machine Machine, manifest Manifest, signed Signed, parts Parts) error {
	// The checked copy is what gets probed and renamed, so no later change of the part reaches the installed lym.
	stagedLym, err := stageBinary(parts.Lym, machine.Lym, manifest.LymSHA256)
	if err != nil {
		return err
	}
	// Removing fails harmlessly once the rename has moved the file.
	defer os.Remove(stagedLym)
	tempDir, err := machine.TempDir()
	if err != nil {
		return err
	}
	extracted, err := tempdir.Make(tempDir, "lym-release-plugin-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(extracted)
	pluginFiles, err := ExtractCheckedPlugin(parts.Plugin, extracted, manifest.PluginTreeHash)
	if err != nil {
		return err
	}

	lymInstalled, err := fileHashesTo(machine.Lym, manifest.LymSHA256)
	if err != nil {
		return err
	}
	if !lymInstalled {
		if err := probeStagedLym(ctx, machine, manifest, stagedLym); err != nil {
			return err
		}
	}
	if err := mirrorPlugin(machine.Home, manifest, extracted, pluginFiles); err != nil {
		return err
	}
	releaseDir := machine.Dirs.ReleaseDir()
	if err := markInstallUnfinished(releaseDir); err != nil {
		return err
	}
	if err := StoreRelease(releaseDir, signed, parts.Plugin); err != nil {
		return err
	}
	if !lymInstalled {
		if err := os.Rename(stagedLym, machine.Lym); err != nil {
			return fmt.Errorf("install lym: %w", err)
		}
	}
	return MarkInstallFinished(releaseDir)
}

// stageBinary copies the file at part to an executable temporary file beside dest and returns its path.
// The returned copy hashes to want.
func stageBinary(part, dest, want string) (string, error) {
	source, err := os.Open(part)
	if err != nil {
		return "", fmt.Errorf("open release part: %w", err)
	}
	defer source.Close()
	// The extension is kept because Windows runs a file by it.
	staged, err := os.CreateTemp(filepath.Dir(dest), ".lym-release-*"+filepath.Ext(dest))
	if err != nil {
		return "", fmt.Errorf("stage release part: %w", err)
	}
	_, copyErr := io.Copy(staged, source)
	err = errors.Join(copyErr, staged.Chmod(0o755), staged.Close())
	if err == nil {
		err = checkPart(staged.Name(), want)
	}
	if err != nil {
		_ = os.Remove(staged.Name())
		return "", fmt.Errorf("stage release part %s: %w", part, err)
	}
	return staged.Name(), nil
}

// checkPart checks that file hashes to want.
func checkPart(file, want string) error {
	sum, err := FileSHA256(file)
	if err != nil {
		return fmt.Errorf("hash release part: %w", err)
	}
	if sum != want {
		return fmt.Errorf("release part %s does not match the manifest", file)
	}
	return nil
}

// ExtractCheckedPlugin unpacks the plugin tar at tarPath into the empty directory dir.
// It returns the slash paths, relative to dir, of the files it created, whose tree hashes to treeHash.
// The tar need not be trusted: nothing is written outside dir.
func ExtractCheckedPlugin(tarPath, dir, treeHash string) ([]string, error) {
	archive, err := os.Open(tarPath)
	if err != nil {
		return nil, fmt.Errorf("open release plugin tar: %w", err)
	}
	defer archive.Close()
	files, err := ExtractPluginTar(archive, dir)
	if err != nil {
		return nil, err
	}
	tree, err := DiskTree(dir)
	if err != nil {
		return nil, err
	}
	if got := TreeHash(tree); got != treeHash {
		return nil, fmt.Errorf("the plugin tar unpacks to the tree hash %s, not the manifest's %s", got, treeHash)
	}
	return files, nil
}

// probeStagedLym probes the staged lym and records the release as refused when the probe fails.
func probeStagedLym(ctx context.Context, machine Machine, manifest Manifest, staged string) error {
	commit, err := machine.Probe(ctx, staged)
	if errors.Is(err, ErrProbeInterrupted) {
		return err
	}
	var cause string
	switch {
	case err != nil:
		cause = err.Error()
	case commit != manifest.Commit:
		cause = fmt.Sprintf("the new lym names commit %q, and the release names %q", commit, manifest.Commit)
	default:
		return nil
	}
	if err := RecordRefused(machine.Dirs, Refusal{Serial: manifest.Serial, Cause: cause}); err != nil {
		return err
	}
	return &ProbeError{Cause: cause}
}

// mirrorPlugin mirrors the extracted plugin into its cache directory.
// A plugin that Claude Code's record does not name, or one already matching the manifest, is left alone.
func mirrorPlugin(home string, manifest Manifest, extracted string, files []string) error {
	installed, err := PluginInstalled(home, manifest.Plugin)
	if err != nil || !installed {
		return err
	}
	cache := PluginCacheDir(home, manifest.Plugin)
	matches, err := treeHashesTo(cache, manifest.PluginTreeHash)
	if err != nil || matches {
		return err
	}
	base := filepath.Base(extracted)
	sources := make([]string, len(files))
	for i, file := range files {
		sources[i] = path.Join(base, file)
	}
	if err := MirrorFiles(filepath.Dir(extracted), base, sources, cache); err != nil {
		return fmt.Errorf("mirror the release plugin: %w", err)
	}
	return nil
}

// StoreRelease writes signed and the plugin tar at tarPath into the release directory dir.
// It writes nothing when dir holds signed already.
func StoreRelease(dir string, signed Signed, tarPath string) error {
	stored, found, err := ReadRelease(dir)
	if err != nil {
		return err
	}
	if found && bytes.Equal(stored.Manifest, signed.Manifest) && bytes.Equal(stored.Signature, signed.Signature) {
		return nil
	}
	archive, err := os.Open(tarPath)
	if err != nil {
		return fmt.Errorf("open release plugin tar: %w", err)
	}
	defer archive.Close()
	return WriteRelease(dir, signed, archive)
}
