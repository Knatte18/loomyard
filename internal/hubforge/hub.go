// hub.go builds hubforge's real hub fixture, a warp/weft bare pair copied per scenario.
// The pair comes from a template built once per test binary, and the clone is wired through fabriccli.CloneAndWire.
// The result is a fully wired fabric hub, with junctions and a repo-wide fabric.yaml.
// The Hub type and its path accessors are what tests use to run a verb against that fixture.

package hubforge

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccli"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/fslink"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubreconcile"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymtemp"
)

// The warp/weft bare pair is built exactly once per test binary.
// bareTemplateOnce guards that build, and warpBareTemplate and weftBareTemplate hold the paths it sets.
var (
	bareTemplateOnce sync.Once
	warpBareTemplate string
	weftBareTemplate string
)

// fixtureBuildMu guards fixtureBuilds, the number of hub builds in flight.
// The process environment carries gitkit.FixtureGitEnv while that count is above zero.
var (
	fixtureBuildMu sync.Mutex
	fixtureBuilds  int
)

// markFixtureBuild marks the process environment as building a fixture,
// so the git a build spawns through production code carries gitkit.FixtureGitEnv.
// Concurrent builds share the mark: the first starter sets it and the last release unsets it.
func markFixtureBuild() func() {
	fixtureBuildMu.Lock()
	defer fixtureBuildMu.Unlock()

	fixtureBuilds++
	if fixtureBuilds == 1 {
		if err := os.Setenv(gitkit.FixtureGitEnv, "1"); err != nil {
			panic(err)
		}
	}

	return func() {
		fixtureBuildMu.Lock()
		defer fixtureBuildMu.Unlock()

		fixtureBuilds--
		if fixtureBuilds == 0 {
			if err := os.Unsetenv(gitkit.FixtureGitEnv); err != nil {
				panic(err)
			}
		}
	}
}

// requiredSeamsOnce guards the one install of fabric's required seams in a test binary.
var requiredSeamsOnce sync.Once

// InstallRequiredSeams installs fabric's required seams once per test binary and never restores them.
// Every hub this package builds installs them.
// Only a test whose hub comes from a clone call of its own needs to call it, before its first verb.
func InstallRequiredSeams() {
	requiredSeamsOnce.Do(fabriccli.InstallRequiredSeams)
}

// TestShortname is the repo shortname every hub built by this package is cloned with.
// The clone records it in .lym-shortname.
const TestShortname = "tst"

// buildBareTemplate builds the warp and weft bare remotes that copyBares copies, once per test binary.
// A scratch work repo builds the warp content, and git init --bare backs each remote.
// The remotes have fsmonitor, auto-maintenance and gc.auto disabled, and their hook samples stripped.
// Every git spawn panics on failure rather than swallowing it.
//
// The warp bare carries a root README plus backend/, nested/ and wts/some-task/ subdirectories in one commit.
// One template serves every anchor NewHub's callers request.
// Anchor resolution in fabricengine.CloneHub hard-errors unless the subpath is a directory in the warp's history.
// The check runs at clone time, so an anchor this commit does not carry can never be requested.
// A "."-anchored hub ignores the rest.
//
// Two constraints shape the template.
// First, git init --bare leaves HEAD on master while the pushed branch is main,
// so the warp bare's HEAD is re-pointed after the push.
// Second, the weft bare stays empty and is never pushed to.
// A push would trip CloneHub's bootstrap guard, `probe.WeftLooksLikeWeft`.
// That guard refuses a weft candidate whose history looks warp-shaped.
func buildBareTemplate() (warpBare, weftBare string) {
	defer markFixtureBuild()()

	bareTemplateOnce.Do(func() {
		tmpDir, err := lymtemp.MkdirTemp("hubforge-bare-*")
		if err != nil {
			panic(err)
		}

		scratch := filepath.Join(tmpDir, "scratch")
		if err := os.Mkdir(scratch, 0o755); err != nil {
			panic(err)
		}
		initScratchRepo(scratch)

		if err := os.WriteFile(filepath.Join(scratch, "README"), []byte("hubforge warp template\n"), 0o644); err != nil {
			panic(err)
		}
		backendDir := filepath.Join(scratch, "backend")
		if err := os.Mkdir(backendDir, 0o755); err != nil {
			panic(err)
		}
		if err := os.WriteFile(filepath.Join(backendDir, "README"), []byte("hubforge backend anchor\n"), 0o644); err != nil {
			panic(err)
		}
		// nested and wts/some-task/ exist so that NewHub can anchor a hub at those paths.
		nestedDir := filepath.Join(scratch, "nested")
		if err := os.Mkdir(nestedDir, 0o755); err != nil {
			panic(err)
		}
		if err := os.WriteFile(filepath.Join(nestedDir, "README"), []byte("hubforge nested anchor\n"), 0o644); err != nil {
			panic(err)
		}
		wtsTaskDir := filepath.Join(scratch, "wts", "some-task")
		if err := os.MkdirAll(wtsTaskDir, 0o755); err != nil {
			panic(err)
		}
		if err := os.WriteFile(filepath.Join(wtsTaskDir, "README"), []byte("hubforge wts/some-task anchor\n"), 0o644); err != nil {
			panic(err)
		}
		commitAll(scratch, "hubforge: seed warp template")

		warp := filepath.Join(tmpDir, "warp-bare")
		initBareRepo(warp)
		mustGit(scratch, "remote", "add", "origin", warp)
		mustGit(scratch, "push", "origin", "main")
		mustGit(warp, "symbolic-ref", "HEAD", "refs/heads/main")

		weft := filepath.Join(tmpDir, "weft-bare")
		initBareRepo(weft)

		warpBareTemplate = warp
		weftBareTemplate = weft
	})

	return warpBareTemplate, weftBareTemplate
}

