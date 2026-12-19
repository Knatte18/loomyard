// lymcwd_test.go covers Location resolution against a real git checkout.
// It covers Resolve's record-wins + strict cwd-equals-anchor gate and the marker-absent "." fallback,
// and the refusal of a worktree with no marker on a hub whose prime anchors at a subdirectory.
// It covers ResolveWorktree, the gate-free counterpart for callers holding a worktree root rather than an acting cwd.
// It covers ResolveWithin's anchor-subtree and records-sibling acceptance and the stale-marker refusal.
// It covers ResolveInside, which accepts every directory of the checkout, over the same directories.
// It covers ResolveWithin's fallbacks for a suffixed name with no owner beside it.
// It covers the same fallback for a checkout with no recorded marker.
// It covers the ErrNotAGitRepo path for directories outside a git repo.

package lymcwd_test

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/fslink"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/weftname"
)

// writeAnchor writes the recorded .lym-anchor marker at the root of the records sibling of the worktree worktreeName.
// hub here is the lymcwd.Location.HubPath value (the container directory), not a worktree root.
func writeAnchor(t *testing.T, hub, worktreeName, anchor string) {
	t.Helper()

	recordsDir := weftname.SiblingPath(hub, worktreeName)
	if err := os.MkdirAll(recordsDir, 0o755); err != nil {
		t.Fatalf("mkdir records dir: %v", err)
	}
	anchorPath := filepath.Join(recordsDir, lymcwd.AnchorFileName)
	if err := os.WriteFile(anchorPath, []byte(anchor), 0o644); err != nil {
		t.Fatalf("write %s: %v", anchorPath, err)
	}
}

// requireOutsideAnchor fails unless Resolve(cwd) returns no layout and an error wrapping ErrCwdOutsideAnchor.
func requireOutsideAnchor(t *testing.T, cwd string) {
	t.Helper()

	layout, err := lymcwd.Resolve(cwd)
	if layout != nil {
		t.Errorf("Resolve(%q) returned non-nil layout; want nil", cwd)
	}
	if !errors.Is(err, lymcwd.ErrCwdOutsideAnchor) {
		t.Errorf("Resolve(%q) error = %v; want wrapped ErrCwdOutsideAnchor", cwd, err)
	}
}

// requireAnchorRel fails unless Resolve(cwd) succeeds with the given AnchorRel.
func requireAnchorRel(t *testing.T, cwd, want string) {
	t.Helper()

	layout, err := lymcwd.Resolve(cwd)
	if err != nil {
		t.Fatalf("Resolve(%q) error = %v; want nil", cwd, err)
	}
	if layout.AnchorRel != want {
		t.Errorf("Resolve(%q).AnchorRel = %q; want %q", cwd, layout.AnchorRel, want)
	}
}

