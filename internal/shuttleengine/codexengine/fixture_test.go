// fixture_test.go holds the helpers the engine's tests share and builds the on-disk fixtures they run against.
// The fixtures are a fake repository with linked worktrees and plain clones, each beside a records checkout.
// They also include an operator Codex home.
// The codex.yaml local layer points the engine at them,
// and a worktree layer names no writable root, so no test reaches the template's.
// No git process runs: the `.git` entries are written as git writes them.

package codexengine

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/shellguard"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
)

// repoFixture is a fake repository's main checkout and the two Codex homes, all under one resolved temp dir.
type repoFixture struct {
	base         string
	mainRoot     string
	lymHome      string
	operatorHome string
}

// newRepoFixture writes a main checkout with a `.git` directory, and an operator home holding auth.json and sessions;
// the lym home is left unmade.
func newRepoFixture(t *testing.T) repoFixture {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("resolve temp dir: %v", err)
	}
	repo := repoFixture{
		base:         base,
		mainRoot:     filepath.Join(base, "main"),
		lymHome:      filepath.Join(base, "lym-home"),
		operatorHome: filepath.Join(base, "operator-home"),
	}
	gitDir := filepath.Join(repo.mainRoot, ".git")
	mkdirAll(t, filepath.Join(gitDir, "objects"), filepath.Join(gitDir, "refs"), filepath.Join(repo.operatorHome, sessionsDirName))
	writeFile(t, filepath.Join(gitDir, "HEAD"), "ref: refs/heads/main\n")
	writeFile(t, filepath.Join(repo.operatorHome, authFileName), "{}")
	return repo
}

// addWorktree writes a linked worktree named name with a records checkout beside it.
// It also writes the codex.yaml layers, and returns the worktree's root and the records checkout.
func (r repoFixture) addWorktree(t *testing.T, name string) (anchor, records string) {
	t.Helper()
	anchor = filepath.Join(r.base, name)
	records = filepath.Join(r.base, name+"-records")
	gitDir := filepath.Join(r.mainRoot, ".git", "worktrees", name)
	mkdirAll(t, gitDir, anchor, records)
	writeFile(t, filepath.Join(gitDir, "HEAD"), "ref: refs/heads/"+name+"\n")
	writeFile(t, filepath.Join(gitDir, "commondir"), "../..\n")
	writeFile(t, filepath.Join(anchor, ".git"), "gitdir: "+gitDir+"\n")
	r.writeCodexLayer(t, anchor, "")
	writeWritableRoots(t, anchor, "")
	return anchor, records
}

// addClone writes a plain clone named name and the codex.yaml layers, and returns the clone's root.
// The clone's `.git` is a directory of its own, and the clone has no main checkout.
func (r repoFixture) addClone(t *testing.T, name string) string {
	t.Helper()
	anchor := filepath.Join(r.base, name)
	gitDir := filepath.Join(anchor, ".git")
	mkdirAll(t, filepath.Join(gitDir, "objects"), filepath.Join(gitDir, "refs"))
	writeFile(t, filepath.Join(gitDir, "HEAD"), "ref: refs/heads/main\n")
	r.writeCodexLayer(t, anchor, "")
	writeWritableRoots(t, anchor, "")
	return anchor
}

// wantGitDirs returns the git dirs a launch in the fixture checkout at anchor adds as writable roots:
// a plain clone's `.git` directory;
// for a linked worktree, its git dir under the main checkout, then the main checkout's `.git`.
func (r repoFixture) wantGitDirs(anchor string) []string {
	if isDir(filepath.Join(anchor, ".git")) {
		return []string{filepath.Join(anchor, ".git")}
	}
	commonDir := filepath.Join(r.mainRoot, ".git")
	return []string{filepath.Join(commonDir, "worktrees", filepath.Base(anchor)), commonDir}
}

