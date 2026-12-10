// wiringfamily_treescope_test.go drives darnTreeScope against a hub holding several pairs and real git.
// Its answer depends on the merge base the pair's history leaves and on git's rename detection.

package loomcli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/websterengine"
)

// wiringTreeScopeRegistration is the hub the tree-scope steps copy.
// The prime holds the file internal/x.go before any pair is added, so each pair's base holds it.
// The pairs are scoped, renamed, and the two chain members chainone and chaintwo.
// Each chain member holds its own work commit: docs/one.md for chainone and tools/two.go for chaintwo.
var wiringTreeScopeRegistration = &hubforge.Registration{
	Key:  "loomcli-wiring-treescope-pairs",
	Base: hubforge.Shape{Anchor: "."},
	Build: func(tb testing.TB, h *hubforge.Hub) {
		gitkit.CommitFile(tb, h.PrimeWorktree(), "internal/x.go", "package internal\n", "parent file to move")
		for _, slug := range []string{"scoped", "renamed", "chainone", "chaintwo"} {
			hubforge.AddPair(tb, h, slug)
		}
		gitkit.CommitFile(tb, h.PairCodeWorktree("chainone"), "docs/one.md", "package tools\n", "member work")
		gitkit.CommitFile(tb, h.PairCodeWorktree("chaintwo"), "tools/two.go", "package tools\n", "member work")
	},
}

