// preflight_integration_test.go drives the package's checks and predicates end-to-end against real git fixtures.
// The fixtures are a paired code+fabric worktree with a wired _lym junction.
// One ordered flow builds a hub once and checks the tier-1/tier-2 pass/fail scenarios of a root-anchored hub on it.
// It undoes each corruption before the next step.
// A second hub covers a subpath anchor.
// It is integration-tagged because it spawns git via hubforge fixtures (Test Tier Purity Invariant).
//
// It is a package preflight_test file, not an in-package test.
// An in-package fixture test importing internal/hubforge would close a compile cycle:
// internal/hubforge imports internal/fabriccli, and internal/preflight sits inside that dependency set.
// Check, CheckResolved and HubPresent are exported, and export_test.go exposes Wired.

package preflight_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/fslink"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/preflight"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// setupAnchoredFixture builds a fully-configured real hub anchored at anchor.
// It returns the hub and the slug for WireJunctionsWith.
func setupAnchoredFixture(t *testing.T, anchor string) (*hubforge.Hub, string) {
	t.Helper()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: anchor})
	slug := filepath.Base(h.Location.WorktreePath())

	hubforge.SeedFabricConfig(t, h, "branch_prefix: \"\"\npathspec: _extra\n")

	if err := fabricengine.WireJunctionsWith(nil, h.Location, slug, []string{"_lym", lymdirs.DotLymDirName, "_extra"}); err != nil {
		t.Fatalf("WireJunctionsWith: %v", err)
	}

	// The wired junctions materialize into the paired-sibling worktree's own git repo, where they start out untracked.
	// Commit them so a fresh fixture is clean on both sides.
	// CheckResolved's worktree-clean check covers the paired sibling too.
	// The commit is --allow-empty: the records prime arrives clean.
	// .lym is excluded through the records repo's .git/info/exclude,
	// and the _extra junction target is an empty directory that git does not track.
	// Keep the commit even though it is empty.
	// Removing it would silently drop the guarantee if a future fixture change reintroduces untracked records content.
	gitkit.MustRun(t, h.PrimeRecords(), "git", "add", "-A")
	gitkit.MustRun(t, h.PrimeRecords(), "git", "commit", "--allow-empty", "-m", "seed junctions")

	return h, slug
}

// assertCheckSet asserts that got's Failures carry exactly the given CheckID set
// (order-independent). An empty want asserts Report.OK.
func assertCheckSet(t *testing.T, got preflight.Report, want ...preflight.CheckID) {
	t.Helper()

	if len(want) == 0 {
		if !got.OK || len(got.Failures) != 0 {
			t.Errorf("Report = %+v; want OK with no failures", got)
		}
		return
	}

	if got.OK {
		t.Errorf("Report.OK = true; want failures %v", want)
	}

	wantSet := make(map[preflight.CheckID]bool, len(want))
	for _, c := range want {
		wantSet[c] = true
	}
	gotSet := make(map[preflight.CheckID]bool, len(got.Failures))
	for _, f := range got.Failures {
		gotSet[f.Check] = true
	}

	for c := range wantSet {
		if !gotSet[c] {
			t.Errorf("Report.Failures = %+v; missing expected CheckID %q", got.Failures, c)
		}
	}
	for c := range gotSet {
		if !wantSet[c] {
			t.Errorf("Report.Failures = %+v; unexpected CheckID %q", got.Failures, c)
		}
	}
}

// assertCheckResolved runs CheckResolved on l and asserts its exact CheckID set.
func assertCheckResolved(t *testing.T, l *lymcwd.Location, want ...preflight.CheckID) {
	t.Helper()
	report, err := preflight.CheckResolved(l)
	if err != nil {
		t.Fatalf("CheckResolved: %v", err)
	}
	assertCheckSet(t, report, want...)
}

// corruption breaks a healthy hub one way and returns the function that undoes it.
type corruption func(t *testing.T, h *hubforge.Hub, slug string) (restore func(t *testing.T))

