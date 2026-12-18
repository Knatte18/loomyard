// cli_test.go covers the parts of `lym gate test` that spawn nothing: the refusals that precede any slot.

package gatecli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestTmuxTierRefusal pins one refusal.
// Under the go scoper, a run agent's call that lists the tmux tier and names no package target is refused.
// A filter alone and a wildcard target name no package.
// A call that asks for the farm is refused alike.
// The refusal names the single-test form as its way forward, and the parent for a whole run.
// An operator's call, a call naming a package, and a call of another tier pass.
// So does a call of a tier whose command takes no targets, and any call under another scoper.
func TestTmuxTierRefusal(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const wantRefusal = "gate test: a run agent's call of tier2, the tmux tier, names no package, so it would start every tmux test of its scope, and a run agent's call of this form is refused on this machine and the farm alike; way forward: run one test with lym gate test --tier 2 <the package that holds the test> -- <a filter selecting one test>, and when a whole run of the tier is needed, ask your parent for it"
	languages := langtable.Shipped()
	goHub := gateslot.Config{Scoper: "go", Languages: languages, Tiers: map[string]gateslot.Tier{"tier2": {Command: "go test {test_targets} {args}"}}}
	goHubWholeTier := gateslot.Config{Scoper: "go", Languages: languages, Tiers: map[string]gateslot.Tier{"tier2": {Command: "make tmux-tests {args}"}}}
	dotnetHub := gateslot.Config{Scoper: "dotnet", Languages: languages, Tiers: map[string]gateslot.Tier{"tier2": {Command: "dotnet test {targets} {filter} {args}"}}}
	tests := []struct {
		name    string
		cfg     gateslot.Config
		request testRequest
		want    string
	}{
		{"tier_flag_with_no_target_and_no_filter", goHub, testRequest{runAgent: true, tiers: []int{2}}, wantRefusal},
		{"tier_flag_among_others", goHub, testRequest{runAgent: true, tiers: []int{0, 2}}, wantRefusal},
		{"upto_reaching_the_tier", goHub, testRequest{runAgent: true, upto: 3, uptoGiven: true}, wantRefusal},
		{"all_scope_of_the_tier", goHub, testRequest{runAgent: true, tiers: []int{2}, all: true}, wantRefusal},
		{"all_scope_of_the_tier_on_the_farm", goHub, testRequest{runAgent: true, tiers: []int{2}, all: true, host: beamsetting.GateHostFarm}, wantRefusal},
		{"package_target", goHub, testRequest{runAgent: true, tiers: []int{2}, targets: []string{"./internal/reedengine"}}, ""},
		{"wildcard_target", goHub, testRequest{runAgent: true, tiers: []int{2}, targets: []string{"./..."}}, wantRefusal},
		{"filter_after_dashes_alone", goHub, testRequest{runAgent: true, tiers: []int{2}, args: []string{"-run", "TestAttach"}}, wantRefusal},
		{"package_and_filter", goHub, testRequest{runAgent: true, tiers: []int{2}, targets: []string{"./internal/reedengine"}, args: []string{"-run", "TestAttach"}}, ""},
		{"operator_call", goHub, testRequest{tiers: []int{2}}, ""},
		{"tier_below_the_tmux_tier", goHub, testRequest{runAgent: true, tiers: []int{1}}, ""},
		{"upto_below_the_tmux_tier", goHub, testRequest{runAgent: true, upto: 1, uptoGiven: true}, ""},
		{"default_tier", goHub, testRequest{runAgent: true}, ""},
		{"tier_whose_command_takes_no_targets", goHubWholeTier, testRequest{runAgent: true, tiers: []int{2}}, ""},
		{"dotnet_hub_filter_alone", dotnetHub, testRequest{runAgent: true, tiers: []int{2}, args: []string{"--filter", "FullyQualifiedName~HookloadDetection"}}, ""},
		{"dotnet_hub_upto_reaching_the_tier", dotnetHub, testRequest{runAgent: true, upto: 2, uptoGiven: true}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := tmuxTierRefusal(tt.cfg, tt.request); got != tt.want {
				t.Errorf("tmuxTierRefusal() = %q; want %q", got, tt.want)
			}
		})
	}
}

// TestRefusesRunAgentCall pins how a call's words reach the tmux-tier refusal.
// A flag's value, such as the host of --host farm, is no target, and neither is a word after --.
// A --tier list, a tier's name, the = form and --upto reach the tier, and words that do not parse refuse nothing.
func TestRefusesRunAgentCall(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	goHub := gateslot.Config{Scoper: "go", Languages: langtable.Shipped(), Tiers: map[string]gateslot.Tier{"tier2": {Command: "go test {test_targets} {args}"}}}
	tests := []struct {
		name  string
		words []string
		want  bool
	}{
		{"host_value_is_no_target", []string{"--tier", "2", "--host", "farm", "./..."}, true},
		{"word_after_dashes_is_no_target", []string{"--tier", "2", "--", "./internal/reedengine"}, true},
		{"tier_list_reaching_the_tier", []string{"--tier", "0,2"}, true},
		{"tier_name_reaching_the_tier", []string{"--tier", "tier2"}, true},
		{"upto_in_equals_form", []string{"--upto=3"}, true},
		{"package_target_beside_equals_form", []string{"--tier=2", "./internal/reedengine"}, false},
		{"tier_word_that_is_no_number", []string{"--tier", "N"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := RefusesRunAgentCall(goHub, tt.words); got != tt.want {
				t.Errorf("RefusesRunAgentCall(%q) = %t; want %t", tt.words, got, tt.want)
			}
		})
	}
}

