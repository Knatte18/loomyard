// offer.go gives a caller the release the farm runs.
// It offers the signed manifest and sends the parts to a caller that fetches them.

package farmserve

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/lymrelease"
)

// offerRelease offers the caller the release the farm runs when its serial is above the one held names.
// A caller of a release key other than the pin is offered nothing.
// It sends aside, since a send can block on the peer.
func (c *connection) offerRelease(held farmwire.ReleaseHeld) {
	releases := c.dialer.updates.releases
	signed, manifest, runs := releases.running()
	if !runs || manifest.Serial <= held.Serial {
		return
	}
	if held.PublicKey != "" {
		pin, pinned, err := lymrelease.ReadPin(releaseDirs(releases.installDir))
		if err != nil || !pinned || base64.StdEncoding.EncodeToString(pin.PublicKey) != held.PublicKey {
			return
		}
	}
	offer := farmwire.ReleaseOffer{Manifest: signed.Manifest, Signature: signed.Signature}
	c.dialer.running.Go(func() { c.send(farmwire.FrameReleaseOffer, 0, offer) })
}

// sendRelease sends the caller the parts of the release body asks for, when it is the one the farm runs.
// The parts are the stored release's plugin tar and the server's own binary.
// It sends aside, since a send can block on the peer.
func (c *connection) sendRelease(body []byte) {
	var fetch farmwire.ReleaseFetch
	if err := json.Unmarshal(body, &fetch); err != nil {
		logger.Warn("farmserve: ignored a release fetch that does not decode", "hub", c.dialer.hub, "err", err)
		return
	}
	releases := c.dialer.updates.releases
	_, manifest, runs := releases.running()
	if !runs || manifest.Serial != fetch.Serial {
		logger.Warn("farmserve: ignored a fetch of a release the farm does not run", "hub", c.dialer.hub, "serial", fetch.Serial)
		return
	}
	tar := filepath.Join(releaseDirs(releases.installDir).ReleaseDir(), lymdirs.ReleasePluginTarFileName)
	c.dialer.running.Go(func() {
		err := c.sendReleasePart(farmwire.ReleasePartPlugin, tar)
		if err == nil {
			err = c.sendReleasePart(farmwire.ReleasePartLym, c.dialer.opts.RunnerBinary)
		}
		if err != nil {
			logger.Warn("farmserve: a caller got no whole release", "hub", c.dialer.hub, "serial", fetch.Serial, "err", err)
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
