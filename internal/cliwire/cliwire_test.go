// cliwire_test.go pins the shared wiring prologue's behaviour at tier 0.
// Its cases spawn no process and resolve no cwd.
//
// The ResolveStandalone tests stay serial, because they redirect XDG_STATE_HOME and LOCALAPPDATA.
// Those variables and the logger's durable sink are process-global state.
//
// burlerFixture mirrors the real descriptor declared in burlercli.
// It lets this package's tests avoid importing the caller package.
// Importing it would make cliwire depend on a package it must stay ignorant of.
//
// A divergence between the fixture and its real descriptor is not caught here.
// The composition and integration tests in the CLI package do not catch it either.
// The package's TestWireModule_DescriptorIsVerbatim test catches it.
// It pins the real wireModule's field values and the refusals it produces.

package cliwire

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/standalonegeom"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/loomyard/internal/stencilstore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// burlerFixture stands in for burlercli's wireModule descriptor.
var burlerFixture = Module{
	Name:             "burler",
	StateArtifacts:   "instruction files, shuttle run directories and trace logs",
	TargetRole:       "the repository it reviews",
	TargetRecourse:   "Review a target",
	HubTargetSubject: "the anchor path is already the target",
}

// hash8AndStateDir returns the state directory and hash8 for target, failing the test on error.
// Call it after the state root is redirected, so the derivation stays hermetic.
// Callers need the state directory to assert the derived paths.
func hash8AndStateDir(t *testing.T, target string) (stateDir, hash8 string) {
	t.Helper()
	stateDir, hash8, err := standalonestate.Derive(target)
	if err != nil {
		t.Fatalf("standalonestate.Derive(%q) = %v; want nil error", target, err)
	}
	return stateDir, hash8
}

// seedGitRepositoryRoot marks dir as a git repository root by creating a ".git" entry in it and returns dir.
// It writes no git objects and spawns no git.
func seedGitRepositoryRoot(t *testing.T, dir string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatalf("mkdir %s/.git: %v", dir, err)
	}
	return dir
}

// setStandaloneStateRoot redirects XDG_STATE_HOME and LOCALAPPDATA to fresh t.TempDir() values,
// so a test that derives a state directory stays hermetic.
// It must not run under t.Parallel, because t.Setenv panics in a parallel test.
func setStandaloneStateRoot(t *testing.T) {
	t.Helper()
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("LOCALAPPDATA", t.TempDir())
}