// TestCappedCall_LeavesAnUnrefusedTmuxTierCallToTheInProcessRun pins one rule.
// A run agent's call of the tmux tier that names no package is never capped.
// Only the in-process run can refuse it.
// A call naming a package is capped, so the first row cannot pass for want of a cap.
func TestCappedCall_LeavesAnUnrefusedTmuxTierCallToTheInProcessRun(t *testing.T) {
	tiergate.Require(t, 0)
	// t.Setenv sets the strand name a capped call needs and clears the enclosing gate's slot, so this test is not parallel.
	t.Setenv(agentname.StrandNameEnv, "lym:implementer")
	t.Setenv(gateslot.InheritEnv, "")

	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	ctx := lymcwd.WithCwd(context.Background(), cwd)
	seams := detachSeams{keepWarm: func(configengine.Dirs, string) shuttleengines.KeepWarmAnswer {
		return shuttleengines.KeepWarmAnswer{Cap: time.Minute}
	}}
	tests := []struct {
		name    string
		request testRequest
		want    bool
	}{
		{"tmux_tier_naming_no_package", testRequest{runAgent: true, tiers: []int{2}}, false},
		{"tmux_tier_naming_a_package", testRequest{runAgent: true, tiers: []int{2}, targets: []string{"./internal/reedengine"}}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, got := cappedCall(ctx, tt.request, false, seams); got != tt.want {
				t.Errorf("cappedCall() capped = %v; want %v", got, tt.want)
			}
		})
	}
}

func TestGateTest_RefusesBeforeResolvingTheHub(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	missingDir := filepath.Join(t.TempDir(), "absent")
	tests := []struct {
		name      string
		args      []string
		wantError string
	}{
		{name: "--tags names --tier", args: []string{"test", "--tags", "integration", "./pkg"}, wantError: "--tier"},
		{name: "-C with --all names explicit targets", args: []string{"test", "-C", "sub", "--all"}, wantError: "explicit targets"},
		{name: "-C with a computed scope names explicit targets", args: []string{"test", "-C", "sub"}, wantError: "explicit targets"},
		{name: "-C with --card names explicit targets", args: []string{"test", "-C", "sub", "--card", "1"}, wantError: "explicit targets"},
		{name: "--all with explicit targets is two scope forms", args: []string{"test", "--all", "./pkg"}, wantError: "one scope form"},
		{name: "--all with --base is two scope forms", args: []string{"test", "--all", "--base", "main"}, wantError: "one scope form"},
		{name: "--gate with --tier names --tier", args: []string{"test", "--gate", "card", "--tier", "1"}, wantError: "drop --tier"},
		{name: "--gate with --upto names --upto", args: []string{"test", "--gate", "card", "--upto", "1"}, wantError: "drop --upto"},
		{name: "--gate with --all names --all", args: []string{"test", "--gate", "card", "--all"}, wantError: "drop --all"},
		{name: "--gate with --base names --base", args: []string{"test", "--gate", "card", "--base", "main"}, wantError: "drop --base"},
		{name: "a word that is no tier for --tier names both forms", args: []string{"test", "--tier", "three", "./pkg"}, wantError: `--tier takes a tier number or a tier's name, and "three" is neither; way forward: pass one of them, as in --tier 0 or --tier tier0`},
		{name: "a negative --upto names no tier", args: []string{"test", "--upto", "-1"}, wantError: "--upto -1 names no tier"},
		{name: "--main-packages without --card names --card", args: []string{"test", "--main-packages"}, wantError: "--card <id>"},
		{name: "-C directory does not exist", args: []string{"test", "-C", missingDir, "./pkg"}, wantError: "does not exist"},
		{name: "a negative --copies names no count", args: []string{"test", "--copies=-1"}, wantError: "--copies -1 names no count"},
		{name: "--copies without --gate names --gate", args: []string{"test", "--copies", "2", "./pkg"}, wantError: "name the gate key with --gate"},
		{name: "--copies without targets names the targets", args: []string{"test", "--copies", "2", "--gate", "live"}, wantError: "name the packages to run as targets"},
		{name: "--diff without --gate names a key of scope all", args: []string{"test", "--diff"}, wantError: "name a key of scope all with --gate"},
		{name: "--tier0-base without --gate names a key of scope all", args: []string{"test", "--tier0-base", "main"}, wantError: "name a key of scope all with --gate"},
		{name: "--tier0-base beside --diff keeps one", args: []string{"test", "--gate", "finalize", "--diff", "--tier0-base", "main"}, wantError: "keep one of --diff and --tier0-base"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var out bytes.Buffer
			code := clihelp.ExecuteIn(Command(), t.TempDir(), &out, tc.args)

			var envelope struct {
				OK    bool   `json:"ok"`
				Error string `json:"error"`
			}
			if err := json.Unmarshal(out.Bytes(), &envelope); err != nil {
				t.Fatalf("output %q is not a JSON envelope: %v", out.String(), err)
			}
			if code != 1 || envelope.OK || !strings.Contains(envelope.Error, tc.wantError) || !strings.Contains(envelope.Error, "way forward") {
				t.Errorf("ExecuteIn(%v) = %d, %+v; want exit 1, ok false and an error holding %q and a way forward", tc.args, code, envelope, tc.wantError)
			}
		})
	}
}
