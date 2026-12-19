// update.go decides what a held farm that runs another build, or takes releases, is sent of this machine's release.
// It holds the push of a release, the repin a farm start asked for and the causes that keep such a farm from runs.

package farmlisten

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/netlog"
)

// shortBuildDigits is how many hex digits of a build id a message names.
const shortBuildDigits = 12

// noHeldRelease names a machine as the side that lacks a verified release.
const noHeldRelease = "this machine holds no verified release"

// update compares the build id hello names with the one of the lym binary FarmBinary names.
// It reads that binary at each call, so a rebuilt one counts at the farm's next connection.
// A farm that takes releases is told what this machine holds.
// A farm that takes none, of another build, is sent the lym of the release this machine holds.
// It is sent nothing without one, or from a dev build.
// It reports whether the farm is then sent no Provision,
// and the held farm is down for this hub meanwhile, with the cause.
// An empty FarmBinary sends nothing.
func (h *hub) update(held *heldFarm, hello farmwire.Hello) bool {
	if h.opts.FarmBinary == "" {
		return false
	}
	own, err := digestOfPath(h.opts.FarmBinary)
	if err != nil {
		h.markDown(held, fmt.Sprintf("this hub cannot read its own lym binary: %v; "+
			"way forward: run `go run ./tools/deploy` in lym's repository", err))
		return true
	}
	if hello.Releases {
		return h.report(held, hello, own)
	}
	if own == hello.BuildID {
		return false
	}
	if h.opts.Release != nil && !h.opts.Release.Production {
		h.markBuildDown(held, buildCause(hello.BuildID, own, lymrelease.DevBuildCause), false)
		return true
	}
	var manifest lymrelease.Manifest
	holds := false
	if h.opts.Release != nil {
		if _, manifest, holds, err = heldRelease(*h.opts.Release); err != nil {
			netlog.Warn("farmlisten: the held release is not read", "err", err)
		}
	}
	if !holds || manifest.LymSHA256 == hello.BuildID {
		h.markBuildDown(held, buildCause(hello.BuildID, own, noHeldRelease), awaitsOwnRelease(h.opts.Release, holds, manifest, own))
		return true
	}
	h.markUpdating(held, fmt.Sprintf("the farm runs lym build %s and this hub's is build %s; "+
		"way forward: the farm takes build %s of this machine's release once its active runs end, and then connects again",
		shortBuild(hello.BuildID), shortBuild(own), shortBuild(manifest.LymSHA256)))
	netlog.Info("farmlisten: sending a farm the lym of this machine's release",
		"machine", held.farm.Machine, "build", manifest.LymSHA256)
	lym, err := os.Open(h.opts.Release.Lym)
	if err == nil {
		defer lym.Close()
		err = sendBinary(held.conn, lym, manifest.LymSHA256)
	}
	if err != nil {
		netlog.Warn("farmlisten: a farm got no whole farm server binary, and its connection is closed",
			"machine", held.farm.Machine, "err", err)
		held.conn.Close()
	}
	return true
}

// HeldRelease returns the verified release machine holds, as its signed manifest and the manifest it encodes.
// It reports false for a machine that trusts no key and for a missing or unverifiable release.
// It also reports false for a release whose installed lym or plugin no longer matches.
func HeldRelease(machine lymrelease.Machine) (lymrelease.Signed, lymrelease.Manifest, bool, error) {
	return heldRelease(machine)
}

// SendRelease pushes conn the release signed: its manifest, the plugin tar at pluginTar and then the lym at lym.
// An empty lym sends no chunk of it.
func SendRelease(conn *farmwire.Conn, signed lymrelease.Signed, pluginTar, lym string) error {
	return sendRelease(conn, signed, pluginTar, lym)
}

// heldRelease returns the verified release machine holds, as its signed manifest and the manifest it encodes.
// It reports false for a machine that trusts no key and for a missing or unverifiable release.
// It also reports false for a release whose installed lym or plugin no longer matches.
func heldRelease(machine lymrelease.Machine) (lymrelease.Signed, lymrelease.Manifest, bool, error) {
	none := func(err error) (lymrelease.Signed, lymrelease.Manifest, bool, error) {
		return lymrelease.Signed{}, lymrelease.Manifest{}, false, err
	}
	trust, linked, err := lymrelease.Trusted(machine.Dirs)
	if err != nil || !linked {
		return none(err)
	}
	signed, found, err := lymrelease.ReadRelease(machine.Dirs.ReleaseDir())
	if err != nil || !found {
		return none(err)
	}
	manifest, err := lymrelease.Verify(signed, trust.Key, lymrelease.ThisPlatform())
	if err != nil {
		netlog.Info("farmlisten: the release in the release directory does not verify", "cause", err)
		return none(nil)
	}
	holds, err := lymrelease.Holds(machine, manifest)
	if err != nil || !holds {
		return none(err)
	}
	return signed, manifest, true, nil
}

