// prebuild.go builds `lym` once for a tagged `lym gate test` run whose tests may use it.
// Every package of that run shares the one binary.
// Inside a hub, the binary is kept in the hub's content-addressed store, which also indexes it by its source.

package gaterun

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gocmdenv"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/tentrun"
)

// prebuiltRetention is how long a stored entry stays after its last use before a later prebuild prunes it.
// A binary a live run holds stays past it.
const prebuiltRetention = 2 * time.Hour

// prebuiltNamePrefix starts every stored binary's name, followed by the leading hex digits of its SHA-256.
const prebuiltNamePrefix = "lym-"

// PrebuiltHoldSuffix ends the name of the lock file beside a stored entry.
// A run holds that lock shared while it uses the entry, and the entry is removed only once it can be taken exclusive.
const PrebuiltHoldSuffix = ".hold"

// prebuiltStoreLockSuffix is appended to a store directory's path to name the store's lock, which sits outside the store.
// A hold is taken while that lock is held shared, and an entry is removed while it is held exclusive,
// so no run takes a hold on a hold file that is being removed.
const prebuiltStoreLockSuffix = ".lock"

// LymBuild is one build of `<Root>/cmd/lym`: the go command, the flags and environment it runs with,
// and the store that keeps the binary.
type LymBuild struct {
	// GoBinary is the go command the build runs.
	GoBinary string
	// Root is the directory whose `cmd/lym` is built.
	Root string
	// Parallel is the build's `-p` value.
	Parallel int
	// StoreDir keeps the binary under a name from its content; empty keeps it only for the caller.
	StoreDir string
	// PipeWait bounds how long the build's output is still read once the build ended or was killed.
	PipeWait time.Duration
	// Tent is where the build runs; nil runs it outside a tent.
	// The go runs that only read the source, and build and run nothing, are always outside.
	Tent *tentrun.Tent
	// Env is the build's whole environment; nil leaves it the process's, or in a tent the tent's.
	// Every go run of the build sets `GOTOOLCHAIN=local` over it and appends `-mod=readonly` to its GOFLAGS.
	Env []string
	// Flags are further flags of `go build`, put after `-trimpath`.
	Flags []string
	// Stamp names the VCS identity the build stamps into the binary, as BuildStamp renders it.
	// Empty means the identity is unknown, so the build always runs.
	Stamp string
}

// environ returns the environment the build itself runs with, before the pins of a go run.
func (build LymBuild) environ() []string {
	if build.Env != nil {
		return build.Env
	}
	return build.Tent.Environ()
}

// PrebuildLym builds `<root>/cmd/lym` as build describes, into a fresh directory of its own.
// The error is a tentrun.Refusal when no tent started for the build.
// The build runs at a low CPU priority, under the run's `-p` cap and with `-trimpath`,
// and it returns the binary path and a cleanup that removes what the run does not keep.
// With a store directory, the binary is published into it under a name derived from its content,
// and that path is returned, so two runs on an unchanged tree export the same path and go test's cache keys stay stable.
// The store keeps the binary for later runs.
// The run holds the stored binary until it calls the cleanup, so no prune removes it while the run uses it.
// With a store directory and a stamp, a later call on the same source and settings gets the stored binary
// and runs no `go build`.
// A build whose source changed while it ran is not reused that way.
// Without a store directory the returned path is the build directory's, which the cleanup removes.
// A root without `cmd/lym` builds nothing and returns an empty path and a cleanup that does nothing.
// A cancelled ctx kills the build's whole process group.
func PrebuildLym(ctx context.Context, build LymBuild) (bin string, cleanup func(), err error) {
	return prebuildLym(ctx, build, "")
}