// TestResolve_AnchorScenario copies one git checkout and runs each resolution case as a step over it, in the order below.
// Each step starts from the anchor marker state the step before it left.
// The steps run serially, because they share the one checkout and its recorded marker.
// The top-level test calls t.Parallel and no step does.
//
// Steps: no marker recorded; a root (".") anchor; a subpath ("backend") anchor;
// symlinked, linked, pruned and nested-repository starts; two worktrees with different own markers.
func TestResolve_AnchorScenario(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	fix := gitkit.CopyRepo(t)
	root := fix.Repo

	base, err := lymcwd.Resolve(root)
	if err != nil {
		t.Fatalf("Resolve(root) error = %v; want nil", err)
	}

	subDir := filepath.Join(root, "sub", "nested")
	backendDir := filepath.Join(root, "backend")
	deeperDir := filepath.Join(backendDir, "deeper")
	frontendDir := filepath.Join(root, "frontend")
	for _, dir := range []string{subDir, deeperDir, frontendDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
	}

	// With no anchor recorded, AnchorRel falls back to "." with no error at the worktree root, never to a cwd-derived relative path, which would make the Location name a lie.
	// The strict gate applies unconditionally, so a subdirectory errors.
	if !t.Run("no marker recorded", func(t *testing.T) {
		layout, err := lymcwd.Resolve(root)
		if err != nil {
			t.Fatalf("Resolve(%q) error = %v; want nil", root, err)
		}
		if layout == nil {
			t.Fatal("Resolve() returned nil layout")
		}
		if layout.AnchorRel != "." {
			t.Errorf("layout.AnchorRel = %q; want %q (no-anchor fallback)", layout.AnchorRel, ".")
		}
		if layout.WorktreePath() != filepath.Clean(root) {
			t.Errorf("layout.WorktreePath() = %q; want %q", layout.WorktreePath(), filepath.Clean(root))
		}
		if want := filepath.Dir(root); layout.HubPath != want {
			t.Errorf("layout.HubPath = %q; want %q", layout.HubPath, want)
		}
		// RepoName is derived by trimming HubSuffix off the container directory's base name; this fixture's container has no "-LYMHUB" suffix, so RepoName is simply its base name unchanged.
		if want := strings.TrimSuffix(filepath.Base(layout.HubPath), fabriclayout.HubSuffix); layout.RepoName != want {
			t.Errorf("layout.RepoName = %q; want %q", layout.RepoName, want)
		}

		requireOutsideAnchor(t, subDir)
	}) {
		return
	}

	// A root anchor resolves from exactly the worktree root, and the strict gate rejects a subdirectory of it.
	if !t.Run("root anchor", func(t *testing.T) {
		writeAnchor(t, base.HubPath, base.WorktreeName, ".")

		requireAnchorRel(t, root, ".")
		requireOutsideAnchor(t, subDir)
	}) {
		return
	}

	// A subpath anchor resolves from exactly the anchored directory; a descendant, a sibling and the repo root above it are hard errors wrapping ErrCwdOutsideAnchor.
	// ResolveWorktree from a worktree root that sits ABOVE the anchor returns the recorded subpath and no ErrCwdOutsideAnchor: this gate-free behavior is what distinguishes it from Resolve, and is the exact geometry fabricengine's layout fallback hits.
	if !t.Run("subpath anchor", func(t *testing.T) {
		writeAnchor(t, base.HubPath, base.WorktreeName, "backend")

		requireAnchorRel(t, backendDir, "backend")
		for name, cwd := range map[string]string{
			"descendant of the anchored directory": deeperDir,
			"sibling directory of the anchor":      frontendDir,
			"repo root above a subpath anchor":     root,
		} {
			t.Run(name, func(t *testing.T) {
				requireOutsideAnchor(t, cwd)
			})
		}

		layout, err := lymcwd.ResolveWorktree(root)
		if err != nil {
			t.Fatalf("ResolveWorktree(%q) error = %v; want nil (no gate applied)", root, err)
		}
		if layout.AnchorRel != "backend" {
			t.Errorf("ResolveWorktree(%q).AnchorRel = %q; want %q", root, layout.AnchorRel, "backend")
		}
	}) {
		return
	}

	// Resets the marker to the root anchor for the steps below.
	writeAnchor(t, base.HubPath, base.WorktreeName, ".")

	// A start reached through a symlink resolves to the real root's Location, as `git rev-parse --show-toplevel` resolves it, so one hub never gets two hub paths.
	// A link to a subdirectory has no repository among its lexical parents, so only a walk from the resolved start finds the root.
	// Windows links are junctions, which filepath.EvalSymlinks leaves unresolved as a mount point.
	if runtime.GOOS != "windows" && !t.Run("symlinked start", func(t *testing.T) {
		linkDir := t.TempDir()
		rootLink := filepath.Join(linkDir, "root-link")
		subLink := filepath.Join(linkDir, "sub-link")
		for link, target := range map[string]string{rootLink: root, subLink: subDir} {
			if err := fslink.CreateDirLink(link, target); err != nil {
				t.Fatalf("link %s -> %s: %v", link, target, err)
			}
		}
		want := lymcwd.Location{RepoName: base.RepoName, HubPath: base.HubPath, WorktreeName: base.WorktreeName, AnchorRel: "."}

		got, err := lymcwd.Resolve(rootLink)
		if err != nil {
			t.Fatalf("Resolve(%q) error = %v; want nil", rootLink, err)
		}
		if *got != want {
			t.Errorf("Resolve(%q) = %+v; want %+v", rootLink, *got, want)
		}

		got, err = lymcwd.ResolveWorktree(subLink)
		if err != nil {
			t.Fatalf("ResolveWorktree(%q) error = %v; want nil", subLink, err)
		}
		if *got != want {
			t.Errorf("ResolveWorktree(%q) = %+v; want %+v", subLink, *got, want)
		}
	}) {
		return
	}

	// A linked worktree added beside the checkout resolves to its own root with the same Location fields a clone would give, including after its gitfile is rewritten to a relative gitdir.
	linkedDir := filepath.Join(filepath.Dir(root), "linked")
	adminDir := filepath.Join(root, ".git", "worktrees", "linked")
	if !t.Run("linked worktree", func(t *testing.T) {
		gitkit.Git(t, root, "worktree", "add", "-b", "linked", linkedDir)

		want := &lymcwd.Location{RepoName: base.RepoName, HubPath: base.HubPath, WorktreeName: "linked", AnchorRel: "."}
		requireLocation := func(t *testing.T) {
			t.Helper()
			got, err := lymcwd.Resolve(linkedDir)
			if err != nil {
				t.Fatalf("Resolve(%q) error = %v; want nil", linkedDir, err)
			}
			if *got != *want {
				t.Errorf("Resolve(%q) = %+v; want %+v", linkedDir, *got, *want)
			}
		}

		t.Run("absolute gitdir", requireLocation)
		t.Run("relative gitdir", func(t *testing.T) {
			relative, err := filepath.Rel(linkedDir, adminDir)
			if err != nil {
				t.Fatalf("rel %s: %v", adminDir, err)
			}
			if err := os.WriteFile(filepath.Join(linkedDir, ".git"), []byte("gitdir: "+filepath.ToSlash(relative)+"\n"), 0o644); err != nil {
				t.Fatalf("rewrite gitfile: %v", err)
			}
			requireLocation(t)
		})
	}) {
		return
	}

	// An empty .git directory in a subdirectory is skipped as git skips it, so the walk reaches the enclosing root, where the strict gate still rejects the subdirectory.
	if !t.Run("empty .git directory in a subdirectory", func(t *testing.T) {
		if err := os.MkdirAll(filepath.Join(subDir, ".git"), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		requireOutsideAnchor(t, subDir)
	}) {
		return
	}

	// A gitfile naming a removed git dir, and a linked worktree whose commondir target was removed, are both refused with the bare sentinel rather than resolved to the enclosing checkout.
	if !t.Run("pruned gitfile and missing commondir", func(t *testing.T) {
		prunedDir := filepath.Join(root, "pruned")
		if err := os.MkdirAll(prunedDir, 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(filepath.Join(prunedDir, ".git"), []byte("gitdir: "+filepath.Join(root, "gone")+"\n"), 0o644); err != nil {
			t.Fatalf("write gitfile: %v", err)
		}
		if err := os.WriteFile(filepath.Join(adminDir, "commondir"), []byte("../gone\n"), 0o644); err != nil {
			t.Fatalf("rewrite commondir: %v", err)
		}

		for name, cwd := range map[string]string{
			"gitfile naming a removed git dir":              prunedDir,
			"linked worktree with a removed commondir path": linkedDir,
		} {
			t.Run(name, func(t *testing.T) {
				layout, err := lymcwd.Resolve(cwd)
				if layout != nil {
					t.Errorf("Resolve(%q) returned non-nil layout; want nil", cwd)
				}
				if !errors.Is(err, lymcwd.ErrNotAGitRepo) || err.Error() != lymcwd.ErrNotAGitRepo.Error() {
					t.Errorf("Resolve(%q) error = %v; want the bare ErrNotAGitRepo", cwd, err)
				}
			})
		}
	}) {
		return
	}

	// Each worktree reads its own marker, so two worktrees of one hub anchor at different subpaths, and each refuses the other's anchored directory.
	// This step runs last so the own markers it writes never mask the stale-marker step's board-only guard.
	t.Run("own markers differ per worktree", func(t *testing.T) {
		secondDir := filepath.Join(filepath.Dir(root), "second")
		gitkit.Git(t, root, "worktree", "add", "-b", "second", secondDir)
		secondFrontendDir := filepath.Join(secondDir, "frontend")
		if err := os.MkdirAll(secondFrontendDir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", secondFrontendDir, err)
		}

		for worktreeRoot, anchor := range map[string]string{root: "backend", secondDir: "frontend"} {
			ownRoot := weftname.SiblingPath(base.HubPath, filepath.Base(worktreeRoot))
			if err := os.MkdirAll(ownRoot, 0o755); err != nil {
				t.Fatalf("mkdir %s: %v", ownRoot, err)
			}
			if err := os.WriteFile(filepath.Join(ownRoot, lymcwd.AnchorFileName), []byte(anchor+"\n"), 0o644); err != nil {
				t.Fatalf("write own marker for %s: %v", worktreeRoot, err)
			}
		}

		requireAnchorRel(t, backendDir, "backend")
		requireAnchorRel(t, secondFrontendDir, "frontend")
		requireOutsideAnchor(t, root)
		requireOutsideAnchor(t, secondDir)
	})

	// The hub's prime anchors at a subdirectory, and a worktree is checked out before its marker is written.
	// Every resolver that takes a path in that worktree refuses it.
	// Its root is never taken as its anchor, so no lym file lands there; once the marker is written, it resolves.
	t.Run("unrecorded worktree on a subdirectory-anchored hub", func(t *testing.T) {
		primeName := strings.TrimSuffix(filepath.Base(base.HubPath), fabriclayout.HubSuffix)
		writeAnchor(t, base.HubPath, primeName, "backend")
		freshDir := filepath.Join(filepath.Dir(root), "fresh")
		gitkit.Git(t, root, "worktree", "add", "-b", "fresh", freshDir)
		freshBackendDir := filepath.Join(freshDir, "backend")
		if err := os.MkdirAll(freshBackendDir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", freshBackendDir, err)
		}

		for name, resolve := range map[string]func(string) (*lymcwd.Location, error){
			"Resolve":         lymcwd.Resolve,
			"ResolveWorktree": lymcwd.ResolveWorktree,
			"ResolveWithin":   lymcwd.ResolveWithin,
			"ResolveInside":   lymcwd.ResolveInside,
		} {
			if got, err := resolve(freshDir); !errors.Is(err, lymcwd.ErrAnchorNotRecorded) {
				t.Errorf("%s(%q) = (%+v, %v); want an error wrapping ErrAnchorNotRecorded", name, freshDir, got, err)
			}
		}

		writeAnchor(t, base.HubPath, "fresh", "backend")
		requireAnchorRel(t, freshBackendDir, "backend")

		// Neither the Bolt checkout nor a records sibling ever records an anchor.
		for _, name := range []string{lymcwd.BoltDirName, weftname.SiblingPath("", "gone")} {
			dir := filepath.Join(base.HubPath, name)
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatalf("mkdir %s: %v", dir, err)
			}
			if got, err := lymcwd.NamedWorktreeForWrite(base.HubPath, name); err != nil || got.AnchorRel != "." {
				t.Errorf("NamedWorktreeForWrite(%q) = (%+v, %v); want AnchorRel %q and no error", name, got, err, ".")
			}
		}
	})
}

// TestResolveWithin pins the subtree-tolerant resolver over a checkout with a records sibling recording a subpath anchor.
// A cwd at or below the anchored directory resolves to the checkout's own Location.
// So does a cwd anywhere in the records sibling or under the anchor's link into the records sibling.
// A cwd elsewhere in the checkout is refused with an error naming the anchored directory.
// ResolveInside resolves every one of these directories, the refused ones included, to the same Location.
func TestResolveWithin(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	fix := gitkit.CopyRepo(t)
	root := fix.Repo
	siblingRoot := weftname.SiblingPath(filepath.Dir(root), filepath.Base(root))
	gitkit.Git(t, root, "worktree", "add", "-b", "records", siblingRoot)
	if err := os.WriteFile(filepath.Join(siblingRoot, lymcwd.AnchorFileName), []byte("backend\n"), 0o644); err != nil {
		t.Fatalf("write own marker: %v", err)
	}

	backendDir := filepath.Join(root, "backend")
	deeperDir := filepath.Join(backendDir, "deeper")
	frontendDir := filepath.Join(root, "frontend")
	siblingRecordsDir := filepath.Join(siblingRoot, "_lym")
	siblingPlanDir := filepath.Join(siblingRecordsDir, "plan")
	for _, dir := range []string{deeperDir, frontendDir, siblingPlanDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
	}
	recordsLink := filepath.Join(backendDir, "_lym")
	if err := fslink.CreateDirLink(recordsLink, siblingRecordsDir); err != nil {
		t.Fatalf("link %s -> %s: %v", recordsLink, siblingRecordsDir, err)
	}

	want, err := lymcwd.ResolveWorktree(root)
	if err != nil {
		t.Fatalf("ResolveWorktree(%q) error = %v; want nil", root, err)
	}
	if want.AnchorRel != "backend" {
		t.Fatalf("ResolveWorktree(%q).AnchorRel = %q; want %q", root, want.AnchorRel, "backend")
	}

	tests := []struct {
		name    string
		cwd     string
		wantErr bool
	}{
		{"AnchoredDirectory", backendDir, false},
		{"BelowTheAnchoredDirectory", deeperDir, false},
		{"SiblingRecordsDirectory", siblingPlanDir, false},
		{"SiblingRoot", siblingRoot, false},
		{"BelowTheAnchorsRecordsLink", filepath.Join(recordsLink, "plan"), false},
		{"SiblingOfTheAnchor", frontendDir, true},
		{"WorktreeRootAboveTheAnchor", root, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if inside, err := lymcwd.ResolveInside(tt.cwd); err != nil || *inside != *want {
				t.Errorf("ResolveInside(%q) = %+v, %v; want %+v, nil", tt.cwd, inside, err, *want)
			}

			got, err := lymcwd.ResolveWithin(tt.cwd)
			if tt.wantErr {
				if got != nil {
					t.Errorf("ResolveWithin(%q) returned non-nil layout; want nil", tt.cwd)
				}
				if !errors.Is(err, lymcwd.ErrCwdOutsideAnchor) || !strings.Contains(err.Error(), want.AnchorPath()) {
					t.Errorf("ResolveWithin(%q) error = %v; want wrapped ErrCwdOutsideAnchor naming %s", tt.cwd, err, want.AnchorPath())
				}
				return
			}
			if err != nil {
				t.Fatalf("ResolveWithin(%q) error = %v; want nil", tt.cwd, err)
			}
			if *got != *want {
				t.Errorf("ResolveWithin(%q) = %+v; want %+v", tt.cwd, *got, *want)
			}
		})
	}
}

