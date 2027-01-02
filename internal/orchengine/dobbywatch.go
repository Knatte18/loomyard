// dobbywatch.go is the orch watcher's check of the dobby of its worktree.
// A dobby gone at two reads in a row is started again once,
// and the orch is told once what came of it.

package orchengine

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
)

// dobbyGoneReads is how many reads in a row must find the dobby not live before the check acts.
// A dobby re-exec'd onto a new binary leaves its lock free for a moment;
// one read alone would start a second dobby then.
const dobbyGoneReads = 2

// DobbyWatch is how the dobby check reads whether the dobby of the watcher's worktree runs, starts it and tells the orch.
type DobbyWatch struct {
	// Worktree names the dobby's worktree in the lines the orch is told.
	Worktree string
	// LogPath is the dobby's log, which the lines name as where the cause of its end stands.
	LogPath string
	// Every is the time between two reads;
	// below a second it is floored to one.
	Every time.Duration
	// Live reports whether the dobby runs, or is down on purpose and so is not to be started.
	Live func() (bool, error)
	// Start brings the dobby up.
	// It reports whether there was nothing to start, the dobby being live already or down on purpose.
	// It returns why the dobby did not come up, nil once it did.
	Start func() (nothingToStart bool, err error)
	// Post sends one line to the orch.
	Post func(line string) error
	// Hold is locked over each read and the start and posts that follow it, and free while the check waits.
	// Whoever locks it therefore acts between two such steps, never during one.
	Hold sync.Locker
	// After returns a channel that delivers once d has passed;
	// nil takes time.After.
	After func(d time.Duration) <-chan time.Time
}

// WatchDobby reads whether the dobby runs every DobbyWatch.Every until ctx is done, the first read one interval in.
// It exists so a dobby that died, as at an OOM kill, never leaves the runs it drives unattended for long.
// A dobby that reads not live at two reads in a row is started through Start, once per absence,
// and the orch is told once of that start or of the error that kept the dobby down.
// A start with nothing to start ends the absence, and the orch is told nothing.
// Nothing carries over to a new process:
// it begins a new absence, may start the dobby once more, and holds no line the old one had not posted.
// A dobby still not live at two more reads after a start that succeeded is gone again:
// the orch is told once more, naming the dobby's log, and the dobby is not started again until it has read live.
// A failed read is only logged.
// A line that does not post is sent again after the next read, ahead of any line owed after it.
func WatchDobby(ctx context.Context, watch DobbyWatch) {
	after := watch.After
	if after == nil {
		after = time.After
	}
	every := max(watch.Every, time.Second)
	check := &dobbyCheck{watch: watch}
	for {
		select {
		case <-ctx.Done():
			return
		case <-after(every):
		}
		// A wait that ended beside ctx reads no more.
		if ctx.Err() != nil {
			return
		}
		watch.Hold.Lock()
		check.read()
		check.postOwed()
		watch.Hold.Unlock()
	}
}

// dobbyCheck is what the dobby check remembers between its reads, in memory only.
type dobbyCheck struct {
	watch DobbyWatch
	// goneReads counts the reads in a row that found the dobby not live since the check last acted.
	goneReads int
	// started reports whether the check's start ran in the current absence, and startOK whether it succeeded.
	started, startOK bool
	// goneAgainTold reports whether the line that the dobby is gone again was owed in the current absence.
	goneAgainTold bool
	// owed holds the lines for the orch not yet posted, oldest first.
	owed []string
	// readFailures and postFailures are the failure episodes of the reads and the posts.
	readFailures, postFailures logger.Episode
}

// read reads whether the dobby runs and acts on an absence that reached two reads in a row.
// A dobby that reads live ends the absence.
func (c *dobbyCheck) read() {
	live, err := c.watch.Live()
	if err != nil {
		c.readFailures.Fail("orch: whether the dobby runs does not read; the watcher starts nothing", "worktree", c.watch.Worktree, "error", err)
		return
	}
	c.readFailures.Recover("orch: whether the dobby runs reads again", "worktree", c.watch.Worktree)
	if live {
		if c.started {
			logger.Info("orch: the dobby runs again", "worktree", c.watch.Worktree)
		}
		c.goneReads, c.started, c.startOK, c.goneAgainTold = 0, false, false, false
		return
	}
	c.goneReads++
	if c.goneReads < dobbyGoneReads {
		return
	}
	c.goneReads = 0
	switch {
	case !c.started:
		logger.Warn("orch: the dobby is not running; the watcher starts it", "worktree", c.watch.Worktree)
		nothingToStart, err := c.watch.Start()
		if nothingToStart {
			logger.Info("orch: the start found nothing to start", "worktree", c.watch.Worktree, "error", err)
			return
		}
		c.started = true
		if err != nil {
			c.owed = append(c.owed, fmt.Sprintf("the dobby of %s is not running, and the orch watcher could not start it: %v; way forward: fix the cause it names, then run lym beam start", c.watch.Worktree, err))
			return
		}
		c.startOK = true
		c.owed = append(c.owed, fmt.Sprintf("the dobby of %s was not running, so the orch watcher started it again; its log, %s, names why the one before it ended where lym could read it", c.watch.Worktree, c.watch.LogPath))
	case c.startOK && !c.goneAgainTold:
		c.goneAgainTold = true
		logger.Warn("orch: the dobby the watcher started is gone again; the watcher starts it no more", "worktree", c.watch.Worktree)
		c.owed = append(c.owed, fmt.Sprintf("the dobby of %s is gone again since the orch watcher started it, and the watcher starts it no more; way forward: read why it ended in %s, fix that, then run lym beam start", c.watch.Worktree, c.watch.LogPath))
	}
}

// postOwed posts the owed lines in order and stops at the first that does not post, which stays owed for the next read.
func (c *dobbyCheck) postOwed() {
	for len(c.owed) > 0 {
		if err := c.watch.Post(c.owed[0]); err != nil {
			c.postFailures.Fail("orch: a line about the dobby did not reach the orch; the next read sends it again", "worktree", c.watch.Worktree, "error", err)
			return
		}
		c.postFailures.Recover("orch: the lines about the dobby reach the orch again", "worktree", c.watch.Worktree)
		c.owed = c.owed[1:]
	}
}