// rename moves from to to and returns the function that moves it back.
func rename(t *testing.T, from, to string) func(t *testing.T) {
	t.Helper()
	if err := os.Rename(from, to); err != nil {
		t.Fatalf("rename %s to %s: %v", from, to, err)
	}
	return func(t *testing.T) {
		t.Helper()
		if err := os.Rename(to, from); err != nil {
			t.Fatalf("rename %s back to %s: %v", to, from, err)
		}
	}
}

// writeUntracked writes an untracked file into dir, dirtying that worktree, and returns the function that removes it.
func writeUntracked(t *testing.T, dir string) func(t *testing.T) {
	t.Helper()
	path := filepath.Join(dir, "untracked.txt")
	if err := os.WriteFile(path, []byte("new"), 0o644); err != nil {
		t.Fatalf("write untracked file in %s: %v", dir, err)
	}
	return func(t *testing.T) {
		t.Helper()
		if err := os.Remove(path); err != nil {
			t.Fatalf("remove %s: %v", path, err)
		}
	}
}

// modifyReadme overwrites the prime worktree's tracked README and stages it when stage is set.
// It returns the function that restores README from HEAD in both the index and the worktree.
func modifyReadme(t *testing.T, h *hubforge.Hub, stage bool) func(t *testing.T) {
	t.Helper()
	readme := filepath.Join(h.PrimeWorktree(), "README")
	if err := os.WriteFile(readme, []byte("modified"), 0o644); err != nil {
		t.Fatalf("modify README: %v", err)
	}
	if stage {
		gitkit.MustRun(t, h.PrimeWorktree(), "git", "add", "README")
	}
	return func(t *testing.T) {
		t.Helper()
		gitkit.MustRun(t, h.PrimeWorktree(), "git", "checkout", "HEAD", "--", "README")
	}
}

// divergeCodeBranch moves the prime worktree onto a new branch its paired sibling lacks.
// It returns the function that moves the worktree back and deletes the branch.
func divergeCodeBranch(t *testing.T, h *hubforge.Hub) func(t *testing.T) {
	t.Helper()
	original := gitkit.CurrentBranch(t, h.PrimeWorktree())
	gitkit.MustRun(t, h.PrimeWorktree(), "git", "checkout", "-q", "-b", "code-only")
	return func(t *testing.T) {
		t.Helper()
		gitkit.MustRun(t, h.PrimeWorktree(), "git", "checkout", "-q", original)
		gitkit.MustRun(t, h.PrimeWorktree(), "git", "branch", "-D", "code-only")
	}
}

// breakJunction replaces the junction at link with what replace puts there.
// It returns the function that recreates the junction with its original target.
// replace returns any directory it created away from link, for the restore to remove too.
func breakJunction(t *testing.T, link string, replace func(t *testing.T, link string) (elsewhere string)) func(t *testing.T) {
	t.Helper()
	target, err := fslink.RawTarget(link)
	if err != nil {
		t.Fatalf("read junction %s: %v", link, err)
	}
	if err := fslink.Remove(link); err != nil {
		t.Fatalf("remove junction %s: %v", link, err)
	}
	elsewhere := replace(t, link)
	return func(t *testing.T) {
		t.Helper()
		for _, path := range []string{link, elsewhere} {
			if path == "" {
				continue
			}
			if err := os.RemoveAll(path); err != nil {
				t.Fatalf("remove %s: %v", path, err)
			}
		}
		if err := fslink.CreateDirLink(link, target); err != nil {
			t.Fatalf("recreate junction %s -> %s: %v", link, target, err)
		}
	}
}

// step is one named step of an ordered flow over a shared fixture.
type step struct {
	name string
	run  func(t *testing.T)
}

// failureRow is a corruption of a healthy hub and the exact CheckID set CheckResolved classifies it as.
type failureRow struct {
	name    string
	corrupt corruption
	want    []preflight.CheckID
}