// routeGitDirsThroughLink makes the linked worktree at anchor reach its git dir and common dir through a symlink:
// the worktree's `.git` gitfile names the `gitdir:` under the link, and the `commondir` file resolves under it too.
func (r repoFixture) routeGitDirsThroughLink(t *testing.T, anchor string) {
	t.Helper()
	link := filepath.Join(r.base, "main-link")
	if err := os.Symlink(r.mainRoot, link); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	gitDir := filepath.Join(link, ".git", "worktrees", filepath.Base(anchor))
	writeFile(t, filepath.Join(anchor, ".git"), "gitdir: "+gitDir+"\n")
}

// writeWritableRoots writes anchor's codex.yaml worktree layer, the one layer that may set codex.writable_roots;
// it names roots as the YAML list's items.
func writeWritableRoots(t *testing.T, anchor, roots string) {
	t.Helper()
	path := configengine.ConfigFile(anchor, "codex")
	mkdirAll(t, filepath.Dir(path))
	writeFile(t, path, "writable_roots: ["+roots+"]\n")
}

// writeCodexLayer writes anchor's codex.yaml local layer: the fixture's homes, then extra.
func (r repoFixture) writeCodexLayer(t *testing.T, anchor, extra string) {
	t.Helper()
	r.writeCodexConfig(t, configengine.LocalFile(anchor, "codex"), extra)
}

// writeCodexConfig writes the codex.yaml layer at path: the fixture's homes, then extra.
func (r repoFixture) writeCodexConfig(t *testing.T, path, extra string) {
	t.Helper()
	mkdirAll(t, filepath.Dir(path))
	writeFile(t, path, fmt.Sprintf("home: %s\noperator_home: %s\n%s", r.lymHome, r.operatorHome, extra))
}

// warnLog collects the warnings of one engine.
type warnLog struct {
	mu    sync.Mutex
	lines []string
}

// warn records msg and its arguments as one line.
func (w *warnLog) warn(msg string, args ...any) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.lines = append(w.lines, strings.TrimSpace(fmt.Sprintln(append([]any{msg}, args...)...)))
}

// String returns every warning, one per line.
func (w *warnLog) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return strings.Join(w.lines, "\n")
}

// newEngine returns an engine anchored at anchor whose warnings the returned log collects.
// Its sandbox probe reports a sandbox that starts, so no test runs Codex.
func newEngine(anchor string) (*Codex, *warnLog) {
	log := &warnLog{}
	engine := NewFromConfig(
		shuttleengine.Config{SubmitRedrawSettleMS: defaultSubmitRedrawSettleMS},
		configengine.Dirs{Anchor: anchor},
		Seams{SandboxProbe: func(string, string, string) error { return nil }},
	)
	engine.warn = log.warn
	return engine, log
}

// mkdirAll creates every directory of dirs.
func mkdirAll(t *testing.T, dirs ...string) {
	t.Helper()
	for _, dir := range dirs {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
	}
}

