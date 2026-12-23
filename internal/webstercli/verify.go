// verify.go implements the `verify` webster verb, the self-check of the webster and Webster-Burler-Fix verify gates.
// It builds the command of the hub's `webster` gate key from the gate config.
// It runs that command over the worktree through verifytree.Verify, the same call those gates make.
// A passing or skipped run is an ok envelope.
// A dirty tree or a failing command is an error envelope carrying a `findings` key;
// the gate-parity test maps that shape onto a stuck verdict.
// A command that judged no code is an error envelope too.
// That is a runner crash, a memory pressure stop, a gate config refusal, a lost prebuilt binary or a farm fault.
// The envelope names those runs and says to run the verb again rather than fix the code.
// After a farm fault, run it once `lym gate status` shows that the farm takes runs.
// A command whose only failures are test packages over time, cost or test count is an error envelope too.
// It names those packages under `findings.budget_findings`.
// Where the branch lacks the landing that set a baseline, the way forward is to merge the parent branch.
// Otherwise it is to cut their tests, fold new tests into existing ones or state a rise.

package webstercli

import (
	"fmt"
	"os"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/verifytree"
	"github.com/Knatte18/loomyard/internal/websterengine"
	"github.com/spf13/cobra"
)

// verifyVerbSite is the site label the verb writes to the running marker.
const verifyVerbSite = "webster verify"

// verifyCmd builds the `verify` subcommand.
func (c *websterCLI) verifyCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "verify",
		Short:       "run the hub's webster gate over the worktree, the way the webster verify gate does",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `verify renders the hub's "webster" gate from gate.yaml as one "lym gate test"
call over the whole tree and runs it through the same function the webster
verify gate, Webster-Burler-Fix's verify gate and Publish and Finalize call.
It is the self-check of the webster verify gate.

A passing run records the verified tree. A second call on a tree whose record
names the same command exits 0 without running. A dirty tree is refused with
its paths under "findings", and a failing command with its exit code, log path
and failing identities under "findings"; both exit non-zero. A gate.yaml that
cannot be loaded, or a "webster" key naming an undeclared tier, is refused
naming "lym config gate". A command whose test runner crashed in its run and
its one rerun, that was stopped so for a memory limit other load filled, or
whose prebuilt lym binary vanished while its tests used it, judged no code: it
is refused naming those runs under "findings", and the way forward is to run
the verb again. A farm fault, a command the farm's own state kept from a
verdict, is refused the same way; run the verb again once "lym gate status"
shows that the farm takes runs.

A command whose only failures are test packages over their time budget, cost
baseline or test count is refused naming them under
"findings.budget_findings"; the way forward is to cut their tests, to make a
new test a row or an assertion of an existing one, or to run "lym gate baseline
raise", or, when the branch lacks the landing that set a cost baseline, to merge
the parent branch first.

A pause covering the worktree holds the run until the resume: the verify waits
before its command, and stops a running command at the pause's grace end.

Example:
  lym webster verify`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			clihelp.SetExit(cmd.Context(), c.runVerify(cmd))
			return nil
		},
	}
}

// runVerify runs the verb's check and writes its envelope, returning the exit code.
func (c *websterCLI) runVerify(cmd *cobra.Command) int {
	out := cmd.OutOrStdout()

	cfg, err := c.geom.GateConfig()
	if err != nil {
		return output.Err(out, fmt.Sprintf("webster: verify: %v", err))
	}
	command, err := cfg.GateCall("webster")
	if err != nil {
		return output.Err(out, fmt.Sprintf("webster: verify: %v", err))
	}

	paths := verifytree.NewPaths(c.geom.PaneCwd, c.geom.VerifyDir)
	res, err := verifytree.Verify(cmd.Context(), paths, verifytree.Site{Label: verifyVerbSite, Hold: c.geom.VerifyHold}, command)
	if err != nil {
		return output.Err(out, fmt.Sprintf("webster: verify: %v", err))
	}

	switch res.Status {
	case verifytree.StatusPassed, verifytree.StatusSkipped:
		return output.Ok(out, map[string]any{"verified": true, "status": string(res.Status), "tree": res.Tree})
	case verifytree.StatusDirty:
		return output.ErrFields(out,
			"webster: verify: the worktree has uncommitted changes, so the verify command did not run; commit or discard them",
			map[string]any{"findings": map[string]any{"dirty": res.Dirty}})
	}

	if res.Unjudged() {
		return output.ErrFields(out,
			fmt.Sprintf("webster: verify: the verify command's %s, so no test judged the code (%s); no change to the code mends it; way forward: run `lym webster verify` again, and %s: %s", res.UnjudgedStop(), res.Detail, res.UnjudgedAdvice(), res.Log),
			map[string]any{"findings": map[string]any{"exit_code": res.ExitCode, "log": res.Log, "detail": res.Detail}})
	}
	if res.BudgetOnly() {
		return output.ErrFields(out,
			fmt.Sprintf("webster: verify: the verify command's %s; no rerun or fixer mends it; way forward: %s: %s", res.BudgetStop(), res.BudgetAdvice(), res.Log),
			map[string]any{"findings": map[string]any{"exit_code": res.ExitCode, "log": res.Log, "budget_findings": res.BudgetFindings}})
	}

	findings := map[string]any{"exit_code": res.ExitCode, "log": res.Log}
	if res.Detail != "" {
		findings["detail"] = res.Detail
	}
	if log, readErr := os.ReadFile(res.Log); readErr == nil {
		failures := make([]map[string]string, 0)
		for _, f := range websterengine.ParseVerifyFailures(string(log)) {
			failures = append(failures, map[string]string{"id": f.ID, "kind": f.Kind, "package": f.Package})
		}
		findings["failures"] = failures
	}
	return output.ErrFields(out,
		fmt.Sprintf("webster: verify: the verify command failed with exit code %d; way forward: fix the failures named under findings, commit, and re-run `lym webster verify`", res.ExitCode),
		map[string]any{"findings": findings})
}
