// verbs_test.go tests the board verbs beyond the store verbs' basics, such as promote and find, with their flags.

package boardcli_test

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/creelconfig"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubregistry"
	"github.com/Knatte18/loomyard/internal/standalonestate"
)

// runJSON runs the CLI and decodes its stdout as one JSON object.
func runJSON(t *testing.T, wantExit int, args ...string) map[string]any {
	t.Helper()
	exitCode, stdout := runCLI(t, args...)
	if exitCode != wantExit {
		t.Fatalf("%v: exit %d, want %d; stdout: %s", args, exitCode, wantExit, stdout)
	}
	var result map[string]any
	if err := json.Unmarshal([]byte(stdout), &result); err != nil {
		t.Fatalf("%v: parse output: %v; stdout: %s", args, err, stdout)
	}
	return result
}

// mustUpsert upserts one entry from a JSON payload.
func mustUpsert(t *testing.T, payload string) {
	t.Helper()
	runJSON(t, 0, "upsert", payload)
}

// mustUpsertBatch upserts the entries of payloads, in order, in one write.
func mustUpsertBatch(t *testing.T, payloads ...string) {
	t.Helper()
	runJSON(t, 0, "upsert-batch", `{"tasks":[`+strings.Join(payloads, ",")+`]}`)
}

// slugsOf returns the slug of each element of result["tasks"], in order.
func slugsOf(t *testing.T, result map[string]any) []string {
	t.Helper()
	tasks, ok := result["tasks"].([]any)
	if !ok {
		t.Fatalf("expected tasks array, got %v", result)
	}
	slugs := make([]string, len(tasks))
	for i, v := range tasks {
		slugs[i], _ = v.(map[string]any)["slug"].(string)
	}
	return slugs
}

// stepPromote pins that promote makes a task of an entry selected by slug or id, and leaves a task unchanged.
// --recipe and depends_on take effect in the promoting write, and upsert demotes a task to a note.
func stepPromote(t *testing.T, f *cliFixture) {
	mustUpsert(t, `{"slug":"p","title":"P","labels":["bug"]}`)

	task := runJSON(t, 0, "promote", `{"slug":"p"}`)["task"].(map[string]any)
	if task["kind"] != "task" {
		t.Fatalf("promote: kind = %v, want task", task["kind"])
	}

	// A task comes back unchanged.
	task = runJSON(t, 0, "promote", `{"slug":"p"}`)["task"].(map[string]any)
	if task["kind"] != "task" || task["slug"] != "p" {
		t.Fatalf("second promote: task = %v, want p unchanged as a task", task)
	}

	// An id selects the entry as a slug does.
	mustUpsert(t, `{"slug":"q","title":"Q","labels":["bug"]}`)
	q := runJSON(t, 0, "get", `{"slug":"q"}`)["task"].(map[string]any)
	task = runJSON(t, 0, "promote", `{"id":`+formatNumber(q["id"].(float64))+`}`)["task"].(map[string]any)
	if task["slug"] != "q" || task["kind"] != "task" {
		t.Fatalf("promote by id: task = %v, want q as a task", task)
	}

	// --recipe sets the recipe in the promoting write.
	mustUpsert(t, `{"slug":"r","title":"R","labels":["bug"]}`)
	task = runJSON(t, 0, "promote", `{"slug":"r"}`, "--recipe", "darn")["task"].(map[string]any)
	if task["kind"] != "task" || task["recipe"] != "darn" {
		t.Fatalf("promote --recipe darn: task = %v, want r as a darn task", task)
	}

	// depends_on sets the promoted task's dependencies in the promoting write.
	mustUpsert(t, `{"slug":"s","title":"S","labels":["bug"]}`)
	task = runJSON(t, 0, "promote", `{"slug":"s","depends_on":["q"]}`)["task"].(map[string]any)
	if deps, _ := task["depends_on"].([]any); task["kind"] != "task" || len(deps) != 1 || deps[0] != "q" {
		t.Fatalf("promote with depends_on: task = %v, want s as a task depending on q", task)
	}

	// A null depends_on is an empty list: the promotion is admitted and the task has no dependencies.
	mustUpsert(t, `{"slug":"u","title":"U","labels":["bug"]}`)
	task = runJSON(t, 0, "promote", `{"slug":"u","depends_on":null}`)["task"].(map[string]any)
	if deps, _ := task["depends_on"].([]any); task["kind"] != "task" || len(deps) != 0 {
		t.Fatalf("promote with null depends_on: task = %v, want u as a task with no dependencies", task)
	}

	// Demotion goes through upsert.
	task = runJSON(t, 0, "upsert", `{"slug":"p","kind":"note"}`)["task"].(map[string]any)
	if task["kind"] != "note" {
		t.Fatalf("demotion via upsert: kind = %v, want note", task["kind"])
	}
}

// stepPromote_Refusals pins that promote refuses a malformed payload and a missing one.
func stepPromote_Refusals(t *testing.T, f *cliFixture) {
	mustUpsert(t, `{"slug":"p","title":"P","labels":["bug"]}`)

	for name, payload := range map[string]string{
		"no payload key slug":     `{}`,
		"unknown key":             `{"slug":"p","kind":"task"}`,
		"slug and id":             `{"slug":"p","id":0}`,
		"depends_on not an array": `{"slug":"p","depends_on":"q"}`,
		"depends_on not strings":  `{"slug":"p","depends_on":[1]}`,
		"invalid json":            `{`,
	} {
		t.Run(name, func(t *testing.T) {
			result := runJSON(t, 1, "promote", payload)
			if ok, _ := result["ok"].(bool); ok {
				t.Fatalf("expected ok=false, got %v", result)
			}
		})
	}

	if exitCode, _ := runCLI(t, "promote"); exitCode != 1 {
		t.Fatalf("promote with no payload: exit %d, want 1", exitCode)
	}
}