// failureRows returns CheckResolved's failure rows.
//
// A fabricengine.PrimeName failure short-circuits to a geometry failure alone.
// The three dirty-repo shapes classify as worktree-clean on both sides of the pair:
// an untracked file, a tracked file modified, and a staged file.
// A removed paired-sibling worktree reports fabric-ready, and a branch mismatch classifies as fabric-sync, not junction.
// Healthy's junction-drift shapes classify as junction through its typed Cause, not a substring match:
// missing, not-a-link and points-elsewhere, each checked on both junctions, _lym and a second, non-_lym one.
// A repo-wide fabric.yaml that fails to load classifies as junction as well, not as a distinct CheckID of its own.
// Independently tripped checks, a dirty code side and a branch-diverged pair, are both collected into one Report.
// The first tripped check does not short-circuit the rest.
func failureRows() []failureRow {
	rows := []failureRow{
		{
			// Break `git worktree list --porcelain` at the anchor path.
			// CheckResolved starts from an already-resolved Location and never re-resolves it,
			// so the failure comes from PrimeName, not from lymcwd.Resolve.
			name: "PrimeNameFailure",
			corrupt: func(t *testing.T, h *hubforge.Hub, slug string) func(t *testing.T) {
				dotGit := filepath.Join(h.Location.WorktreePath(), ".git")
				return rename(t, dotGit, dotGit+".aside")
			},
			want: []preflight.CheckID{preflight.CheckGeometry},
		},
		{
			name: "DirtyCodeSide",
			corrupt: func(t *testing.T, h *hubforge.Hub, slug string) func(t *testing.T) {
				return writeUntracked(t, h.PrimeWorktree())
			},
			want: []preflight.CheckID{preflight.CheckWorktreeClean},
		},
		{
			name: "DirtyPairedSide",
			corrupt: func(t *testing.T, h *hubforge.Hub, slug string) func(t *testing.T) {
				return writeUntracked(t, h.PrimeRecords())
			},
			want: []preflight.CheckID{preflight.CheckWorktreeClean},
		},
		{
			name: "DirtyCodeSideTrackedModified",
			corrupt: func(t *testing.T, h *hubforge.Hub, slug string) func(t *testing.T) {
				return modifyReadme(t, h, false)
			},
			want: []preflight.CheckID{preflight.CheckWorktreeClean},
		},
		{
			name: "DirtyCodeSideStaged",
			corrupt: func(t *testing.T, h *hubforge.Hub, slug string) func(t *testing.T) {
				return modifyReadme(t, h, true)
			},
			want: []preflight.CheckID{preflight.CheckWorktreeClean},
		},
		{
			name: "DirtyBothSides",
			corrupt: func(t *testing.T, h *hubforge.Hub, slug string) func(t *testing.T) {
				restoreCode := writeUntracked(t, h.PrimeWorktree())
				restoreRecords := writeUntracked(t, h.PrimeRecords())
				return func(t *testing.T) {
					restoreCode(t)
					restoreRecords(t)
				}
			},
			want: []preflight.CheckID{preflight.CheckWorktreeClean},
		},
		{
			name: "FabricNotReady",
			corrupt: func(t *testing.T, h *hubforge.Hub, slug string) func(t *testing.T) {
				return rename(t, h.PrimeRecords(), h.PrimeRecords()+".aside")
			},
			want: []preflight.CheckID{preflight.CheckFabricReady},
		},
		{
			name: "BranchMismatch",
			corrupt: func(t *testing.T, h *hubforge.Hub, slug string) func(t *testing.T) {
				return divergeCodeBranch(t, h)
			},
			want: []preflight.CheckID{preflight.CheckFabricSync},
		},
		{
			name: "ConfigLoadFailed",
			corrupt: func(t *testing.T, h *hubforge.Hub, slug string) func(t *testing.T) {
				configPath := configengine.ConfigFile(fabriclayout.BoardDir(h.Location.HubPath), "fabric")
				original, err := os.ReadFile(configPath)
				if err != nil {
					t.Fatalf("read repo-wide fabric config: %v", err)
				}
				if err := os.WriteFile(configPath, []byte("not: [valid: yaml"), 0o644); err != nil {
					t.Fatalf("corrupt repo-wide fabric config: %v", err)
				}
				return func(t *testing.T) {
					if err := os.WriteFile(configPath, original, 0o644); err != nil {
						t.Fatalf("restore repo-wide fabric config: %v", err)
					}
				}
			},
			want: []preflight.CheckID{preflight.CheckJunction},
		},
		{
			name: "DirtyAndBranchDiverged",
			corrupt: func(t *testing.T, h *hubforge.Hub, slug string) func(t *testing.T) {
				restoreDirty := writeUntracked(t, h.PrimeWorktree())
				restoreBranch := divergeCodeBranch(t, h)
				return func(t *testing.T) {
					restoreBranch(t)
					restoreDirty(t)
				}
			},
			want: []preflight.CheckID{preflight.CheckWorktreeClean, preflight.CheckFabricSync},
		},
	}

	shapes := []struct {
		name    string
		replace func(t *testing.T, link string) (elsewhere string)
	}{
		{
			name:    "Missing",
			replace: func(t *testing.T, link string) string { return "" },
		},
		{
			name: "NotALink",
			replace: func(t *testing.T, link string) string {
				if err := os.Mkdir(link, 0o755); err != nil {
					t.Fatalf("mkdir real dir in junction's place %s: %v", link, err)
				}
				return ""
			},
		},
		{
			name: "PointsElsewhere",
			replace: func(t *testing.T, link string) string {
				wrongTarget := filepath.Join(filepath.Dir(link), "not-the-fabric-junction-dir")
				if err := os.MkdirAll(wrongTarget, 0o755); err != nil {
					t.Fatalf("mkdir wrong target %s: %v", wrongTarget, err)
				}
				if err := fslink.CreateDirLink(link, wrongTarget); err != nil {
					t.Fatalf("CreateDirLink(%s, %s): %v", link, wrongTarget, err)
				}
				return wrongTarget
			},
		},
	}
	junctions := []struct {
		name    string
		linkFor func(h *hubforge.Hub, slug string) string
	}{
		{
			name: "Lym",
			linkFor: func(h *hubforge.Hub, slug string) string {
				return filepath.Join(h.Location.HubPath, slug, h.Location.AnchorRel, lymdirs.LymDirName)
			},
		},
		{
			name: "Extra",
			linkFor: func(h *hubforge.Hub, slug string) string {
				return filepath.Join(fabricengine.WorktreePath(h.Location, slug), h.Location.AnchorRel, "_extra")
			},
		},
	}
	for _, j := range junctions {
		for _, shape := range shapes {
			rows = append(rows, failureRow{
				name: "BrokenJunction_" + j.name + "_" + shape.name,
				corrupt: func(t *testing.T, h *hubforge.Hub, slug string) func(t *testing.T) {
					return breakJunction(t, j.linkFor(h, slug), shape.replace)
				},
				want: []preflight.CheckID{preflight.CheckJunction},
			})
		}
	}
	return rows
}

