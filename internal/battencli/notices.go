// notices.go resolves where batten's notices about one run go: batten acts from the prime's location,
// but a notice takes the walk up the beam chain from the run's own pair, never from where batten runs.
// It also judges whether the run's batten-watched marker agrees with that destination.

package battencli

import (
	"bytes"
	"os"
	"path/filepath"
	"sync"

	"github.com/Knatte18/loomyard/internal/battenrecipe"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/orchcli"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/shedrun"
)

// notifyRunParent sends line, stamped with the run's autonomy, as creel mail.
// It goes to the orch above the run slug, signed as batten.
// The mail is tagged with slug as its run, so it may be dropped while unread when the run is torn down.
// It reports whether the mail was posted.
// The walk starts at the run's pair when it is present here.
// Otherwise it starts at the worktree the pair forks or forked from, if that worktree is present here.
// Failing that, it starts at the prime.
func notifyRunParent(prime *lymcwd.Location, slug, line string) (bool, error) {
	site, isPair, err := runNoticeSite(prime, slug)
	if err != nil {
		return false, err
	}
	if isPair {
		return orchcli.NotifyParentHalt(site, battenProgram, line)
	}
	return orchcli.NotifyRunFromHalt(site, slug, battenProgram, runNotifyTags(slug), line)
}

// notifyLandedRunParent sends line, stamped with the run's autonomy, as creel mail.
// It goes to the orch above the run slug, signed as batten.
// It serves a notice of work the landed run slug leaves the orch,
// so the mail names no run and stays unread for the orch after the run is torn down.
// It reports whether the mail was posted.
func notifyLandedRunParent(prime *lymcwd.Location, slug, line string) (bool, error) {
	site, isPair, err := runNoticeSite(prime, slug)
	if err != nil {
		return false, err
	}
	line = orchcli.WithRunAutonomy(site, slug, line)
	if isPair {
		return orchcli.NotifyParentLasting(site, battenProgram, line)
	}
	return orchcli.NotifyFrom(site, "", battenProgram, line)
}

// runNotifyTags returns the creel tags of batten's notice about the run slug.
// They mark the mail as the run's own, so that it may be dropped unread when the run is torn down.
func runNotifyTags(slug string) creelengine.PostTags {
	return creelengine.PostTags{Run: slug}
}

// runParentRecorded reports whether the orch a notice about the run slug goes to records an orch strand.
func runParentRecorded(prime *lymcwd.Location, slug string) (bool, error) {
	_, recorded, err := runParentStrand(prime, slug)
	return recorded, err
}

// runNoticeOrch returns the strand name of the orch a notice about the run slug goes to.
func runNoticeOrch(prime *lymcwd.Location, slug string) (string, error) {
	name, _, err := runParentStrand(prime, slug)
	return name, err
}

// runParentStrand returns the name of the strand that a notice about the run slug goes to.
// It also reports whether the state of that strand's orch records one.
func runParentStrand(prime *lymcwd.Location, slug string) (name string, recorded bool, err error) {
	site, isPair, err := runNoticeSite(prime, slug)
	if err != nil {
		return "", false, err
	}
	if isPair {
		return orchcli.ParentStrand(site)
	}
	return noticeStrand(prime, site)
}

// noticeStrand returns the name of the orch strand that a notice starting at the worktree from goes to.
// It also reports whether the state of that strand's orch records one.
func noticeStrand(prime, from *lymcwd.Location) (name string, recorded bool, err error) {
	destination, err := orchcli.NoticeDestination(from)
	if err != nil {
		return "", false, err
	}
	worktree := prime
	if destination.Worktree != "" {
		beam, found, err := presentWorktree(prime, destination.Worktree)
		if err != nil {
			return "", false, err
		}
		if found {
			worktree = beam
		}
	}
	return orchcli.OrchStrandOf(worktree)
}