// stepRaddle pins that raddle prints the stored proposal of a decision record or a filed slug verbatim.
// It also pins that raddle errors for a slug the raddle store does not hold, naming lym report raddle.
func stepRaddle(t *testing.T, f *cliFixture) {
	storeDir := boardengine.RaddleStoreDir(fabriclayout.BoardDir(filepath.Dir(f.cwd)), "plan")
	if err := os.MkdirAll(storeDir, 0o755); err != nil {
		t.Fatalf("create store directory: %v", err)
	}
	for name, content := range map[string]string{"store.json": `{"hash":"h","filed":["part"]}`, "proposal.yaml": "proposal: approved\n"} {
		if err := os.WriteFile(filepath.Join(storeDir, name), []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}

	for _, slug := range []string{"plan", "part"} {
		if exitCode, stdout := runCLI(t, "raddle", slug); exitCode != 0 || stdout != "proposal: approved\n" {
			t.Errorf("raddle %s = exit %d, %q; want exit 0 and the stored proposal verbatim", slug, exitCode, stdout)
		}
	}

	result := runJSON(t, 1, "raddle", "unheld")
	if message, _ := result["error"].(string); !strings.Contains(message, "lym report raddle") {
		t.Errorf("raddle unheld = %v; want an error naming lym report raddle", result)
	}
}

// stepDossier pins that dossier prints a report verbatim, also once a prune took the dossier off the board.
// It also pins that prune prints the reports it removes, and that a slug no dossier has is an error.
func stepDossier(t *testing.T, f *cliFixture) {
	mustUpsert(t, `{"slug":"study","title":"Study","kind":"note","labels":["dossier"],"body":"# Report\n"}`)
	wantReport := func(when string) {
		t.Helper()
		if exitCode, stdout := runCLI(t, "dossier", "study"); exitCode != 0 || stdout != "# Report\n" {
			t.Errorf("dossier study %s = exit %d, %q; want exit 0 and the report verbatim", when, exitCode, stdout)
		}
	}
	wantReport("while open")
	mustUpsert(t, `{"slug":"work","title":"Work","kind":"task","labels":["bug"],"dossiers":["study"]}`)
	runJSON(t, 0, "prune", "--apply")
	wantReport("after a prune")

	runJSON(t, 0, "remove", "work")
	if pruned := runJSON(t, 0, "prune", "--apply"); !reflect.DeepEqual(pruned["dossier_reports"], []any{"study"}) {
		t.Errorf("prune = %v; want dossier_reports [study], which no entry names now", pruned)
	}
	result := runJSON(t, 1, "dossier", "study")
	if message, _ := result["error"].(string); !strings.Contains(message, "lym board get") {
		t.Errorf("dossier of an unknown slug = %v; want an error naming lym board get", result)
	}
}

// stepTaskSessionFilesNotesOnly pins that the verbs carry the caller's strand name to the board: a run agent's new task is refused and its note is accepted.
// It also pins that each verb that adds a note answers with the project the board chose for it.
func stepTaskSessionFilesNotesOnly(t *testing.T, f *cliFixture) {
	mustUpsertBatch(t,
		`{"slug":"home","title":"H","kind":"project","labels":["enhancement"]}`,
		`{"slug":"task-a","title":"A","kind":"task","labels":["bug"],"project":"home"}`)
	t.Setenv(agentname.StrandNameEnv, "ly:task-a:loom")
	// The session's shortname is the hub's own, so the note it files is stamped with its run's slug.
	boltDir := fabriclayout.BoltDir(filepath.Dir(f.cwd))
	if err := os.MkdirAll(boltDir, 0o755); err != nil {
		t.Fatalf("create the Bolt dir: %v", err)
	}
	if err := fabricengine.WriteShortname(boltDir, "ly"); err != nil {
		t.Fatalf("WriteShortname() = %v; want nil", err)
	}
	t.Cleanup(func() {
		if err := os.Remove(filepath.Join(boltDir, fabriclayout.ShortnameFileName)); err != nil {
			t.Errorf("remove the shortname record: %v", err)
		}
	})

	result := runJSON(t, 1, "upsert", `{"slug":"follow-up","title":"F","kind":"task","labels":["bug"]}`)
	if message, _ := result["error"].(string); !strings.Contains(message, "ly:task-a:loom") || !strings.Contains(message, `"kind":"note"`) {
		t.Errorf("error %q does not name the session and the note way forward", message)
	}
	for _, write := range []struct{ verb, slug, payload string }{
		{"upsert", "follow-up", `{"slug":"follow-up","title":"F","kind":"note","labels":["bug"]}`},
		{"upsert-batch", "batched", `{"tasks":[{"slug":"batched","title":"B","labels":["bug"]}]}`},
		{"merge", "merged", `{"upsert":{"slug":"merged","title":"M","labels":["bug"]}}`},
	} {
		notice, _ := runJSON(t, 0, write.verb, write.payload)["notice"].(string)
		for _, want := range []string{`"home"`, `{"slug":"` + write.slug + `","project":"<project>"}`} {
			if !strings.Contains(notice, want) {
				t.Errorf("%s notice %q lacks %q", write.verb, notice, want)
			}
		}
	}
	if note, _ := runJSON(t, 0, "get", `{"slug":"follow-up"}`)["task"].(map[string]any); note["filed_by"] != "task-a" || note["project"] != "home" {
		t.Errorf("stored note = %v; want filed_by task-a and project home", note)
	}
}

// stepQueue pins the queue verb's payload, its queue envelope and list's queue places.
func stepQueue(t *testing.T, f *cliFixture) {
	mustUpsertBatch(t,
		`{"slug":"first","title":"first","kind":"task","labels":["bug"]}`,
		`{"slug":"second","title":"second","kind":"task","labels":["bug"]}`,
		`{"slug":"third","title":"third","kind":"task","labels":["bug"]}`)
	for _, slug := range []string{"first", "second", "third"} {
		runJSON(t, 0, "set-status", `{"slug":"`+slug+`","status":null}`)
	}
	queueSlugs := func(result map[string]any) []string {
		var slugs []string
		for _, slot := range result["queue"].([]any) {
			slugs = append(slugs, slot.(map[string]any)["slug"].(string))
		}
		return slugs
	}
	// Releases that share a whole second keep store order, so the queue starts as first, second, third either way.
	tests := []struct {
		name    string
		payload string
		want    []string
	}{
		{"BeforeByHandle", `{"slug":"third","before":"T2"}`, []string{"first", "third", "second"}},
		{"AfterBySlug", `{"handle":"T1","after":"second"}`, []string{"third", "second", "first"}},
		{"ToFirst", `{"slug":"first","to":"first"}`, []string{"first", "third", "second"}},
		{"ToLast", `{"slug":"first","to":"last"}`, []string{"third", "second", "first"}},
		// The third upsert of this board has the numeric id 2.
		{"BeforeByID", `{"slug":"first","before":2}`, []string{"first", "third", "second"}},
	}
	for _, tt := range tests {
		if got := queueSlugs(runJSON(t, 0, "queue", tt.payload)); !slices.Equal(got, tt.want) {
			t.Errorf("queue %s: queue = %v; want %v", tt.payload, got, tt.want)
		}
	}
	places := map[string]float64{}
	for _, task := range runJSON(t, 0, "list")["tasks"].([]any) {
		entry := task.(map[string]any)
		places[entry["slug"].(string)], _ = entry["queue"].(float64)
	}
	if want := map[string]float64{"first": 1, "third": 2, "second": 3}; !reflect.DeepEqual(places, want) {
		t.Errorf("list queue places = %v; want %v", places, want)
	}

	for name, payload := range map[string]string{
		"no place":        `{"slug":"first"}`,
		"two places":      `{"slug":"first","to":"last","before":"second"}`,
		"unknown end":     `{"slug":"first","to":"middle"}`,
		"fractional id":   `{"slug":"first","after":1.5}`,
		"unknown key":     `{"slug":"first","to":"last","title":"X"}`,
		"bare slug alone": `first`,
	} {
		if result := runJSON(t, 1, "queue", payload); result["ok"] != false {
			t.Errorf("queue %s (%s): result = %v; want a refusal", payload, name, result)
		}
	}
}

// stepRename pins the rename envelope, the rewritten depends_on and the payload refusals.
func stepRename(t *testing.T, f *cliFixture) {
	mustUpsert(t, `{"slug":"before","title":"Before","kind":"task","labels":["bug"]}`)
	mustUpsert(t, `{"slug":"after","title":"After","kind":"task","labels":["bug"],"depends_on":["before"],"body":"Waits on before."}`)

	result := runJSON(t, 0, "rename", `{"slug":"before","to":"renamed"}`)
	task := result["task"].(map[string]any)
	if task["slug"] != "renamed" || task["title"] != "Before" {
		t.Errorf("rename: task = %v, want slug renamed with title Before", task)
	}
	if mentions, _ := json.Marshal(result["mentions"]); string(mentions) != `["after"]` {
		t.Errorf("rename: mentions = %s, want [\"after\"]", mentions)
	}
	after := runJSON(t, 0, "get", `{"slug":"after"}`)["task"].(map[string]any)
	if deps, _ := json.Marshal(after["depends_on"]); string(deps) != `["renamed"]` {
		t.Errorf("rename: after.depends_on = %s, want [\"renamed\"]", deps)
	}

	renamed := runJSON(t, 0, "get", `{"slug":"renamed"}`)["task"].(map[string]any)
	result = runJSON(t, 0, "rename", `{"id":`+formatNumber(renamed["id"].(float64))+`,"to":"again"}`)
	if task := result["task"].(map[string]any); task["slug"] != "again" {
		t.Errorf("rename by id: task = %v, want slug again", task)
	}
	if mentions, _ := json.Marshal(result["mentions"]); string(mentions) != `[]` {
		t.Errorf("rename with no mention: mentions = %s, want []", mentions)
	}

	for name, payload := range map[string]string{
		"missing to":    `{"slug":"again"}`,
		"to not string": `{"slug":"again","to":1}`,
		"unknown key":   `{"slug":"again","to":"x","title":"X"}`,
		"target exists": `{"slug":"again","to":"after"}`,
	} {
		t.Run(name, func(t *testing.T) {
			if ok, _ := runJSON(t, 1, "rename", payload)["ok"].(bool); ok {
				t.Fatalf("rename %s: expected ok=false", payload)
			}
		})
	}
}

// stepPrune pins that a bare prune only reports the done entries, and that prune --apply removes them.
func stepPrune(t *testing.T, f *cliFixture) {
	mustUpsert(t, `{"slug":"keep","title":"Keep","labels":["bug"]}`)
	mustUpsert(t, `{"slug":"gone","title":"Gone","labels":["bug"]}`)
	runJSON(t, 0, "set-status", `{"slug":"gone","status":"done"}`)

	// A bare prune is a dry run: it reports the done entry and leaves it listed.
	result := runJSON(t, 0, "prune")
	removed, _ := result["removed"].([]any)
	if len(removed) != 1 || removed[0] != "gone" || result["applied"] != false {
		t.Fatalf("dry run: removed = %v applied = %v, want [gone] false", result["removed"], result["applied"])
	}
	if got := slugsOf(t, runJSON(t, 0, "list")); len(got) != 2 {
		t.Fatalf("after dry run: slugs = %v, want both entries still listed", got)
	}

	result = runJSON(t, 0, "prune", "--apply")
	removed, _ = result["removed"].([]any)
	if len(removed) != 1 || removed[0] != "gone" || result["applied"] != true {
		t.Fatalf("removed = %v applied = %v, want [gone] true", result["removed"], result["applied"])
	}

	if got := slugsOf(t, runJSON(t, 0, "list")); len(got) != 1 || got[0] != "keep" {
		t.Fatalf("after prune: slugs = %v, want [keep]", got)
	}

	// A second prune has nothing to remove and reports an empty array.
	result = runJSON(t, 0, "prune", "--apply")
	if removed, ok := result["removed"].([]any); !ok || len(removed) != 0 {
		t.Fatalf("second prune: removed = %v, want []", result["removed"])
	}
}

// stepFind pins that find matches its search text in a slug, title, brief or body, done entries included,
// and takes several arguments as one search text.
func stepFind(t *testing.T, f *cliFixture) {
	mustUpsertBatch(t,
		`{"slug":"needle-slug","title":"A","labels":["bug"]}`,
		`{"slug":"b","title":"has Needle title","labels":["bug"]}`,
		`{"slug":"c","title":"C","labels":["bug"],"brief":"needle in brief"}`,
		`{"slug":"d","title":"D","labels":["bug"],"body":"body mentions needle"}`,
		`{"slug":"e","title":"E","labels":["bug"],"body":"needle in a finished entry"}`,
		`{"slug":"f","title":"unrelated","labels":["bug"]}`)
	runJSON(t, 0, "set-status", `{"slug":"e","status":"done"}`)

	got := slugsOf(t, runJSON(t, 0, "find", "needle"))
	if len(got) != 5 {
		t.Fatalf("find needle: slugs = %v, want the five matching entries including the done one", got)
	}
	for _, slug := range got {
		if slug == "f" {
			t.Fatalf("find needle matched the unrelated entry: %v", got)
		}
	}

	// Several arguments join with single spaces into one search text.
	if got := slugsOf(t, runJSON(t, 0, "find", "needle", "in", "brief")); len(got) != 1 || got[0] != "c" {
		t.Fatalf("find needle in brief: slugs = %v, want [c]", got)
	}
}

// seedUndecidedLabel rewrites the seeded board.yaml of cwd to configure the undecided label.
func seedUndecidedLabel(t *testing.T, cwd string) {
	t.Helper()
	seedHubBoardConfig(t, filepath.Dir(cwd), "readme: Home.md\ndesign_prefix: proposal-\nlabels:\n  undecided: Not yet triaged\n")
}

// stepListAndFindLabelFilter pins that list and find keep only the entries carrying every --label given,
// and refuse a label that board.yaml does not configure and no entry carries.
func stepListAndFindLabelFilter(t *testing.T, f *cliFixture) {
	seedUndecidedLabel(t, f.cwd)
	mustUpsertBatch(t,
		`{"slug":"one","title":"One","kind":"note","labels":["bug"]}`,
		`{"slug":"two","title":"Two","kind":"note","labels":["bug","undecided"]}`,
		`{"slug":"three","title":"Three","kind":"note","labels":["enhancement","undecided"]}`)

	if got := slugsOf(t, runJSON(t, 0, "list", "--label", "bug", "--label", "undecided")); len(got) != 1 || got[0] != "two" {
		t.Fatalf("list --label bug --label undecided: slugs = %v, want [two]", got)
	}
	if got := slugsOf(t, runJSON(t, 0, "find", "--label", "undecided", "t")); len(got) != 2 {
		t.Fatalf("find --label undecided t: slugs = %v, want two and three", got)
	}

	for _, args := range [][]string{{"list", "--label", "mystery"}, {"find", "--label", "mystery", "t"}} {
		result := runJSON(t, 1, args...)
		if ok, _ := result["ok"].(bool); ok {
			t.Fatalf("%v: expected ok=false, got %v", args, result)
		}
		if msg, _ := result["error"].(string); !strings.Contains(msg, "mystery") || !strings.Contains(msg, "board.yaml") {
			t.Fatalf("%v: error = %q, want one naming the label and board.yaml", args, msg)
		}
	}
}

// stepFind_NoArgumentRefused pins that find with no argument is refused.
func stepFind_NoArgumentRefused(t *testing.T, f *cliFixture) {

	result := runJSON(t, 1, "find")
	if ok, _ := result["ok"].(bool); ok {
		t.Fatalf("expected ok=false, got %v", result)
	}
}

// textListingRows splits a --text listing into its first line and the handle (first field) of each row after it.
func textListingRows(stdout string) (firstLine string, handles []string) {
	lines := strings.Split(strings.TrimRight(stdout, "\n"), "\n")
	for _, line := range lines[1:] {
		if fields := strings.Fields(line); len(fields) > 0 {
			handles = append(handles, fields[0])
		}
	}
	return lines[0], handles
}

// stepListAndFindText pins the --text listings of list and find, list's --sort,
// and the empty prime_owner of a board that records none.
func stepListAndFindText(t *testing.T, f *cliFixture) {
	seedUndecidedLabel(t, f.cwd)
	mustUpsert(t, `{"slug":"later","title":"Later thing","kind":"note","labels":["enhancement","undecided"]}`)
	mustUpsert(t, `{"slug":"soon","title":"Soon thing","kind":"task","labels":["bug"]}`)
	runJSON(t, 0, "set-status", `{"slug":"soon","status":"active"}`)

	// The root project's P0 row stands before the first project, note or done entry.
	exitCode, stdout := runCLI(t, "list", "--text")
	firstLine, handles := textListingRows(stdout)
	if exitCode != 0 || firstLine != "prime owner: none" || !slices.Equal(handles, []string{"T1", "P0", "E1"}) {
		t.Fatalf("list --text: exit %d, first line %q, row handles %v, want exit 0, %q and [T1 P0 E1]",
			exitCode, firstLine, handles, "prime owner: none")
	}
	if got, present := runJSON(t, 0, "list")["prime_owner"]; !present || got != "" {
		t.Errorf("list: prime_owner = %v (present %t), want an empty string", got, present)
	}

	exitCode, stdout = runCLI(t, "find", "--text", "later")
	if lines := strings.Split(strings.TrimRight(stdout, "\n"), "\n"); exitCode != 0 || len(lines) != 1 ||
		!strings.HasPrefix(lines[0], "E1 ") || !strings.Contains(lines[0], "later") {
		t.Fatalf("find --text later: exit %d, stdout %q, want exit 0 and the one E1 later row", exitCode, stdout)
	}

	// A label filter keeps only entries carrying the label, so the root row is left out.
	exitCode, stdout = runCLI(t, "list", "--text", "--label", "bug")
	firstLine, handles = textListingRows(stdout)
	if exitCode != 0 || firstLine != "prime owner: none" || !slices.Equal(handles, []string{"T1"}) {
		t.Fatalf("list --text --label bug: exit %d, first line %q, row handles %v, want exit 0, %q and [T1]",
			exitCode, firstLine, handles, "prime owner: none")
	}

	// A backfilled creation date reorders --sort age, oldest first, and leaves --sort revised in README order.
	// Both entries get the same revised stamp, since the upserts above can fall in different whole seconds.
	mustUpsert(t, `{"slug":"soon","revised":"2026-02-03T04:05:06Z"}`)
	mustUpsert(t, `{"slug":"later","created":"2026-01-02T03:04:05Z","revised":"2026-02-03T04:05:06Z"}`)
	if got := slugsOf(t, runJSON(t, 0, "list", "--sort", "age")); !slices.Equal(got, []string{"later", "soon"}) {
		t.Fatalf("list --sort age: slugs = %v, want [later soon]", got)
	}
	if got := slugsOf(t, runJSON(t, 0, "list", "--sort", "revised")); !slices.Equal(got, []string{"soon", "later"}) {
		t.Fatalf("list --sort revised: slugs = %v, want [soon later]", got)
	}
	if result := runJSON(t, 1, "list", "--sort", "newest"); !strings.Contains(fmt.Sprint(result["error"]), "newest") {
		t.Fatalf("list --sort newest: result = %v, want a refusal naming the value", result)
	}

	// The root row goes last under --sort, and ahead of the done entries when no open project or note stands.
	_, stdout = runCLI(t, "list", "--text", "--sort", "age")
	if lines := strings.Split(strings.TrimRight(stdout, "\n"), "\n"); !strings.HasPrefix(lines[len(lines)-1], "P0 ") {
		t.Errorf("list --text --sort age = %q; want the P0 row last", stdout)
	}
	runJSON(t, 0, "set-status", `{"slug":"later","status":"done"}`)
	runJSON(t, 0, "set-status", `{"slug":"soon","status":"done"}`)
	_, stdout = runCLI(t, "list", "--text")
	if lines := strings.Split(strings.TrimRight(stdout, "\n"), "\n"); len(lines) != 4 || !strings.HasPrefix(lines[1], "P0 ") {
		t.Errorf("list --text with only done entries = %q; want the P0 row ahead of them", stdout)
	}
}

// stepListShowsASketch pins that the hub's board takes a note of the built-in sketch type,
// whatever its board.yaml lists,
// and that list --text lists it with handle S1.
// It pins too that a note given recur is listed as a chore, last and with when it files, and that get returns both times.
// A write that sets an interval below the gap between two checks says how often the chore acts.
func stepListShowsASketch(t *testing.T, f *cliFixture) {
	mustUpsert(t, `{"slug":"sketched","title":"Sketched thing","kind":"note","labels":["sketch"]}`)
	mustUpsert(t, `{"slug":"upkeep","title":"Upkeep","kind":"note","labels":["bug"],"recur":"weekly","recur_at":"monday 6:00"}`)

	exitCode, stdout := runCLI(t, "list", "--text")
	if exitCode != 0 {
		t.Fatalf("list --text: exit %d, stdout %q", exitCode, stdout)
	}
	const wantText = "task, weekly on Monday 06:00, never filed, next "
	lines := strings.Split(strings.TrimRight(stdout, "\n"), "\n")
	if last := lines[len(lines)-1]; lines[len(lines)-2] != "chores:" || !strings.HasPrefix(last, "C1 ") || !strings.Contains(last, wantText) {
		t.Errorf("list --text = %q; want it to end with a chores: line and a C1 row holding %q", stdout, wantText)
	}
	got := runJSON(t, 0, "get", "upkeep")
	next, _ := got["recur_next"].(string)
	if at, err := time.Parse(time.RFC3339, next); err != nil || at.Weekday() != time.Monday || at.Hour() != 6 {
		t.Errorf("get: recur_next = %q; want a Monday at 06:00 in RFC 3339", next)
	}
	if task, _ := got["task"].(map[string]any); task["recur_at"] != "Monday 06:00" {
		t.Errorf("get: recur_at = %v; want Monday 06:00", task["recur_at"])
	}
	short := runJSON(t, 0, "upsert", `{"slug":"upkeep","recur":"30s","recur_at":""}`)
	if notice, _ := short["notice"].(string); !strings.Contains(notice, "at most once every 1m") {
		t.Errorf("upsert of a 30s interval: notice = %q; want it to say how often the chore acts", notice)
	}
	for _, line := range lines {
		if strings.HasPrefix(line, "S1 ") && strings.Contains(line, "sketched") {
			return
		}
	}
	t.Errorf("list --text = %q; want an S1 row for the sketched note", stdout)
}

// stepOwners pins the owners get and list read from a board.json
// that records a prime owner and a beam project's owner.
// A task outside every beam reads as the prime's owner, a member of the beam as the beam's, and a note carries none;
// list prints the prime owner as prime_owner and opens its --text listing with it.
func stepOwners(t *testing.T, f *cliFixture) {
	// The board file is written directly, since the owner setter is not the subject.
	seedBoardFile(t, f.cwd, `{"version":1,"prime_owner":"neve","entries":[`+
		`{"id":0,"slug":"plain","title":"P","kind":"task","labels":["bug"]},`+
		`{"id":1,"slug":"owned","title":"O","kind":"task","labels":["bug"],"project":"beamed"},`+
		`{"id":2,"slug":"idea","title":"I","kind":"note","labels":["bug"]},`+
		`{"id":3,"slug":"beamed","title":"B","kind":"project","labels":["bug"],"beam":true,"owner_machine":"box"}]}`)
	want := map[string]any{"plain": "neve", "owned": "box", "idea": nil, "beamed": "box"}

	for slug, owner := range want {
		task := runJSON(t, 0, "get", `{"slug":"`+slug+`"}`)["task"].(map[string]any)
		if task["owner_machine"] != owner {
			t.Errorf("get %s: owner_machine = %v, want %v", slug, task["owner_machine"], owner)
		}
	}
	listed := runJSON(t, 0, "list")
	for _, entry := range listed["tasks"].([]any) {
		task := entry.(map[string]any)
		if got, slug := task["owner_machine"], task["slug"].(string); got != want[slug] {
			t.Errorf("list %s: owner_machine = %v, want %v", slug, got, want[slug])
		}
	}
	if got := listed["prime_owner"]; got != "neve" {
		t.Errorf("list: prime_owner = %v, want neve", got)
	}
	if exitCode, stdout := runCLI(t, "list", "--text"); exitCode != 0 || !strings.HasPrefix(stdout, "prime owner: neve\n") {
		t.Errorf("list --text: exit %d, stdout %q, want it to open with %q", exitCode, stdout, "prime owner: neve\n")
	}
}

// stepFrontTask pins the front and on_land guards on a seeded released front task.
// Every payload verb refuses a value other than the stored one and accepts the stored one unchanged.
// A change of the front task's project, kind or slug is refused with a removal command the remove verb accepts.
func stepFrontTask(t *testing.T, f *cliFixture) {
	seedBoardFile(t, f.cwd, `{"version":1,"draft_status":true,"entries":[`+
		`{"id":0,"slug":"fix","title":"Fix","kind":"task","labels":["bug"],"front":true,"on_land":"adopt-check"}]}`)

	refuse := func(t *testing.T, want string, args ...string) {
		t.Helper()
		result := runJSON(t, 1, args...)
		if msg, _ := result["error"].(string); !strings.Contains(msg, want) {
			t.Errorf("%v: error = %q, want it to carry %q", args, msg, want)
		}
	}
	const dropKeys = "drop the front and on_land keys from the payload"
	for _, key := range []string{`"front":false`, `"on_land":"x"`} {
		refuse(t, dropKeys, "upsert", `{"slug":"fix",`+key+`}`)
		refuse(t, dropKeys, "upsert-batch", `{"tasks":[{"slug":"fix",`+key+`}]}`)
		refuse(t, dropKeys, "merge", `{"upsert":{"slug":"fix",`+key+`}}`)
	}
	refuse(t, dropKeys, "upsert", `{"slug":"fix","front":"yes"}`)
	refuse(t, dropKeys, "upsert", `{"slug":"fix","on_land":7}`)

	runJSON(t, 0, "upsert", `{"slug":"fix","front":true,"on_land":"adopt-check"}`)
	if got := runJSON(t, 0, "get", `{"slug":"fix"}`)["task"].(map[string]any); got["front"] != true || got["on_land"] != "adopt-check" {
		t.Errorf("get after an echoing upsert: front, on_land = %v, %v; want true, adopt-check", got["front"], got["on_land"])
	}
	runJSON(t, 0, "upsert", `{"slug":"plain","title":"Plain","kind":"task","labels":["bug"],"front":false,"on_land":""}`)
	if got := runJSON(t, 0, "get", `{"slug":"plain"}`)["task"].(map[string]any); got["front"] != nil || got["on_land"] != nil {
		t.Errorf("get a new task filed with false and empty: front, on_land = %v, %v; want neither stored", got["front"], got["on_land"])
	}
	runJSON(t, 0, "upsert", `{"slug":"fix","title":"Fix again"}`)

	// The refusal's way forward is the removal below, so the payload it names is the one the remove verb is run with.
	const removePayload = `{"slug":"fix"}`
	const fixed = `lym board remove '` + removePayload + `'`
	refuse(t, fixed, "upsert", `{"slug":"fix","project":"other"}`)
	refuse(t, fixed, "upsert", `{"slug":"fix","kind":"note"}`)
	refuse(t, fixed, "rename", `{"slug":"fix","to":"moved"}`)

	runJSON(t, 0, "remove", removePayload)
	if got := runJSON(t, 0, "get", `{"slug":"fix"}`)["task"]; got != nil {
		t.Errorf("get after remove: task = %v; want none", got)
	}
}

// stepRemoveCommandParses pins that the remove verb,
// run with the payload of each command boardengine.RemoveCommand renders,
// removes the entry the slug names.
func stepRemoveCommandParses(t *testing.T, f *cliFixture) {
	slugs := []string{"fix", "adopt-fix-alpha-t1", "a-b-c-d"}
	entries := make([]string, len(slugs))
	for i, slug := range slugs {
		entries[i] = fmt.Sprintf(`{"id":%d,"slug":%q,"title":"T","kind":"task","labels":["bug"]}`, i, slug)
	}
	seedBoardFile(t, f.cwd, `{"version":1,"draft_status":true,"entries":[`+strings.Join(entries, ",")+`]}`)

	const prefix = "lym board remove '"
	for _, slug := range slugs {
		command := boardengine.RemoveCommand(slug)
		if !strings.HasPrefix(command, prefix) || !strings.HasSuffix(command, "'") {
			t.Fatalf("RemoveCommand(%q) = %q; want %s<payload>'", slug, command, prefix)
		}
		payload := strings.TrimSuffix(strings.TrimPrefix(command, prefix), "'")
		runJSON(t, 0, "remove", payload)
		if got := runJSON(t, 0, "get", fmt.Sprintf(`{"slug":%q}`, slug))["task"]; got != nil {
			t.Errorf("get %s after running %s: task = %v; want none", slug, command, got)
		}
	}
}

// stepProjectRelease pins that set-status with a null status on a project releases its draft member task,
// and that the success envelope's notice names the released member.
func stepProjectRelease(t *testing.T, f *cliFixture) {
	mustUpsert(t, `{"slug":"proj","title":"Proj","kind":"project","labels":["bug"]}`)
	mustUpsert(t, `{"slug":"member","title":"Member","kind":"task","labels":["bug"],"project":"proj"}`)

	result := runJSON(t, 0, "set-status", `{"slug":"proj","status":null}`)
	if notice, _ := result["notice"].(string); notice != "released the project's draft member tasks with it: member" {
		t.Errorf("set-status proj null: notice = %q, want it to name member", notice)
	}
	if task := runJSON(t, 0, "get", `{"slug":"member"}`)["task"].(map[string]any); task["status"] != nil {
		t.Errorf("get member after the project release: status = %v, want none", task["status"])
	}
}

// stepProjectGoal pins that a goal is approved, read back with its accepted should, and withdrawn through the verbs,
// and that the text listing marks it as not approved yet before the approval.
func stepProjectGoal(t *testing.T, f *cliFixture) {
	mustUpsert(t, `{"slug":"game","title":"Game","kind":"project","labels":["bug"],"budget":{"hours":24,"runs":30,"evaluations":5},`+
		`"body":"## Goal\n\nWin.\n\n## Checks\n\n- M1 must\n  - run: make\n  - expect: exit code 0\n- S1 should\n  - do: play\n  - see: a score\n"}`)
	if got := runJSON(t, 0, "goal", "game"); got["approved"] != nil {
		t.Errorf("goal before the approval: approved = %v; want null", got["approved"])
	}
	if _, stdout := runCLI(t, "list", "--text"); !strings.Contains(stdout, "GOAL: not approved yet") {
		t.Errorf("list --text before the approval = %q; want the goal marked as not approved yet", stdout)
	}

	runJSON(t, 0, "approve-goal", "game")
	runJSON(t, 0, "accept-check", `{"slug":"game","check":"S1","reason":"close","agreed_by":"judge"}`)
	got := runJSON(t, 0, "goal", "game")
	accepted, _ := got["accepted"].([]any)
	if checks, _ := got["checks"].([]any); got["approved"] == nil || got["level"] != "full auto" || len(checks) != 2 || len(accepted) != 1 {
		t.Errorf("goal after the approval = %v; want it approved at full auto, with two checks and one accepted", got)
	}

	mustUpsertBatch(t, `{"slug":"wish","title":"Wish","labels":["bug"],"project":"game","goal_need":"can_wait"}`, `{"slug":"loose","title":"Loose","labels":["bug"]}`)
	got = runJSON(t, 0, "goal", "wish")
	standing, _ := got["standing"].([]any)
	if waiting, _ := got["can_wait"].([]any); got["project"] != "game" || got["goal_reached"] != false || len(standing) != 2 || len(waiting) != 1 {
		t.Errorf("goal of the note wish = %v; want game, not reached, with two checks standing and one note that can wait", got)
	}
	runJSON(t, 1, "goal", "loose")
	refused := runJSON(t, 1, "answer-goal", `{"answers":[{"check":"M1","answer":"passed","evidence":"exit code 0"}]}`)
	if message, _ := refused["error"].(string); !strings.Contains(message, "no run of an evaluation") {
		t.Errorf("answer-goal outside an evaluation: error = %q; want it to say so", message)
	}

	runJSON(t, 0, "approve-goal", "game", "--withdraw")
	runJSON(t, 1, "approve-goal", `{"slug":"game","level":"half"}`)
	runJSON(t, 0, "approve-goal", `{"slug":"game","level":"auto"}`)
	if got := runJSON(t, 0, "goal", "game"); got["level"] != "auto" {
		t.Errorf("goal after an approval at auto: level = %v; want auto", got["level"])
	}
	runJSON(t, 1, "approve-goal", `{"slug":"game","level":"auto"}`, "--withdraw")
	runJSON(t, 0, "approve-goal", "game", "--withdraw")
	if got := runJSON(t, 0, "goal", "game"); got["approved"] != nil || got["level"] != nil {
		t.Errorf("goal after the withdrawal: approved, level = %v, %v; want null for both", got["approved"], got["level"])
	}
}

// stepProjects pins the project kind on a seeded hub:
// list and get carry parent_beam.
// It is root under a grouping project, and it names the beam once the project is hand-marked a beam.
// A task slug ending in the records suffix, or one equal to a configured junction name,
// is refused with an error that says why.
// A member's project change is refused while a worktree stands at its pair path;
// the refusal names `lym batten cancel <slug> --remove`.
// A plain directory at another entry's pair path is no pair, so its project change and rename go through.
func stepProjects(t *testing.T, f *cliFixture) {
	mustUpsert(t, `{"slug":"proj","title":"Proj","kind":"project","labels":["bug"]}`)
	mustUpsert(t, `{"slug":"member","title":"Member","kind":"task","labels":["bug"],"project":"proj"}`)

	parentBeamOfListed := func(slug string) any {
		for _, entry := range runJSON(t, 0, "list")["tasks"].([]any) {
			if task := entry.(map[string]any); task["slug"] == slug {
				return task["parent_beam"]
			}
		}
		t.Fatalf("list: no entry %q", slug)
		return nil
	}
	if got := runJSON(t, 0, "get", `{"slug":"member"}`)["parent_beam"]; got != boardengine.RootSubject {
		t.Errorf("get member under a grouping project: parent_beam = %v, want %s", got, boardengine.RootSubject)
	}
	if got := parentBeamOfListed("member"); got != boardengine.RootSubject {
		t.Errorf("list member under a grouping project: parent_beam = %v, want %s", got, boardengine.RootSubject)
	}

	seedBoardFile(t, f.cwd, `{"version":1,"entries":[`+
		`{"id":0,"slug":"proj","title":"Proj","kind":"project","labels":["bug"],"beam":true},`+
		`{"id":1,"slug":"other","title":"Other","kind":"project","labels":["bug"]},`+
		`{"id":2,"slug":"member","title":"Member","kind":"task","labels":["bug"],"project":"proj"}]}`)
	if got := runJSON(t, 0, "get", `{"slug":"member"}`)["parent_beam"]; got != "proj" {
		t.Errorf("get member of a beam: parent_beam = %v, want proj", got)
	}
	if got := parentBeamOfListed("member"); got != "proj" {
		t.Errorf("list member of a beam: parent_beam = %v, want proj", got)
	}
	if got := runJSON(t, 0, "get", `{"slug":"proj"}`)["parent_beam"]; got != boardengine.RootSubject {
		t.Errorf("get the beam itself: parent_beam = %v, want %s", got, boardengine.RootSubject)
	}

	if err := os.WriteFile(configengine.ConfigFile(fabriclayout.BoardDir(filepath.Dir(f.cwd)), "fabric"), []byte("branch_prefix: \"\"\npathspec: docs\n"), 0o644); err != nil {
		t.Fatalf("write fabric.yaml: %v", err)
	}
	refusals := []struct {
		slug string
		want string
	}{
		{fabriclayout.RecordsBranchName("made"), "must not end in"},
		{"docs", "reserved for lym hub geometry"},
	}
	for _, tt := range refusals {
		result := runJSON(t, 1, "upsert", `{"slug":"`+tt.slug+`","title":"T","kind":"task","labels":["bug"]}`)
		if msg, _ := result["error"].(string); !strings.Contains(msg, tt.want) {
			t.Errorf("upsert slug %q: error = %q, want it to carry %q", tt.slug, msg, tt.want)
		}
	}

	pairDir := filepath.Join(filepath.Dir(f.cwd), "member")
	for _, args := range [][]string{
		{"-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "--allow-empty", "-m", "init"},
		{"worktree", "add", "--detach", pairDir},
	} {
		if out, err := exec.Command("git", append([]string{"-C", f.cwd}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	result := runJSON(t, 1, "upsert", `{"slug":"member","project":"other"}`)
	if msg, _ := result["error"].(string); !strings.Contains(msg, "lym batten cancel member --remove") {
		t.Errorf("upsert a project change on an entry with a pair: error = %q, want it to name `lym batten cancel member --remove`", msg)
	}

	strayDir := filepath.Join(filepath.Dir(f.cwd), "strayed", "obj")
	if err := os.MkdirAll(strayDir, 0o755); err != nil {
		t.Fatalf("create a plain directory at a pair's path: %v", err)
	}
	mustUpsert(t, `{"slug":"strayed","title":"Strayed","kind":"task","labels":["bug"]}`)
	if task, _ := runJSON(t, 0, "upsert", `{"slug":"strayed","project":"other"}`)["task"].(map[string]any); task["project"] != "other" {
		t.Errorf("upsert a project change on an entry whose pair path holds a plain directory: task = %v, want project other", task)
	}
	if task, _ := runJSON(t, 0, "rename", `{"slug":"strayed","to":"strayed-again"}`)["task"].(map[string]any); task["slug"] != "strayed-again" {
		t.Errorf("rename an entry whose pair path holds a plain directory: task = %v, want slug strayed-again", task)
	}
}

// stepProjectMembers pins what the verbs say a project holds.
// get on the project lists its members, open apart from done.
// list --project keeps only its members, in JSON and --text.
// list --text shows each member's project; remove refuses the project while a member is open, naming it.
func stepProjectMembers(t *testing.T, f *cliFixture) {
	mustUpsertBatch(t,
		`{"slug":"proj","title":"Proj","kind":"project","labels":["bug"]}`,
		`{"slug":"open-task","title":"Open","kind":"task","labels":["bug"],"project":"proj"}`,
		`{"slug":"idea","title":"Idea","kind":"note","labels":["bug"],"project":"proj"}`,
		`{"slug":"landed","title":"Landed","kind":"task","labels":["bug"],"project":"proj"}`,
		`{"slug":"outside","title":"Outside","kind":"task","labels":["bug"]}`)
	runJSON(t, 0, "set-status", `{"slug":"landed","status":"done"}`)

	membersOf := func(group any) (slugs, kinds []string) {
		for _, entry := range group.([]any) {
			member := entry.(map[string]any)
			if handle, _ := member["handle"].(string); handle == "" {
				t.Errorf("get proj: member %v has no handle", member)
			}
			slugs = append(slugs, member["slug"].(string))
			kinds = append(kinds, member["kind"].(string))
		}
		return slugs, kinds
	}
	members, _ := runJSON(t, 0, "get", "proj")["members"].(map[string]any)
	if slugs, kinds := membersOf(members["open"]); !slices.Equal(slugs, []string{"open-task", "idea"}) || !slices.Equal(kinds, []string{"task", "note"}) {
		t.Errorf("get proj: open members = %v %v; want [open-task idea] [task note]", slugs, kinds)
	}
	done := members["done"].([]any)
	if len(done) != 1 || done[0].(map[string]any)["slug"] != "landed" || done[0].(map[string]any)["status"] != "done" {
		t.Errorf("get proj: done members = %v; want landed with status done", done)
	}
	if _, has := runJSON(t, 0, "get", "outside")["members"]; has {
		t.Errorf("get outside: envelope has members; want none for a task")
	}

	if got := slugsOf(t, runJSON(t, 0, "list", "--project", "proj")); !slices.Equal(got, []string{"open-task", "idea", "landed"}) {
		t.Errorf("list --project proj: slugs = %v; want [open-task idea landed]", got)
	}
	if got := slugsOf(t, runJSON(t, 0, "list", "--project", "root")); !slices.Equal(got, []string{"outside", "proj"}) {
		t.Errorf("list --project root: slugs = %v; want [outside proj]", got)
	}

	exitCode, stdout := runCLI(t, "list", "--text", "--project", "proj")
	lines := strings.Split(strings.TrimRight(stdout, "\n"), "\n")
	if exitCode != 0 || len(lines) != 4 {
		t.Fatalf("list --text --project proj: exit %d, stdout %q; want exit 0, the prime-owner line and three member rows", exitCode, stdout)
	}
	for _, line := range lines[1:] {
		if !strings.Contains(line, "project proj") {
			t.Errorf("list --text --project proj: row %q; want it to show project proj", line)
		}
	}
	_, stdout = runCLI(t, "list", "--text")
	for _, line := range strings.Split(stdout, "\n") {
		if strings.Contains(line, " outside ") && strings.Contains(line, "project ") {
			t.Errorf("list --text: row %q of an entry under no project shows a project", line)
		}
	}

	msg, _ := runJSON(t, 1, "remove", "proj")["error"].(string)
	if !strings.Contains(msg, "open-task") || !strings.Contains(msg, "idea") || strings.Contains(msg, "landed") {
		t.Errorf("remove proj: error = %q; want it to name open-task and idea and not the done landed", msg)
	}
	runJSON(t, 0, "upsert", `{"slug":"open-task","project":""}`)
	runJSON(t, 0, "remove", "idea")
	runJSON(t, 0, "remove", "proj")
}

// formatNumber renders a decoded JSON integer without a fractional part.
func formatNumber(f float64) string {
	b, _ := json.Marshal(int(f))
	return string(b)
}

// stepUpsertBodyFile pins that upsert --body-file stores the body from a path and from stdin,
// and refuses a body given twice.
func stepUpsertBodyFile(t *testing.T, f *cliFixture) {

	path := filepath.Join(t.TempDir(), "body.md")
	fileBody := "# Heading\n\nA \"quoted\" line.\n"
	if err := os.WriteFile(path, []byte(fileBody), 0o644); err != nil {
		t.Fatalf("write body file: %v", err)
	}
	runJSON(t, 0, "upsert", `{"slug":"from-file","title":"F","labels":["bug"]}`, "--body-file", path)
	got := runJSON(t, 0, "get", `{"slug":"from-file"}`)["task"].(map[string]any)
	if got["body"] != fileBody {
		t.Fatalf("body from file = %q, want %q", got["body"], fileBody)
	}

	stdinBody := "piped body\n"
	pipeStdin(t, stdinBody)
	runJSON(t, 0, "upsert", `{"slug":"from-stdin","title":"S","labels":["bug"]}`, "--body-file", "-")
	got = runJSON(t, 0, "get", `{"slug":"from-stdin"}`)["task"].(map[string]any)
	if got["body"] != stdinBody {
		t.Fatalf("body from stdin = %q, want %q", got["body"], stdinBody)
	}

	// Refusals leave the board unchanged and exit non-zero.
	runJSON(t, 1, "upsert", `{"slug":"both","title":"B","body":"x","labels":["bug"]}`, "--body-file", path)
	runJSON(t, 1, "upsert", "-", "--body-file", "-")
}

// stepMergeBodyFile pins that merge --body-file stores the body from a path and from stdin,
// and refuses a body given twice.
func stepMergeBodyFile(t *testing.T, f *cliFixture) {

	path := filepath.Join(t.TempDir(), "body.md")
	fileBody := "# Merged\n\nA \"quoted\" line.\n"
	if err := os.WriteFile(path, []byte(fileBody), 0o644); err != nil {
		t.Fatalf("write body file: %v", err)
	}
	mustUpsert(t, `{"slug":"old","title":"Old","labels":["bug"]}`)
	runJSON(t, 0, "merge", `{"remove_slugs":["old"],"upsert":{"slug":"merged","title":"M","labels":["bug"]}}`, "--body-file", path)
	got := runJSON(t, 0, "get", `{"slug":"merged"}`)["task"].(map[string]any)
	if got["body"] != fileBody {
		t.Fatalf("merged body from file = %q, want %q", got["body"], fileBody)
	}

	stdinBody := "piped body\n"
	pipeStdin(t, stdinBody)
	runJSON(t, 0, "merge", `{"upsert":{"slug":"from-stdin","title":"S","labels":["bug"]}}`, "--body-file", "-")
	got = runJSON(t, 0, "get", `{"slug":"from-stdin"}`)["task"].(map[string]any)
	if got["body"] != stdinBody {
		t.Fatalf("merged body from stdin = %q, want %q", got["body"], stdinBody)
	}

	// Refusals write nothing.
	mustUpsert(t, `{"slug":"keep","title":"Keep","labels":["bug"]}`)
	runJSON(t, 1, "merge", `{"remove_slugs":["keep"],"upsert":{"slug":"both","title":"B","body":"x","labels":["bug"]}}`, "--body-file", path)
	runJSON(t, 1, "merge", "-", "--body-file", "-")
	if got := runJSON(t, 0, "get", `{"slug":"keep"}`); got["task"] == nil {
		t.Fatal("refused merge removed keep")
	}
	if got := runJSON(t, 0, "get", `{"slug":"both"}`); got["task"] != nil {
		t.Fatalf("refused merge wrote both: %v", got)
	}
}

// stepGetBody pins that get --body prints a body byte for byte and an empty body as nothing,
// and refuses an absent target.
func stepGetBody(t *testing.T, f *cliFixture) {

	for slug, body := range map[string]string{
		"multi":    "# Heading\n\nline one\nline two\n",
		"no-final": "no trailing newline",
	} {
		path := filepath.Join(t.TempDir(), "body.md")
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatalf("write body file: %v", err)
		}
		runJSON(t, 0, "upsert", `{"slug":"`+slug+`","title":"T","labels":["bug"]}`, "--body-file", path)
		exitCode, stdout := runCLI(t, "get", `{"slug":"`+slug+`"}`, "--body")
		if exitCode != 0 || stdout != body {
			t.Fatalf("get --body %s: exit %d, stdout %q, want %q", slug, exitCode, stdout, body)
		}
	}

	mustUpsert(t, `{"slug":"empty","title":"E","labels":["bug"]}`)
	exitCode, stdout := runCLI(t, "get", `{"slug":"empty"}`, "--body")
	if exitCode != 0 || stdout != "" {
		t.Fatalf("get --body of an empty body: exit %d, stdout %q, want nothing", exitCode, stdout)
	}

	result := runJSON(t, 1, "get", `{"slug":"absent"}`, "--body")
	if msg, _ := result["error"].(string); !strings.Contains(msg, "absent") {
		t.Fatalf("absent slug: error = %q, want it to name the slug", msg)
	}
	if got := runJSON(t, 0, "get", `{"slug":"absent"}`); got["task"] != nil {
		t.Fatalf("flagless get of an absent slug: %v, want task:null", got)
	}
}

// stepGetBodyRoundTrip pins that the bytes of get --body, fed back through upsert --body-file,
// leave the body unchanged.
func stepGetBodyRoundTrip(t *testing.T, f *cliFixture) {

	body := "# Heading\n\n- item \"one\"\n- item two\n\ntail\n"
	path := filepath.Join(t.TempDir(), "body.md")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("write body file: %v", err)
	}
	runJSON(t, 0, "upsert", `{"slug":"rt","title":"R","labels":["bug"]}`, "--body-file", path)

	_, printed := runCLI(t, "get", `{"slug":"rt"}`, "--body")
	if err := os.WriteFile(path, []byte(printed), 0o644); err != nil {
		t.Fatalf("write printed body: %v", err)
	}
	runJSON(t, 0, "upsert", `{"slug":"rt"}`, "--body-file", path)
	got := runJSON(t, 0, "get", `{"slug":"rt"}`)["task"].(map[string]any)
	if got["body"] != body {
		t.Fatalf("body after round trip = %q, want %q", got["body"], body)
	}
}

// stepGetRecord pins the discussed flag in the get envelope and the record that get --record prints.
// The record prints byte for byte, and each case with no record to print is refused.
func stepGetRecord(t *testing.T, f *cliFixture) {
	hub := filepath.Dir(f.cwd)
	mustUpsert(t, `{"slug":"talked","title":"T","labels":["bug"]}`)
	mustUpsert(t, `{"slug":"plain","title":"P","labels":["bug"]}`)
	board, err := boardengine.OpenHub(hub)
	if err != nil {
		t.Fatalf("OpenHub: %v", err)
	}
	record := "# Decision record\n\nno trailing newline"
	if err := board.StoreDecisionRecord("talked", []byte(record)); err != nil {
		t.Fatalf("StoreDecisionRecord: %v", err)
	}

	if task := runJSON(t, 0, "get", `{"slug":"talked"}`)["task"].(map[string]any); task["discussed"] != true {
		t.Errorf("get of a discussed entry: discussed = %v; want true", task["discussed"])
	}
	if task := runJSON(t, 0, "get", `{"slug":"plain"}`)["task"].(map[string]any); task["discussed"] != nil {
		t.Errorf("get of an undiscussed entry: discussed = %v; want no key", task["discussed"])
	}
	if exitCode, stdout := runCLI(t, "get", `{"slug":"talked"}`, "--record"); exitCode != 0 || stdout != record {
		t.Fatalf("get --record: exit %d, stdout %q; want 0 and %q", exitCode, stdout, record)
	}

	if err := os.Remove(filepath.Join(fabriclayout.BoardDir(hub), "decision-talked.md")); err != nil {
		t.Fatalf("remove decision-talked.md: %v", err)
	}
	refusals := []struct {
		name    string
		args    []string
		wantErr string
	}{
		{"UndiscussedEntry", []string{"get", `{"slug":"plain"}`, "--record"}, "lym loom decision store"},
		{"AbsentEntry", []string{"get", `{"slug":"absent"}`, "--record"}, "check the slug, id or handle with lym board list"},
		{"FlaggedEntryWhoseFileWasDeleted", []string{"get", `{"slug":"talked"}`, "--record"}, "has no decision-talked.md"},
		{"BesideBody", []string{"get", `{"slug":"talked"}`, "--record", "--body"}, "pass one of them"},
	}
	for _, tt := range refusals {
		result := runJSON(t, 1, tt.args...)
		if msg, _ := result["error"].(string); !strings.Contains(msg, tt.wantErr) {
			t.Errorf("%s: error = %q; want one containing %q", tt.name, msg, tt.wantErr)
		}
	}
}

// decisionRecordText returns a decision record that passes the section, decision-id and acceptance checks:
// every required H2, decision D1 under Decisions and an acceptance bullet naming D1.
func decisionRecordText(goal string) string {
	return "# Decision record\n\n" +
		"## Goal\n\n" + goal + "\n\n" +
		"## Scope\n\nScoped.\n\n" +
		"## Decisions\n\n### D1 — First\n\nBody.\n\n" +
		"## Constraints\n\nNone.\n\n" +
		"## Auto-mode assumptions\n\nNone.\n\n" +
		"## Open risks\n\nNone.\n\n" +
		"## Acceptance criteria\n\n- D1 holds.\n"
}

// writeTempFile writes content to a new file under t.TempDir() and returns its path.
func writeTempFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "record.md")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	return path
}

// seedDiscussedSketch files the Sketch slug titled "Old" with body.
// It then stores record as the Sketch's decision record, which flags it discussed.
// The caller must have set BOARD_SKIP_GIT, so that storing the record spawns no sync.
func seedDiscussedSketch(t *testing.T, f *cliFixture, slug, body, record string) {
	t.Helper()
	payload, err := json.Marshal(map[string]any{"slug": slug, "title": "Old", "kind": "note", "labels": []string{"sketch"}, "body": body})
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	mustUpsert(t, string(payload))
	board, err := boardengine.OpenHub(filepath.Dir(f.cwd))
	if err != nil {
		t.Fatalf("OpenHub: %v", err)
	}
	if err := board.StoreDecisionRecord(slug, []byte(record)); err != nil {
		t.Fatalf("StoreDecisionRecord: %v", err)
	}
}

// stepUpsertRecordFile pins upsert --record-file at the CLI:
// a valid file replaces the stored record in the write that lands the payload,
// and each refusal writes nothing and names its way forward.
// The file checks, the probe wiring, the session guard and the absent entry stand for the engine's refusals.
func stepUpsertRecordFile(t *testing.T, f *cliFixture) {
	const slugPayload = `{"slug":"sketched","title":"New"}`
	stored := decisionRecordText("Stored goal")
	seedDiscussedSketch(t, f, "sketched", "body", stored)

	requireUntouched := func(t *testing.T) {
		t.Helper()
		if exitCode, stdout := runCLI(t, "get", `{"slug":"sketched"}`, "--record"); exitCode != 0 || stdout != stored {
			t.Errorf("get --record: exit %d, stdout %q; want 0 and the stored record %q", exitCode, stdout, stored)
		}
		if task := runJSON(t, 0, "get", `{"slug":"sketched"}`)["task"].(map[string]any); task["title"] != "Old" {
			t.Errorf("title = %v; want Old, nothing written", task["title"])
		}
	}

	valid := decisionRecordText("New goal")
	refusals := []struct {
		name    string
		payload string
		// record is the file's content; a nil record names a path where no file exists.
		record *string
		env    map[string]string
		// boardPath runs the verb under --board-path, which resolves no worktree.
		boardPath bool
		wantErr   []string
	}{
		{
			name:    "a record missing Scope",
			payload: slugPayload,
			record:  ptr(strings.Replace(valid, "## Scope\n\nScoped.\n\n", "", 1)),
			wantErr: []string{"## Scope", "way forward"},
		},
		{
			name:    "a decision no acceptance bullet names",
			payload: slugPayload,
			record:  ptr(strings.Replace(valid, "## Constraints", "### D2 — Second\n\nBody.\n\n## Constraints", 1)),
			wantErr: []string{"decision D2 is named in no acceptance criteria bullet", "way forward"},
		},
		{
			name:    "a file that does not exist",
			payload: slugPayload,
			wantErr: []string{"missing-record.md", "way forward"},
		},
		{
			name:    "an origin that cannot be probed",
			payload: slugPayload,
			record:  &valid,
			env:     map[string]string{"FABRIC_SKIP_GIT": "", "FABRIC_SKIP_PUSH": ""},
			wantErr: []string{"resolve the cause above, then re-run the upsert"},
		},
		{
			name:      "a records branch that --board-path cannot resolve",
			payload:   slugPayload,
			record:    &valid,
			boardPath: true,
			wantErr:   []string{"only from a hub worktree", "resolve the cause above, then re-run the upsert"},
		},
		{
			name:    "a run task session",
			payload: slugPayload,
			record:  &valid,
			env:     map[string]string{agentname.StrandNameEnv: "ly:task-a:loom"},
			wantErr: []string{"ly:task-a:loom", "way forward"},
		},
		{
			name:    "a slug not on the board",
			payload: `{"slug":"absent","title":"New"}`,
			record:  &valid,
			wantErr: []string{"no board entry"},
		},
	}
	for _, tt := range refusals {
		t.Run("refuses "+tt.name, func(t *testing.T) {
			for key, value := range tt.env {
				t.Setenv(key, value)
			}
			path := filepath.Join(t.TempDir(), "missing-record.md")
			if tt.record != nil {
				path = writeTempFile(t, *tt.record)
			}
			args := []string{"upsert", tt.payload, "--record-file", path}
			if tt.boardPath {
				args = append([]string{"--board-path", fabriclayout.BoardDir(filepath.Dir(f.cwd))}, args...)
			}
			result := runJSON(t, 1, args...)
			message, _ := result["error"].(string)
			for _, want := range tt.wantErr {
				if !strings.Contains(message, want) {
					t.Errorf("error %q lacks %q", message, want)
				}
			}
			requireUntouched(t)
		})
	}

	t.Run("a valid record replaces the stored one with the payload", func(t *testing.T) {
		t.Setenv("FABRIC_SKIP_PUSH", "1")
		result := runJSON(t, 0, "upsert", slugPayload, "--record-file", writeTempFile(t, valid))
		if ok, _ := result["ok"].(bool); !ok {
			t.Fatalf("envelope = %v; want ok", result)
		}
		if warning, present := result["warning"]; present {
			t.Errorf("upsert --record-file warning = %v; want no warning key", warning)
		}
		if exitCode, stdout := runCLI(t, "get", `{"slug":"sketched"}`, "--record"); exitCode != 0 || stdout != valid {
			t.Errorf("get --record: exit %d, stdout %q; want 0 and the file's bytes %q", exitCode, stdout, valid)
		}
		if task := runJSON(t, 0, "get", `{"slug":"sketched"}`)["task"].(map[string]any); task["title"] != "New" {
			t.Errorf("title = %v; want New", task["title"])
		}
	})
}

// ptr returns a pointer to value.
func ptr[T any](value T) *T { return &value }

// stepUpsertAndPromoteWarnOnChangedSketchBody pins the upsert and promote envelopes' warning:
// a body edit on a Sketch whose record is stored is saved and the upsert's warning names --record-file;
// the Sketch is then still promoted and the promote's warning names --record-file,
// and a Sketch whose body is unchanged carries no warning key.
func stepUpsertAndPromoteWarnOnChangedSketchBody(t *testing.T, f *cliFixture) {
	record := decisionRecordText("Goal")
	seedDiscussedSketch(t, f, "changed", "v1", record)
	seedDiscussedSketch(t, f, "steady", "v1", record)
	result := runJSON(t, 0, "upsert", `{"slug":"changed","body":"v2"}`)
	if warning, _ := result["warning"].(string); !strings.Contains(warning, "--record-file") {
		t.Errorf("upsert of a body edit on a Sketch: warning = %q; want one naming --record-file", warning)
	}

	result = runJSON(t, 0, "promote", `{"slug":"changed"}`)
	if warning, _ := result["warning"].(string); !strings.Contains(warning, "--record-file") {
		t.Errorf("promote of a Sketch with an edited body: warning = %q; want one naming --record-file", warning)
	}
	if task := result["task"].(map[string]any); task["kind"] != "task" {
		t.Errorf("promote of a Sketch with an edited body: task = %v; want it promoted anyway", task)
	}

	result = runJSON(t, 0, "promote", `{"slug":"steady"}`)
	if warning, has := result["warning"]; has {
		t.Errorf("promote of a Sketch with an unchanged body: warning = %v; want no warning key", warning)
	}
}

// pipeStdin replaces os.Stdin with a file holding content until the test ends.
func pipeStdin(t *testing.T, content string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "stdin")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write stdin file: %v", err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("open stdin file: %v", err)
	}
	orig := os.Stdin
	os.Stdin = f
	t.Cleanup(func() {
		os.Stdin = orig
		f.Close()
	})
}