// TestModule_ResolveStandaloneTarget covers target resolution.
func TestModule_ResolveStandaloneTarget(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	repo := seedGitRepositoryRoot(t, t.TempDir())
	if err := os.WriteFile(filepath.Join(repo, "notadir.txt"), []byte("x"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	t.Run("UnsetFlagResolvesToCwdAndIsNeverStatted", func(t *testing.T) {
		// The cwd need not exist for this to succeed, which proves it is never stat'd.
		cwd := filepath.Join(t.TempDir(), "does-not-exist")
		got, err := burlerFixture.resolveStandaloneTarget(cwd, "")
		if err != nil {
			t.Fatalf("resolveStandaloneTarget(%q, \"\") = %v; want nil error", cwd, err)
		}
		if want := standalonestate.Normalize(cwd); got != want {
			t.Errorf("resolveStandaloneTarget(%q, \"\") = %q; want %q", cwd, got, want)
		}
	})

	t.Run("AbsoluteValueIsCleaned", func(t *testing.T) {
		messy := repo + string(filepath.Separator) + "."
		got, err := burlerFixture.resolveStandaloneTarget("", messy)
		if err != nil {
			t.Fatalf("resolveStandaloneTarget(\"\", %q) = %v; want nil error", messy, err)
		}
		if want := standalonestate.Normalize(repo); got != want {
			t.Errorf("resolveStandaloneTarget(\"\", %q) = %q; want %q", messy, got, want)
		}
	})

	t.Run("RelativeValueResolvesAgainstToldCwd", func(t *testing.T) {
		parent := filepath.Dir(repo)
		rel, err := filepath.Rel(parent, repo)
		if err != nil {
			t.Fatalf("filepath.Rel() error = %v", err)
		}
		got, err := burlerFixture.resolveStandaloneTarget(parent, rel)
		if err != nil {
			t.Fatalf("resolveStandaloneTarget(%q, %q) = %v; want nil error", parent, rel, err)
		}
		if want := standalonestate.Normalize(repo); got != want {
			t.Errorf("resolveStandaloneTarget(%q, %q) = %q; want %q", parent, rel, got, want)
		}
	})

	t.Run("AbsentPathIsRefused", func(t *testing.T) {
		_, err := burlerFixture.resolveStandaloneTarget(repo, "reposs")
		if err == nil {
			t.Fatal("resolveStandaloneTarget() error = nil; want a refusal -- this silently resolves to the enclosing repository")
		}
		wantPrefix := fmt.Sprintf("%s: --target-dir reposs (resolved to %s) cannot be read: ", burlerFixture.Name, filepath.Join(repo, "reposs"))
		wantSuffix := " -- a target that is not there is not an empty target, it silently resolves to whichever repository encloses it"
		if !strings.HasPrefix(err.Error(), wantPrefix) {
			t.Errorf("resolveStandaloneTarget() error = %q; want prefix %q", err.Error(), wantPrefix)
		}
		if !strings.HasSuffix(err.Error(), wantSuffix) {
			t.Errorf("resolveStandaloneTarget() error = %q; want suffix %q", err.Error(), wantSuffix)
		}
	})

	t.Run("FileIsRefused", func(t *testing.T) {
		_, err := burlerFixture.resolveStandaloneTarget(repo, "notadir.txt")
		if err == nil {
			t.Fatal("resolveStandaloneTarget() error = nil; want a refusal")
		}
		want := fmt.Sprintf("%s: --target-dir notadir.txt (resolved to %s) is not a directory -- the standalone target is a repository to drive, and a file resolves to whichever repository encloses it", burlerFixture.Name, filepath.Join(repo, "notadir.txt"))
		if err.Error() != want {
			t.Errorf("resolveStandaloneTarget() error = %q; want %q", err.Error(), want)
		}
	})
}

// TestRepositoryRootOf covers the repository-root lift.
// A subdirectory resolves to the repository root, and the nearest ".git" wins over the topmost.
// A directory with no repository above it is returned unchanged.
// A ".git" file, as a linked worktree writes it, counts as a repository root.
// It also covers the GIT_CEILING_DIRECTORIES stop, driven through the unexported walk so the test stays parallel.
//
//testtiming:keep pins the nearest-wins and .git-file lift rules, which the target-resolution cases never reach
func TestRepositoryRootOf(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("SubdirectoryLiftsToRoot", func(t *testing.T) {
		t.Parallel()
		root := seedGitRepositoryRoot(t, t.TempDir())
		sub := filepath.Join(root, "src", "inner")
		if err := os.MkdirAll(sub, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", sub, err)
		}
		if got := RepositoryRootOf(sub); got != root {
			t.Errorf("RepositoryRootOf(%q) = %q; want %q", sub, got, root)
		}
	})

	t.Run("NearestRepositoryWinsOverTopmost", func(t *testing.T) {
		t.Parallel()
		outer := seedGitRepositoryRoot(t, t.TempDir())
		inner := seedGitRepositoryRoot(t, filepath.Join(outer, "nested"))
		sub := filepath.Join(inner, "src")
		if err := os.MkdirAll(sub, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", sub, err)
		}
		if got := RepositoryRootOf(sub); got != inner {
			t.Errorf("RepositoryRootOf(%q) = %q; want the nearest repository %q, not the outer one %q", sub, got, inner, outer)
		}
	})

	t.Run("NoRepositoryAboveIsReturnedUnchanged", func(t *testing.T) {
		t.Parallel()
		plain := t.TempDir()
		if got := RepositoryRootOf(plain); got != plain {
			t.Errorf("RepositoryRootOf(%q) = %q; want it unchanged", plain, got)
		}
	})

	t.Run("GitFileCountsAsARepositoryRoot", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, ".git"), []byte("gitdir: ../.git/worktrees/x"), 0o644); err != nil {
			t.Fatalf("WriteFile() error = %v", err)
		}
		sub := filepath.Join(dir, "src")
		if err := os.MkdirAll(sub, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", sub, err)
		}
		if got := RepositoryRootOf(sub); got != dir {
			t.Errorf("RepositoryRootOf(%q) = %q; want %q -- a .git FILE, as a linked worktree records it, still counts", sub, got, dir)
		}
	})

	t.Run("CeilingStopsTheWalkBelowIt", func(t *testing.T) {
		t.Parallel()
		ceiling := seedGitRepositoryRoot(t, standalonestate.Normalize(t.TempDir()))
		repo := seedGitRepositoryRoot(t, filepath.Join(ceiling, "repo"))
		plain := filepath.Join(ceiling, "plain", "src")
		for _, dir := range []string{filepath.Join(repo, "src"), plain} {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatalf("mkdir %s: %v", dir, err)
			}
		}
		ceilings := gitCeilingDirectories(string(filepath.ListSeparator) + "relative" + string(filepath.ListSeparator) + ceiling)
		if !slices.Equal(ceilings, []string{ceiling}) {
			t.Errorf("gitCeilingDirectories() = %q; want only the absolute entry %q", ceilings, ceiling)
		}
		if got := repositoryRootBelowCeilings(plain, ceilings); got != plain {
			t.Errorf("repositoryRootBelowCeilings(%q, %q) = %q; want it unchanged -- the .git at the ceiling lies above the walk", plain, ceilings, got)
		}
		if got := repositoryRootBelowCeilings(filepath.Join(repo, "src"), ceilings); got != repo {
			t.Errorf("repositoryRootBelowCeilings(%q, %q) = %q; want %q -- a repository below the ceiling is still found", filepath.Join(repo, "src"), ceilings, got, repo)
		}
		if got := repositoryRootBelowCeilings(ceiling, ceilings); got != ceiling {
			t.Errorf("repositoryRootBelowCeilings(%q, %q) = %q; want %q -- the start is checked even when it is a ceiling", ceiling, ceilings, got, ceiling)
		}
	})
}

