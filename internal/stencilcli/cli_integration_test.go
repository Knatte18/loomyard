// cli_integration_test.go drives the stencil module through clihelp.ExecuteIn against one real fabric hub.
// internal/hubforge builds that hub.
// It exercises list, validate, diff (both modes), changed, sync, and the promote round trip.
// Its steps run end to end, serially, as TestStencilCLI_Scenario.
// It is Tier 2: it builds a real hub and spawns git.
// It needs gitkit.HermeticGitEnv() (see testmain_test.go) and the integration build tag.

package stencilcli

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/contracts/specs"
	"github.com/Knatte18/loomyard/contracts/stencils"
	"github.com/Knatte18/loomyard/internal/buildinfo"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/stencil"
	"github.com/Knatte18/loomyard/internal/stencilstore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// runCLI runs the stencil command against cwd with args, and returns the envelope, the exit code and the trimmed output.
// It parses the printed envelope as JSON when the output is non-empty.
// It fails the test on a malformed envelope, since every command under test always emits one.
func runCLI(t *testing.T, cwd string, args ...string) (env map[string]any, code int, raw string) {
	t.Helper()

	var out bytes.Buffer
	code = clihelp.ExecuteIn(Command(), cwd, &out, args)
	raw = strings.TrimSpace(out.String())
	if raw == "" {
		return nil, code, raw
	}
	if err := json.Unmarshal([]byte(raw), &env); err != nil {
		t.Fatalf("ExecuteIn(%v) output not valid JSON: %v; output: %s", args, err, raw)
	}
	return env, code, raw
}

// mustGitIn runs a git subcommand in dir, failing the test on a non-zero exit.
func mustGitIn(t *testing.T, dir string, args ...string) {
	t.Helper()

	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %s (in %s): %v\n%s", strings.Join(args, " "), dir, err, out)
	}
}

// fakeRegistry implements stencilstore.Registry over the real shipped defaults, with a few names overridden.
// It exists only to simulate "the next deploy landed a new shipped default",
// since the CLI offers no way to inject a fake default in-process.
type fakeRegistry struct {
	names     []string
	overrides map[string][]byte
}

func (f fakeRegistry) Names() []string { return f.names }

// Default returns the override for name when there is one, and the shipped default otherwise.
func (f fakeRegistry) Default(name string) ([]byte, bool) {
	if override, ok := f.overrides[name]; ok {
		return override, true
	}
	return stencils.Registry().Default(name)
}

// diffAllEntry returns env["stencils"]'s entry for name.
// It fails the test if env carries no such entry.
func diffAllEntry(t *testing.T, env map[string]any, name string) map[string]any {
	t.Helper()

	list, ok := env["stencils"].([]any)
	if !ok {
		t.Fatalf("diff --all response missing a stencils field; got %v", env)
	}
	for _, item := range list {
		m, ok := item.(map[string]any)
		if !ok || m["name"] != name {
			continue
		}
		return m
	}
	t.Fatalf("diff --all response has no entry for %q; got %v", name, list)
	return nil
}

// hubStep is one serial step of a scenario, run against the scenario's one hub and its prime worktree.
type hubStep struct {
	name string
	run  func(t *testing.T, h *hubforge.Hub, worktree string)
}

// TestStencilCLI_Scenario builds one hub and runs the stencil CLI's steps against it in order.
// A step relies on the hub state the steps before it left.
// The first sync seeds every board copy, and the source-tree refusals run before any step creates contracts/stencils/.
// Each later step edits a board copy of its own, so no step disturbs another.
// The steps share one hub and one worktree, so none calls t.Parallel.
// The scenario does not either, since its first step sets the process's build channel.
// The last step swaps the logger output and restores it.
func TestStencilCLI_Scenario(t *testing.T) {
	tiergate.Require(t, 1)

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	worktree := h.PrimeWorktree()

	steps := []hubStep{
		{"dev_build_refuses_sync", stepDevBuildRefusesSync},
		{"list_after_first_sync", stepListAfterFirstSync},
		{"second_sync_is_idempotent", stepSecondSyncIsIdempotent},
		{"unstamped_sync_records_no_writer", stepUnstampedSyncRecordsNoWriter},
		{"promote_and_diff_all_require_source_tree", stepPromoteAndDiffAllRequireSourceTree},
		{"promote_requires_matching_source_file", stepPromoteRequiresMatchingSourceFile},
		{"validate_reports_error_and_warning", stepValidateReportsErrorAndWarning},
		{"diff_one", stepDiffOne},
		{"promote_round_trip_and_diff_all", stepPromoteRoundTripAndDiffAll},
		{"diff_all_renders_the_end_of_a_file", stepDiffAllRendersTheEndOfAFile},
		{"drift_warning_never_blocks_exit_code", stepDriftWarningNeverBlocksExitCode},
	}
	for _, step := range steps {
		if !t.Run(step.name, func(t *testing.T) { step.run(t, h, worktree) }) {
			return
		}
	}
}

