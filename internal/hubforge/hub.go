// hub.go builds hubforge's real hub fixture: a fully wired fabric hub, with junctions and a repo-wide fabric.yaml,
// cloned from its own copy of the bare template.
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

// The warp/weft bare pair is built once per test binary.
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
// It returns the release of that mark.
// Concurrent builds share the mark, which stays until the last of them releases it.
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

// buildBareTemplate returns the paths of the warp and weft bare remotes, built once per test binary.
// The warp bare carries a root README plus backend/, nested/ and wts/some-task/ subdirectories in one commit,
// and its HEAD names main.
// The weft bare is empty.
// One template serves every anchor: an anchor this commit does not carry can never be requested,
// and a "."-anchored hub ignores the subdirectories.
// Both remotes have fsmonitor, auto-maintenance and gc.auto disabled, and their hook samples stripped.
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
		// git init --bare leaves HEAD on master, while the pushed branch is main.
		mustGit(warp, "symbolic-ref", "HEAD", "refs/heads/main")

		// Never push to the weft bare: a clone refuses a weft candidate whose history looks warp-shaped.
		weft := filepath.Join(tmpDir, "weft-bare")
		initBareRepo(weft)

		warpBareTemplate = warp
		weftBareTemplate = weft
	})

	return warpBareTemplate, weftBareTemplate
}

// copyBares copies the bare-pair template into tb's own tb.TempDir(),
// so each scenario pushes to its own copy and no two cells race.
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

// CopyCodeBare copies the template's code bare into tb's own temp dir and returns its path.
// A non-empty defaultBranch renames the bare's main branch to it and points the bare's HEAD at it.
// It hands a test an un-cloned origin that the test can seed, hook or clone itself.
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
	// WeftBase is the weft worktree joined with the anchor, where config is read from at this hub's anchor.
	// Seed the weft's own config here with hubforge.SeedConfig.
	// It differs from PrimeRecords, the un-anchored weft root, at every anchor but ".":
	// config written to that root at such an anchor is never read, and no error reports it.
	WeftBase string
	// Container is the tb.TempDir() the hub was cloned into.
	Container string
	// Mutations is the mutation record of the clone that built this hub, verbatim.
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
// The hub lives in tb's own temp dir, cloned from its own copy of the bare template,
// with its junctions wired and a repo-wide fabric.yaml.
// Its weft prime worktree is clean.
// Each per-worktree module's repo default is committed on the board,
// and the prime carries only the per-worktree config files the records repository already held.
// The clone's build stamp is removed, so a start verb driven in a test walks the hub as on a binary change.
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
// It seeds the hub with the clone behind `lym fabric clone --single-repo <url>`.
// The returned Hub's CodeBare and RecordsBare both name the origin.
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
func CloneSecond(tb testing.TB, h *Hub) *Hub {
	tb.Helper()

	defer markFixtureBuild()()

	container := tb.TempDir()
	second, _ := cloneHub(tb, h.Anchor, h.CodeBare, h.RecordsBare, container, false)
	RegisterTeardown(tb, second.Path)
	return second
}

// cloneHub clones a hub at anchor from the given bares into the existing container directory.
// A weftBare equal to warpBare is one origin: the clone is a one-URL clone, and a seed with singleRepo.
// It returns the Hub and the prime cwd its Location was resolved from.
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

	// Without the clone's build stamp, a start verb driven in a test walks the hub as on a binary change.
	// The seeded repo defaults stay committed.
	stamp := hubreconcile.Geometry{BoardDir: res.BoardDir}.StampPath()
	if err := os.Remove(stamp); err != nil && !os.IsNotExist(err) {
		tb.Fatalf("NewHub: remove the clone's build stamp %s: %v", stamp, err)
	}

	// A test binary never spawns the detached sync that would push the clone's hub-wide commit,
	// so the push here is what starts the board clean against its upstream.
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

// forgetCloneCorrespondence drops the Warp-SHA trailer from the clone's reconcile commit on the weft prime.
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

// RegisterTeardown installs a tb.Cleanup that removes every junction under hubPath, also on a hub a test has corrupted.
// Call it after the tb.TempDir() call that made the hub's container directory,
// so that the junctions are gone before Go's cleanup removes that directory.
// A worktree removed by hand mid-test is not an error.
// A failure is only logged: teardown must not fail a test that already passed.
func RegisterTeardown(tb testing.TB, hubPath string) {
	tb.Helper()

	tb.Cleanup(func() {
		// Never find the junctions through a list of worktrees from fabric:
		// that needs fabric to still work on a hub a test may have corrupted.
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

// AddPair adds a pair for slug to h with zero AddOptions.
func AddPair(tb testing.TB, h *Hub, slug string) fabriclayout.AddResult {
	tb.Helper()

	return AddPairWith(tb, h, slug, fabricengine.AddOptions{})
}

// AddPairWith adds a pair for slug to h with opts.
// Unless opts skip pushing, it then pushes the new pair in the foreground,
// in place of the detached push of production, so fixtures see both branches on the remotes.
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

// OpenFabric opens the fabric handle on h's prime worktree.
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
// It disables fsmonitor and auto-maintenance.
func initScratchRepo(dir string) {
	mustGit(dir, "init", "-b", "main")
	gitDir := filepath.Join(dir, ".git")
	if err := gitkit.WriteFixtureGitConfig(gitDir, false); err != nil {
		panic(err)
	}
	stripHookSamples(filepath.Join(gitDir, "hooks"))
}

// initBareRepo initializes a bare git repository at dir with fsmonitor and auto-maintenance disabled.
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

// commitAll stages every change in dir and creates a commit.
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

// stripHookSamples removes every *.sample file from hooksDir on a best-effort basis.
func stripHookSamples(hooksDir string) {
	matches, err := filepath.Glob(filepath.Join(hooksDir, "*.sample"))
	if err != nil {
		return
	}
	for _, match := range matches {
		_ = os.Remove(match)
	}
}

// copyDirRecursive copies the directory tree at src to dest.
// A template must stay plain files and directories.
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
