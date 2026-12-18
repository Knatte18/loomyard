// tented.go holds the branches of loom's step, start and resume that run inside a tent.
// A tented process reaches no reed socket.
// Each branch asks the strand broker for the kind it needs and prints the answer the host runner recorded.

package loomcli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/creelcli"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/loomcore"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shedverbs"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
	"github.com/Knatte18/loomyard/internal/strandbroker"
	"github.com/spf13/cobra"
)

// pairAccess builds the reed access of the pair at location from its reed and shuttle config.
// Inside a tent the access is the broker's; outside it is today's in-process reed engine and runner.
func pairAccess(location *lymcwd.Location) (shuttleengines.ReedAccess, error) {
	configDirs := fabricengine.ConfigDirs(location)
	reedCfg, err := reedengine.LoadConfig(configDirs, "reed")
	if err != nil {
		return shuttleengines.ReedAccess{}, err
	}
	shuttleCfg, err := shuttleengine.LoadConfig(configDirs, "shuttle")
	if err != nil {
		return shuttleengines.ReedAccess{}, err
	}
	reedGeom, err := hubgeom.ReedGeometry(location)
	if err != nil {
		return shuttleengines.ReedAccess{}, err
	}
	return shuttleengines.Access(shuttleengines.AccessSpec{
		ReedConfig:    reedCfg,
		ReedGeometry:  reedGeom,
		ShuttleConfig: shuttleCfg,
		Dirs:          configDirs,
		Broker:        creelcli.BrokerDial(location),
	})
}

// recordedFailure returns the failure a brokered result records, or nil for a result that finished.
// A result whose outcome is not done and that records no text names its outcome.
func recordedFailure(result shuttleengine.BrokeredResult) error {
	if result.Error != "" {
		return errors.New(result.Error)
	}
	if result.Outcome != shuttleengine.OutcomeDone {
		return fmt.Errorf("the host runner ended the run with outcome %q", result.Outcome)
	}
	return nil
}

// TentedStep serves a step of a loom run inside a tent through the strand broker and returns the verb's exit code.
// cmd carries the step's flags and writer, and args its optional run id.
func TentedStep(cmd *cobra.Command, args []string) int {
	return newLoomCLI().tentedStep(cmd, args)
}

// tentedStep serves `lym loom step` inside a tent and returns the verb's exit code.
// The broker's loom-step kind runs one `--until-stop` step of the worktree's own run.
// A step without the flag, or one addressing another run, is refused naming the host shell.
// It prints the step envelope the host runner recorded, and returns 1 for one that is not ok.
func (c *loomCLI) tentedStep(cmd *cobra.Command, args []string) int {
	out := cmd.OutOrStdout()
	untilStop, _ := cmd.Flags().GetBool(shedverbs.UntilStopFlag)
	if !untilStop {
		return output.Err(out, shuttleengine.NoBrokerRequest("lym loom step without --"+shedverbs.UntilStopFlag).Error())
	}
	attempt := 0
	if value, _ := cmd.Flags().GetString(shedverbs.ArbiterAttemptFlag); value != "" {
		parsed, err := strconv.Atoi(value)
		if err != nil {
			return output.Err(out, fmt.Sprintf("loom step: --%s %q is not an attempt number; way forward: pass the number the arbiter verb's relaunch line names", shedverbs.ArbiterAttemptFlag, value))
		}
		attempt = parsed
	}
	cwd, err := lymcwd.CwdFrom(cmd.Context())
	if err != nil {
		return output.Err(out, err.Error())
	}
	location, err := lymcwd.Resolve(cwd)
	if err != nil {
		return output.Err(out, err.Error())
	}
	if len(args) > 0 && shedrun.ResolveRunID(location, args[0]) != location.WorktreeName {
		return output.Err(out, shuttleengine.NoBrokerRequest("lym loom step of the run "+args[0]).Error())
	}
	runner, err := pairShuttleRunner(location)
	if err != nil {
		return output.Err(out, err.Error())
	}
	result, err := runner.RunKind(string(strandbroker.KindLoomStep), location.WorktreeName, attempt)
	if err != nil {
		return output.Err(out, err.Error())
	}
	if result.Error != "" {
		return output.Err(out, result.Error)
	}
	if len(result.Answer) == 0 {
		return 0
	}
	_, _ = fmt.Fprintln(out, strings.TrimSpace(string(result.Answer)))
	var envelope struct {
		OK bool `json:"ok"`
	}
	if err := json.Unmarshal(result.Answer, &envelope); err != nil || !envelope.OK {
		return 1
	}
	return 0
}