// report tells held's farm, which takes releases, which release this machine holds.
// It pushes that release when the farm is to take it.
// The push is a deploy over SSH where Options.Deploys reaches the peer, and goes over the link otherwise.
// No release up to the last that failed its check after a deploy is pushed.
// A release the farm runs is kept to swap back to where a deploy reaches the peer.
// Where none is kept yet, the push waits for a fetch of the farm's running release to keep.
// It first sends the repin a start of the farm asked for.
// own is the build id of this hub's lym.
// It reports whether the farm is then sent no Provision: it is pushed a release, or its build differs from own.
func (h *hub) report(held *heldFarm, hello farmwire.Hello, own string) bool {
	var signed lymrelease.Signed
	var manifest lymrelease.Manifest
	holds, linked, key := false, false, ""
	machine := h.opts.Release
	if machine != nil {
		trust, trusted, err := lymrelease.Trusted(machine.Dirs)
		if err != nil {
			netlog.Warn("farmlisten: the release trust is not read", "err", err)
		}
		if trusted {
			linked, key = true, lymrelease.EncodeKey(trust.Key)
		}
		if signed, manifest, holds, err = heldRelease(*machine); err != nil {
			netlog.Warn("farmlisten: the held release is not read", "err", err)
		}
	}
	name := h.opts.Machine
	if linked {
		h.repin(held, hello.ReleasePin, farmwire.Repin{Machine: name, PublicKey: key})
	}

	refused := holds && slices.Contains(hello.ReleaseRefused, manifest.Serial)
	otherPin := linked && hello.ReleasePin != "" && hello.ReleasePin != key
	// The cause is recorded ahead of the report, so the offer a farm answers the report with cannot run before it.
	switch {
	case otherPin:
		h.setPinDown(held, fmt.Sprintf("the farm pins the release key %s of machine %s and this machine trusts %s; "+
			"way forward: run `lym gate farm start --repin` from a machine whose key the farm is to pin, "+
			"or trust the farm's key on this machine with `lym machine release trust`",
			hello.ReleasePin, hello.ReleasePinMachine, key))
	case refused:
		cause := ""
		for _, refusal := range hello.ReleaseRefusals {
			if refusal.Serial == manifest.Serial {
				cause = refusal.Cause
			}
		}
		h.setReleaseDown(held, farmRefusedCause(hello.Machine, manifest.Serial, cause))
	}
	report := farmwire.ReleaseHeld{Machine: name, PublicKey: key, Serial: manifest.Serial}
	if err := sendMessage(held.conn, farmwire.FrameReleaseHeld, report); err != nil {
		netlog.Warn("farmlisten: a farm got no report of the held release, and its connection is closed",
			"machine", held.farm.Machine, "err", err)
		held.conn.Close()
		return true
	}

	deploy := h.deployOf(held)
	var failed uint64
	if deploy != nil {
		failed = h.failedSerial(deploy)
		if holds && hello.ReleaseRunning == manifest.Serial {
			h.keepServed(deploy, *machine, signed, manifest.Serial)
		}
	}
	if holds && machine.Production && !refused && !otherPin && manifest.Serial > failed &&
		manifest.Serial > hello.ReleaseRunning && manifest.Serial > hello.ReleasePending {
		if deploy != nil && h.fetchToKeep(held, deploy, hello.ReleaseRunning, manifest.Serial) {
			return true
		}
		if deploy != nil && h.deployRelease(held, deploy, manifest.Serial) {
			return true
		}
		h.markUpdating(held, fmt.Sprintf("the farm takes this machine's release %d once its active runs end; "+
			"way forward: wait for it to connect again", manifest.Serial))
		lym := machine.Lym
		// A farm that already runs the release's lym is sent the release without it.
		if manifest.LymSHA256 == hello.BuildID {
			lym = ""
		}
		pluginTar := filepath.Join(machine.Dirs.ReleaseDir(), netdirs.ReleasePluginTarFileName)
		netlog.Info("farmlisten: pushing a farm this machine's release",
			"machine", held.farm.Machine, "serial", manifest.Serial)
		if err := sendRelease(held.conn, signed, pluginTar, lym); err != nil {
			netlog.Warn("farmlisten: a farm got no whole release, and its connection is closed",
				"machine", held.farm.Machine, "err", err)
			held.conn.Close()
		}
		return true
	}
	if own == hello.BuildID {
		return false
	}
	lacking := "this machine's release is not newer than the farm's"
	switch {
	case machine != nil && !machine.Production:
		lacking = lymrelease.DevBuildCause
	case !holds:
		lacking = noHeldRelease
	case manifest.Serial <= failed && manifest.Serial > hello.ReleaseRunning:
		lacking = fmt.Sprintf("release %d failed its check on the farm machine after a deploy, "+
			"so no release up to it goes there, this machine's release %d among them", failed, manifest.Serial)
	case hello.ReleaseRunning == 0:
		lacking = "the farm runs no verified release"
	}
	// A farm with a pin or refusal cause lacks more than the release.
	h.markBuildDown(held, buildCause(hello.BuildID, own, lacking), !otherPin && !refused && awaitsOwnRelease(machine, holds, manifest, own))
	return true
}