// TestResolveWithin_NoOwnerOrNoMarker pins the two fallbacks of ResolveWithin from a subdirectory.
// A checkout whose own name ends in the records-sibling suffix resolves as itself.
// That holds when no worktree of the trimmed name sits beside it.
// A checkout with no recorded marker resolves with AnchorRel ".".
func TestResolveWithin_NoOwnerOrNoMarker(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	fix := gitkit.CopyRepo(t)
	root := fix.Repo
	lonePath := filepath.Join(filepath.Dir(root), "lone"+weftname.Suffix)
	gitkit.Git(t, root, "worktree", "add", "-b", "lone", lonePath)

	tests := []struct {
		name          string
		checkout      string
		wantName      string
		wantAnchorRel string
	}{
		{"SuffixedNameWithNoOwnerBesideIt", lonePath, filepath.Base(lonePath), "."},
		{"CheckoutWithNoRecordedMarker", root, filepath.Base(root), "."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			subDir := filepath.Join(tt.checkout, "sub", "nested")
			if err := os.MkdirAll(subDir, 0o755); err != nil {
				t.Fatalf("mkdir %s: %v", subDir, err)
			}

			got, err := lymcwd.ResolveWithin(subDir)
			if err != nil {
				t.Fatalf("ResolveWithin(%q) error = %v; want nil", subDir, err)
			}
			if got.WorktreeName != tt.wantName || got.AnchorRel != tt.wantAnchorRel {
				t.Errorf("ResolveWithin(%q) = %+v; want WorktreeName %q and AnchorRel %q", subDir, *got, tt.wantName, tt.wantAnchorRel)
			}
		})
	}
}

// TestResolve_NotAGitRepo verifies that Resolve in a non-git temp directory returns ErrNotAGitRepo.
func TestResolve_NotAGitRepo(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	nonGitDir := t.TempDir()

	layout, err := lymcwd.Resolve(nonGitDir)

	if layout != nil {
		t.Errorf("Resolve() returned non-nil layout in non-git dir: %v", layout)
	}

	if !errors.Is(err, lymcwd.ErrNotAGitRepo) {
		t.Errorf("Resolve() error = %v; want wrapped ErrNotAGitRepo", err)
	}

	// Pin the bare-sentinel behavior: git's raw stderr must never leak into the
	// error text, and no other content may be appended to the sentinel message.
	if strings.Contains(err.Error(), "fatal:") {
		t.Errorf("Resolve() error = %q; must not contain raw git stderr (\"fatal:\")", err.Error())
	}
	if err.Error() != lymcwd.ErrNotAGitRepo.Error() {
		t.Errorf("Resolve() error = %q; want exactly %q", err.Error(), lymcwd.ErrNotAGitRepo.Error())
	}
}