// copyBares copies the cached bare-pair template into tb's own tb.TempDir(), so each scenario pushes
// to its own copy and no two cells race.
// Copying is cheaper than building fresh bares per scenario.
// Building them fresh would run an init, a work repo, a commit and a push for every cell.
func copyBares(tb testing.TB) (warpBare, weftBare string) {
	tb.Helper()

	templateWarp, templateWeft := buildBareTemplate()
	container := tb.TempDir()

	warpBare = filepath.Join(container, "warp-bare")
	if err := copyDirRecursive(templateWarp, warpBare); err != nil {
		tb.Fatalf("copy warp bare template: %v", err)
	}
	weftBare = filepath.Join(container, "weft-bare")
	if err := copyDirRecursive(templateWeft, weftBare); err != nil {
		tb.Fatalf("copy weft bare template: %v", err)
	}
	return warpBare, weftBare
}

// CopyCodeBare copies the cached code bare of buildBareTemplate into tb's own temp dir and returns its path.
// A non-empty defaultBranch renames the bare's main branch to it and points the bare's HEAD at it.
// It hands a test an un-cloned origin that the test can seed, hook or clone itself.
// It calls tb.Fatalf on any error.
func CopyCodeBare(tb testing.TB, defaultBranch string) string {
	tb.Helper()

	defer markFixtureBuild()()

	templateWarp, _ := buildBareTemplate()
	bare := filepath.Join(tb.TempDir(), "warp-bare")
	if err := copyDirRecursive(templateWarp, bare); err != nil {
		tb.Fatalf("CopyCodeBare: copy the code bare template: %v", err)
	}
	if defaultBranch != "" && defaultBranch != "main" {
		gitkit.Git(tb, bare, "branch", "-m", "main", defaultBranch)
		gitkit.Git(tb, bare, "symbolic-ref", "HEAD", "refs/heads/"+defaultBranch)
	}
	return bare
}

