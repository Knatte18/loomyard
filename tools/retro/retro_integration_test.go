//go:build !windows

// retro_integration_test.go runs retro.sh over a fixture records repository and the transcript roots of two accounts.
// It checks the tables the script writes, rows of the figures it renders and its exit when it finds no transcript.

package retro

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/filekit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// session is one row of sessions.jsonl.
type session struct {
	Slug    string `json:"slug"`
	Session string `json:"session"`
	Kind    string `json:"kind"`
	Title   string `json:"title"`
	Row     string `json:"row"`
	Model   string `json:"model"`
	// Cost is nil when the session's price is unknown.
	Cost        *float64 `json:"cost"`
	Turns       int      `json:"turns"`
	Calls       int      `json:"calls"`
	LookupTurns int      `json:"lookup_turns"`
	SerialSaved int      `json:"serial_saved"`
	Refusals    int      `json:"refusals"`
	GateRuns    int      `json:"gate_runs"`
	GateFails   int      `json:"gate_fails"`
}

// readLines returns the lines of path.
func readLines(t *testing.T, path string) []string {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	scanner := bufio.NewScanner(bytes.NewReader(content))
	for scanner.Scan() {
		lines = append(lines, scanner.Text())
	}
	return lines
}

// buildRecords makes a records repository with an archive tag for run-a.
// The tag holds four usage records of one row, one of them unpriced, a shed status and two review facts files.
// anchor is the directory of the repository its records directory lies in, "." for the root.
func buildRecords(t *testing.T, dir, anchor string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	gitkit.Git(t, dir, "init", "-b", "main")
	lymDir := filepath.Join(dir, anchor, lymdirs.LymDirName)
	// s1 is an outlier on turns alone and s3 on cost alone, so the rule must be turns or cost.
	filekit.Write(t, filepath.Join(lymDir, "usage", "session-s1.json"),
		`{"session_id":"s1","row":"Darn-Write","role":"darn","model":"claude-opus-5-5","cost_usd":0.6}`)
	filekit.Write(t, filepath.Join(lymDir, "usage", "session-s2.json"),
		`{"session_id":"s2","row":"Darn-Write","role":"darn","model":"claude-opus-5-5","cost_usd":0.5}`)
	filekit.Write(t, filepath.Join(lymDir, "usage", "session-s3.json"),
		`{"session_id":"s3","row":"Darn-Write","role":"darn","model":"claude-opus-5-5","cost_usd":1.2}`)
	filekit.Write(t, filepath.Join(lymDir, "usage", "session-s5.json"),
		`{"session_id":"s5","row":"Darn-Write","role":"darn","model":"claude-new","cost_usd":null}`)
	filekit.Write(t, filepath.Join(lymDir, "shed", "run-a", "status.json"), `{"history":[
		{"producer":"Darn-Write","outcome":"done","at":"2026-11-10T11:00:00Z","gate_attempts":2,"gate_spans":[
			{"gate":"verify","kind":"gate","start":"2026-11-10T10:00:00Z","end":"2026-11-10T10:05:00Z"},
			{"gate":"verify","kind":"rework","start":"2026-11-10T10:05:00Z","end":"2026-11-10T10:20:00Z"},
			{"gate":"verify","kind":"gate","start":"2026-11-10T10:20:00Z","end":"2026-11-10T10:25:00Z"}]},
		{"producer":"Finalize","outcome":"done","at":"2026-11-10T12:00:00Z"}]}`)
	filekit.Write(t, filepath.Join(lymDir, "reviews", "code", "round-1-facts.md"), "# Round 1 facts\n\n"+
		"| Round | Findings | BLOCKING | design | Gating |\n| --- | --- | --- | --- | --- |\n| 1 | 9 | 9 | 9 | 9 |\n")
	filekit.Write(t, filepath.Join(lymDir, "reviews", "code", "round-2-facts.md"), "# Round 2 facts\n\n"+
		"| Round | Findings | BLOCKING | design | Gating |\n| --- | --- | --- | --- | --- |\n"+
		"| 1 | 3 | 1 | 2 | 1 |\n| 2 | 1 | 0 | 1 | 0 |\n\n"+
		"## Recurring keys (ledger rounds each key was open in)\n\n- `stale-doc`: rounds 1, 2\n\n"+
		"## Keys open in an earlier round (ledger rounds each key was open in)\n\n- `other-key`: rounds 1\n")
	gitkit.Git(t, dir, "add", "-A")
	gitkit.Git(t, dir, "commit", "-m", "run-a records")
	gitkit.Git(t, dir, "tag", "archive/run-a/abc123")
}

