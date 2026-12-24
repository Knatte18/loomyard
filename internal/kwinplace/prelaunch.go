// prelaunch.go decides from a desktop session's facts whether a window is placed, and opens it.

package kwinplace

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/termwindow"
)

// The environment variables and values a placeable session has.
const (
	kdeVersionEnv      = "KDE_SESSION_VERSION"
	kdeVersion         = "6"
	currentDesktopEnv  = "XDG_CURRENT_DESKTOP"
	kdeDesktopName     = "KDE"
	sessionTypeEnv     = "XDG_SESSION_TYPE"
	waylandSessionType = "wayland"
)

// The programs that reach KWin, its journal and the screen setup, all on PATH.
const (
	qdbusProgram      = "qdbus6"
	journalctlProgram = "journalctl"
	kscreenProgram    = "kscreen-doctor"
)

// Session is the facts of a process's desktop session that decide whether a window opened from it is placed.
type Session struct {
	// Getenv returns the value of an environment variable of the session, "" when it is unset.
	Getenv func(string) string
	// LookPath returns the path of a program on the session's PATH, or why it is not there.
	LookPath func(string) (string, error)
}

// ThisSession returns the session of the calling process: its environment and its PATH.
func ThisSession() Session {
	return Session{Getenv: os.Getenv, LookPath: exec.LookPath}
}

// PreLaunch returns nil when the session can place a window, and an error otherwise.
// konsole reports whether the launcher opens a Konsole window.
func (s Session) PreLaunch(konsole bool) error {
	if got := s.Getenv(kdeVersionEnv); got != kdeVersion {
		return fmt.Errorf("%s is %q, not %q", kdeVersionEnv, got, kdeVersion)
	}
	if got := s.Getenv(currentDesktopEnv); !slices.Contains(strings.Split(got, ":"), kdeDesktopName) {
		return fmt.Errorf("%s is %q and does not name %s", currentDesktopEnv, got, kdeDesktopName)
	}
	if got := s.Getenv(sessionTypeEnv); got != waylandSessionType {
		return fmt.Errorf("%s is %q, not %q", sessionTypeEnv, got, waylandSessionType)
	}
	if !konsole {
		return errors.New("the terminal launcher is not Konsole")
	}
	for _, program := range []string{qdbusProgram, journalctlProgram, kscreenProgram} {
		if _, err := s.LookPath(program); err != nil {
			return fmt.Errorf("%s is not on PATH: %w", program, err)
		}
	}
	return nil
}

// OpenedWindow is a terminal window that was opened from a session.
type OpenedWindow struct {
	// PID is the window's process id.
	PID int
	// Placed reports whether the window is to be placed.
	Placed bool
	// Armed is the plugin name of the script that puts the window on its desktop, "" for none.
	Armed string
}

// OpenWindow opens a terminal window on dir through launcher, from the session.
// A window is placed when the session can place one. Otherwise the reason is logged once,
// and the window opens unplaced.
// For a placed window, arm is called before the launch: it returns the plugin name of the script that puts
// the window on its desktop, "" for none, and that name is kept in Armed.
// When the launch fails, the script armed for the window is unloaded.
func (s Session) OpenWindow(launcher termwindow.Launcher, dir, title, lymPath string, arm func() string) (OpenedWindow, error) {
	skipped := s.PreLaunch(launcher.IsKonsole())
	if skipped != nil {
		logger.Info("kwinplace: window placement skipped", "dir", dir, "reason", skipped)
	}
	opened := OpenedWindow{Placed: skipped == nil}
	if opened.Placed {
		opened.Armed = arm()
	}
	pid, err := launcher.Open(dir, title, lymPath, opened.Placed)
	if err != nil && opened.Armed != "" {
		disarmUnlaunched(opened.Armed)
	}
	opened.PID = pid
	return opened, err
}

// disarmUnlaunched unloads the script armed for a window whose launch failed, logging a failure.
func disarmUnlaunched(plugin string) {
	runner, err := NewRunner()
	if err == nil {
		err = runner.Disarm(context.Background(), plugin)
	}
	// A script armed for a window that did not launch is still loaded by design, so that alone is no failure.
	if err != nil && err != ErrScriptMissedWindow {
		logger.Warn("kwinplace: the script armed for a window that did not launch was not unloaded", "plugin", plugin, "error", err)
	}
}
