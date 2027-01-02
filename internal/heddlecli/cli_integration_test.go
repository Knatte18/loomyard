// cli_integration_test.go drives `lym heddle` through the command tree over hubforge hubs.
// It covers the entry verbs and their refusals, and the Bolt write lock, sync and worktree renders around a write.
// It also covers the hub-resolution refusals, and render's worktree choice, anchor, exclude seeding and warnings.

package heddlecli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/buildinfo"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/heddleengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pattern"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/filekit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// excludedPaths are the paths the exclude list names for a worktree root.
var excludedPaths = []string{"CLAUDE.local.md", "AGENTS.override.md", ".heddle"}

// agentFiles are the files the claude-file and codex-file targets render at an anchor.
var agentFiles = []string{"CLAUDE.local.md", "AGENTS.override.md"}

// pairAnchor is the anchor the pair of the worktree-render flow is moved to.
const pairAnchor = "backend"

// verbRun is one verb run: its raw output and exit code.
type verbRun struct {
	out  string
	code int
}

// runVerb runs args through c's command tree from cwd, with stdin as the verb's input.
func runVerb(c *heddleCLI, cwd, stdin string, args ...string) verbRun {
	var out bytes.Buffer
	cmd := commandOf(c)
	cmd.SetIn(strings.NewReader(stdin))
	code := clihelp.ExecuteIn(cmd, cwd, &out, args)
	return verbRun{out: out.String(), code: code}
}

// recorder is a pair of seams that record their calls.
type recorder struct {
	saves     int
	syncs     []string
	syncError error
}

// cli returns a receiver whose seams record into r;
// save passes through to the real store write.
func (r *recorder) cli() *heddleCLI {
	return &heddleCLI{
		save: func(boltDir string, store heddleengine.Store) error {
			r.saves++
			return heddleengine.Save(boltDir, store)
		},
		spawnSync: func(boltDir string) error {
			r.syncs = append(r.syncs, boltDir)
			return r.syncError
		},
	}
}

// flowStep is one named step of an ordered flow over one fixture.
type flowStep struct {
	name string
	run  func(t *testing.T)
}

// runFlow runs steps in order, so each step sees the fixture as the steps before it left it.
// The first step that fails ends the flow, since every later step builds on its state.
// A failure's output names the step.
func runFlow(t *testing.T, steps []flowStep) {
	t.Helper()
	for _, step := range steps {
		t.Logf("step %s", step.name)
		step.run(t)
		if t.Failed() {
			t.Fatalf("step %s failed; the flow stops, since the steps after it build on its state", step.name)
		}
	}
}

// primeCwd returns the directory a verb runs from in the hub's prime.
func primeCwd(h *hubforge.Hub) string {
	return h.Location.AnchorPath()
}

// requireOK returns run's envelope, failing the test when run is not ok with exit code 0.
func requireOK(t *testing.T, run verbRun) envelope.Envelope {
	t.Helper()
	env := envelope.Decode(t, run.out)
	if !env.OK || run.code != 0 {
		t.Fatalf("exit %d, output %s; want ok", run.code, run.out)
	}
	return env
}

// requireRefusal fails when run is not a refusal with exit code 1, or when its error lacks any of wants.
func requireRefusal(t *testing.T, run verbRun, wants ...string) {
	t.Helper()
	env := envelope.Decode(t, run.out)
	if env.OK || run.code != 1 {
		t.Fatalf("exit %d, output %s; want a refusal with exit 1", run.code, run.out)
	}
	for _, want := range wants {
		if !strings.Contains(env.Error, want) {
			t.Errorf("refusal %q; want it to contain %q", env.Error, want)
		}
	}
}

// renderedNames returns the worktrees env lists in rendered, comma-joined.
func renderedNames(t *testing.T, env envelope.Envelope) string {
	t.Helper()
	list, _ := env.Raw["rendered"].([]any)
	var names []string
	for _, name := range list {
		names = append(names, name.(string))
	}
	return strings.Join(names, ",")
}

// requireNoRendered fails when env carries a rendered field, which a write with --no-render must not print.
func requireNoRendered(t *testing.T, env envelope.Envelope, verb string) {
	t.Helper()
	if _, present := env.Raw["rendered"]; present {
		t.Errorf("output %v of %s; want no rendered field", env.Raw, verb)
	}
}

// removeAgentFiles deletes the agent files rendered in dir.
func removeAgentFiles(t *testing.T, dir string) {
	t.Helper()
	for _, name := range agentFiles {
		if err := os.Remove(filepath.Join(dir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("remove %s in %s: %v", name, dir, err)
		}
	}
}

// git runs git with args in dir and returns its stdout, failing the test on a non-zero exit.
func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := gitexec.Run(args, dir)
	if err != nil {
		t.Fatalf("git %v in %s: %v", args, dir, err)
	}
	return out
}

// excludeFile returns the path of the exclude file the repository checked out at dir shares across its worktrees.
func excludeFile(t *testing.T, dir string) string {
	t.Helper()
	return strings.TrimSpace(git(t, dir, "rev-parse", "--path-format=absolute", "--git-path", "info/exclude"))
}

// stripExcludeLines removes the seeded exclude lines for the rendered paths from the repository at dir,
// leaving it in the state of one that predates the exclude list, which lacks them.
func stripExcludeLines(t *testing.T, dir string) {
	t.Helper()
	path := excludeFile(t, dir)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var kept []string
	for _, line := range strings.Split(string(data), "\n") {
		keep := true
		for _, excluded := range excludedPaths {
			if strings.TrimSpace(line) == "/"+excluded {
				keep = false
			}
		}
		if keep {
			kept = append(kept, line)
		}
	}
	filekit.Write(t, path, strings.Join(kept, "\n"))
}

// seedStore saves a store holding only the entries into the hub's Bolt checkout, replacing any store there.
func seedStore(t *testing.T, h *hubforge.Hub, entries map[string][]string) {
	t.Helper()
	var store heddleengine.Store
	order := 0
	for slug, targets := range entries {
		order++
		if err := store.Set(slug, heddleengine.Patch{Text: ptr("text of " + slug), Order: &order, Targets: targets}); err != nil {
			t.Fatalf("Set(%s): %v", slug, err)
		}
	}
	if err := heddleengine.Save(fabriclayout.BoltDir(h.Path), store); err != nil {
		t.Fatalf("Save: %v", err)
	}
}