// prebuildLym is PrebuildLym whose log lines name spawnTier alone when spawnTier is not empty.
// The lines then hold no binary, path or argument.
func prebuildLym(ctx context.Context, build LymBuild, spawnTier string) (bin string, cleanup func(), err error) {
	if info, statErr := os.Stat(filepath.Join(build.Root, "cmd", "lym")); statErr != nil || !info.IsDir() {
		return "", func() {}, nil
	}
	sourceKey := build.sourceKey(ctx, spawnTier)
	if sourceKey != "" {
		if stored, found := storedBySource(build.StoreDir, sourceKey, time.Now()); found {
			release, held, err := holdStored(stored, time.Now())
			if err != nil {
				return "", nil, fmt.Errorf("hold the prebuilt lym in %s: %w", build.StoreDir, err)
			}
			if held {
				logger.Info("gate test: reused the stored build of lym, whose source is unchanged")
				return stored, release, nil
			}
		}
	}
	dir, err := build.Tent.MkdirTemp("lym-prebuilt-")
	if err != nil {
		return "", nil, fmt.Errorf("create the prebuilt lym directory: %w", err)
	}
	cleanup = func() { os.RemoveAll(dir) }

	bin = filepath.Join(dir, "lym")
	args := append([]string{"build", "-C", build.Root, "-p", strconv.Itoa(build.Parallel), "-trimpath"}, build.Flags...)
	cmd := exec.CommandContext(ctx, build.GoBinary, append(args, "-o", bin, "./cmd/lym")...)
	proc.ConfigureGroupKill(cmd, func(pid int, groupErr error) {
		logger.Info("gate test: killed the process group of the go build of lym", "pid", pid, "error", groupErr)
	})
	cmd.WaitDelay = build.PipeWait
	cmd.Env = gocmdenv.LocalReadOnly(build.environ())
	if spawnTier != "" {
		logger.Info("gate test: spawning go build of lym", "tier", spawnTier)
	} else {
		logger.Info("gate test: spawning go build of lym", "binary", build.GoBinary, "args", strings.Join(cmd.Args[1:], " "))
	}
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	stay, err := build.Tent.Enter(ctx, cmd)
	if err != nil {
		cleanup()
		return "", nil, err
	}
	buildErr := stay.End(RunAtLowPriority(cmd))
	if errors.Is(buildErr, exec.ErrWaitDelay) {
		buildErr = nil
	}
	logger.Info("gate test: go build of lym ended", "error", buildErr)
	if buildErr == nil && build.Tent != nil {
		// What the build ran can put a link there, and the copy into the store would then read a file outside the tent.
		if info, err := os.Lstat(bin); err != nil {
			buildErr = err
		} else if !info.Mode().IsRegular() {
			buildErr = fmt.Errorf("%s is no regular file", bin)
		}
	}
	if buildErr != nil {
		cleanup()
		return "", nil, fmt.Errorf("%s build -C %s ./cmd/lym: %w\n%s", build.GoBinary, build.Root, buildErr, out.Bytes())
	}
	if build.StoreDir == "" {
		return bin, cleanup, nil
	}
	stored, err := storePrebuilt(bin, build.StoreDir, time.Now())
	if err != nil {
		cleanup()
		return "", nil, fmt.Errorf("keep the prebuilt lym in %s: %w", build.StoreDir, err)
	}
	release, held, err := holdStored(stored, time.Now())
	if err == nil && !held {
		// A prune that listed the entry before the publish refreshed it can remove it before the hold,
		// so it is published once more.
		if err = copyIntoPlace(bin, stored, time.Now()); err == nil {
			release, held, err = holdStored(stored, time.Now())
		}
		if err == nil && !held {
			err = errors.New("a prune removed it before the run held it")
		}
	}
	cleanup()
	if err != nil {
		return "", nil, fmt.Errorf("hold the prebuilt lym in %s: %w", build.StoreDir, err)
	}
	if sourceKey != "" {
		// The key was read before go build read the files, so an edit made while it ran leaves a binary of the new content.
		if build.sourceKey(ctx, spawnTier) != sourceKey {
			logger.Info("gate test: the source of lym changed during the build, so the build is not indexed")
		} else if err := indexSource(build.StoreDir, sourceKey, filepath.Base(stored)); err != nil {
			logger.Warn("gate test: could not index the prebuilt lym by its source", "cause", err)
		}
	}
	return stored, release, nil
}

// LostPrebuiltLine returns the notice of a vanished prebuilt lym for tier when no file is at bin.
// bin is the binary the run was given.
// It returns "" while the file is there.
func LostPrebuiltLine(tier, bin string) string {
	if _, err := os.Stat(bin); !errors.Is(err, os.ErrNotExist) {
		return ""
	}
	return gateslot.PrebuiltLostNoticeLine(tier, bin)
}

// holdStored takes a shared hold on the stored entry at stored and marks the last use of the entry and of its hold.
// It returns the release that gives the hold up, and reports false, holding nothing, when the entry is gone.
// The hold lasts until the release or the end of the process, whatever time passes, a suspend included.
func holdStored(stored string, now time.Time) (release func(), held bool, err error) {
	storeLockPath := prebuiltStoreLockPath(filepath.Dir(stored))
	storeLock, err := lock.AcquireReadLock(storeLockPath)
	if err != nil {
		return nil, false, err
	}
	defer releasePrebuiltLock(storeLock, storeLockPath)
	holdPath := lock.TrackedFileLockPath(stored, PrebuiltHoldSuffix)
	hold, err := lock.AcquireReadLock(holdPath)
	if err != nil {
		return nil, false, err
	}
	release = func() { releasePrebuiltLock(hold, holdPath) }
	if err := os.Chtimes(holdPath, now, now); err != nil {
		release()
		return nil, false, err
	}
	refreshed, err := refreshStored(stored, now)
	if err != nil || !refreshed {
		release()
		return nil, false, err
	}
	return release, true, nil
}

