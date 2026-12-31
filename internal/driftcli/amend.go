// amend.go — the `drift amend` verb and the caller check it shares with `drift defer`.

package driftcli

import (
	"cmp"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/driftengine"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/orchcli"
	"github.com/Knatte18/loomyard/internal/sandboxhub"
)

// amendCmd returns the `drift amend` verb.
func amendCmd() *cobra.Command {
	var (
		entriesPath string
		reject      string
		restore     bool
		discard     bool
		accept      []string
	)
	cmd := &cobra.Command{
		Use:         "amend <slug>",
		Short:       "accept or reject a drift, or put back the drift records",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `amend is the run's parent's way to settle a drift halt. Exactly one form is
given, and the amendment is recorded in scope.json with who made it and when,
in one commit, and never edits the seal.

--entries <file> adds entries to the expectation, in the shape of expected.yaml,
checked by the same rules as the expect agent's file; the stored rulings of the
cells or cases they cover are dropped, so the judge rules on them again.
--reject <why> refuses a drift that a Weave batch handed over as intended: it
expects nothing, and the batch's later attempts are told the why and fix the code.
Only a batch that has stopped for its parent is told it; at any other Weave stop
it is recorded and no attempt reads it.
--restore writes back whatever failed its check: the sealed copy of an edited
expected.yaml, and the records that differ from their commit; it is refused when
neither failed. --discard sets the whole expectation aside, so the run is
checked against its amendments alone. --accept <checkout>:<path> takes the
current state of a path the judge guard named, written as its halt names it
(code:, records: or scratch:), into the snapshot the guard compares against, so
a legitimate change needs no revert; it may be given more than once.

It is admitted at a blocked Darn-Write, Weave, Drift-Verify or Drift-Recheck,
at a blocked Drift-Await or Drift-Expect for --restore alone, at a blocked
Drift-Verify or Drift-Recheck alone for --accept, and at a blocked Weave alone
for --reject; run lym loom resume after it.
Only an orch on the run's beam chain above the pair, or the operator's own
shell, runs it, from any worktree of the hub: <slug> names the task.

Example:
  lym drift amend my-task --entries amended.yaml
  lym drift amend my-task --reject "the total must not move"
  lym drift amend my-task --accept records:_lym/config/beam.yaml`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runVerbAt(cmd, "amend", args[0], func(w *worktree) (any, error) {
				by, err := w.callerBy("amend")
				if err != nil {
					return nil, err
				}
				request := driftengine.AmendRequest{By: by, Reject: reject, Restore: restore, Discard: discard, Accept: accept}
				shape := request
				shape.Entries = entriesPath
				if err := shape.Check(); err != nil {
					return nil, err
				}
				if entriesPath != "" {
					if request.Entries, err = readEntriesFile(entriesPath, cmd.InOrStdin()); err != nil {
						return nil, err
					}
				}
				st, err := w.verbStatus()
				if err != nil {
					return nil, err
				}
				deps, err := w.checkDeps()
				if err != nil {
					return nil, err
				}
				if err := driftengine.Amend(deps, st, request); err != nil {
					return nil, err
				}
				return map[string]any{"amended": true, "by": by}, nil
			})
		},
	}
	cmd.Flags().StringVar(&entriesPath, "entries", "", `a YAML file of entries to add, shaped like expected.yaml, or "-" for stdin`)
	cmd.Flags().StringVar(&reject, "reject", "", "why a drift a Weave batch reported as intended is refused, told to the batch's later attempts")
	cmd.Flags().BoolVar(&restore, "restore", false, "write back the sealed expectation and the records that failed their check")
	cmd.Flags().BoolVar(&discard, "discard", false, "set the whole expectation aside")
	cmd.Flags().StringArrayVar(&accept, "accept", nil, "take a path the judge guard named, as <checkout>:<path>, into its snapshot")
	return cmd
}

// readEntriesFile reads the entries file of an amendment, or input when path is "-".
func readEntriesFile(path string, input io.Reader) (string, error) {
	data, err := clihelp.ReadFileOrInput(path, input)
	if err != nil {
		return "", fmt.Errorf("drift amend refused: cannot read the --entries file %s: %w; way forward: pass a readable YAML file of entries shaped like expected.yaml", path, err)
	}
	if strings.TrimSpace(string(data)) == "" {
		return "", fmt.Errorf("drift amend refused: the --entries file %s is empty; way forward: write the entries to add, shaped like expected.yaml", path)
	}
	return string(data), nil
}

// callerBy runs the caller check of verb in this worktree's run and returns who the caller is for a record.
// It returns the operator for an unnamed shell and the run's parent otherwise.
// For `defer` alone it also admits a run session or an orch of a hub that owns this hub as a sandbox.
func (w *worktree) callerBy(verb string) (string, error) {
	strand := os.Getenv(agentname.StrandNameEnv)
	orchsAbove := func() ([]hubgeom.Parent, error) { return hubgeom.OrchChainAbove(w.location) }
	parent := func() (hubgeom.Parent, error) { return orchcli.NearestLiveParent(w.location) }
	sandbox := func() (bool, error) { return false, nil }
	if verb == "defer" {
		sandbox = func() (bool, error) { return sandboxhub.MayDefer(strand, w.location.HubPath) }
	}
	if err := checkParentCaller(verb, strand, orchsAbove, parent, sandbox); err != nil {
		return "", err
	}
	if strand == "" {
		return driftengine.AmendedByOperator, nil
	}
	return driftengine.AmendedByParent, nil
}

// checkParentCaller returns nil when the caller named strand may run verb, and an error otherwise.
// An empty name, the operator's unnamed shell, passes.
// A named caller passes when it is an orch that orchsAbove lists or the one parent resolves,
// or when sandbox permits it.
// Bound: the check rests on the strand name and on the shell guard that refuses setting lym's strand variables.
func checkParentCaller(verb, strand string, orchsAbove func() ([]hubgeom.Parent, error), parent func() (hubgeom.Parent, error), sandbox func() (bool, error)) error {
	if strand == "" {
		return nil
	}
	chain, chainErr := orchsAbove()
	if slices.ContainsFunc(chain, func(orch hubgeom.Parent) bool { return orch.Name == strand }) {
		return nil
	}
	resolved, parentErr := parent()
	if parentErr == nil && strand == resolved.Name {
		return nil
	}
	permitted, sandboxErr := sandbox()
	if permitted {
		return nil
	}
	if err := cmp.Or(chainErr, parentErr); err != nil {
		return fmt.Errorf("drift %s refused: the caller %q is a named session and the run's parent could not be resolved (%w); way forward: the operator's own unnamed shell may run it", verb, strand, err)
	}
	if sandboxErr != nil {
		return fmt.Errorf("drift %s refused: the caller %q is not the run's parent, and whether its hub owns this hub as a sandbox cannot be read: %w; way forward: resolve that cause and re-run, or the operator's own unnamed shell may run it", verb, strand, sandboxErr)
	}
	way := "the operator's own unnamed shell may always run it"
	if resolved.Name != "" {
		way = fmt.Sprintf("ask %s to run it; %s", resolved.Name, way)
	}
	return fmt.Errorf("drift %s refused: the caller %q is not the run's parent; way forward: %s", verb, strand, way)
}