// Hub is a real, fully-wired fabric hub cloned from its own copy of the bare template.
// A two-repository hub is a warp/weft pair, and a one-repository hub is one origin.
// It is cloned through fabriccli.CloneAndWire, ready for a verb under test to run against.
type Hub struct {
	// Path is the hub root, the <name>-LYMHUB container directory.
	Path string
	// Anchor is the resolved AnchorRel value, "." or "backend".
	Anchor string
	// Location is this hub's *lymcwd.Location, obtained from lymcwd.Resolve.
	// It is never constructed by hand.
	Location *lymcwd.Location
	// Topology is the fabricengine.Topology handle every pair-creating verb call goes through.
	Topology *fabricengine.Topology
	// CodeBare is this hub's own copy of the warp bare remote.
	// In a one-repository hub it names the one origin, as RecordsBare does.
	CodeBare string
	// RecordsBare is this hub's own copy of the weft bare remote.
	// In a one-repository hub it names the one origin, as CodeBare does.
	RecordsBare string
	// WeftBase is the anchor-joined weft directory, copied verbatim from CloneResult.WeftBase.
	// fabricengine's CloneHub computes it as the weft worktree joined with the anchor.
	// It is the path a module loader reads config from at this hub's anchor.
	// It is not the same as PrimeRecords, which returns the un-anchored weft root:
	// the two coincide at the "." anchor and differ at any other anchor.
	// Config written to the un-anchored root at another anchor is a file no module loader reads,
	// and no error reports it.
	// hubforge.SeedConfig therefore writes to this path.
	WeftBase string
	// Container is the tb.TempDir() the hub was cloned into.
	Container string
	// Mutations is the mutation record fabriccli.CloneAndWire produced while building this hub.
	// It is copied verbatim from CloneResult.Mutated().
	// A test asserts the record's shape through it, without rebuilding the bare-template machinery.
	Mutations fabriclayout.Mutations
}

// PrimeWorktree returns the path to this hub's prime warp worktree, the warp repository itself rather than a pair.
func (h *Hub) PrimeWorktree() string {
	return h.Location.WorktreePath()
}

// PrimeRecords returns the path to the weft sibling paired with the prime warp worktree.
// It is the un-anchored weft worktree root, not the anchor-joined path.
// To seed config the prime reads, use hubforge.SeedBoltConfig;
// to seed the weft's own config, use h.WeftBase with hubforge.SeedConfig.
// At a non-"." anchor, config written to this path is a file no module loader reads, and no error reports it.
func (h *Hub) PrimeRecords() string {
	return fabricengine.RecordsWorktree(h.Location)
}

// BoardDir returns the path to this hub's Bolt checkout directory, the repo-wide weft:main checkout.
func (h *Hub) BoardDir() string {
	return fabriclayout.BoardDir(h.Path)
}

// PairCodeWorktree returns the path to slug's warp worktree.
func (h *Hub) PairCodeWorktree(slug string) string {
	return fabricengine.WorktreePath(h.Location, slug)
}

// PairRecordsSibling returns the path to slug's weft sibling worktree.
func (h *Hub) PairRecordsSibling(slug string) string {
	return fabricengine.RecordsWorktreePath(h.Location, slug)
}

// PairPushSpawn returns the detached push request naming both worktrees of slug's pair.
// It lets a test that may not name the two sides drive a detached push of the pair.
func (h *Hub) PairPushSpawn(slug string) fabriclayout.PushSpawn {
	return fabriclayout.PushSpawn{WarpPath: h.PairCodeWorktree(slug), WeftPath: h.PairRecordsSibling(slug)}
}

// NewHub builds a real fabric hub at anchor ("." or "backend").
// It copies the cached bare template into tb's own temp dir, then drives fabriccli.CloneAndWire against the copies.
// It calls CloneAndWire rather than replicating the wiring sequence by hand.
// fabricengine.CloneHub alone yields a partial hub: warp and weft clones, a board, an anchor marker and a warp binding.
// It has no junctions and no repo-wide fabric.yaml.
// Without those, these path-ownership kinds are unreachable:
// `ownedWiredJunction`, `ownedDriftedWiredJunction` and `ownedUnderGeometryRoot`.
// The hub CloneAndWire returns has a clean weft prime worktree.
// Each per-worktree module's repo default is committed on the board,
// and the prime carries only the per-worktree config files the records repository already held.
// The clone's build stamp is removed, so a start verb driven in a test walks the hub as on a binary change.
// It calls tb.Fatalf on any error.
func NewHub(tb testing.TB, anchor string) *Hub {
	tb.Helper()

	defer markFixtureBuild()()

	warpBare, weftBare := copyBares(tb)
	container := tb.TempDir()

	hub, _ := cloneHub(tb, anchor, warpBare, weftBare, container, false)

	// Registered after copyBares and the container's tb.TempDir() call.
	// LIFO cleanup then runs junction removal before Go's tb.TempDir() cleanup removes the container.
	// A junction still wired when os.RemoveAll walks into it is a Win11 correctness bug, not a POSIX one.
	// The order must hold on every platform, even though only Windows can observe it directly.
	RegisterTeardown(tb, hub.Path)

	return hub
}