// ptr returns a pointer to a copy of v.
func ptr[T any](v T) *T { return &v }

// shippedSlugs returns the slugs of the entries lym ships, in render order.
func shippedSlugs() []string {
	var slugs []string
	for _, entry := range (heddleengine.Layers{}).Ordered() {
		slugs = append(slugs, entry.Slug)
	}
	return slugs
}

// listedWithShipped returns the slugs list prints for a store holding the repository slugs: the shipped ones first.
func listedWithShipped(repository ...string) string {
	return strings.Join(append(shippedSlugs(), repository...), ",")
}

// listedEntry returns the entry list prints under slug, failing when none is listed.
func listedEntry(t *testing.T, env envelope.Envelope, slug string) map[string]any {
	t.Helper()
	list, _ := env.Raw["entries"].([]any)
	for _, item := range list {
		if entry, _ := item.(map[string]any); entry["slug"] == slug {
			return entry
		}
	}
	t.Fatalf("list = %v; want an entry %q", list, slug)
	return nil
}

// setHubOverride writes the hub's heddle.yaml with heddle.lym_override set to on.
func setHubOverride(t *testing.T, h *hubforge.Hub, on bool) {
	t.Helper()
	path := configengine.ConfigFile(fabriclayout.BoltDir(h.Path), "heddle")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	value := "false"
	if on {
		value = "true"
	}
	filekit.Write(t, path, heddleengine.LymOverrideKey+": "+value+"\n")
}

// entrySlugs returns the slugs of the entries env lists, in listed order, failing when an entry carries its text.
func entrySlugs(t *testing.T, env envelope.Envelope) []string {
	t.Helper()
	list, _ := env.Raw["entries"].([]any)
	var slugs []string
	for _, item := range list {
		entry, _ := item.(map[string]any)
		if _, hasText := entry["text"]; hasText {
			t.Errorf("list entry %v carries its text; want none", entry)
		}
		slug, _ := entry["slug"].(string)
		slugs = append(slugs, slug)
	}
	return slugs
}

// requireDevBuildRendersNothing fails when a dev build changes the overview or writes the prime's instruction file.
// It runs set and render in a hub that is not the build's sandbox.
// It sets the process's build channel and puts it back before it returns.
func requireDevBuildRendersNothing(t *testing.T) {
	t.Helper()
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	overview := filepath.Join(fabriclayout.BoltDir(h.Path), heddleengine.OverviewFileName)
	before, err := os.ReadFile(overview)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("read %s: %v", overview, err)
	}
	channel := buildinfo.Channel
	t.Cleanup(func() { buildinfo.Channel = channel })
	buildinfo.Channel = buildinfo.ChannelDev

	requireOK(t, runVerb((&recorder{}).cli(), primeCwd(h), "text", "set", "rules", "--text-file", "-", "--order", "1", "--targets", "claude-file"))
	requireRefusal(t, runVerb((&recorder{}).cli(), primeCwd(h), "", "render"), "run the installed lym")
	buildinfo.Channel = channel

	instructions := filepath.Join(primeCwd(h), "CLAUDE.local.md")
	if _, err := os.Stat(instructions); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("stat %s after a dev build's set and render = %v; want it absent", instructions, err)
	}

	if after, err := os.ReadFile(overview); (err != nil && !errors.Is(err, os.ErrNotExist)) || string(after) != string(before) {
		t.Errorf("%s = %q, %v after a dev build's set; want %q", heddleengine.OverviewFileName, after, err, before)
	}
}

