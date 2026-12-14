// update_test.go covers what the listener sends a farm whose build differs from the farm server binary beside its lym.
// The farm end is in the test.

package farmlisten_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/farmlisten"
	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/testkit/farmkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// greetAs dials address as a farm, says hello and reads the candidates the listener sends back.
func greetAs(t *testing.T, address string, hello farmwire.Hello) *farmwire.Conn {
	t.Helper()
	raw, err := net.Dial("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := farmwire.Handshake(context.Background(), raw, farmwire.RoleFarm, farmToken, rand.Reader, farmwire.DefaultTiming())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	if err := conn.Send(frameOf(farmwire.FrameHello, 0, hello)); err != nil {
		t.Fatal(err)
	}
	if frame, err := conn.Receive(); err != nil || frame.Type != farmwire.FrameCandidates {
		t.Fatalf("first frame = %+v, %v; want the candidates", frame, err)
	}
	return conn
}

// receiveBinary reads an UpdateRequest and the chunks after it from conn.
// It returns the SHA-256 asked for and the binary.
func receiveBinary(t *testing.T, conn *farmwire.Conn) (string, []byte) {
	t.Helper()
	frame, err := conn.Receive()
	if err != nil || frame.Type != farmwire.FrameUpdateRequest {
		t.Fatalf("frame after the candidates = %+v, %v; want an update request", frame, err)
	}
	var request farmwire.UpdateRequest
	if err := json.Unmarshal(frame.Body, &request); err != nil {
		t.Fatal(err)
	}
	var binary bytes.Buffer
	for {
		frame, err := conn.Receive()
		if err != nil || frame.Type != farmwire.FrameUpdateChunk {
			t.Fatalf("frame within the binary = %+v, %v; want a chunk", frame, err)
		}
		var chunk farmwire.UpdateChunk
		if err := json.Unmarshal(frame.Body, &chunk); err != nil {
			t.Fatal(err)
		}
		if chunk.Offset != int64(binary.Len()) {
			t.Fatalf("chunk offset = %d; want %d", chunk.Offset, binary.Len())
		}
		binary.Write(chunk.Data)
		if chunk.Last {
			return request.SHA256, binary.Bytes()
		}
	}
}

func TestAFarmIsSentTheFarmServerBinaryBesideLymWhenItsBuildDiffers(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	// Two whole chunks and a part of a third, so the chunks' offsets and the last one's mark are each read.
	binary := bytes.Repeat([]byte("lymfarm-"), farmwire.MaxChunkBytes/4+3)
	path := filepath.Join(t.TempDir(), "lymfarm")
	if err := os.WriteFile(path, binary, 0o755); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(binary)
	build := hex.EncodeToString(sum[:])
	start := func(t *testing.T, farmBinary string) (string, farmlisten.Paths) {
		t.Helper()
		paths := farmkit.ShortPaths(t)
		opts, _ := startOnFreePort(t, paths, func(opts *farmlisten.Options) { opts.FarmBinary = farmBinary })
		return opts.Addr, paths
	}
	helloOf := func(build string) farmwire.Hello {
		return farmwire.Hello{BuildID: build, Protocol: farmwire.ProtocolVersion, Slots: 1, Machine: "septim"}
	}
	downWith := func(cause string) func(farmlisten.State) bool {
		return func(s farmlisten.State) bool { return len(s.Farms) == 1 && strings.Contains(s.Farms[0].Down, cause) }
	}

	t.Run("AFarmOfAnotherBuildIsSentTheBinaryAndIsDownUntilItConnectsAgain", func(t *testing.T) {
		t.Parallel()
		address, paths := start(t, path)

		conn := greetAs(t, address, helloOf(strings.Repeat("0", 64)))

		asked, got := receiveBinary(t, conn)
		if asked != build || !bytes.Equal(got, binary) {
			t.Errorf("update = %s with %d bytes; want %s with the %d bytes of the binary", asked, len(got), build, len(binary))
		}
		record := waitState(t, paths, downWith("takes this hub's build once its active runs end"))
		if reason := record.DownReason(true); !strings.Contains(reason, "build "+build[:12]) {
			t.Errorf("DownReason() = %q; want it to name this hub's build", reason)
		}
	})

	t.Run("AFarmOfThisBuildIsSentTheProvision", func(t *testing.T) {
		t.Parallel()
		address, _ := start(t, path)

		conn := greetAs(t, address, helloOf(build))

		if frame, err := conn.Receive(); err != nil || frame.Type != farmwire.FrameProvision {
			t.Errorf("frame after the candidates = %+v, %v; want the Provision", frame, err)
		}
	})

	t.Run("ABinaryThatCannotBeReadKeepsTheFarmDownWithTheCause", func(t *testing.T) {
		t.Parallel()
		address, paths := start(t, filepath.Join(t.TempDir(), "missing"))

		greetAs(t, address, helloOf(build))

		waitState(t, paths, downWith("cannot read the lymfarm installed beside its lym"))
	})
}
