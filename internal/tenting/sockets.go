// sockets.go checks from inside tenter which unix sockets a start can connect to and which directories it can bind in.
// A POSIX shell cannot open a unix socket, so the probe inside runs as a hidden lym verb.

package tenting

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// SocketProbeCommand and SocketProbeVerb name the hidden lym verb that probes socket reach, `lym reed tent-socket-probe`.
const (
	SocketProbeCommand = "reed"
	SocketProbeVerb    = "tent-socket-probe"
)

// SocketProbeConnectFlag and SocketProbeBindFlag are the probe verb's flags.
// Each takes one path and is given once per path: a socket to connect to, or a directory to bind a socket in.
const (
	SocketProbeConnectFlag = "connect"
	SocketProbeBindFlag    = "bind"
)

// The words that open each line of the probe verb's report, before the path it names.
const (
	connectedWord = "connect"
	boundWord     = "bind"
)

// canaryPrefix opens the name of a canary socket, which a socket check listens on for the check's length.
const canaryPrefix = "lym-canary-"

// boundPrefix opens the name of the socket the probe binds in a directory.
// It hides the socket from a plain listing for the moment it exists.
const boundPrefix = ".tenter-bind-"

// probeDialTimeout bounds each connect the probe makes.
const probeDialTimeout = 2 * time.Second

// SocketProbe is what a socket check asks of a start.
type SocketProbe struct {
	// Canaries are the directories the check makes a listening canary socket in, outside the tent, for its length.
	// A missing one is created with mode 0700, as tmux creates its socket directory.
	Canaries []string
	// Listed are the directories whose sockets present at the check are probed for a connect.
	Listed []string
	// Connect are further socket paths probed for a connect.
	Connect []string
	// Bind are the directories probed for binding a socket; a missing one is not probed.
	Bind []string
}

// CheckSockets starts tenter under c once from dir, running the socket probe verb of the lym binary at lym inside it.
// It answers each path the started program reaches: a canary's directory when it connects to that canary.
// It also answers each other socket it connects to, and each directory it binds a socket in.
// The paths come once each, connects first, in the order the probe gives them.
// Before the start it makes a listening canary socket in each of the probe's canary directories.
// It lists the sockets present in each listed directory, and closes and removes the canaries once the check ends.
// A canary that cannot be made, or a listed directory that cannot be read, is an error;
// a listed directory that does not exist lists none.
// A start tenter refuses, or whose verb exits non-zero, is an error that matches ErrRefused and holds tenter's output.
// A start its time limit ends is an error that matches ErrCheckTimedOut.
// A tenter that cannot be started at all is an error that does not match ErrRefused.
// The zero Confinement runs the verb outside tenter.
func (c Confinement) CheckSockets(lym, dir string, probe SocketProbe) ([]string, error) {
	canaries := map[string]string{}
	for _, canaryDir := range probe.Canaries {
		if _, made := canaries[canaryDir]; made {
			continue
		}
		path, closeCanary, err := listenCanary(canaryDir)
		if err != nil {
			return nil, err
		}
		defer closeCanary()
		canaries[canaryDir] = path
	}
	var connect []string
	for _, canaryDir := range probe.Canaries {
		connect = append(connect, canaries[canaryDir])
	}
	for _, listedDir := range probe.Listed {
		sockets, err := listSockets(listedDir)
		if err != nil {
			return nil, err
		}
		connect = append(connect, sockets...)
	}
	connect = append(connect, probe.Connect...)
	args := []string{SocketProbeCommand, SocketProbeVerb}
	for _, path := range uniquePaths(connect) {
		args = append(args, "--"+SocketProbeConnectFlag, path)
	}
	for _, path := range uniquePaths(probe.Bind) {
		args = append(args, "--"+SocketProbeBindFlag, path)
	}
	_, stdout, err := c.runCheck(dir, lym, args)
	if err != nil {
		return nil, err
	}
	canaryDirs := map[string]string{}
	for canaryDir, path := range canaries {
		canaryDirs[path] = canaryDir
	}
	var reached []string
	for line := range strings.Lines(stdout) {
		word, path, _ := strings.Cut(strings.TrimSuffix(line, "\n"), " ")
		switch word {
		case connectedWord:
			if canaryDir, isCanary := canaryDirs[path]; isCanary {
				path = canaryDir
			}
		case boundWord:
		default:
			continue
		}
		reached = append(reached, path)
	}
	return uniquePaths(reached), nil
}

// listenCanary makes a listening canary socket in dir, creating a missing dir with mode 0700.
// It answers the canary's path and the function that closes and removes it.
func listenCanary(dir string) (string, func(), error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", nil, fmt.Errorf("tenting: create %s for a canary socket: %w", dir, err)
	}
	path := filepath.Join(dir, canaryPrefix+strings.ToLower(rand.Text()[:8]))
	listener, err := net.Listen("unix", path)
	if err != nil {
		return "", nil, fmt.Errorf("tenting: listen on the canary socket %s: %w", path, err)
	}
	return path, func() { _ = listener.Close() }, nil
}

// listSockets answers the path of each socket in dir; a dir that does not exist holds none.
func listSockets(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("tenting: list the sockets in %s: %w", dir, err)
	}
	var sockets []string
	for _, entry := range entries {
		if entry.Type()&fs.ModeSocket != 0 {
			sockets = append(sockets, filepath.Join(dir, entry.Name()))
		}
	}
	return sockets, nil
}

// uniquePaths answers paths with each repeat after its first dropped, in order.
func uniquePaths(paths []string) []string {
	seen := map[string]bool{}
	var unique []string
	for _, path := range paths {
		if !seen[path] {
			seen[path] = true
			unique = append(unique, path)
		}
	}
	return unique
}

// SocketProbeReport connects to each socket of connect and binds a socket in each directory of bind.
// It answers the report the probe verb prints: one line for each that succeeded, in the order given.
// A line holds the connect or bind word, a space and the path.
// A socket it binds is closed and removed at once, so the probe leaves nothing in a directory.
// A bind that fails because the directory is closed, read-only or missing reaches nothing and is skipped.
// Any other bind failure, such as a path too long for a unix socket, is an error naming the directory.
// Such a failure shows nothing of whether the directory could be bound in.
func SocketProbeReport(connect, bind []string) (string, error) {
	var report strings.Builder
	for _, path := range connect {
		conn, err := net.DialTimeout("unix", path, probeDialTimeout)
		if err != nil {
			continue
		}
		_ = conn.Close()
		fmt.Fprintf(&report, "%s %s\n", connectedWord, path)
	}
	for _, dir := range bind {
		// Each check runs in its own PID namespace, so a random name keeps two checks' sockets apart.
		listener, err := net.Listen("unix", filepath.Join(dir, boundPrefix+strings.ToLower(rand.Text()[:8])))
		if isClosedDirectory(err) {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("tenting: bind a socket in %s: %w", dir, err)
		}
		_ = listener.Close()
		fmt.Fprintf(&report, "%s %s\n", boundWord, dir)
	}
	return report.String(), nil
}

// isClosedDirectory reports whether err, a failed bind, says the directory is closed, read-only or missing.
func isClosedDirectory(err error) bool {
	return errors.Is(err, fs.ErrPermission) || errors.Is(err, syscall.EROFS) ||
		errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}
