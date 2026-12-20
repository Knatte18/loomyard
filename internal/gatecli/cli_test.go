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

// TestCallRefusals pins which calls are refused before any slot.
// A row with args runs the command and wants a refusal holding want and a way forward.
// A row with words asks whether a run agent's call of them is refused, and a capped row whether its request is capped.
// Any other row wants the tmux-tier refusal of its request, or none.
// A run agent's call of the tmux tier that names no package is never capped, since only the in-process run can refuse it.
// The top-level test is not parallel, since a capped row sets process env.
func TestCallRefusals(t *testing.T) {
	tiergate.Require(t, 0)

	const wantRefusal = "gate test: a run agent's call of tier2, the tmux tier, names no package, so it would start every tmux test of its scope, and a run agent's call of this form is refused on this machine and the farm alike; way forward: run one test with lym gate test --tier 2 <the package that holds the test> -- <a filter selecting one test>, and when a whole run of the tier is needed, ask your parent for it"
	languages := langtable.Shipped()
	goHub := gateslot.Config{Scoper: "go", Languages: languages, Tiers: map[string]gateslot.Tier{"tier2": {Command: "go test {test_targets} {args}"}}}
	goHubWholeTier := gateslot.Config{Scoper: "go", Languages: languages, Tiers: map[string]gateslot.Tier{"tier2": {Command: "make tmux-tests {args}"}}}
	dotnetHub := gateslot.Config{Scoper: "dotnet", Languages: languages, Tiers: map[string]gateslot.Tier{"tier2": {Command: "dotnet test {targets} {filter} {args}"}}}

	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	ctx := lymcwd.WithCwd(context.Background(), cwd)
	seams := detachSeams{keepWarm: func(configengine.Dirs, string) shuttleengines.KeepWarmAnswer {
		return shuttleengines.KeepWarmAnswer{Cap: time.Minute}
	}}
	missingDir := filepath.Join(t.TempDir(), "absent")

	tests := []struct {
		name    string
		cfg     gateslot.Config
		request testRequest
		words   []string
		args    []string
		capped  bool
		// want is the refusal of a request, or the substring of a command's refusal.
		want string
		// yes is what a words row or a capped row answers.
		yes bool
	}{
		{name: "tier_flag_with_no_target_and_no_filter", cfg: goHub, request: testRequest{runAgent: true, tiers: []int{2}}, want: wantRefusal},
		{name: "tier_flag_among_others", cfg: goHub, request: testRequest{runAgent: true, tiers: []int{0, 2}}, want: wantRefusal},
		{name: "upto_reaching_the_tier", cfg: goHub, request: testRequest{runAgent: true, upto: 3, uptoGiven: true}, want: wantRefusal},
		{name: "all_scope_of_the_tier", cfg: goHub, request: testRequest{runAgent: true, tiers: []int{2}, all: true}, want: wantRefusal},
		{name: "all_scope_of_the_tier_on_the_farm", cfg: goHub, request: testRequest{runAgent: true, tiers: []int{2}, all: true, host: beamsetting.GateHostFarm}, want: wantRefusal},
		{name: "package_target", cfg: goHub, request: testRequest{runAgent: true, tiers: []int{2}, targets: []string{"./internal/reedengine"}}},
		{name: "wildcard_target", cfg: goHub, request: testRequest{runAgent: true, tiers: []int{2}, targets: []string{"./..."}}, want: wantRefusal},
		{name: "filter_after_dashes_alone", cfg: goHub, request: testRequest{runAgent: true, tiers: []int{2}, args: []string{"-run", "TestAttach"}}, want: wantRefusal},
		{name: "package_and_filter", cfg: goHub, request: testRequest{runAgent: true, tiers: []int{2}, targets: []string{"./internal/reedengine"}, args: []string{"-run", "TestAttach"}}},
		{name: "operator_call", cfg: goHub, request: testRequest{tiers: []int{2}}},
		{name: "tier_below_the_tmux_tier", cfg: goHub, request: testRequest{runAgent: true, tiers: []int{1}}},
		{name: "upto_below_the_tmux_tier", cfg: goHub, request: testRequest{runAgent: true, upto: 1, uptoGiven: true}},
		{name: "default_tier", cfg: goHub, request: testRequest{runAgent: true}},
		{name: "tier_whose_command_takes_no_targets", cfg: goHubWholeTier, request: testRequest{runAgent: true, tiers: []int{2}}},
		{name: "dotnet_hub_filter_alone", cfg: dotnetHub, request: testRequest{runAgent: true, tiers: []int{2}, args: []string{"--filter", "FullyQualifiedName~HookloadDetection"}}},
		{name: "dotnet_hub_upto_reaching_the_tier", cfg: dotnetHub, request: testRequest{runAgent: true, upto: 2, uptoGiven: true}},

		{name: "host_value_is_no_target", words: []string{"--tier", "2", "--host", "farm", "./..."}, yes: true},
		{name: "word_after_dashes_is_no_target", words: []string{"--tier", "2", "--", "./internal/reedengine"}, yes: true},
		{name: "tier_list_reaching_the_tier", words: []string{"--tier", "0,2"}, yes: true},
		{name: "tier_name_reaching_the_tier", words: []string{"--tier", "tier2"}, yes: true},
		{name: "upto_in_equals_form", words: []string{"--upto=3"}, yes: true},
		{name: "package_target_beside_equals_form", words: []string{"--tier=2", "./internal/reedengine"}},
		{name: "tier_word_that_is_no_number", words: []string{"--tier", "N"}},

		{name: "tmux_tier_naming_no_package", capped: true, request: testRequest{runAgent: true, tiers: []int{2}}},
		// A call naming a package is capped, so the row above cannot pass for want of a cap.
		{name: "tmux_tier_naming_a_package", capped: true, request: testRequest{runAgent: true, tiers: []int{2}, targets: []string{"./internal/reedengine"}}, yes: true},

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
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.capped {
				// The strand name a capped call needs, and no slot of the enclosing gate.
				t.Setenv(agentname.StrandNameEnv, "lym:implementer")
				t.Setenv(gateslot.InheritEnv, "")
				if _, got := cappedCall(ctx, tt.request, false, seams); got != tt.yes {
					t.Errorf("cappedCall() capped = %v; want %v", got, tt.yes)
				}
				return
			}
			t.Parallel()
			switch {
			case tt.words != nil:
				if got := RefusesRunAgentCall(goHub, tt.words); got != tt.yes {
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
				if got := tmuxTierRefusal(tt.cfg, tt.request); got != tt.want {
					t.Errorf("tmuxTierRefusal() = %q; want %q", got, tt.want)
				}
			}
		})
	}
}