// stepDevBuildRefusesSync runs a dev build's sync in a hub that is not its sandbox, before any copy is seeded.
// It asserts the refusal and that the board is left as it stood.
func stepDevBuildRefusesSync(t *testing.T, h *hubforge.Hub, worktree string) {
	channel := buildinfo.Channel
	t.Cleanup(func() { buildinfo.Channel = channel })
	buildinfo.Channel = buildinfo.ChannelDev
	head, status := gitkit.RevParse(t, h.BoardDir(), "HEAD"), gitkit.GitStatusPorcelain(t, h.BoardDir())

	env, code, raw := runCLI(t, worktree, "sync")

	if refusal, _ := env["error"].(string); code != 1 || !strings.Contains(refusal, "run the installed lym") {
		t.Errorf("stencil sync of a dev build = %d, %s; want a refusal naming the installed lym", code, raw)
	}
	if got, after := gitkit.RevParse(t, h.BoardDir(), "HEAD"), gitkit.GitStatusPorcelain(t, h.BoardDir()); got != head || after != status {
		t.Errorf("board after a dev build's sync: head %s, changes %q; want head %s, changes %q", got, after, head, status)
	}
}

// stepListAfterFirstSync runs the hub's first sync.
// It asserts that list names every registered stencil and spec, and that every stencil is in the untouched state.
// It then puts a directory in one copy's place for a while, and asserts that list calls that copy unreadable.
func stepListAfterFirstSync(t *testing.T, h *hubforge.Hub, worktree string) {
	if _, code, raw := runCLI(t, worktree, "sync"); code != 0 {
		t.Fatalf("stencil sync = %d; want 0. output: %s", code, raw)
	}
	subjects := strings.Split(gitkit.Git(t, h.BoardDir(), "log", "--format=%s", "-2"), "\n")
	if len(subjects) != 2 || !strings.HasPrefix(subjects[1], "lym: sync stencils (") || !strings.HasPrefix(subjects[0], "lym: sync specs (") {
		t.Errorf("the board's last two commit subjects = %q; want a labelled sync of stencils then of specs", subjects)
	}

	env, code, raw := runCLI(t, worktree, "list")
	if code != 0 {
		t.Fatalf("stencil list = %d; want 0. output: %s", code, raw)
	}
	list, ok := env["stencils"].([]any)
	if !ok {
		t.Fatalf("stencils field missing or wrong type; got %v", env)
	}

	registryNames := stencils.Registry().Names()
	specsNames := specs.Registry().Names()
	wantTotal := len(registryNames) + len(specsNames)
	if len(list) != wantTotal {
		t.Fatalf("stencil list returned %d entries; want %d (%d stencils + %d specs)", len(list), wantTotal, len(registryNames), len(specsNames))
	}

	seen := make(map[string]string, len(list))
	kindCounts := make(map[string]int, 2)
	for _, item := range list {
		m, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("list entry not an object: %v", item)
		}
		name, _ := m["name"].(string)
		state, _ := m["state"].(string)
		kind, _ := m["kind"].(string)
		seen[name] = state
		if kind != "stencil" && kind != "spec" {
			t.Errorf("list entry %q has kind %q; want %q or %q", name, kind, "stencil", "spec")
		}
		kindCounts[kind]++
	}
	if kindCounts["stencil"] != len(registryNames) {
		t.Errorf("list entries with kind %q = %d; want %d", "stencil", kindCounts["stencil"], len(registryNames))
	}
	if kindCounts["spec"] != len(specsNames) {
		t.Errorf("list entries with kind %q = %d; want %d", "spec", kindCounts["spec"], len(specsNames))
	}
	for _, name := range registryNames {
		state, ok := seen[name]
		if !ok {
			t.Errorf("stencil list missing entry for %q", name)
			continue
		}
		if state != "untouched" {
			t.Errorf("stencil %q state = %q; want %q immediately after a fresh sync", name, state, "untouched")
		}
	}
	for _, name := range specsNames {
		if _, ok := seen[name]; !ok {
			t.Errorf("stencil list missing entry for spec %q", name)
		}
	}

	path := stencilstore.Path(fabriclayout.StencilsDir(h.Path), registryNames[0])
	aside := path + ".aside"
	if err := os.Rename(path, aside); err != nil {
		t.Fatalf("move a board copy aside: %v", err)
	}
	t.Cleanup(func() {
		if err := errors.Join(os.Remove(path), os.Rename(aside, path)); err != nil {
			t.Errorf("put the board copy back: %v", err)
		}
	})
	if err := os.Mkdir(path, 0o755); err != nil {
		t.Fatalf("put a directory in the board copy's place: %v", err)
	}
	env, code, raw = runCLI(t, worktree, "list")
	if code != 0 {
		t.Fatalf("stencil list over a copy that cannot be read = %d; want 0. output: %s", code, raw)
	}
	entry := diffAllEntry(t, env, registryNames[0])
	if cause, _ := entry["error"].(string); entry["state"] != "unreadable" || cause == "" {
		t.Errorf("list entry of a copy that cannot be read = %v; want the state %q with its cause", entry, "unreadable")
	}
}

