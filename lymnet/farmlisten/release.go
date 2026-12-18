// release.go takes a release the held farm offers: it decides, fetches the parts and installs them.
// It also holds why this machine's release records keep the farm from taking runs of the hub.

package farmlisten

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/internal/tempdir"
	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/netlog"
)

// ReleaseFetchBound is the longest a release fetch may take from its request to its last chunk.
const ReleaseFetchBound = 10 * time.Minute

// refusedReleaseCause returns why a machine that refused a release for cause takes no run of the farm.
func refusedReleaseCause(cause string) string {
	return "this machine refused the release: " + cause +
		"; way forward: a newer signed deploy whose `lym` passes the probe on this machine, " +
		"until which its gate runs stay on this machine"
}

// standingReleaseCause returns why machine's own records keep it from a farm that runs the release of serial running.
// It returns "" when nothing does.
func standingReleaseCause(machine lymrelease.Machine, running uint64) string {
	if !machine.Production {
		trust, linked, err := lymrelease.Trusted(machine.Dirs)
		if err != nil {
			netlog.Warn("farmlisten: the release trust is not read", "err", err)
		} else if linked && !trust.Own {
			return lymrelease.DevBuildCause
		}
	}
	if running == 0 {
		return ""
	}
	refusal, refused, err := lymrelease.ReadRefused(machine.Dirs)
	if err != nil {
		netlog.Warn("farmlisten: the refused release is not read", "err", err)
		return ""
	}
	if refused && refusal.Serial >= running {
		return refusedReleaseCause(refusal.Cause)
	}
	return ""
}

// helloReleaseSerials returns the serials of the releases hello names as running, pending and refused.
func helloReleaseSerials(hello farmwire.Hello) []uint64 {
	var serials []uint64
	for _, serial := range append([]uint64{hello.ReleaseRunning, hello.ReleasePending}, hello.ReleaseRefused...) {
		if serial != 0 {
			serials = append(serials, serial)
		}
	}
	return serials
}

// releaseOffer is a release one held farm offers, or a release of the farm a deploy link is to keep.
type releaseOffer struct {
	held    *heldFarm
	offered farmwire.ReleaseOffer
	// keep is the deploy link that is to keep the release held's farm runs, of serial running.
	// It is nil for an offer the farm made.
	keep    *deployLink
	running uint64
}

// offer takes the release offer that body encodes from held, in turn.
func (h *hub) offer(held *heldFarm, body []byte) {
	next := releaseOffer{held: held}
	if err := json.Unmarshal(body, &next.offered); err != nil {
		netlog.Warn("farmlisten: a release offer does not decode", "machine", held.farm.Machine, "err", err)
		return
	}
	h.takeInTurn(next)
}

// takeInTurn takes next, an offer or a keep, unless another is being taken.
// Then next waits, and whoever takes that one takes it next.
func (h *hub) takeInTurn(next releaseOffer) {
	if !h.claimOffer(next) {
		netlog.Debug("farmlisten: a release offer waits while another is taken", "machine", next.held.farm.Machine)
		return
	}
	for claimed := true; claimed; next, claimed = h.nextOffer() {
		if next.keep != nil {
			h.keepRunning(next.held, next.keep, next.running)
		} else {
			h.takeOffer(next.held, next.offered)
		}
	}
}

