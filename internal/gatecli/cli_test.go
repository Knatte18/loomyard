// cli_test.go covers the parts of `lym gate test` that spawn nothing: the refusals that precede any slot.

package gatecli

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestCallRefusals(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const wantRefusal = "gate test: a run agent's call of tier2, the tmux tier, names no package or holds a wildcard, so it would start every tmux test of its scope, and a run agent's call of this form is refused on this machine and the farm alike; way forward: run one test with lym gate test --tier 2 <the package that holds the test> -- <a filter selecting one test>, and when a whole run of the tier is needed, ask your parent for it"
	languages := langtable.Shipped()
	goHubWith := func(tier string, tmux bool) gateslot.Config {
		return gateslot.Config{
			Scoper: "go", Languages: languages,
			Tiers: map[string]gateslot.Tier{tier: {Command: "go test {test_targets} {args}", Tmux: tmux}},
			Gates: map[string]gateslot.GateKey{
				"weave":      {Tiers: []int{0, 2}, Scope: "all"},
				"darn-write": {Tiers: []int{0, 1}, Scope: gateslot.ScopeOwn},
				"upkeep":     {Tiers: []int{2}, Scope: gateslot.ScopeMarked},
			},
		}
	}
	goHub := goHubWith("tier2", true)

	tier3Hub := func(command, counter string, unbilled bool) gateslot.Config {
		return gateslot.Config{Scoper: "none", Languages: languages, Tiers: map[string]gateslot.Tier{"tier3": {Command: command, Counter: counter, Unbilled: unbilled}}}
	}
	slowHub := tier3Hub("dotnet test All.sln {filter} {args}", "vstest", true)
	slowGoHub := tier3Hub("go test {targets} {args}", "go-json", true)
	slowPytestHub := tier3Hub("pytest {targets} {args}", "pytest", true)
	slowVitestHub := tier3Hub("vitest run {targets} {args}", "vitest", true)
	slowNextestHub := tier3Hub("cargo nextest run {targets} {args}", "nextest", true)
	wantOneTest := func(form string) string {
		return "gate test: a run agent's call of tier3 names no single test in full, and a run agent runs one test there at a time; way forward: run the one test with lym gate test --tier 3 " + form + ", and when a wider run of the tier is needed, ask your parent for it"
	}
	wantOneVSTest := wantOneTest("--all -- --filter 'FullyQualifiedName=<Namespace.Class.Method>'")
	// The runners that read a bare word as a test name also say how to write another option's value.
	wantOneWordTest := func(form string) string {
		return strings.Replace(wantOneTest(form), form, form+", writing any other option's value in the option's own word, such as `--run-ignored=all`", 1)
	}
	wantOneNextest := wantOneWordTest("--all -- -E 'binary_id(=<binary>) & test(=<module::path::test>)'")
	tier3Call := func(targets []string, args ...string) testRequest {
		return testRequest{runAgent: true, tiers: []int{3}, targets: targets, args: args}
	}

	missingDir := filepath.Join(t.TempDir(), "absent")

	tests := []struct {
		name    string
		cfg     gateslot.Config
		request testRequest
		words   []string
		args    []string
		// want is the refusal of a request, or the substring of a command's refusal.
		want string
		// yes is what a words row answers.
		yes bool
	}{
		{name: "tier_flag_with_no_target_and_no_filter", cfg: goHub, request: testRequest{runAgent: true, tiers: []int{2}}, want: wantRefusal},
		{name: "tier_flag_among_others", cfg: goHub, request: testRequest{runAgent: true, tiers: []int{0, 2}}, want: wantRefusal},
		{name: "upto_reaching_the_tier", cfg: goHub, request: testRequest{runAgent: true, upto: 3, uptoGiven: true}, want: wantRefusal},
		{name: "all_scope_of_the_tier", cfg: goHub, request: testRequest{runAgent: true, tiers: []int{2}, all: true}, want: wantRefusal},
		{name: "all_scope_of_the_tier_on_the_farm", cfg: goHub, request: testRequest{runAgent: true, tiers: []int{2}, all: true, host: beamsetting.GateHostFarm}, want: wantRefusal},
		{name: "package_target", cfg: goHub, request: testRequest{runAgent: true, tiers: []int{2}, targets: []string{"./internal/reedengine"}}},
		{name: "wildcard_target", cfg: goHub, request: testRequest{runAgent: true, tiers: []int{2}, targets: []string{"./..."}}, want: wantRefusal},
		{name: "every_package_by_the_word_all", cfg: goHub, request: testRequest{runAgent: true, tiers: []int{2}, targets: []string{"all"}}, want: wantRefusal},
		{name: "wildcard_beside_a_package", cfg: goHub, request: testRequest{runAgent: true, tiers: []int{2}, targets: []string{"./...", "./internal/reedengine"}}, want: wantRefusal},
		{name: "every_package_by_the_word_work", cfg: goHub, request: testRequest{runAgent: true, tiers: []int{2}, targets: []string{"work"}}, want: wantRefusal},
		{name: "wildcard_opening_the_words_after_dashes", cfg: goHub, request: testRequest{runAgent: true, tiers: []int{2}, targets: []string{"./internal/reedengine"}, args: []string{"./..."}}, want: wantRefusal},
		{name: "gate_key_listing_the_tier_with_a_wildcard", cfg: goHub, request: testRequest{runAgent: true, gate: "weave", targets: []string{"./..."}}, want: wantRefusal},
		{name: "gate_key_listing_the_tier_with_a_package", cfg: goHub, request: testRequest{runAgent: true, gate: "weave", targets: []string{"./internal/reedengine"}}},
		{name: "gate_key_listing_the_tier_over_its_own_scope", cfg: goHub, request: testRequest{runAgent: true, gate: "weave"}},
		{name: "gate_key_without_the_tier_with_a_wildcard", cfg: goHub, request: testRequest{runAgent: true, gate: "darn-write", targets: []string{"./..."}}},
		{name: "gate_key_of_marked_tests_with_a_wildcard", cfg: goHub, request: testRequest{runAgent: true, gate: "upkeep", targets: []string{"./..."}}},
		{name: "filter_after_dashes_alone", cfg: goHub, request: testRequest{runAgent: true, tiers: []int{2}, args: []string{"-run", "TestAttach"}}, want: wantRefusal},
		{name: "package_and_filter", cfg: goHub, request: testRequest{runAgent: true, tiers: []int{2}, targets: []string{"./internal/reedengine"}, args: []string{"-run", "TestAttach"}}},
		{name: "operator_call", cfg: goHub, request: testRequest{tiers: []int{2}}},
		{name: "whole_run_of_an_orch", cfg: goHub, request: testRequest{runAgent: true, orch: true, upto: 2, uptoGiven: true, all: true}},
		{name: "tier_below_the_tmux_tier", cfg: goHub, request: testRequest{runAgent: true, tiers: []int{1}}},
		{name: "upto_below_the_tmux_tier", cfg: goHub, request: testRequest{runAgent: true, upto: 1, uptoGiven: true}},
		{name: "default_tier", cfg: goHub, request: testRequest{runAgent: true}},
		{name: "go_tier2_of_a_hub_that_names_no_tmux_tier", cfg: goHubWith("tier2", false), request: testRequest{runAgent: true, tiers: []int{2}}},
		{name: "tmux_tier_of_another_number", cfg: goHubWith("tier4", true), request: testRequest{runAgent: true, tiers: []int{4}}, want: strings.ReplaceAll(wantRefusal, "2", "4")},

		{name: "unbilled_tier3_one_full_name", cfg: slowHub, request: tier3Call(nil, "--filter", "FullyQualifiedName=Rig.Scores.Holds")},
		{name: "unbilled_tier3_one_full_name_with_escaped_arguments", cfg: slowHub, request: tier3Call(nil, `--filter=FullyQualifiedName=Rig.Scores.Holds\(1\)`, "--logger", "console;verbosity=detailed")},
		{name: "unbilled_tier3_no_test", cfg: slowHub, request: tier3Call(nil), want: wantOneVSTest},
		{name: "unbilled_tier3_two_names", cfg: slowHub, request: tier3Call(nil, "--filter", "FullyQualifiedName=Rig.Scores.Holds|FullyQualifiedName=Rig.Scores.Drops"), want: wantOneVSTest},
		{name: "unbilled_tier3_name_part", cfg: slowHub, request: tier3Call(nil, "--filter", "FullyQualifiedName~Rig.Scores"), want: wantOneVSTest},
		{name: "unbilled_tier3_reached_by_upto", cfg: slowHub, request: testRequest{runAgent: true, upto: 3, uptoGiven: true}, want: wantOneVSTest},
		{name: "unbilled_tier3_whole_run_of_an_orch", cfg: slowHub, request: testRequest{runAgent: true, orch: true, tiers: []int{3}}},
		{name: "billed_tier3_no_test", cfg: tier3Hub("dotnet test All.sln {filter} {args}", "vstest", false), request: tier3Call(nil)},
		{name: "unbilled_go_tier3_one_anchored_name", cfg: slowGoHub, request: tier3Call([]string{"./rig"}, "-run", "^TestHolds$/^deep$")},
		{name: "unbilled_go_tier3_open_pattern", cfg: slowGoHub, request: tier3Call([]string{"./rig"}, "-run", "TestHolds"), want: wantOneTest("<the package that holds the test> -- -run '^<TestName>$'")},
		{name: "unbilled_go_tier3_no_package", cfg: slowGoHub, request: tier3Call(nil, "-run", "^TestHolds$"), want: wantOneTest("<the package that holds the test> -- -run '^<TestName>$'")},
		{name: "unbilled_go_tier3_package_after_dashes", cfg: slowGoHub, request: tier3Call([]string{"./rig"}, "./...", "-run", "^TestHolds$"), want: wantOneTest("<the package that holds the test> -- -run '^<TestName>$'")},
		{name: "unbilled_pytest_tier3_one_node", cfg: slowPytestHub, request: tier3Call([]string{"tests/test_rig.py::TestScores::test_holds[1-2]"})},
		{name: "unbilled_pytest_tier3_one_node_with_other_letters", cfg: slowPytestHub, request: tier3Call([]string{"tests/test_rig.py::TestMåling::test_prüfe[a b]"})},
		{name: "unbilled_pytest_tier3_two_nodes_in_one_word", cfg: slowPytestHub, request: tier3Call([]string{"tests/test_rig.py::test_holds tests/test_rig.py::test_drops"}), want: wantOneWordTest("'<test file>.py::<test_name>'")},
		{name: "unbilled_pytest_tier3_class_node", cfg: slowPytestHub, request: tier3Call([]string{"tests/test_rig.py::TestScores"}), want: wantOneWordTest("'<test file>.py::<test_name>'")},
		{name: "unbilled_vitest_tier3_one_name", cfg: slowVitestHub, request: tier3Call([]string{"src/rig.test.ts"}, "-t", "^scores holds$")},
		{name: "unbilled_vitest_tier3_whole_file", cfg: slowVitestHub, request: tier3Call([]string{"src/rig.test.ts"}), want: wantOneWordTest("<its test file> -- -t '^<full test name>$'")},
		{name: "unbilled_nextest_tier3_one_name", cfg: slowNextestHub, request: tier3Call(nil, "-E", "binary_id(=rig::it) & test(=scores::r#type::prüfe)")},
		{name: "unbilled_nextest_tier3_name_that_test_binaries_of_a_crate_may_share", cfg: slowNextestHub, request: tier3Call(nil, "-E", "package(=rig) & test(=scores::holds)"), want: wantOneNextest},
		{name: "unbilled_nextest_tier3_union_of_two_names", cfg: slowNextestHub, request: tier3Call(nil, "-E", "binary_id(=rig) & test(=scores::holds) | test(=scores::drops)"), want: wantOneNextest},
		{name: "unbilled_nextest_tier3_name_part", cfg: slowNextestHub, request: tier3Call(nil, "-E", "test(holds)"), want: wantOneNextest},
		{name: "unbilled_nextest_tier3_second_filterset_attached", cfg: slowNextestHub, request: tier3Call(nil, "-E", "binary_id(=rig) & test(=scores::holds)", "-Etest(drops)"), want: wantOneNextest},

		{name: "quoted_full_name_of_an_unbilled_tier3", cfg: slowHub, words: []string{"--tier", "3", "--", "--filter", "'FullyQualifiedName=Rig.Scores.Holds'"}},
		{name: "unbilled_tier3_with_no_filter", cfg: slowHub, words: []string{"--tier", "3"}, yes: true},
		{name: "host_value_is_no_target", words: []string{"--tier", "2", "--host", "farm", "./..."}, yes: true},
		{name: "word_after_dashes_is_no_target", words: []string{"--tier", "2", "--", "./internal/reedengine"}, yes: true},
		{name: "tier_list_reaching_the_tier", words: []string{"--tier", "0,2"}, yes: true},
		{name: "tier_name_reaching_the_tier", words: []string{"--tier", "tier2"}, yes: true},
		{name: "upto_in_equals_form", words: []string{"--upto=3"}, yes: true},
		{name: "package_target_beside_equals_form", words: []string{"--tier=2", "./internal/reedengine"}},
		{name: "gate_key_and_wildcard_as_words", words: []string{"--gate", `"weave"`, "./..."}, yes: true},
		{name: "tier_word_that_is_no_number", words: []string{"--tier", "N"}},

		{name: "--tags names --tier", args: []string{"test", "--tags", "integration", "./pkg"}, want: "--tier"},
		{name: "-C with --all names explicit targets", args: []string{"test", "-C", "sub", "--all"}, want: "explicit targets"},
		{name: "-C with a computed scope names explicit targets", args: []string{"test", "-C", "sub"}, want: "explicit targets"},
		{name: "-C with --card names explicit targets", args: []string{"test", "-C", "sub", "--card", "1"}, want: "explicit targets"},
		{name: "--all with explicit targets is two scope forms", args: []string{"test", "--all", "./pkg"}, want: "one scope form"},
		{name: "--all with --base is two scope forms", args: []string{"test", "--all", "--base", "main"}, want: "one scope form"},
		{name: "--gate with --tier names --tier", args: []string{"test", "--gate", "card", "--tier", "1"}, want: "drop --tier"},
		{name: "--gate with --upto names --upto", args: []string{"test", "--gate", "card", "--upto", "1"}, want: "drop --upto"},
		{name: "--gate with --all names --all", args: []string{"test", "--gate", "card", "--all"}, want: "drop --all"},
		{name: "--gate with --base names --base", args: []string{"test", "--gate", "card", "--base", "main"}, want: "drop --base"},
		{name: "a word that is no tier for --tier names both forms", args: []string{"test", "--tier", "three", "./pkg"}, want: `--tier takes a tier number or a tier's name, and "three" is neither; way forward: pass one of them, as in --tier 0 or --tier tier0`},
		{name: "a negative --upto names no tier", args: []string{"test", "--upto", "-1"}, want: "--upto -1 names no tier"},
		{name: "--main-packages without --card names --card", args: []string{"test", "--main-packages"}, want: "--card <id>"},
		{name: "-C directory does not exist", args: []string{"test", "-C", missingDir, "./pkg"}, want: "does not exist"},
		{name: "a negative --copies names no count", args: []string{"test", "--copies=-1"}, want: "--copies -1 names no count"},
		{name: "--copies without --gate names --gate", args: []string{"test", "--copies", "2", "./pkg"}, want: "name the gate key with --gate"},
		{name: "--copies without targets names the targets", args: []string{"test", "--copies", "2", "--gate", "live"}, want: "name the packages to run as targets"},
		{name: "--diff without --gate names a key of scope all", args: []string{"test", "--diff"}, want: "name a key of scope all with --gate"},
		{name: "--tier0-base without --gate names a key of scope all", args: []string{"test", "--tier0-base", "main"}, want: "name a key of scope all with --gate"},
		{name: "--tier0-base beside --diff keeps one", args: []string{"test", "--gate", "finalize", "--diff", "--tier0-base", "main"}, want: "keep one of --diff and --tier0-base"},
		{name: "--guards-only without --gate names --gate", args: []string{"test", "--guards-only"}, want: "name the key with --gate"},
		{name: "--guards-only with explicit targets is two scope forms", args: []string{"test", "--gate", "finalize", "--guards-only", "./pkg"}, want: "one scope form"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			switch {
			case tt.words != nil:
				cfg := tt.cfg
				if len(cfg.Tiers) == 0 {
					cfg = goHub
				}
				if got := RefusesRunAgentCall(cfg, tt.words); got != tt.yes {
					t.Errorf("RefusesRunAgentCall(%q) = %t; want %t", tt.words, got, tt.yes)
				}
			case tt.args != nil:
				var out bytes.Buffer
				code := clihelp.ExecuteIn(Command(), t.TempDir(), &out, tt.args)
				var envelope struct {
					OK    bool   `json:"ok"`
					Error string `json:"error"`
				}
				if err := json.Unmarshal(out.Bytes(), &envelope); err != nil {
					t.Fatalf("output %q is not a JSON envelope: %v", out.String(), err)
				}
				if code != 1 || envelope.OK || !strings.Contains(envelope.Error, tt.want) || !strings.Contains(envelope.Error, "way forward") {
					t.Errorf("ExecuteIn(%v) = %d, %+v; want exit 1, ok false and an error holding %q and a way forward", tt.args, code, envelope, tt.want)
				}
			default:
				if got := runAgentRefusal(tt.cfg, tt.request); got != tt.want {
					t.Errorf("runAgentRefusal() = %q; want %q", got, tt.want)
				}
			}
		})
	}
}
