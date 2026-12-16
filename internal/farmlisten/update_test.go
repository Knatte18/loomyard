// update_test.go covers what the listener sends two kinds of farm.
// One takes releases, and the other runs a build that differs from the hub's lym.
// The farm end is in the test, and the releases are those of releasekit.

package farmlisten_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/farmlisten"
	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/lymrelease"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/testkit/farmkit"
	"github.com/Knatte18/loomyard/internal/testkit/releasekit"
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
	if frame, err := farmkit.Receive(t, conn); err != nil || frame.Type != farmwire.FrameCandidates {
		t.Fatalf("first frame = %+v, %v; want the candidates", frame, err)
	}
	return conn
}

// receiveMessage reads the next frame of conn, which must be of frameType, and returns the message it holds.
func receiveMessage[M any](t *testing.T, conn *farmwire.Conn, frameType farmwire.FrameType) M {
	t.Helper()
	frame, err := farmkit.Receive(t, conn)
	if err != nil || frame.Type != frameType {
		t.Fatalf("frame = type %d, %v; want type %d", frame.Type, err, frameType)
	}
	var message M
	if err := json.Unmarshal(frame.Body, &message); err != nil {
		t.Fatal(err)
	}
	return message
}

// receiveBinary reads an UpdateRequest and the chunks after it from conn.
// It returns the SHA-256 asked for and the binary.
func receiveBinary(t *testing.T, conn *farmwire.Conn) (string, []byte) {
	t.Helper()
	request := receiveMessage[farmwire.UpdateRequest](t, conn, farmwire.FrameUpdateRequest)
	var binary bytes.Buffer
	for {
		chunk := receiveMessage[farmwire.UpdateChunk](t, conn, farmwire.FrameUpdateChunk)
		if chunk.Offset != int64(binary.Len()) {
			t.Fatalf("chunk offset = %d; want %d", chunk.Offset, binary.Len())
		}
		binary.Write(chunk.Data)
		if chunk.Last {
			return request.SHA256, binary.Bytes()
		}
	}
}

// receivePush reads a ReleaseHeld from conn and then the push that follows it.
// It reads until lym's last chunk or the connection's end.
// It returns the report and the bytes of the plugin tar and of lym, both nil when nothing follows the report.
// A non-nil afterPlugin is called once the plugin tar is whole.
func receivePush(t *testing.T, conn *farmwire.Conn, afterPlugin func()) (farmwire.ReleaseHeld, []byte, []byte) {
	t.Helper()
	held := receiveMessage[farmwire.ReleaseHeld](t, conn, farmwire.FrameReleaseHeld)
	var plugin, lym []byte
	for {
		frame, err := farmkit.Receive(t, conn)
		if err != nil {
			return held, plugin, lym
		}
		switch frame.Type {
		case farmwire.FrameReleasePush:
		case farmwire.FrameReleasePushChunk:
			var chunk farmwire.ReleaseChunk
			if err := json.Unmarshal(frame.Body, &chunk); err != nil {
				t.Fatal(err)
			}
			if chunk.Part != farmwire.ReleasePartPlugin || chunk.Offset != int64(len(plugin)) {
				t.Fatalf("push chunk = part %q at %d; want the plugin at %d", chunk.Part, chunk.Offset, len(plugin))
			}
			plugin = append(plugin, chunk.Data...)
			if chunk.Last && afterPlugin != nil {
				afterPlugin()
			}
		case farmwire.FrameUpdateChunk:
			var chunk farmwire.UpdateChunk
			if err := json.Unmarshal(frame.Body, &chunk); err != nil {
				t.Fatal(err)
			}
			if chunk.Offset != int64(len(lym)) {
				t.Fatalf("lym chunk offset = %d; want %d", chunk.Offset, len(lym))
			}
			lym = append(lym, chunk.Data...)
			if chunk.Last {
				return held, plugin, lym
			}
		default:
			t.Fatalf("frame within the push = type %d; want a part of a release", frame.Type)
		}
	}
}