// labelPairs returns the label/description pairs of result[key], in order.
func labelPairs(t *testing.T, result map[string]any, key string) [][2]string {
	t.Helper()
	list, ok := result[key].([]any)
	if !ok {
		t.Fatalf("expected %s array, got %v", key, result)
	}
	pairs := make([][2]string, len(list))
	for i, v := range list {
		m := v.(map[string]any)
		pairs[i] = [2]string{m["label"].(string), m["description"].(string)}
	}
	return pairs
}

// sketchPair returns the first type label the labels verb printed.
// It fails t unless that label is the built-in sketch type with a description, which leads every board's types.
func sketchPair(t *testing.T, result map[string]any) [2]string {
	t.Helper()
	pairs := labelPairs(t, result, "types")
	if len(pairs) == 0 || pairs[0][0] != "sketch" || pairs[0][1] == "" {
		t.Fatalf("types = %v; want the described sketch type label first", pairs)
	}
	return pairs[0]
}

// withClosingTypes returns listed followed by the last three type labels the labels verb printed.
// It fails t unless those are the built-in dossier, user and chore types, each with a description.
func withClosingTypes(t *testing.T, result map[string]any, listed ...[2]string) [][2]string {
	t.Helper()
	pairs := labelPairs(t, result, "types")
	builtIn := []string{"dossier", "user", "chore"}
	if len(pairs) < len(builtIn) {
		t.Fatalf("types = %v; want them to end with %v", pairs, builtIn)
	}
	closing := pairs[len(pairs)-len(builtIn):]
	for i, name := range builtIn {
		if closing[i][0] != name || closing[i][1] == "" {
			t.Fatalf("types = %v; want them to end with %v, each described", pairs, builtIn)
		}
	}
	return append(listed, closing...)
}

