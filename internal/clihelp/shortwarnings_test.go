// shortwarnings_test.go tests which commands print their logged warnings short, and what the short lines say.
// Its test is not parallel, since the logger's output and verbosity are process-global.

package clihelp_test

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestUseShortWarnings(t *testing.T) {
	tiergate.Require(t, 0)
	gateConfigOf := func(hub string) string {
		return "/srv/" + hub + "-LYMHUB/" + lymdirs.BoltDirName + "/_lym/config/gate.yaml"
	}
	movedKey := func(hub string) {
		logger.Warn("peer: a hub's gate config does not read, so the hub is left out", "hub", "/srv/"+hub+"-LYMHUB",
			"err", errors.New("config file "+gateConfigOf(hub)+": key gate.gates.webster was moved to gate.gates.weave; "+
				"way forward: run \"lym config reconcile --layer default --apply\" from the hub's prime worktree; "+
				"a session lym refuses the verb from reports status: FAILED and the orch runs it; "+
				"fix it with \"lym config gate\" from the prime"))
	}
	twoHubs := func() {
		movedKey("alpha")
		movedKey("beta")
	}
	tests := []struct {
		name      string
		audience  string
		terminal  bool
		args      []string
		verbosity int
		warn      func()
		// want is what the command's error output holds, empty when the warnings stay with the logger's own output.
		want string
		// wantWhole says the error output holds the two whole log lines instead.
		wantWhole bool
	}{
		{
			name: "HubsWithOneFault_OneLine", audience: clihelp.AudienceOperator, terminal: true, warn: twoHubs,
			want: "warning: a hub's gate config does not read, so the hub is left out (hubs alpha and beta): " +
				"config file gate.yaml: key gate.gates.webster was moved to gate.gates.weave; " +
				"fix: run `lym config reconcile --layer default --apply` from each hub's prime worktree\n",
		},
		{
			name: "HubFromPathAndFixFromWayForwardField", audience: clihelp.AudienceOperator, terminal: true,
			warn: func() {
				logger.Warn("configengine: config file holds a retired key, and no loader reads it",
					"file", gateConfigOf("alpha"), "key", "gate.farm.peers",
					"way_forward", "run \"lym config gate --unset farm.peers\" from the hub's prime worktree, once no machine reads the file")
			},
			want: "warning: config file holds a retired key, and no loader reads it (hub alpha; key gate.farm.peers); " +
				"fix: run `lym config gate --unset farm.peers` from the hub's prime worktree\n",
		},
		{
			name: "CommandInMessage", audience: clihelp.AudienceOperator, terminal: true,
			warn: func() {
				logger.Warn("orch: the session ended; the watcher ends; way forward: run `lym beam start`", "error", errors.New("exit status 1"))
			},
			want: "warning: the session ended; the watcher ends: exit status 1; fix: run `lym beam start`\n",
		},
		{
			name: "NoCommand_NamesTheVerboseFlag", audience: clihelp.AudienceOperator, terminal: true,
			warn: func() {
				logger.Error("reed: drive: the lock was not taken", "err", errors.New("open /run/x/watch.lock: permission denied\nmore"))
			},
			want: "error: the lock was not taken: open watch.lock: permission denied; -v prints the whole text\n",
		},
		{
			name: "HubAndPrimePathsInTheCause_OneLineEach", audience: clihelp.AudienceOperator, terminal: true,
			warn: func() {
				for _, hub := range []string{"alpha", "beta"} {
					dir := "/srv/" + hub + "-LYMHUB"
					logger.Warn("peer: a hub's prime does not read, so the hub is left out", "hub", dir,
						"err", errors.New("no worktree of the hub "+dir+" names a prime; way forward: check that "+dir+" is a hub"))
					logger.Warn("peer: a hub's origin does not read", "hub", dir,
						"err", errors.New("read the origin in "+dir+"/"+hub+": no remote"))
				}
			},
			want: "warning: a hub's prime does not read, so the hub is left out (hubs alpha and beta): " +
				"no worktree of the hub names a prime; fix: check that the hub is a hub\n" +
				"warning: a hub's origin does not read (hubs alpha and beta): " +
				"read the origin in the prime worktree: no remote; -v prints the whole text\n",
		},
		{
			name: "LaterOrAlternativeCommand_NotTheFix", audience: clihelp.AudienceOperator, terminal: true,
			warn: func() {
				logger.Warn("hubreconcile: the reconcile failed", "way_forward", "fix the cause, then retry with `lym loom resume`")
				logger.Warn("gateslot: the config does not read", "err", errors.New(
					"yaml: unmarshal errors:\n  bad value; fix the hub file with \"lym config gate\", "+
						"and the machine file with \"lym config gate --layer machine\""))
			},
			want: "warning: the reconcile failed; fix: fix the cause, then retry with `lym loom resume`\n" +
				"warning: the config does not read: yaml: unmarshal errors: bad value; -v prints the whole text\n",
		},
		{
			name: "CommandForThisWorktree_NamesTheWorktree", audience: clihelp.AudienceOperator, terminal: true,
			warn: func() {
				logger.Warn("configengine: config file holds unknown keys", "file", "/srv/alpha-LYMHUB/task/_lym/config/gate.yaml",
					"way_forward", "run \"lym config reconcile --apply\" in this worktree")
			},
			want: "warning: config file holds unknown keys (hub alpha); " +
				"fix: run `lym config reconcile --apply` in the worktree task\n",
		},
		{name: "Verbose_Whole", audience: clihelp.AudienceOperator, terminal: true, verbosity: 1, warn: twoHubs, wantWhole: true},
		{name: "EnvelopeFlag_NotShortened", audience: clihelp.AudienceOperator, terminal: true, args: []string{"--envelope"}, warn: twoHubs},
		{name: "NoTerminal_NotShortened", audience: clihelp.AudienceOperator, warn: twoHubs},
		{name: "RoleAudience_NotShortened", audience: clihelp.AudienceRole, terminal: true, warn: twoHubs},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			logger.SetVerbosity(tt.verbosity)
			t.Cleanup(func() {
				logger.SetOutput(logger.DefaultOutput())
				logger.SetVerbosity(0)
			})
			root := &cobra.Command{
				Use: "lym",
				PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
					clihelp.UseShortWarnings(cmd, func(io.Writer) bool { return tt.terminal })
					return nil
				},
			}
			clihelp.InstallReadableOutput(root)
			root.AddCommand(&cobra.Command{
				Use:         "verb",
				Annotations: map[string]string{clihelp.AudienceAnnotation: tt.audience},
				RunE: func(cmd *cobra.Command, args []string) error {
					tt.warn()
					return nil
				},
			})

			if code := clihelp.Execute(root, &out, append([]string{"verb"}, tt.args...)); code != 0 {
				t.Fatalf("Execute() = %d; want 0, output %q", code, out.String())
			}

			got := out.String()
			if tt.wantWhole {
				if strings.Count(got, "trace="+logger.TraceID()) != 2 || strings.Count(got, "status: FAILED") != 2 {
					t.Errorf("warnings = %q; want two whole log lines", got)
				}
				return
			}
			if got != tt.want {
				t.Errorf("warnings = %q; want %q", got, tt.want)
			}
		})
	}
}
