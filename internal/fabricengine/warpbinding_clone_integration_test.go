// warpbinding_clone_integration_test.go proves CloneHub's warp-binding refusals end to end.
// It runs against real local bare-repo fixtures.
// It proves the pre-hub probe's three-way failure taxonomy for the unbound and unreachable cases.
// It covers the refusal under --reset, which must leave the existing hub in place.
// Its fixture helpers are reused from clone_adopt_test.go:
// makeBareRemote, makeEmptyBareRemote, commitFileOnBranch, and gitOutput.
// This file adds only seedWeftBinding, the one fixture shape none of them produces.
//
// It lives in package fabricengine_test, apart from the internal unit tests, to isolate its real git fixtures.
// It shares the TestMain in testmain_test.go.

package fabricengine_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// seedWeftBinding commits a .lym-warp file containing warpURL and a trailing newline onto bareRemote's main branch.
// It stands in for the record a prior clone would have left there.
// Callers supply only the URL, not the record's on-disk shape.
func seedWeftBinding(t *testing.T, dir, bareRemote, warpURL string) {
	t.Helper()
	commitFileOnBranch(t, dir, bareRemote, "main", fabriclayout.WarpBindingFileName, warpURL+"\n")
}

// noProbeResidueInParent asserts that cloneParent holds no hub for the derived names and no probe leftovers.
// The pre-hub probe exists to guarantee this on every failure path.
func noProbeResidueInParent(t *testing.T, cloneParent string, derivedNames ...string) {
	t.Helper()

	for _, name := range derivedNames {
		hubPath := fabriclayout.HubPath(cloneParent, name)
		if _, err := os.Stat(hubPath); err == nil {
			t.Errorf("hub directory %s exists; want no hub created", hubPath)
		}
	}

	entries, err := os.ReadDir(cloneParent)
	if err != nil {
		t.Fatalf("read clone parent %s: %v", cloneParent, err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), fabricengine.WarpProbeDirPrefixForTest) {
			t.Errorf("probe residue %s survives in clone parent; want it removed", entry.Name())
		}
	}
}

// TestCloneHub_UnboundWeftNamesTwoArgForm asserts that a one-argument clone of an unbound weft fails;
// the error names both the unbound condition and the two-argument remedy, and no hub is created.
//
//testtiming:keep a one-argument clone against an unbound weft failing with the unbound condition and the two-argument remedy named and no hub created; coverage of its blocks by other tests does not show an assertion of this
func TestCloneHub_UnboundWeftNamesTwoArgForm(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	fixtures := t.TempDir()

	weftBare := makeBareRemote(t, fixtures, "unbound-weft")

	cloneParent := t.TempDir()
	_, err := fabricengine.CloneHub(cloneParent, fabriclayout.CloneOptions{
		WeftURL: filepath.ToSlash(weftBare),
	})
	if err == nil {
		t.Fatalf("CloneHub() against an unbound weft with no warp URL should have failed")
	}
	if !errors.Is(err, fabricengine.ErrNoWarpBinding) {
		t.Errorf("CloneHub() error = %v; want errors.Is ErrNoWarpBinding", err)
	}
	if !strings.Contains(err.Error(), "lym fabric clone <weft-url> <warp-url>") {
		t.Errorf("CloneHub() error = %q; want it to contain the two-argument remedy", err.Error())
	}

	entries, err := os.ReadDir(cloneParent)
	if err != nil {
		t.Fatalf("read clone parent %s: %v", cloneParent, err)
	}
	if len(entries) != 0 {
		t.Errorf("clone parent %s is not empty; want no hub created", cloneParent)
	}
}

// TestCloneHub_UnreachableWeftIsHardError asserts that a clone against a missing weft path fails;
// in both argument forms the error carries the "probe weft " prefix, never reports unbound, and never bootstraps.
func TestCloneHub_UnreachableWeftIsHardError(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	fixtures := t.TempDir()
	nonExistentWeft := filepath.ToSlash(filepath.Join(fixtures, "does-not-exist.git"))

	t.Run("OneArgument", func(t *testing.T) {
		cloneParent := t.TempDir()
		_, err := fabricengine.CloneHub(cloneParent, fabriclayout.CloneOptions{
			WeftURL: nonExistentWeft,
		})
		if err == nil {
			t.Fatalf("CloneHub() against an unreachable weft should have failed")
		}
		if !strings.Contains(err.Error(), "probe weft ") {
			t.Errorf("CloneHub() error = %q; want it to contain %q", err.Error(), "probe weft ")
		}
		if errors.Is(err, fabricengine.ErrNoWarpBinding) {
			t.Errorf("CloneHub() error = %v; want it not to report unbound", err)
		}
		if _, statErr := os.Stat(cloneParent); statErr != nil {
			t.Fatalf("stat clone parent: %v", statErr)
		}
		entries, err := os.ReadDir(cloneParent)
		if err != nil {
			t.Fatalf("read clone parent: %v", err)
		}
		if len(entries) != 0 {
			t.Errorf("clone parent is not empty; want no hub created")
		}
	})

	t.Run("TwoArgument", func(t *testing.T) {
		fixtures := t.TempDir()
		warpBare := makeBareRemote(t, fixtures, "unreachable-warp")
		nonExistentWeft := filepath.ToSlash(filepath.Join(fixtures, "does-not-exist.git"))

		cloneParent := t.TempDir()
		_, err := fabricengine.CloneHub(cloneParent, fabriclayout.CloneOptions{
			WeftURL: nonExistentWeft,
			WarpURL: filepath.ToSlash(warpBare),
		})
		if err == nil {
			t.Fatalf("CloneHub() against an unreachable weft should have failed")
		}
		if !strings.Contains(err.Error(), "probe weft ") {
			t.Errorf("CloneHub() error = %q; want it to contain %q", err.Error(), "probe weft ")
		}
		if errors.Is(err, fabricengine.ErrNoWarpBinding) {
			t.Errorf("CloneHub() error = %v; want it not to report unbound", err)
		}
		noProbeResidueInParent(t, cloneParent, fabriccore.DeriveWarpName(filepath.ToSlash(warpBare)))
	})
}

