// socketfile.go locates the socket of the reed tmux server, checks the length of its path
// and removes the socket file a gone server leaves behind.

package reedengine

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"time"
)

// socketDirFromEnv returns the per-user directory that tmux puts its `-L` sockets in.
// It resolves the directory as tmux does: `$TMUX_TMPDIR`, else `/tmp`, then `tmux-<uid>`.
func socketDirFromEnv() string {
	return socketDirUnder(socketBaseFromEnv())
}

// socketBaseFromEnv returns the directory that holds tmux's per-user socket directory: `$TMUX_TMPDIR`, else `/tmp`.
func socketBaseFromEnv() string {
	if base := os.Getenv("TMUX_TMPDIR"); base != "" {
		return base
	}
	return defaultSocketBase
}

// socketDirUnder returns the per-user socket directory `tmux-<uid>` under base.
func socketDirUnder(base string) string {
	return filepath.Join(base, "tmux-"+strconv.Itoa(os.Getuid()))
}

// defaultSocketBase is the directory tmux puts its per-user socket directory in when `$TMUX_TMPDIR` is unset.
const defaultSocketBase = "/tmp"

// ServerSocketPath returns the socket path of the reed tmux server whose `-L` key is socketKey.
// The socket lies in the per-user socket directory under `$TMUX_TMPDIR` as this process sees it.
func ServerSocketPath(socketKey string) string {
	return filepath.Join(socketDirFromEnv(), socketKey)
}

// resolvedSocketDir returns the per-user socket directory under the socket base, with its symlinks resolved,
// so that the path is measured at the length tmux sees.
// A base that cannot be resolved is used as it is.
func resolvedSocketDir() string {
	base := socketBaseFromEnv()
	if resolved, err := filepath.EvalSymlinks(base); err == nil {
		base = resolved
	}
	return socketDirUnder(base)
}

// resolvedSocketPath returns the socket path of the `-L` key as tmux binds it.
// The path is absolute, with the socket base's symlinks resolved.
func resolvedSocketPath(key string) string {
	base, err := filepath.EvalSymlinks(socketBaseFromEnv())
	if err == nil {
		base, err = filepath.Abs(base)
	}
	if err != nil {
		// tmux puts its socket under the default base when it cannot resolve the one it is given.
		base = defaultSocketBase
		if resolved, err := filepath.EvalSymlinks(base); err == nil {
			base = resolved
		}
	}
	return filepath.Join(socketDirUnder(base), key)
}

// unixSocketPathLimit returns the longest socket path in bytes that the OS accepts for goos.
// The limit is the `sun_path` size less the terminating NUL: 108 bytes on linux, 104 elsewhere.
func unixSocketPathLimit(goos string) int {
	if goos == "linux" {
		return 107
	}
	return 103
}

// checkSocketPathLength returns an error when the socket path for the `-L` key under dir is longer than limit bytes.
// The error names the path, its length and the limit, and it suggests a shorter `TMUX_TMPDIR`.
func checkSocketPathLength(dir, key string, limit int) error {
	path := filepath.Join(dir, key)
	if len(path) <= limit {
		return nil
	}
	return fmt.Errorf("tmux socket path %s is %d bytes, over the %d-byte limit of a unix socket path; set TMUX_TMPDIR to a shorter directory", path, len(path), limit)
}

// socketGoneWait bounds how long to wait for a server sent `kill-server` to stop answering on its socket.
const socketGoneWait = 2 * time.Second

// removeSocketFileOnceGone removes the socket file of the `-L` key under dir once its server is gone.
// `kill-server` is asynchronous, so it waits up to wait for the server to go.
// A file still there after wait stays, with no error.
func removeSocketFileOnceGone(dir, key string, wait time.Duration) error {
	return removeSocketFileOnceGonePolling(dir, key, wait, processExitPoll)
}

// removeSocketFileOnceGonePolling removes the socket file of the `-L` key under dir once its server is gone.
// It waits up to wait for the server to go, trying the removal once every poll.
// A file still there after wait stays, with no error.
func removeSocketFileOnceGonePolling(dir, key string, wait, poll time.Duration) error {
	path := filepath.Join(dir, key)
	for deadline := time.Now().Add(wait); ; time.Sleep(poll) {
		if err := removeStaleSocket(dir, key); err != nil {
			return err
		}
		if _, err := os.Lstat(path); os.IsNotExist(err) || time.Now().After(deadline) {
			return nil
		}
	}
}

// removeStaleSocket removes the socket file of the `-L` key under dir, once the server that owned it is gone.
// It removes only a socket that nothing answers a connection on and whose file identity has not changed meanwhile,
// and no other file in dir.
// A missing path is no error.
// It is a no-op on Windows, where the multiplexer keeps no socket file.
func removeStaleSocket(dir, key string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	path := filepath.Join(dir, key)
	first, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("stat socket %s: %w", path, err)
	}
	if first.Mode()&os.ModeSocket == 0 {
		return nil
	}
	if conn, err := net.Dial("unix", path); err == nil {
		_ = conn.Close()
		return nil
	}
	second, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("restat socket %s: %w", path, err)
	}
	if !os.SameFile(first, second) {
		return nil
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove socket %s: %w", path, err)
	}
	return nil
}
