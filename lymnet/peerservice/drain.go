// drain.go ends discovery for a restart as another build: it notices that build, takes no new run and waits out the rest.

package peerservice

import (
	"errors"
	"os"
	"sync"

	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/netlog"
)

// ErrInstalled reports that discovery ended since another lym is installed, so its program restarts as that lym.
var ErrInstalled = errors.New("peerservice: another lym is installed")

// installedChannel returns the channel that takes a signal once another lym is installed, made at first use.
func (d *Discovery) installedChannel() chan struct{} {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.installed == nil {
		d.installed = make(chan struct{}, 1)
	}
	return d.installed
}

// signalInstalled says that another lym is installed.
func (d *Discovery) signalInstalled() {
	select {
	case d.installedChannel() <- struct{}{}:
	default:
	}
}

// checkBuild says that another lym is installed when the installed one is of another build than the program that runs.
// It hashes the file only when it changed since the last check.
func (l *loop) checkBuild() {
	d := l.discovery
	if d.Build == "" || d.Release.Lym == "" {
		return
	}
	file, err := os.Stat(d.Release.Lym)
	if err != nil {
		netlog.Debug("peerservice: the installed lym is not read", "path", d.Release.Lym, "err", err)
		return
	}
	if seen := l.lymSeen; seen != nil && os.SameFile(seen, file) && seen.ModTime().Equal(file.ModTime()) && seen.Size() == file.Size() {
		return
	}
	build, err := lymrelease.FileSHA256(d.Release.Lym)
	if err != nil {
		netlog.Debug("peerservice: the installed lym is not read", "path", d.Release.Lym, "err", err)
		return
	}
	l.lymSeen = file
	if build != d.Build {
		d.signalInstalled()
	}
}

// drain opens no more farm connections, and returns once no run that one of them carries is active, or the loop ended.
// This machine's farm server grants no run, and its hubs' listeners start none, until resume is called.
func (l *loop) drain() (resume func()) {
	d := l.discovery
	netlog.Info("peerservice: another lym is installed; waiting for the active runs before the restart")
	var mu sync.Mutex
	var resumes []func()
	keep := func(held func()) {
		mu.Lock()
		defer mu.Unlock()
		resumes = append(resumes, held)
	}
	var waits sync.WaitGroup
	if d.HoldFarmRuns != nil {
		waits.Go(func() {
			held, err := d.HoldFarmRuns(l.ctx)
			if err != nil {
				if l.ctx.Err() == nil {
					netlog.Warn("peerservice: the farm server's runs are not waited for before the restart", "err", err)
				}
				return
			}
			keep(held)
		})
	}
	for _, hub := range d.farmHubs() {
		if hub.HoldRuns != nil {
			waits.Go(func() { l.holdSentRuns(hub, keep) })
		}
	}
	waits.Wait()
	return func() {
		for _, held := range resumes {
			held()
		}
	}
}

// holdSentRuns holds hub's runs, hands the hold's resume to keep and then ends the hub's farm connections.
// It returns once the hub has no run on a peer, or the loop ended.
func (l *loop) holdSentRuns(hub Hub, keep func(resume func())) {
	d := l.discovery
	resume, err := hub.HoldRuns(l.ctx)
	switch {
	case err == nil:
		keep(resume)
	case l.ctx.Err() != nil:
		return
	default:
		d.warnOnce("hub-runs "+hub.Origin+" "+hub.Name, "peerservice: a hub's runs are not held, so none is waited for", err)
	}
	d.endFarmsWhere(func(key farmKey, _ *farmConnection) bool {
		return !key.serves && key.origin == hub.Origin && key.hub == hub.Name
	})
}