// TestRepositoryRootOf_ReadsGitCeilingDirectoriesFromTheEnvironment pins that RepositoryRootOf takes its ceilings from GIT_CEILING_DIRECTORIES.
// It is serial because t.Setenv changes process-global state.
func TestRepositoryRootOf_ReadsGitCeilingDirectoriesFromTheEnvironment(t *testing.T) {
	tiergate.Require(t, 0)
	ceiling := seedGitRepositoryRoot(t, standalonestate.Normalize(t.TempDir()))
	plain := filepath.Join(ceiling, "plain", "src")
	if err := os.MkdirAll(plain, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", plain, err)
	}
	t.Setenv("GIT_CEILING_DIRECTORIES", ceiling)
	if got := RepositoryRootOf(plain); got != plain {
		t.Errorf("RepositoryRootOf(%q) = %q; want it unchanged -- the .git at the ceiling lies above the walk", plain, got)
	}
}

// TestModule_RefuseNestedStandaloneGeometry covers the nested-geometry refusal.
// It asserts both refusal wordings verbatim, which pins the per-CLI noun phrases as descriptor data.
// The target is normalized with every symlink resolved, but the derived state directory is not.
// A state home reaching inside the target only through a symlink reads as disjoint.
// Then lym would write its state tree, run locks and trace logs into the operator's own checkout.
func TestModule_RefuseNestedStandaloneGeometry(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("StateDirInsideTargetIsRefusedWithTheStateHomeLever", func(t *testing.T) {
		target := t.TempDir()
		stateDir := filepath.Join(target, "state-home")
		err := burlerFixture.refuseNestedStandaloneGeometry(target, stateDir)
		if err == nil {
			t.Fatal("refuseNestedStandaloneGeometry() error = nil; want a refusal")
		}
		want := fmt.Sprintf("%s: the derived state directory %s lies inside the standalone target %s: standalone mode keeps its %s strictly outside %s, so the two must be disjoint. The state home is nested under the target -- a repository rooted at your home directory is the usual cause. Point XDG_STATE_HOME (LOCALAPPDATA on Windows) at a directory outside %s and re-run", burlerFixture.Name, stateDir, target, burlerFixture.StateArtifacts, burlerFixture.TargetRole, target)
		if err.Error() != want {
			t.Errorf("refuseNestedStandaloneGeometry() error = %q; want %q", err.Error(), want)
		}
	})

	t.Run("TargetInsideStateDirIsRefusedWithTheTargetLever", func(t *testing.T) {
		stateDir := t.TempDir()
		target := filepath.Join(stateDir, "checkout")
		err := burlerFixture.refuseNestedStandaloneGeometry(target, stateDir)
		if err == nil {
			t.Fatal("refuseNestedStandaloneGeometry() error = nil; want a refusal")
		}
		want := fmt.Sprintf("%s: the standalone target %s lies inside the derived state directory %s: standalone mode keeps its %s strictly outside %s, so the two must be disjoint. %s outside the state home, or point XDG_STATE_HOME (LOCALAPPDATA on Windows) elsewhere, and re-run", burlerFixture.Name, target, stateDir, burlerFixture.StateArtifacts, burlerFixture.TargetRole, burlerFixture.TargetRecourse)
		if err.Error() != want {
			t.Errorf("refuseNestedStandaloneGeometry() error = %q; want %q", err.Error(), want)
		}
	})

	t.Run("DisjointPathsPass", func(t *testing.T) {
		if err := burlerFixture.refuseNestedStandaloneGeometry(t.TempDir(), t.TempDir()); err != nil {
			t.Errorf("refuseNestedStandaloneGeometry() = %v; want nil for disjoint paths", err)
		}
	})

	t.Run("SeesThroughASymlinkedStateHome", func(t *testing.T) {
		// The leaf (<stateHome>/lym/<hash8>) does not exist yet on a first run.
		// There, plain EvalSymlinks gives up and falls back to Clean.
		target := standalonestate.Normalize(t.TempDir())
		inside := filepath.Join(target, "state-home")
		if err := os.MkdirAll(inside, 0o755); err != nil {
			t.Fatalf("MkdirAll(%q) error = %v", inside, err)
		}
		link := filepath.Join(t.TempDir(), "link")
		if err := os.Symlink(inside, link); err != nil {
			t.Skipf("symlinks unavailable on this host: %v", err)
		}
		stateDir := filepath.Join(link, "lym", "abcd1234")

		if err := burlerFixture.refuseNestedStandaloneGeometry(target, stateDir); err == nil {
			t.Errorf("refuseNestedStandaloneGeometry(%q, %q) = nil; want a refusal -- the state home is nested under the target through a symlink", target, stateDir)
		}
	})
}