// OneRepoOptions are the parameters of NewOneRepoHub.
type OneRepoOptions struct {
	// Anchor is the hub's anchor, "." or "backend"; empty means ".".
	Anchor string
	// DefaultBranch is the code branch origin's HEAD names; empty keeps the template's main.
	DefaultBranch string
}

// NewOneRepoHub builds a real one-repository hub: one origin holding the code, the records and the board.
// It takes an origin from CopyCodeBare.
// It seeds the hub with the clone behind `lym fabric clone --single-repo <url>`, run through fabriccli.CloneAndWire.
// The returned Hub's CodeBare and RecordsBare both name the origin.
// It calls tb.Fatalf on any error.
func NewOneRepoHub(tb testing.TB, opts OneRepoOptions) *Hub {
	tb.Helper()

	defer markFixtureBuild()()

	anchor := opts.Anchor
	if anchor == "" {
		anchor = "."
	}
	bare := CopyCodeBare(tb, opts.DefaultBranch)
	container := tb.TempDir()

	hub, _ := cloneHub(tb, anchor, bare, bare, container, true)

	// Registered after the origin's copy and the container's tb.TempDir() call, as NewHub registers it.
	RegisterTeardown(tb, hub.Path)

	return hub
}

// CloneSecond clones a second hub from h's bares, at h's anchor, into a container of tb's own.
// It stands for a second machine working on the same remote.
// The second hub shares h's remotes and nothing else, so a push from either reaches the other through them.
// A one-repository hub has one origin, so its second clone is a plain one-URL clone that joins the origin's board.
// It calls tb.Fatalf on any error.
func CloneSecond(tb testing.TB, h *Hub) *Hub {
	tb.Helper()

	defer markFixtureBuild()()

	container := tb.TempDir()
	second, _ := cloneHub(tb, h.Anchor, h.CodeBare, h.RecordsBare, container, false)
	RegisterTeardown(tb, second.Path)
	return second
}

// cloneHub drives fabriccli.CloneAndWire at anchor against the given bares, into the existing container directory.
// A weftBare equal to warpBare is one origin: the clone is a one-URL clone, and a seed with singleRepo.
// It returns the Hub and the prime cwd its Location was resolved from.
// It calls tb.Fatalf on any error.
func cloneHub(tb testing.TB, anchor, warpBare, weftBare, container string, singleRepo bool) (*Hub, string) {
	tb.Helper()
	InstallRequiredSeams()

	subpath := ""
	if anchor != "." {
		subpath = anchor
	}

	cloneOptions := fabriclayout.CloneOptions{
		WeftURL:    filepath.ToSlash(weftBare),
		Subpath:    subpath,
		Shortname:  TestShortname,
		SingleRepo: singleRepo,
	}
	if weftBare != warpBare {
		cloneOptions.WarpURL = filepath.ToSlash(warpBare)
	}
	res, err := fabriccli.CloneAndWire(container, cloneOptions)
	if err != nil {
		tb.Fatalf("NewHub: CloneAndWire: %v", err)
	}

	// The clone's walk stamped the build.
	// Removing the stamp makes a start verb driven in a test walk the hub as on a binary change.
	// The seeded repo defaults stay committed.
	stamp := hubreconcile.Geometry{BoardDir: res.BoardDir}.StampPath()
	if err := os.Remove(stamp); err != nil && !os.IsNotExist(err) {
		tb.Fatalf("NewHub: remove the clone's build stamp %s: %v", stamp, err)
	}

	// The clone's walk hands the board's push to a detached sync, which a test binary never spawns.
	// So the hub-wide commit is pushed here, and the board starts clean against its upstream.
	if _, err := fabricengine.NewBolt(res.BoardDir).Push(fabricengine.SyncOptions{}); err != nil {
		tb.Fatalf("NewHub: push the clone's board commit: %v", err)
	}

	loc, err := lymcwd.Resolve(res.PrimeCwd)
	if err != nil {
		tb.Fatalf("NewHub: lymcwd.Resolve(%s): %v", res.PrimeCwd, err)
	}

	forgetCloneCorrespondence(tb, res.WeftBase, loc)

	return &Hub{
		Path:        res.HubPath,
		Anchor:      res.Anchor,
		Location:    loc,
		Topology:    fabricengine.NewTopology(fabricengine.Config{}),
		CodeBare:    warpBare,
		RecordsBare: weftBare,
		WeftBase:    res.WeftBase,
		Container:   container,
		Mutations:   res.Mutated(),
	}, res.PrimeCwd
}