// assertLymOwnStateIsExempt leaves lym's own state under `_lym` uncommitted.
// It asserts that the worktree-clean check passes over that state.
// The state is the files that lym's stop and settle paths write into a run's directory.
// It also holds a new friction note.
// It holds a committed halt note that a reflection moved into an archive.
// It holds an agent session's usage record and a kept landing report.
// Fabric's own unscoped Clean must see the changes first, so the pass is never a gitignore's doing.
// A file under `_lym` outside the exempt state then still refuses.
// The state stays in place afterwards.
func assertLymOwnStateIsExempt(t *testing.T, h *hubforge.Hub) {
	t.Helper()
	l := h.Location

	frictionDir := loomengine.LoomFrictionDir(l)
	haltNote := filepath.Join(frictionDir, "loom-halt.md")
	writeFile(t, haltNote)
	gitkit.MustRun(t, h.PrimeRecords(), "git", "add", "-A")
	gitkit.MustRun(t, h.PrimeRecords(), "git", "commit", "-m", "commit a halt note")
	if err := os.Remove(haltNote); err != nil {
		t.Fatalf("remove %s: %v", haltNote, err)
	}
	writeFile(t, filepath.Join(loomengine.LoomFrictionDir(l)+"-20261103-120000", "loom-halt.md"))
	writeFile(t, filepath.Join(frictionDir, "Darn-Write.md"))

	runID := shedrun.SelfRunID
	runState := []string{
		shedrun.SettleRecords(l, runID),
		filepath.Join(shedrun.TacklerAttemptDir(l, runID, 1), "verdict.md"),
		filepath.Join(shedrun.ArbiterAttemptDir(l, runID, 1), "verdict.md"),
		filepath.Join(shedrun.DriveReportsDir(l, runID), "report.md"),
		shedrun.StopMarker(l, runID),
		shedrun.ConditionStopMarker(l, runID),
		shedrun.NoticeEpisodeFile(l, runID),
		shedrun.StatusFile(l, runID),
		shedrun.SeedFile(l, runID),
	}
	for _, path := range runState {
		writeFile(t, path)
	}
	sessionUsage := shedrun.SessionUsageRecord{SessionID: "db065ed3-54e1-4008-bacd-df683191b516"}
	if err := shedrun.WriteSessionUsage(shedrun.UsageDir(l), sessionUsage); err != nil {
		t.Fatalf("WriteSessionUsage: %v", err)
	}
	if _, err := shedrun.KeepLandingReport(shedrun.KeptDir(l), "row", 1, shedrun.LandingReportFixer, []byte("{}\n")); err != nil {
		t.Fatalf("KeepLandingReport: %v", err)
	}

	if clean, _, err := fabricengine.Clean(l); err != nil || clean {
		t.Fatalf("fabricengine.Clean() = (%v, %v); want (false, nil) with the run state written", clean, err)
	}
	assertCheckResolved(t, l)

	plan := filepath.Join(l.AnchorPath(), lymdirs.LymDirName, "plan", "plan.md")
	writeFile(t, plan)
	assertCheckResolved(t, l, preflight.CheckWorktreeClean)
	if err := os.Remove(plan); err != nil {
		t.Fatalf("remove %s: %v", plan, err)
	}
}

