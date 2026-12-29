// rewrite_integration_test.go drives `lym rewrite` over a fixture hub, with the agents' transcripts written by the test.

package rewritecli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/rewritecli"
	"github.com/Knatte18/loomyard/internal/rewriteengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/filekit"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// run returns the output of the rewrite command run with args in the directory cwd.
func run(cwd string, args ...string) string {
	var out bytes.Buffer
	clihelp.ExecuteIn(rewritecli.Command(), cwd, &out, args)
	return out.String()
}

// subagent is one recorded subagent of a lead.
type subagent struct {
	name, model, prompt string
	// peak is the most context tokens it held.
	peak int
	// calls are its tool calls, each a tool name and its input.
	calls [][2]string
}

// writeSubagent records agent, started now, in the lead's session in worktree, in place of its earlier one of that name.
func writeSubagent(t *testing.T, home, worktree string, agent subagent) {
	t.Helper()
	line := func(kind string, message map[string]any) string {
		data, err := json.Marshal(map[string]any{
			"type": kind, "isSidechain": true, "timestamp": time.Now().UTC().Format(time.RFC3339Nano),
			"effort": "medium", "message": message,
		})
		if err != nil {
			t.Fatal(err)
		}
		return string(data) + "\n"
	}
	var content []map[string]any
	for _, call := range agent.calls {
		content = append(content, map[string]any{"type": "tool_use", "id": call[1], "name": call[0], "input": json.RawMessage(call[1])})
	}
	project := filepath.Join(home, ".claude", "projects", regexp.MustCompile(`[^A-Za-z0-9]`).ReplaceAllString(worktree, "-"))
	filekit.Write(t, filepath.Join(project, "lead.jsonl"), line("user", map[string]any{"content": "lead"}))
	transcript := filepath.Join(project, "lead", "subagents", "agent-"+agent.name)
	filekit.Write(t, transcript+".meta.json", `{"agentType":"general-purpose"}`)
	filekit.Write(t, transcript+".jsonl", line("user", map[string]any{"content": agent.prompt})+
		line("assistant", map[string]any{
			"id": "m-" + agent.name, "model": agent.model, "content": content,
			"usage": map[string]any{"input_tokens": 10, "cache_read_input_tokens": agent.peak - 15, "output_tokens": 5},
		}))
}

