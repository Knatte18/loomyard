// geometry_integration_test.go runs ReedGeometry, WeaverGeometry, TaskSkills and PrimeOfHub over one real hub.
// It pins the shortname, slug and parent names the geometries derive, including a hub with no shortname record.
// It also pins the language skills a task keeps,
// and the prime a hub resolves to with a foreign clone in its directory.

package hubgeom_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabriccli"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// The steps run serially because they share one hub, so the top-level test calls t.Parallel and no step does.
func TestGeometryOverRealHub(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyRegistered(t, geometryHub)

	if !t.Run("reed prime carries the shortname only", func(t *testing.T) {
		geom, err := hubgeom.ReedGeometry(h.Location)
		if err != nil {
			t.Fatalf("ReedGeometry(prime): %v", err)
		}
		if geom.NameShortname != hubforge.TestShortname {
			t.Errorf("NameShortname = %q; want %q", geom.NameShortname, hubforge.TestShortname)
		}
		if geom.NameSlug != "" || geom.ParentName != "" {
			t.Errorf("prime NameSlug/ParentName = %q/%q; want both empty", geom.NameSlug, geom.ParentName)
		}
	}) {
		return
	}

	// This step restores the origin record it rewrites, since the lock directory step resolves the same pair's parent.
	if !t.Run("reed and weaver task worktrees carry the slug and the origin's parent", func(t *testing.T) {
		const slug = templatePrimeTaskA

		l, err := lymcwd.ResolveWorktree(h.PairCodeWorktree(slug))
		if err != nil {
			t.Fatalf("ResolveWorktree: %v", err)
		}

		before, err := hubgeom.ReedGeometry(l)
		if err != nil {
			t.Fatalf("ReedGeometry(task) before seeding: %v", err)
		}
		if before.NameShortname != hubforge.TestShortname || before.NameSlug != slug {
			t.Errorf("task NameShortname/NameSlug = %q/%q; want %q/%q", before.NameShortname, before.NameSlug, hubforge.TestShortname, slug)
		}
		if want := hubforge.TestShortname + ":orch"; before.ParentName != want {
			t.Errorf("ParentName before seeding = %q; want %q (the prime's orch, from the origin record)", before.ParentName, want)
		}
		if got, want := hubgeom.WeaverGeometry(l).ParentName, hubforge.TestShortname+":orch"; got != want {
			t.Errorf("weaver ParentName = %q; want %q (the prime's orch, from the origin record)", got, want)
		}

		recorded, found, err := fabricengine.ReadOriginFor(l, slug)
		if err != nil || !found {
			t.Fatalf("ReadOriginFor = %v, found %v", err, found)
		}
		t.Cleanup(func() {
			if err := fabricengine.WriteOrigin(&fabricengine.Mutations{}, l, slug, recorded); err != nil {
				t.Errorf("restore the origin record: %v", err)
			}
		})
		origin := recorded
		origin.ParentWorktree = "other-task"
		if err := fabricengine.WriteOrigin(&fabricengine.Mutations{}, l, slug, origin); err != nil {
			t.Fatalf("WriteOrigin with another parent_worktree: %v", err)
		}
		const parent = hubforge.TestShortname + ":other-task:orch"
		after, err := hubgeom.ReedGeometry(l)
		if err != nil {
			t.Fatalf("ReedGeometry(task) after replanting the parent: %v", err)
		}
		if after.ParentName != parent {
			t.Errorf("ParentName after replanting = %q; want %q", after.ParentName, parent)
		}

		origin.ParentWorktree = ""
		if err := fabricengine.WriteOrigin(&fabricengine.Mutations{}, l, slug, origin); err != nil {
			t.Fatalf("WriteOrigin without parent_worktree: %v", err)
		}
		none, err := hubgeom.ReedGeometry(l)
		if err != nil {
			t.Fatalf("ReedGeometry(task) without a parent worktree: %v", err)
		}
		if none.ParentName != "" {
			t.Errorf("ParentName without a parent worktree = %q; want empty", none.ParentName)
		}
		if got := hubgeom.WeaverGeometry(l).ParentName; got != "" {
			t.Errorf("weaver ParentName without a parent worktree = %q; want empty", got)
		}
	}) {
		return
	}

	// This step overwrites its task's origin record; the recreated sibling step then rebuilds that pair's records.
	if !t.Run("reed task worktree tells the beam its button run directory resolves", func(t *testing.T) {
		const slug = templatePrimeTaskB
		const parentSlug = templatePrimeTaskA

		l, err := lymcwd.ResolveWorktree(h.PairCodeWorktree(slug))
		if err != nil {
			t.Fatalf("ResolveWorktree: %v", err)
		}
		parentLocation, err := lymcwd.ResolveWorktree(h.PairCodeWorktree(parentSlug))
		if err != nil {
			t.Fatalf("ResolveWorktree parent: %v", err)
		}
		entries, err := fabricengine.List(h.Location.AnchorPath())
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		var parentBranch string
		for _, entry := range entries {
			if filepath.Base(filepath.Clean(filepath.FromSlash(entry.Path))) == parentSlug {
				parentBranch = entry.Branch
			}
		}
		if parentBranch == "" {
			t.Fatalf("no branch found for the worktree %q", parentSlug)
		}

		resolveBeam := func(t *testing.T) (reedengine.ButtonBeam, error) {
			t.Helper()
			geom, err := hubgeom.ReedGeometry(l)
			if err != nil {
				t.Fatalf("ReedGeometry(task): %v", err)
			}
			buttons, err := geom.Buttons()
			if err != nil {
				t.Fatalf("Buttons(): %v", err)
			}
			return buttons.Beam()
		}
		setOrigin := func(t *testing.T, parentWorktree, parentBranch string) {
			t.Helper()
			origin, found, err := fabricengine.ReadOriginFor(l, slug)
			if err != nil || !found {
				t.Fatalf("ReadOriginFor = %v, found %v", err, found)
			}
			origin.ParentWorktree, origin.ParentBranch = parentWorktree, parentBranch
			if err := fabricengine.WriteOrigin(&fabricengine.Mutations{}, l, slug, origin); err != nil {
				t.Fatalf("WriteOrigin: %v", err)
			}
		}
		primeAnchor := h.Location.AnchorPath()

		beam, err := resolveBeam(t)
		if err != nil || beam.Anchor != primeAnchor || beam.PrimeAnchor != primeAnchor {
			t.Errorf("Beam() for a task forked from the prime = %+v, %v; want the prime's anchor %q as Anchor and PrimeAnchor", beam, err, primeAnchor)
		}

		setOrigin(t, parentSlug, parentBranch)
		beam, err = resolveBeam(t)
		if err != nil || beam.Anchor != parentLocation.AnchorPath() || beam.PrimeAnchor != primeAnchor {
			t.Errorf("Beam() for a task forked from a live pair = %+v, %v; want Anchor %q and PrimeAnchor %q", beam, err, parentLocation.AnchorPath(), primeAnchor)
		}

		setOrigin(t, "gone-beam", "no-such-branch")
		beam, err = resolveBeam(t)
		if err != nil || beam.Anchor != "" || beam.Name != "gone-beam" || beam.PrimeAnchor != primeAnchor {
			t.Errorf("Beam() for a task whose parent is absent = %+v, %v; want an empty Anchor, Name %q and PrimeAnchor %q", beam, err, "gone-beam", primeAnchor)
		}

		geom, err := hubgeom.ReedGeometry(l)
		if err != nil {
			t.Fatalf("ReedGeometry(task): %v", err)
		}
		buttons, err := geom.Buttons()
		if err != nil {
			t.Fatalf("Buttons(): %v", err)
		}
		if err := os.WriteFile(fabricengine.OriginRecordPathFor(l, slug), []byte("{"), 0o644); err != nil {
			t.Fatalf("overwrite the origin record: %v", err)
		}
		if _, err := buttons.Beam(); err == nil || !strings.Contains(err.Error(), "origin record") {
			t.Errorf("Beam() after the origin record was overwritten = %v; want an error wrapping the parent read", err)
		}
	}) {
		return
	}

	if !t.Run("reconcile restores the lock directory of a recreated sibling worktree", func(t *testing.T) {
		const slug = templatePrimeTaskB
		if err := os.RemoveAll(h.PairRecordsSibling(slug)); err != nil {
			t.Fatalf("hand-delete sibling worktree: %v", err)
		}

		if pair := reconcilePairFor(t, h, slug); pair.Error != "" {
			t.Fatalf("reconcile pair error = %q; want none", pair.Error)
		}
		requireLockDirAndOrchParent(t, h, slug)
	}) {
		return
	}

	if !t.Run("reconcile heals a pair whose lock directory was deleted", func(t *testing.T) {
		const slug = templatePrimeTaskA
		lockDir := fabriclayout.RecordsLockDirPath(h.PairRecordsSibling(slug))
		if info, err := os.Stat(lockDir); err != nil || !info.IsDir() {
			t.Fatalf("the template's pair has no lock directory before the delete: %v", err)
		}
		if err := os.RemoveAll(lockDir); err != nil {
			t.Fatalf("delete lock directory: %v", err)
		}

		l, err := lymcwd.ResolveWorktree(h.PairCodeWorktree(slug))
		if err != nil {
			t.Fatalf("ResolveWorktree: %v", err)
		}
		_, err = hubgeom.ResolveParent(l)
		if err == nil || !strings.Contains(err.Error(), filepath.Base(lockDir)) || !strings.Contains(err.Error(), "lym fabric reconcile` to restore it; a session lym refuses the verb from reports status: FAILED and the orch runs it") {
			t.Fatalf("ResolveParent without the lock directory = %v; want an error naming the lock directory and `lym fabric reconcile`", err)
		}

		pair := reconcilePairFor(t, h, slug)
		if pair.Action != fabriclayout.ReconcileActionAlreadyHealthy || pair.Error != "" {
			t.Errorf("reconcile pair action/error = %q/%q; want %q and no error", pair.Action, pair.Error, fabriclayout.ReconcileActionAlreadyHealthy)
		}
		if !strings.Contains(pair.Detail, lockDir) {
			t.Errorf("reconcile pair detail = %q; want it to name the restored lock directory %s", pair.Detail, lockDir)
		}
		requireLockDirAndOrchParent(t, h, slug)
	}) {
		return
	}

	if !t.Run("reed geometry tells the hub's env variables with this machine's value winning by name", func(t *testing.T) {
		for path, content := range map[string]string{
			configengine.ConfigFile(h.BoardDir(), "env"):  "vars:\n  COMMONLIB_REPO: /hub/commonlib\n  MODE: ci\n",
			configengine.MachineFile(h.BoardDir(), "env"): "vars:\n  COMMONLIB_REPO: /home/me/commonlib\n",
		} {
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Remove(path) })
		}

		geom, err := hubgeom.ReedGeometry(h.Location)
		if err != nil {
			t.Fatalf("ReedGeometry(prime): %v", err)
		}
		if geom.PaneEnv == nil {
			t.Fatal("PaneEnv = nil; want the hub's env teller")
		}
		got, err := geom.PaneEnv()
		if want := map[string]string{"COMMONLIB_REPO": "/home/me/commonlib", "MODE": "ci"}; err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("PaneEnv() = %v, %v; want %v", got, err, want)
		}

		gateFile := configengine.ConfigFile(h.BoardDir(), "gate")
		if err := os.WriteFile(gateFile, []byte("scoper: typescript\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Remove(gateFile) })
		got, err = geom.PaneEnv()
		home, homeErr := os.UserHomeDir()
		if homeErr != nil {
			t.Fatal(homeErr)
		}
		want := map[string]string{"COMMONLIB_REPO": "/home/me/commonlib", "MODE": "ci", "npm_config_yes": "false", "npm_config_cache": filepath.Join(home, ".npm", "agent-sessions")}
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("PaneEnv() on a typescript hub = %v, %v; want %v, the row's session settings under the env module", got, err, want)
		}

		machineFile := configengine.MachineFile(h.BoardDir(), "env")
		if err := os.WriteFile(machineFile, []byte("vars:\n  COMMONLIB_REPO: /home/me/commonlib\n  npm_config_yes: \"true\"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		got, err = geom.PaneEnv()
		want["npm_config_yes"] = "true"
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("PaneEnv() with an env value over the row's setting = %v, %v; want %v", got, err, want)
		}

		// A hub with a tier of every language exports each row's settings.
		languages, tiers := "languages:\n", "tiers:\n"
		for number, language := range langtable.Shipped().Names() {
			languages += fmt.Sprintf("  %s: {}\n", language)
			tiers += fmt.Sprintf("  tier%d: {command: x, timeout_min: 5, counter: vstest, scoper: %s}\n", number, language)
		}
		if err := os.WriteFile(gateFile, []byte(languages+tiers), 0o644); err != nil {
			t.Fatal(err)
		}
		got, err = geom.PaneEnv()
		if err != nil || got["npm_config_yes"] != "true" {
			t.Errorf("PaneEnv() on a hub with a tier of every language = %v, %v; want the env module's npm_config_yes", got, err)
		}
		for _, row := range langtable.Shipped().Rows() {
			for name := range row.Session.Settings {
				if _, exported := got[name]; !exported {
					t.Errorf("PaneEnv() on a hub with a %s tier = %v; want the setting %s of that row", row.Name, got, name)
				}
			}
		}

		pool := hubgeom.GateSlots(h.Location)
		dir := pool.TempDir()
		// The owner file beside the directory names whose life bounds it.
		if owner, err := os.ReadFile(dir + ".owner"); err != nil || string(owner) != h.Location.HubPath {
			t.Errorf("TempDir() = %q, owned by %q, %v; want the directory of the hub %q", dir, owner, err, h.Location.HubPath)
		}
		if err := os.WriteFile(machineFile, []byte("vars:\n  TMPDIR: /elsewhere\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if dir := pool.TempDir(); dir != "" {
			t.Errorf("TempDir() = %q on a hub whose env config sets TMPDIR; want none", dir)
		}
	}) {
		return
	}

	if !t.Run("task skills follow the paths the record and the change name", func(t *testing.T) {
		l, err := lymcwd.ResolveWorktree(h.PairCodeWorktree(templatePrimeTaskA))
		if err != nil {
			t.Fatalf("ResolveWorktree: %v", err)
		}
		all := []string{"own:rules", "scribe:golang-code", "scribe:csharp-code", "scribe:python-code", "scribe:typescript-code"}
		narrow := hubgeom.TaskSkills(l, langtable.Shipped())
		want := func(step string, want ...string) {
			t.Helper()
			if got := narrow(all); !reflect.DeepEqual(got, want) {
				t.Errorf("TaskSkills() with %s = %q; want %q", step, got, want)
			}
		}
		write := func(path, content string) {
			t.Helper()
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		record := loomengine.DiscussionDecisionRecord(l)

		want("no path named", all...)
		write(record, "Rewrite the rules in docs/rules.md and src/lib.rs.\n")
		want("paths of no language the skills serve", all...)
		// The record also holds a prose word with a source extension that names no file.
		write(record, "Fix the sum in `tools/report.py` as Node.js would.\n")
		want("a Python path in the record", "own:rules", "scribe:python-code")

		// The merge record names a parent tip the local parent branch lacks, so its files are no change of the task.
		gitkit.CommitFile(t, l.WorktreePath(), "web/merged.ts", "export {}\n", "add merged.ts")
		merged := landingshed.MergeRecord{MergedTip: gitkit.Git(t, l.WorktreePath(), "rev-parse", "HEAD")}
		if err := landingshed.WriteMergeRecord(landingshed.MergeRecordPath(loomengine.LoomScratchDir(l)), merged); err != nil {
			t.Fatal(err)
		}
		gitkit.CommitFile(t, l.WorktreePath(), "src/Length.cs", "class Length {}\n", "add Length.cs")
		want("a C# file in the change", "own:rules", "scribe:csharp-code", "scribe:python-code")
		write(record, "Extend merged.ts.\n")
		want("a tracked file named without its directory", "own:rules", "scribe:csharp-code", "scribe:typescript-code")
		write(record, "Fix the sum in `tools/report.py`.\n")

		plankit.Write(t, planparser.PlanDir(l.AnchorPath()), plankit.Plan{
			Language: "go",
			Framing:  "Framing.",
			Cards: []plankit.Card{{Number: 1, Slug: "rules", Groups: []plankit.Group{
				{Label: "Edit", Targets: []string{"internal/rules#Check"}},
			}}},
		})
		want("a Go plan that names no file", "own:rules", "scribe:golang-code", "scribe:csharp-code", "scribe:python-code")
		write(planparser.PlanOverview(l.AnchorPath()), "no plan\n")
		if err := os.Remove(record); err != nil {
			t.Fatal(err)
		}
		want("a plan that cannot be read", all...)
	}) {
		return
	}

	if !t.Run("prime of the hub skips a foreign clone and names both primes once the clone has a records sibling", func(t *testing.T) {
		// The name sorts before every worktree of the hub, so a read of the hub directory in name order meets it first.
		const foreignName = "0-foreign-clone"
		foreign := filepath.Join(h.Path, foreignName)
		gitkit.Git(t, h.Path, "clone", "--quiet", h.CodeBare, foreign)
		t.Cleanup(func() { _ = os.RemoveAll(foreign) })

		prime, err := hubgeom.PrimeOfHub(h.Path)
		if err != nil || prime.HubPath != h.Path || prime.WorktreeName != h.Location.WorktreeName {
			t.Errorf("PrimeOfHub(%s) with a foreign clone = %+v, %v; want the worktree %q", h.Path, prime, err, h.Location.WorktreeName)
		}

		sibling := fabricengine.RecordsWorktreePath(h.Location, foreignName)
		if err := os.Mkdir(sibling, 0o755); err != nil {
			t.Fatalf("make the foreign clone's records sibling: %v", err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(sibling) })

		_, err = hubgeom.PrimeOfHub(h.Path)
		if err == nil || !strings.Contains(err.Error(), foreignName) || !strings.Contains(err.Error(), h.Location.WorktreeName) {
			t.Errorf("PrimeOfHub(%s) with two primes = %v; want an error naming %q and %q", h.Path, err, foreignName, h.Location.WorktreeName)
		}
	}) {
		return
	}

	// This step removes the shortname record every earlier step read, so it runs last.
	t.Run("hub with no shortname yields an empty shortname", func(t *testing.T) {
		if err := os.Remove(filepath.Join(h.BoardDir(), fabriclayout.ShortnameFileName)); err != nil {
			t.Fatalf("remove shortname record: %v", err)
		}

		geom, err := hubgeom.ReedGeometry(h.Location)
		if err != nil {
			t.Fatalf("ReedGeometry on a hub with no shortname: %v", err)
		}
		if geom.NameShortname != "" {
			t.Errorf("NameShortname = %q; want empty", geom.NameShortname)
		}
	})
}

// reconcilePairFor runs `fabric reconcile` from the hub's prime and returns slug's pair report.
func reconcilePairFor(t *testing.T, h *hubforge.Hub, slug string) fabriclayout.ReconcilePairResult {
	t.Helper()

	var out bytes.Buffer
	if code := clihelp.ExecuteIn(fabriccli.Command(), h.Location.WorktreePath(), &out, []string{"reconcile"}); code != 0 {
		t.Fatalf("reconcile = %d; want 0\noutput: %s", code, out.String())
	}
	var envelope struct {
		Pairs []fabriclayout.ReconcilePairResult `json:"pairs"`
	}
	if err := json.Unmarshal(out.Bytes(), &envelope); err != nil {
		t.Fatalf("decode reconcile envelope: %v\noutput: %s", err, out.String())
	}
	for _, pair := range envelope.Pairs {
		if filepath.Base(pair.CodeWorktree) == slug {
			return pair
		}
	}
	t.Fatalf("reconcile envelope has no pair for %q\noutput: %s", slug, out.String())
	return fabriclayout.ReconcilePairResult{}
}

// requireLockDirAndOrchParent asserts slug's sibling worktree has its lock directory.
// Its parent resolves to the prime's orch.
func requireLockDirAndOrchParent(t *testing.T, h *hubforge.Hub, slug string) {
	t.Helper()

	if info, err := os.Stat(fabriclayout.RecordsLockDirPath(h.PairRecordsSibling(slug))); err != nil || !info.IsDir() {
		t.Errorf("lock directory missing in %s: %v", h.PairRecordsSibling(slug), err)
	}
	l, err := lymcwd.ResolveWorktree(h.PairCodeWorktree(slug))
	if err != nil {
		t.Fatalf("ResolveWorktree: %v", err)
	}
	parent, err := hubgeom.ResolveParent(l)
	if err != nil {
		t.Fatalf("ResolveParent: %v", err)
	}
	if want := hubforge.TestShortname + ":orch"; parent.Name != want {
		t.Errorf("parent name = %q; want %q", parent.Name, want)
	}
}