// stepValidateReportsErrorAndWarning breaks two board copies directly.
// One gains a marker unknown to its shipped default, and one loses a marker its shipped default declares.
// It asserts validate reports the first as an error, the second as a warning, and exits non-zero overall.
func stepValidateReportsErrorAndWarning(t *testing.T, h *hubforge.Hub, worktree string) {
	registryNames := stencils.Registry().Names()
	stencilsDir := fabriclayout.StencilsDir(h.Path)
	errName := registryNames[0]
	warnName := registryNames[1]

	errPath := stencilstore.Path(stencilsDir, errName)
	errContent, err := os.ReadFile(errPath)
	if err != nil {
		t.Fatalf("read %s: %v", errPath, err)
	}
	broken := append(append([]byte{}, errContent...), []byte("\n{{.ZZZ_UNKNOWN_MARKER}}\n")...)
	if err := os.WriteFile(errPath, broken, 0o644); err != nil {
		t.Fatalf("write %s: %v", errPath, err)
	}

	warnPath := stencilstore.Path(stencilsDir, warnName)
	warnContent, err := os.ReadFile(warnPath)
	if err != nil {
		t.Fatalf("read %s: %v", warnPath, err)
	}
	markers, err := stencil.TopLevelMarkers(warnContent)
	if err != nil || len(markers) == 0 {
		t.Fatalf("TopLevelMarkers(%s) = %v, %v; want at least one marker", warnName, markers, err)
	}
	droppedMarker := markers[0]
	droppedToken := "{{." + droppedMarker + "}}"
	// Every occurrence has to go:
	// a stencil that declares the same marker in two places still declares it after one occurrence is removed,
	// and validate would rightly report nothing.
	newWarnContent := strings.ReplaceAll(string(warnContent), droppedToken, "")
	if newWarnContent == string(warnContent) {
		t.Fatalf("marker token %q not found in %s's on-disk content", droppedToken, warnName)
	}
	remaining, err := stencil.TopLevelMarkers([]byte(newWarnContent))
	if err != nil {
		t.Fatalf("TopLevelMarkers(%s) after dropping %q: %v", warnName, droppedMarker, err)
	}
	if slices.Contains(remaining, droppedMarker) {
		t.Fatalf("marker %q still declared by %s after dropping every %q token; markers = %v",
			droppedMarker, warnName, droppedToken, remaining)
	}
	if err := os.WriteFile(warnPath, []byte(newWarnContent), 0o644); err != nil {
		t.Fatalf("write %s: %v", warnPath, err)
	}

	env, code, raw := runCLI(t, worktree, "validate")
	if code == 0 {
		t.Fatalf("stencil validate = %d; want non-zero with an error-severity finding present. output: %s", code, raw)
	}
	findings, ok := env["findings"].([]any)
	if !ok {
		t.Fatalf("findings field missing or wrong type; got %v", env)
	}

	var sawError, sawWarning bool
	for _, f := range findings {
		m, ok := f.(map[string]any)
		if !ok {
			continue
		}
		switch {
		case m["name"] == errName && m["severity"] == stencilstore.SeverityError && m["marker"] == "ZZZ_UNKNOWN_MARKER":
			sawError = true
		case m["name"] == warnName && m["severity"] == stencilstore.SeverityWarning && m["marker"] == droppedMarker:
			sawWarning = true
		}
	}
	if !sawError {
		t.Errorf("validate findings missing the expected error finding for %q; got %v", errName, findings)
	}
	if !sawWarning {
		t.Errorf("validate findings missing the expected warning finding for %q; got %v", warnName, findings)
	}
}