func TestRewriteFilesDividesAndChecks(t *testing.T) {
	tiergate.Require(t, 1)
	// Not parallel: the transcripts are read under HOME, which the test sets.
	home := t.TempDir()
	t.Setenv("HOME", home)
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: ".", Pairs: []string{hubforge.TemplatePairSlug}})
	stencilkit.SeedInto(t, fabriclayout.StencilsDir(h.Path))

	envelope.RequireOK(t, run(h.PrimeWorktree(), "new"))
	tasks, err := boardengine.ReadTasks(h.BoardDir())
	if err != nil {
		t.Fatal(err)
	}
	filed := tasks[len(tasks)-1]
	if filed.Slug != "rewrite" || filed.Recipe != shedrun.RecipeSampler || filed.Status == nil || *filed.Status != boardengine.StatusDraft {
		t.Errorf("filed %+v; want the draft sampler task rewrite", filed)
	}
	if !strings.Contains(filed.Body, "rewrite-coordinator-spec.md") {
		t.Errorf("the body names no coordinator text:\n%s", filed.Body)
	}
	envelope.RequireErr(t, run(h.PrimeWorktree(), "new"), "--slug")
	// A configured junction name may name no pair, so the board refuses a new task of that slug.
	hubforge.SeedFabricConfig(t, h, "pathspec: notes\n")
	envelope.RequireErr(t, run(h.PrimeWorktree(), "new", "--slug", "notes"), "reserved for lym hub geometry")
	hubforge.SeedFabricConfig(t, h, "pathspec: \"\"\n")

	worktree := h.PairCodeWorktree(hubforge.TemplatePairSlug)
	long := strings.Repeat("// One more line.\n", 6)
	padding := "\nconst padding = \"" + strings.Repeat("x", 8_000) + "\"\n"
	// The formatter would sort the imports of src/b.go, which changes its code.
	unsorted := "package src\n\nimport (\n\t\"os\"\n\t\"fmt\"\n)\n\n// Old says b.\nfunc b() {}\n" + padding
	for path, content := range map[string]string{
		"src/a.go":           "package src\n\n// Old says a.\nfunc a() {}\n",
		"src/b.go":           unsorted,
		"src/c.go":           "package src\n\n// Old says c.\nfunc c() {}\n" + padding,
		"src/large.go":       "package src\n\n// Old says large.\nfunc large() {}\n" + strings.Repeat(padding, 4),
		"src/long.go":        "package src\n\n" + long + "func long() {}\n",
		"src/missing.py":     "def missing():\n    return 1\n",
		"src/generated.go":   "// Code generated by x. DO NOT EDIT.\n\npackage src\n",
		"src/generated.cs":   "\ufeff// <auto-generated />\r\nclass Generated\r\n{\r\n}\r\n",
		"src/legacy/e.go":    "package e\n\n// Old says e.\nfunc e() {}\n",
		"src/guide/guide.md": "# Guide\n",
	} {
		filekit.Write(t, filepath.Join(worktree, path), content)
	}
	gitkit.Git(t, worktree, "add", "src")
	gitkit.Git(t, worktree, "commit", "-m", "add the sources")

	var plan struct{ Areas []rewriteengine.Area }
	divide := func(args ...string) [][]string {
		t.Helper()
		out := run(worktree, append([]string{"divide", "--include", "src", "--exclude", "src/legacy"}, args...)...)
		envelope.RequireOK(t, out)
		if err := json.Unmarshal([]byte(out), &plan); err != nil {
			t.Fatal(err)
		}
		var files [][]string
		for _, block := range plan.Areas[0].Blocks {
			files = append(files, block.Files)
		}
		return files
	}
	// src/large.go has about 32,000 bytes, so the first round to divide it takes its short comment too.
	if got, want := divide("long"), [][]string{{"src/large.go"}, {"src/long.go", "src/missing.py"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("long blocks = %v; want %v", got, want)
	}
	large := plan.Areas[0].Blocks[0]
	if large.Model != "sonnet" || large.Effort != "medium" || !large.LargeFile || large.Review != nil {
		t.Errorf("large block = %+v; want a large file on sonnet at medium without a review", large)
	}
	if got, want := divide("doc"), [][]string{{"src/guide/guide.md"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("doc blocks = %v; want %v", got, want)
	}
	// At the round's default rate src/b.go and src/c.go take about 25,000 tokens each, so only one fits a block.
	// The round long has taken src/large.go whole.
	if got, want := divide("short", "--target", "50000"), [][]string{{"src/a.go", "src/b.go"}, {"src/c.go"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("short blocks = %v; want %v", got, want)
	}
	block := plan.Areas[0].Blocks[0]
	if block.Name != "short-001" || block.Model != "haiku" || block.Effort != "medium" {
		t.Errorf("first block = %+v; want short-001 on haiku at medium", block)
	}
	if block.Review == nil || block.Review.Model != "haiku" || block.Review.Effort != "medium" {
		t.Fatalf("review of the first block = %+v; want one on haiku at medium", block.Review)
	}

	readAt := func(path string) [2]string { return [2]string{"Read", `{"file_path":"` + path + `"}`} }
	read := func(file string) [2]string { return readAt(filepath.Join(worktree, file)) }
	requireText := func(path, want string) {
		t.Helper()
		if got, err := os.ReadFile(path); err != nil || string(got) != want {
			t.Errorf("%s holds %q (%v); want %q", path, got, err, want)
		}
	}
	for file, prompt := range map[string]string{block.PromptFile: block.Prompt, block.Review.PromptFile: block.Review.Prompt} {
		full, err := os.ReadFile(file)
		if err != nil || !strings.Contains(string(full), "- src/a.go\n- src/b.go\n") || !strings.Contains(prompt, file) {
			t.Errorf("the prompt %q does not lead to a full prompt that names the block's files; %s holds %q (%v)", prompt, file, full, err)
		}
	}
	edit := [2]string{"Edit", `{"file_path":"` + filepath.Join(worktree, "src/a.go") + `"}`}
	prose, quality := [2]string{"Skill", `{"skill":"scribe:prose"}`}, [2]string{"Skill", `{"skill":"scribe:code-quality"}`}

	const haiku = "claude-haiku-5-5"
	writeSubagent(t, home, worktree, subagent{"large", "claude-sonnet-5-6", large.Prompt, 60_000, [][2]string{readAt(large.PromptFile), prose, quality, read("src/large.go")}})
	envelope.RequireOK(t, run(worktree, "check", large.Name))

	writeSubagent(t, home, worktree, subagent{"worker", haiku, block.Prompt, 60_000, [][2]string{readAt(block.PromptFile), prose, quality, read("src/a.go"), read("src/b.go"), edit}})
	unformatted := "package src\n\n  // a does nothing.\nfunc a()  {}\n"
	filekit.Write(t, filepath.Join(worktree, "src/a.go"), unformatted)

	// While another process formats a block, a check waits; when its wait ends first, it judges the block unformatted.
	formatting, err := lock.AcquireWriteLock(fabriclayout.RewriteFormatLockPath(h.Path))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(lymcwd.WithCwd(context.Background(), worktree), 50*time.Millisecond)
	defer cancel()
	var out bytes.Buffer
	waiting := rewritecli.Command()
	waiting.SetOut(&out)
	waiting.SetArgs([]string{"check", block.Name})
	clihelp.RunRootCtx(ctx, waiting, &out)
	unreviewed := envelope.RequireErr(t, out.String(), block.Name)
	if notes, _ := unreviewed.Raw["notes"].([]any); len(notes) != 1 || !strings.HasPrefix(notes[0].(string), "no file was formatted") {
		t.Errorf("notes of a check that got no turn to format = %v; want one that no file was formatted", unreviewed.Raw["notes"])
	}
	requireText(filepath.Join(worktree, "src/a.go"), unformatted)
	if err := formatting.Release(); err != nil {
		t.Fatal(err)
	}
	noReviewer := `no reviewer started after the worker: no later fresh subagent has a prompt that opens with "Review the rewritten comments of block short-001."`
	if want := []any{noReviewer}; !reflect.DeepEqual(unreviewed.Raw["reasons"], want) {
		t.Errorf("reasons without a reviewer = %v; want %v", unreviewed.Raw["reasons"], want)
	}
	readDiff, readReviewPrompt := readAt(block.Review.Diff), readAt(block.Review.PromptFile)
	writeSubagent(t, home, worktree, subagent{"reviewer", haiku, block.Review.Prompt, 90_000, [][2]string{readReviewPrompt, prose, quality, read("src/a.go"), read("src/b.go")}})
	diffUnread := envelope.RequireErr(t, run(worktree, "check", block.Name), block.Name)
	if want := []any{"the reviewer never read " + block.Review.Diff}; !reflect.DeepEqual(diffUnread.Raw["reasons"], want) {
		t.Errorf("reasons with the diff unread = %v; want %v", diffUnread.Raw["reasons"], want)
	}
	writeSubagent(t, home, worktree, subagent{"reviewer", haiku, block.Review.Prompt, 90_000, [][2]string{readReviewPrompt, prose, quality, readDiff, read("src/a.go"), read("src/b.go")}})
	passed := envelope.RequireOK(t, run(worktree, "check", block.Name))
	if passed.Raw["peak_context"] != float64(60_000) {
		t.Errorf("peak_context = %v; want the worker's 60000", passed.Raw["peak_context"])
	}
	requireText(filepath.Join(worktree, "src/a.go"), "package src\n\n// a does nothing.\nfunc a() {}\n")
	requireText(filepath.Join(worktree, "src/b.go"), unsorted)
	if notes, _ := passed.Raw["notes"].([]any); len(notes) != 1 || !strings.HasPrefix(notes[0].(string), "src/b.go: ") {
		t.Errorf("notes = %v; want one on src/b.go", passed.Raw["notes"])
	}

	writeSubagent(t, home, worktree, subagent{"worker", haiku, block.Prompt, 60_000, [][2]string{prose, read("src/a.go"), edit, quality}})
	filekit.Write(t, filepath.Join(worktree, "src/a.go"), "package src\n\n// a does nothing.\nfunc a() { b() }\n")
	failed := envelope.RequireErr(t, run(worktree, "check", block.Name), block.Name)
	want := []any{
		"the worker did not load the skill scribe:code-quality before its first edit",
		"the worker never read " + block.PromptFile,
		"the worker never read src/b.go",
		noReviewer,
		"src/a.go: more than comments and docstrings changed",
	}
	if !reflect.DeepEqual(failed.Raw["reasons"], want) {
		t.Errorf("reasons = %v; want %v", failed.Raw["reasons"], want)
	}

	// The measured block took 40,000 tokens for its files, so a third file as large as src/b.go passes the target.
	if got, want := divide("short", "--target", "70000"), [][]string{{"src/a.go", "src/b.go"}, {"src/c.go"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("short blocks at the measured rate = %v; want %v", got, want)
	}
	if got, want := divide("short", "--target", "70000", "--rate", "1.25"), [][]string{{"src/a.go", "src/b.go", "src/c.go"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("short blocks at --rate 1.25 = %v; want %v", got, want)
	}

	if got, want := divide("long", "--model", "sonnet[medium]", "--rate", "1", "--target", "200000"), [][]string{{"src/long.go", "src/missing.py"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("long blocks on sonnet = %v; want %v", got, want)
	}
	if review := plan.Areas[0].Blocks[0].Review; review == nil || review.Model != "sonnet" {
		t.Errorf("review of a block on sonnet = %+v; want one on sonnet", review)
	}
	// On sonnet the round long takes no large file whole, so the short comment of src/large.go is left to the round short.
	if got, want := divide("short", "--target", "70000", "--rate", "1.25"), [][]string{{"src/a.go", "src/b.go", "src/c.go"}, {"src/large.go"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("short blocks once long no longer takes the large file = %v; want %v", got, want)
	}
}