// TestResolveStandalone_SinkRedirectOrdering pins the prologue's ordering.
// On success the durable sink points at standalonegeom.LogsDir(stateDir), with the worktree root at the target.
// On a prologue that fails at the nested-geometry refusal, the sentinel sink set before the call receives the record.
// That shows the redirect sits after the guard.
func TestResolveStandalone_SinkRedirectOrdering(t *testing.T) {
	tiergate.Require(t, 0)
	t.Run("SuccessRedirectsToStandaloneLogsDir", func(t *testing.T) {
		setStandaloneStateRoot(t)
		target := t.TempDir()

		sentinelDir := t.TempDir()
		logger.SetDurableSinkDir(sentinelDir)
		t.Cleanup(func() { logger.SetDurableSinkDir("") })

		result, err := burlerFixture.ResolveStandalone(StandaloneRequest{Cwd: target})
		if err != nil {
			t.Fatalf("ResolveStandalone() = %v; want nil", err)
		}

		sentinelFiles, err := filepath.Glob(filepath.Join(sentinelDir, "trace-*.log"))
		if err != nil {
			t.Fatalf("glob %s: %v", sentinelDir, err)
		}
		if len(sentinelFiles) != 0 {
			t.Errorf("sentinel dir %s gained %v; want it empty -- some statement above the sink redirect logged, arming the sink before the redirect could bind it", sentinelDir, sentinelFiles)
		}

		logger.Info("cliwire_test: arm the sink")

		wantDir := standalonegeom.LogsDir(result.StateDir)
		matches, err := filepath.Glob(filepath.Join(wantDir, "trace-*.log"))
		if err != nil {
			t.Fatalf("glob %s: %v", wantDir, err)
		}
		if len(matches) == 0 {
			t.Errorf("no trace-*.log file under %s; want ResolveStandalone to have redirected the durable sink there", wantDir)
		}
	})

	t.Run("NestedGeometryRefusalLeavesTheSentinelSinkUntouched", func(t *testing.T) {
		target := t.TempDir()
		t.Setenv("XDG_STATE_HOME", filepath.Join(target, ".local", "state"))
		t.Setenv("LOCALAPPDATA", filepath.Join(target, "AppData", "Local"))

		sentinelDir := t.TempDir()
		logger.SetDurableSinkDir(sentinelDir)
		t.Cleanup(func() { logger.SetDurableSinkDir("") })

		_, err := burlerFixture.ResolveStandalone(StandaloneRequest{Cwd: target})
		if err == nil {
			t.Fatal("ResolveStandalone() error = nil; want the nested-geometry refusal")
		}

		logger.Info("cliwire_test: arm the sink")
		matches, err := filepath.Glob(filepath.Join(sentinelDir, "trace-*.log"))
		if err != nil {
			t.Fatalf("glob %s: %v", sentinelDir, err)
		}
		if len(matches) == 0 {
			t.Error("no trace-*.log file under the sentinel dir; want the nesting refusal to fire before ResolveStandalone redirects the durable sink into the target")
		}
	})
}

