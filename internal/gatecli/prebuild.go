// prebuild.go builds `lym` once for a tagged `lym gate test` run whose tests may use it.
// Every package of that run shares the one binary.
// Every package reaches it through gateslot.PrebuiltLymEnv.
// Inside a hub, the binary is kept in the hub's content-addressed store.

package gatecli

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
	"github.com/Knatte18/loomyard/internal/impactset"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/proc"
)

// needsPrebuiltLym reports whether run's tier asks for a prebuilt `lym` and a test the run executes may use it.
// root is the worktree root the invocations' run directories resolve against.
// A command that takes no targets runs whole whatever the invocations' targets say, so it counts as using it.
// A tier that asks for one but whose targets' tests cannot use it logs that it builds none.
func needsPrebuiltLym(run tierRun, root string) bool {
	if !run.tier.PrebuiltLym {
		return false
	}
	if !gateslot.HoldsTargets(run.tier.Command) || invocationsUseLymBinary(root, run.invocations) {
		return true
	}
	logger.Info("gate test: no targeted package's tests use the lym binary, so the tier builds none", "tier", tierName(run.number))
	return false
}

// invocationsUseLymBinary reports whether a test the invocations run may use the prebuilt `lym`.
// An invocation with no target runs its command whole, and so does a target that holds `...`,
// and a target that is no relative or absolute directory may name any package:
// each counts as using it.
// A directory target resolves against its invocation's run directory under root.
// It counts when impactset.TestsUseLymBinary reports that the tests in that directory use the binary.
func invocationsUseLymBinary(root string, invocations []invocation) bool {
	for _, invocation := range invocations {
		if len(invocation.targets) == 0 {
			return true
		}
		dir := resolveRunDir(root, invocation.dir)
		for _, target := range invocation.targets {
			if strings.Contains(target, "...") || !isDirectoryTarget(target) {
				return true
			}
			if impactset.TestsUseLymBinary(resolveRunDir(dir, target)) {
				return true
			}
		}
	}
	return false
}

// isDirectoryTarget reports whether target names a directory as `go` reads a package argument:
// `.` or `..`, a path opening with one of them and a slash, or an absolute path.
func isDirectoryTarget(target string) bool {
	return target == "." || target == ".." || strings.HasPrefix(target, "./") || strings.HasPrefix(target, "../") || filepath.IsAbs(target)
}

// prebuiltRetention is how long a stored binary stays after its last use before a later prebuild prunes it.
// It is far longer than any gate run, so no run loses its binary while it still runs.
const prebuiltRetention = 2 * time.Hour

// prebuiltNamePrefix starts every stored binary's name, followed by the leading hex digits of its SHA-256.
const prebuiltNamePrefix = "lym-"

// buildRoot returns the directory whose `cmd/lym` a run builds: the worktree root inside a hub, dir outside one.
func buildRoot(location *lymcwd.Location, dir string) string {
	if location != nil {
		return location.WorktreePath()
	}
	return dir
}

// prebuildLym builds `<root>/cmd/lym` with goBinary into a fresh directory in the process run directory.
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
func prebuildLym(ctx context.Context, goBinary, root string, parallel int, storeDir string, pipeWait time.Duration, env []string) (bin string, cleanup func(), err error) {
	if info, statErr := os.Stat(filepath.Join(root, "cmd", "lym")); statErr != nil || !info.IsDir() {
		return "", func() {}, nil
	}
	dir, err := lymtemp.MkdirTemp("lym-prebuilt-")
	if err != nil {
		return "", nil, fmt.Errorf("create the prebuilt lym directory: %w", err)
	}
	cleanup = func() { os.RemoveAll(dir) }

	bin = filepath.Join(dir, "lym")
	cmd := exec.CommandContext(ctx, goBinary, "build", "-C", root, "-p", strconv.Itoa(parallel), "-trimpath", "-o", bin, "./cmd/lym")
	proc.ConfigureGroupKill(cmd, func(pid int, groupErr error) {
		logger.Info("gate test: killed the process group of the go build of lym", "pid", pid, "error", groupErr)
	})
	cmd.WaitDelay = pipeWait
	cmd.Env = env
	logger.Info("gate test: spawning go build of lym", "binary", goBinary, "args", strings.Join(cmd.Args[1:], " "))
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	buildErr := runAtLowPriority(cmd)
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
	sum, err := fileSHA256(bin)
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

// fileSHA256 returns the lowercase hex SHA-256 of the file at path.
func fileSHA256(path string) (string, error) {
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