// takeOffer installs the release held offers when this machine should, fetching its parts from held first.
// Its caller holds the claim on the offers.
func (h *hub) takeOffer(held *heldFarm, offered farmwire.ReleaseOffer) {
	var fetch *releaseFetch
	defer func() {
		h.mu.Lock()
		h.fetch = nil
		h.mu.Unlock()
		if fetch != nil {
			fetch.discard()
		}
	}()

	signed := lymrelease.Signed{Manifest: offered.Manifest, Signature: offered.Signature}
	verdict, err := lymrelease.Decide(*h.opts.Release, signed)
	if err != nil {
		netlog.Warn("farmlisten: an offered release is not decided on", "machine", held.farm.Machine, "err", err)
		return
	}
	switch verdict.Decision {
	case lymrelease.DecisionNone:
		netlog.Info("farmlisten: an offered release is not installed", "machine", held.farm.Machine, "cause", verdict.Cause)
		h.setReleaseDown(held, standingReleaseCause(*h.opts.Release, held.releaseRunning))
		return
	case lymrelease.DecisionDev:
		h.setReleaseDown(held, lymrelease.DevBuildCause)
		return
	case lymrelease.DecisionRefused:
		h.setReleaseDown(held, refusedReleaseCause(verdict.Cause))
		return
	case lymrelease.DecisionCurrent:
		netlog.Info("farmlisten: the offered release is already installed", "machine", held.farm.Machine)
		h.setReleaseDown(held, "")
		return
	}
	h.setReleaseDown(held, "")

	serial := verdict.Manifest.Serial
	fetch, err = newReleaseFetch(held, h.opts.Release.TempDir)
	if err == nil {
		err = h.awaitParts(fetch, serial)
	}
	if err != nil {
		netlog.Warn("farmlisten: a release fetch is abandoned", "machine", held.farm.Machine, "serial", serial, "err", err)
		return
	}
	h.install(held, signed, serial, fetch.parts())
}

// claimOffer reports whether no other offer is being taken, and if so claims that for the caller.
// Otherwise offer waits, in place of an earlier one of the same farm and kind.
func (h *hub) claimOffer(offer releaseOffer) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.offering {
		h.waitingOffers = slices.DeleteFunc(h.waitingOffers, func(earlier releaseOffer) bool {
			return earlier.held == offer.held && (earlier.keep == nil) == (offer.keep == nil)
		})
		h.waitingOffers = append(h.waitingOffers, offer)
		return false
	}
	h.offering = true
	return true
}

// nextOffer returns the waiting offer that came first, of a farm still held, for the caller that holds the claim.
// It gives the claim up and reports false when none waits.
func (h *hub) nextOffer() (releaseOffer, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for len(h.waitingOffers) > 0 {
		next := h.waitingOffers[0]
		h.waitingOffers = h.waitingOffers[1:]
		select {
		case <-next.held.lost:
		default:
			return next, true
		}
	}
	h.offering = false
	return releaseOffer{}, false
}

// setReleaseDown makes cause why held's farm takes no run of this hub on a release's account.
// An empty cause clears it, down to the cause of a farm that pins another key.
func (h *hub) setReleaseDown(held *heldFarm, cause string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if cause == "" {
		cause = held.pinDown
	}
	if held.farm.ReleaseDown == cause {
		return
	}
	held.farm.ReleaseDown = cause
	h.recordHeld(held)
}

// setPinDown records cause as why held's farm, which pins another key than this machine trusts, takes no run.
// No later offer of the connection clears it.
func (h *hub) setPinDown(held *heldFarm, cause string) {
	h.mu.Lock()
	held.pinDown = cause
	h.mu.Unlock()
	h.setReleaseDown(held, cause)
}

// awaitParts asks the farm for the release of serial and waits until fetch holds every part of it.
// It returns an error when a chunk does not fit, when the fetch bound passes and when the connection ends.
func (h *hub) awaitParts(fetch *releaseFetch, serial uint64) error {
	h.mu.Lock()
	h.fetch = fetch
	h.mu.Unlock()
	bound := h.opts.ReleaseFetchBound
	if bound == 0 {
		bound = ReleaseFetchBound
	}
	timer := time.NewTimer(bound)
	defer timer.Stop()
	if err := sendMessage(fetch.held.conn, farmwire.FrameReleaseFetch, farmwire.ReleaseFetch{Serial: serial}); err != nil {
		return fmt.Errorf("%w: %w", errFetchNotSent, err)
	}
	select {
	case err := <-fetch.outcome:
		return err
	case <-timer.C:
		return fmt.Errorf("farmlisten: the last chunk did not arrive within %s", bound)
	case <-fetch.held.lost:
		return errors.New("farmlisten: the farm's connection ended")
	}
}