func TestAListenerReportsItsReleaseAndPushesOnlyAVerifiedNewerOne(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	// Two whole chunks and a part of a third, so the chunks' offsets and the last one's mark are each read.
	binary := bytes.Repeat([]byte("lymfarm-"), farmwire.MaxChunkBytes/4+3)
	path := filepath.Join(t.TempDir(), "lym")
	if err := os.WriteFile(path, binary, 0o755); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(binary)
	build := hex.EncodeToString(sum[:])
	otherBuild := strings.Repeat("0", 64)
	signer, other := releasekit.Signer(1), releasekit.Signer(2)
	keyOf := func(key ed25519.PrivateKey) string {
		return lymrelease.EncodeKey(key.Public().(ed25519.PublicKey))
	}
	name, err := machinename.Name()
	if err != nil {
		t.Fatal(err)
	}

	// receiving returns a machine and the plugin tar of the release it holds.
	// The machine pins signer, and the release is serial 5 of the binary.
	receiving := func(t *testing.T) (lymrelease.Machine, []byte) {
		t.Helper()
		machine := releasekit.Machine(t, path)
		releasekit.Pin(t, machine, signer)
		ref, tar := releasekit.Plugin(t, "the plugin of the release")
		releasekit.Hold(t, machine, releasekit.Release(t, signer, 5, "c0ffee", path, ref, tar), tar)
		return machine, tar
	}
	start := func(t *testing.T, farmBinary string, machine *lymrelease.Machine) (farmlisten.Options, func()) {
		t.Helper()
		return startOnFreePort(t, farmkit.ShortPaths(t), func(opts *farmlisten.Options) {
			opts.FarmBinary, opts.Release = farmBinary, machine
		})
	}
	helloOf := func(build string) farmwire.Hello {
		return farmwire.Hello{BuildID: build, Protocol: farmwire.ProtocolVersion, Slots: 1, Machine: "septim"}
	}
	releasesHello := func(build string, running uint64) farmwire.Hello {
		hello := helloOf(build)
		hello.Releases, hello.ReleaseRunning = true, running
		return hello
	}
	buildDownNaming := func(causes ...string) func(farmlisten.State) bool {
		return func(s farmlisten.State) bool {
			if len(s.Farms) != 1 {
				return false
			}
			for _, cause := range causes {
				if !strings.Contains(s.Farms[0].BuildDown, cause) {
					return false
				}
			}
			return true
		}
	}
	// requireNothingPushed stops the listener, so the frames that follow its report are all there are.
	requireNothingPushed := func(t *testing.T, conn *farmwire.Conn, stop func(), serial uint64) {
		t.Helper()
		stop()
		held, plugin, lym := receivePush(t, conn, nil)
		if held.Serial != serial || plugin != nil || lym != nil {
			t.Errorf("report = %+v with %d plugin and %d lym bytes; want serial %d and no push", held, len(plugin), len(lym), serial)
		}
	}

	t.Run("AFarmThatTakesNoReleasesIsSentTheHeldReleasesLym", func(t *testing.T) {
		t.Parallel()
		machine, _ := receiving(t)
		opts, _ := start(t, path, &machine)

		conn := greetAs(t, opts.Addr, helloOf(otherBuild))

		asked, got := receiveBinary(t, conn)
		if asked != build || !bytes.Equal(got, binary) {
			t.Errorf("update = %s with %d bytes; want %s with the %d bytes of the binary", asked, len(got), build, len(binary))
		}
		record := waitState(t, opts.Paths, func(s farmlisten.State) bool {
			return len(s.Farms) == 1 && strings.Contains(s.Farms[0].Down, "of this machine's release once its active runs end")
		})
		if reason := record.DownReason(true); !strings.Contains(reason, "build "+build[:12]) {
			t.Errorf("DownReason() = %q; want it to name this hub's build", reason)
		}
	})

	sentNothing := []struct {
		name    string
		machine func(t *testing.T) lymrelease.Machine
		lacking string
	}{
		{
			"AFarmThatTakesNoReleasesIsSentNothingWithoutOne",
			func(t *testing.T) lymrelease.Machine { return releasekit.Machine(t, path) },
			"this machine holds no verified release",
		},
		{
			"AFarmThatTakesNoReleasesIsSentNothingByADevBuild",
			func(t *testing.T) lymrelease.Machine {
				machine, _ := receiving(t)
				machine.Production = false
				return machine
			},
			"dev build",
		},
	}
	for _, tt := range sentNothing {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			machine := tt.machine(t)
			opts, stop := start(t, path, &machine)

			conn := greetAs(t, opts.Addr, helloOf(otherBuild))

			waitState(t, opts.Paths, buildDownNaming("build "+otherBuild[:12], "build "+build[:12], tt.lacking))
			stop()
			if frame, err := farmkit.Receive(t, conn); err == nil {
				t.Errorf("frame after the candidates = type %d; want none", frame.Type)
			}
		})
	}

	t.Run("AFarmRunningAnOlderReleaseIsPushedTheHeldOne", func(t *testing.T) {
		t.Parallel()
		machine, tar := receiving(t)
		opts, _ := start(t, path, &machine)

		conn := greetAs(t, opts.Addr, releasesHello(otherBuild, 3))

		held, plugin, lym := receivePush(t, conn, nil)
		if want := (farmwire.ReleaseHeld{Machine: name, PublicKey: keyOf(signer), Serial: 5}); held != want {
			t.Errorf("report = %+v; want %+v", held, want)
		}
		if !bytes.Equal(plugin, tar) || !bytes.Equal(lym, binary) {
			t.Errorf("push = %d plugin and %d lym bytes; want the release's %d and %d", len(plugin), len(lym), len(tar), len(binary))
		}
	})

	t.Run("AFarmThatRunsTheReleasesLymIsPushedTheReleaseWithoutIt", func(t *testing.T) {
		t.Parallel()
		machine, tar := receiving(t)
		opts, stop := start(t, path, &machine)

		conn := greetAs(t, opts.Addr, releasesHello(build, 0))

		_, plugin, lym := receivePush(t, conn, stop)
		if !bytes.Equal(plugin, tar) || lym != nil {
			t.Errorf("push = %d plugin and %d lym bytes; want the release's %d and none", len(plugin), len(lym), len(tar))
		}
	})

	t.Run("ARefusedReleaseIsNotPushedAndTheRefusalIsNamed", func(t *testing.T) {
		t.Parallel()
		machine, _ := receiving(t)
		opts, stop := start(t, path, &machine)
		hello := releasesHello(otherBuild, 3)
		hello.ReleaseRefused = []uint64{5}
		hello.ReleaseRefusals = []farmwire.ReleaseRefusal{{Serial: 5, Build: build, Cause: "the probe crashed"}}

		conn := greetAs(t, opts.Addr, hello)

		record := waitState(t, opts.Paths, buildDownNaming("build "+build[:12]))
		if got := record.Farms[0].ReleaseDown; !strings.Contains(got, "septim refused release 5: the probe crashed") {
			t.Errorf("ReleaseDown = %q; want the farm's refusal with its cause", got)
		}
		requireNothingPushed(t, conn, stop, 5)
	})

	t.Run("AFarmThatPinsAnotherKeyIsPushedNothingAndBothKeysAreNamed", func(t *testing.T) {
		t.Parallel()
		machine, _ := receiving(t)
		opts, stop := start(t, path, &machine)
		hello := releasesHello(otherBuild, 0)
		hello.ReleasePin, hello.ReleasePinMachine = keyOf(other), "vault"

		conn := greetAs(t, opts.Addr, hello)

		receiveMessage[farmwire.ReleaseHeld](t, conn, farmwire.FrameReleaseHeld)
		waitState(t, opts.Paths, buildDownNaming("build "+build[:12]))
		// The offer of a newer release the machine trusts clears its release cause before the fetch is asked for.
		// Its lym differs from the installed one, so the machine is to install it.
		newerLym := filepath.Join(t.TempDir(), "lym")
		if err := os.WriteFile(newerLym, []byte("a newer lym"), 0o755); err != nil {
			t.Fatal(err)
		}
		ref, tar := releasekit.Plugin(t, "a newer plugin")
		newer := releasekit.Release(t, signer, 9, "c0ffee", newerLym, ref, tar)
		send(t, conn, frameOf(farmwire.FrameReleaseOffer, 0, farmwire.ReleaseOffer{Manifest: newer.Manifest, Signature: newer.Signature}))
		receiveMessage[farmwire.ReleaseFetch](t, conn, farmwire.FrameReleaseFetch)
		record := waitState(t, opts.Paths, func(s farmlisten.State) bool { return len(s.Farms) == 1 })
		for _, want := range []string{keyOf(other), keyOf(signer), "vault", "lym gate farm start --repin"} {
			if got := record.Farms[0].ReleaseDown; !strings.Contains(got, want) {
				t.Errorf("ReleaseDown = %q; want it to name %q", got, want)
			}
		}
		stop()
		if frame, err := farmkit.Receive(t, conn); err == nil {
			t.Errorf("frame after the fetch = type %d; want no push", frame.Type)
		}
	})

	t.Run("ARepinMarkIsSentUntilAHelloNamesTheKeyAsPinned", func(t *testing.T) {
		t.Parallel()
		machine := releasekit.Machine(t, path)
		releasekit.OwnKey(t, machine, signer)
		opts, _ := start(t, path, &machine)
		if err := os.MkdirAll(filepath.Dir(opts.Paths.Repin), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(opts.Paths.Repin, nil, 0o600); err != nil {
			t.Fatal(err)
		}

		conn := greetAs(t, opts.Addr, releasesHello(build, 0))

		asked := receiveMessage[farmwire.Repin](t, conn, farmwire.FrameRepin)
		if want := (farmwire.Repin{Machine: name, PublicKey: keyOf(signer)}); asked != want {
			t.Errorf("repin = %+v; want %+v", asked, want)
		}
		receiveMessage[farmwire.ReleaseHeld](t, conn, farmwire.FrameReleaseHeld)
		conn.Close()
		waitState(t, opts.Paths, func(s farmlisten.State) bool { return len(s.Farms) == 0 })
		pinned := releasesHello(build, 0)
		pinned.ReleasePin = keyOf(signer)
		conn = greetAs(t, opts.Addr, pinned)
		receiveMessage[farmwire.ReleaseHeld](t, conn, farmwire.FrameReleaseHeld)
		if _, err := os.Stat(opts.Paths.Repin); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("Stat(repin mark) error = %v; want the mark removed", err)
		}
	})

	askedRepins := []struct {
		name, pinned string
		wantMark     bool
	}{
		{"AnAskedRepinReachesTheHeldFarm", keyOf(other), true},
		{"AnAskedRepinOfThePinnedKeyIsSentAndRemovesTheMark", keyOf(signer), false},
		{"AnAskedRepinOfAFarmThatNamedNoPinRemovesTheMark", "", false},
	}
	for _, tt := range askedRepins {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			machine := releasekit.Machine(t, path)
			releasekit.OwnKey(t, machine, signer)
			opts, _ := start(t, path, &machine)
			hello := releasesHello(build, 0)
			hello.ReleasePin = tt.pinned
			conn := greetAs(t, opts.Addr, hello)
			receiveMessage[farmwire.ReleaseHeld](t, conn, farmwire.FrameReleaseHeld)
			receiveMessage[farmwire.Provision](t, conn, farmwire.FrameProvision)

			if err := farmlisten.MarkRepin(opts.Paths); err != nil {
				t.Fatal(err)
			}
			if err := farmlisten.AskRepin(context.Background(), opts.Paths); err != nil {
				t.Fatal(err)
			}

			asked := receiveMessage[farmwire.Repin](t, conn, farmwire.FrameRepin)
			if want := (farmwire.Repin{Machine: name, PublicKey: keyOf(signer)}); asked != want {
				t.Errorf("repin = %+v; want %+v", asked, want)
			}
			if _, err := os.Stat(opts.Paths.Repin); (err == nil) != tt.wantMark {
				t.Errorf("Stat(repin mark) error = %v; want the mark kept %v", err, tt.wantMark)
			}
		})
	}

	t.Run("ADevBuildPushesNothingAndIsNamed", func(t *testing.T) {
		t.Parallel()
		machine, _ := receiving(t)
		machine.Production = false
		opts, stop := start(t, path, &machine)

		conn := greetAs(t, opts.Addr, releasesHello(otherBuild, 0))

		waitState(t, opts.Paths, buildDownNaming("dev build"))
		requireNothingPushed(t, conn, stop, 5)
	})

	t.Run("AFarmOfThisBuildIsSentTheProvision", func(t *testing.T) {
		t.Parallel()
		opts, _ := start(t, path, nil)

		conn := greetAs(t, opts.Addr, releasesHello(build, 0))

		held := receiveMessage[farmwire.ReleaseHeld](t, conn, farmwire.FrameReleaseHeld)
		if want := (farmwire.ReleaseHeld{Machine: name}); held != want {
			t.Errorf("report = %+v; want %+v", held, want)
		}
		if frame, err := farmkit.Receive(t, conn); err != nil || frame.Type != farmwire.FrameProvision {
			t.Errorf("frame after the report = %+v, %v; want the Provision", frame, err)
		}
	})

	t.Run("ABinaryThatCannotBeReadKeepsTheFarmDownWithTheCause", func(t *testing.T) {
		t.Parallel()
		opts, _ := start(t, filepath.Join(t.TempDir(), "missing"), nil)

		greetAs(t, opts.Addr, helloOf(build))

		waitState(t, opts.Paths, func(s farmlisten.State) bool {
			return len(s.Farms) == 1 && strings.Contains(s.Farms[0].Down, "cannot read its own lym binary")
		})
	})

	t.Run("TheRecordedPluginReadsAsInstalled", func(t *testing.T) {
		t.Parallel()
		home := t.TempDir()
		ref, _ := releasekit.Plugin(t, "unused")

		releasekit.RecordPlugin(t, home)

		if installed, err := lymrelease.PluginInstalled(home, ref); err != nil || !installed {
			t.Errorf("PluginInstalled(%+v) = %v, %v; want true", ref, installed, err)
		}
	})
}