// TestHeddleCLI does not run in parallel: its dev build check sets the process's build channel.
// That check ends before the parallel flows resume.
func TestHeddleCLI(t *testing.T) {
	tiergate.Require(t, 1)
	requireDevBuildRendersNothing(t)

	// The flow opens with the checks that need a hub no write has touched:
	// no heddle.json, a clean Bolt checkout and a prime with no rendered file.
	t.Run("RefusalsLockAndSyncOnAFreshHub", func(t *testing.T) {
		t.Parallel()
		h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
		cwd := primeCwd(h)
		boltDir := fabriclayout.BoltDir(h.Path)
		storePath := filepath.Join(boltDir, heddleengine.FileName)

		runFlow(t, []flowStep{
			{"HubResolutionRefusals", func(t *testing.T) {
				c := (&recorder{}).cli()
				requireRefusal(t, runVerb(c, t.TempDir(), "", "list"), "run lym heddle from a code worktree of a hub")
				if run := runVerb(c, t.TempDir(), "", "glossary"); run.code != 0 || run.out != heddleengine.Glossary() {
					t.Errorf("glossary outside a hub: exit %d, output %q; want exit 0 and the full glossary", run.code, run.out)
				}

				for name, dir := range map[string]string{"the Bolt checkout": boltDir, "the prime's records sibling": h.PrimeRecords()} {
					location, err := lymcwd.Resolve(dir)
					if err != nil {
						t.Fatalf("Resolve(%s): %v", dir, err)
					}
					want := fabricengine.RequireDrivableWorktree(location)
					if want == nil {
						t.Fatalf("RequireDrivableWorktree(%s) = nil; want a refusal", name)
					}
					requireRefusal(t, runVerb(c, dir, "", "list"), want.Error())
				}
				if _, err := os.Stat(storePath); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("stat heddle.json: %v; want it absent after refusals", err)
				}

				moved := boltDir + ".moved"
				if err := os.Rename(boltDir, moved); err != nil {
					t.Fatalf("Rename: %v", err)
				}
				t.Cleanup(func() { _ = os.Rename(moved, boltDir) })
				requireRefusal(t, runVerb(c, cwd, "", "list"), "Bolt checkout", "lym fabric clone")
				if err := os.Rename(moved, boltDir); err != nil {
					t.Fatalf("Rename back: %v", err)
				}
			}},

			{"RefusalsSaveAndSyncNothing", func(t *testing.T) {
				rec := &recorder{}
				c := rec.cli()
				requireRefusal(t, runVerb(c, cwd, "text", "set", "rules", "--text-file", "-", "--order", "1", "--targets", "no-such-target"), "no-such-target", "way forward")
				requireRefusal(t, runVerb(c, cwd, "", "remove", "missing"), "missing", "lym heddle list")
				requireRefusal(t, runVerb(c, cwd, "", "get", "missing"), "missing", "lym heddle list")
				if _, err := os.Stat(storePath); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("stat %s: %v; want heddle.json absent after only refusals", storePath, err)
				}
				if rec.saves != 0 || len(rec.syncs) != 0 {
					t.Errorf("saves = %d, syncs = %d; want none for a refused change", rec.saves, len(rec.syncs))
				}

				requireRefusal(t, runVerb(c, cwd, "", "show", "no-such-target"), "claude-file")
			}},

			{"WriteHoldsTheBoltLockAndCommitsNothing", func(t *testing.T) {
				lockPath, err := fabricengine.BoltLockPath(boltDir, fabriclayout.BoardWriteLockFile)
				if err != nil {
					t.Fatalf("BoltLockPath: %v", err)
				}
				headBefore := git(t, boltDir, "rev-parse", "HEAD")
				boltStatusBefore := git(t, boltDir, "status", "--porcelain", "--untracked-files=no")
				primeStatusBefore := git(t, cwd, "status", "--porcelain")

				var lockHeldDuringSave, lockFreeDuringSync, primeRenderedAtSync bool
				syncs := 0
				c := &heddleCLI{
					save: func(dir string, store heddleengine.Store) error {
						probe, acquired, err := lock.TryAcquireWriteLock(lockPath)
						if err == nil && acquired {
							_ = probe.Release()
						}
						lockHeldDuringSave = err == nil && !acquired
						return heddleengine.Save(dir, store)
					},
					spawnSync: func(dir string) error {
						syncs++
						probe, acquired, err := lock.TryAcquireWriteLock(lockPath)
						if err == nil && acquired {
							_ = probe.Release()
						}
						lockFreeDuringSync = err == nil && acquired
						_, statErr := os.Stat(filepath.Join(h.PrimeWorktree(), "CLAUDE.local.md"))
						primeRenderedAtSync = statErr == nil
						if dir != boltDir {
							t.Errorf("spawnSync(%s); want the Bolt checkout %s", dir, boltDir)
						}
						return nil
					},
				}
				requireOK(t, runVerb(c, cwd, "text", "set", "rules", "--text-file", "-", "--order", "1", "--targets", "claude-file"))

				if !lockHeldDuringSave {
					t.Errorf("the Bolt write lock was free during the save; want it held")
				}
				if syncs != 1 || !lockFreeDuringSync {
					t.Errorf("syncs = %d, lock free during sync = %v; want one sync after the lock is released", syncs, lockFreeDuringSync)
				}
				if !primeRenderedAtSync {
					t.Errorf("the prime's CLAUDE.local.md was absent when the sync started; want the renders done before the sync")
				}
				if head := git(t, boltDir, "rev-parse", "HEAD"); head != headBefore {
					t.Errorf("Bolt HEAD = %s; want %s, no foreground commit", head, headBefore)
				}
				// The save renders the committed overview and agent files file beside the store.
				// It leaves them uncommitted.
				wantBoltStatus := boltStatusBefore + " M " + heddleengine.AgentFilesFileName + "\n M " + heddleengine.OverviewFileName + "\n"
				if status := git(t, boltDir, "status", "--porcelain", "--untracked-files=no"); status != wantBoltStatus {
					t.Errorf("Bolt tracked status = %q; want %q", status, wantBoltStatus)
				}
				// The set renders into the prime,
				// and the status stays equal only because the rendered files are git-excluded.
				if status := git(t, cwd, "status", "--porcelain"); status != primeStatusBefore {
					t.Errorf("prime status = %q; want %q, no tracked file of the prime changed", status, primeStatusBefore)
				}
			}},

			{"ShowWritesNothing", func(t *testing.T) {
				removeAgentFiles(t, h.PrimeWorktree())
				seedStore(t, h, map[string][]string{"rules": {"claude-file"}})
				statusBefore := git(t, cwd, "status", "--porcelain")

				run := runVerb((&recorder{}).cli(), cwd, "", "show", "claude-file")
				if run.code != 0 || !strings.Contains(run.out, "text of rules") {
					t.Errorf("show claude-file: exit %d, output %q; want the rendered text", run.code, run.out)
				}
				if _, err := os.Stat(filepath.Join(h.PrimeWorktree(), "CLAUDE.local.md")); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("stat CLAUDE.local.md: %v; want no file", err)
				}
				if status := git(t, cwd, "status", "--porcelain"); status != statusBefore {
					t.Errorf("prime status = %q; want %q", status, statusBefore)
				}
			}},

			{"RenderRefusesWhileTheBoltLockIsHeldOverAnUndecodableStore", func(t *testing.T) {
				filekit.Write(t, storePath, "{")
				boltLockPath, err := fabricengine.BoltLockPath(boltDir, fabriclayout.BoardWriteLockFile)
				if err != nil {
					t.Fatalf("BoltLockPath: %v", err)
				}
				held, err := lock.AcquireWriteLock(boltLockPath)
				if err != nil {
					t.Fatalf("AcquireWriteLock: %v", err)
				}
				t.Cleanup(func() { _ = held.Release() })

				c := (&recorder{}).cli()
				c.renderer = heddleengine.Renderer{BoltLockWait: 50 * time.Millisecond}
				requireRefusal(t, runVerb(c, cwd, "", "render"), "lym heddle render")
				if _, err := os.Stat(filepath.Join(h.PrimeWorktree(), "CLAUDE.local.md")); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("stat CLAUDE.local.md: %v; want no file written", err)
				}
				if err := held.Release(); err != nil {
					t.Fatalf("Release: %v", err)
				}
				// Later steps run over a hub with no store.
				if err := os.Remove(storePath); err != nil {
					t.Fatalf("Remove: %v", err)
				}
			}},

			{"RenderWarnsOfAnUnmarkedFile", func(t *testing.T) {
				unmarked := filepath.Join(h.PrimeWorktree(), "CLAUDE.local.md")
				filekit.Write(t, unmarked, "my own notes\n")

				env := requireOK(t, runVerb((&recorder{}).cli(), cwd, "", "render"))
				if warnings, _ := env.Raw["warnings"].([]any); len(warnings) == 0 || !strings.Contains(warnings[0].(string), "CLAUDE.local.md") {
					t.Errorf("warnings = %v; want one naming CLAUDE.local.md", env.Raw["warnings"])
				}
				if data, _ := os.ReadFile(unmarked); string(data) != "my own notes\n" {
					t.Errorf("CLAUDE.local.md = %q; want the unmarked file untouched", data)
				}
			}},

			{"EmptyTargetsOnExistingEntryIsRefused", func(t *testing.T) {
				seedStore(t, h, map[string][]string{"rules": {"claude-file"}})
				rec := &recorder{}
				requireRefusal(t, runVerb(rec.cli(), cwd, "", "set", "rules", "--targets", ""), "--targets", "way forward")
				if rec.saves != 0 || len(rec.syncs) != 0 {
					t.Errorf("saves = %d, syncs = %d; want none for a refused change", rec.saves, len(rec.syncs))
				}
			}},

			{"SyncFailureKeepsTheSave", func(t *testing.T) {
				seedStore(t, h, nil)
				rec := &recorder{syncError: errors.New("no binary to spawn")}
				run := runVerb(rec.cli(), cwd, "text", "set", "rules", "--text-file", "-", "--order", "1", "--targets", "claude-file")
				env := requireOK(t, run)
				if warning, _ := env.Raw["warning"].(string); !strings.Contains(warning, "lym board sync") {
					t.Errorf("warning = %q; want it to name lym board sync", warning)
				}
				store, err := heddleengine.Load(boltDir)
				if err != nil {
					t.Fatalf("Load: %v", err)
				}
				if _, found := store.Get("rules"); !found {
					t.Errorf("store after a failed sync start lacks the saved entry")
				}
			}},

			{"ChangeStoreReturnsErrorsAndWarning", func(t *testing.T) {
				seedStore(t, h, nil)
				text, order := "rule", 1
				set := func(store *heddleengine.Store) error {
					return store.Set("rules", heddleengine.Patch{Text: &text, Order: &order, Targets: []string{"claude-file"}})
				}

				outside := &recorder{}
				if _, err := outside.cli().changeStore(t.TempDir(), set); err == nil || !strings.Contains(err.Error(), "run lym heddle from a code worktree of a hub") {
					t.Errorf("changeStore outside a hub error = %v; want the hub-resolution refusal", err)
				}
				if outside.saves != 0 || len(outside.syncs) != 0 {
					t.Errorf("saves = %d, syncs = %d; want none outside a hub", outside.saves, len(outside.syncs))
				}

				refused := &recorder{}
				refusal := errors.New("store refuses")
				if _, err := refused.cli().changeStore(cwd, func(*heddleengine.Store) error { return refusal }); !errors.Is(err, refusal) {
					t.Errorf("changeStore error = %v; want %v", err, refusal)
				}
				if refused.saves != 0 || len(refused.syncs) != 0 {
					t.Errorf("saves = %d, syncs = %d; want none for a refused change", refused.saves, len(refused.syncs))
				}

				failing := &recorder{syncError: errors.New("no binary to spawn")}
				warning, err := failing.cli().changeStore(cwd, set)
				if err != nil {
					t.Fatalf("changeStore with a failed sync start error: %v; want nil", err)
				}
				if !strings.Contains(warning, "lym board sync") {
					t.Errorf("changeStore warning = %q; want it to name lym board sync", warning)
				}
				store, err := heddleengine.Load(boltDir)
				if err != nil {
					t.Fatalf("Load: %v", err)
				}
				if _, found := store.Get("rules"); !found {
					t.Errorf("store after a failed sync start lacks the saved entry")
				}
			}},
		})
	})

	// A step that needs a store or override setting other than the one the steps before it left sets it up itself.
	t.Run("EntryOverrideAndImportVerbs", func(t *testing.T) {
		t.Parallel()
		h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
		cwd := primeCwd(h)
		boltDir := fabriclayout.BoltDir(h.Path)
		overridePath := filepath.Join(boltDir, heddleengine.OverrideFileName)
		shipped := shippedSlugs()[0]

		runFlow(t, []flowStep{
			{"EntryVerbs", func(t *testing.T) {
				rec := &recorder{}
				c := rec.cli()

				textFile := filepath.Join(t.TempDir(), "rules.md")
				filekit.Write(t, textFile, "rules from a file")
				requireOK(t, runVerb(c, cwd, "", "set", "rules", "--text-file", textFile, "--order", "20", "--targets", "claude-file"))
				requireOK(t, runVerb(c, cwd, "text from stdin", "set", "intro", "--text-file", "-", "--order", "10", "--targets", "claude-prompt,claude-file"))

				for name, wants := range map[string][]string{
					heddleengine.OverviewFileName:       {"| `rules` |", "| `intro` |"},
					heddleengine.AgentFilesFileName:     {"rules from a file", "text from stdin"},
					heddleengine.SessionPromptsFileName: {"text from stdin"},
				} {
					text, err := os.ReadFile(filepath.Join(boltDir, name))
					if err != nil {
						t.Fatalf("read %s: %v; want a set to render it beside heddle.json", name, err)
					}
					for _, want := range wants {
						if !strings.Contains(string(text), want) {
							t.Errorf("%s after two sets lacks %q", name, want)
						}
					}
				}

				listed := requireOK(t, runVerb(c, cwd, "", "list"))
				if got, want := strings.Join(entrySlugs(t, listed), ","), listedWithShipped("intro", "rules"); got != want {
					t.Errorf("list slugs = %q; want %q, the shipped entries first, in render order", got, want)
				}
				if layer := listedEntry(t, listed, "rules")["layer"]; layer != heddleengine.LayerRepository {
					t.Errorf("list layer of rules = %v; want %s", layer, heddleengine.LayerRepository)
				}
				wantFileTargets := []any{
					map[string]any{"target": "claude-file", "files": []any{"CLAUDE.local.md"}},
					map[string]any{"target": "codex-file", "files": []any{"AGENTS.override.md"}},
					map[string]any{"target": "agents-file", "files": []any{"CLAUDE.local.md", "AGENTS.override.md"}},
					map[string]any{"target": "claude-settings", "files": []any{heddleengine.ClaudeSettingsFile}},
					map[string]any{"target": "board-policy-skill", "files": []any{heddleengine.BoardPolicySkillFile}},
					map[string]any{"target": "pattern-file", "files": []any{"PATTERN.local.md", "pattern.local"}},
				}
				if got := listed.Raw["file_targets"]; !reflect.DeepEqual(got, wantFileTargets) {
					t.Errorf("list file_targets = %v; want %v", got, wantFileTargets)
				}
				help := runVerb(c, cwd, "", "set", "--help")
				for _, want := range []string{"  claude-file        CLAUDE.local.md\n", "  agents-file        CLAUDE.local.md, AGENTS.override.md\n"} {
					if !strings.Contains(help.out, want) {
						t.Errorf("set --help = %q; want it to contain %q", help.out, want)
					}
				}

				got := requireOK(t, runVerb(c, cwd, "", "get", "rules"))
				entry, _ := got.Raw["entry"].(map[string]any)
				if entry["text"] != "rules from a file" || entry["order"] != float64(20) {
					t.Errorf("get rules = %v; want the file's text at order 20", entry)
				}

				requireOK(t, runVerb(c, cwd, "", "set", "rules", "--order", "30"))
				got = requireOK(t, runVerb(c, cwd, "", "get", "rules"))
				entry, _ = got.Raw["entry"].(map[string]any)
				if entry["text"] != "rules from a file" || entry["order"] != float64(30) || len(entry["targets"].([]any)) != 1 {
					t.Errorf("get rules after a partial set = %v; want only the order changed", entry)
				}

				requireOK(t, runVerb(c, cwd, "", "remove", "intro"))
				listed = requireOK(t, runVerb(c, cwd, "", "list"))
				if got, want := strings.Join(entrySlugs(t, listed), ","), listedWithShipped("rules"); got != want {
					t.Errorf("list slugs after remove = %q; want %q", got, want)
				}
				if len(rec.syncs) != 4 {
					t.Errorf("syncs = %d; want one per write", len(rec.syncs))
				}
			}},

			{"EntryCollidingWithAShippedSlugIsListedAndRemoved", func(t *testing.T) {
				c := (&recorder{}).cli()
				colliding := heddleengine.Store{Entries: []heddleengine.Entry{{Slug: shipped, Text: "mine", Order: 1, Targets: []string{"claude-file"}}}}
				if err := heddleengine.Save(boltDir, colliding); err != nil {
					t.Fatalf("Save: %v", err)
				}

				listed := requireOK(t, runVerb(c, cwd, "", "list"))
				if got, want := strings.Join(entrySlugs(t, listed), ","), listedWithShipped(shipped); got != want {
					t.Errorf("list slugs = %q; want %q, the shipped entry and the colliding one", got, want)
				}
				got := requireOK(t, runVerb(c, cwd, "", "get", shipped))
				shadowed, _ := got.Raw["shadowed"].([]any)
				if len(shadowed) != 1 || shadowed[0].(map[string]any)["text"] != "mine" {
					t.Errorf("get %s shadowed = %v; want the colliding repository entry with its text", shipped, shadowed)
				}
				requireOK(t, runVerb(c, cwd, "", "set", shipped, "--order", "5"))
				requireOK(t, runVerb(c, cwd, "", "remove", shipped))
				if got, want := strings.Join(entrySlugs(t, requireOK(t, runVerb(c, cwd, "", "list"))), ","), listedWithShipped(); got != want {
					t.Errorf("list slugs after remove = %q; want %q", got, want)
				}
				requireRefusal(t, runVerb(c, cwd, "", "remove", shipped), "ships with lym")
			}},

			{"OverrideVerbs", func(t *testing.T) {
				rec := &recorder{}
				c := rec.cli()

				requireRefusal(t, runVerb(c, cwd, "t", "set", shipped, "--text-file", "-", "--order", "1", "--targets", "claude-file"), "ships with lym", "--layer lym")
				requireRefusal(t, runVerb(c, cwd, "", "remove", shipped), "ships with lym")
				requireRefusal(t, runVerb(c, cwd, "tuned", "set", shipped, "--layer", "lym", "--text-file", "-"), "lym config heddle --set lym_override=true")
				requireRefusal(t, runVerb(c, cwd, "tuned", "set", shipped, "--layer", "nope", "--text-file", "-"), "--layer lym")
				if _, err := os.Stat(overridePath); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("stat %s: %v; want no override saved after refusals", overridePath, err)
				}

				setHubOverride(t, h, true)
				requireRefusal(t, runVerb(c, cwd, "tuned", "set", shipped, "--layer", "lym", "--text-file", "-", "--order", "3"), "--text-file only")
				requireRefusal(t, runVerb(c, cwd, "", "set", shipped, "--layer", "lym"), "--text-file")
				requireRefusal(t, runVerb(c, cwd, "tuned", "set", "house-rules", "--layer", "lym", "--text-file", "-"), "lym heddle list")
				if len(rec.syncs) != 0 {
					t.Errorf("syncs = %d; want none after refusals", len(rec.syncs))
				}

				prime := filepath.Base(h.PrimeWorktree())
				env := requireOK(t, runVerb(c, cwd, "tuned", "set", shipped, "--layer", "lym", "--text-file", "-"))
				if got := renderedNames(t, env); got != prime {
					t.Errorf("rendered after set --layer lym = %q; want %q", got, prime)
				}
				if listed := listedEntry(t, requireOK(t, runVerb(c, cwd, "", "list")), shipped); listed["layer"] != heddleengine.LayerShipped || listed["overridden"] != true {
					t.Errorf("list entry %v; want layer %s, overridden", listed, heddleengine.LayerShipped)
				}
				got := requireOK(t, runVerb(c, cwd, "", "get", shipped))
				if entry, _ := got.Raw["entry"].(map[string]any); entry["text"] != "tuned" {
					t.Errorf("get %s = %v; want the override's text", shipped, entry)
				}

				setHubOverride(t, h, false)
				if listed := listedEntry(t, requireOK(t, runVerb(c, cwd, "", "list")), shipped); listed["overridden"] != nil {
					t.Errorf("list entry %v with the setting off; want it not overridden", listed)
				}
				env = requireOK(t, runVerb(c, cwd, "", "remove", shipped, "--layer", "lym"))
				if got := renderedNames(t, env); got != prime {
					t.Errorf("rendered after remove --layer lym = %q; want %q", got, prime)
				}
				requireRefusal(t, runVerb(c, cwd, "", "remove", shipped, "--layer", "lym"), "lym heddle list")

				setHubOverride(t, h, true)
				env = requireOK(t, runVerb(c, cwd, "quiet", "set", shipped, "--layer", "lym", "--text-file", "-", "--no-render"))
				requireNoRendered(t, env, "set --layer lym --no-render")
				env = requireOK(t, runVerb(c, cwd, "", "remove", shipped, "--layer", "lym", "--no-render"))
				requireNoRendered(t, env, "remove --layer lym --no-render")
				if len(rec.syncs) != 4 || rec.saves != 0 {
					t.Errorf("syncs = %d, repository saves = %d; want one sync per override write and no heddle.json save", len(rec.syncs), rec.saves)
				}
			}},

			{"MalformedOverrideFileIsWarnedOfAndListStillWorks", func(t *testing.T) {
				seedStore(t, h, nil)
				setHubOverride(t, h, true)
				filekit.Write(t, overridePath, `{"entries": [`)

				listed := requireOK(t, runVerb((&recorder{}).cli(), cwd, "", "list"))
				if got, want := strings.Join(entrySlugs(t, listed), ","), listedWithShipped(); got != want {
					t.Errorf("list slugs = %q; want %q", got, want)
				}
				warnings, _ := listed.Raw["warnings"].([]any)
				if len(warnings) != 1 || !strings.Contains(warnings[0].(string), heddleengine.OverrideFileName) {
					t.Errorf("list warnings = %v; want one naming %s", warnings, heddleengine.OverrideFileName)
				}
			}},

			{"EntryWithAConditionRendersOnlyWhereTheRepositoryTracksItsGlob", func(t *testing.T) {
				setHubOverride(t, h, false)
				if err := os.Remove(overridePath); err != nil {
					t.Fatalf("remove %s: %v", overridePath, err)
				}
				seedStore(t, h, map[string][]string{"house": {"claude-file"}})
				c := (&recorder{}).cli()
				claudeFile := func() string {
					t.Helper()
					data, err := os.ReadFile(filepath.Join(h.PrimeWorktree(), "CLAUDE.local.md"))
					if err != nil {
						t.Fatalf("read CLAUDE.local.md: %v", err)
					}
					return string(data)
				}

				requireOK(t, runVerb(c, cwd, "notebook text", "set", "notebooks", "--text-file", "-", "--order", "2", "--targets", "claude-file", "--when-tracks", "*.ipynb"))
				if notebooks := listedEntry(t, requireOK(t, runVerb(c, cwd, "", "list")), "notebooks"); !reflect.DeepEqual(notebooks["when"], map[string]any{"tracks": "*.ipynb"}) {
					t.Errorf("list entry %v; want its condition", notebooks)
				}
				if strings.Contains(claudeFile(), "notebook text") {
					t.Errorf("CLAUDE.local.md = %q; want the entry left out while the repository tracks no notebook", claudeFile())
				}

				gitkit.CommitFile(t, h.PrimeWorktree(), "notes/analysis.ipynb", "{}\n", "add a notebook")
				requireOK(t, runVerb(c, cwd, "", "render"))
				if want := "\n\n# This repository's instructions\n\ntext of house\n\nnotebook text\n"; !strings.HasSuffix(claudeFile(), want) {
					t.Errorf("CLAUDE.local.md = %q; want it to end with %q", claudeFile(), want)
				}
			}},

			// The step moves a committed PATTERN into the store and removes its files.
			// It then changes the entries as a landing does, with the rendered file as the only form left.
			{"ImportPatternMovesTheCommittedEntries", func(t *testing.T) {
				rec := &recorder{}
				c := rec.cli()
				requireRefusal(t, runVerb(c, cwd, "", "import-pattern"), "PATTERN.md", "way forward")

				filekit.Write(t, filepath.Join(cwd, "PATTERN.md"), "# PATTERN\n\n## Code\n\n- `PATTERN-a` — Rule a. — [background](pattern/PATTERN-a.md)\n- `PATTERN-b` — Rule b.\n")
				if err := os.Mkdir(filepath.Join(cwd, "pattern"), 0o755); err != nil {
					t.Fatal(err)
				}
				filekit.Write(t, filepath.Join(cwd, "pattern", "PATTERN-a.md"), "# PATTERN-a\n\nWhy a.\n")
				env := requireOK(t, runVerb(c, cwd, "", "import-pattern"))
				if got := env.Raw["imported"]; !reflect.DeepEqual(got, []any{"PATTERN-a", "PATTERN-b"}) {
					t.Errorf("imported = %v; want both entries", got)
				}
				backgroundFile := filepath.Join(cwd, "pattern.local", "PATTERN-a.md")
				for _, rendered := range []string{filepath.Join(cwd, heddleengine.PatternLocalFile), backgroundFile} {
					if _, err := os.Stat(rendered); err != nil {
						t.Fatalf("stat the rendered file: %v", err)
					}
				}
				if status := git(t, cwd, "status", "--porcelain", "--", heddleengine.PatternLocalFile, "pattern.local"); status != "" {
					t.Errorf("git status of the rendered files = %q; want them excluded", status)
				}

				if err := os.Remove(filepath.Join(cwd, "PATTERN.md")); err != nil {
					t.Fatal(err)
				}
				if err := os.RemoveAll(filepath.Join(cwd, "pattern")); err != nil {
					t.Fatal(err)
				}
				warnings, err := c.changeStoreAndRender(cwd, func(store *heddleengine.Store) error {
					_, err := store.ApplyPatternChanges([]heddleengine.PatternChange{{ID: "PATTERN-b", Rule: "New rule b."}, {ID: "PATTERN-c", Rule: "Rule c."}}, false)
					return err
				})
				if err != nil || len(warnings) != 0 {
					t.Fatalf("changeStoreAndRender() = %v, %v; want no warning and no error", warnings, err)
				}
				const wantRules = "# Local PATTERN entries\n\n- `PATTERN-c` — Rule c.\n\n## Code\n\n- `PATTERN-a` — Rule a. — [background](pattern.local/PATTERN-a.md)\n- `PATTERN-b` — New rule b.\n"
				if rules, err := pattern.ReadRules(cwd, cwd); err != nil || string(rules) != wantRules {
					t.Errorf("ReadRules() with no committed form = %q, %v; want %q", rules, err, wantRules)
				}
				if rendered, err := os.ReadFile(backgroundFile); err != nil || !strings.HasSuffix(string(rendered), "\n# PATTERN-a\n\nWhy a.\n") {
					t.Errorf("%s after the change = %q, %v; want the background kept", backgroundFile, rendered, err)
				}
				if rec.saves != 2 || len(rec.syncs) != 2 {
					t.Errorf("saves = %d, syncs = %d; want one of each per write", rec.saves, len(rec.syncs))
				}
			}},
		})
	})

	// The flow adds one pair and moves it to a subdirectory anchor, so its renders land below its worktree root.
	t.Run("RendersAcrossWorktreesAndAnchors", func(t *testing.T) {
		t.Parallel()
		h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
		cwd := primeCwd(h)
		hubforge.AddPair(t, h, hubforge.TemplatePairSlug)
		hubforge.ReanchorPair(t, h, hubforge.TemplatePairSlug, pairAnchor)
		pairWorktree := h.PairCodeWorktree(hubforge.TemplatePairSlug)
		pairAnchorDir := filepath.Join(pairWorktree, pairAnchor)
		prime, pair := filepath.Base(h.PrimeWorktree()), filepath.Base(pairWorktree)
		claudeFile := func(t *testing.T, anchorDir string) string {
			t.Helper()
			data, err := os.ReadFile(filepath.Join(anchorDir, "CLAUDE.local.md"))
			if err != nil {
				t.Fatalf("read CLAUDE.local.md in %s: %v", anchorDir, err)
			}
			return string(data)
		}

		runFlow(t, []flowStep{
			{"RenderWritesFileTargetsAtTheAnchor", func(t *testing.T) {
				seedStore(t, h, map[string][]string{"rules": {"claude-file", "codex-file"}})
				removeAgentFiles(t, pairWorktree)
				c := (&recorder{}).cli()

				requireOK(t, runVerb(c, pairAnchorDir, "", "render"))

				for _, name := range agentFiles {
					data, err := os.ReadFile(filepath.Join(pairAnchorDir, name))
					if err != nil || !strings.HasPrefix(string(data), heddleengine.Marker) {
						t.Errorf("%s at the anchor = %q, %v; want a rendered file", name, data, err)
					}
					if _, err := os.Stat(filepath.Join(pairWorktree, name)); !errors.Is(err, os.ErrNotExist) {
						t.Errorf("stat %s at the worktree root: %v; want no file written", name, err)
					}
				}

				filekit.Write(t, filepath.Join(pairAnchorDir, "AGENTS.md"), "agents text at the anchor\n")
				run := runVerb(c, pairAnchorDir, "", "show", "codex-file")
				if run.code != 0 || !strings.Contains(run.out, "agents text at the anchor") {
					t.Errorf("show codex-file: exit %d, output %q; want the AGENTS.md at the anchor in the rendered text", run.code, run.out)
				}
			}},

			{"WriteRendersEveryLiveWorktree", func(t *testing.T) {
				c := (&recorder{}).cli()
				// A worktree being made, in a staging directory, and one outside the hub are no live worktree of it.
				git(t, cwd, "worktree", "add", "-b", "staged", filepath.Join(filepath.Dir(h.PrimeWorktree()), ".fabric-wt-staging-x", "made"))
				git(t, cwd, "worktree", "add", "-b", "elsewhere", filepath.Join(t.TempDir(), "outside"))
				failures := func(env envelope.Envelope) []map[string]any {
					t.Helper()
					list, present := env.Raw["failed"].([]any)
					if !present {
						t.Fatalf("output %v lacks failed", env.Raw)
					}
					var failed []map[string]any
					for _, item := range list {
						failed = append(failed, item.(map[string]any))
					}
					return failed
				}

				env := requireOK(t, runVerb(c, cwd, "first rule", "set", "rules", "--text-file", "-", "--order", "1", "--targets", "claude-file"))
				if got, want := renderedNames(t, env), prime+","+pair; got != want {
					t.Errorf("rendered = %q; want %q, the prime and the pair", got, want)
				}
				if failed := failures(env); len(failed) != 0 {
					t.Errorf("failed = %v; want none", failed)
				}
				for _, anchorDir := range []string{h.PrimeWorktree(), pairAnchorDir} {
					if text := claudeFile(t, anchorDir); !strings.Contains(text, "first rule") {
						t.Errorf("CLAUDE.local.md in %s = %q; want the set entry", anchorDir, text)
					}
				}

				requireOK(t, runVerb(c, cwd, "extra rule", "set", "extra", "--text-file", "-", "--order", "2", "--targets", "claude-file"))
				env = requireOK(t, runVerb(c, cwd, "", "remove", "extra", "--no-render"))
				requireNoRendered(t, env, "remove --no-render")
				if text := claudeFile(t, pairAnchorDir); !strings.Contains(text, "extra rule") {
					t.Errorf("CLAUDE.local.md in the pair after remove --no-render = %q; want the earlier render untouched", text)
				}

				env = requireOK(t, runVerb(c, cwd, "edited rule", "set", "rules", "--text-file", "-", "--no-render"))
				requireNoRendered(t, env, "set --no-render")
				if text := claudeFile(t, pairAnchorDir); !strings.Contains(text, "first rule") {
					t.Errorf("CLAUDE.local.md in the pair after --no-render = %q; want the earlier render untouched", text)
				}

				filekit.Write(t, filepath.Join(pairAnchorDir, "CLAUDE.local.md"), "my own notes\n")
				env = requireOK(t, runVerb(c, cwd, "", "remove", "rules"))
				if got := renderedNames(t, env); got != prime {
					t.Errorf("rendered after remove = %q; want %q alone", got, prime)
				}
				failed := failures(env)
				if len(failed) != 1 || failed[0]["worktree"] != pair || !strings.Contains(failed[0]["error"].(string), "CLAUDE.local.md") ||
					strings.Count(failed[0]["error"].(string), "lym heddle render") != 1 {
					t.Errorf("failed after remove = %v; want the pair alone, naming its unmarked CLAUDE.local.md and the render way forward", failed)
				}
				if text := claudeFile(t, h.PrimeWorktree()); strings.Contains(text, "first rule") || strings.Contains(text, "edited rule") {
					t.Errorf("CLAUDE.local.md in the prime after remove = %q; want the removed entry gone", text)
				}

				setHubOverride(t, h, true)
				filekit.Write(t, filepath.Join(fabriclayout.BoltDir(h.Path), heddleengine.OverrideFileName), `{"entries": [`)
				filekit.Write(t, filepath.Join(h.PairRecordsSibling(hubforge.TemplatePairSlug), lymcwd.AnchorFileName), "../out\n")
				env = requireOK(t, runVerb(c, cwd, "broken rule", "set", "rules", "--text-file", "-", "--order", "1", "--targets", "claude-file"))
				if got := renderedNames(t, env); got != prime {
					t.Errorf("rendered with the pair's anchor unusable = %q; want %q alone", got, prime)
				}
				failed = failures(env)
				if len(failed) != 1 || failed[0]["worktree"] != pair || !strings.Contains(failed[0]["error"].(string), "lym heddle render "+pair) {
					t.Errorf("failed with the pair's anchor unusable = %v; want the pair alone, with the render way forward", failed)
				}
				renderWarnings, _ := env.Raw["render_warnings"].([]any)
				if len(renderWarnings) != 1 || !strings.HasPrefix(renderWarnings[0].(string), prime+": ") ||
					!strings.Contains(renderWarnings[0].(string), heddleengine.OverrideFileName) {
					t.Errorf("render_warnings = %v; want one opening with %q and naming %s", renderWarnings, prime, heddleengine.OverrideFileName)
				}

				if err := os.RemoveAll(pairWorktree); err != nil {
					t.Fatalf("RemoveAll: %v", err)
				}
				env = requireOK(t, runVerb(c, cwd, "last rule", "set", "rules", "--text-file", "-", "--order", "1", "--targets", "claude-file"))
				if got := renderedNames(t, env); got != prime {
					t.Errorf("rendered with the pair's directory gone = %q; want %q alone", got, prime)
				}
				if failed := failures(env); len(failed) != 0 {
					t.Errorf("failed with the pair's directory gone = %v; want the prunable worktree skipped", failed)
				}
			}},

			{"RenderChoosesAnExistingWorktree", func(t *testing.T) {
				seedStore(t, h, map[string][]string{"rules": {"claude-file", "codex-file"}})
				stripExcludeLines(t, cwd)
				removeAgentFiles(t, h.PrimeWorktree())
				c := (&recorder{}).cli()
				// The pair's renders at its anchor seeded anchor-prefixed lines the strip keeps,
				// so the step compares the whole file across the refused renders.
				excludeBefore, err := os.ReadFile(excludeFile(t, cwd))
				if err != nil {
					t.Fatalf("read exclude: %v", err)
				}

				requireRefusal(t, runVerb(c, cwd, "", "render", "nosuch"), "lym fabric list")
				requireRefusal(t, runVerb(c, cwd, "", "render", pair), "lym fabric list", "git worktree prune")

				if exclude, err := os.ReadFile(excludeFile(t, cwd)); err != nil || string(exclude) != string(excludeBefore) {
					t.Errorf("exclude file after refused renders = %q, %v; want %q, nothing seeded", exclude, err, excludeBefore)
				}
				for _, name := range agentFiles {
					if _, err := os.Stat(filepath.Join(h.PrimeWorktree(), name)); !errors.Is(err, os.ErrNotExist) {
						t.Errorf("stat %s: %v; want no file written", name, err)
					}
				}
			}},

			{"RenderSeedsAndWritesThePrime", func(t *testing.T) {
				requireOK(t, runVerb((&recorder{}).cli(), cwd, "", "render"))

				exclude, err := os.ReadFile(excludeFile(t, cwd))
				if err != nil {
					t.Fatalf("read exclude: %v", err)
				}
				// Whole lines are compared, since an anchor-prefixed line holds the root line as a substring.
				lines := make(map[string]bool)
				for _, line := range strings.Split(string(exclude), "\n") {
					lines[strings.TrimSpace(line)] = true
				}
				for _, excluded := range excludedPaths {
					if !lines["/"+excluded] {
						t.Errorf("exclude file lacks /%s after render", excluded)
					}
				}
				for _, name := range agentFiles {
					data, err := os.ReadFile(filepath.Join(h.PrimeWorktree(), name))
					if err != nil || !strings.HasPrefix(string(data), heddleengine.Marker) {
						t.Errorf("%s = %q, %v; want a rendered file", name, data, err)
					}
				}
			}},
		})
	})
}