// stepLabelsMapShapedPrintsFileOrderWithDescriptions pins that labels prints map-shaped types and labels
// in file order with their descriptions, the listed types between the built-in sketch and dossier types.
func stepLabelsMapShapedPrintsFileOrderWithDescriptions(t *testing.T, f *cliFixture) {
	cwd := f.cwd
	content := "readme: Home.md\ndesign_prefix: proposal-\ntypes:\n  enhancement: A new capability\n  bug: Something broken\nlabels:\n  quarry: The code index\n  board: The task board\n"
	seedHubBoardConfig(t, filepath.Dir(cwd), content)

	result := runJSON(t, 0, "labels")
	wantTypes := withClosingTypes(t, result, sketchPair(t, result), [2]string{"enhancement", "A new capability"}, [2]string{"bug", "Something broken"})
	wantLabels := [][2]string{{"quarry", "The code index"}, {"board", "The task board"}}
	if got := labelPairs(t, result, "types"); !slices.Equal(got, wantTypes) {
		t.Fatalf("types = %v, want %v", got, wantTypes)
	}
	if got := labelPairs(t, result, "labels"); !slices.Equal(got, wantLabels) {
		t.Fatalf("labels = %v, want %v", got, wantLabels)
	}
}

// stepLabelsListShapedPrintsNamesWithEmptyDescriptions pins that labels prints list-shaped types and labels
// with empty descriptions, the listed types between the built-in sketch and dossier types.
func stepLabelsListShapedPrintsNamesWithEmptyDescriptions(t *testing.T, f *cliFixture) {
	cwd := f.cwd
	content := "readme: Home.md\ndesign_prefix: proposal-\ntypes: [bug, enhancement]\nlabels: [quarry]\n"
	seedHubBoardConfig(t, filepath.Dir(cwd), content)

	result := runJSON(t, 0, "labels")
	wantTypes := withClosingTypes(t, result, sketchPair(t, result), [2]string{"bug", ""}, [2]string{"enhancement", ""})
	wantLabels := [][2]string{{"quarry", ""}}
	if got := labelPairs(t, result, "types"); !slices.Equal(got, wantTypes) {
		t.Fatalf("types = %v, want %v", got, wantTypes)
	}
	if got := labelPairs(t, result, "labels"); !slices.Equal(got, wantLabels) {
		t.Fatalf("labels = %v, want %v", got, wantLabels)
	}
}

