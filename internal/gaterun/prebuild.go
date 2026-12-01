// prebuild.go builds `lym` once for a tagged `lym gate test` run whose tests may use it.
// Every package of that run shares the one binary.
// Every package reaches it through gateslot.PrebuiltLymEnv.
// Inside a hub, the binary is kept in the hub's content-addressed store.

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

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/proc"
)

// prebuiltRetention is how long a stored binary stays after its last use before a later prebuild prunes it.
// It is far longer than any gate run, so no run loses its binary while it still runs.
const prebuiltRetention = 2 * time.Hour

// prebuiltNamePrefix starts every stored binary's name, followed by the leading hex digits of its SHA-256.
const prebuiltNamePrefix = "lym-"

// PrebuildLym builds `<root>/cmd/lym` with goBinary into a fresh directory in the process run directory.
// The build runs at a low CPU priority, under the run's `-p` cap and with `-trimpath`,
// and it returns the binary path and a cleanup that removes what the run does not keep.
// With storeDir non-empty, the binary is published into storeDir under a name derived from its content,
// and that path is returned, so two runs on an unchanged tree export the same path and go test's cache keys stay stable.
// The build directory is then removed at once, and the store keeps the binary for later runs.
// With storeDir empty the returned path is the build directory's, which the cleanup removes.
// A root without `cmd/lym` builds nothing and returns an empty path and a cleanup that does nothing.
// A build failure returns an error carrying the build's output.
// A cancelled ctx kills the build's whole process group.
// Once the build ended or was killed, its output is still read for at most pipeWait.
// A non-nil env is the build's whole environment; nil leaves it the process's.
// buildFlags are further flags of `go build`, put after `-trimpath`.
func PrebuildLym(ctx context.Context, goBinary, root string, parallel int, storeDir string, pipeWait time.Duration, env []string, buildFlags []string) (bin string, cleanup func(), err error) {
	return prebuildLym(ctx, goBinary, root, parallel, storeDir, pipeWait, env, buildFlags, "")
}

// prebuildLym is PrebuildLym whose spawn line names spawnTier alone when spawnTier is not empty.
// The line then holds no binary, path or argument.
func prebuildLym(ctx context.Context, goBinary, root string, parallel int, storeDir string, pipeWait time.Duration, env []string, buildFlags []string, spawnTier string) (bin string, cleanup func(), err error) {
	if info, statErr := os.Stat(filepath.Join(root, "cmd", "lym")); statErr != nil || !info.IsDir() {
		return "", func() {}, nil
	}
	dir, err := lymtemp.MkdirTemp("lym-prebuilt-")
	if err != nil {
		return "", nil, fmt.Errorf("create the prebuilt lym directory: %w", err)
	}
	cleanup = func() { os.RemoveAll(dir) }

	bin = filepath.Join(dir, "lym")
	args := append([]string{"build", "-C", root, "-p", strconv.Itoa(parallel), "-trimpath"}, buildFlags...)
	cmd := exec.CommandContext(ctx, goBinary, append(args, "-o", bin, "./cmd/lym")...)
	proc.ConfigureGroupKill(cmd, func(pid int, groupErr error) {
		logger.Info("gate test: killed the process group of the go build of lym", "pid", pid, "error", groupErr)
	})
	cmd.WaitDelay = pipeWait
	cmd.Env = env
	if spawnTier != "" {
		logger.Info("gate test: spawning go build of lym", "tier", spawnTier)
	} else {
		logger.Info("gate test: spawning go build of lym", "binary", goBinary, "args", strings.Join(cmd.Args[1:], " "))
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
		return "", nil, fmt.Errorf("%s build -C %s ./cmd/lym: %w\n%s", goBinary, root, buildErr, out.Bytes())
	}
	if storeDir == "" {
		return bin, cleanup, nil
	}
	stored, err := storePrebuilt(bin, storeDir, time.Now())
	cleanup()
	if err != nil {
		return "", nil, fmt.Errorf("keep the prebuilt lym in %s: %w", storeDir, err)
	}
	return stored, func() {}, nil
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