// TestWiring_DarnTreeScopeClassifiesAtEachCall steps the pairs of wiringTreeScopeRegistration.
// They run through the diffs a task branch can hold.
// It pins the seam's answer after each step, reading the hub-wide darn.yaml afresh at every call.
// The steps run in order over one hub copy, so each builds on the history the steps before left.
// A step that fails ends the test, since the later steps build on its history.
func TestWiring_DarnTreeScopeClassifiesAtEachCall(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	hub := hubforge.CopyRegistered(t, wiringTreeScopeRegistration)
	seed := func(t *testing.T, treeScope string) {
		t.Helper()
		seedDarnHubConfig(t, hub.Path, "3", "tree_scope: {}", treeScope)
	}
	const trees = `tree_scope: {"docs": "", "tools": "./tools/..."}`
	// The non-scoped rows render their own key's call over the whole tree.
	const landingCall = "lym gate test --wait --gate finalize"
	// scopedCall is the call a tree-scoped site runs: its row key's call followed by the touched trees' targets.
	scopedCall := func(gateKey, targets string) string {
		return "lym gate test --wait --gate " + gateKey + " " + targets
	}
	writeHubGateConfig(t, hub.Path, strings.Replace(gateslot.ConfigTemplate(), "tiers: {}", `tiers:
  tier0: {command: "go test -json {targets} {args}", all_targets: ./..., timeout_min: 60, counter: go-json}`, 1))
	seed(t, trees)

	prime := hub.PrimeWorktree()
	resolve := func(t *testing.T, slug string) *lymcwd.Location {
		t.Helper()
		location, err := lymcwd.ResolveWorktree(hub.PairCodeWorktree(slug))
		if err != nil {
			t.Fatalf("ResolveWorktree(%s) = %v; want nil", hub.PairCodeWorktree(slug), err)
		}
		return location
	}
	locate := func(t *testing.T, slug string) func(gateKey string) (string, bool, error) {
		t.Helper()
		location := resolve(t, slug)
		return darnTreeScope(location, recipeTrees(location, shedrun.RecipeDarn))
	}
	// landing builds the pair's landing seams over the darn verify source.
	// The values the seams under test do not read are left minimal.
	landing := func(t *testing.T, slug string) landingshed.Deps {
		t.Helper()
		location := resolve(t, slug)
		return landingDeps(
			location,
			shedrun.RecipeDarn,
			websterengine.Geometry{WebsterDir: "/webster", StencilsDir: "/stencils"},
			"task/"+slug,
			"main",
			true,
			modelspec.Registry{"claude/sonnet-5": {}},
			&shuttleengine.Runner{},
			landingshed.Config{},
			"parent-session",
			nil,
			func(string, time.Time) error { return nil },
			func() (string, error) { return "", nil },
			darnVerifySource(location, recipeTrees(location, shedrun.RecipeDarn)),
			parentLockDeps(location, shedrun.SelfRunID, "", ""),
		)
	}
	assertLanding := func(t *testing.T, deps landingshed.Deps, wantCommand string) {
		t.Helper()
		command, err := deps.VerifyCommand("finalize")
		if err != nil || command != wantCommand {
			t.Errorf("VerifyCommand(finalize) = %q, %v; want %q, nil", command, err, wantCommand)
		}
	}
	// assertAnswer pins the seam's answer for the darn-write key:
	// wantTargets is the targets its call holds, and an empty one means no call at all.
	assertAnswer := func(t *testing.T, seam func(gateKey string) (string, bool, error), wantTargets string, wantScoped bool) {
		t.Helper()
		wantCommand := ""
		if wantTargets != "" {
			wantCommand = scopedCall("darn-write", wantTargets)
		}
		command, scoped, err := seam("darn-write")
		if err != nil || command != wantCommand || scoped != wantScoped {
			t.Errorf("darnTreeScope()() = %q, %v, %v; want %q, %v, nil", command, scoped, err, wantCommand, wantScoped)
		}
	}
	assertRefusal := func(t *testing.T, seam func(gateKey string) (string, bool, error), wants ...string) {
		t.Helper()
		command, scoped, err := seam("darn-write")
		if err == nil {
			t.Fatalf("darnTreeScope()() = %q, %v, nil; want a refusal", command, scoped)
		}
		for _, want := range wants {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("darnTreeScope()() error = %q; want it to contain %q", err, want)
			}
		}
	}

	// wired is the pair's wiring of the verify seams.
	// Its tree scope reader adds `--stop-on-fail` to the darn-write key alone.
	wired := func(t *testing.T, slug string) *loomCLI {
		t.Helper()
		c := &loomCLI{}
		if err := c.wireTreeScope(resolve(t, slug)); err != nil {
			t.Fatalf("wireTreeScope() = %v; want nil", err)
		}
		return c
	}

	const slug = "scoped"
	worktree := hub.PairCodeWorktree(slug)
	seam := locate(t, slug)
	deps := landing(t, slug)

	if !t.Run("ADocsOnlyDiffUnderATreeWithAnEmptyTargetRunsNothing", func(t *testing.T) {
		gitkit.CommitFile(t, worktree, "docs/ä.md", "docs\n", "docs change")
		assertAnswer(t, seam, "", true)
		assertLanding(t, deps, "")
		if command, scoped, err := wired(t, slug).env.VerifyTreeScope("darn-write"); err != nil || !scoped || command != "" {
			t.Errorf("wired VerifyTreeScope(darn-write) = %q, %v, %v; want an empty command left empty, true, nil", command, scoped, err)
		}
	}) {
		return
	}

	if !t.Run("ADiffWhollyUnderTheTreesIsScopedOverTheTouchedTargets", func(t *testing.T) {
		gitkit.CommitFile(t, worktree, "tools/a.go", "package tools\n", "tools change")
		for _, gateKey := range []string{"darn-write", "code-burler-fix", "finalize"} {
			command, scoped, err := seam(gateKey)
			if want := scopedCall(gateKey, "./tools/..."); err != nil || !scoped || command != want {
				t.Errorf("darnTreeScope()(%s) = %q, %v, %v; want %q, true, nil", gateKey, command, scoped, err, want)
			}
		}
		assertLanding(t, deps, scopedCall("finalize", "./tools/..."))

		c := wired(t, slug)
		for _, tt := range []struct{ gateKey, want string }{
			{"darn-write", scopedCall("darn-write", "./tools/...") + " --stop-on-fail"},
			{"code-burler-fix", scopedCall("code-burler-fix", "./tools/...")},
			{"finalize", scopedCall("finalize", "./tools/...")},
		} {
			if command, scoped, err := c.env.VerifyTreeScope(tt.gateKey); err != nil || !scoped || command != tt.want {
				t.Errorf("wired VerifyTreeScope(%s) = %q, %v, %v; want %q, true, nil", tt.gateKey, command, scoped, err, tt.want)
			}
		}
	}) {
		return
	}

	if !t.Run("AMergeBringingInOnlyTheParentsProductionChangeKeepsTheDiffScoped", func(t *testing.T) {
		gitkit.CommitFile(t, prime, "internal/p.go", "package internal\n", "parent production change")
		gitkit.Git(t, worktree, "merge", "--no-edit", gitkit.CurrentBranch(t, prime))
		assertAnswer(t, seam, "./tools/...", true)
		assertLanding(t, deps, scopedCall("finalize", "./tools/..."))
	}) {
		return
	}

	if !t.Run("AMergeResolutionAddingAProductionFileMakesTheDiffNotScoped", func(t *testing.T) {
		gitkit.CommitFile(t, prime, "internal/q.go", "package internal\n", "parent second production change")
		gitkit.Git(t, worktree, "merge", "--no-commit", "--no-ff", gitkit.CurrentBranch(t, prime))
		if err := os.WriteFile(filepath.Join(worktree, "internal", "r.go"), []byte("package internal\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		gitkit.Git(t, worktree, "add", "--", "internal/r.go")
		gitkit.Git(t, worktree, "commit", "--no-edit")
		assertAnswer(t, seam, "", false)
		assertLanding(t, deps, landingCall)
	}) {
		return
	}

	if !t.Run("ARenameOutOfProductionCountsTheOldPathAndMakesTheDiffNotScoped", func(t *testing.T) {
		const renamedSlug = "renamed"
		renamedWorktree := hub.PairCodeWorktree(renamedSlug)
		if err := os.MkdirAll(filepath.Join(renamedWorktree, "tools"), 0o755); err != nil {
			t.Fatal(err)
		}
		gitkit.Git(t, renamedWorktree, "mv", "internal/x.go", "tools/x.go")
		gitkit.Git(t, renamedWorktree, "commit", "-m", "move the file into tools")
		assertAnswer(t, locate(t, renamedSlug), "", false)
		assertLanding(t, landing(t, renamedSlug), landingCall)
	}) {
		return
	}

	if !t.Run("APairDetachedAtAChainCommitOfTwoRunsScopesToBothRunsTrees", func(t *testing.T) {
		var links []fabricengine.ChainLink
		for _, member := range []string{"chainone", "chaintwo"} {
			head := gitkit.RevParse(t, hub.PairCodeWorktree(member), "HEAD")
			links = append(links, fabricengine.ChainLink{Slug: member, TaskHead: head, Message: "land " + member})
		}
		const leader = "chainone"
		handle, err := fabricengine.Open(resolve(t, leader))
		if err != nil {
			t.Fatalf("fabricengine.Open: %v", err)
		}
		chain, err := handle.BuildLandingChain(gitkit.RevParse(t, prime, "HEAD"), links)
		if err != nil || len(chain.Commits) != 2 {
			t.Fatalf("BuildLandingChain() = %+v, %v; want two commits", chain, err)
		}
		if err := handle.CheckoutDetached(chain.Commits[1].Commit); err != nil {
			t.Fatalf("CheckoutDetached: %v", err)
		}

		seed(t, `tree_scope: {"docs": "./docs/...", "tools": "./tools/..."}`)
		assertAnswer(t, locate(t, leader), "./docs/... ./tools/...", true)
		seed(t, trees)
	}) {
		return
	}

	if !t.Run("ATreeKeyWithALeadingDotIsRefusedWithTheEditorWayForward", func(t *testing.T) {
		seed(t, `tree_scope: {"./tools": ""}`)
		assertRefusal(t, seam, "./tools", "lym config darn's editor")
		wantRefusal := []string{"./tools", "lym config darn's editor", "then re-run the lym command that refused"}
		_, commandErr := deps.VerifyCommand("finalize")
		if commandErr == nil {
			t.Error("VerifyCommand(finalize) error = nil; want a refusal")
		} else {
			for _, want := range wantRefusal {
				if !strings.Contains(commandErr.Error(), want) {
					t.Errorf("VerifyCommand(finalize) error = %q; want it to contain %q", commandErr, want)
				}
			}
		}
	}) {
		return
	}

	if !t.Run("ADarnYamlThatDoesNotUnmarshalIsRefusedWithTheHubConfigWayForward", func(t *testing.T) {
		seed(t, trees)
		path := filepath.Join(fabriclayout.BoardDir(hub.Path), "_lym", "config", "darn.yaml")
		if err := os.WriteFile(path, []byte("writer: [\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		assertRefusal(t, seam, hubConfigWayForward)
	}) {
		return
	}

	t.Run("AnEmptiedTreeScopeTurnsTreeScopeOff", func(t *testing.T) {
		seed(t, `tree_scope: {}`)
		assertAnswer(t, seam, "", false)
		assertLanding(t, deps, landingCall)
	})
}