// stepProfiles pins the profiles verb.
// With no profiles.yaml it prints the template's starting profiles in name order, each with its settings.
// It also prints the template's defaults.
// A hub file without profiles prints an empty list.
func stepProfiles(t *testing.T, f *cliFixture) {
	result := runJSON(t, 0, "profiles")
	list, _ := result["profiles"].([]any)
	var names []string
	for _, entry := range list {
		profile, _ := entry.(map[string]any)
		name, _ := profile["name"].(string)
		names = append(names, name)
		if settings, _ := profile["settings"].(map[string]any); len(settings) == 0 {
			t.Errorf("profile %q has no settings; got %v", name, profile)
		}
	}
	if want := []string{"docs", "driver", "evaluation", "groundwork", "lean", "light", "research", "solid", "speed", "wide"}; !slices.Equal(names, want) {
		t.Errorf("profile names = %v, want %v", names, want)
	}
	if want := map[string]any{"tapestry": "solid", "motif": "solid", "arras": "solid", "darn": "light", "raddle": "light"}; !reflect.DeepEqual(result["defaults"], want) {
		t.Errorf("defaults = %v, want %v", result["defaults"], want)
	}

	boardDir := fabriclayout.BoardDir(filepath.Dir(f.cwd))
	if err := os.WriteFile(configengine.ConfigFile(boardDir, "profiles"), []byte("# none\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	result = runJSON(t, 0, "profiles")
	if list, isList := result["profiles"].([]any); !isList || len(list) != 0 {
		t.Errorf("profiles = %v, want []", result["profiles"])
	}
}

// stepRunSettings pins run_settings and profile on the upsert verbs.
// A valid setting or known profile is stored, and each refusal names the module, the key or the profile.
// A task session's change is refused, while an identical re-write passes.
// A beam's orch changes the entries of its own beam and no other, and its refusal names its beam's parent orch.
// A run of a hub owning this hub as a sandbox sets a profile alone, bar a profile that sets beam.autonomy.
// A change on an entry past Seed-Child returns the notice.
func stepRunSettings(t *testing.T, f *cliFixture) {
	const loomBounces = `{"slug":"rs","title":"RS","kind":"task","labels":["bug"],"run_settings":{"loom":{"review":{"max_bounces":2}}}}`

	t.Run("a valid setting is stored", func(t *testing.T) {
		result := runJSON(t, 0, "upsert", loomBounces)
		task, _ := result["task"].(map[string]any)
		settings, _ := task["run_settings"].(map[string]any)
		loom, _ := settings["loom"].(map[string]any)
		review, _ := loom["review"].(map[string]any)
		if review["max_bounces"] != float64(2) {
			t.Errorf("stored run_settings = %v, want loom.review.max_bounces 2", task["run_settings"])
		}
	})

	refusals := []struct {
		name    string
		payload string
		wantErr []string
	}{
		{name: "a non-object value", payload: `{"slug":"bad","run_settings":3}`, wantErr: []string{"run_settings"}},
		{name: "an unknown module", payload: `{"slug":"bad","run_settings":{"bogus":{"x":1}}}`, wantErr: []string{"bogus"}},
		{name: "a profile that is not a string", payload: `{"slug":"bad","profile":3}`, wantErr: []string{"profile must be a string"}},
		{name: "an unknown profile", payload: `{"slug":"bad","profile":"heavy"}`, wantErr: []string{`"heavy"`, "known: docs, driver, evaluation, groundwork, lean, light, research, solid, speed, wide", "lym config profiles --set heavy="}},
	}
	for _, tt := range refusals {
		t.Run("refuses "+tt.name, func(t *testing.T) {
			result := runJSON(t, 1, "upsert", tt.payload)
			message, _ := result["error"].(string)
			for _, want := range tt.wantErr {
				if !strings.Contains(message, want) {
					t.Errorf("error %q lacks %q", message, want)
				}
			}
		})
	}

	batchAndMerge := []struct {
		name    string
		verb    string
		payload string
	}{
		{name: "upsert-batch", verb: "upsert-batch", payload: `{"tasks":[{"slug":"bad","profile":"heavy"}]}`},
		{name: "merge", verb: "merge", payload: `{"upsert":{"slug":"bad","title":"B","labels":["bug"],"profile":"heavy"}}`},
	}
	for _, tt := range batchAndMerge {
		t.Run(tt.name+" refuses an unknown profile", func(t *testing.T) {
			result := runJSON(t, 1, tt.verb, tt.payload)
			message, _ := result["error"].(string)
			for _, want := range []string{`"heavy"`, "known: docs, driver, evaluation, groundwork, lean, light, research, solid, speed, wide"} {
				if !strings.Contains(message, want) {
					t.Errorf("error %q lacks %q", message, want)
				}
			}
		})
	}

	t.Run("a task session's change is refused and an identical re-write passes", func(t *testing.T) {
		mustUpsert(t, loomBounces)
		t.Setenv(agentname.StrandNameEnv, "ly:task-a:loom")
		runJSON(t, 0, "upsert", loomBounces)
		result := runJSON(t, 1, "upsert", strings.Replace(loomBounces, `"max_bounces":2`, `"max_bounces":3`, 1))
		if message, _ := result["error"].(string); !strings.Contains(message, "ly:task-a:loom") {
			t.Errorf("error %q does not name the session", message)
		}
	})

	t.Run("a beam's orch changes the entries of its own beam only", func(t *testing.T) {
		f.reset(t)
		seedBoardFile(t, f.cwd, `{"version":1,"entries":[`+
			`{"id":0,"slug":"bm","title":"Beam","kind":"project","labels":["bug"],"beam":true},`+
			`{"id":1,"slug":"grp","title":"Group","kind":"project","labels":["bug"],"project":"bm"},`+
			`{"id":2,"slug":"member","title":"Member","kind":"task","labels":["bug"],"project":"bm"},`+
			`{"id":3,"slug":"outside","title":"Outside","kind":"task","labels":["bug"]},`+
			`{"id":4,"slug":"inner","title":"Inner","kind":"project","labels":["bug"],"project":"bm","beam":true}]}`)
		t.Setenv(agentname.StrandNameEnv, "ly:bm:orch")
		runJSON(t, 0, "upsert", `{"slug":"new","title":"New","kind":"task","labels":["bug"],"project":"bm","profile":"docs"}`)
		runJSON(t, 0, "upsert", `{"slug":"deep","title":"Deep","kind":"task","labels":["bug"],"project":"grp","profile":"docs"}`)
		runJSON(t, 0, "upsert", `{"slug":"member","profile":"light"}`)
		if task, _ := runJSON(t, 0, "get", `{"slug":"new"}`)["task"].(map[string]any); task["profile"] != "docs" {
			t.Errorf("stored task = %v, want profile docs", task)
		}
		t.Setenv(agentname.StrandNameEnv, "ly:bm:orch-2")
		runJSON(t, 0, "upsert", `{"slug":"member","profile":"speed"}`)

		const toPrimeOrch = "lym creel post ly:orch --expect-reply"
		refusals := []struct {
			name       string
			strand     string
			payload    string
			wayForward string
		}{
			{name: "an entry moved into the beam", strand: "ly:bm:orch", payload: `{"slug":"outside","project":"bm","profile":"docs"}`, wayForward: toPrimeOrch},
			{name: "a project link that is not a string", strand: "ly:bm:orch", payload: `{"slug":"member","project":5,"profile":"docs"}`, wayForward: toPrimeOrch},
		}
		for _, tt := range refusals {
			t.Run("refuses "+tt.name, func(t *testing.T) {
				t.Setenv(agentname.StrandNameEnv, tt.strand)
				result := runJSON(t, 1, "upsert", tt.payload)
				if message, _ := result["error"].(string); !strings.Contains(message, tt.strand) || !strings.Contains(message, tt.wayForward) {
					t.Errorf("error %q does not name the session and the way forward %q", message, tt.wayForward)
				}
			})
		}
	})

	t.Run("a task session re-sending the stored profile passes", func(t *testing.T) {
		f.reset(t)
		mustUpsert(t, `{"slug":"rs","title":"RS","kind":"task","labels":["bug"],"profile":"light"}`)
		t.Setenv(agentname.StrandNameEnv, "ly:task-a:loom")
		runJSON(t, 0, "upsert", `{"slug":"rs","profile":"light"}`)
	})

	t.Run("a run of a hub owning this hub as a sandbox sets a profile alone, bar one setting beam.autonomy", func(t *testing.T) {
		f.reset(t)
		hub := filepath.Dir(f.cwd)
		profiles := "plain:\n  darn: {}\nsecond:\n  darn: {}\nauto:\n  darn:\n    beam: {autonomy: on}\n"
		if err := os.WriteFile(configengine.ConfigFile(fabriclayout.BoardDir(hub), "profiles"), []byte(profiles), 0o644); err != nil {
			t.Fatal(err)
		}
		const sandboxShortname, ownerShortname = "sbx", "own"
		boltDir := fabriclayout.BoltDir(hub)
		if err := os.MkdirAll(boltDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := fabricengine.WriteShortname(boltDir, sandboxShortname); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := os.Remove(filepath.Join(boltDir, fabriclayout.ShortnameFileName)); err != nil {
				t.Errorf("remove the shortname record: %v", err)
			}
		})
		ownerBolt := fabriclayout.BoltDir(t.TempDir())
		if err := os.MkdirAll(configengine.ConfigDir(ownerBolt), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := fabricengine.WriteShortname(ownerBolt, ownerShortname); err != nil {
			t.Fatal(err)
		}
		stateDir, err := standalonestate.UserStateDir()
		if err != nil {
			t.Fatal(err)
		}
		records, err := hubregistry.Open(stateDir)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range []hubregistry.Entry{
			{HubPath: filepath.Dir(ownerBolt), Shortname: ownerShortname},
			{HubPath: hub, Shortname: sandboxShortname},
		} {
			if err := records.Record(entry); err != nil {
				t.Fatal(err)
			}
		}
		sandboxRun, err := agentname.Format(ownerShortname, "driver-task", "worker")
		if err != nil {
			t.Fatal(err)
		}
		t.Setenv(agentname.StrandNameEnv, sandboxRun)

		const create = `{"slug":"trial","title":"Trial","kind":"task","labels":["bug"],"profile":"plain"}`
		if message, _ := runJSON(t, 1, "upsert", create)["error"].(string); !strings.Contains(message, sandboxRun) || !strings.Contains(message, "no orch of the entry's beam") {
			t.Errorf("profile error before the hub is listed = %q; want it to name the session and %q", message, "no orch of the entry's beam")
		}
		creelYAML := creelconfig.SandboxHubsKey + ": [" + sandboxShortname + "]\n"
		if err := os.WriteFile(configengine.ConfigFile(ownerBolt, creelconfig.Module), []byte(creelYAML), 0o644); err != nil {
			t.Fatal(err)
		}
		runJSON(t, 0, "upsert", create)
		runJSON(t, 0, "upsert", `{"slug":"trial","profile":"second"}`)
		if task, _ := runJSON(t, 0, "get", `{"slug":"trial"}`)["task"].(map[string]any); task["profile"] != "second" {
			t.Errorf("stored task = %v, want profile second", task)
		}
		refusals := []struct {
			name    string
			payload string
			want    string
		}{
			{name: "a profile setting beam.autonomy", payload: `{"slug":"trial","profile":"auto"}`, want: "beam.autonomy"},
			{name: "a profile beside a run_settings change", payload: `{"slug":"trial","profile":"plain","run_settings":{"loom":{"review":{"max_bounces":2}}}}`, want: "no orch of the entry's beam"},
		}
		for _, tt := range refusals {
			if message, _ := runJSON(t, 1, "upsert", tt.payload)["error"].(string); !strings.Contains(message, sandboxRun) || !strings.Contains(message, tt.want) {
				t.Errorf("%s: error %q; want it to name the session and %q", tt.name, message, tt.want)
			}
		}
	})

	t.Run("a known profile is stored and an empty one clears it", func(t *testing.T) {
		f.reset(t)
		result := runJSON(t, 0, "upsert", `{"slug":"rs","title":"RS","kind":"task","labels":["bug"],"profile":"light"}`)
		if task, _ := result["task"].(map[string]any); task["profile"] != "light" {
			t.Errorf("stored task = %v, want profile light", task)
		}
		result = runJSON(t, 0, "upsert", `{"slug":"rs","profile":""}`)
		if task, _ := result["task"].(map[string]any); task["profile"] != nil {
			t.Errorf("stored task = %v, want no profile", task)
		}
	})

	notices := []struct {
		name       string
		status     string
		wantNotice bool
	}{
		{name: "past Seed-Child", status: "running · Discussion-Write", wantNotice: true},
		{name: "at Seed-Child", status: "running · Seed-Child"},
	}
	for _, tt := range notices {
		t.Run("a change "+tt.name+" returns the notice accordingly", func(t *testing.T) {
			f.reset(t)
			mustUpsert(t, loomBounces)
			runJSON(t, 0, "set-status", `{"slug":"rs","status":"`+tt.status+`"}`)
			result := runJSON(t, 0, "upsert", `{"slug":"rs","run_settings":{"loom":{"review":{"max_bounces":4}}}}`)
			notice, hasNotice := result["notice"].(string)
			if hasNotice != tt.wantNotice || (tt.wantNotice && !strings.Contains(notice, "--layer local")) {
				t.Errorf("notice = %q (present %v), want present %v naming --layer local", notice, hasNotice, tt.wantNotice)
			}
		})
	}

	t.Run("a profile change past Seed-Child returns the notice", func(t *testing.T) {
		f.reset(t)
		mustUpsert(t, `{"slug":"rs","title":"RS","kind":"task","labels":["bug"],"profile":"light"}`)
		runJSON(t, 0, "set-status", `{"slug":"rs","status":"running · Discussion-Write"}`)
		result := runJSON(t, 0, "upsert", `{"slug":"rs","profile":"solid"}`)
		if notice, _ := result["notice"].(string); !strings.Contains(notice, "--layer local") {
			t.Errorf("notice = %q, want it to name --layer local", notice)
		}
		result = runJSON(t, 0, "upsert", `{"slug":"rs","profile":"solid"}`)
		if notice, has := result["notice"]; has {
			t.Errorf("unchanged profile returned notice %v, want none", notice)
		}
	})
}
