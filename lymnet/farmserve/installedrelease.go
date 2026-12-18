// installedrelease.go has an own-user server follow a release its machine installs by another way than the server.
// The server then restarts as that release's lym, and so offers it over its links.
// It also holds the wait both own-user and farm-user servers follow a release directory of their machine by.

package farmserve

import (
	"time"

	"github.com/Knatte18/lymnet/internal/watch"
	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/netlog"
)

const (
	// installedRecheckFirst is the first wait between two reads of the machine's release.
	installedRecheckFirst = 5 * time.Second
	// installedRecheckMax is the longest wait the reads back off to.
	installedRecheckMax = time.Minute
	// installedRecheckFloor separates a change of the release directory from the read after it.
	installedRecheckFloor = time.Second
)

// followInstalled takes the release the server's machine installed once it is another than the server runs.
// It reads the machine's release at a change of the release directory and on a timer.
// It returns once it took one or the server ends.
func (u *updater) followInstalled() {
	u.followRelease(u.releases.dirs().ReleaseDir(), func() bool {
		build, found := u.installedBuild()
		return found && u.takeInstalled(build)
	})
}

// followRelease calls take at its start, at each change of dir and on a timer whose wait doubles up to a minute.
// A change of dir sets the wait back to its first value.
// It returns once take reports true or the server ends.
func (u *updater) followRelease(dir string, take func() bool) {
	var watcher *watch.Watcher
	var events <-chan watch.Event
	defer func() {
		if watcher != nil {
			_ = watcher.Close()
		}
	}()
	wait := installedRecheckFirst
	for {
		// The directory may not exist before the machine's first release, so each pass tries to watch it.
		if watcher == nil {
			opened, err := watch.Watch(dir)
			if err != nil {
				netlog.Debug("farmserve: the release directory is not watched", "dir", dir, "err", err)
			} else {
				watcher, events = opened, opened.Events()
			}
		}
		if take() {
			return
		}
		select {
		case <-u.ctx.Done():
			return
		case <-u.opts.After(wait):
			wait = min(2*wait, installedRecheckMax)
		case _, open := <-events:
			if !open {
				events = nil
				continue
			}
			wait = installedRecheckFirst
			select {
			case <-u.ctx.Done():
				return
			case <-u.opts.After(installedRecheckFloor):
			}
		}
	}
}

// installedBuild returns the build of the verified release the machine's installed lym is of.
// It reports false while the server runs that build already, and while the machine holds no such release.
func (u *updater) installedBuild() (string, bool) {
	machine := u.opts.OwnUser.Release
	none := func(err error) (string, bool) {
		if err != nil {
			netlog.Debug("farmserve: the machine's release is not read", "err", err)
		}
		return "", false
	}
	trusted, linked, err := u.releases.trusted()
	if err != nil || !linked {
		return none(err)
	}
	signed, found, err := lymrelease.ReadRelease(machine.Dirs.ReleaseDir())
	if err != nil || !found {
		return none(err)
	}
	manifest, err := lymrelease.Verify(signed, trusted.PublicKey, lymrelease.ThisPlatform())
	if err != nil || manifest.LymSHA256 == u.opts.BuildID {
		return none(err)
	}
	installed, err := lymrelease.FileSHA256(machine.Lym)
	if err != nil || installed != manifest.LymSHA256 {
		return none(err)
	}
	return installed, true
}

// takeInstalled restarts the server as the machine's installed lym, of build, once its runs have ended.
// New grants wait meanwhile, as for a release a caller pushes.
// It reports false, and takes nothing, while another update is taken or the server drains.
func (u *updater) takeInstalled(build string) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.pending != nil || u.sched.draining() {
		return false
	}
	p := &incomingUpdate{build: build, installed: true, arrived: true, whole: make(chan struct{}), over: make(chan struct{})}
	close(p.whole)
	u.pending = p
	idle := u.sched.holdForUpdate("update: the farm restarts as lym build " + shortBuild(build) +
		", which its machine installed, once its active runs end; new runs wait for it")
	netlog.Info("farmserve: taking the release the machine installed", "build", build)
	u.goroutines.Go(func() { u.await(p, idle) })
	return true
}

// useInstalled is the step that puts an update in place for a lym the machine installed already.
func (u *updater) useInstalled(*incomingUpdate) (binary, refusal string, retryAt time.Time) {
	return u.opts.OwnUser.Release.Lym, "", time.Time{}
}
