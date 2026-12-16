// smoke_broker_hostruns_test.go holds the tented flow's steps of the broker's gated kinds.
// They run on the built binary, creel's daemon and a real tenter.
// A tented merge task's steps and Master's report-head reset reach the host through them.
// Each tented call carries the code store and worktree of its pair, without which the verb would run in process.

package creelcli

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/reedengine/render"
	"github.com/Knatte18/loomyard/internal/runplan"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/shuttleengine/claudeengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
	"github.com/Knatte18/loomyard/internal/strandbroker"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/testkit/hostrunkit"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/websterengine"
)

// brokerWriterRole is the role of the strand whose tented git and merge steps reach the host.
const brokerWriterRole = "darn"

// addWorktreeStrand adds a shell strand under role to the reed session of the pair of slug, and answers its name.
// It boots that pair's session on the first strand of a pair other than the rig's own.
func (h *brokerHub) addWorktreeStrand(t *testing.T, slug, role string) string {
	t.Helper()
	engine := h.reedOf(t, slug)
	strand, err := engine.AddStrand(reedengine.AddSpec{Role: role, Cmd: brokerShellCommand, Display: render.Display{Anchor: render.AnchorOwnWindow}})
	if err != nil {
		t.Fatalf("AddStrand(%s, %s) = %v", slug, role, err)
	}
	return strand.Name
}

// reedOf returns the reed engine of the pair of slug, booting its session and ending it with the test.
func (h *brokerHub) reedOf(t *testing.T, slug string) *reedengine.Engine {
	t.Helper()
	if slug == brokerPairSlug {
		return h.pairReed
	}
	if engine, ok := h.otherReeds[slug]; ok {
		return engine
	}
	pair, err := lymcwd.ResolveWorktree(h.hub.PairCodeWorktree(slug))
	if err != nil {
		t.Fatalf("ResolveWorktree(%s) = %v", slug, err)
	}
	geometry, err := hubgeom.ReedGeometry(pair)
	if err != nil {
		t.Fatalf("ReedGeometry(%s) = %v", slug, err)
	}
	config, err := reedengine.LoadConfig(fabricengine.ConfigDirs(pair), "reed")
	if err != nil {
		t.Fatalf("LoadConfig(reed) = %v", err)
	}
	engine := reedengine.New(config, geometry, shuttleengines.EnvScrub())
	if _, err := engine.Up(); err != nil {
		t.Fatalf("reed Up() of %s = %v", slug, err)
	}
	t.Cleanup(func() { engine.Down() })
	// A host runner of this pair that a failed test left behind is ended with it.
	t.Cleanup(func() {
		records, err := runproc.List(fabriclayout.RunProcDir(h.hub.Path), slug)
		if err != nil {
			return
		}
		for _, record := range records {
			_ = proc.KillPID(record.PID)
		}
	})
	if h.otherReeds == nil {
		h.otherReeds = map[string]*reedengine.Engine{}
	}
	h.otherReeds[slug] = engine
	return engine
}

// paneNamed returns the pane of the strand of the pair of slug with the full name name.
func (h *brokerHub) paneNamed(t *testing.T, slug, name string) string {
	t.Helper()
	status, err := h.reedOf(t, slug).Status()
	if err != nil {
		t.Fatalf("Status() of %s = %v", slug, err)
	}
	for _, strand := range status.Strands {
		if strand.Name == name {
			return strand.PaneID
		}
	}
	t.Fatalf("the reed session of %s lists no strand %s", slug, name)
	return ""
}

// tentedStrand is a shell strand whose tented commands carry the code store and worktree of its pair.
type tentedStrand struct {
	hub  *brokerHub
	pane string
	env  []string
}

// tentedStrandIn adds a strand under role to the pair of slug.
func (h *brokerHub) tentedStrandIn(t *testing.T, slug, role string) tentedStrand {
	t.Helper()
	worktree := h.hub.PairCodeWorktree(slug)
	name := h.addWorktreeStrand(t, slug, role)
	return tentedStrand{hub: h, pane: h.paneNamed(t, slug, name), env: []string{
		tenting.CodeStoreEnv + "=" + gitkit.Git(t, worktree, "rev-parse", "--path-format=absolute", "--git-common-dir"),
		tenting.WorktreeEnv + "=" + worktree,
	}}
}

