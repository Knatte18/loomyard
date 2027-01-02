// tempspace.go watches the free space of the filesystem that holds a call's temporary files.
// It tells a run that failed while that space was short from one that judged the code.

package gatecli

import (
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/logger"
)

const (
	// tempSpaceFloorMB is the free space in MB under which a run's temporary files are short of space.
	// It is what a farm on this machine needs free before it takes a run.
	tempSpaceFloorMB = 4096
	// tempSpaceShare bounds the floor to one part in this many of a filesystem, so a small one is not always short.
	tempSpaceShare = 3
	// tempSpaceInterval is the pause between two readings of the free space.
	tempSpaceInterval = time.Second
)

// tempSpace is one reading of a filesystem's space.
type tempSpace struct {
	freeMB, sizeMB int64
}

// floorMB returns the free space in MB under which s is short.
func (s tempSpace) floorMB() int64 {
	return min(tempSpaceFloorMB, s.sizeMB/tempSpaceShare)
}

// tempSpaceWatch reads the free space at a directory again and again and keeps the lowest reading.
// It is safe for concurrent use.
type tempSpaceWatch struct {
	dir  string
	read func(dir string) (tempSpace, error)
	// ended is closed when the watch stops.
	ended chan struct{}

	mu sync.Mutex
	// lowest is the reading with the least free space since the last take, and known is whether there is one.
	lowest tempSpace
	known  bool
}

// watchTempSpace starts a watch of the space at dir that reads it now and then once every interval, until stop.
func watchTempSpace(dir string, interval time.Duration, read func(dir string) (tempSpace, error)) *tempSpaceWatch {
	w := &tempSpaceWatch{dir: dir, read: read, ended: make(chan struct{})}
	w.sample()
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				w.sample()
			case <-w.ended:
				return
			}
		}
	}()
	return w
}

// stop ends the watch. Call it once.
func (w *tempSpaceWatch) stop() {
	close(w.ended)
}

// sample reads the space once and returns the reading; it reports false when the space cannot be read.
func (w *tempSpaceWatch) sample() (tempSpace, bool) {
	reading, err := w.read(w.dir)
	if err != nil {
		logger.Debug("gate test: could not read the free temporary space", "dir", w.dir, "cause", err)
		return tempSpace{}, false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.known || reading.freeMB < w.lowest.freeMB {
		w.lowest, w.known = reading, true
	}
	return reading, true
}

// takeLowest returns the reading with the least free space since the last take, the space as it is now included.
// It reports false when no reading succeeded.
func (w *tempSpaceWatch) takeLowest() (tempSpace, bool) {
	current, read := w.sample()
	w.mu.Lock()
	defer w.mu.Unlock()
	lowest, known := w.lowest, w.known
	w.lowest, w.known = current, read
	return lowest, known
}

// restartTempReadings drops the readings so far, so that a later shortage counts only from now on.
func (e *execution) restartTempReadings() {
	if e.tempSpace != nil {
		e.tempSpace.takeLowest()
	}
}

// tempShortage returns the reason of a run that failed on this machine while its temporary files were short of space.
// A run that passed on the farm and failed in a part that ran on this machine is such a run.
// It returns none for any other run, and for one that failed on package budgets alone.
// Call it once per run, since each call starts the next run's readings.
func (e *execution) tempShortage(result tierResult) []gateslot.Unjudged {
	if e.tempSpace == nil {
		return nil
	}
	lowest, known := e.tempSpace.takeLowest()
	onThisMachine := result.record.Host == "" || result.failedHere
	if !known || !onThisMachine || result.record.ExitCode == 0 || result.budgetOnly || lowest.freeMB >= lowest.floorMB() {
		return nil
	}
	return []gateslot.Unjudged{{
		Cause: gateslot.CauseTempSpace,
		Named: fmt.Sprintf("%d MB free of %d MB at %s, under %d MB", lowest.freeMB, lowest.sizeMB, e.tempSpace.dir, lowest.floorMB()),
	}}
}

// keepShortBuild keeps shortage as what the failed build step of run's tier failed during.
func (e *execution) keepShortBuild(run tierRun, shortage []gateslot.Unjudged) {
	defer e.shared.hold()()
	if e.shortBuilds == nil {
		e.shortBuilds = map[gateslot.BuildID][]gateslot.Unjudged{}
	}
	e.shortBuilds[e.cfg.BuildOf(run.tier).ID()] = shortage
}

// reportShortBlocked reports a tier that its failed build blocks, as reportBlocked does.
// It adds the shortage of temporary space the build failed during, after the build's own reason.
func (e *execution) reportShortBlocked(run tierRun) runEnd {
	end := e.reportBlocked(run)
	defer e.shared.hold()()
	end.unjudged = slices.Concat(end.unjudged, e.shortBuilds[e.cfg.BuildOf(run.tier).ID()])
	return end
}