// transcriptLines returns the lines of a transcript whose session made the given calls.
// Each call takes one turn and is answered by the matching result.
func transcriptLines(title string, calls []map[string]any, results []string) string {
	var lines []string
	if title != "" {
		line, _ := json.Marshal(map[string]any{"type": "custom-title", "customTitle": title})
		lines = append(lines, string(line))
	}
	for i, call := range calls {
		id := "t" + string(rune('a'+i))
		call["type"], call["id"] = "tool_use", id
		stamp := "2026-11-10T10:0" + string(rune('0'+i)) + ":00Z"
		turn, _ := json.Marshal(map[string]any{"type": "assistant", "timestamp": stamp,
			"message": map[string]any{"id": "m" + id, "content": []any{call}}})
		result, _ := json.Marshal(map[string]any{"type": "user", "timestamp": stamp,
			"message": map[string]any{"content": []any{map[string]any{"type": "tool_result", "tool_use_id": id, "content": results[i]}}}})
		lines = append(lines, string(turn), string(result))
	}
	return strings.Join(lines, "\n") + "\n"
}

func TestRetroScript_WritesTheFiguresOfEachRun(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	for _, tool := range []string{"jq", "awk", "bash"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Fatalf("retro.sh tests need %s on PATH: %v", tool, err)
		}
	}

	root := t.TempDir()
	records, home, hub, out := filepath.Join(root, "records"), filepath.Join(root, "home"), filepath.Join(root, "hub"), filepath.Join(root, "out")
	buildRecords(t, records, ".")
	anchored, anchoredOut := filepath.Join(root, "records-anchored"), filepath.Join(root, "out-anchored")
	// The space and the non-ASCII letter make git quote the path and a shell split it, unless the script prevents both.
	buildRecords(t, anchored, "back ände")
	runDirName := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			return r
		}
		return '-'
	}, filepath.Join(hub, "run-a"))
	defaultDir := filepath.Join(home, ".claude", "projects", runDirName)
	runDir := filepath.Join(home, ".claude-account1", "projects", runDirName)
	// The sixth call, a gate run moved to the background, fails only in the task notification that follows it.
	notification, _ := json.Marshal(map[string]any{"type": "queue-operation",
		"content": "<task-notification><tool-use-id>tf</tool-use-id><summary>Background command failed (exit code 1)</summary></task-notification>"})
	filekit.Write(t, filepath.Join(runDir, "s1.jsonl"), transcriptLines("ly:run-a:darn",
		[]map[string]any{
			{"name": "Read", "input": map[string]any{"file_path": "/w/a.go"}},
			{"name": "Bash", "input": map[string]any{"command": "grep -rn Foo internal/"}},
			{"name": "Bash", "input": map[string]any{"command": "rm -rf $DIR"}},
			{"name": "Bash", "input": map[string]any{"command": "lym gate test ./internal/x"}},
			{"name": "Edit", "input": map[string]any{"file_path": "/w/a.go"}},
			{"name": "Bash", "input": map[string]any{"command": "lym gate test ./internal/y"}},
		},
		[]string{"package a", "a.go:1:Foo", "PreToolUse:Bash hook error: Nothing in this command ran: run the other parts again. The refused part: rm on a computed path is refused here", "Exit code 1\nFAIL", "ok",
			"Command was moved to the background with ID: b1"})+string(notification)+"\n")
	edit := []map[string]any{{"name": "Edit", "input": map[string]any{"file_path": "/w/a.go"}}}
	// The default account holds an older copy of s1, made before the session went on under account 1, and s2 alone.
	olderCopy := filepath.Join(defaultDir, "s1.jsonl")
	filekit.Write(t, olderCopy, transcriptLines("ly:run-a:darn", edit, []string{"ok"}))
	copied := time.Date(2026, 11, 10, 10, 0, 0, 0, time.UTC)
	if err := os.Chtimes(olderCopy, copied, copied); err != nil {
		t.Fatal(err)
	}
	filekit.Write(t, filepath.Join(defaultDir, "s2.jsonl"), transcriptLines("ly:run-a:darn", append(edit, edit...), []string{"ok", "ok"}))
	filekit.Write(t, filepath.Join(runDir, "s3.jsonl"), transcriptLines("ly:run-a:darn", edit, []string{"ok"}))
	filekit.Write(t, filepath.Join(runDir, "s5.jsonl"), transcriptLines("ly:run-a:darn", append(edit, edit...), []string{"ok", "ok"}))
	filekit.Write(t, filepath.Join(runDir, "s4.jsonl"), transcriptLines("ly:run-a:gate-fixer", edit, []string{"ok"}))
	filekit.Write(t, filepath.Join(runDir, "s1/subagents/agent-f1.jsonl"), transcriptLines("",
		[]map[string]any{{"name": "Glob", "input": map[string]any{"pattern": "*.go"}}}, []string{"a.go"}))
	// A transcript cut off in the middle of a line must not stop the figures of the rest.
	filekit.Write(t, filepath.Join(runDir, "s6.jsonl"), `{"type":"assistant","mess`)
	// run-bad has a shed status cut off and run-half a second usage record cut off, each beside a whole transcript.
	for slug, files := range map[string]map[string]string{
		"run-bad": {
			"usage/session-b1.json":    `{"session_id":"b1","cost_usd":0.7}`,
			"shed/run-bad/status.json": `{"history":[`,
		},
		"run-half": {
			"usage/session-h1.json": `{"session_id":"h1","cost_usd":0.4}`,
			"usage/session-h2.json": `{"session_id":"h2",`,
		},
	} {
		gitkit.Git(t, records, "rm", "-r", "-q", lymdirs.LymDirName)
		for name, content := range files {
			filekit.Write(t, filepath.Join(records, lymdirs.LymDirName, name), content)
		}
		gitkit.Git(t, records, "add", "-A")
		gitkit.Git(t, records, "commit", "-m", slug+" records")
		gitkit.Git(t, records, "tag", "archive/"+slug+"/abc123")
		name := strings.TrimPrefix(slug, "run-")
		dir := strings.TrimSuffix(runDir, "a") + name
		filekit.Write(t, filepath.Join(dir, name[:1]+"1.jsonl"), transcriptLines("ly:"+slug+":darn", edit, []string{"ok"}))
	}
	list := filepath.Join(root, "task.md")
	filekit.Write(t, list, "## The runs\n\n- `run-a`, landed 2026-11-10T12:00:00Z\n- `run-gone`, landed 2026-11-10T13:00:00Z\n\n- `not-a-run` is prose\n")

	script, err := filepath.Abs("retro.sh")
	if err != nil {
		t.Fatal(err)
	}
	retro := func(recordsDir, outDir string, slugs ...string) ([]byte, error) {
		cmd := execkit.Command("bash", append([]string{script, outDir}, slugs...)...)
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "HOME="+home, "PROJECTS=", "HUB="+hub, "RECORDS="+recordsDir)
		return cmd.CombinedOutput()
	}
	if output, err := retro(records, out, "--from", list); err != nil {
		t.Fatalf("retro.sh = %v; want success:\n%s", err, output)
	}
	if output, err := retro(anchored, anchoredOut, "run-a"); err != nil {
		t.Fatalf("retro.sh over records anchored in a subdirectory = %v; want success:\n%s", err, output)
	}
	var exit *exec.ExitError
	if output, err := retro(records, filepath.Join(root, "out-gone"), "run-gone"); !errors.As(err, &exit) || exit.ExitCode() != 1 {
		t.Errorf("retro.sh over a run with no transcript = %v; want exit 1:\n%s", err, output)
	}

	bad := filepath.Join(root, "out-bad")
	if output, err := retro(records, bad, "run-bad", "run-half"); err != nil {
		t.Fatalf("retro.sh over runs with unreadable records = %v; want success:\n%s", err, output)
	}
	wantBad := map[string][]string{
		"missing.jsonl": {`{"slug":"run-bad","what":"readable shed status"}`,
			`{"slug":"run-half","what":"readable usage record"}`, `{"slug":"run-half","what":"shed status"}`},
		"runs.jsonl": {`{"slug":"run-bad","sessions":1,"forks":0,"turns":1,"cost":0.7,"unpriced":0,"refusals":0,"serial_saved":0,` +
			`"gate_runs":0,"gate_fails":0,"verify_runs":0,"verify_reworks":0,"gate_fixers":0,"rounds":0,"perches":""}`,
			`{"slug":"run-half","sessions":1,"forks":0,"turns":1,"cost":null,"unpriced":1,"refusals":0,"serial_saved":0,` +
				`"gate_runs":0,"gate_fails":0,"verify_runs":0,"verify_reworks":0,"gate_fixers":0,"rounds":0,"perches":""}`},
	}
	for file, want := range wantBad {
		if got := readLines(t, filepath.Join(bad, file)); !reflect.DeepEqual(got, want) {
			t.Errorf("unreadable %s = %q; want %q", file, got, want)
		}
	}
	// run-bad is priced and had no rework or refusal, so only its missing record keeps it from the ordinary runs.
	for _, line := range readLines(t, filepath.Join(bad, "figures.md")) {
		if strings.HasPrefix(line, "- run-bad (") {
			t.Errorf("figures.md offers a run with a missing record as ordinary: %q", line)
		}
	}

	var got []session
	for _, line := range readLines(t, filepath.Join(out, "sessions.jsonl")) {
		var row session
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			t.Fatalf("sessions.jsonl line %q: %v", line, err)
		}
		got = append(got, row)
	}
	usd := func(cost float64) *float64 { return &cost }
	want := []session{
		{Slug: "run-a", Session: "s1", Kind: "main", Title: "ly:run-a:darn", Row: "Darn-Write", Model: "claude-opus-5-5", Cost: usd(0.6),
			Turns: 6, Calls: 6, LookupTurns: 2, SerialSaved: 1, Refusals: 1, GateRuns: 2, GateFails: 2},
		{Slug: "run-a", Session: "agent-f1", Kind: "fork", Turns: 1, Calls: 1, LookupTurns: 1},
		{Slug: "run-a", Session: "s2", Kind: "main", Title: "ly:run-a:darn", Row: "Darn-Write", Model: "claude-opus-5-5", Cost: usd(0.5), Turns: 2, Calls: 2},
		{Slug: "run-a", Session: "s3", Kind: "main", Title: "ly:run-a:darn", Row: "Darn-Write", Model: "claude-opus-5-5", Cost: usd(1.2), Turns: 1, Calls: 1},
		{Slug: "run-a", Session: "s4", Kind: "main", Title: "ly:run-a:gate-fixer", Turns: 1, Calls: 1},
		{Slug: "run-a", Session: "s5", Kind: "main", Title: "ly:run-a:darn", Row: "Darn-Write", Model: "claude-new", Turns: 2, Calls: 2},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("sessions.jsonl = %+v; want %+v", got, want)
	}

	tables := []struct {
		file string
		want []string
	}{
		{"refusals.jsonl", []string{`{"slug":"run-a","session":"s1","kind":"main","turn":3,"tool":"Bash","refusal":"rm on a computed path is refused here"}`}},
		{"rows.jsonl", []string{
			`{"slug":"run-a","idx":0,"producer":"Darn-Write","outcome":"done","gate_attempts":2,"verify_runs":2,"verify_reworks":1,"routed_to":""}`,
			`{"slug":"run-a","idx":1,"producer":"Finalize","outcome":"done","gate_attempts":0,"verify_runs":0,"verify_reworks":0,"routed_to":""}`,
		}},
		{"facts.jsonl", []string{
			`{"slug":"run-a","perch":"code","round":1,"column":"Findings","value":"3"}`,
			`{"slug":"run-a","perch":"code","round":1,"column":"BLOCKING","value":"1"}`,
			`{"slug":"run-a","perch":"code","round":1,"column":"design","value":"2"}`,
			`{"slug":"run-a","perch":"code","round":1,"column":"Gating","value":"1"}`,
			`{"slug":"run-a","perch":"code","round":2,"column":"Findings","value":"1"}`,
			`{"slug":"run-a","perch":"code","round":2,"column":"BLOCKING","value":"0"}`,
			`{"slug":"run-a","perch":"code","round":2,"column":"design","value":"1"}`,
			`{"slug":"run-a","perch":"code","round":2,"column":"Gating","value":"0"}`,
		}},
		{"usage.jsonl", []string{
			`{"slug":"run-a","session":"s1","row":"Darn-Write","role":"darn","model":"claude-opus-5-5","cost":0.6}`,
			`{"slug":"run-a","session":"s2","row":"Darn-Write","role":"darn","model":"claude-opus-5-5","cost":0.5}`,
			`{"slug":"run-a","session":"s3","row":"Darn-Write","role":"darn","model":"claude-opus-5-5","cost":1.2}`,
			`{"slug":"run-a","session":"s5","row":"Darn-Write","role":"darn","model":"claude-new","cost":null}`,
		}},
		{"keys.jsonl", []string{`{"slug":"run-a","perch":"code","key":"stale-doc","rounds":"1, 2"}`}},
		{"missing.jsonl", []string{`{"slug":"run-a","what":"readable transcript","session":"s6"}`,
			`{"slug":"run-gone","what":"archive tag"}`, `{"slug":"run-gone","what":"transcript (Claude Code layout)"}`}},
		{"runs.jsonl", []string{`{"slug":"run-a","sessions":5,"forks":1,"turns":13,"cost":2.3,"unpriced":2,"refusals":1,"serial_saved":1,` +
			`"gate_runs":2,"gate_fails":2,"verify_runs":2,"verify_reworks":1,"gate_fixers":1,"rounds":2,"perches":"code 2"}`}},
	}
	for _, table := range tables {
		if got := readLines(t, filepath.Join(out, table.file)); !reflect.DeepEqual(got, table.want) {
			t.Errorf("%s = %q; want %q", table.file, got, table.want)
		}
		switch table.file {
		case "usage.jsonl", "rows.jsonl", "facts.jsonl", "keys.jsonl":
			if got := readLines(t, filepath.Join(anchoredOut, table.file)); !reflect.DeepEqual(got, table.want) {
				t.Errorf("anchored %s = %q; want %q", table.file, got, table.want)
			}
		}
	}

	figures := readLines(t, filepath.Join(out, "figures.md"))
	for _, want := range []string{
		"| run-a | 5 | 1 | $2.3 + unpriced | 2 | 1 | 1 | code 2 |",
		"| Darn-Write | 4 | 2 | $0.6 | 2 | run-a s1 (6 turns, $0.6); run-a s3 (1 turns, $1.2) |",
		"| Refused commands | 1 | 1 | 1 | run-a (1) |",
		"- no readable transcript, 1: run-a s6",
		"| code | Findings | 4 |",
		"| code | design | 3 |",
		"- run-a code: `stale-doc`, rounds 1, 2",
	} {
		found := false
		for _, line := range figures {
			found = found || line == want
		}
		if !found {
			t.Errorf("figures.md has no line %q:\n%s", want, strings.Join(figures, "\n"))
		}
	}
}