// assertCodeSideLymEntriesAreJudged removes the code side's exclude lines of lym's own entries at the anchor.
// Git then lists each of them as untracked.
// It asserts that the worktree-clean check refuses the links with the lines to add, and never names `.lym`.
// It restores the exclude file when the test ends, whether or not the assertions hold.
func assertCodeSideLymEntriesAreJudged(t *testing.T, h *hubforge.Hub) {
	t.Helper()
	l := h.Location

	excludePath := gitkit.Git(t, h.PrimeWorktree(), "rev-parse", "--git-path", "info/exclude")
	if !filepath.IsAbs(excludePath) {
		excludePath = filepath.Join(h.PrimeWorktree(), excludePath)
	}
	original, err := os.ReadFile(excludePath)
	if err != nil {
		t.Fatalf("read %s: %v", excludePath, err)
	}
	// In git status's own order.
	names := []string{".lym", ".scratch", "_extra", lymdirs.LymDirName}
	strip := map[string]bool{}
	var untracked []string
	for _, name := range names {
		strip[fabriccore.ExcludePattern(l.AnchorRel, name)] = true
		untracked = append(untracked, "?? "+filepath.ToSlash(filepath.Join(l.AnchorRel, name)))
	}
	if err := os.WriteFile(excludePath, []byte(fabriccore.WithoutExcludeLines(string(original), strip)), 0o644); err != nil {
		t.Fatalf("write %s: %v", excludePath, err)
	}
	t.Cleanup(func() {
		if err := os.WriteFile(excludePath, original, 0o644); err != nil {
			t.Errorf("restore %s: %v", excludePath, err)
		}
	})
	want := strings.Join(untracked, "\n")
	if status := strings.TrimSpace(gitkit.GitStatusPorcelain(t, h.PrimeWorktree())); status != want {
		t.Fatalf("git status --porcelain = %q; want %q with the exclude lines gone", status, want)
	}
	report, err := preflight.CheckResolved(l)
	if err != nil {
		t.Fatalf("CheckResolved: %v", err)
	}
	assertCheckSet(t, report, preflight.CheckWorktreeClean)
	prefix := ""
	if l.AnchorRel != "." {
		prefix = filepath.ToSlash(l.AnchorRel) + "/"
	}
	wantReason := "lym's own links that git does not ignore: " + prefix + ".scratch, " + prefix + "_extra, " + prefix + "_lym; " +
		"add the lines /" + prefix + ".scratch, /" + prefix + "_extra, /" + prefix + "_lym " +
		"to the repository's info/exclude, neither commit nor delete the links, then re-step"
	if len(report.Failures) == 1 && report.Failures[0].Reason != wantReason {
		t.Errorf("Reason = %q; want %q", report.Failures[0].Reason, wantReason)
	}
}

