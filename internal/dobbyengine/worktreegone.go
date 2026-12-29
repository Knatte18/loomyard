// worktreegone.go is the end of a beam dobby whose worktree is gone.
// It reads that, and ends the agents in the worktree's session and the describers of the beams the dobby drives.

package dobbyengine

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// worktreeGone reports whether this is a beam dobby whose worktree's git link no longer exists.
// A teardown of the beam removes that link with its worktree.
// The worktree's root is no mark, because every state write recreates the record's directory;
// the dobby's own writes never recreate the git link.
// The prime's dobby never reads as gone.
func (d *daemon) worktreeGone() bool {
	return d.geom.Slug != "" && worktreeRootGone(d.geom.WorktreeRoot)
}

// worktreeRootGone reports whether the git link of the worktree at root no longer exists.
func worktreeRootGone(root string) bool {
	_, err := os.Stat(filepath.Join(root, ".git"))
	return errors.Is(err, fs.ErrNotExist)
}

// recallDrivenDescribers remembers each running describer agent of a driven beam that only the state record knows.
// It does nothing for the prime's dobby, and passes over a record or a beam that does not read.
func (d *daemon) recallDrivenDescribers() {
	if d.geom.Slug == "" || d.deps.DrivenDescribe == nil {
		return
	}
	record, _, err := ReadState(d.geom.StatePath)
	if err != nil {
		return
	}
	for slug, driven := range record.DrivenDescribes {
		describe := driven.Describe
		// A line is owed only once the agent was told to stop.
		if describe == nil || describe.OwedLine != "" {
			continue
		}
		if _, known := d.drivenDescribers[describe.StrandGUID]; known {
			continue
		}
		seams, err := d.deps.DrivenDescribe(slug)
		if err != nil {
			continue
		}
		d.rememberDrivenDescriber(slug, describe.StrandGUID, seams.Describe.Shuttle)
	}
}

// exitWorktreeGone writes the reason a beam dobby ends to the prime's dobby log.
// It stops the describer agent of each driven beam, which runs in that beam's session.
// It also ends the session of the gone worktree, and with it every agent that still runs there.
// It touches nothing at the removed worktree's path.
func (d *daemon) exitWorktreeGone() {
	logPrime := func(text string) {
		if d.deps.Log != nil {
			d.deps.Log(d.geom.PrimeLogPath, d.deps.Now().UTC().Format(time.RFC3339)+" "+text, false)
		}
	}
	logPrime(fmt.Sprintf("stop: the worktree of beam %s is gone", d.geom.Slug))
	bySlug := func(a, b string) int {
		return cmp.Or(cmp.Compare(d.drivenDescribers[a].slug, d.drivenDescribers[b].slug), cmp.Compare(a, b))
	}
	for _, guid := range slices.SortedFunc(maps.Keys(d.drivenDescribers), bySlug) {
		agent := d.drivenDescribers[guid]
		if err := agent.shuttle.StopStrand(guid); err != nil {
			logPrime(fmt.Sprintf("the describer agent %s of driven beam %s was not stopped: %v; way forward: run `lym reed remove %s` in the worktree of beam %s", guid, agent.slug, err, guid, agent.slug))
			continue
		}
		logPrime(fmt.Sprintf("stopped the describer agent %s of driven beam %s", guid, agent.slug))
	}
	if d.deps.EndGoneSession == nil {
		return
	}
	ended, err := d.deps.EndGoneSession()
	switch {
	case err != nil:
		logPrime(fmt.Sprintf("the session of beam %s did not end: %v; way forward: lym fabric remove %s", d.geom.Slug, err, d.geom.Slug))
	case ended:
		logPrime(fmt.Sprintf("ended the session of beam %s, which its worktree's removal had left up", d.geom.Slug))
	}
}
