// shortnamebinding_clone_integration_test.go checks CloneHub's shortname rule end to end on local bare-repo fixtures.
// A fresh bind's record lands on weft:main beside .lym-warp.
// A later clone derives the record, and a shortname breaking the grammar or disagreeing with it is refused.
// The fixture helpers are reused from clone_adopt_test.go.

package fabricengine_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestCloneHub_ShortnameRecordLifecycle walks one repo through its shortname record.
// The record is made at the first clone and committed on weft:main.
// A second clone derives it, a --reset re-clone keeps it, and a grammar-breaking or different shortname is refused.
// A --reset refusal leaves the existing hub in place.
func TestCloneHub_ShortnameRecordLifecycle(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	fixtures := t.TempDir()
	warpBare := makeBareRemote(t, fixtures, "life-warp")
	weftBare := makeEmptyBareRemote(t, fixtures, "life-weft")
	weftURL := filepath.ToSlash(weftBare)

	firstParent := t.TempDir()
	first, err := fabricengine.CloneHub(firstParent, fabriclayout.CloneOptions{
		WeftURL:   weftURL,
		WarpURL:   filepath.ToSlash(warpBare),
		Shortname: "tst",
	})
	if err != nil {
		t.Fatalf("first CloneHub() error = %v; want nil", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(first.HubPath) })
	// The clone writes its records on the board and leaves the commit to its caller.
	if _, _, err := fabricengine.NewBolt(first.BoardDir).Commit("fabric clone: record repo-wide config", fabricengine.SyncOptions{}); err != nil {
		t.Fatalf("commit the first clone's records: %v", err)
	}
	// A reset refuses a hub holding records commits origin lacks, so origin takes them first.
	gitkit.Git(t, filepath.Join(first.HubPath, "life-warp-weft"), "push", "-q", "origin", "--all")
	if first.Shortname != "tst" || !first.ShortnameRecorded {
		t.Errorf("first clone Shortname = %q, ShortnameRecorded = %v; want %q, true", first.Shortname, first.ShortnameRecorded, "tst")
	}
	if got := gitOutput(t, weftBare, "show", "main:"+fabriclayout.ShortnameFileName); got != "tst" {
		t.Errorf("weft:main %s = %q; want %q", fabriclayout.ShortnameFileName, got, "tst")
	}

	t.Run("SecondCloneDerivesShortname", func(t *testing.T) {
		t.Parallel()

		parent := t.TempDir()
		res, err := fabricengine.CloneHub(parent, fabriclayout.CloneOptions{WeftURL: weftURL})
		if err != nil {
			t.Fatalf("CloneHub() error = %v; want nil", err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(res.HubPath) })
		if res.Shortname != "tst" || res.ShortnameRecorded || res.Warning != "" {
			t.Errorf("Shortname = %q, ShortnameRecorded = %v, Warning = %q; want %q, false, empty", res.Shortname, res.ShortnameRecorded, res.Warning, "tst")
		}
	})

	t.Run("InvalidShortnameRefuses", func(t *testing.T) {
		t.Parallel()

		_, err := fabricengine.CloneHub(t.TempDir(), fabriclayout.CloneOptions{WeftURL: weftURL, WarpURL: filepath.ToSlash(warpBare), Shortname: "L"})
		if err == nil || !strings.Contains(err.Error(), `shortname "L" is invalid`) {
			t.Errorf("CloneHub() with a grammar-breaking shortname error = %v; want the invalid-shortname refusal", err)
		}
	})

	// This subtest and ResetKeepsRecord do not call t.Parallel:
	// they share the one existing hub (firstParent and first) and run in order;
	// ResetKeepsRecord tears that hub down and rebuilds it.
	t.Run("ResetWithDisagreeingShortnameKeepsHub", func(t *testing.T) {
		_, err := fabricengine.CloneHub(firstParent, fabriclayout.CloneOptions{
			WeftURL:   weftURL,
			WarpURL:   filepath.ToSlash(warpBare),
			Shortname: "other",
			Reset:     true,
		})
		if err == nil {
			t.Fatal("CloneHub(Reset) with a disagreeing shortname = nil error; want a refusal")
		}
		if !strings.Contains(err.Error(), `"tst"`) {
			t.Errorf("CloneHub(Reset) error = %q; want it to name the recorded shortname", err.Error())
		}
		if shortname, found := fabricengine.ReadShortname(first.BoardDir); !found || shortname != "tst" {
			t.Errorf("ReadShortname(existing board) = %q, %v; want %q, true: the refused reset must leave the hub in place", shortname, found, "tst")
		}
	})

	t.Run("ResetKeepsRecord", func(t *testing.T) {
		res, err := fabricengine.CloneHub(firstParent, fabriclayout.CloneOptions{WeftURL: weftURL, Reset: true})
		if err != nil {
			t.Fatalf("CloneHub(Reset) error = %v; want nil", err)
		}
		if res.Shortname != "tst" {
			t.Errorf("res.Shortname = %q; want %q", res.Shortname, "tst")
		}
		if shortname, found := fabricengine.ReadShortname(res.BoardDir); !found || shortname != "tst" {
			t.Errorf("ReadShortname(board) = %q, %v; want %q, true", shortname, found, "tst")
		}
	})
}