// noticeReceiver returns a read of the strand name of the orch that receives a worktree's notices.
// The argument worktree names the hub worktree the notices start at.
// The read answers an empty name when the orch does not resolve.
// The name is resolved at the first call and kept.
func noticeReceiver(prime *lymcwd.Location, worktree string) func() string {
	return sync.OnceValue(func() string {
		from, err := lymcwd.NamedWorktree(prime.HubPath, worktree)
		if err == nil {
			var name string
			if name, _, err = noticeStrand(prime, from); err == nil {
				return name
			}
		}
		logger.Debug("battencli: the orch a notice goes to does not resolve; a pause an orch asked for is told", "worktree", worktree, "error", err)
		return ""
	})
}

// battenWatchedInStep reports whether the batten-watched marker of slug's run in its task worktree is in step.
// In step, it is held under the scheduling dobby's process while notices reach the drivers' parent, and absent otherwise.
// It reads as out of step when files alone cannot settle that destination.
func battenWatchedInStep(prime, taskLocation *lymcwd.Location, slug string) (bool, error) {
	watched, settled, err := orchcli.ParentOrchHeld(taskLocation)
	if err != nil || !settled {
		return false, err
	}
	existing, err := os.ReadFile(shedrun.BattenWatchedMarker(taskLocation, shedrun.SelfRunID))
	if os.IsNotExist(err) {
		return !watched, nil
	}
	if err != nil || !watched {
		return false, err
	}
	dobby, _, err := dobbyReading(prime, slug)
	if err != nil {
		return false, err
	}
	return bytes.Equal(existing, shedrun.BattenWatchedContent(battenWatchBy(dobby, prime, slug))), nil
}

// battenWatchBy returns the batten-watched marker of slug's run while the process watcher watches it.
func battenWatchBy(watcher proc.TreeRecord, prime *lymcwd.Location, slug string) shedrun.BattenWatch {
	return shedrun.BattenWatch{PID: watcher.PID, StartTime: watcher.StartTime, ScratchDir: BattenDir(prime, slug), Producer: battenrecipe.NameRunShed}
}

// runNoticeSite resolves the site a notice about the run slug starts from, under the prime's hub.
func runNoticeSite(prime *lymcwd.Location, slug string) (site *lymcwd.Location, isPair bool, err error) {
	return noticeSite(prime, slug,
		func() (*lymcwd.Location, bool, error) { return presentWorktree(prime, slug) },
		func(slug string) (string, error) { return hubgeom.ParentOf(prime, slug) })
}

// noticeSite picks the worktree a walk for the run slug starts at.
// It is the run's pair when pair finds it present here.
// Otherwise it is the worktree parentOf names, when that worktree is present here.
// If neither applies, it is the prime.
// isPair reports that the site is the run's own pair, whose walk starts at its recorded parent.
func noticeSite(prime *lymcwd.Location, slug string, pair func() (*lymcwd.Location, bool, error), parentOf func(slug string) (string, error)) (site *lymcwd.Location, isPair bool, err error) {
	location, found, err := pair()
	if err != nil {
		return nil, false, err
	}
	if found {
		return location, true, nil
	}
	parent, err := parentOf(slug)
	if err != nil {
		return nil, false, err
	}
	if parent == "" {
		return prime, false, nil
	}
	location, found, err = presentWorktree(prime, parent)
	if err != nil {
		return nil, false, err
	}
	if !found {
		return prime, false, nil
	}
	return location, false, nil
}

// presentWorktree resolves the hub worktree named worktree, and reports false when it is not present here.
func presentWorktree(prime *lymcwd.Location, worktree string) (*lymcwd.Location, bool, error) {
	root := fabricengine.WorktreePath(prime, worktree)
	if _, err := os.Stat(filepath.Join(root, ".git")); err != nil {
		if os.IsNotExist(err) {
			return nil, false, nil
		}
		return nil, false, err
	}
	location, err := lymcwd.ResolveWorktree(root)
	if err != nil {
		return nil, false, err
	}
	return location, true, nil
}