// install installs the fetched release, counted as under way so the listener does not end meanwhile.
func (h *hub) install(held *heldFarm, signed lymrelease.Signed, serial uint64, parts lymrelease.Parts) {
	ended := make(chan struct{})
	h.mu.Lock()
	h.installing = ended
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		h.installing = nil
		h.mu.Unlock()
		close(ended)
	}()

	// The listener's end must not cancel the install, since a cancelled probe would read as a failed one.
	err := lymrelease.Install(context.Background(), *h.opts.Release, signed, parts)
	var refused *lymrelease.ProbeError
	switch {
	case errors.As(err, &refused):
		netlog.Warn("farmlisten: the release is refused", "serial", serial, "cause", refused.Cause)
		h.setReleaseDown(held, refusedReleaseCause(refused.Cause))
		if h.opts.RecordEvent != nil {
			h.opts.RecordEvent(fmt.Sprintf("release %d refused: %s", serial, refused.Cause))
		}
	case err != nil:
		netlog.Warn("farmlisten: the release is not installed", "serial", serial, "err", err)
	default:
		netlog.Info("farmlisten: the release install ended", "serial", serial)
	}
}

// awaitInstall returns once no release install is under way.
func (h *hub) awaitInstall() {
	for {
		h.mu.Lock()
		installing := h.installing
		h.mu.Unlock()
		if installing == nil {
			return
		}
		<-installing
	}
}

// signKeep hands the release offer that body encodes to the keeping fetch held's farm is asked for.
// It reports false, handing nothing, when no such fetch waits for its signed manifest or the offer is of another serial.
func (h *hub) signKeep(held *heldFarm, body []byte) bool {
	h.mu.Lock()
	fetch := h.fetch
	h.mu.Unlock()
	if fetch == nil || fetch.held != held || !fetch.keeping {
		return false
	}
	var offered farmwire.ReleaseOffer
	if err := json.Unmarshal(body, &offered); err != nil {
		return false
	}
	var manifest lymrelease.Manifest
	if err := json.Unmarshal(offered.Manifest, &manifest); err != nil || manifest.Serial != fetch.running {
		return false
	}
	return fetch.sign(lymrelease.Signed{Manifest: offered.Manifest, Signature: offered.Signature})
}

// receiveChunk appends the release chunk that body encodes to the fetch held's farm is asked for.
// A chunk no fetch waits for is dropped.
func (h *hub) receiveChunk(held *heldFarm, body []byte) {
	var chunk farmwire.ReleaseChunk
	if err := json.Unmarshal(body, &chunk); err != nil {
		netlog.Warn("farmlisten: a release chunk does not decode", "machine", held.farm.Machine, "err", err)
		return
	}
	h.mu.Lock()
	fetch := h.fetch
	h.mu.Unlock()
	if fetch == nil || fetch.held != held {
		return
	}
	fetch.add(chunk)
}

// errFetchNotSent says the request for a release did not reach the farm, because its connection broke.
var errFetchNotSent = errors.New("farmlisten: the release fetch was not sent")

// errNoSignedRelease says a farm answered a keeping fetch without the signed manifest, as one of an earlier build does.
var errNoSignedRelease = errors.New("farmlisten: the farm sent the release's parts without its signed manifest")

// releaseFetch spools the parts of one release as their chunks arrive, each into a temporary file named by its part.
type releaseFetch struct {
	held *heldFarm
	dir  string
	// keeping marks a fetch of the farm's running release to keep, which takes the signed manifest ahead of any chunk.
	// It is set before the fetch is asked for and never changes.
	keeping bool
	// running is the serial of the release a keeping fetch asks for, and the only one whose offer it takes as signed.
	running uint64
	// outcome takes nil once every part is whole, or why a chunk ended the fetch.
	outcome chan error

	// mu guards the fields below.
	mu sync.Mutex
	// pending are the parts that are not whole yet.
	pending map[string]*partSpool
	// ended is set once no further chunk is taken.
	ended bool
	// signed is the signed manifest a keeping fetch took, nil before it.
	signed *lymrelease.Signed
}

