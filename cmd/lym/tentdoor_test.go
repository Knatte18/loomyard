// tentdoor_test.go guards the list of commands that leave a tent:
// it fits lym's command tree and misses no command that the shipped stencils and specs name.

package main

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/Knatte18/loomyard/contracts/specs"
	"github.com/Knatte18/loomyard/contracts/stencils"
	"github.com/Knatte18/loomyard/internal/stencilstore"
	"github.com/Knatte18/loomyard/internal/tentdoor"
	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestEachCommandThatLeavesATentIsListedWithAllItsFlags(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	root := newRoot()
	for _, row := range tentdoor.Rows() {
		command, rest, err := root.Find(strings.Fields(row.Command))
		if err != nil || len(rest) > 0 || !command.Runnable() {
			t.Errorf("%q is no command of lym: %v", row.Command, err)
			continue
		}
		listed := make([]string, 0, len(row.Flags))
		for _, flag := range row.Flags {
			takesNoValue := flag.Kind == tentdoor.Switch || flag.Kind == tentdoor.InputSwitch
			listed = append(listed, flagLine(flag.Name, flag.Short, takesNoValue))
			if (flag.Access != tentdoor.Open) != (flag.Instead != "") {
				t.Errorf("%q: --%s says what to give instead only when some caller is refused it, and always then", row.Command, flag.Name)
			}
		}
		slices.Sort(listed)
		if held := flagLines(command); !slices.Equal(listed, held) {
			t.Errorf("%q is listed with the flags %q; the command has %q, so list each with what its value may be", row.Command, listed, held)
		}
	}
}

// staysInTent holds the commands that the agents' texts name and that never leave a tent, under the reason.
var staysInTent = map[string][]string{
	"it only reads, or writes in folders open to the agents told to run it": {
		"beam autonomy", "beam triage-rules",
		"board deps audit", "board dossier", "board entry-types", "board find", "board get", "board goal", "board intake rules",
		"board labels", "board list", "board list-full", "board policy benches", "board policy evaluation", "board policy goal",
		"board policy levels", "board policy notes", "board policy operator-word", "board policy session", "board policy tasks",
		"board profiles", "board raddle",
		"gate timed-host-rule", "heddle get",
		"loom call-rules", "loom description-rules", "loom goal-propose", "loom lint-comments", "loom lint-limits", "loom lint-pattern",
		"loom lint-tiers", "loom lost-checks", "loom peers", "loom set-aside",
		"loom validate-description", "loom validate-discussion", "loom validate-parts",
		"quarry expand", "quarry glyphs", "quarry move", "quarry reencode", "quarry resolve", "quarry toc",
		"rewrite reflow", "rewrite swap", "selfreport content-rule", "shuttle await",
	},
	"a bare group prints its verbs":                    {"board", "board intake", "fabric", "loom", "orch", "quarry", "selfreport"},
	"lym's mail works inside":                          {"creel hubs", "creel log", "creel post"},
	"it starts an agent, which no agent in a tent may": {"shuttle run"},
	"it writes the Codex home, which no tent opens, so a bench that runs it runs outside one": {"shuttle manifest"},
	"the text names it as the operator's or as lym's own": {
		"board approve-goal", "config", "config reconcile", "heddle set", "loom step", "reed attach", "report digest", "retro",
		"slack away", "slack back", "slack inherit",
	},
}

// lymCallPattern captures the words after `lym` in a text, prose that follows a call included.
var lymCallPattern = regexp.MustCompile(`\blym((?: [a-z][a-z-]*)+)`)

func TestEachCommandTheAgentsTextsNameLeavesATentOrIsKnownToStay(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	var known []scankit.Entry
	for why, commands := range staysInTent {
		for _, command := range commands {
			known = append(known, scankit.Entry{Key: command, Why: why})
		}
	}
	stays := scankit.NewAllowlist(known)
	leaves := map[string]bool{}
	for _, row := range tentdoor.Rows() {
		leaves[row.Command] = true
	}
	root := newRoot()
	for _, registry := range []stencilstore.Registry{stencils.Registry(), specs.Registry()} {
		for _, name := range registry.Names() {
			text, _ := registry.Default(name)
			for _, call := range lymCallPattern.FindAllStringSubmatch(string(text), -1) {
				// The error of a word that is no command leaves the deepest command before it, which is the one named.
				command, _, _ := root.Find(strings.Fields(call[1]))
				if !command.HasParent() {
					continue
				}
				words := strings.TrimPrefix(command.CommandPath(), root.Name()+" ")
				if leaves[words] {
					continue
				}
				if !stays.Allowed(words) {
					t.Errorf("%s names `lym %s`, which has no row in internal/tentdoor/table.go: "+
						"add one when it writes what a tent closes or needs tmux, or list it in staysInTent with the reason", name, words)
				}
			}
		}
	}
	stays.RequireNoStale(t)
}

// flagLines returns a line for each flag that command alone has, sorted.
func flagLines(command *cobra.Command) []string {
	lines := []string{}
	command.LocalNonPersistentFlags().VisitAll(func(flag *pflag.Flag) {
		if flag.Name != "help" {
			lines = append(lines, flagLine(flag.Name, flag.Shorthand, flag.NoOptDefVal != ""))
		}
	})
	slices.Sort(lines)
	return lines
}

// flagLine words a flag by its names and by whether it stands alone.
func flagLine(name, short string, takesNoValue bool) string {
	line := name + "/" + short
	if takesNoValue {
		line += " alone"
	}
	return line
}