// stepSecondSyncIsIdempotent runs a second sync straight after the first, with nothing changed in between.
// It asserts the sync writes nothing, creates no commit, and returns an empty mutations array.
func stepSecondSyncIsIdempotent(t *testing.T, h *hubforge.Hub, worktree string) {
	env, code, raw := runCLI(t, worktree, "sync")
	if code != 0 {
		t.Fatalf("second stencil sync = %d; want 0. output: %s", code, raw)
	}
	mutations, ok := env["mutations"].([]any)
	if !ok {
		t.Fatalf("mutations field missing or wrong type; got %v", env)
	}
	if len(mutations) != 0 {
		t.Errorf("second consecutive sync mutations = %v; want an empty array", mutations)
	}
	if committed, _ := env["committed"].(bool); committed {
		t.Errorf("second consecutive sync committed = true; want false since there was nothing to write")
	}
}

// stepUnstampedSyncRecordsNoWriter asserts that a copy the first sync wrote carries no `build=` key.
// The copy comes from this unstamped test binary.
func stepUnstampedSyncRecordsNoWriter(t *testing.T, h *hubforge.Hub, worktree string) {
	path := stencilstore.Path(fabriclayout.StencilsDir(h.Path), stencils.Registry().Names()[0])
	synced, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	if strings.Contains(string(synced), "build=") {
		t.Errorf("%s carries a build= key after a sync from an unstamped binary; want none", path)
	}
}