// requireSpecsSeeded asserts that a successful standalone resolve populated Standalone.SpecsDir.
// The path must equal standalonegeom.SpecsDir(res.StateDir), and it must be absolute:
// a deployed spec lives outside the agent's own worktree.
// The rendered marker must let the agent open it.
// The named specs must exist on disk and carry a parseable stamp.
// A resolvable but empty specs directory passes a path assertion alone, so the check asserts file existence.
func requireSpecsSeeded(t *testing.T, res Standalone) {
	t.Helper()

	wantDir := standalonegeom.SpecsDir(res.StateDir)
	if res.SpecsDir != wantDir {
		t.Errorf("ResolveStandalone() SpecsDir = %q; want %q", res.SpecsDir, wantDir)
	}
	if !filepath.IsAbs(res.SpecsDir) {
		t.Errorf("ResolveStandalone() SpecsDir = %q; want an absolute path", res.SpecsDir)
	}
	for _, name := range []string{"loom-plan-spec", "loom-final-summary-spec"} {
		path := stencilstore.Path(res.SpecsDir, name)
		content, err := os.ReadFile(path)
		if err != nil {
			t.Errorf("read %s: %v; want the seeded spec %q to exist", path, err, name)
			continue
		}
		if hash, ok := stencilstore.ParseStamp(content); !ok || hash == "" {
			t.Errorf("stencilstore.ParseStamp(%s) = %q, %v; want a parseable, non-empty hash", path, hash, ok)
		}
	}
}

