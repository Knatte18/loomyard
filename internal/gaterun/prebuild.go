// prebuild.go builds `lym` once for a tagged `lym gate test` run whose tests may use it.
// Every package of that run shares the one binary.
// Every package reaches it through gateslot.PrebuiltLymEnv.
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

	"github.com/Knatte18/loomyard/internal/gocmdenv"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/proc"
)

// prebuiltRetention is how long a stored binary stays after its last use before a later prebuild prunes it.
// It is far longer than any gate run, so no run loses its binary while it still runs.
const prebuiltRetention = 2 * time.Hour

// prebuiltNamePrefix starts every stored binary's name, followed by the leading hex digits of its SHA-256.
const prebuiltNamePrefix = "lym-"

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
	// Env is the build's whole environment; nil leaves it the process's.
	// Every go run of the build sets `GOTOOLCHAIN=local` over it and appends `-mod=readonly` to its GOFLAGS.
	Env []string
	// Flags are further flags of `go build`, put after `-trimpath`.
	Flags []string
	// Stamp names the VCS identity the build stamps into the binary, as BuildStamp renders it.
	// Empty means the identity is unknown, so the build always runs.
	Stamp string
}

// PrebuildLym builds `<root>/cmd/lym` as build describes, into a fresh directory in the process run directory.
// The build runs at a low CPU priority, under the run's `-p` cap and with `-trimpath`,
// and it returns the binary path and a cleanup that removes what the run does not keep.
// With a store directory, the binary is published into it under a name derived from its content,
// and that path is returned, so two runs on an unchanged tree export the same path and go test's cache keys stay stable.
// The build directory is then removed at once, and the store keeps the binary for later runs.
// With a store directory and a stamp, the store also indexes the binary by the key of its source.
// A later call whose source key the store indexes gets the stored binary and runs no `go build`.
// A build whose source changed while it ran is not indexed.
// Without a store directory the returned path is the build directory's, which the cleanup removes.
// A root without `cmd/lym` builds nothing and returns an empty path and a cleanup that does nothing.
// A build failure returns an error carrying the build's output.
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
			logger.Info("gate test: reused the stored build of lym, whose source is unchanged")
			return stored, func() {}, nil
		}
	}
	dir, err := lymtemp.MkdirTemp("lym-prebuilt-")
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
	cmd.Env = gocmdenv.LocalReadOnly(build.Env)
	if spawnTier != "" {
		logger.Info("gate test: spawning go build of lym", "tier", spawnTier)
	} else {
		logger.Info("gate test: spawning go build of lym", "binary", build.GoBinary, "args", strings.Join(cmd.Args[1:], " "))
	}
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	buildErr := RunAtLowPriority(cmd)
	if errors.Is(buildErr, exec.ErrWaitDelay) {
		buildErr = nil
	}
	logger.Info("gate test: go build of lym ended", "error", buildErr)
	if buildErr != nil {
		cleanup()
		return "", nil, fmt.Errorf("%s build -C %s ./cmd/lym: %w\n%s", build.GoBinary, build.Root, buildErr, out.Bytes())
	}
	if build.StoreDir == "" {
		return bin, cleanup, nil
	}
	stored, err := storePrebuilt(bin, build.StoreDir, time.Now())
	cleanup()
	if err != nil {
		return "", nil, fmt.Errorf("keep the prebuilt lym in %s: %w", build.StoreDir, err)
	}
	if sourceKey != "" {
		// The key was read before go build read the files, so an edit made while it ran leaves a binary of the new content.
		if build.sourceKey(ctx, spawnTier) != sourceKey {
			logger.Info("gate test: the source of lym changed during the build, so the build is not indexed")
		} else if err := indexSource(build.StoreDir, sourceKey, filepath.Base(stored)); err != nil {
			logger.Warn("gate test: could not index the prebuilt lym by its source", "cause", err)
		}
	}
	return stored, func() {}, nil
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
// The index entry is written under a staging name unique to this process and renamed into place,
// so a concurrent reader never reads half of it.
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
// A new binary, or one a concurrent prune removed around that refresh, is copied in.
// The copy uses a name unique to this process and is renamed into place, so a concurrent run never sees half a binary.
// It then prunes every other entry of storeDir last modified more than prebuiltRetention before now;
// a failed removal is logged, never returned.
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
// An entry that is missing, or that a concurrent prune removes right after the refresh, reports false with no error,
// so the caller publishes it again.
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

// copyIntoPlace copies the executable at src to dst through a sibling staging file named for this process.
// The staging file's modification time is set to now.
// On a platform whose rename refuses an existing target, a dst another run published first is kept.
// The staging file is removed whenever the rename fails.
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

// pruneStore removes every entry of storeDir, other than keep, last modified more than prebuiltRetention before now.
// A failure is logged and the entry left for a later prune.
func pruneStore(storeDir, keep string, now time.Time) {
	entries, err := os.ReadDir(storeDir)
	if err != nil {
		logger.Warn("gate test: could not list the prebuilt lym store", "dir", storeDir, "cause", err)
		return
	}
	for _, entry := range entries {
		if entry.Name() == keep {
			continue
		}
		info, err := entry.Info()
		if err != nil || now.Sub(info.ModTime()) <= prebuiltRetention {
			continue
		}
		path := filepath.Join(storeDir, entry.Name())
		if err := os.RemoveAll(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			logger.Warn("gate test: could not prune a prebuilt lym", "path", path, "cause", err)
		}
	}
}