// forgetCloneCorrespondence drops the Warp-SHA trailer that the clone's walk put on the weft prime's reconcile commit.
// It also drops the correspondence entry that came with the trailer.
// A fresh fixture hub starts with no warp-to-weft correspondence, so a scenario sees only what it records itself.
// The commit is local to the prime's branch, so rewording it leaves no remote diverged.
func forgetCloneCorrespondence(tb testing.TB, weftBase string, loc *lymcwd.Location) {
	tb.Helper()

	message := gitkit.Git(tb, weftBase, "log", "-1", "--format=%B")
	if !strings.Contains(message, fabriclayout.WarpSHATrailerKey+":") {
		return
	}
	subject := gitkit.Git(tb, weftBase, "log", "-1", "--format=%s")
	gitkit.MustRun(tb, weftBase, "git", "commit", "--amend", "--allow-empty", "-m", subject)

	f, err := fabricengine.Open(loc)
	if err != nil {
		tb.Fatalf("NewHub: fabricengine.Open(%s): %v", weftBase, err)
	}
	if err := f.RebuildIndex(); err != nil {
		tb.Fatalf("NewHub: RebuildIndex after rewording the clone's reconcile commit: %v", err)
	}
}

// RegisterTeardown installs a tb.Cleanup that removes every junction under hubPath.
// The cleanup runs before Go's own tb.TempDir() cleanup removes the container directory the hub lives in.
// It walks the hub root with filepath.WalkDir, calling fslink.IsLink on every entry.
// fslink.Remove removes each link found.
//
// Discovery is slug-free by design: the walk never consults a slug list.
// A broad engine test's pairs are created by the verb under test, and some are destroyed by it.
// Enumerating worktrees through fabric would need fabric to still work on a hub those tests corrupt.
//
// A missing hub directory, such as a worktree removed by hand mid-test, yields no entries from WalkDir.
// fslink.Remove is documented idempotent, so neither case needs a special branch.
//
// Errors from WalkDir, IsLink and Remove are reported with tb.Logf and never with tb.Fatalf or tb.Errorf:
// teardown must not fail a test that already passed.
func RegisterTeardown(tb testing.TB, hubPath string) {
	tb.Helper()

	tb.Cleanup(func() {
		walkErr := filepath.WalkDir(hubPath, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				tb.Logf("hubforge: teardown walk %s: %v", path, err)
				return nil
			}

			isLink, err := fslink.IsLink(path)
			if err != nil {
				tb.Logf("hubforge: teardown IsLink %s: %v", path, err)
				return nil
			}
			if !isLink {
				return nil
			}

			if err := fslink.Remove(path); err != nil {
				tb.Logf("hubforge: teardown Remove %s: %v", path, err)
			}
			// WalkDir reports a link as a non-directory entry, which it never descends into.
			// Returning nil here therefore keeps the walk out of it.
			// Returning filepath.SkipDir here would skip the remaining files in the containing directory.
			// That would leave the sibling junctions wired.
			return nil
		})
		if walkErr != nil {
			tb.Logf("hubforge: teardown walk %s: %v", hubPath, walkErr)
		}
	})
}

// AddPair drives h.Topology.Add for slug against h with zero AddOptions, fataling on error.
// Several verb tests need a pair to exist before the verb under test runs.
func AddPair(tb testing.TB, h *Hub, slug string) fabriclayout.AddResult {
	tb.Helper()

	return AddPairWith(tb, h, slug, fabricengine.AddOptions{})
}

