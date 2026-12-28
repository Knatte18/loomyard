// role.go lets a copy of a test binary serve a helper role in place of its tests.

package farmstart

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"sync"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/netlog"
	"github.com/Knatte18/lymnet/spawn"
)

// RoleEnv is the variable that selects a helper role of a test binary by name.
const RoleEnv = "LYMNET_TEST_ROLE"

const (
	// farmRole is the role that serves the farm modes.
	farmRole = "farm"

	// usageExit is the exit code of a role no mode served and of a role name that is not known.
	usageExit = 2

	// logLevelEnv is the variable that names the level of a role's log lines.
	logLevelEnv = "LYM_LOG_LEVEL"
)

// helperRoles are the roles past the farm role that the platform serves, by name, each run over the binary's arguments.
var helperRoles = map[string]func(args []string) int{}

// ServeRole serves the helper role the process was started in and ends the process with the role's exit code.
// A process started in no role returns, so a TestMain calls it first and then runs its tests.
// farm runs the farm mode the binary's arguments name, and reports whether they named one.
// Arguments whose first word is a farm mode select the farm role on their own, also in an environment of `PATH` alone.
// RoleEnv selects a role by name: "farm", or on Linux "sshd-init" or "sshd-connect" of the sshd container.
// A farm role no mode served and an unknown name end the process with exit 2, so neither runs the tests.
// A role's log lines go to standard error, at the level `LYM_LOG_LEVEL` names and warnings and up without one.
// The role itself may send its later lines elsewhere or lower that level.
func ServeRole(farm func(args []string) (code int, served bool)) {
	args := os.Args[1:]
	role := os.Getenv(RoleEnv)
	if role == "" && len(args) > 0 && isFarmModeWord(args[0]) {
		role = farmRole
	}
	if role == "" {
		return
	}
	handOverLogs()
	if serve, known := helperRoles[role]; known {
		os.Exit(serve(args))
	}
	if role != farmRole {
		fmt.Fprintf(os.Stderr, "farmstart: unknown %s role %q; way forward: set it to %q or unset it\n", RoleEnv, role, farmRole)
		os.Exit(usageExit)
	}
	code, served := farm(args)
	if !served {
		fmt.Fprintf(os.Stderr, "farmstart: no farm mode served the arguments %q\n", args)
		os.Exit(usageExit)
	}
	os.Exit(code)
}

// isFarmModeWord reports whether word opens the command line of a farm mode.
func isFarmModeWord(word string) bool {
	switch word {
	case farmwire.FarmCommand, farmwire.ServeMode, farmwire.ProbeMode:
		return true
	}
	return false
}

// handOverLogs sends the module's log lines and its process lines to a text handler on standard error.
func handOverLogs() {
	level := &slog.LevelVar{}
	level.Set(slog.LevelWarn)
	switch strings.ToLower(strings.TrimSpace(os.Getenv(logLevelEnv))) {
	case "debug":
		level.Set(slog.LevelDebug)
	case "info":
		level.Set(slog.LevelInfo)
	}
	showInfo := func() { level.Set(min(level.Level(), slog.LevelInfo)) }
	output := &swappableWriter{writer: os.Stderr}
	log := slog.New(slog.NewTextHandler(output, &slog.HandlerOptions{Level: level}))
	netlog.Set(netlog.Sink{Debug: log.Debug, Info: log.Info, Warn: log.Warn, SetOutput: output.set, ShowInfo: showInfo})
	spawn.SetLog(log.Info)
	spawn.SetQuietLog(log.Debug)
}

// swappableWriter writes to a writer that can be replaced while others write.
type swappableWriter struct {
	mu     sync.Mutex
	writer io.Writer
}

// Write implements io.Writer.
func (w *swappableWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.writer.Write(p)
}

// set sends every later write to writer.
func (w *swappableWriter) set(writer io.Writer) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.writer = writer
}