// run runs argv tented in the strand's pane and waits for its end.
func (s tentedStrand) run(t *testing.T, argv ...string) (int, string) {
	t.Helper()
	return s.hub.tented(t, s.pane, append(slices.Clone(s.env), argv...)...)
}

// gated runs argv as run does and fails the test unless it made one broker run of kind,
// so a verb that ran in process fails.
func (s tentedStrand) gated(t *testing.T, kind strandbroker.GatedKind, argv ...string) (int, string) {
	t.Helper()
	before := brokerRunDirs(t)
	code, out := s.run(t, argv...)
	added := slices.DeleteFunc(brokerRunDirs(t), func(id string) bool { return slices.Contains(before, id) })
	if len(added) != 1 {
		t.Fatalf("tented %v added the broker runs %v; want one: %d, %s", argv, added, code, out)
	}
	dir, err := strandbroker.RunDir(added[0])
	if err != nil {
		t.Fatalf("RunDir() = %v", err)
	}
	request, _, err := strandbroker.ReadRunRequest(dir)
	if err != nil || request.Kind != kind {
		t.Fatalf("tented %v made a run of kind %q (%v); want %q", argv, request.Kind, err, kind)
	}
	return code, out
}

// approveHostGitPolicy installs the shipped host git policy for the hub and approves it.
// It also gives the home the test seeded the git identity and state directories a host run reads.
func (h *brokerHub) approveHostGitPolicy(t *testing.T) {
	t.Helper()
	home := os.Getenv("HOME")
	for _, dir := range []string{filepath.Join(home, ".config", "git"), filepath.Join(os.Getenv("XDG_STATE_HOME"), "lym")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatalf("MkdirAll(%s) = %v", dir, err)
		}
	}
	writeTestFile(t, filepath.Join(home, ".gitconfig"), "[user]\n\tname = Test\n\temail = test@test.com\n")
	lymbin.ApproveTenter(t, h.lym, hostrunkit.InstallHostGitPolicy(t, h.pair.HubPath))
}

// loadedCapFor gives each of roles the keep-warm cap brokerLoadedCap, so a host operation slowed by load ends its call.
// A role left out keeps the short cap that a test waiting out the cap needs.
func (h *brokerHub) loadedCapFor(t *testing.T, roles ...string) {
	t.Helper()
	var pairs []string
	for _, role := range roles {
		pairs = append(pairs, "keep_warm_cap_roles."+role, brokerLoadedCap.String())
	}
	h.setConfig(t, claudeengine.ConfigSpec(), pairs...)
}

// writeTestFile writes content to the file at path, making its directories.
func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll(%s) = %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile(%s) = %v", path, err)
	}
}

// addPair adds the pair of slug with the built binary from the prime, forked from the pair of parent when one is named.
func (h *brokerHub) addPair(t *testing.T, slug, parent string) {
	t.Helper()
	args := []string{"fabric", "add", slug}
	if parent != "" {
		args = append(args, "--parent", parent)
	}
	cmd := exec.Command(h.lym, args...)
	cmd.Dir = h.cwd
	// A detached push would outlive the add and write into the hub while the test removes it.
	cmd.Env = append(os.Environ(), "FABRIC_SKIP_PUSH=1", "BOARD_SKIP_PUSH=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("lym %v = %v: %s", args, err, out)
	}
}

