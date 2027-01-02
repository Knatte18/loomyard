// tentdoor_test.go pins which calls leave a tent, with what input, and which of them the outside admits for whom.

package tentdoor_test

import (
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/tentconfig"
	"github.com/Knatte18/loomyard/internal/tentdoor"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

func TestJudgeAdmitsAnAgentsOwnWorkAlone(t *testing.T) {
	tiergate.Require(t, 0)
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no tents, so no config turns the gate switch on")
	}
	t.Parallel()

	hub, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	own, records, other := filepath.Join(hub, "mine"), filepath.Join(hub, "mine-records"), filepath.Join(hub, "theirs")
	for _, dir := range []string{filepath.Join(own, "internal"), records, other} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for link, target := range map[string]string{"_lym": records, "out": other, "gone": filepath.Join(other, "later")} {
		if err := os.Symlink(target, filepath.Join(own, link)); err != nil {
			t.Fatal(err)
		}
	}
	boardDir := filepath.Join(hub, "board")
	boardkit.WriteBoard(t, boardDir,
		`{"id":1,"handle":"T1","slug":"mine","title":"Mine","kind":"task","labels":[],"issues":[]}`,
		`{"id":7,"handle":"T7","slug":"theirs","title":"Theirs","kind":"task","labels":[],"issues":[]}`,
		`{"id":8,"handle":"N8","slug":"a-note","title":"A note","kind":"note","labels":[],"issues":[]}`)
	board := boardengine.New(boardengine.Config{Path: boardDir, Readme: "README.md", DesignPrefix: "design-", SkipGit: true})
	// A hub with no file of its own loads the template, which runs gates outside tents.
	gatesIn, gatesOut := configengine.Dirs{Board: t.TempDir()}, configengine.Dirs{Board: t.TempDir()}
	if err := os.MkdirAll(configengine.ConfigDir(gatesIn.Board), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := configengine.Set(gatesIn, tentconfig.ConfigSpec(), configengine.LayerDefault, []yamlengine.KV{{Key: tentconfig.GatesKey, Value: "true"}}); err != nil {
		t.Fatal(err)
	}

	const (
		darn     = "ly:mine:darn"
		arbiter  = "ly:mine:arbiter"
		reviewer = "ly:mine:plan-burler-review"
		triage   = "ly:triage"
		orch     = "ly:orch"
	)
	tests := []struct {
		name string
		// caller is the agent, darn when empty, and dir the folder of the call, its worktree when empty.
		caller, dir string
		words       []string
		// gatesOutside turns the hub's gate switch off.
		gatesOutside bool
		// want are the words to run, nil for a refusal that holds wantRefusal.
		want        []string
		wantRefusal string
	}{
		{name: "AGateInItsOneForm", words: []string{"-v", "gate", "test", "--tier", "3", "./internal/...", "-C.", "--", "-run", "^TestX$"},
			want: []string{"gate", "test", "--verbose=+1", "--tier=3", "--dir=.", "./internal/...", "--", "-run", "^TestX$"}},
		{name: "RootFlagsBetweenTheWords", words: []string{"gate", "--verbose=2", "test"}, want: []string{"gate", "test", "--verbose=2"}},
		{name: "AnEmptyFileName", words: []string{"board", "upsert", `{"slug":"new"}`, "--body-file="}, want: []string{"board", "upsert", "--body-file=", `{"slug":"new"}`}},
		{name: "ATargetByItsImportPath", words: []string{"gate", "test", "example.com/shop/internal"}, want: []string{"gate", "test", "example.com/shop/internal"}},
		{name: "ACallFromTheRecords", dir: records, words: []string{"loom", "output-paths"}, want: []string{"loom", "output-paths"}},
		{name: "ACallFromAnotherWorktree", dir: other, words: []string{"loom", "output-paths"}, wantRefusal: "outside your own worktree"},
		{name: "AGateInAnotherWorktree", words: []string{"gate", "test", "-C", other, "./..."}, wantRefusal: "outside your own worktree"},
		{name: "AGateThroughALink", words: []string{"gate", "test", "--dir=out"}, wantRefusal: "outside your own worktree"},
		{name: "ATargetThatStartsInTheFolderOfTheGate", words: []string{"gate", "test", "-C", "internal", "../../theirs"}, wantRefusal: "outside your own worktree"},
		{name: "AFolderGivenTwice", words: []string{"gate", "test", "-C", "internal", "-C", ".."}, wantRefusal: "outside your own worktree"},
		{name: "ATargetBehindALinkThatLeadsNowhereYet", words: []string{"gate", "test", "./gone"}, wantRefusal: "leads nowhere"},
		{name: "ATargetThatClimbsOutOfALink", words: []string{"gate", "test", "./_lym/../../theirs"}, wantRefusal: "holds a .."},
		{name: "AFurtherTargetAfterTheDashes", words: []string{"gate", "test", ".", "--", "../theirs", "-v"}, wantRefusal: "outside your own worktree"},
		{name: "ARevisionThatReadsAsAFlag", words: []string{"gate", "test", "--base=--output=x"}, wantRefusal: "opens with a dash"},
		{name: "AGateWhileGatesRunOutsideTents", words: []string{"gate", "test"}, gatesOutside: true, wantRefusal: "tent.gates"},

		{name: "ANewNote", words: []string{"board", "upsert", `{"slug":"new"}`, "--body-file", "-"}, want: []string{"board", "upsert", "--body-file=-", `{"slug":"new"}`}},
		{name: "ANoteAndItsOwnTask", words: []string{"board", "upsert-batch", `{"tasks":[{"slug":"a-note"},{"slug":"mine"}]}`},
			want: []string{"board", "upsert-batch", `{"tasks":[{"slug":"a-note"},{"slug":"mine"}]}`}},
		{name: "AnotherTaskInABatch", words: []string{"board", "upsert-batch", `{"tasks":[{"slug":"a-note"},{"slug":"theirs"}]}`}, wantRefusal: `"theirs"`},
		{name: "AnotherTaskByItsHandle", words: []string{"board", "set-status", `{"handle":"T7","status":"done"}`}, wantRefusal: `"theirs"`},
		{name: "AnotherTaskByItsID", words: []string{"board", "set-status", `{"id":7,"status":"done"}`}, wantRefusal: `"theirs"`},
		{name: "AnotherTaskBesideADecoyKey", words: []string{"board", "upsert", `{"slug":"theirs","SLUG":"a-note"}`}, wantRefusal: `"theirs"`},
		{name: "AKeeperOfTheBoard", caller: triage, words: []string{"board", "set-status", `{"slug":"theirs","status":null}`},
			want: []string{"board", "set-status", `{"slug":"theirs","status":null}`}},
		{name: "AFileToRead", words: []string{"board", "upsert", `{"slug":"new"}`, "--body-file", "/etc/passwd"}, wantRefusal: "/etc/passwd"},
		{name: "AFileOfAnOrchAlone", words: []string{"board", "upsert", `{"slug":"mine"}`, "--record-file=-"}, wantRefusal: "--record-file"},
		{name: "ATaskByAHelperThatKeepsNoBoard", caller: "ly:friction", words: []string{"board", "upsert", `{"slug":"mine"}`}, wantRefusal: `"mine"`},

		{name: "TheCallersOwnTask", caller: arbiter, words: []string{"loom", "circling", "accept", "mine"}, want: []string{"loom", "circling", "accept", "mine"}},
		{name: "AnotherTasksRun", caller: arbiter, words: []string{"loom", "circling", "accept", "theirs"}, wantRefusal: "not your own task"},
		{name: "ACommandOfAnotherRole", words: []string{"loom", "circling", "accept", "mine"}, wantRefusal: "the role darn"},
		{name: "AGateOfAHelperThatBuildsNothing", caller: triage, words: []string{"gate", "test"}, wantRefusal: "the role triage"},
		{name: "AGateOfAHelperThatWritesCode", caller: "ly:agent", words: []string{"gate", "test"}, want: []string{"gate", "test"}},
		{name: "AnOrchsCommand", words: []string{"beam", "land", "mine"}, wantRefusal: "the role darn"},
		{name: "ACardByThePlanner", caller: "ly:mine:plan", words: []string{"loom", "insert-card", "3", "add-retry", "--intent", "- retry once"},
			want: []string{"loom", "insert-card", "--intent=- retry once", "3", "add-retry"}},
		{name: "ACardByTheFixerOfAPlanReview", caller: "ly:mine:plan-burler-fix", words: []string{"loom", "remove-card", "4"}, want: []string{"loom", "remove-card", "4"}},
		{name: "ACardByAReviewer", caller: reviewer, words: []string{"loom", "remove-card", "4"}, wantRefusal: "the role plan-burler-review"},
		{name: "AWaitForTheParent", caller: reviewer, words: []string{"loom", "parent-review", "await"}, want: []string{"loom", "parent-review", "await"}},
		{name: "AWaitForForks", caller: reviewer, words: []string{"shuttle", "await-forks", "--cap", "30s"}, want: []string{"shuttle", "await-forks", "--cap=30s"}},
		{name: "ARoundOfARewrite", caller: "ly:mine:sampler", words: []string{"rewrite", "divide", "short", "--include", "internal", "--include", "cmd"},
			want: []string{"rewrite", "divide", "--include=internal", "--include=cmd", "short"}},
		{name: "ARoundByAnotherRole", words: []string{"rewrite", "divide", "short"}, wantRefusal: "the role darn"},
		{name: "AReportThatReadsTheRecordsOrigin", caller: "ly:mine:raddle", words: []string{"report", "cost", "--since", "8h"}, want: []string{"report", "cost", "--since=8h"}},
		{name: "AProposedSplit", caller: "ly:mine:raddle", words: []string{"loom", "raddle-propose"}, want: []string{"loom", "raddle-propose"}},

		{name: "AnOrchOnAnyRunOfItsHub", caller: orch, words: []string{"loom", "circling", "accept", "theirs"}, want: []string{"loom", "circling", "accept", "theirs"}},
		{name: "AnOrchsGateInAnyWorktree", caller: orch, words: []string{"gate", "test", "-C", other}, want: []string{"gate", "test", "--dir=" + other}},
		{name: "AnOrchsGateOutsideItsHub", caller: orch, words: []string{"gate", "test", "-C", "../.."}, wantRefusal: "outside your hub"},
		{name: "AnOrchOnAnyEntry", caller: orch, words: []string{"board", "upsert", `{"slug":"theirs"}`, "--record-file=-"},
			want: []string{"board", "upsert", "--record-file=-", `{"slug":"theirs"}`}},
		{name: "AFileAnOrchNames", caller: orch, words: []string{"orch", "rules", "--from", "/etc/passwd"}, wantRefusal: "/etc/passwd"},
		{name: "AFlagOfTheOperatorAlone", caller: orch, words: []string{"adopt", "--take-hold", "root"}, wantRefusal: "ask the operator"},
		{name: "AnOrchsConfigWrite", caller: orch, words: []string{"config", "landing", "--set", "deploy=x"}, wantRefusal: "ask the operator"},
		{name: "AnOrchsPush", caller: orch, words: []string{"fabric", "git-push", "--", "origin", "main"}, wantRefusal: "ask the operator"},
		{name: "ACommandOffTheList", words: []string{"fabric", "push"}, wantRefusal: "not one of the commands"},
		{name: "TheDoormanItself", words: []string{"tent", "doorman", "loom", "output-paths"}, wantRefusal: "not one of the commands"},
		{name: "AFlagOffTheList", words: []string{"loom", "output-paths", "--json"}, wantRefusal: "unknown flag"},
		{name: "AnArgumentTooMany", words: []string{"loom", "output-paths", "more"}, wantRefusal: "one too many"},
		{name: "NoWords", wantRefusal: "not one of the commands"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if tt.caller == "" {
				tt.caller = darn
			}
			if tt.dir == "" {
				tt.dir = own
			}
			name, err := agentname.Parse(tt.caller)
			if err != nil {
				t.Fatal(err)
			}
			dirs := gatesIn
			if tt.gatesOutside {
				dirs = gatesOut
			}
			roots := []string{own, records}
			if tt.caller == orch {
				roots = []string{hub}
			}
			got, err := tentdoor.Judge(tentdoor.Caller{Name: name, Roots: roots, Dir: tt.dir}, tt.words, tentdoor.Facts{
				GatesInTents: func() (bool, error) {
					switches, err := tentconfig.LoadConfig(dirs)
					return switches.Gates, err
				},
				BoardEntry: board.GetTask,
			})
			if tt.want == nil {
				if err == nil || !strings.Contains(err.Error(), tt.wantRefusal) || !strings.Contains(err.Error(), "way forward: ") {
					t.Fatalf("Judge(%q) = %q, %v; want a refusal that holds %q and a way forward", tt.words, got, err, tt.wantRefusal)
				}
				return
			}
			if err != nil || !slices.Equal(got, tt.want) {
				t.Errorf("Judge(%q) = %q, %v; want %q, nil", tt.words, got, err, tt.want)
			}
		})
	}
}