// partSpool is the file one part is spooled into, and how many bytes it holds.
type partSpool struct {
	file   *os.File
	length int64
}

// newReleaseFetch returns a fetch from held with an empty spool for every part, under the directory tempDir returns.
func newReleaseFetch(held *heldFarm, tempDir func() (string, error)) (*releaseFetch, error) {
	parent, err := tempDir()
	if err != nil {
		return nil, fmt.Errorf("farmlisten: make the release spool: %w", err)
	}
	dir, err := tempdir.Make(parent, "lym-release-fetch-*")
	if err != nil {
		return nil, fmt.Errorf("farmlisten: make the release spool: %w", err)
	}
	fetch := &releaseFetch{held: held, dir: dir, outcome: make(chan error, 1), pending: map[string]*partSpool{}}
	for _, part := range []string{farmwire.ReleasePartLym, farmwire.ReleasePartPlugin} {
		file, err := os.OpenFile(filepath.Join(dir, part), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			fetch.discard()
			return nil, fmt.Errorf("farmlisten: make the release spool: %w", err)
		}
		fetch.pending[part] = &partSpool{file: file}
	}
	return fetch, nil
}

// parts names the spooled files.
func (f *releaseFetch) parts() lymrelease.Parts {
	return lymrelease.Parts{
		Lym:    filepath.Join(f.dir, farmwire.ReleasePartLym),
		Plugin: filepath.Join(f.dir, farmwire.ReleasePartPlugin),
	}
}

// sign takes signed as the signed manifest of a keeping fetch, and reports whether it did.
// It takes one only before the fetch's first chunk.
func (f *releaseFetch) sign(signed lymrelease.Signed) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.keeping || f.ended || f.signed != nil {
		return false
	}
	f.signed = &signed
	return true
}

// signedRelease returns the signed manifest a keeping fetch took, and false while it took none.
func (f *releaseFetch) signedRelease() (lymrelease.Signed, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.signed == nil {
		return lymrelease.Signed{}, false
	}
	return *f.signed, true
}

// add appends chunk to its part.
// A chunk of no pending part, or one that does not start where its part ends, ends the fetch.
// So does one that would take its part past the size limit, and one of a keeping fetch that took no signed manifest.
func (f *releaseFetch) add(chunk farmwire.ReleaseChunk) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.ended {
		return
	}
	if f.keeping && f.signed == nil {
		f.end(errNoSignedRelease)
		return
	}
	spool := f.pending[chunk.Part]
	if spool == nil || chunk.Offset != spool.length {
		f.end(fmt.Errorf("farmlisten: a release chunk of part %q at offset %d does not fit", chunk.Part, chunk.Offset))
		return
	}
	if spool.length+int64(len(chunk.Data)) > farmwire.MaxReleasePartBytes {
		f.end(fmt.Errorf("farmlisten: release part %q passes %d bytes", chunk.Part, farmwire.MaxReleasePartBytes))
		return
	}
	written, err := spool.file.Write(chunk.Data)
	spool.length += int64(written)
	if err == nil && chunk.Last {
		delete(f.pending, chunk.Part)
		err = spool.file.Close()
	}
	if err != nil {
		f.end(fmt.Errorf("farmlisten: spool the release: %w", err))
		return
	}
	if len(f.pending) == 0 {
		f.end(nil)
	}
}

// end stops the fetch with outcome err; the caller holds mu.
func (f *releaseFetch) end(err error) {
	f.closeSpools()
	f.outcome <- err
}

// closeSpools takes no further chunk and closes the files still pending; the caller holds mu.
func (f *releaseFetch) closeSpools() {
	f.ended = true
	for _, spool := range f.pending {
		// An abandoned or already failed spool is removed, so what its close reports changes nothing.
		_ = spool.file.Close()
	}
}

// discard stops the fetch and removes its spool.
func (f *releaseFetch) discard() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.ended {
		f.closeSpools()
	}
	if err := os.RemoveAll(f.dir); err != nil {
		netlog.Warn("farmlisten: the release spool is not removed", "dir", f.dir, "err", err)
	}
}