// stepDiffOne asserts both `diff <name>` outcomes, and that `changed` lists the one copy rewritten since the pins.
// A recoverable base, here a fabricated revision committed to board history,
// gives found:true and a non-empty diff against the real shipped default.
// An unrecoverable one, an on-disk stamp that matches no board history revision,
// gives found:false with an explicit reason and a non-empty fallback diff.
func stepDiffOne(t *testing.T, h *hubforge.Hub, worktree string) {
	boardDir := h.BoardDir()
	stencilsDir := fabriclayout.StencilsDir(h.Path)

	names := stencils.Registry().Names()

	prime, err := lymcwd.ResolveWorktree(worktree)
	if err != nil {
		t.Fatalf("lymcwd.ResolveWorktree(%s) error: %v", worktree, err)
	}
	pins, err := stencilstore.Pins(stencilsDir, stencils.Registry())
	if err != nil {
		t.Fatalf("stencilstore.Pins() error: %v", err)
	}
	if err := shedrun.WriteStencilPins(prime, shedrun.SelfRunID, shedrun.StencilPins{Stencils: pins}); err != nil {
		t.Fatalf("shedrun.WriteStencilPins() error: %v", err)
	}

	recoverName := names[2]
	recoverPath := stencilstore.Path(stencilsDir, recoverName)
	fabricated := []byte("<!-- fabricated historical default for a diff test -->\n\nFABRICATED BODY V1\n")
	fabHash := stencilstore.BodyHash(fabricated)
	fabStamped := stencilstore.ApplyStamp(fabricated, fabHash)
	if err := os.WriteFile(recoverPath, fabStamped, 0o644); err != nil {
		t.Fatalf("write %s: %v", recoverPath, err)
	}
	mustGitIn(t, boardDir, "add", "-A")
	mustGitIn(t, boardDir, "commit", "-m", "test: fabricate a historical stencil revision")

	env, code, raw := runCLI(t, worktree, "diff", recoverName)
	if code != 0 {
		t.Fatalf("stencil diff %s = %d; want 0. output: %s", recoverName, code, raw)
	}
	if found, _ := env["found"].(bool); !found {
		t.Fatalf("stencil diff %s found = %v; want true. output: %s", recoverName, env["found"], raw)
	}
	if diffText, _ := env["diff"].(string); diffText == "" {
		t.Errorf("stencil diff %s produced an empty diff against a seeded-then-changed default; want non-empty", recoverName)
	}

	env, code, raw = runCLI(t, worktree, "changed", filepath.Base(worktree))
	wantChanged := []any{map[string]any{"name": recoverName, "by_hand": false}}
	if code != 0 || !reflect.DeepEqual(env["changed"], wantChanged) {
		t.Errorf("stencil changed = %d, %s; want 0 and changed = %v", code, raw, wantChanged)
	}

	unrecoverName := names[3]
	unrecoverPath := stencilstore.Path(stencilsDir, unrecoverName)
	onDisk, err := os.ReadFile(unrecoverPath)
	if err != nil {
		t.Fatalf("read %s: %v", unrecoverPath, err)
	}
	bogusStamp := strings.Repeat("a", 64)
	if err := os.WriteFile(unrecoverPath, stencilstore.ApplyStamp(onDisk, bogusStamp), 0o644); err != nil {
		t.Fatalf("write %s: %v", unrecoverPath, err)
	}

	env, code, raw = runCLI(t, worktree, "diff", unrecoverName)
	if code != 0 {
		t.Fatalf("stencil diff %s = %d; want 0 (found:false is not itself an error). output: %s", unrecoverName, code, raw)
	}
	if found, _ := env["found"].(bool); found {
		t.Fatalf("stencil diff %s found = true; want false for an unrecoverable base", unrecoverName)
	}
	if reason, _ := env["reason"].(string); reason == "" {
		t.Errorf("stencil diff %s reports found:false with no reason; want an explicit reason", unrecoverName)
	}
	if diffText, _ := env["diff"].(string); diffText == "" {
		t.Errorf("stencil diff %s rendered an empty diff for an unrecoverable base; want the shipped-default-vs-on-disk fallback diff", unrecoverName)
	}
}

