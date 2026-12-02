// update.go sends a held farm this hub's farm server binary when the farm runs another build.

package farmlisten

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/logger"
)

// shortBuildDigits is how many hex digits of a build id a message names.
const shortBuildDigits = 12

// update sends held's farm the farm server binary FarmBinary names when hello names another build id.
// It reads that binary's build id at each call, so a rebuilt one is sent at the farm's next connection.
// It reports whether the farm is then sent no Provision: it is updated, or the binary cannot be read.
// The held farm is down for this hub meanwhile, with the cause.
// An empty FarmBinary sends nothing.
func (h *hub) update(held *heldFarm, hello farmwire.Hello) bool {
	if h.opts.FarmBinary == "" {
		return false
	}
	binary, err := os.Open(h.opts.FarmBinary)
	build := ""
	if err == nil {
		defer binary.Close()
		build, err = digestOf(binary)
	}
	if err != nil {
		h.markDown(held, fmt.Sprintf("this hub cannot read the lymfarm installed beside its lym: %v; "+
			"way forward: run `go run ./tools/deploy` in lym's repository", err))
		return true
	}
	if build == hello.BuildID {
		return false
	}
	h.markDown(held, fmt.Sprintf("the farm runs lymfarm build %s and this hub's is build %s; "+
		"way forward: the farm takes this hub's build once its active runs end, and then connects again",
		shortBuild(hello.BuildID), shortBuild(build)))
	logger.Info("farmlisten: sending a farm this hub's farm server binary", "machine", held.farm.Machine, "build", build)
	if err := sendBinary(held.conn, binary, build); err != nil {
		logger.Warn("farmlisten: a farm got no whole farm server binary, and its connection is closed",
			"machine", held.farm.Machine, "err", err)
		held.conn.Close()
	}
	return true
}

// markDown records cause as why held's farm takes no run of this hub.
func (h *hub) markDown(held *heldFarm, cause string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	held.farm.Down = cause
	if h.held == held {
		h.record.Farms = []Farm{held.farm}
		h.writeRecord()
	}
}

// digestOf returns the SHA-256 in hex of what file holds from its current offset on.
func digestOf(file *os.File) (string, error) {
	digest := sha256.New()
	if _, err := io.Copy(digest, file); err != nil {
		return "", fmt.Errorf("farmlisten: read the farm server binary: %w", err)
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}

// sendBinary sends conn an UpdateRequest naming build, and then binary from its start in UpdateChunk frames.
// The last chunk is marked; an empty binary is one empty chunk.
func sendBinary(conn *farmwire.Conn, binary *os.File, build string) error {
	if err := sendMessage(conn, farmwire.FrameUpdateRequest, farmwire.UpdateRequest{SHA256: build}); err != nil {
		return err
	}
	info, err := binary.Stat()
	if err != nil {
		return fmt.Errorf("farmlisten: read the farm server binary: %w", err)
	}
	if _, err := binary.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("farmlisten: read the farm server binary: %w", err)
	}
	size := info.Size()
	piece := make([]byte, farmwire.MaxChunkBytes)
	for offset := int64(0); ; {
		n, err := io.ReadFull(binary, piece[:min(int64(len(piece)), size-offset)])
		if err != nil {
			return fmt.Errorf("farmlisten: read the farm server binary: %w", err)
		}
		last := offset+int64(n) == size
		if err := sendMessage(conn, farmwire.FrameUpdateChunk, farmwire.UpdateChunk{Offset: offset, Data: piece[:n], Last: last}); err != nil {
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