// prebuiltStoreLockPath returns the path of the lock of the store at storeDir.
func prebuiltStoreLockPath(storeDir string) string {
	return lock.TrackedFileLockPath(storeDir, prebuiltStoreLockSuffix)
}

// releasePrebuiltLock releases a store or hold lock taken at path, and logs a failure.
func releasePrebuiltLock(taken *lock.FileLock, path string) {
	if err := taken.Release(); err != nil {
		logger.Warn("gate test: could not release a lock of the prebuilt lym store", "path", path, "cause", err)
	}
}

// lockStoreForRemoval takes the lock of the store at storeDir exclusive without waiting, and returns its release.
// It reports false, having logged why, when a run is taking a hold, another removal runs or the lock cannot be taken.
func lockStoreForRemoval(storeDir string) (release func(), ok bool) {
	path := prebuiltStoreLockPath(storeDir)
	storeLock, free, err := lock.TryAcquireWriteLock(path)
	if err != nil {
		logger.Warn("gate test: could not lock the prebuilt lym store, so nothing is removed from it", "dir", storeDir, "cause", err)
		return nil, false
	}
	if !free {
		logger.Info("gate test: the prebuilt lym store is in use, so nothing is removed from it now", "dir", storeDir)
		return nil, false
	}
	return func() { releasePrebuiltLock(storeLock, path) }, true
}

// sourceKey returns the key of build's source, or "" when build has no store or stamp, or its key cannot be read.
// A key that cannot be read is logged, without its cause when spawnTier is set, since that cause may name a path.
func (build LymBuild) sourceKey(ctx context.Context, spawnTier string) string {
	if build.StoreDir == "" || build.Stamp == "" {
		return ""
	}
	key, err := lymSourceKey(ctx, build)
	switch {
	case err == nil:
		return key
	case spawnTier != "":
		logger.Info("gate test: could not key the lym build by its source, so it builds", "tier", spawnTier)
	default:
		logger.Info("gate test: could not key the lym build by its source, so it builds", "cause", err)
	}
	return ""
}

// sourceIndexPath returns the path of the entry of storeDir that indexes the build of the source key.
func sourceIndexPath(storeDir, key string) string {
	return filepath.Join(storeDir, sourceIndexPrefix+key[:16])
}

// storedBySource returns the binary that storeDir's index entry for the source key names, and whether there is one.
// It refreshes the last use of the index entry and of the binary,
// so a prune spares both while builds of that source go on.
// An index entry that is missing or unreadable reports false.
// So does one that names no binary entry, or whose binary a prune removed.
func storedBySource(storeDir, key string, now time.Time) (string, bool) {
	index := sourceIndexPath(storeDir, key)
	content, err := os.ReadFile(index)
	name := string(content)
	if err != nil || !strings.HasPrefix(name, prebuiltNamePrefix) || filepath.Base(name) != name {
		return "", false
	}
	stored := filepath.Join(storeDir, name)
	if refreshed, err := refreshStored(stored, now); err != nil || !refreshed {
		return "", false
	}
	if _, err := refreshStored(index, now); err != nil {
		logger.Warn("gate test: could not mark the last use of a prebuilt lym's source index", "path", index, "cause", err)
	}
	return stored, true
}

// indexSource records in storeDir that the build of the source key is the binary entry named entry.
// A concurrent reader never reads half of the index entry.
func indexSource(storeDir, key, entry string) error {
	index := sourceIndexPath(storeDir, key)
	staging := index + ".partial-" + strconv.Itoa(os.Getpid())
	if err := os.WriteFile(staging, []byte(entry), 0o644); err != nil {
		os.Remove(staging)
		return err
	}
	if err := os.Rename(staging, index); err != nil {
		os.Remove(staging)
		return err
	}
	return nil
}

// storePrebuilt publishes the binary at bin into storeDir under `lym-` plus the first 16 hex digits of its SHA-256.
// It returns the stored path.
// A binary already stored under that name is kept and its modification time set to now, which marks its last use.
// A concurrent run never sees half a binary.
// It also prunes every other entry of storeDir that no live run holds
// and that was last modified more than the retention period before now.
// A failed removal is only logged, and a store that is in use at that moment is not pruned.
func storePrebuilt(bin, storeDir string, now time.Time) (string, error) {
	sum, err := FileSHA256(bin)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(storeDir, 0o755); err != nil {
		return "", err
	}
	name := prebuiltNamePrefix + sum[:16]
	stored := filepath.Join(storeDir, name)
	refreshed, err := refreshStored(stored, now)
	if err != nil {
		return "", err
	}
	if !refreshed {
		if err := copyIntoPlace(bin, stored, now); err != nil {
			return "", err
		}
	}
	pruneStore(storeDir, name, now)
	return stored, nil
}