// stepPromoteRoundTripAndDiffAll asserts the port-back round trip of a board edit.
// diff --all --exit-code fails on the unported edit,
// and succeeds once promote has written exactly the edit, with the stamp line stripped, into the source tree.
// When a simulated next deploy lands the promoted content as the new shipped default,
// the reconciliation row restamps the board copy back to the untouched state.
func stepPromoteRoundTripAndDiffAll(t *testing.T, h *hubforge.Hub, worktree string) {
	stencilsDir := fabriclayout.StencilsDir(h.Path)
	sourceRoot := filepath.Join(worktree, "contracts", "stencils")
	if err := os.MkdirAll(sourceRoot, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", sourceRoot, err)
	}

	name := stencils.Registry().Names()[4]
	boardPath := stencilstore.Path(stencilsDir, name)
	seeded, err := os.ReadFile(boardPath)
	if err != nil {
		t.Fatalf("read %s: %v", boardPath, err)
	}

	// A worktree in sync with the board already holds this source file: the board copy minus its stamp.
	sourcePath := filepath.Join(sourceRoot, filepath.FromSlash(stencilstore.RelPath(name)))
	if err := os.MkdirAll(filepath.Dir(sourcePath), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(sourcePath), err)
	}
	if err := os.WriteFile(sourcePath, stripStampLine(seeded), 0o644); err != nil {
		t.Fatalf("write %s: %v", sourcePath, err)
	}

	if _, code, raw := runCLI(t, worktree, "diff", "--all", "--exit-code"); code != 0 {
		t.Fatalf("diff --all --exit-code before any edit = %d; want 0. output: %s", code, raw)
	}

	edited := append(append([]byte{}, seeded...), []byte("\n\nOPERATOR EDIT MARKER\n")...)
	if err := os.WriteFile(boardPath, edited, 0o644); err != nil {
		t.Fatalf("write %s: %v", boardPath, err)
	}

	env, code, raw := runCLI(t, worktree, "diff", "--all", "--exit-code")
	if code == 0 {
		t.Fatalf("diff --all --exit-code after an unported board edit = %d; want non-zero. output: %s", code, raw)
	}
	if diffAllEntry(t, env, name)["differs"] != true {
		t.Errorf("diff --all did not report %q as differing after the board edit; got %v", name, env)
	}

	env, code, raw = runCLI(t, worktree, "promote", name)
	if code != 0 {
		t.Fatalf("stencil promote %s = %d; want 0. output: %s", name, code, raw)
	}
	gotSource, err := os.ReadFile(sourcePath)
	if err != nil {
		t.Fatalf("read %s: %v", sourcePath, err)
	}
	wantSource := stripStampLine(edited)
	if string(gotSource) != string(wantSource) {
		t.Errorf("promote wrote %q; want %q (the edit with only its stamp line stripped)", gotSource, wantSource)
	}

	if _, code, raw := runCLI(t, worktree, "diff", "--all", "--exit-code"); code != 0 {
		t.Fatalf("diff --all --exit-code immediately after promote = %d; want 0. output: %s", code, raw)
	}

	// The next deploy, which lands the promoted content as the new shipped default, is simulated outside the CLI:
	// the CLI is permanently bound to the real compiled registry,
	// so it cannot be handed a fake "next" default in-process.
	promoted, err := os.ReadFile(sourcePath)
	if err != nil {
		t.Fatalf("read %s: %v", sourcePath, err)
	}
	fake := fakeRegistry{names: stencils.Registry().Names(), overrides: map[string][]byte{name: promoted}}
	if _, err := stencilstore.Reconcile(stencilsDir, fake, stencilstore.ModeProduction, stencilstore.Source{}); err != nil {
		t.Fatalf("stencilstore.Reconcile against the promoted default: %v", err)
	}

	restamped, err := os.ReadFile(boardPath)
	if err != nil {
		t.Fatalf("read %s: %v", boardPath, err)
	}
	if state := stencilstore.Classify(restamped, true, promoted); state != stencilstore.StateUntouched {
		t.Errorf("board copy state after reconciling against the promoted default = %v; want StateUntouched", state)
	}
}

// stepPromoteAndDiffAllRequireSourceTree asserts that promote and diff --all fail loudly, naming the missing tree.
// Neither command no-ops nor creates the tree when the worktree carries no contracts/stencils/ source tree at all.
// It must run before any step creates that tree.
func stepPromoteAndDiffAllRequireSourceTree(t *testing.T, h *hubforge.Hub, worktree string) {
	sourceRoot := filepath.Join(worktree, "contracts", "stencils")
	if _, err := os.Stat(sourceRoot); !os.IsNotExist(err) {
		t.Fatalf("contracts/stencils/ source tree unexpectedly present at %s before the test", sourceRoot)
	}

	name := stencils.Registry().Names()[0]

	if _, code, raw := runCLI(t, worktree, "diff", "--all"); code == 0 {
		t.Errorf("diff --all with no contracts/stencils/ source tree = %d; want non-zero. output: %s", code, raw)
	}
	if _, code, raw := runCLI(t, worktree, "promote", name); code == 0 {
		t.Errorf("promote %s with no contracts/stencils/ source tree = %d; want non-zero. output: %s", name, code, raw)
	}

	if _, err := os.Stat(sourceRoot); !os.IsNotExist(err) {
		t.Errorf("promote/diff --all created %s; neither must ever create the source tree", sourceRoot)
	}
}

