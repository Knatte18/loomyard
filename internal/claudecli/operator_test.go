// operator_test.go covers the machine-wide verbs an operator runs outside a hub:
// account register and unregister, login and run, over a fake claude executable.

package claudecli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/buildinfo"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/desktoplauncher"
	"github.com/Knatte18/loomyard/internal/testkit/ptykit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// On Linux the last step logs in on a terminal under the readable summary.
// There claude must see a terminal on both ends.
// The test changes the home, state, desktop and working directories, the PATH and the stamped build channel.
// These are process-global state, so neither it nor its steps run in parallel.
func TestOperatorVerbs_RegisterLoginAndRunOnAnAccount(t *testing.T) {
	tiergate.Require(t, 1)
	if runtime.GOOS == "darwin" {
		t.Skip("a macOS account holds a login once its directory exists, so run would not refuse a fresh account")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("XDG_DESKTOP_DIR", t.TempDir())
	t.Chdir(t.TempDir())

	fakeDir := t.TempDir()
	log := filepath.Join(t.TempDir(), "claude.log")
	terminalLog := filepath.Join(t.TempDir(), "terminal.log")
	script := "#!/bin/sh\n" +
		"printf '%s\\n' \"$CLAUDE_CONFIG_DIR\" >> \"$LYM_FAKE_CLAUDE_LOG\"\n" +
		"in='no terminal'; out='no terminal'\n" +
		"[ -t 0 ] && in=terminal\n" +
		"[ -t 1 ] && out=terminal\n" +
		"printf 'stdin %s, stdout %s\\n' \"$in\" \"$out\" > \"$LYM_FAKE_CLAUDE_TERMINAL_LOG\"\n"
	if err := os.WriteFile(filepath.Join(fakeDir, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", fakeDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("LYM_FAKE_CLAUDE_LOG", log)
	t.Setenv("LYM_FAKE_CLAUDE_TERMINAL_LOG", terminalLog)

	// execute runs `lym claude <args>` on a standard input that is no terminal.
	execute := func(args ...string) (int, string) {
		var out strings.Builder
		cmd := Command()
		cmd.SetIn(strings.NewReader(""))
		code := clihelp.Execute(cmd, &out, args)
		return code, out.String()
	}
	// refusal returns the error of a refusal envelope.
	refusal := func(args ...string) string {
		t.Helper()
		code, raw := execute(args...)
		var envelope struct {
			Ok    bool   `json:"ok"`
			Error string `json:"error"`
		}
		if err := json.Unmarshal([]byte(strings.TrimSpace(raw)), &envelope); err != nil {
			t.Fatalf("lym claude %v = %q; want an envelope: %v", args, raw, err)
		}
		if code != 1 || envelope.Ok {
			t.Errorf("lym claude %v = exit %d, %q; want a refusal", args, code, raw)
		}
		return envelope.Error
	}
	// sessions returns the config directories the fake claude recorded, one per start.
	sessions := func() []string {
		t.Helper()
		data, err := os.ReadFile(log)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			t.Fatal(err)
		}
		return strings.Split(strings.TrimSpace(string(data)), "\n")
	}
	accountDir := filepath.Join(home, ".claude-account3")

	code, raw := execute("account", "register", "3")
	var registered struct {
		Ok       bool `json:"ok"`
		Register struct {
			Account  int    `json:"account"`
			Launcher string `json:"launcher"`
		} `json:"register"`
		Warnings []string `json:"warnings"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(raw)), &registered); err != nil {
		t.Fatalf("account register 3 = %q; want an envelope: %v", raw, err)
	}
	// Under go test the lym binary does not resolve, so the launcher is a warning and none is written.
	if code != 0 || !registered.Ok || registered.Register.Account != 3 || registered.Register.Launcher != "" || len(registered.Warnings) != 1 {
		t.Errorf("account register 3 = exit %d, %q; want ok on account 3 with no launcher and one warning", code, raw)
	}

	// Under a dev build both verbs change the registry alone, and say that the launcher stays.
	desktop, err := desktoplauncher.Locate()
	if err != nil {
		t.Fatal(err)
	}
	if err := desktop.AddAccount("/opt/installed/lym", 3); err != nil {
		t.Fatal(err)
	}
	channel := buildinfo.Channel
	t.Cleanup(func() { buildinfo.Channel = channel })
	buildinfo.Channel = buildinfo.ChannelDev
	for _, verb := range []string{"unregister", "register"} {
		code, raw := execute("account", verb, "3")
		if code != 0 || !strings.Contains(raw, "a dev build leaves the desktop launchers") {
			t.Errorf("account %s 3 under a dev build = exit %d, %q; want ok with a warning naming the dev build", verb, code, raw)
		}
		if got, err := desktop.AccountNumbers(); err != nil || !slices.Equal(got, []int{3}) {
			t.Errorf("account launchers after %s 3 under a dev build = %v, %v; want [3]", verb, got, err)
		}
	}
	buildinfo.Channel = channel

	if code, raw := execute("login", "3"); code != 0 || raw != "" {
		t.Errorf("login 3 = exit %d, %q; want exit 0 and no output, since an account with no login starts", code, raw)
	}
	if got := sessions(); len(got) != 1 || got[0] != accountDir {
		t.Errorf("claude sessions after login 3 = %q; want one on %q", got, accountDir)
	}

	wantRun := "claudeengine: account 3 has no login in " + accountDir + "; way forward: log in with `lym claude login 3`, or move to another account"
	if got := refusal("run", "3"); got != wantRun {
		t.Errorf("run 3 refusal = %q; want %q", got, wantRun)
	}
	if got := sessions(); len(got) != 1 {
		t.Errorf("claude sessions after the refused run 3 = %q; want still one", got)
	}

	for _, verb := range []string{"login", "run"} {
		want := "lym claude " + verb + " was given no account, and standard input is no terminal to choose one on; " +
			"way forward: name the account, as in `lym claude " + verb + " B` or `lym claude " + verb + " 2`"
		if got := refusal(verb); got != want {
			t.Errorf("%s with no account refusal = %q; want %q", verb, got, want)
		}
	}
	if got := sessions(); len(got) != 1 {
		t.Errorf("claude sessions after the refused verbs = %q; want still one", got)
	}

	// A pseudo-terminal opens only on Linux.
	if runtime.GOOS == "linux" {
		// The root prints the readable summary as lym's root does,
		// so the verb's output is a summary writer over the terminal.
		_, terminal := ptykit.Open(t)
		root := &cobra.Command{
			Use: "lym",
			PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
				clihelp.UseReadableOutput(cmd, clihelp.WriterIsTerminal)
				return nil
			},
		}
		clihelp.InstallReadableOutput(root)
		root.AddCommand(Command())
		root.SetIn(terminal)
		if code := clihelp.Execute(root, terminal, []string{"claude", "login", "3"}); code != 0 {
			t.Fatalf("login 3 on a terminal = exit %d; want 0", code)
		}
		if got := sessions(); len(got) != 2 || got[1] != accountDir {
			t.Errorf("claude sessions after login 3 on a terminal = %q; want a second one on %q", got, accountDir)
		}
		seen, err := os.ReadFile(terminalLog)
		if err != nil {
			t.Fatal(err)
		}
		if got, want := string(seen), "stdin terminal, stdout terminal\n"; got != want {
			t.Errorf("what claude saw on login 3 on a terminal = %q; want %q", got, want)
		}
	}
}