// refreshStored sets the modification time of the entry at stored to now, which marks its last use.
// It reports whether the entry is there to use.
// An entry that is missing, or that a concurrent prune removes right after the refresh, reports false with no error.
func refreshStored(stored string, now time.Time) (bool, error) {
	if err := os.Chtimes(stored, now, now); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	if _, err := os.Stat(stored); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// copyIntoPlace copies the executable at src to dst and sets its modification time to now.
// A concurrent run never sees half of dst.
// On a platform whose rename refuses an existing target, a dst another run published first is kept.
func copyIntoPlace(src, dst string, now time.Time) error {
	staging := dst + ".partial-" + strconv.Itoa(os.Getpid())
	if err := copyExecutable(src, staging); err != nil {
		os.Remove(staging)
		return err
	}
	if err := os.Chtimes(staging, now, now); err != nil {
		os.Remove(staging)
		return err
	}
	if err := os.Rename(staging, dst); err != nil {
		os.Remove(staging)
		if _, statErr := os.Stat(dst); statErr == nil {
			return nil
		}
		return err
	}
	return nil
}

// copyExecutable writes the content of src to a new file dst with mode 0755.
func copyExecutable(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// FileSHA256 returns the lowercase hex SHA-256 of the file at path.
func FileSHA256(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// pruneStore removes every entry of storeDir last modified more than the retention period before now.
// It never removes keep or keep's hold file.
// An entry a live run holds stays, however old, and so does a hold file a live run holds:
// a suspend makes a binary that a run still uses look long unused.
// Each removal is logged; a failure is logged and the entry left for a later prune.
// A store that is in use at that moment is not pruned at all.
func pruneStore(storeDir, keep string, now time.Time) {
	unlock, ok := lockStoreForRemoval(storeDir)
	if !ok {
		return
	}
	defer unlock()
	entries, err := os.ReadDir(storeDir)
	if err != nil {
		logger.Warn("gate test: could not list the prebuilt lym store", "dir", storeDir, "cause", err)
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		if name == keep || name == keep+PrebuiltHoldSuffix {
			continue
		}
		info, err := entry.Info()
		if err != nil || now.Sub(info.ModTime()) <= prebuiltRetention {
			continue
		}
		path := filepath.Join(storeDir, name)
		holdPath := path
		if !strings.HasSuffix(name, PrebuiltHoldSuffix) {
			holdPath = lock.TrackedFileLockPath(path, PrebuiltHoldSuffix)
		}
		removeUnheld(path, holdPath)
	}
}

// RemoveUnheldPrebuilt removes the prebuilt store entry at path and its hold file, unless a live run holds the entry.
// It reports whether it removed them.
// The entry also stays while its store is in use at that moment, and when a removal fails.
func RemoveUnheldPrebuilt(path string) bool {
	unlock, ok := lockStoreForRemoval(filepath.Dir(path))
	if !ok {
		return false
	}
	defer unlock()
	return removeUnheld(path, lock.TrackedFileLockPath(path, PrebuiltHoldSuffix))
}

// removeUnheld removes the store entry at path and its hold file at holdPath, unless a live run holds holdPath.
// It reports whether it removed them.
// A hold file that is itself the entry passes its own path as both.
// The caller holds the store's lock exclusive.
func removeUnheld(path, holdPath string) bool {
	guard, free, err := lock.TryAcquireWriteLock(holdPath)
	if err != nil {
		logger.Warn("gate test: could not check whether a live run holds a prebuilt lym entry", "path", path, "cause", err)
		return false
	}
	if !free {
		logger.Info("gate test: kept a prebuilt lym entry, since a live run holds it", "path", path)
		return false
	}
	// Released before the removal, since Windows deletes no file that has an open handle.
	// No run can take the hold meanwhile, as the store's lock is exclusive.
	releasePrebuiltLock(guard, holdPath)
	removals := []string{path}
	if holdPath != path {
		removals = append(removals, holdPath)
	}
	for _, removal := range removals {
		if err := os.RemoveAll(removal); err != nil && !errors.Is(err, os.ErrNotExist) {
			logger.Warn("gate test: could not remove a prebuilt lym entry", "path", removal, "cause", err)
			return false
		}
	}
	logger.Info("gate test: removed a prebuilt lym entry", "path", path)
	return true
}
