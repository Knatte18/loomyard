// serversteps.go starts and stops this machine's farm server and puts a release in for it, in either serving mode.
// A farm user's server is reached through the login to that user, and an own-user server through its unit.

package farmserve

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/netlog"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/spawn"
)

const (
	// loginBound bounds one login to the farm user, whose longest word starts a server.
	loginBound = 2 * farmServerBound
	// sshFailureExit is the exit code of an ssh that reached no command of the far side.
	sshFailureExit = 255
)

// errNoLogin says the login to this machine's farm user ran no command.
var errNoLogin = errors.New("farmserve: the login to this machine's farm user does not open")

// ServerSteps starts and stops this machine's farm server and puts a release in for it.
type ServerSteps struct {
	// Dirs are the directories of the machine's peer link.
	Dirs peerengine.Dirs
	// Units starts and stops the own-user server.
	Units UnitStarts
	// Login returns the command that logs in to the farm user and asks for word; nil logs in over the loopback sshd.
	Login func(ctx context.Context, word string) *exec.Cmd
	// FarmUserStatusDir is the status directory of the farm user's server; empty means the machine's own.
	FarmUserStatusDir string
}

// sharedRelease is the release a machine shares with its farm user's server.
// The zero value is no release.
type sharedRelease struct {
	signed lymrelease.Signed
	serial uint64
}

// statusDir returns the status directory of the server of mode.
func (s ServerSteps) statusDir(mode peerengine.Mode) string {
	if mode == peerengine.ModeOwnUser {
		return filepath.Join(s.Dirs.State, netdirs.OwnFarmStatusDirName)
	}
	return cmp.Or(s.FarmUserStatusDir, netdirs.FarmStatusDir)
}

// ready returns why the server of mode cannot be started yet, with the way forward, and nil when it can.
func (s ServerSteps) ready(ctx context.Context, mode peerengine.Mode) error {
	if mode == peerengine.ModeOwnUser {
		state, usable, err := s.Units.unitState(ctx, netdirs.OwnFarmServerUnitName)
		if err != nil {
			return err
		}
		// A server started beside systemd would live in this process's own unit, and end with it.
		if usable && !state.Loaded {
			return errors.New("farmserve: the farm server has no unit yet; way forward: run `lym peer start` on this machine")
		}
		return nil
	}
	setup, err := peerengine.ReadSetupRecords(s.Dirs)
	if err != nil {
		return err
	}
	if setup.Peer == nil || setup.Peer.Revision < peerengine.PeerSetupRevision {
		return errors.New("farmserve: the farm user has no login of this build; way forward: " +
			"run `lym peer start` on this machine, then the peer setup script it prints")
	}
	return nil
}

// Start starts the server of mode, and does nothing beside one that serves.
// An own-user server that starts through its unit may still fail after that.
func (s ServerSteps) Start(ctx context.Context, mode peerengine.Mode) error {
	if mode == peerengine.ModeOwnUser {
		_, err := s.Units.OwnUserServer(ctx)
		return err
	}
	return s.login(ctx, peerengine.EntryStart, nil)
}

// Stop ends the server of mode, when one runs.
func (s ServerSteps) Stop(ctx context.Context, mode peerengine.Mode) error {
	if mode == peerengine.ModeOwnUser {
		return s.Units.StopOwnUserServer(ctx)
	}
	return s.login(ctx, peerengine.EntryStop, nil)
}

// putIn installs release for the farm user in place of the release and lym it holds.
// It ends the farm user's server, and starts none.
func (s ServerSteps) putIn(ctx context.Context, release sharedRelease) error {
	share := s.Dirs.ReleaseShare
	payload, writer := io.Pipe()
	// A login that refuses early reads no further, so the close is what frees the writer.
	defer payload.Close()
	go func() {
		writer.CloseWithError(peerengine.WriteReleasePayload(writer, release.signed,
			filepath.Join(share, netdirs.ReleasePluginTarFileName), filepath.Join(share, netdirs.ReleaseShareLymName)))
	}()
	return s.login(ctx, peerengine.ReleaseInstallWord, payload)
}

// login logs in to the farm user, asks for word with stdin as its input and returns once the command ended.
// The error of a command that failed is what it wrote.
// One of a login that ran no command wraps errNoLogin.
func (s ServerSteps) login(ctx context.Context, word string, stdin io.Reader) error {
	open := s.Login
	if open == nil {
		setup, err := peerengine.ReadSetupRecords(s.Dirs)
		if err != nil {
			return err
		}
		if setup.Peer == nil {
			return fmt.Errorf("%w: the peer setup script has not run", errNoLogin)
		}
		open = func(ctx context.Context, word string) *exec.Cmd {
			return peerengine.FarmLoginCommand(ctx, s.Dirs, setup.Peer.Port, word)
		}
	}
	ctx, cancel := context.WithTimeout(ctx, loginBound)
	defer cancel()
	cmd := open(ctx, word)
	var written bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, &written, &written
	// A server the command starts may hold the output open after the command ended.
	cmd.WaitDelay = time.Second
	netlog.Info("farmserve: logging in to the farm user", "word", word)
	err := spawn.Run(cmd, "the login to the farm user")
	if err == nil || errors.Is(err, exec.ErrWaitDelay) {
		return nil
	}
	text := strings.TrimSpace(written.String())
	var exited *exec.ExitError
	if ctx.Err() != nil || !errors.As(err, &exited) || exited.ExitCode() == sshFailureExit {
		return fmt.Errorf("%w: %w: %s", errNoLogin, err, text)
	}
	if text == "" {
		return fmt.Errorf("farmserve: the farm user's login failed at `%s` and wrote nothing: %w", word, err)
	}
	return errors.New(text)
}

// offered returns the release this machine shares with its farm user's server.
// It is the zero value while the machine shares none that verifies against the key it trusts for this platform.
func (s ServerSteps) offered() (sharedRelease, error) {
	if s.Dirs.ReleaseShare == "" {
		return sharedRelease{}, nil
	}
	trust, trusting, err := lymrelease.Trusted(s.Dirs.Release)
	if err != nil || !trusting {
		return sharedRelease{}, err
	}
	signed, found, err := lymrelease.ReadRelease(s.Dirs.ReleaseShare)
	if err != nil || !found {
		return sharedRelease{}, err
	}
	manifest, err := lymrelease.Verify(signed, trust.Key, lymrelease.ThisPlatform())
	if err != nil {
		netlog.Debug("farmserve: the shared release is not one to put in", "err", err)
		return sharedRelease{}, nil
	}
	return sharedRelease{signed: signed, serial: manifest.Serial}, nil
}