// checkGatedKindsRunOnTheHost holds the two gated kinds end to end on a broker hub.
// The hub's daemon runs, its host git policy is approved, and its writer and Master roles have the loaded keep-warm cap.
// The writer of a merge task merges its beam's parent branch, stages, continues and aborts from inside a tent.
// Master resets to a batch's report head.
// Refs are read on the host after each call.
// Each step's corners are held by the host-side tests of the step itself, so this flow holds one call per step:
// that it crosses the broker and runs on the host, and that the broker refuses a strand of another role.
// The subtests run in order, each from the branches the one before left.
func checkGatedKindsRunOnTheHost(t *testing.T, hub *brokerHub) {
	const beam, task, conflicted = "beam", "beam-merge-in", "conflict.txt"
	hub.addPair(t, beam, "")
	hub.addPair(t, task, beam)
	prime, code := hub.cwd, hub.hub.PairCodeWorktree(task)
	parent, own := gitkit.CurrentBranch(t, prime), gitkit.CurrentBranch(t, code)
	gitDir := gitkit.Git(t, code, "rev-parse", "--absolute-git-dir")
	writer := hub.tentedStrandIn(t, task, brokerWriterRole)
	other := hub.tentedStrandIn(t, task, "code-fix")

	tip := func(t *testing.T, branch string) string {
		t.Helper()
		return gitkit.RevParse(t, code, "refs/heads/"+branch)
	}
	mergeIn := []string{hub.lym, "fabric", "merge-in", parent}
	continueMerge := []string{hub.lym, "fabric", "merge", "--continue"}
	abortMerge := []string{hub.lym, "fabric", "merge", "--abort"}
	step := func(t *testing.T, argv []string) (int, string) {
		t.Helper()
		return writer.gated(t, strandbroker.KindFabricMerge, argv...)
	}
	requireStep := func(t *testing.T, argv []string) string {
		t.Helper()
		status, out := step(t, argv)
		if status != 0 {
			t.Fatalf("tented %v = %d: %s", argv, status, out)
		}
		return out
	}
	requireConflict := func(t *testing.T) {
		t.Helper()
		if status, out := step(t, mergeIn); status != 1 || !strings.Contains(out, `"conflicts":["`+conflicted+`"]`) {
			t.Fatalf("tented merge-in = %d, %s; want a conflict on %s", status, out, conflicted)
		}
	}
	resolveAndContinue := func(t *testing.T) {
		t.Helper()
		writeTestFile(t, filepath.Join(code, conflicted), "resolved\n")
		requireStep(t, []string{hub.lym, "fabric", "merge-stage", conflicted})
		requireStep(t, continueMerge)
	}
	requireMergeCommit := func(t *testing.T, before string) {
		t.Helper()
		want := before + " " + tip(t, parent)
		if got := gitkit.Git(t, code, "log", "-1", "--format=%P", "refs/heads/"+own); got != want {
			t.Errorf("parents of the own branch's tip = %q; want %q", got, want)
		}
	}

	t.Run("ACleanMergeConcludesInTheSameRun", func(t *testing.T) {
		gitkit.CommitFile(t, prime, "parent.txt", "parent\n", "parent")
		before := gitkit.CommitFile(t, code, "own.txt", "own\n", "own")

		if out := requireStep(t, mergeIn); !strings.Contains(out, `"committed":true`) {
			t.Errorf("tented merge-in = %s; want it committed", out)
		}

		requireMergeCommit(t, before)
	})

	t.Run("AConflictIsStagedAndContinued", func(t *testing.T) {
		gitkit.CommitFile(t, prime, conflicted, "parent\n", "parent side")
		before := gitkit.CommitFile(t, code, conflicted, "own\n", "own side")

		requireConflict(t)

		if status, out := step(t, continueMerge); status != 1 || !strings.Contains(out, `"unresolved":["`+conflicted+`"]`) {
			t.Errorf("tented continue over a conflict = %d, %s; want a refusal listing %s as unresolved", status, out, conflicted)
		}
		if got := gitkit.Git(t, code, "ls-files", "-u"); !strings.Contains(got, " 2\t"+conflicted) || !strings.Contains(got, " 3\t"+conflicted) {
			t.Errorf("unmerged index entries = %q; want both sides of %s", got, conflicted)
		}
		if data, err := os.ReadFile(filepath.Join(code, conflicted)); err != nil || !strings.Contains(string(data), "<<<<<<<") {
			t.Errorf("%s = %q, %v; want conflict markers", conflicted, data, err)
		}
		if data, err := os.ReadFile(filepath.Join(gitDir, "MERGE_HEAD")); err != nil || strings.TrimSpace(string(data)) != tip(t, parent) {
			t.Errorf("MERGE_HEAD = %q, %v; want the parent's tip", data, err)
		}
		resolveAndContinue(t)
		requireMergeCommit(t, before)
	})

	t.Run("AnAbortRestoresTheStart", func(t *testing.T) {
		gitkit.CommitFile(t, prime, conflicted, "parent two\n", "parent two")
		before := gitkit.CommitFile(t, code, conflicted, "own two\n", "own two")
		requireConflict(t)

		requireStep(t, abortMerge)

		if got := gitkit.Git(t, code, "status", "--porcelain", "--untracked-files=no"); got != "" || tip(t, own) != before {
			t.Errorf("after the abort, status = %q and own tip %s; want it clean at %s", got, tip(t, own), before)
		}
	})

	t.Run("AStrandThatIsNotTheWriterRefuses", func(t *testing.T) {
		before, runs := tip(t, own), len(brokerRunDirs(t))

		// An empty strand name passes the verb's own role guard, so the broker judges the caller's identity record.
		status, out := other.run(t, append([]string{agentname.StrandNameEnv + "="}, mergeIn...)...)

		if status != 1 || !strings.Contains(out, "only the writer of a merge task") {
			t.Errorf("tented merge-in from another strand = %d, %s; want the broker's refusal", status, out)
		}
		if got := len(brokerRunDirs(t)); got != runs || tip(t, own) != before {
			t.Errorf("broker runs = %d and own tip %s; want %d and %s", got, tip(t, own), runs, before)
		}
	})

	checkout := hub.pair.WorktreePath()
	branch := gitkit.CurrentBranch(t, checkout)
	head := seedReportHead(t, hub.pair, checkout, branch)
	master := hub.tentedStrandIn(t, brokerPairSlug, websterengine.MerriamStrandRole)
	bystander := hub.tentedStrandIn(t, brokerPairSlug, "code-fix")
	reset := []string{hub.lym, "webster", "reset", "--to", "report-head", "--batch", "1"}
	originTip := func(t *testing.T) string {
		t.Helper()
		return gitkit.RevParse(t, hub.hub.CodeBare, "refs/heads/"+branch)
	}

	t.Run("MasterResetsOriginAndTheTaskBranch", func(t *testing.T) {
		status, out := master.gated(t, strandbroker.KindWebsterReset, reset...)

		if status != 0 {
			t.Fatalf("tented reset = %d: %s", status, out)
		}
		if tip(t, branch) != head || originTip(t) != head {
			t.Errorf("the branch is at %s and origin's at %s; want both at %s", tip(t, branch), originTip(t), head)
		}
	})

	t.Run("AResetFromASessionOtherThanMasterRefuses", func(t *testing.T) {
		before, runs := tip(t, branch), len(brokerRunDirs(t))

		status, out := bystander.run(t, append([]string{agentname.StrandNameEnv + "="}, reset...)...)

		if status != 1 || !strings.Contains(out, "only its Master strand") {
			t.Errorf("tented reset from another strand = %d, %s; want the broker's refusal", status, out)
		}
		if got := len(brokerRunDirs(t)); got != runs || tip(t, branch) != before {
			t.Errorf("broker runs = %d and branch %s; want %d and %s", got, tip(t, branch), runs, before)
		}
	})
}

