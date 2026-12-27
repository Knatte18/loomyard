// mailsignal.go tells the running peer service, from any process, that the host holds a new letter for a peer.

package peerservice

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/Knatte18/lymnet/internal/watch"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/netlog"
	"github.com/Knatte18/lymnet/peerengine"
)

// mailSignalMode is the mode of the mail signal file, which the operator's user alone writes.
const mailSignalMode = 0o600

// mailSignalPath returns the path of the file whose every write says that the host holds a new letter.
func mailSignalPath(dirs peerengine.Dirs) string {
	return filepath.Join(dirs.State, netdirs.PeersDirName, netdirs.PeerMailSignalName)
}

// SignalMail has the peer service that runs with dirs look for the host's letters at once on every open link.
// The host must hold the letter before the call.
// On a machine with no peers directory, where no peer service has run, it does nothing.
func SignalMail(dirs peerengine.Dirs) error {
	signal, err := os.OpenFile(mailSignalPath(dirs), os.O_CREATE|os.O_WRONLY, mailSignalMode)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("peerservice: open the mail signal: %w", err)
	}
	_, err = signal.WriteString("\n")
	if err := errors.Join(err, signal.Close()); err != nil {
		return fmt.Errorf("peerservice: write the mail signal: %w", err)
	}
	return nil
}

// followMailSignal wakes the mail of every open link at each mail signal until the loop ends.
// A signal given once it has returned is not missed.
// Without a file watch the links look for letters on their timers alone.
func (l *loop) followMailSignal() {
	if l.discovery.Mail == nil {
		return
	}
	path := mailSignalPath(l.discovery.Dirs)
	watcher, err := watch.Watch(filepath.Dir(path), filepath.Base(path))
	if err != nil {
		netlog.Debug("peerservice: the mail signal is not watched, so letters wait for each link's timer", "path", path, "err", err)
		return
	}
	l.work.Go(func() {
		defer func() { _ = watcher.Close() }()
		for {
			select {
			case <-l.ctx.Done():
				return
			case _, open := <-watcher.Events():
				if !open {
					return
				}
				l.discovery.wakeLinksMail()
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
