// broadrig_test.go is the shared rig of the package's broad tests.
// It holds the registered hub template with its pairs.
// It also holds the production Deps of a local landing and the parent-side assertion.

package landingshed_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/parentlock"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/summaryparser"
	"github.com/Knatte18/loomyard/internal/testkit/tmuxrec"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

// landingRigParentSlug is the slug, and the branch, of the pair a rig's task pair lands into.
const landingRigParentSlug = "parent"

// trackedFile is a path and its content, committed on a hub's prime.
type trackedFile struct{ path, content string }

// plainTrackedFiles give the directory proj its own ignore rules and one tracked file.
// One more tracked file stands at the top.
var plainTrackedFiles = []trackedFile{{"proj/.gitignore", "bin/\nobj/\n"}, {"proj/src.txt", "source\n"}, {"top.txt", "top\n"}}

// plainTrackedHub is a hub whose prime commits plainTrackedFiles before the pairs task and parent are added.
var plainTrackedHub = &hubforge.Registration{
	Key:  "landingshed-plain-tracked",
	Base: hubforge.Shape{Anchor: "."},
	Build: func(tb testing.TB, h *hubforge.Hub) {
		commitTrackedFilesAndAddPairs(tb, h, plainTrackedFiles)
	},
}

// commitTrackedFilesAndAddPairs commits tracked on h's prime in order, then adds the pairs task and parent.
// The pairs fork after the commits, so both carry the files.
func commitTrackedFilesAndAddPairs(tb testing.TB, h *hubforge.Hub, tracked []trackedFile) {
	tb.Helper()
	for _, f := range tracked {
		writeWithParents(tb, filepath.Join(h.PrimeWorktree(), f.path), f.content)
		gitkit.Git(tb, h.PrimeWorktree(), "add", "-f", f.path)
		gitkit.Git(tb, h.PrimeWorktree(), "commit", "-q", "-m", "add "+f.path)
	}
	hubforge.AddPair(tb, h, "task")
	hubforge.AddPair(tb, h, landingRigParentSlug)
}

// writeWithParents writes content to path, making its parent directories first.
func writeWithParents(tb testing.TB, path, content string) {
	tb.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		tb.Fatalf("MkdirAll(%s): %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		tb.Fatalf("WriteFile(%s): %v", path, err)
	}
}

// newLandingDeps builds the Deps that land the pair slug of h into the pair landingRigParentSlug, alone and locally.
// Every seam it fills holds a production value, and it writes the change description and the landing config.
// The seams it leaves nil are the ones a lone landing with no gate, ledger or owner runs without.
func newLandingDeps(t *testing.T, h *hubforge.Hub, slug string) landingshed.Deps {
	t.Helper()
	taskCode := h.PairCodeWorktree(slug)
	task := resolveLocation(t, taskCode)
	parent := resolveLocation(t, h.PairCodeWorktree(landingRigParentSlug))

	dirs := fabricengine.ConfigDirs(task)
	pairs := []yamlengine.KV{{Key: "squash", Value: "true"}}
	if _, err := configengine.Set(dirs, landingshed.ConfigSpec(), configengine.LayerDefault, pairs); err != nil {
		t.Fatalf("configengine.Set(landing): %v", err)
	}
	cfg, err := landingshed.LoadConfig(dirs, landingshed.ConfigSpec().Name)
	if err != nil {
		t.Fatalf("LoadConfig(): %v", err)
	}
	description := summaryparser.Path(loomengine.LandingDir(task))
	writeWithParents(t, description, "# A landing title\n\nA landing body.\n")

	startTime, ok := proc.StartTime(os.Getpid())
	if !ok {
		t.Fatalf("proc.StartTime(%d) found no start time", os.Getpid())
	}
	owner := parentlock.Owner{Slug: slug, Pair: taskCode, RunID: "run", PID: os.Getpid(), StartTime: startTime}
	scratch := loomengine.LoomScratchDir(task)

	return landingshed.Deps{
		WorktreeRoot:    taskCode,
		TaskBranch:      slug,
		ParentBranch:    landingRigParentSlug,
		Slug:            slug,
		DescriptionPath: description,
		StencilsDir:     hubgeom.WebsterGeometry(task).StencilsDir,
		ScratchDir:      scratch,
		RecordsDir:      loomengine.LoomDurableDir(task),
		MergeRecordPath: landingshed.MergeRecordPath(scratch),
		OpenFabric:      func() (*fabricengine.Fabric, error) { return fabricengine.Open(task) },
		OpenParentFabric: func() (*fabricengine.Fabric, error) {
			return fabricengine.Open(parent)
		},
		ReadParentTips: func(fetch bool) (fabriclayout.ParentTips, error) {
			f, err := fabricengine.Open(parent)
			if err != nil {
				return fabriclayout.ParentTips{}, err
			}
			return f.ReadParentTips(landingRigParentSlug, fetch)
		},
		TaskHead: func() (string, error) {
			return gitrepo.New(taskCode).RefSHA("refs/heads/" + slug)
		},
		Lock: landingshed.ParentLockDeps{
			Store:    &parentlock.Store{Dir: parentlock.Dir(fabriclayout.BoltDir(task.HubPath))},
			Owner:    func() (parentlock.Owner, error) { return owner, nil },
			WaitPath: parentlock.WaitRecordPath(scratch),
		},
		Shuttle: tmuxrec.IdleSession(t, "session-start-stop").Runner,
		Config:  cfg,
	}
}

// resolveLocation resolves the location of the worktree at path.
func resolveLocation(t *testing.T, path string) *lymcwd.Location {
	t.Helper()
	l, err := lymcwd.ResolveWorktree(path)
	if err != nil {
		t.Fatalf("lymcwd.ResolveWorktree(%s): %v", path, err)
	}
	return l
}

// requireParentHolds fails unless the code branch of the pair slug holds rel with content.
func requireParentHolds(t *testing.T, h *hubforge.Hub, slug, rel, content string) {
	t.Helper()
	got := gitkit.Git(t, h.PairCodeWorktree(slug), "show", slug+":"+rel)
	if want := strings.TrimSpace(content); got != want {
		t.Errorf("branch %s holds %s = %q; want %q", slug, rel, got, want)
	}
}