// TestCloneHub_ResetRefusalKeepsExistingHub asserts that a --reset refused before removal leaves the hub in place.
// The refusal is a warp URL that disagrees with the recorded binding.
// A sentinel file written into the hub proves it survives, since a removed hub takes the file with it.
// Each reset passes DiscardWork, so it gets past the work a bare CloneHub leaves to the refusal under test.
func TestCloneHub_ResetRefusalKeepsExistingHub(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	plantSentinel := func(t *testing.T, hubPath string) string {
		t.Helper()
		sentinel := filepath.Join(hubPath, "sentinel.txt")
		if err := os.WriteFile(sentinel, []byte("keep"), 0o644); err != nil {
			t.Fatalf("write sentinel %s: %v", sentinel, err)
		}
		return sentinel
	}

	t.Run("BindingMismatch", func(t *testing.T) {
		t.Parallel()

		recordedFixtures := t.TempDir()
		suppliedFixtures := t.TempDir()
		// Both warps share a basename, so the supplied URL derives the same hub path as the recorded one,
		// and it names a different repository.
		recordedWarpBare := makeBareRemote(t, recordedFixtures, "reset-refusal-warp")
		suppliedWarpBare := makeBareRemote(t, suppliedFixtures, "reset-refusal-warp")
		weftBare := makeBareRemote(t, recordedFixtures, "reset-refusal-weft")
		recordedURL := filepath.ToSlash(recordedWarpBare)
		seedWeftBinding(t, recordedFixtures, weftBare, recordedURL)

		cloneParent := t.TempDir()
		first, err := fabricengine.CloneHub(cloneParent, fabriclayout.CloneOptions{
			WeftURL: filepath.ToSlash(weftBare),
			WarpURL: recordedURL,
		})
		if err != nil {
			t.Fatalf("first CloneHub() error = %v; want nil", err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(first.HubPath) })
		sentinel := plantSentinel(t, first.HubPath)

		_, err = fabricengine.CloneHub(cloneParent, fabriclayout.CloneOptions{
			WeftURL:     filepath.ToSlash(weftBare),
			WarpURL:     filepath.ToSlash(suppliedWarpBare),
			Reset:       true,
			DiscardWork: true,
		})
		if !errors.Is(err, fabricengine.ErrWarpBindingMismatch) {
			t.Errorf("CloneHub(Reset) error = %v; want errors.Is ErrWarpBindingMismatch", err)
		}
		if _, statErr := os.Stat(sentinel); statErr != nil {
			t.Errorf("sentinel in the existing hub: %v; want the refused reset to leave the hub in place", statErr)
		}
	})
}

// TestCloneHub_ResetSubpathCheckReadsRecordedAnchor asserts the --subpath check of a --reset clone:
// it reads the recorded anchor from the weft branches the clone adopts it from.
// A marker on a default branch that is not the warp branch is not adopted,
// so a --subpath present in the warp is accepted.
func TestCloneHub_ResetSubpathCheckReadsRecordedAnchor(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	fixtures := t.TempDir()
	warpBare := makeBareRemoteWithSubdir(t, fixtures, "reset-anchor-source-warp", "backend")
	weftBare := makeBareRemote(t, fixtures, "reset-anchor-source-weft")
	seedWeftBranchFromMain(t, fixtures, weftBare, "main-weft")
	seedWeftBranchFromMain(t, fixtures, weftBare, "trunk")
	commitFileOnBranch(t, fixtures, weftBare, "trunk", lymcwd.AnchorFileName, "elsewhere\n")
	gitkit.Git(t, weftBare, "symbolic-ref", "HEAD", "refs/heads/trunk")

	opts := fabriclayout.CloneOptions{
		WeftURL:   filepath.ToSlash(weftBare),
		WarpURL:   filepath.ToSlash(warpBare),
		Shortname: "tst",
	}
	cloneParent := t.TempDir()
	first, err := fabricengine.CloneHub(cloneParent, opts)
	if err != nil {
		t.Fatalf("first CloneHub() error = %v; want nil", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(first.HubPath) })

	opts.Subpath = "backend"
	opts.Reset = true
	opts.DiscardWork = true
	res, err := fabricengine.CloneHub(cloneParent, opts)
	if err != nil {
		t.Fatalf("CloneHub(Reset) error = %v; want nil", err)
	}
	if res.Anchor != opts.Subpath {
		t.Errorf("res.Anchor = %q; want %q", res.Anchor, opts.Subpath)
	}
}
