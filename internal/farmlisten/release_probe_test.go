// release_probe_test.go covers the install of an offered release over the real probe of its lym.
// The farm end is in the test.

package farmlisten_test

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/farmlisten"
	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/lymrelease"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// sendParts sends conn every part in chunks, each part's last one marked.
func sendParts(t *testing.T, conn *farmwire.Conn, parts map[string][]byte) {
	t.Helper()
	for part, content := range parts {
		for offset := 0; ; {
			end := min(offset+farmwire.MaxChunkBytes, len(content))
			last := end == len(content)
			send(t, conn, frameOf(farmwire.FrameReleaseChunk, 0, farmwire.ReleaseChunk{
				Part: part, Offset: int64(offset), Data: content[offset:end], Last: last,
			}))
			if last {
				break
			}
			offset = end
		}
	}
}

// probedReceiver is a receiver whose probe runs the new lym.
func probedReceiver(t *testing.T) receiver {
	t.Helper()
	r := newReceiver(t)
	r.machine.Probe = func(ctx context.Context, lym string) (string, error) {
		return lymrelease.RunProbe(ctx, lym, farmwire.UpdateProbeBound)
	}
	return r
}

// probedCommit returns the commit the lym binary's probe answers with.
func probedCommit(t *testing.T, lym string) string {
	t.Helper()
	stdout, stderr, code, err := lymbin.RunWithEnvSplit(lym, t.TempDir(), nil, time.Minute, lymrelease.ProbeGroup, lymrelease.ProbeVerb)
	if err != nil || code != 0 {
		t.Fatalf("the probe exited %d, %v: %s%s", code, err, stdout, stderr)
	}
	var answer map[string]any
	if err := json.Unmarshal([]byte(stdout), &answer); err != nil {
		t.Fatal(err)
	}
	commit, ok := answer[lymrelease.ProbeCommitKey].(string)
	if !ok {
		t.Fatalf("the probe answered %s; want a commit", stdout)
	}
	return commit
}

func TestAProbedReleaseIsInstalled(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	t.Run("AVerifiedOfferIsFetchedAndInstalled", func(t *testing.T) {
		t.Parallel()
		receiving := probedReceiver(t)
		listener := listenForReleases(t, receiving.machine)
		built := lymbin.Build(t)
		lym, err := os.ReadFile(built)
		if err != nil {
			t.Fatal(err)
		}
		manifest, parts := releaseOf(t, 7, probedCommit(t, built), lym)

		conn, fetches := listener.connect(t, farmwire.Hello{})
		send(t, conn, offerOf(t, receiving.signer, manifest))
		outcomeOf(t, fetches)
		sendParts(t, conn, parts)

		// The new lym is renamed in last, so the release is installed once it is.
		deadline := time.Now().Add(time.Minute)
		for ; ; time.Sleep(10 * time.Millisecond) {
			sum, err := lymrelease.FileSHA256(receiving.machine.Lym)
			if err != nil {
				t.Fatal(err)
			}
			if sum == manifest.LymSHA256 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("the release's lym was never installed")
			}
		}
		if got, err := os.ReadFile(receiving.machine.Lymfarm); err != nil || string(got) != "new lymfarm" {
			t.Errorf("the installed lymfarm holds %q, %v; want the release's", got, err)
		}
	})

	t.Run("AFailedProbeRefusesTheReleaseForThisAndLaterConnections", func(t *testing.T) {
		t.Parallel()
		receiving := probedReceiver(t)
		events := make(chan string, 1)
		listener := listenForReleases(t, receiving.machine, func(opts *farmlisten.Options) {
			opts.RecordEvent = func(what string) { events <- what }
		})
		manifest, parts := releaseOf(t, 7, "c0ffee", []byte("no executable"))

		conn, fetches := listener.connect(t, farmwire.Hello{})
		send(t, conn, offerOf(t, receiving.signer, manifest))
		outcomeOf(t, fetches)
		sendParts(t, conn, parts)

		if event := outcomeOf(t, events); !strings.Contains(event, "release 7 refused") {
			t.Errorf("RecordEvent(%q); want it to name the refused release 7", event)
		}
		record := waitState(t, listener.paths, releaseDownNaming("newer signed deploy"))
		if reason := record.DownReason(true); !strings.Contains(reason, "newer signed deploy") {
			t.Errorf("DownReason() = %q; want it to name a newer signed deploy", reason)
		}
		requireRefusal(t, outcomeOf(t, askLease(context.Background(), listener.paths.Socket)).err, "newer signed deploy")
		if refusal, found, err := lymrelease.ReadRefused(receiving.machine.Dirs); err != nil || !found || refusal.Serial != 7 {
			t.Errorf("ReadRefused() = %+v, %v, %v; want serial 7", refusal, found, err)
		}
		if got, err := os.ReadFile(receiving.machine.Lym); err != nil || string(got) != "old lym" {
			t.Errorf("the installed lym holds %q, %v; want the old one kept", got, err)
		}

		listener.disconnect(t, conn)
		listener.connect(t, farmwire.Hello{ReleaseRunning: 7})

		waitState(t, listener.paths, releaseDownNaming("newer signed deploy"))
	})
}