// seedReportHead pushes a batch commit and one later commit on branch, the branch of the pair at pair.
// It seeds the webster state, the batch's report and Master's transcript that a report-head reset reads.
// It answers the batch commit, which the report names.
func seedReportHead(t *testing.T, pair *lymcwd.Location, checkout, branch string) string {
	t.Helper()
	const masterSession = "master-session"
	start := gitkit.RevParse(t, checkout, "HEAD")
	head := gitkit.CommitFile(t, checkout, "work.txt", "work\n", "batch work")
	gitkit.CommitFile(t, checkout, "later.txt", "later\n", "later commit")
	gitkit.Git(t, checkout, "push", "-q", "origin", branch)

	geometry := hubgeom.WebsterGeometry(pair)
	state := &websterengine.State{
		MasterSessionID: masterSession,
		State:           runplan.State{Batches: map[int]*websterengine.BatchState{1: {Slug: "only", Kind: "fork", StartSHA: start}}},
	}
	if err := websterengine.SaveState(geometry.WebsterDir, geometry.ScratchDir, state); err != nil {
		t.Fatalf("SaveState() = %v", err)
	}
	if err := os.MkdirAll(geometry.ReportsDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(%s) = %v", geometry.ReportsDir, err)
	}
	report := &runplan.Report{Status: runplan.ReportStatusOK, HeadSHA: head}
	if err := runplan.WriteReport(filepath.Join(geometry.ReportsDir, websterengine.ReportFileName(1, "only")), report); err != nil {
		t.Fatalf("WriteReport() = %v", err)
	}

	hostrunkit.WriteMasterTranscript(t, os.Getenv("HOME"), pair.AnchorPath(), masterSession)
	return head
}