// TestResolveStandalone_Stencils covers the stencils and specs resolve-and-seed steps.
// The derived default is seeded on disk.
// A told stencils directory is returned as given and gains no entries.
// A told stencils directory does not suppress the specs seed, which has no override flag of its own.
// A told directory that is absent or a file is refused.
// A seed failure on the derived default is a hard error naming the module and the directory.
func TestResolveStandalone_Stencils(t *testing.T) {
	tiergate.Require(t, 0)
	t.Run("DerivedDefaultIsSeeded", func(t *testing.T) {
		setStandaloneStateRoot(t)
		t.Cleanup(func() { logger.SetDurableSinkDir("") })
		target := t.TempDir()
		stateDir, _ := hash8AndStateDir(t, target)

		result, err := burlerFixture.ResolveStandalone(StandaloneRequest{Cwd: target})
		if err != nil {
			t.Fatalf("ResolveStandalone() = %v; want nil", err)
		}
		wantDir := standalonegeom.StencilsDir(stateDir)
		if result.StencilsDir != wantDir {
			t.Errorf("ResolveStandalone() StencilsDir = %q; want %q", result.StencilsDir, wantDir)
		}
		entries, err := os.ReadDir(wantDir)
		if err != nil {
			t.Fatalf("ReadDir(%s) error = %v", wantDir, err)
		}
		if len(entries) == 0 {
			t.Error("derived stencils directory is empty; want it seeded")
		}
		requireSpecsSeeded(t, result)
	})

	t.Run("ExplicitlyToldStencilsDirIsReturnedAsGivenAndGainsNoEntries", func(t *testing.T) {
		setStandaloneStateRoot(t)
		t.Cleanup(func() { logger.SetDurableSinkDir("") })
		target := t.TempDir()

		told := t.TempDir()
		curatedName := "curated-marker.md"
		if err := os.WriteFile(filepath.Join(told, curatedName), []byte("curated prompt set"), 0o644); err != nil {
			t.Fatalf("WriteFile() error = %v", err)
		}
		result, err := burlerFixture.ResolveStandalone(StandaloneRequest{Cwd: target, StencilsDirFlag: told})
		if err != nil {
			t.Fatalf("ResolveStandalone() = %v; want nil", err)
		}
		if result.StencilsDir != told {
			t.Errorf("ResolveStandalone() StencilsDir = %q; want the told directory %q, unchanged", result.StencilsDir, told)
		}
		entries, err := os.ReadDir(told)
		if err != nil {
			t.Fatalf("ReadDir(%s) error = %v", told, err)
		}
		if len(entries) != 1 || entries[0].Name() != curatedName {
			t.Errorf("told stencils directory entries = %v; want only the curated %q, unmodified -- an explicit override is read, never written", entries, curatedName)
		}
		requireSpecsSeeded(t, result)
	})

	// The refusal rows pin that --stencils-dir is checked at the wiring boundary.
	// Unchecked, a typo'd value is honoured silently and fails only at the first prompt render.
	// The failure then comes after the run lock and, standalone, the reed session's tmux boot.
	refusals := []struct {
		name         string
		makeTold     func(t *testing.T) string
		wantContains func(told string) []string
	}{
		{
			name: "AbsentToldStencilsDirIsRefused",
			makeTold: func(t *testing.T) string {
				return filepath.Join(t.TempDir(), "no-such-stencils")
			},
			wantContains: func(told string) []string { return []string{"burler", told} },
		},
		{
			name: "FileToldStencilsDirIsRefused",
			makeTold: func(t *testing.T) string {
				told := filepath.Join(t.TempDir(), "stencils-as-file")
				if err := os.WriteFile(told, []byte("x"), 0o644); err != nil {
					t.Fatalf("WriteFile() error = %v", err)
				}
				return told
			},
			wantContains: func(string) []string { return []string{"is not a directory"} },
		},
	}
	for _, tt := range refusals {
		t.Run(tt.name, func(t *testing.T) {
			setStandaloneStateRoot(t)
			t.Cleanup(func() { logger.SetDurableSinkDir("") })
			target := t.TempDir()

			told := tt.makeTold(t)
			_, err := burlerFixture.ResolveStandalone(StandaloneRequest{Cwd: target, StencilsDirFlag: told})
			if err == nil {
				t.Fatal("ResolveStandalone() error = nil; want the unusable --stencils-dir refusal")
			}
			for _, want := range tt.wantContains(told) {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("ResolveStandalone() error = %q; want it to contain %q", err.Error(), want)
				}
			}
		})
	}

	t.Run("SeedFailureOnTheDerivedDefaultIsAHardErrorNamingModuleAndDirectory", func(t *testing.T) {
		setStandaloneStateRoot(t)
		t.Cleanup(func() { logger.SetDurableSinkDir("") })
		target := t.TempDir()
		stateDir, _ := hash8AndStateDir(t, target)

		// Make the derived stencils directory uncreatable by writing a regular file at its parent, <stateDir>/_lym.
		// That makes the MkdirAll that stencilstore.Reconcile runs fail.
		if err := os.MkdirAll(stateDir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", stateDir, err)
		}
		lymDir := filepath.Join(stateDir, "_lym")
		if err := os.WriteFile(lymDir, []byte("x"), 0o644); err != nil {
			t.Fatalf("WriteFile(%s) error = %v", lymDir, err)
		}

		_, err := burlerFixture.ResolveStandalone(StandaloneRequest{Cwd: target})
		if err == nil {
			t.Fatal("ResolveStandalone() error = nil; want the stencils seed failure")
		}
		wantDir := standalonegeom.StencilsDir(stateDir)
		if !strings.Contains(err.Error(), "burler") {
			t.Errorf("ResolveStandalone() error = %q; want it to name the module %q", err.Error(), "burler")
		}
		if !strings.Contains(err.Error(), wantDir) {
			t.Errorf("ResolveStandalone() error = %q; want it to name the stencils directory %q", err.Error(), wantDir)
		}
	})
}
