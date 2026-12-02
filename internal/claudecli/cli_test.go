// cli_test.go covers the `lym claude` subtree's verbs, their argument counts and the refusal outside a hub.

package claudecli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestCommand pins the subtree's verbs, the argument counts they take and the refusal outside a hub.
// It pins that set refuses a session of a task's run, naming the env -C route, before it looks for a hub.
// It changes the working directory and the environment, which are process-global state.
// Neither it nor its subtests run in parallel.
func TestCommand(t *testing.T) {
	tiergate.Require(t, 0)
	t.Chdir(t.TempDir())
	t.Setenv(agentname.StrandNameEnv, "")

	for path, use := range map[string]string{
		"account set":        "set <account>",
		"account show":       "show",
		"account register":   "register <n>",
		"account unregister": "unregister <n>",
		"login":              "login [<account>]",
		"run":                "run [<account>] [<claude-arg>...]",
		"statusline":         "statusline <account>",
	} {
		found, _, err := Command().Find(strings.Fields(path))
		if err != nil || found.Use != use {
			t.Errorf("Find(%q) = %v, %v; want the verb %q", path, found, err, use)
		}
	}

	tests := []struct {
		name string
		args []string
		// wantMessage is the text the refusal holds; empty means only the failure is checked.
		wantMessage string
	}{
		{name: "SetNeedsAnAccount", args: []string{"account", "set"}},
		{name: "SetTakesOneAccount", args: []string{"account", "set", "a", "b"}},
		{name: "ShowTakesNoArguments", args: []string{"account", "show", "a"}},
		{name: "StatuslineNeedsAnAccount", args: []string{"statusline"}},
		{name: "RegisterNeedsANumber", args: []string{"account", "register"}},
		{name: "UnregisterTakesOneNumber", args: []string{"account", "unregister", "2", "3"}},
		{name: "LoginTakesAtMostOneAccount", args: []string{"login", "2", "3"}},
		{name: "RunTakesAtMostOneAccountBeforeTheDashes", args: []string{"run", "2", "3"}, wantMessage: "run takes at most one account before --, got 2"},
		{name: "SetRefusesOutsideAHub", args: []string{"account", "set", "a"}, wantMessage: "run the verb from a worktree of a hub"},
		{name: "ShowRefusesOutsideAHub", args: []string{"account", "show"}, wantMessage: "Claude accounts belong to a hub"},
		{name: "StatuslineRefusesOutsideAHub", args: []string{"statusline", "a"}, wantMessage: "run the verb from a worktree of a hub"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			code := clihelp.Execute(Command(), &out, tt.args)
			if code == 0 || !strings.Contains(out.String(), `"ok":false`) {
				t.Errorf("Execute(%v) = %d, %q; want a refusal", tt.args, code, out.String())
			}
			if !strings.Contains(out.String(), tt.wantMessage) {
				t.Errorf("Execute(%v) output = %q; want it to hold %q", tt.args, out.String(), tt.wantMessage)
			}
		})
	}

	t.Run("SetLetsAStrandWithNoSlugPastTheSessionRefusal", func(t *testing.T) {
		strand, err := agentname.Format("ly", "", agentname.RoleOrch)
		if err != nil {
			t.Fatalf("agentname.Format: %v", err)
		}
		t.Setenv(agentname.StrandNameEnv, strand)
		var out bytes.Buffer
		args := []string{"account", "set", "2"}
		code := clihelp.Execute(Command(), &out, args)
		if code == 0 || !strings.Contains(out.String(), "run the verb from a worktree of a hub") {
			t.Errorf("Execute(%v) = %d, %q; want the refusal outside a hub", args, code, out.String())
		}
		if strings.Contains(out.String(), "for example with `env -C ") {
			t.Errorf("Execute(%v) = %q; want no session refusal", args, out.String())
		}
	})

	t.Run("SetRefusesASessionOfATaskRun", func(t *testing.T) {
		strand, err := agentname.Format("ly", "some-task", agentname.RoleOrch)
		if err != nil {
			t.Fatalf("agentname.Format: %v", err)
		}
		t.Setenv(agentname.StrandNameEnv, strand)
		var out bytes.Buffer
		args := []string{"account", "set", "2"}
		code := clihelp.Execute(Command(), &out, args)
		for _, want := range []string{`"ok":false`, `\"some-task\"`, "for example with `env -C "} {
			if !strings.Contains(out.String(), want) {
				t.Errorf("Execute(%v) = %d, %q; want it to hold %q", args, code, out.String(), want)
			}
		}
		if code == 0 {
			t.Errorf("Execute(%v) = 0; want a refusal", args)
		}
	})
}
