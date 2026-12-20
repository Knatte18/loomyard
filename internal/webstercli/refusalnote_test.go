// refusalnote_test.go covers noteRefusals and addVerbs over a hand-built websterCLI and a temporary friction directory.
// No hub is needed: every refusal here fires before a verb reaches the plan, state or fabric.
package webstercli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/spf13/cobra"
)

// runVerbs executes args against a bare parent carrying c's verbs, noted through addVerbs or raw.
// It returns the exit code and output.
// The bare CLI carries no geometry, so its scratch directory is a temporary one.
// That keeps begin-batch's conflict-record removal off the test's working directory.
func runVerbs(t *testing.T, c *websterCLI, noted bool, args ...string) (int, string) {
	t.Helper()
	c.geom.ScratchDir = t.TempDir()
	parent := &cobra.Command{Use: "webster", RunE: clihelp.GroupRunE}
	if noted {
		c.addVerbs(parent)
		parent.AddCommand(stubRefusal(c), stubOK(c))
	} else {
		parent.AddCommand(c.validateCmd(), c.beginBatchCmd(), c.recoverBatchCmd(), c.rebaselineCmd(), stubRefusal(c), stubOK(c))
	}
	var out bytes.Buffer
	code := clihelp.Execute(parent, &out, args)
	return code, out.String()
}

// stubRefusal returns a verb that prints an ErrFields refusal carrying plan_drifted.
func stubRefusal(c *websterCLI) *cobra.Command {
	return c.noteRefusals(&cobra.Command{
		Use:  "stub",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			clihelp.SetExit(cmd.Context(), output.ErrFields(cmd.OutOrStdout(), "webster: the plan drifted", map[string]any{"plan_drifted": true}))
			return nil
		},
	})
}

// stubOK returns a verb that prints an ok envelope.
func stubOK(c *websterCLI) *cobra.Command {
	return c.noteRefusals(&cobra.Command{
		Use:  "report",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			clihelp.SetExit(cmd.Context(), output.Ok(cmd.OutOrStdout(), map[string]any{"current_batch": 1}))
			return nil
		},
	})
}

// TestNoteRefusals runs each call noted and raw: noting changes neither the exit code nor the envelope,
// and a refusal of a verb other than validate writes one note.
func TestNoteRefusals(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	blocker := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatalf("write %s: %v", blocker, err)
	}
	tests := []struct {
		name string
		args []string
		// frictionDir overrides the row's own temporary friction directory when set.
		frictionDir *string
		// wantNote lists what the single note must carry; empty means no note at all.
		wantNote []string
	}{
		{name: "begin-batch argument", args: []string{"begin-batch", "x"}, wantNote: []string{"lym webster begin-batch refused", "Arguments: x", `"x" is not a valid batch number`}},
		{name: "recover-batch argument", args: []string{"recover-batch", "x"}, wantNote: []string{"lym webster recover-batch refused", "Arguments: x", `"x" is not a valid batch number`}},
		{name: "rebaseline flag", args: []string{"rebaseline", "--card", "abc"}, wantNote: []string{"lym webster rebaseline refused", "Arguments: --card=[abc]", `--card "abc" is not a card number`}},
		{name: "an ErrFields refusal carries its field", args: []string{"stub"}, wantNote: []string{"lym webster stub refused", "webster: the plan drifted", "plan_drifted: true"}},
		{name: "an ok envelope", args: []string{"report"}},
		{name: "a validate refusal", args: []string{"validate"}},
		{name: "no friction directory", args: []string{"begin-batch", "x"}, frictionDir: new(string)},
		{name: "an unwritable friction directory", args: []string{"begin-batch", "x"}, frictionDir: &blocker},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			c, _ := newTestCLI(t)
			// The stubs note themselves, so the raw run has no friction directory to write to.
			rawCode, rawOut := runVerbs(t, c, false, tt.args...)
			c.frictionDir = dir
			if tt.frictionDir != nil {
				c.frictionDir = *tt.frictionDir
			}
			code, out := runVerbs(t, c, true, tt.args...)

			if code != rawCode || out != rawOut {
				t.Errorf("noted run = (%d, %q); want the unwrapped (%d, %q)", code, out, rawCode, rawOut)
			}
			notes := refusalNotes(t, dir)
			if len(tt.wantNote) == 0 {
				if len(notes) != 0 {
					t.Errorf("notes = %v; want none", notes)
				}
				return
			}
			if len(notes) != 1 {
				t.Fatalf("notes = %v; want exactly one", notes)
			}
			for name, body := range notes {
				if !strings.HasPrefix(name, "webster-refusal-"+tt.args[0]) {
					t.Errorf("note name %q; want the prefix webster-refusal-%s", name, tt.args[0])
				}
				for _, want := range tt.wantNote {
					if !strings.Contains(body, want) {
						t.Errorf("note missing %q; got:\n%s", want, body)
					}
				}
				if strings.Contains(body, "ok:") || strings.Contains(body, "error:") {
					t.Errorf("note repeats a reserved key; got:\n%s", body)
				}
			}
		})
	}
}
