// update.go decides what a held farm is sent of this machine's release.
// It holds the push of a release and the causes that keep a farm of another build from runs.

package farmlisten

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
// A rebuilt binary counts at the farm's next connection.
// The farm is told which release this machine holds, and is pushed that release when it is to take it.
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
	return h.report(held, hello, own)
}

// HeldRelease returns the verified release machine holds, as its signed manifest and the manifest it encodes.
// It reports false for a machine that trusts no key and for a missing or unverifiable release.
// It also reports false for a release whose installed lym or plugin no longer matches.
func HeldRelease(machine lymrelease.Machine) (lymrelease.Signed, lymrelease.Manifest, bool, error) {
	none := func(err error) (lymrelease.Signed, lymrelease.Manifest, bool, error) {
		return lymrelease.Signed{}, lymrelease.Manifest{}, false, err
	}
	trust, linked, err := lymrelease.Trusted(machine.Dirs)
	if err != nil || !linked {
		return none(err)
	}
	signed, manifest, found, err := lymrelease.ReadVerified(machine.Dirs.ReleaseDir(), trust.Key)
	if errors.Is(err, lymrelease.ErrUnverified) {
		netlog.Info("farmlisten: the release in the release directory does not verify", "cause", err)
		return none(nil)
	}
	if err != nil || !found {
		return none(err)
	}
	holds, err := lymrelease.Holds(machine, manifest)
	if err != nil || !holds {
		return none(err)
	}
	return signed, manifest, true, nil
}

// report tells held's farm which release this machine holds.
// It pushes that release when the farm is to take it.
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
		if signed, manifest, holds, err = HeldRelease(*machine); err != nil {
			netlog.Warn("farmlisten: the held release is not read", "err", err)
		}
	}
	name := h.opts.Machine
	refused := holds && slices.Contains(hello.ReleaseRefused, manifest.Serial)
	otherPin := linked && hello.ReleasePin != "" && hello.ReleasePin != key
	// The cause is recorded ahead of the report, so the offer a farm answers the report with cannot run before it.
	switch {
	case otherPin:
		h.setPinDown(held, fmt.Sprintf("the farm pins the release key %s of machine %s and this machine trusts %s; "+
			"way forward: the operator makes both machines trust one key with `lym machine release trust`, "+
			"from a shell outside any lym session",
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

	if holds && machine.Production && !refused && !otherPin &&
		manifest.Serial > hello.ReleaseRunning && manifest.Serial > hello.ReleasePending {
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
		if err := SendRelease(held.conn, signed, pluginTar, lym); err != nil {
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

// LymWaysForward words how the lym of a farm machine changes, and where a release that failed there is named.
// It is worded to end a refusal that asks for a farm of this hub's build.
const LymWaysForward = "a newer signed release reaches the farm machine over the link from a deploy on either machine, " +
	"and `lym peer list` on the farm machine names a release that failed there"

// buildCause returns why a farm of build farm takes no run of a hub whose lym is build own.
// lacking says which side lacks a verified release the farm could take, and why.
func buildCause(farm, own, lacking string) string {
	return fmt.Sprintf("the farm runs lym build %s and this hub's is build %s, and %s; "+
		"way forward: the farm takes this hub's gate runs once it offers a release this machine installs, or once %s; "+
		"the farm's offer installs its release here when this machine may take it",
		shortBuild(farm), shortBuild(own), lacking, LymWaysForward)
}

// farmRefusedCause returns why a machine that holds the release of serial takes no run of the farm on machine.
// The farm's machine refused that release for cause.
func farmRefusedCause(machine string, serial uint64, cause string) string {
	return fmt.Sprintf("the farm's machine %s refused release %d: %s; "+
		"way forward: fix what that cause names, then make a newer signed deploy, "+
		"of another build when the `lym` itself was at fault; "+
		"the farm takes the hub's gate runs once that `lym` passes its probe", machine, serial, cause)
}

// markDown records cause as why held's farm takes no run of this hub.
func (h *hub) markDown(held *heldFarm, cause string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	held.farm.Down, held.farm.Updating = cause, false
	h.recordHeld(held)
}

// markUpdating records cause, an update under way, as why held's farm takes no run of this hub.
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

// SendRelease pushes conn the release signed: its manifest, the plugin tar at pluginTar and then the lym at lym.
// An empty lym sends no chunk of it.
func SendRelease(conn *farmwire.Conn, signed lymrelease.Signed, pluginTar, lym string) error {
	push := farmwire.ReleasePush{Manifest: signed.Manifest, Signature: signed.Signature}
	if err := sendMessage(conn, farmwire.FrameReleasePush, push); err != nil {
		return err
	}
	err := farmwire.SendFile(pluginTar, func(offset int64, data []byte, last bool) error {
		chunk := farmwire.ReleaseChunk{Part: farmwire.ReleasePartPlugin, Offset: offset, Data: data, Last: last}
		return sendMessage(conn, farmwire.FrameReleasePushChunk, chunk)
	})
	if err != nil || lym == "" {
		return err
	}
	return farmwire.SendFile(lym, func(offset int64, data []byte, last bool) error {
		return sendMessage(conn, farmwire.FrameUpdateChunk, farmwire.UpdateChunk{Offset: offset, Data: data, Last: last})
	})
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