func TestLeavingTurnsWhatACallReadsIntoItsInput(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	body := filepath.Join(t.TempDir(), "body.md")
	if err := os.WriteFile(body, []byte("the file"), 0o644); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name  string
		words []string
		// want are the words that go out, nil for a call that stays in the tent or is refused.
		want        []string
		wantInput   string
		wantRefused bool
	}{
		{name: "AFile", words: []string{"board", "upsert", "{}", "--body-file", body}, want: []string{"board", "upsert", "--body-file=-", "{}"}, wantInput: "the file"},
		{name: "TheInputAsTheFile", words: []string{"board", "upsert", "{}", "--body-file=-"}, want: []string{"board", "upsert", "--body-file=-", "{}"}, wantInput: "typed"},
		{name: "AnEmptyFileName", words: []string{"board", "upsert", "{}", "--body-file", ""}, want: []string{"board", "upsert", "--body-file=", "{}"}},
		{name: "ADashAsThePayload", words: []string{"board", "upsert", "-", "--body-file=-"}, want: []string{"board", "upsert", "--body-file=-", "-"}, wantInput: "typed"},
		{name: "AHook", words: []string{"shuttle", "hook-web", "claude"}, want: []string{"shuttle", "hook-web", "claude"}, wantInput: "typed"},
		{name: "ACallThatReadsNothing", words: []string{"gate", "test"}, want: []string{"gate", "test"}},
		{name: "ACallThatReadsWithAFlag", words: []string{"loom", "validate-plan", "--overlay"}, want: []string{"loom", "validate-plan", "--overlay=true"}, wantInput: "typed"},
		{name: "ASwitchByItsNumber", words: []string{"loom", "validate-plan", "--overlay=1"}, want: []string{"loom", "validate-plan", "--overlay=1"}, wantInput: "typed"},
		{name: "AFileThatIsNotThere", words: []string{"board", "upsert", "{}", "--body-file", body + ".gone"}, wantRefused: true},
		{name: "AFlagNoTentMayGive", words: []string{"selfreport", "create", "A bug", "--attach", body}, wantRefused: true},
		{name: "TwoFiles", words: []string{"board", "upsert", "{}", "--record-file", body, "--body-file", body}, wantRefused: true},
		{name: "ASwitchNoTentMayGiveWithNoValue", words: []string{"adopt", "--take-hold"}, wantRefused: true},
		{name: "ARead", words: []string{"board", "list"}},
		{name: "Help", words: []string{"gate", "test", "--help"}},
		{name: "AMistypedFlag", words: []string{"gate", "test", "--teir=1"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			typed := filepath.Join(t.TempDir(), "typed")
			if err := os.WriteFile(typed, []byte("typed"), 0o644); err != nil {
				t.Fatal(err)
			}
			input, err := os.Open(typed)
			if err != nil {
				t.Fatal(err)
			}
			defer input.Close()

			out, leaves, err := tentdoor.Leaving(tt.words, input)

			if leaves != (tt.want != nil || tt.wantRefused) || (err != nil) != tt.wantRefused || !slices.Equal(out.Words, tt.want) {
				t.Fatalf("Leaving(%q) = %q, %v, %v; want %q, refused %v", tt.words, out.Words, leaves, err, tt.want, tt.wantRefused)
			}
			if tt.want == nil {
				return
			}
			defer out.Input.Close()
			if read, err := io.ReadAll(out.Input); err != nil || string(read) != tt.wantInput {
				t.Errorf("the input of %q = %q, %v; want %q", tt.words, read, err, tt.wantInput)
			}
		})
	}
}