// AddPairWith drives h.Topology.Add for slug against h with opts, fataling on error.
// It then pushes the new pair in the foreground unless opts skip pushing.
// Add pushes nothing itself.
// The foreground push stands in for the detached push a production caller spawns.
// Fixtures therefore see both branches on the remotes.
func AddPairWith(tb testing.TB, h *Hub, slug string, opts fabricengine.AddOptions) fabriclayout.AddResult {
	tb.Helper()

	defer markFixtureBuild()()

	res, err := h.Topology.Add(h.Location, slug, opts)
	if err != nil {
		tb.Fatalf("AddPairWith(%s): %v", slug, err)
	}
	if _, err := fabricengine.CoalescePushBothAt(res.Path, fabricengine.RecordsWorktreePath(h.Location, slug), fabricengine.SyncOptions{SkipGit: opts.SkipGit, SkipPush: opts.SkipPush, BackoffSleep: opts.BackoffSleep}); err != nil {
		tb.Fatalf("AddPairWith(%s): push the new pair: %v", slug, err)
	}
	return res
}

// OpenFabric opens the fabric handle on h's prime worktree, fataling on error.
func OpenFabric(tb testing.TB, h *Hub) *fabricengine.Fabric {
	tb.Helper()

	loc, err := lymcwd.ResolveWorktree(h.PrimeWorktree())
	if err != nil {
		tb.Fatalf("OpenFabric: ResolveWorktree(%s): %v", h.PrimeWorktree(), err)
	}
	f, err := fabricengine.Open(loc)
	if err != nil {
		tb.Fatalf("OpenFabric: Open(%s): %v", h.PrimeWorktree(), err)
	}
	return f
}

// initScratchRepo initializes a git repository at dir on branch main, with a commit identity.
// It disables fsmonitor and auto-maintenance, and panics on failure.
func initScratchRepo(dir string) {
	mustGit(dir, "init", "-b", "main")
	gitDir := filepath.Join(dir, ".git")
	if err := gitkit.WriteFixtureGitConfig(gitDir, false); err != nil {
		panic(err)
	}
	stripHookSamples(filepath.Join(gitDir, "hooks"))
}

// initBareRepo initializes a bare git repository at dir with fsmonitor and auto-maintenance disabled.
// It panics if dir already exists.
func initBareRepo(dir string) {
	if err := os.Mkdir(dir, 0o755); err != nil {
		panic(err)
	}
	mustGit(dir, "init", "--bare")
	if err := gitkit.WriteFixtureGitConfig(dir, true); err != nil {
		panic(err)
	}
	stripHookSamples(filepath.Join(dir, "hooks"))
}

// commitAll stages every change in dir and creates a commit, panicking on failure.
func commitAll(dir, message string) {
	mustGit(dir, "add", ".")
	mustGit(dir, "commit", "-m", message)
}

// mustGit runs a git subcommand in dir and panics on non-zero exit.
// It panics rather than taking a testing.TB: the template builder runs once per test binary through sync.Once.
// Not every caller has a testing.TB in scope at that point.
// Every git spawn in this file goes through it, so no git failure is silently ignored.
func mustGit(dir string, args ...string) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), gitkit.FixtureGitEnv+"=1")
	if output, err := cmd.CombinedOutput(); err != nil {
		panic("git " + strings.Join(args, " ") + ": " + err.Error() + "; " + string(output))
	}
}

// stripHookSamples removes every *.sample file from hooksDir on a best-effort basis and ignores errors.
func stripHookSamples(hooksDir string) {
	matches, err := filepath.Glob(filepath.Join(hooksDir, "*.sample"))
	if err != nil {
		return
	}
	for _, match := range matches {
		_ = os.Remove(match)
	}
}

// copyDirRecursive recursively copies the directory tree at src to dest and fails on any symlink in it.
// A template must stay plain files and directories, so a symlink is an error.
func copyDirRecursive(src, dest string) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	if err := os.Mkdir(dest, 0o755); err != nil {
		return err
	}

	return filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}

		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		destPath := filepath.Join(dest, rel)

		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("copyDirRecursive: symlink not allowed in template: %s", path)
		}

		if d.IsDir() {
			info, err := d.Info()
			if err != nil {
				return err
			}
			return os.MkdirAll(destPath, info.Mode())
		}

		srcFile, err := os.Open(path)
		if err != nil {
			return err
		}
		defer srcFile.Close()

		destFile, err := os.Create(destPath)
		if err != nil {
			return err
		}
		defer destFile.Close()

		if _, err := io.Copy(destFile, srcFile); err != nil {
			return err
		}

		info, err := d.Info()
		if err != nil {
			return err
		}
		return os.Chmod(destPath, info.Mode())
	})
}