// writeFile writes a file at path, creating its directory.
func writeFile(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("create directory of %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte("{}\n"), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// TestHub runs one paired code+fabric worktree, anchored at the repository root, through named steps in one fixed order.
// The healthy steps check that CheckResolved reports the pair OK.
// Both predicates hold at the worktree and only HubPresent at the board.
// ResolveMode selects hub mode at the anchor.
// Each failure row then corrupts the hub, asserts its CheckID set and undoes the corruption,
// so the next step starts from a healthy hub again.
// The later steps leave state behind, so they run after every row that needs a clean pair.
// The steps share one fixture hub, so the test is parallel as a whole and no step is,
// and a failed step ends the flow.
// The last step must run last: it writes the anchor marker, so every step after it would see a subpath-anchored hub.
func TestHub(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h, slug := setupAnchoredFixture(t, ".")

	steps := []step{
		{
			name: "CheckResolved reports the pair OK",
			run:  func(t *testing.T) { assertCheckResolved(t, h.Location) },
		},
		{
			// Wired's true branch would otherwise be reached only through fabricengine.Ready inside CheckResolved.
			name: "both predicates hold at the worktree",
			run: func(t *testing.T) {
				cwd := h.PrimeWorktree()

				loc, ok := preflight.Wired(cwd)
				if !ok || loc == nil {
					t.Errorf("Wired(%s) = (%v, %v); want (non-nil, true)", cwd, loc, ok)
				}

				loc, ok = preflight.HubPresent(cwd)
				if !ok || loc == nil {
					t.Errorf("HubPresent(%s) = (%v, %v); want (non-nil, true)", cwd, loc, ok)
				}
			},
		},
		{
			// Pins why both predicates ship.
			// At the hub's Bolt checkout, HubPresent reports true: the hub-level lym directory exists there.
			// Wired reports false: fabricengine.Ready probes the paired sibling of the current worktree, not the hub.
			// The Bolt checkout has no paired sibling.
			name: "only HubPresent holds at the board",
			run: func(t *testing.T) {
				board := h.BoardDir()

				if _, ok := preflight.Wired(board); ok {
					t.Errorf("Wired(%s) = true; want false", board)
				}

				loc, ok := preflight.HubPresent(board)
				if !ok || loc == nil {
					t.Errorf("HubPresent(%s) = (%v, %v); want (non-nil, true)", board, loc, ok)
				}
			},
		},
		{
			name: "ResolveMode selects hub mode at the anchor",
			run: func(t *testing.T) {
				cwd := h.PrimeWorktree()

				loc, mode, err := preflight.ResolveMode(cwd)
				if err != nil {
					t.Fatalf("ResolveMode(%s) error = %v; want nil", cwd, err)
				}
				if mode != preflight.ModeHub {
					t.Errorf("ResolveMode(%s) mode = %v; want ModeHub", cwd, mode)
				}
				if loc == nil {
					t.Errorf("ResolveMode(%s) Location = nil; want non-nil", cwd)
				}
			},
		},
	}

	for _, tt := range failureRows() {
		steps = append(steps, step{
			name: tt.name,
			run: func(t *testing.T) {
				restore := tt.corrupt(t, h, slug)
				assertCheckResolved(t, h.Location, tt.want...)
				restore(t)
			},
		})
	}

	steps = append(steps, []step{
		{
			// The second, non-`_lym` junction is missing while `_lym` is healthy.
			// CheckResolved must classify this as CheckJunction, never CheckFabricSync, and it blocks the run.
			// A single Reconcile call repairs the missing junction: it adds the junction and materialises its fabric-side target.
			name: "Reconcile repairs a missing optional junction",
			run: func(t *testing.T) {
				extraLink := filepath.Join(fabricengine.WorktreePath(h.Location, slug), h.Location.AnchorRel, "_extra")
				if err := fslink.Remove(extraLink); err != nil {
					t.Fatalf("remove the optional junction to simulate a worktree missing it: %v", err)
				}
				assertCheckResolved(t, h.Location, preflight.CheckJunction)

				// Reconcile must report JunctionRepointed for the repair, never AlreadyHealthy.
				topology := fabricengine.NewTopology(fabricengine.Config{})
				result, err := topology.Reconcile(h.Location)
				if err != nil {
					t.Fatalf("Reconcile: %v", err)
				}
				var found bool
				for _, pair := range result.Pairs {
					if pair.CodeWorktree != filepath.ToSlash(h.Location.WorktreePath()) {
						continue
					}
					found = true
					if pair.Action != fabriclayout.ReconcileActionJunctionRepointed {
						t.Errorf("Reconcile Action = %q; want %q", pair.Action, fabriclayout.ReconcileActionJunctionRepointed)
					}
					if pair.Error != "" {
						t.Errorf("Reconcile Error = %q; want empty", pair.Error)
					}
				}
				if !found {
					t.Fatalf("Reconcile result has no pair for the worktree %s: %+v", h.Location.WorktreePath(), result.Pairs)
				}

				if isLink, err := fslink.IsLink(extraLink); err != nil || !isLink {
					t.Fatalf("optional junction %s not restored by Reconcile: isLink=%v err=%v", extraLink, isLink, err)
				}
				assertCheckResolved(t, h.Location)
			},
		},
		{
			// A wired hub worktree's subdirectory arrives as lymcwd.ErrCwdOutsideAnchor, as a plain repo's subdirectory does.
			// ResolveMode therefore re-probes for hub geometry via lymcwd.ResolveWorktree.
			// The error class alone cannot decide the mode.
			name: "ResolveMode refuses a wired worktree's subdirectory",
			run: func(t *testing.T) {
				sub := filepath.Join(h.PrimeWorktree(), "mode-probe")
				if err := os.Mkdir(sub, 0o755); err != nil {
					t.Fatalf("mkdir %s: %v", sub, err)
				}

				loc, mode, err := preflight.ResolveMode(sub)
				if err == nil {
					t.Fatalf("ResolveMode(%s) error = nil; want non-nil", sub)
				}
				if !errors.Is(err, lymcwd.ErrCwdOutsideAnchor) {
					t.Errorf("ResolveMode(%s) error = %v; want wrapped ErrCwdOutsideAnchor", sub, err)
				}
				// The gated error, not the second probe's, must reach the operator.
				// The message must name the anchor marker file, so a substitution of the second probe's error fails here.
				if !strings.Contains(err.Error(), lymcwd.AnchorFileName) {
					t.Errorf("ResolveMode(%s) error = %v; want message naming %s", sub, err, lymcwd.AnchorFileName)
				}
				if mode != preflight.Mode(0) {
					t.Errorf("ResolveMode(%s) mode = %v; want the zero Mode value", sub, mode)
				}
				if loc != nil {
					t.Errorf("ResolveMode(%s) Location = %+v; want nil", sub, loc)
				}
			},
		},
		{
			// A hub whose Bolt checkout has no _lym is a known residual of the design, not a bug.
			// Nothing on disk distinguishes it from a plain git repo at that point,
			// so it degrades to standalone rather than refusing.
			name: "ResolveMode degrades a hub missing its board _lym to standalone",
			run: func(t *testing.T) {
				cwd := h.PrimeWorktree()

				boardLym := filepath.Join(h.BoardDir(), lymdirs.LymDirName)
				restore := rename(t, boardLym, boardLym+".aside")

				loc, mode, err := preflight.ResolveMode(cwd)
				if err != nil {
					t.Fatalf("ResolveMode(%s) error = %v; want nil", cwd, err)
				}
				if mode != preflight.ModeStandalone {
					t.Errorf("ResolveMode(%s) mode = %v; want ModeStandalone", cwd, mode)
				}
				if loc != nil {
					t.Errorf("ResolveMode(%s) Location = %+v; want nil", cwd, loc)
				}
				restore(t)
			},
		},
		{
			name: "lym's own state is exempt from worktree-clean",
			run: func(t *testing.T) {
				assertLymOwnStateIsExempt(t, h)
				assertCodeSideLymEntriesAreJudged(t, h)
			},
		},
		{
			// A subpath-anchored hub is validated on its merits rather than short-circuited.
			name: "a subpath-anchored hub is not rejected",
			run: func(t *testing.T) {
				sub := filepath.Join(h.PrimeWorktree(), "sub")
				if err := os.Mkdir(sub, 0o755); err != nil {
					t.Fatalf("mkdir %s: %v", sub, err)
				}

				gitkit.CommitFile(t, h.PrimeRecords(), lymcwd.AnchorFileName, "sub\n", "test fixture: re-anchor the prime at sub")

				report, loc, err := preflight.Check(sub)
				if err != nil {
					t.Fatalf("Check: %v", err)
				}
				if loc == nil {
					t.Fatalf("Check() *lymcwd.Location = nil; want non-nil")
				}
				for _, failure := range report.Failures {
					if failure.Check == preflight.CheckGeometry {
						t.Errorf("Check() on a subpath-anchored hub reported %q: %s; want the anchor treated as legal geometry",
							failure.Check, failure.Reason)
					}
				}
			},
		},
	}...)

	for _, s := range steps {
		if !t.Run(s.name, s.run) {
			return
		}
	}
}

// TestCheckResolved_LymOwnStateIsExemptBelowASubpathAnchor checks lym's own state on a hub anchored at a subdirectory.
// A subpath anchor moves `_lym` below the worktree's root, so the exempt pathspecs must follow it there.
func TestCheckResolved_LymOwnStateIsExemptBelowASubpathAnchor(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h, _ := setupAnchoredFixture(t, "backend")
	assertLymOwnStateIsExempt(t, h)
	assertCodeSideLymEntriesAreJudged(t, h)
}

// TestOutsideAHub pins Check and ResolveMode where no hub geometry is reachable.
// Check outside any git repository reports one geometry failure and returns no error.
// ResolveMode selects standalone mode outside any repository and in a plain repo, at its root or in a subdirectory.
// A plain repo's subdirectory arrives as lymcwd.ErrCwdOutsideAnchor from lymcwd.Resolve;
// ResolveMode tells it from a wired hub worktree's subdirectory by re-probing hub geometry.
func TestOutsideAHub(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	t.Run("Check reports geometry outside any repository", func(t *testing.T) {
		t.Parallel()

		report, loc, err := preflight.Check(t.TempDir())
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		if loc != nil {
			t.Errorf("Check() *lymcwd.Location = %+v; want nil", loc)
		}
		assertCheckSet(t, report, preflight.CheckGeometry)
	})

	tests := []struct {
		name string
		cwd  func(t *testing.T) string
	}{
		{
			name: "NotAGitRepoAtAll",
			cwd:  func(t *testing.T) string { return t.TempDir() },
		},
		{
			name: "PlainRepoAtRoot",
			cwd: func(t *testing.T) string {
				root := t.TempDir()
				gitkit.MustRun(t, root, "git", "init", "-b", "main")
				return root
			},
		},
		{
			name: "PlainRepoSubdirectory",
			cwd: func(t *testing.T) string {
				root := t.TempDir()
				gitkit.MustRun(t, root, "git", "init", "-b", "main")
				sub := filepath.Join(root, "sub")
				if err := os.Mkdir(sub, 0o755); err != nil {
					t.Fatalf("mkdir %s: %v", sub, err)
				}
				return sub
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cwd := tt.cwd(t)
			loc, mode, err := preflight.ResolveMode(cwd)
			if err != nil {
				t.Fatalf("ResolveMode(%s) error = %v; want nil", cwd, err)
			}
			if mode != preflight.ModeStandalone {
				t.Errorf("ResolveMode(%s) mode = %v; want ModeStandalone", cwd, mode)
			}
			if loc != nil {
				t.Errorf("ResolveMode(%s) Location = %+v; want nil", cwd, loc)
			}
		})
	}
}
