// offer.go gives a caller the release the farm runs.
// It offers the signed manifest and sends the parts to a caller that fetches them.

package farmserve

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/netlog"
)

// offerRelease offers the caller the release the farm runs when its serial is above the one held names.
// A caller of a release key other than the trusted one is offered nothing.
// It does not wait for the send, since a send can block on the peer.
func (c *connection) offerRelease(held farmwire.ReleaseHeld) {
	releases := c.served.updates.releases
	signed, manifest, runs := releases.running()
	if !runs || manifest.Serial <= held.Serial {
		return
	}
	if held.PublicKey != "" {
		key, trusting, err := releases.trusted()
		if err != nil || !trusting || lymrelease.EncodeKey(key) != held.PublicKey {
			return
		}
	}
	c.mu.Lock()
	c.offered = manifest.Serial
	c.mu.Unlock()
	offer := farmwire.ReleaseOffer{Manifest: signed.Manifest, Signature: signed.Signature}
	c.served.running.Go(func() { c.send(farmwire.FrameReleaseOffer, 0, offer) })
}

// sendRelease sends the caller the parts of the release body asks for, when it is the one the farm runs.
// The parts are the stored release's plugin tar and the server's own binary.
// A caller that was not offered that release is sent its offer ahead of the parts,
// so a caller that keeps the release gets its signed manifest.
// It does not wait for the send, since a send can block on the peer.
func (c *connection) sendRelease(body []byte) {
	var fetch farmwire.ReleaseFetch
	if err := json.Unmarshal(body, &fetch); err != nil {
		netlog.Warn("farmserve: ignored a release fetch that does not decode", "hub", c.served.hub, "err", err)
		return
	}
	releases := c.served.updates.releases
	signed, manifest, runs := releases.running()
	if !runs || manifest.Serial != fetch.Serial {
		netlog.Warn("farmserve: ignored a fetch of a release the farm does not run", "hub", c.served.hub, "serial", fetch.Serial)
		return
	}
	c.mu.Lock()
	unoffered := c.offered != fetch.Serial
	c.offered = fetch.Serial
	c.mu.Unlock()
	offer := farmwire.ReleaseOffer{Manifest: signed.Manifest, Signature: signed.Signature}
	tar := filepath.Join(releases.dirs().ReleaseDir(), netdirs.ReleasePluginTarFileName)
	c.served.running.Go(func() {
		if unoffered {
			c.send(farmwire.FrameReleaseOffer, 0, offer)
		}
		err := c.sendReleasePart(farmwire.ReleasePartPlugin, tar)
		if err == nil {
			err = c.sendReleasePart(farmwire.ReleasePartLym, c.served.opts.RunnerBinary)
		}
		if err != nil {
			netlog.Warn("farmserve: a caller got no whole release", "hub", c.served.hub, "serial", fetch.Serial, "err", err)
		}
	})
}

// sendReleasePart sends the file at path as the release part named part.
// Its chunks go in order from offset 0, the last one marked.
func (c *connection) sendReleasePart(part, path string) error {
	file, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("farmserve: read the release: %w", err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return fmt.Errorf("farmserve: read the release: %w", err)
	}
	size := info.Size()
	piece := make([]byte, farmwire.MaxChunkBytes)
	for offset := int64(0); ; {
		n, err := io.ReadFull(file, piece[:min(int64(len(piece)), size-offset)])
		if err != nil {
			return fmt.Errorf("farmserve: read the release: %w", err)
		}
		last := offset+int64(n) == size
		body, err := json.Marshal(farmwire.ReleaseChunk{Part: part, Offset: offset, Data: piece[:n], Last: last})
		if err != nil {
			panic(err)
		}
		if err := c.conn.Send(farmwire.Frame{Type: farmwire.FrameReleaseChunk, Body: body}); err != nil {
			return fmt.Errorf("farmserve: send the release: %w", err)
		}
		if last {
			return nil
		}
		offset += int64(n)
	}
}