// stepPromoteRequiresMatchingSourceFile asserts that promote errors, naming the missing file, rather than creating it.
// The worktree's contracts/stencils/ source tree exists, but the target stencil's own family subfile is absent from it.
// It creates the tree's root, so it runs after the step that needs the tree absent.
func stepPromoteRequiresMatchingSourceFile(t *testing.T, h *hubforge.Hub, worktree string) {
	sourceRoot := filepath.Join(worktree, "contracts", "stencils")
	if err := os.MkdirAll(sourceRoot, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", sourceRoot, err)
	}

	name := stencils.Registry().Names()[0]
	targetPath := filepath.Join(sourceRoot, filepath.FromSlash(stencilstore.RelPath(name)))
	if _, err := os.Stat(targetPath); !os.IsNotExist(err) {
		t.Fatalf("source file for %q unexpectedly present at %s before the test", name, targetPath)
	}

	if _, code, raw := runCLI(t, worktree, "promote", name); code == 0 {
		t.Errorf("promote %s with a contracts/stencils/ tree present but no matching source file = %d; want non-zero. output: %s", name, code, raw)
	}

	if _, err := os.Stat(targetPath); !os.IsNotExist(err) {
		t.Errorf("promote created %s for a missing source file; it must error instead", targetPath)
	}
}

// stepDiffAllRendersTheEndOfAFile asserts the exact diff text of changes that reach the end of a file.
func stepDiffAllRendersTheEndOfAFile(t *testing.T, h *hubforge.Hub, worktree string) {
	name := stencils.Registry().Names()[6]
	boardPath := stencilstore.Path(fabriclayout.StencilsDir(h.Path), name)
	sourcePath := filepath.Join(worktree, "contracts", "stencils", filepath.FromSlash(stencilstore.RelPath(name)))
	if err := os.MkdirAll(filepath.Dir(sourcePath), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(sourcePath), err)
	}

	const header = "--- worktree source\n+++ board copy\n"
	tests := []struct {
		name, source, board, want string
	}{
		{
			"change within three lines of the end",
			"one\ntwo\nthree\n", "one\nTWO\nthree\n",
			header + "@@ -1,3 +1,3 @@\n one\n-two\n+TWO\n three\n",
		},
		{
			"final newline alone",
			"one\ntwo\n", "one\ntwo",
			header + "@@ -1,2 +1,2 @@\n one\n-two\n+two\n\\ No newline at end of file\n",
		},
	}
	for _, tt := range tests {
		if err := os.WriteFile(sourcePath, []byte(tt.source), 0o644); err != nil {
			t.Fatalf("write %s: %v", sourcePath, err)
		}
		if err := os.WriteFile(boardPath, []byte(tt.board), 0o644); err != nil {
			t.Fatalf("write %s: %v", boardPath, err)
		}

		env, _, _ := runCLI(t, worktree, "diff", "--all")
		if got := diffAllEntry(t, env, name)["diff"]; got != tt.want {
			t.Errorf("%s: diff --all rendered %q; want %q", tt.name, got, tt.want)
		}
	}
}

// stepDriftWarningNeverBlocksExitCode asserts the port-back drift warning is logged.
// It never affects sync's exit code.
func stepDriftWarningNeverBlocksExitCode(t *testing.T, h *hubforge.Hub, worktree string) {
	sourceRoot := filepath.Join(worktree, "contracts", "stencils")

	name := stencils.Registry().Names()[5]
	sourcePath := filepath.Join(sourceRoot, filepath.FromSlash(stencilstore.RelPath(name)))
	if err := os.MkdirAll(filepath.Dir(sourcePath), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(sourcePath), err)
	}
	if err := os.WriteFile(sourcePath, []byte("<!-- stale worktree source -->\n\nSTALE BODY\n"), 0o644); err != nil {
		t.Fatalf("write %s: %v", sourcePath, err)
	}

	var buf bytes.Buffer
	logger.SetOutput(&buf)
	t.Cleanup(func() { logger.SetOutput(logger.DefaultOutput()) })

	if _, code, raw := runCLI(t, worktree, "sync"); code != 0 {
		t.Fatalf("stencil sync = %d; want 0 even though the board copy has drifted from the worktree source. output: %s", code, raw)
	}

	if !strings.Contains(buf.String(), "drifted from worktree source") {
		t.Errorf("expected a port-back drift warning on stderr; got %q", buf.String())
	}
}
