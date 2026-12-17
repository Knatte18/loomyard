// update_integration_linux_test.go drives the updater over an update whose last step fails on the farm machine.

package farmserve

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/testkit/netkit"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

// storeOnFarm pins the release machines' key in installDir and stores there a release with serial of the binary at lym.
func storeOnFarm(t *testing.T, installDir, lym string, serial uint64) {
	t.Helper()
	signer := netkit.Signer(1)
	pinRelease(t, installDir, signer)
	ref, tar := netkit.Plugin(t, "the plugin of the release")
	farm := lymrelease.Machine{Dirs: releaseDirs(installDir)}
	netkit.Hold(t, farm, netkit.Release(t, signer, serial, "c0ffee", lym, ref, tar), tar)
}

// releaseOfScript returns the script at path as a pushed release with serial that arrived whole and checked.
// Its plugin spool is in installDir.
func releaseOfScript(t *testing.T, installDir, path string, serial uint64) *incomingRelease {
	t.Helper()
	signer := netkit.Signer(1)
	ref, pluginTar := netkit.Plugin(t, "plugin")
	signed := netkit.Release(t, signer, serial, "commit", path, ref, pluginTar)
	manifest, err := lymrelease.Verify(signed, signer.Public().(ed25519.PublicKey), lymrelease.ThisPlatform())
	mustDo(t, err)
	tarPath := filepath.Join(installDir, netdirs.FarmUpdatePrefix+"plugin")
	mustDo(t, os.WriteFile(tarPath, pluginTar, 0o600))
	return &incomingRelease{signed: signed, manifest: manifest, tarPath: tarPath, whole: true}
}

// TestACallerWhoseUpdateTheFarmCannotPutInPlaceIsClosedWhenTheRefusalLifts runs a real probe, a script that passes it,
// so the update reaches the renames that fail on the farm machine.
// The received binary is held open for writing through the probe's first five starts.
// A child forked meanwhile holds it so on a loaded machine.
// The update survives those refusals, with waits between the starts that grow to a second.
func TestACallerWhoseUpdateTheFarmCannotPutInPlaceIsClosedWhenTheRefusalLifts(t *testing.T) {
	tiercheck.Require(t, 1)
	t.Parallel()
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	installDir := t.TempDir()
	u := updaterIn(t, installDir)
	u.opts.Now = func() time.Time { return now }
	// A directory at the installed server's path fails the step that puts the update in place.
	// The server's own binary is kept as the previous one by then.
	u.opts.RunnerBinary = filepath.Join(installDir, "own-lymfarm")
	mustDo(t, os.WriteFile(u.opts.RunnerBinary, []byte("own lym"), 0o600))
	mustDo(t, os.MkdirAll(filepath.Join(installDir, netdirs.FarmServerName, "blocking"), 0o700))
	// An earlier release and its binary are kept, which the failed swap must leave.
	storeRelease(t, previousReleaseDir(installDir), netkit.Signer(1), 3, "earlier lym")
	previous := filepath.Join(installDir, netdirs.FarmPreviousServerName)
	mustDo(t, os.WriteFile(previous, []byte("earlier lym"), 0o600))
	// The farm runs a release of its own, whose record the swap copies before the rename fails.
	ownLym := filepath.Join(t.TempDir(), "lym")
	mustDo(t, os.WriteFile(ownLym, []byte("own lym"), 0o600))
	storeOnFarm(t, installDir, ownLym, 1)
	ownID, err := lymrelease.FileSHA256(ownLym)
	mustDo(t, err)
	u.releases = newReleaseStore(installDir, ownID)
	script := scriptRunner(t, "echo "+strconv.Itoa(u.opts.HandshakeVersion))
	binary, err := os.ReadFile(script)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(binary)
	release := releaseOfScript(t, installDir, script, 2)
	farmEnd, callerEnd := callerPair(t)
	c := connectionOn(farmEnd, &machine{toolchains: t.TempDir()})
	c.dialer.updates = u
	c.dialer.opts.Now = u.opts.Now
	lifted, waits := make(chan time.Time), make(chan time.Duration, 1)
	c.dialer.opts.After = func(wait time.Duration) <-chan time.Time {
		waits <- wait
		return lifted
	}
	closed := closedBy(callerEnd)
	p, refusal := u.begin(c, hex.EncodeToString(digest[:]))
	if p == nil {
		t.Fatalf("begin() refused: %q; want the update taken", refusal)
	}
	u.mu.Lock()
	p.release = release
	u.mu.Unlock()
	body, err := json.Marshal(farmwire.UpdateChunk{Offset: 0, Data: binary, Last: true})
	if err != nil {
		t.Fatal(err)
	}
	writer, err := os.OpenFile(p.path, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = writer.Close() })
	const heldStarts = 5
	var held []time.Duration
	released := make(chan []time.Duration, 1)
	u.opts.After = func(wait time.Duration) <-chan time.Time {
		if len(held) == heldStarts {
			// A child another test forked while the writer was open may hold the file a while longer.
			return time.After(wait)
		}
		held = append(held, wait)
		if len(held) == heldStarts {
			_ = writer.Close()
			released <- held
		}
		elapsed := make(chan time.Time, 1)
		elapsed <- now
		return elapsed
	}

	u.receive(p, body)

	want := []time.Duration{100 * time.Millisecond, 200 * time.Millisecond, 400 * time.Millisecond, 800 * time.Millisecond, time.Second}
	if got := awaited(t, released, "fifth new start of the busy probe"); !slices.Equal(got, want) {
		t.Errorf("waits before the probe's new starts = %v; want %v", got, want)
	}
	if wait := awaited(t, waits, "wait for the refusal to lift"); wait != updateRetryAfter {
		t.Errorf("wait for the refusal to lift = %v; want %v", wait, updateRetryAfter)
	}
	kept, err := os.ReadFile(previous)
	if got := storedSerial(t, previousReleaseDir(installDir)); err != nil || string(kept) != "earlier lym" || got != 3 {
		t.Errorf("previous binary = %q, %v, its release's serial %d; want the earlier one and 3", kept, err, got)
	}
	select {
	case <-closed:
		t.Fatal("the caller's connection closed before the refusal lifted; want it open")
	default:
	}
	lifted <- now.Add(updateRetryAfter)
	awaited(t, closed, "close of the caller's connection")
}