// tentedStartAnswer is the part of the loom-driver kind's answer a tented start reads.
type tentedStartAnswer struct {
	Joined     bool   `json:"joined"`
	DriverGUID string `json:"driver_guid"`
}

// tentedStart starts the run's llm driver through the broker and reports whether `start` goes on to its success envelope.
// It releases bootstrapLock first, since the host runner takes the run's bootstrap lock itself.
// A Go-driver run is refused naming the host shell, because the broker starts only the llm driver.
// A failure is reported on out through clihelp.SetExit and leaves proceeded false.
// joined is true, with the live driver's GUID, when the host runner found a driver already live and started nothing.
func (c *loomCLI) tentedStart(ctx context.Context, out io.Writer, driver string, bootstrapLock *lock.FileLock) (proceeded bool, joined bool, driverGUID string) {
	_ = bootstrapLock.Release()
	if !mustUseLLMDriverArm(driver) {
		clihelp.SetExit(ctx, output.Err(out, shuttleengine.NoBrokerRequest("lym loom start of a Go-driver run").Error()))
		return false, false, ""
	}
	fail := func(err error) (bool, bool, string) {
		clihelp.SetExit(ctx, output.Err(out, fmt.Sprintf("%v; way forward: run %q again", err, retryStart)))
		return false, false, ""
	}
	runner, err := pairShuttleRunner(c.location)
	if err != nil {
		return fail(err)
	}
	result, err := runner.RunKind(string(strandbroker.KindLoomDriver), c.location.WorktreeName, 0)
	if err != nil {
		return fail(err)
	}
	if err := recordedFailure(result); err != nil {
		return fail(err)
	}
	var answer tentedStartAnswer
	if len(result.Answer) > 0 {
		if err := json.Unmarshal(result.Answer, &answer); err != nil {
			return fail(fmt.Errorf("read the host runner's answer: %w", err))
		}
	}
	return true, answer.Joined, answer.DriverGUID
}

// tentedStartFields returns the fields of a tented `start`'s success envelope.
// A start that joined a live driver carries `joined` and the driver's GUID, and warns of no changed stencils.
func (c *loomCLI) tentedStartFields(driver, slug string, joined bool, driverGUID string) map[string]any {
	fields := c.startSuccessFields(driver, slug, !joined)
	if joined {
		fields["joined"] = true
		fields["driver_guid"] = driverGUID
	}
	return fields
}

// tentedResume serves `lym loom resume` inside a tent.
// It relaunches the run's listed driver strand through the broker, whose host runner runs resume's own checks.
// A run with no listed driver strand is refused with the way forward a host resume names.
// A relaunch that succeeds is recorded as the settlement, with why as its reason.
// It prints the success envelope itself and returns the failure it could not recover from.
func (c *loomCLI) tentedResume(ctx context.Context, out io.Writer, why string) error {
	access, err := pairAccess(c.location)
	if err != nil {
		return err
	}
	status, err := access.Reed.Status()
	if err != nil {
		return err
	}
	slug := seedSlug(c.location.WorktreeName)
	for _, strand := range status.Strands {
		if !loomengine.IsDriverStrand(strand.Name) || agentname.TaskSlug(strand.Name) != slug {
			continue
		}
		result, err := access.Runner.Relaunch(string(strandbroker.RelaunchLoomResume), strand.Name)
		if err != nil {
			return err
		}
		if err := recordedFailure(result); err != nil {
			return err
		}
		fields := map[string]any{}
		if len(result.Answer) > 0 {
			if err := json.Unmarshal(result.Answer, &fields); err != nil {
				return fmt.Errorf("read the host runner's answer: %w", err)
			}
		}
		c.recordSettle("resume", why)
		output.Ok(out, fields)
		return nil
	}
	return errors.New(loomcore.NoLiveDriverRefusal(false, false, retryStart, retryResume))
}