// awaitsOwnRelease reports whether a farm of another build than own lacks only a release of own.
// That holds on a production machine that signs releases and holds none whose lym is own:
// own is then a build its deploy has yet to sign, and the release it signs is the one the farm takes next.
// holds and manifest are the verified release machine holds; machine is nil on a listener that takes no releases.
func awaitsOwnRelease(machine *lymrelease.Machine, holds bool, manifest lymrelease.Manifest, own string) bool {
	if machine == nil || !machine.Production || holds && manifest.LymSHA256 == own {
		return false
	}
	trust, linked, err := lymrelease.Trusted(machine.Dirs)
	if err != nil {
		netlog.Warn("farmlisten: the release trust is not read", "err", err)
		return false
	}
	return linked && trust.Own
}

// repin sends held's farm the repin asked, when a start of the hub's farm left the mark that asks for one.
// pinned is the key the farm names as pinned; once it is the asked one, the mark is removed instead.
// The mark asks for the first peer's farm alone, so a farm of another peer gets nothing and leaves the mark.
// It reports whether it sent the repin.
func (h *hub) repin(held *heldFarm, pinned string, asked farmwire.Repin) bool {
	if held.link != h.links[0] {
		return false
	}
	if _, err := os.Stat(h.opts.Paths.Repin); err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			netlog.Warn("farmlisten: the repin mark is not read", "err", err)
		}
		return false
	}
	if pinned == asked.PublicKey {
		h.removeRepinMark()
		return false
	}
	if err := sendMessage(held.conn, farmwire.FrameRepin, asked); err != nil {
		netlog.Warn("farmlisten: a farm got no repin", "machine", held.farm.Machine, "err", err)
		return false
	}
	return true
}

// removeRepinMark removes the mark that asks for a repin.
func (h *hub) removeRepinMark() {
	if err := os.Remove(h.opts.Paths.Repin); err != nil {
		netlog.Warn("farmlisten: the repin mark is not removed", "err", err)
	}
}

// LymWaysForward words the two ways the lym of a farm machine changes, each a step that reaches it from outside the farm.
// One is a newer signed release that reaches it.
// The other is a run of the peer setup script that `lym peer start` writes and prints on that machine.
// That script installs the operator's newer lym there.
// A refusal that asks for a farm of this hub's build ends in it.
const LymWaysForward = "a newer signed release reaches the farm machine, " +
	"or the operator's newer `lym` is installed there by a run of the peer setup script that `lym peer start` writes and prints on that machine, " +
	"from a shell outside any lym session"

// buildCause returns why a farm of build farm takes no run of a hub whose lym is build own.
// lacking says which side lacks a verified release the farm could take, and why.
func buildCause(farm, own, lacking string) string {
	return fmt.Sprintf("the farm runs lym build %s and this hub's is build %s, and %s; "+
		"way forward: the hub's gate runs stay on this machine until the farm offers a release this machine installs, or until %s; "+
		"the farm's offer installs its release here when this machine may take it",
		shortBuild(farm), shortBuild(own), lacking, LymWaysForward)
}

// farmRefusedCause returns why a machine that holds the release of serial takes no run of the farm on machine.
// The farm's machine refused that release for cause.
func farmRefusedCause(machine string, serial uint64, cause string) string {
	return fmt.Sprintf("the farm's machine %s refused release %d: %s; "+
		"way forward: a newer signed deploy whose `lym` passes the farm's probe, "+
		"until which the hub's gate runs stay on this machine", machine, serial, cause)
}

// markDown records cause as why held's farm takes no run of this hub.
func (h *hub) markDown(held *heldFarm, cause string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	held.farm.Down, held.farm.Updating = cause, false
	h.recordHeld(held)
}