// writeFile writes content to path.
func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// writeExecutable writes a shell script with content to path and makes it executable.
func writeExecutable(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// readText returns the content of the file at path.
func readText(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

// runHook runs command under sh with payload on standard input and returns what it prints.
func runHook(t *testing.T, command, payload string) string {
	t.Helper()
	cmd := execkit.Command("sh", "-c", command)
	cmd.Stdin = strings.NewReader(payload)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("run hook %q: %v", command, err)
	}
	return string(out)
}

// stampLine returns the stamp line that a recording hook writes before the payload of hook, carrying at as its time.
func stampLine(hook, at string) string {
	return `{"` + shuttleengine.StampHookKey + `":"` + hook + `","` + shuttleengine.StampAtKey + `":"` + at + `"}`
}

// sampleRefuseRaw is a non-empty refuse list to render the guard rows with.
var sampleRefuseRaw = []string{"go test", "dotnet test"}

// rowNames returns the names of rows, in order.
func rowNames(rows []shellguard.Row) []string {
	names := make([]string, len(rows))
	for i, row := range rows {
		names[i] = row.Name
	}
	return names
}

// shellRowNames returns the names of the shell guard rows hanging on sw, for a hub whose refuse list is empty.
func shellRowNames(sw shellguard.Switch) []string {
	var names []string
	for _, row := range shellguard.Rows(foregroundPhrase, nil, shellguard.StrayLymDirs{}, langtable.Shipped(), langtable.Row{}) {
		if row.Switch == sw {
			names = append(names, row.Name)
		}
	}
	return names
}

// manifestItemsOf returns a record's items of the given channel and key, matched on channel and key alone.
func manifestItemsOf(m shuttleengine.Manifest, channel shuttleengine.ManifestChannel, key string) []shuttleengine.ManifestItem {
	var found []shuttleengine.ManifestItem
	for _, item := range m.Items {
		if item.Channel == channel && item.Key == key {
			found = append(found, item)
		}
	}
	return found
}

// wantInstructionsHead returns the developer instructions of a launch with guards and inputs in.
// Its agents config names no effort, its spec names skills, and it has no standing passage.
// They are the deny notice of the rows in announces, with the question-tool deny when questionDeny is set.
// The creel trust sentence and the subagent passage follow.
func wantInstructionsHead(questionDeny bool, guards []shellguard.Row, in guardInputs, skills []string) string {
	return denyNotice(questionDeny, guards, in) + " " + shuttleengine.CreelTrustSentence + "\n\n" + subagentPassage("", skills)
}

// autonomousHooks returns the tool hooks of an autonomous launch in runDir.
// The launch installs guards, under the template's batching nudge.
func autonomousHooks(runDir string, guards []shellguard.Row) toolHooks {
	return toolHooks{guards: guards, lymPath: testLymPath, questionDeny: true, batchingStatePath: filepath.Join(runDir, batchingNudgeStateFileName)}
}

// readRecord returns the trust record in the Codex home at home.
func readRecord(t *testing.T, home string) trustRecord {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(home, trustRecordFileName))
	if err != nil {
		t.Fatalf("read trust record: %v", err)
	}
	var record trustRecord
	if err := json.Unmarshal(data, &record); err != nil {
		t.Fatalf("decode trust record: %v", err)
	}
	return record
}

// fakeUserSetupSource answers a fixed setup or error and records the request it was asked.
type fakeUserSetupSource struct {
	setup shuttleengine.UserSetup
	err   error
	got   shuttleengine.UserSetupRequest
}

// UserSetup records req and returns the fixed answer.
func (f *fakeUserSetupSource) UserSetup(req shuttleengine.UserSetupRequest) (shuttleengine.UserSetup, error) {
	f.got = req
	return f.setup, f.err
}

// writeSkill writes the SKILL.md of a plugin's skill at version under root's marketplace folder and returns its path.
// The file holds the fixture body of the skill name.
func writeSkill(t *testing.T, root, marketplace, plugin, version, name string) string {
	t.Helper()
	file := filepath.Join(root, marketplace, plugin, version, skillsDirName, name, skillFileName)
	mkdirAll(t, filepath.Dir(file))
	writeFile(t, file, skillBody(name))
	return file
}

// skillBody returns the content of a fixture SKILL.md for the skill name.
func skillBody(name string) string {
	return "# " + name + "\n\nThe rules of " + name + ".\n"
}

// skillEngine returns an engine whose codex.yaml names root as its one skill root.
func skillEngine(t *testing.T, root string) *Codex {
	t.Helper()
	repo := newRepoFixture(t)
	anchor, _ := repo.addWorktree(t, "wt")
	repo.writeCodexLayer(t, anchor, "skill_roots: ["+root+"]\n")
	engine, _ := newEngine(anchor)
	return engine
}

// writeRollout writes lines as a rollout file and returns its path.
func writeRollout(t *testing.T, lines ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	writeFile(t, path, strings.Join(lines, "\n")+"\n")
	return path
}

// rolloutLine returns one event_msg line of a rollout at timestamp, its payload the JSON object body payload.
func rolloutLine(timestamp, payload string) string {
	return `{"timestamp":"` + timestamp + `","type":"event_msg","payload":{` + payload + `}}`
}

// tokenCountLine returns a token_count line whose latest call totals total tokens.
func tokenCountLine(timestamp string, total int) string {
	return rolloutLine(timestamp, `"type":"token_count","info":{"total_token_usage":{"input_tokens":99999,"total_tokens":99999},"last_token_usage":{"input_tokens":13866,"cached_input_tokens":11392,"output_tokens":5,"total_tokens":`+strconv.Itoa(total)+`},"model_context_window":258400},"rate_limits":{"limit_id":"codex"}`)
}

