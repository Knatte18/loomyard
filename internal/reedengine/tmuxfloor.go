// tmuxfloor.go checks tmux's version floor once per resolved tmux path, before reed spawns tmux.
// It also records whether that tmux has the allow-set-title pane option.

package reedengine

import (
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"sync"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/toolfloor"
)

// tmuxFloorAnswer is what one tmux path's version probe decided.
type tmuxFloorAnswer struct {
	// floorErr is nil, or the *toolfloor.FloorError for a tmux below the floor.
	floorErr error
	// lacksAllowSetTitle reports whether the version line parsed as a release older than the allow-set-title pane option.
	lacksAllowSetTitle bool
}

// tmuxFloorCache holds the process's probe answer for each resolved tmux path.
// The zero value is ready to use.
type tmuxFloorCache struct {
	mu      sync.Mutex
	answers map[string]tmuxFloorAnswer
}

// check returns the floor answer for tmuxPath, nil or the *toolfloor.FloorError.
func (c *tmuxFloorCache) check(tmuxPath string, probe func(tmuxPath string) (string, error)) error {
	answer, err := c.answer(tmuxPath, probe)
	if err != nil {
		return err
	}
	return answer.floorErr
}

// answer returns the floor answer for tmuxPath, running probe on tmuxPath only until an answer is cached.
// Answers are cached per path as exec.LookPath resolves it, or per tmuxPath itself when it does not resolve.
// A failed probe is not cached, so the next call probes again.
// An unparseable version line is admitted and is not treated as lacking allow-set-title;
// it is logged once with Warn.
// A parsed release without allow-set-title is logged once at Info.
func (c *tmuxFloorCache) answer(tmuxPath string, probe func(tmuxPath string) (string, error)) (tmuxFloorAnswer, error) {
	key := tmuxPath
	if resolved, err := exec.LookPath(tmuxPath); err == nil {
		key = resolved
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if answer, ok := c.answers[key]; ok {
		return answer, nil
	}
	line, err := probe(tmuxPath)
	if err != nil {
		return tmuxFloorAnswer{}, fmt.Errorf("check tmux version: %w", err)
	}
	parsed, floorErr := toolfloor.CheckTmux(line)
	if !parsed {
		logger.Warn("reed: tmux version line not recognised, admitting it", "line", line)
	}
	answer := tmuxFloorAnswer{floorErr: floorErr}
	if parsed, has := toolfloor.TmuxHasAllowSetTitle(line); parsed && !has {
		answer.lacksAllowSetTitle = true
		logger.Info("reed: tmux has no allow-set-title pane option, so strand launches skip it and the agent may overwrite pane titles", "line", line, "since", toolfloor.TmuxAllowSetTitle)
	}
	if c.answers == nil {
		c.answers = map[string]tmuxFloorAnswer{}
	}
	c.answers[key] = answer
	return answer, nil
}

// tmuxFloors is the process's tmux floor answers.
var tmuxFloors tmuxFloorCache

// tmuxVersionProbe reports tmux's version line.
var tmuxVersionProbe = probeTmuxVersion

// probeTmuxVersion runs `<tmuxPath> -V` and returns its trimmed stdout.
func probeTmuxVersion(tmuxPath string) (string, error) {
	logger.Info("reed: spawn tmux version probe", "tmux", tmuxPath)
	out, err := exec.Command(tmuxPath, "-V").Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// CheckTmuxFloor checks that the tmux at tmuxPath is at or above lym's floor.
// It returns a *toolfloor.FloorError for a tmux below the floor.
// The answer is cached per resolved path for the life of the process;
// a tmux that could not be run is not cached.
// It admits without probing on Windows, whose psmux has its own version shape and its own floor.
func CheckTmuxFloor(tmuxPath string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	return tmuxFloors.check(tmuxPath, tmuxVersionProbe)
}

// checkFloor checks the floor for this command's tmux binary before a spawn.
// A command with an execHook never reads or fills the process cache.
// It admits when floorLine is empty.
// Otherwise it returns the refusal toolfloor.CheckTmux gives floorLine, and it admits an unparseable line.
func (p TmuxCmd) checkFloor() error {
	if runtime.GOOS == "windows" {
		return nil
	}
	if p.execHook != nil {
		if p.floorLine == "" {
			return nil
		}
		_, err := toolfloor.CheckTmux(p.floorLine)
		return err
	}
	return CheckTmuxFloor(p.tmuxPath)
}

// lacksAllowSetTitle reports whether this command's tmux is known to predate the allow-set-title pane option.
// A version that did not parse, a probe that could not run, and Windows answer false.
func (p TmuxCmd) lacksAllowSetTitle() bool {
	if runtime.GOOS == "windows" {
		return false
	}
	if p.execHook != nil {
		parsed, has := toolfloor.TmuxHasAllowSetTitle(p.floorLine)
		return parsed && !has
	}
	answer, err := tmuxFloors.answer(p.tmuxPath, tmuxVersionProbe)
	return err == nil && answer.lacksAllowSetTitle
}
