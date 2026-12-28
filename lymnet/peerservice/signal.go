// signal.go tells the running peer service, from any process of the user, what it would otherwise find on a timer:
// that the host holds a new letter for a peer, or that the hubs are to be read anew and their farm listeners connected.

package peerservice

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/Knatte18/lymnet/filewatch"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/netlog"
	"github.com/Knatte18/lymnet/peerengine"
)

// signalMode is the mode of a signal file, which the operator's user alone writes.
const signalMode = 0o600

// SignalMail has the peer service that runs with dirs look for the host's letters at once on every open link.
// The host must hold the letter before the call.
// On a machine with no peers directory, where no peer service has run, it does nothing.
func SignalMail(dirs peerengine.Dirs) error {
	return writeSignal(dirs, netdirs.PeerMailSignalName)
}

// SignalFarmListener has the peer service that runs with dirs read this machine's hubs anew.
// It then tries each farm connection they lack at once, whatever wait earlier tries left.
// The hub's listener must take connections before the call.
// On a machine with no peers directory, where no peer service has run, it does nothing.
func SignalFarmListener(dirs peerengine.Dirs) error {
	return writeSignal(dirs, netdirs.PeerFarmSignalName)
}

// writeSignal writes the signal file called name in the peers directory of dirs, and does nothing without that directory.
func writeSignal(dirs peerengine.Dirs, name string) error {
	signal, err := os.OpenFile(filepath.Join(dirs.State, netdirs.PeersDirName, name), os.O_CREATE|os.O_WRONLY, signalMode)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("peerservice: open the signal %s: %w", name, err)
	}
	_, err = signal.WriteString("\n")
	if err := errors.Join(err, signal.Close()); err != nil {
		return fmt.Errorf("peerservice: write the signal %s: %w", name, err)
	}
	return nil
}

// followSignals acts on each signal until the loop ends.
// A signal given once it has returned is not missed.
// Without a file watch, letters and farm connections wait for their timers alone, and a warning says so.
func (l *loop) followSignals() {
	dir := filepath.Join(l.discovery.Dirs.State, netdirs.PeersDirName)
	watcher, err := filewatch.Watch(dir, netdirs.PeerMailSignalName, netdirs.PeerFarmSignalName)
	if err != nil {
		netlog.Warn("peerservice: the signals are not watched, so letters and farm connections wait for their timers; "+
			"way forward: fix the cause named here, which on Linux can be the user's limit "+
			"fs.inotify.max_user_instances for too many open files, or fs.inotify.max_user_watches for "+
			"no space left on device, and restart the peer service: one that runs through its systemd unit with "+
			"`systemctl --user restart "+netdirs.PeerServiceUnitName+"`, any other with "+
			"`pkill -f 'lym farm peer-service'` and then `lym peer start`", "dir", dir, "err", err)
		return
	}
	l.work.Go(func() {
		defer func() { _ = watcher.Close() }()
		for {
			select {
			case <-l.ctx.Done():
				return
			case event, open := <-watcher.Events():
				if !open {
					return
				}
				switch event.Name {
				case netdirs.PeerMailSignalName:
					l.discovery.wakeLinksMail()
				case netdirs.PeerFarmSignalName:
					l.discovery.renewFarmTries()
				}
			}
		}
	})
}

// wakeLinksMail has every open link look for the host's letters.
func (d *Discovery) wakeLinksMail() {
	d.linkMu.Lock()
	defer d.linkMu.Unlock()
	for _, open := range d.links {
		open.wakeMail()
	}
}