// totalCountLine returns a token_count line whose session total is the JSON object body total.
func totalCountLine(timestamp, total string) string {
	return rolloutLine(timestamp, `"type":"token_count","info":{"total_token_usage":{`+total+`},"last_token_usage":{"total_tokens":7}}`)
}

// rolloutUserItem returns the rollout line of a user message response item holding text.
func rolloutUserItem(text string) string {
	data, _ := json.Marshal(map[string]any{"type": "response_item", "payload": map[string]any{"type": "message", "role": "user", "content": []map[string]string{{"type": "input_text", "text": text}}}})
	return string(data)
}

// rolloutUserEvent returns the rollout line of a user_message event holding text.
func rolloutUserEvent(text string) string {
	data, _ := json.Marshal(map[string]any{"type": "event_msg", "payload": map[string]any{"type": "user_message", "message": text}})
	return string(data)
}

// rolloutToolCall returns the rollout line of a tool call of payload type kind whose arguments hold command.
func rolloutToolCall(kind, command string) string {
	arguments, _ := json.Marshal(map[string]string{"cmd": command})
	data, _ := json.Marshal(map[string]any{"type": "response_item", "payload": map[string]any{"type": kind, "name": "exec", "arguments": string(arguments)}})
	return string(data)
}

// rolloutExecCall returns the rollout line of a function_call running command.
func rolloutExecCall(command string) string {
	return rolloutToolCall("function_call", command)
}

// rolloutScriptCall returns the rollout line of a custom_tool_call exec whose input is script.
func rolloutScriptCall(script string) string {
	data, _ := json.Marshal(map[string]any{"type": "response_item", "payload": map[string]any{"type": "custom_tool_call", "name": "exec", "input": script}})
	return string(data)
}

// rolloutStringOutput returns the rollout line of a function_call_output whose output is the string text.
func rolloutStringOutput(text string) string {
	data, _ := json.Marshal(map[string]any{"type": "response_item", "payload": map[string]any{"type": "function_call_output", "output": text}})
	return string(data)
}

// rolloutBlocksOutput returns the rollout line of a custom_tool_call_output whose output is one text block per text.
func rolloutBlocksOutput(texts ...string) string {
	var blocks []map[string]string
	for _, text := range texts {
		blocks = append(blocks, map[string]string{"type": "input_text", "text": text})
	}
	data, _ := json.Marshal(map[string]any{"type": "response_item", "payload": map[string]any{"type": "custom_tool_call_output", "output": blocks}})
	return string(data)
}

// nudgeBase is the time the fixture rollout's first top-level call starts.
// Each later call starts a minute after the one before.
var nudgeBase = time.Date(2026, 11, 16, 10, 0, 0, 0, time.UTC)

// fixtureNested is one nested call of a fixture exec cell: a shell command, or an apply_patch when patch is set.
type fixtureNested struct {
	command string
	patch   bool
	// subdir names a directory under the fixture directory the call ran in; empty runs it in the fixture directory.
	subdir string
	// reads are the paths the call's parsed_cmd marks as read, as the command wrote them.
	reads []string
	// plainCwd writes the call's cwd as a plain path instead of a file:// URL.
	plainCwd bool
	// absoluteReads writes each read path joined onto the fixture directory instead of as the command wrote it.
	absoluteReads bool
	// directArgv writes the call's argv as the command's words with no shell flag.
	directArgv bool
	// noCwd leaves the call's cwd out of its item.
	noCwd bool
}

// fixtureCall is one top-level call of a fixture rollout.
// It is an exec cell of nested calls, or a spawn_agent function call when function is set.
type fixtureCall struct {
	function bool
	nested   []fixtureNested
	// after are items that complete after the call's output, outside every open cell; the last call has none.
	after []fixtureNested
}

// cell returns an exec cell running nested.
func cell(nested ...fixtureNested) fixtureCall {
	return fixtureCall{nested: nested}
}