// markUpdating records cause, an update or a deploy under way, as why held's farm takes no run of this hub.
func (h *hub) markUpdating(held *heldFarm, cause string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	// The update's own start dates it, not an earlier cause the farm already had.
	if !held.farm.Updating {
		held.farm.DownSince = time.Time{}
	}
	held.farm.Down, held.farm.Updating = cause, true
	h.recordHeld(held)
}

// markBuildDown records cause as why held's farm, of another build, takes no run of this hub.
// awaitsOwn says the cause's one lack is a release of this hub's own lym, which this machine has yet to sign.
func (h *hub) markBuildDown(held *heldFarm, cause string, awaitsOwn bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	held.farm.BuildDown, held.farm.AwaitsOwnRelease, held.farm.Updating = cause, awaitsOwn, false
	h.recordHeld(held)
}

// recordHeld dates held's down cause and writes its farm to the state record while its link holds it.
// The caller holds mu.
func (h *hub) recordHeld(held *heldFarm) {
	held.farm.stampDownSince()
	if held.link != nil && held.link.held == held {
		held.link.record.Farms = []Farm{held.farm}
		h.writeRecord()
	}
}

// digestOfPath returns the SHA-256 in hex of the file at path.
func digestOfPath(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	digest := sha256.New()
	if _, err := io.Copy(digest, file); err != nil {
		return "", fmt.Errorf("farmlisten: read the farm server binary: %w", err)
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}

// sendRelease pushes conn the release signed: its manifest, the plugin tar at pluginTar and then the lym at lym.
// An empty lym sends no chunk of it.
func sendRelease(conn *farmwire.Conn, signed lymrelease.Signed, pluginTar, lym string) error {
	push := farmwire.ReleasePush{Manifest: signed.Manifest, Signature: signed.Signature}
	if err := sendMessage(conn, farmwire.FrameReleasePush, push); err != nil {
		return err
	}
	tar, err := os.Open(pluginTar)
	if err != nil {
		return fmt.Errorf("farmlisten: read the release: %w", err)
	}
	defer tar.Close()
	err = sendChunks(tar, func(offset int64, data []byte, last bool) error {
		chunk := farmwire.ReleaseChunk{Part: farmwire.ReleasePartPlugin, Offset: offset, Data: data, Last: last}
		return sendMessage(conn, farmwire.FrameReleasePushChunk, chunk)
	})
	if err != nil || lym == "" {
		return err
	}
	binary, err := os.Open(lym)
	if err != nil {
		return fmt.Errorf("farmlisten: read the release: %w", err)
	}
	defer binary.Close()
	return sendUpdateChunks(conn, binary)
}

// sendBinary sends conn an UpdateRequest naming build, and then binary from its start in UpdateChunk frames.
func sendBinary(conn *farmwire.Conn, binary *os.File, build string) error {
	if err := sendMessage(conn, farmwire.FrameUpdateRequest, farmwire.UpdateRequest{SHA256: build}); err != nil {
		return err
	}
	return sendUpdateChunks(conn, binary)
}

// sendUpdateChunks sends conn binary from its start in UpdateChunk frames.
func sendUpdateChunks(conn *farmwire.Conn, binary *os.File) error {
	return sendChunks(binary, func(offset int64, data []byte, last bool) error {
		return sendMessage(conn, farmwire.FrameUpdateChunk, farmwire.UpdateChunk{Offset: offset, Data: data, Last: last})
	})
}

// sendChunks hands send the pieces of file from its start, each of at most farmwire.MaxChunkBytes.
// The last piece is marked; an empty file is one empty piece.
func sendChunks(file *os.File, send func(offset int64, data []byte, last bool) error) error {
	info, err := file.Stat()
	if err != nil {
		return fmt.Errorf("farmlisten: read a file to send: %w", err)
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("farmlisten: read a file to send: %w", err)
	}
	size := info.Size()
	piece := make([]byte, farmwire.MaxChunkBytes)
	for offset := int64(0); ; {
		n, err := io.ReadFull(file, piece[:min(int64(len(piece)), size-offset)])
		if err != nil {
			return fmt.Errorf("farmlisten: read a file to send: %w", err)
		}
		last := offset+int64(n) == size
		if err := send(offset, piece[:n], last); err != nil {
			return err
		}
		if last {
			return nil
		}
		offset += int64(n)
	}
}

// sendMessage sends message to conn as the JSON body of a frame of frameType.
func sendMessage(conn *farmwire.Conn, frameType farmwire.FrameType, message any) error {
	body, err := json.Marshal(message)
	if err != nil {
		panic(err)
	}
	return conn.Send(farmwire.Frame{Type: frameType, Body: body})
}

// shortBuild returns the first hex digits of build id, as a message names it.
func shortBuild(id string) string {
	return id[:min(len(id), shortBuildDigits)]
}
