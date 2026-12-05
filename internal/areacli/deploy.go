// deploy.go is `lym area deploy`: the operator's deploy of the commit a landing recorded as pending.
// It reads the commit from the deploy record and everything else from the area file and its own clone.
// It reads nothing from the hub's records, config or git config.

package areacli

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/output"
)

// The flags of the deploy verb.
const (
	sinceFlag = "since"
	dropFlag  = "drop"
)

// The ways past a refused deploy.
const (
	notOnBranchWayForward = "way forward: wait for the landing's push and run `lym area deploy` again, " +
		"or drop the pending deploy with `lym area deploy --drop`"
	noDeployedWayForward  = "way forward: run `lym area deploy --since <commit>`, <commit> being the commit you last deployed"
	unconfirmedWayForward = "way forward: run `lym area deploy` again and answer y"
)

// deployOptions are the flags of one deploy.
type deployOptions struct {
	// since is the full commit id the operator last deployed, empty when none is told.
	since string
	// drop asks to clear the pending deploy and do nothing else.
	drop bool
}

// deployCmd returns `lym area deploy`.
func deployCmd() *cobra.Command {
	var options deployOptions
	cmd := verb(&cobra.Command{
		Use:   "deploy",
		Short: "deploy the commit a landing recorded, from a clone of the repository",
		Long: `Clones the area file's repository from GitHub into a clone of its own in the area
state directory and fetches the area file's deploy branch. It refuses a pending
commit that is not on that branch. It shows the commits and the diff stat from the
last deployed commit to the pending one, asks for confirmation on stdin, then runs
the area file's deploy command in the clone with the host's own toolchain and caches.
It refuses when the area file lacks repository, deploy or deploy_branch.
--since names the commit you last deployed, which a first deploy needs.
--drop clears the pending deploy.`,
		Args: cobra.NoArgs,
	}, clihelp.AudienceOperator, func(ctx context.Context, out io.Writer, _ []string) int {
		return runDeploy(ctx, out, options, os.Stdin, os.Stderr)
	})
	cmd.Flags().StringVar(&options.since, sinceFlag, "", "the full commit id you last deployed")
	cmd.Flags().BoolVar(&options.drop, dropFlag, false, "clear the pending deploy")
	cmd.MarkFlagsMutuallyExclusive(sinceFlag, dropFlag)
	return cmd
}

// runDeploy deploys for the area hub of the working directory, reading the answer from stdin and showing stderr the diff.
func runDeploy(ctx context.Context, out io.Writer, options deployOptions, stdin io.Reader, stderr io.Writer) int {
	hubPath, ok := outsideAreaHub(ctx, out)
	if !ok {
		return 1
	}
	p, err := placesOf(hubPath)
	if err != nil {
		return output.Err(out, err.Error())
	}
	fields, err := deploy(hubPath, p, options, stdin, stderr)
	if err != nil {
		return output.Err(out, err.Error())
	}
	return output.Ok(out, fields)
}

// deploy runs one deploy of the area hub at hubPath, a canonical path, and answers the fields of its envelope.
// A refusal names the way forward.
func deploy(hubPath string, p places, options deployOptions, stdin io.Reader, stderr io.Writer) (map[string]any, error) {
	if err := os.MkdirAll(p.stateDir, privateDirMode); err != nil {
		return nil, fmt.Errorf("area: create the area state directory %s: %w", p.stateDir, err)
	}
	if options.drop {
		err := areaengine.UpdateDeployRecord(p.stateDir, func(record *areaengine.DeployRecord) { record.Pending = "" })
		return map[string]any{"pending": ""}, err
	}
	file, err := loadAreaFile(p)
	if err != nil {
		return nil, err
	}
	target, err := deployTargetOf(file, p)
	if err != nil {
		return nil, err
	}
	record, err := areaengine.ReadDeployRecord(p.stateDir)
	if err != nil {
		return nil, err
	}
	if record.Pending == "" && options.since == "" {
		return noDeployWaits(record), nil
	}

	clone := filepath.Join(p.stateDir, deployCloneDirName)
	if err := fetchDeployBranch(p.stateDir, clone, target); err != nil {
		return nil, err
	}
	if options.since != "" {
		if err := recordDeployedSince(p.stateDir, clone, options.since); err != nil {
			return nil, err
		}
		if record, err = areaengine.ReadDeployRecord(p.stateDir); err != nil {
			return nil, err
		}
	}
	if record.Pending == "" {
		return noDeployWaits(record), nil
	}
	return deployPending(hubPath, p.stateDir, clone, target, record, stdin, stderr)
}

// noDeployWaits answers the envelope fields of a deploy with nothing pending.
func noDeployWaits(record areaengine.DeployRecord) map[string]any {
	return map[string]any{"pending": "", "deployed": record.Deployed, "message": "no deploy waits; a landing records one"}
}

// deployPending checks the pending commit of record, shows what it changes, and deploys it once the operator confirms.
func deployPending(hubPath, stateDir, clone string, target deployTarget, record areaengine.DeployRecord, stdin io.Reader, stderr io.Writer) (map[string]any, error) {
	pending := record.Pending
	if !areaengine.IsCommitID(pending) {
		return nil, fmt.Errorf("area: the pending deploy %q is no full commit id; %s", pending, notOnBranchWayForward)
	}
	onBranch, err := commitOnDeployBranch(clone, pending)
	if err != nil {
		return nil, err
	}
	if !onBranch {
		return nil, fmt.Errorf("area: the pending commit %s is not on the fetched branch %s of %s; %s",
			pending, target.branch, target.repository, notOnBranchWayForward)
	}
	if !areaengine.IsCommitID(record.Deployed) {
		return nil, fmt.Errorf("area: no last deployed commit is recorded; %s", noDeployedWayForward)
	}
	if err := showDeployChanges(clone, record.Deployed, pending, stderr); err != nil {
		return nil, err
	}
	fmt.Fprintf(stderr, "Deploy %s over %s? [y/N] ", pending, record.Deployed)
	answer, _ := bufio.NewReader(stdin).ReadString('\n')
	if answer = strings.ToLower(strings.TrimSpace(answer)); answer != "y" && answer != "yes" {
		return nil, fmt.Errorf("area: the deploy of %s was not confirmed; %s", pending, unconfirmedWayForward)
	}

	if err := checkoutDetached(clone, pending); err != nil {
		return nil, err
	}
	if err := runDeployCommand(clone, target.command, hubPath, stderr); err != nil {
		return nil, err
	}
	err = areaengine.UpdateDeployRecord(stateDir, func(record *areaengine.DeployRecord) {
		record.Deployed = pending
		// A landing may have recorded a newer commit while the deploy ran.
		if record.Pending == pending {
			record.Pending = ""
		}
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"deployed": pending, "from": record.Deployed}, nil
}