// mustLine returns record as one JSON rollout line.
func mustLine(t *testing.T, record map[string]any) string {
	t.Helper()
	data, err := json.Marshal(record)
	if err != nil {
		t.Fatalf("marshal rollout line: %v", err)
	}
	return string(data)
}

// cellCallID returns the call id of the fixture's i-th top-level call.
func cellCallID(i int) string { return fmt.Sprintf("call-%d", i) }

// nestedItemID returns the item id of the j-th nested call of the fixture's i-th cell.
func nestedItemID(i, j int) string { return fmt.Sprintf("exec-%d-%d", i, j) }

// itemLine returns the item_completed line of the j-th nested call of cell i, run in dir or its subdir.
func itemLine(t *testing.T, dir string, i, j int, nested fixtureNested) string {
	t.Helper()
	item := map[string]any{"id": nestedItemID(i, j)}
	if nested.patch {
		item["type"] = itemFileChange
		item["changes"] = map[string]any{}
	} else {
		parsed := []map[string]any{}
		for _, read := range nested.reads {
			path := read
			if nested.absoluteReads {
				path = filepath.Join(dir, read)
			}
			parsed = append(parsed, map[string]any{"type": parsedCommandRead, "cmd": nested.command, "name": filepath.Base(read), "path": path})
		}
		argv := []string{"/bin/bash", "-lc", nested.command}
		if nested.directArgv {
			argv = strings.Fields(nested.command)
		}
		cwd := filepath.Join(dir, nested.subdir)
		item["type"] = itemCommandExecution
		item["command"] = argv
		item["cwd"] = "file://" + filepath.ToSlash(cwd)
		if nested.plainCwd {
			item["cwd"] = cwd
		}
		if nested.noCwd {
			delete(item, "cwd")
		}
		item["parsed_cmd"] = parsed
	}
	at := nudgeBase.Add(time.Duration(i) * time.Minute).Add(time.Second)
	return mustLine(t, map[string]any{"timestamp": at.Format(time.RFC3339Nano), "type": rolloutEventMessage, "payload": map[string]any{"type": rolloutItemCompleted, "item": item}})
}

// rolloutFixture returns the lines of a rollout holding a token_count reading of tokens, then calls in order.
// It holds no reading when tokens is 0.
// Every call but the last is closed by its output; the last is the open cell the hook's call runs in.
// Without lastItem the last nested call's item is left out, as Codex has not written it yet.
func rolloutFixture(t *testing.T, dir string, tokens int, calls []fixtureCall, lastItem bool) []string {
	t.Helper()
	var lines []string
	if tokens > 0 {
		lines = append(lines, tokenCountLine(nudgeBase.Add(-time.Minute).Format(time.RFC3339Nano), tokens))
	}
	for i, call := range calls {
		at := nudgeBase.Add(time.Duration(i) * time.Minute).Format(time.RFC3339Nano)
		last := i == len(calls)-1
		if call.function {
			lines = append(lines, mustLine(t, map[string]any{"timestamp": at, "type": rolloutResponseItem, "payload": map[string]any{"type": rolloutFunctionCall, "name": "spawn_agent", "namespace": "collaboration", "call_id": cellCallID(i), "arguments": "{}"}}))
		} else {
			lines = append(lines, mustLine(t, map[string]any{"timestamp": at, "type": rolloutResponseItem, "payload": map[string]any{"type": rolloutCustomToolCall, "name": execCellToolName, "call_id": cellCallID(i), "input": "await tools.exec_command()"}}))
			for j, nested := range call.nested {
				if last && j == len(call.nested)-1 && !lastItem {
					continue
				}
				lines = append(lines, itemLine(t, dir, i, j, nested))
			}
		}
		if !last {
			output := rolloutCustomToolCallOutput
			if call.function {
				output = rolloutFunctionCallOutput
			}
			lines = append(lines, mustLine(t, map[string]any{"timestamp": at, "type": rolloutResponseItem, "payload": map[string]any{"type": output, "call_id": cellCallID(i), "output": ""}}))
			for k, stray := range call.after {
				lines = append(lines, itemLine(t, dir, i, len(call.nested)+k, stray))
			}
		}
	}
	return lines
}
