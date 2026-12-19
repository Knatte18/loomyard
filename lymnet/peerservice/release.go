// release.go carries signed releases over an open link: it pushes the one this machine holds and installs a newer one.

package peerservice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/Knatte18/lymnet/farmlisten"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/internal/tempdir"
	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/netlog"
)

// ErrInstalled reports that discovery ended since it installed a release, so its program restarts as the installed lym.
var ErrInstalled = errors.New("peerservice: a release a peer pushed is installed")

// pushRelease sends the release this machine holds over open, when the peer is to take it.
// The peer is to take it when its serial is above the one the peer runs and the one it refused.
// The peer must also install the releases of the key this machine trusts.
// This link must not have carried that serial.
func (d *Discovery) pushRelease(open *heldLink) error {
	machine := d.Release
	if machine.Lym == "" {
		return nil
	}
	netlog.Debug("peerservice: weighing a push of this machine's release", "peer", open.peer)
	signed, manifest, holds, err := farmlisten.HeldRelease(machine)
	if err != nil {
		netlog.Warn("peerservice: the held release is not read", "err", err)
		return nil
	}
	theirs := open.latest()
	if !holds || manifest.Serial <= max(theirs.ReleaseRunning, theirs.ReleaseRefused) || manifest.Serial == open.sentSerial {
		return nil
	}
	trust, trusted, err := lymrelease.Trusted(machine.Dirs)
	if err != nil {
		return fmt.Errorf("read the release key this machine trusts: %w", err)
	}
	if !trusted || theirs.ReleaseKey != lymrelease.EncodeKey(trust.Key) {
		return nil
	}
	open.sentSerial = manifest.Serial
	netlog.Info("peerservice: sending a peer this machine's release", "peer", open.peer, "serial", manifest.Serial)
	pluginTar := filepath.Join(machine.Dirs.ReleaseDir(), netdirs.ReleasePluginTarFileName)
	return farmlisten.SendRelease(open.conn, signed, pluginTar, machine.Lym)
}

// receiveRelease takes the parts that follow push from conn, and installs the release when this machine should.
// An installed release ends Run with ErrInstalled.
// A release it does not install is logged, and the link goes on.
// An error is a failure to receive the parts, which ends the link.
func (d *Discovery) receiveRelease(ctx context.Context, conn *farmwire.Conn, push farmwire.ReleasePush) error {
	machine := d.Release
	if !machine.Production {
		return errors.New("the peer pushes a release to a machine that asks for none")
	}
	netlog.Info("peerservice: receiving a release push")
	parent, err := machine.TempDir()
	if err != nil {
		return fmt.Errorf("make the release spool: %w", err)
	}
	dir, err := tempdir.Make(parent, "lym-release-push-*")
	if err != nil {
		return fmt.Errorf("make the release spool: %w", err)
	}
	defer func() {
		if err := os.RemoveAll(dir); err != nil {
			netlog.Warn("peerservice: the release spool is not removed", "dir", dir, "err", err)
		}
	}()
	parts := lymrelease.Parts{
		Plugin: filepath.Join(dir, farmwire.ReleasePartPlugin),
		Lym:    filepath.Join(dir, farmwire.ReleasePartLym),
	}
	if err := spoolPart(conn, farmwire.FrameReleasePushChunk, parts.Plugin); err != nil {
		return err
	}
	if err := spoolPart(conn, farmwire.FrameUpdateChunk, parts.Lym); err != nil {
		return err
	}

	signed := lymrelease.Signed{Manifest: push.Manifest, Signature: push.Signature}
	verdict, err := lymrelease.Decide(machine, signed)
	if err != nil {
		netlog.Warn("peerservice: a pushed release is not decided on", "err", err)
		return nil
	}
	if verdict.Decision != lymrelease.DecisionInstall {
		netlog.Info("peerservice: a pushed release is not installed", "cause", verdict.Cause)
		return nil
	}
	// The service's end must not cancel the install, since a cancelled probe says nothing about the binary.
	if err := lymrelease.Install(context.WithoutCancel(ctx), machine, signed, parts); err != nil {
		netlog.Warn("peerservice: a pushed release is not installed", "serial", verdict.Manifest.Serial, "err", err)
		return nil
	}
	netlog.Info("peerservice: installed a release a peer pushed", "serial", verdict.Manifest.Serial)
	select {
	case d.installedChannel() <- struct{}{}:
	default:
	}
	return nil
}

// spoolPart writes the chunks of one part, which arrive as frames of kind, to the file at path.
// It returns an error for another frame, a chunk out of order or a part past farmwire.MaxReleasePartBytes.
func spoolPart(conn *farmwire.Conn, kind farmwire.FrameType, path string) error {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("spool the release: %w", err)
	}
	defer file.Close()
	for length := int64(0); ; {
		frame, err := conn.Receive()
		if err != nil {
			return fmt.Errorf("receive the release: %w", err)
		}
		if frame.Type != kind {
			return fmt.Errorf("the peer sent a frame of type %d within a release push", frame.Type)
		}
		// The two chunk messages share their offset, data and last fields.
		var chunk farmwire.ReleaseChunk
		if err := json.Unmarshal(frame.Body, &chunk); err != nil {
			return fmt.Errorf("decode a release chunk: %w", err)
		}
		if chunk.Offset != length || length+int64(len(chunk.Data)) > farmwire.MaxReleasePartBytes {
			return fmt.Errorf("a release chunk at offset %d does not fit", chunk.Offset)
		}
		if _, err := file.Write(chunk.Data); err != nil {
			return fmt.Errorf("spool the release: %w", err)
		}
		length += int64(len(chunk.Data))
		if chunk.Last {
			return file.Close()
		}
	}
}
