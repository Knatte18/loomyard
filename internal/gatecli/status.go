// status.go implements `lym gate status`, a read-only view of the hub's gate-slot pool and farm.
// It shows which slots are held, on which machine, by which run and tier, and since when.
// It also shows what this worktree's runs wait for and how long the hub's runs queued in the last hour.
// For the farm it shows how many CPUs the newest ended farm run that named them was allowed.

package gatecli

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/gatecore"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/output"
)

// newestFarmRunSpan is how far back the status looks for the newest farm run.
const newestFarmRunSpan = 24 * time.Hour

// statusCmd builds `lym gate status`.
func statusCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "status",
		Short:       "show which gate slots are held, by which run and tier, and since when",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to find out why a gate run is waiting or does not reach the farm.
It shows the hub's gate-slot pool: its slot count, whether a run that needs several slots holds the drain, which makes new single-slot runs wait even while a slot is free, and one entry per held slot with its slot number, host, worktree, site, tier, pid and when it was taken.
Its waits list holds this worktree's runs that wait for slots, each with site, pid, start and host, the farm's machine for a run queued on the farm.
Its farm object holds whether a farm listener is live, bind_cause when it could not bind, socket_cause when gate calls cannot reach it, and each connected farm's machine, slots and build_id.
It also holds up, a reason with the way forward when not up, and refused when a second farm was turned away.
A farm that is up adds its slots, its holders with host, worktree, tier, started and expected_seconds, and queue, the count of queued requests.
When the farm reports them, it adds ram_root, its RAM root, with size_mb, free_mb and the bound_mb its caches keep within, as its last queue report read them.
When the farm machine allows disk, it adds disk_root, the disk it keeps files on, with size_mb, free_mb, the bound_mb it keeps within and the held_mb it holds now.
Its alone names any peer's run that has the farm to itself or waits to, and expected_end.
A listener of more than one peer adds others, one entry per further peer with its peer, up and reason.
A farm that takes no run of some language rows adds row_refusals, the cause of each by row, on the farm object or that peer's entry.
The farm object's newest_run is the newest ended farm run of the past day that named its CPUs, on any peer, with its host, started, cpus_allowed and cpus_online.
queued_seconds_last_hour adds up what the hub's ended runs waited for slots in the last hour, on this machine and on farms.
It takes no slot and changes nothing.
Outside every hub it answers in_hub false, since the tiers run unslotted there.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			clihelp.SetExit(cmd.Context(), runStatus(cmd.Context(), cmd.OutOrStdout()))
			return nil
		},
	}
}

// runStatus writes the status of the gate-slot pool of the hub that contains the working directory in ctx.
// It returns the verb's exit code.
func runStatus(ctx context.Context, out io.Writer) int {
	cwd, err := lymcwd.CwdFrom(ctx)
	if err != nil {
		return output.Err(out, fmt.Sprintf("gate status: cannot read the working directory: %v; way forward: re-run the same command", err))
	}
	location, inHub, err := resolveHub(cwd)
	if err != nil {
		return output.Err(out, fmt.Sprintf("gate status: %v; way forward: re-run the same command", err))
	}
	if !inHub {
		return output.Ok(out, gatecore.StatusOutsideHub())
	}

	pool := hubgeom.GateSlots(location)
	limits, err := pool.Limits()
	if err != nil {
		return output.Err(out, fmt.Sprintf("gate status: %v; way forward: take the step it names, then re-run the same command", err))
	}
	holders, err := pool.Holders()
	if err != nil {
		return output.Err(out, fmt.Sprintf("gate status: %v; way forward: re-run the same command", err))
	}
	draining, err := pool.Draining()
	if err != nil {
		return output.Err(out, fmt.Sprintf("gate status: read the drain lock: %v; way forward: re-run the same command", err))
	}

	machine, err := machinename.Name()
	if err != nil {
		return output.Err(out, fmt.Sprintf("gate status: %v", err))
	}
	heldFacts := make([]gatecore.StatusHolder, len(holders))
	for i, holder := range holders {
		heldFacts[i] = gatecore.StatusHolder{Slot: holder.Slot, Worktree: holder.Worktree, Site: holder.Site, Tier: holder.Tier, PID: holder.PID, Started: holder.Started}
	}
	records, err := gateslot.ReadWaits(gateslot.WaitDir(location.AnchorPath()))
	if err != nil {
		return output.Err(out, fmt.Sprintf("gate status: %v; way forward: re-run the same command", err))
	}
	waitFacts := make([]gatecore.StatusWait, len(records))
	for i, wait := range records {
		waitFacts[i] = gatecore.StatusWait{Host: wait.Host, Site: wait.Site, PID: wait.PID, Started: wait.Started}
	}
	farm, err := farmStatus(location)
	if err != nil {
		return output.Err(out, fmt.Sprintf("gate status: read the farm listener's state: %v; way forward: re-run the same command", err))
	}
	now := time.Now()
	runs, err := gateslot.ReadRunRecordsSince(runLogDirOf(location, true), now.Add(-newestFarmRunSpan))
	if err != nil {
		return output.Err(out, fmt.Sprintf("gate status: %v; way forward: re-run the same command", err))
	}
	if newest := newestFarmRun(runs); newest != nil {
		farm["newest_run"] = newest
	}
	status := gatecore.StatusInHub(limits.Slots, draining, gatecore.StatusHeld(heldFacts, machine), gatecore.StatusWaits(waitFacts, machine), farm)
	status["queued_seconds_last_hour"] = int(queuedSince(runs, now.Add(-time.Hour)).Seconds())
	return output.Ok(out, status)
}

// newestFarmRun returns the status object of the run in runs that a farm started last and named its CPUs for.
// It returns nil when there is none.
func newestFarmRun(runs []gateslot.RunRecord) map[string]any {
	var newest gateslot.RunRecord
	for _, run := range runs {
		if run.FarmCPUs.Allowed > 0 && run.Start.After(newest.Start) {
			newest = run
		}
	}
	if newest.Start.IsZero() {
		return nil
	}
	return map[string]any{
		"host": newest.Host, "started": newest.Start.Format(time.RFC3339),
		"cpus_allowed": newest.FarmCPUs.Allowed, "cpus_online": newest.FarmCPUs.Online,
	}
}

// queuedSince returns how long runs waited for their gate slots after since, added up over the runs.
// A carried tier takes no slot, so it counts for nothing.
func queuedSince(runs []gateslot.RunRecord, since time.Time) time.Duration {
	var queued time.Duration
	for _, run := range runs {
		if run.Carried || run.WaitStart.IsZero() {
			continue
		}
		held := run.SlotsHeld
		if held.IsZero() {
			held = run.Start
		}
		from := run.WaitStart
		if from.Before(since) {
			from = since
		}
		queued += max(0, held.Sub(from))
	}
	return queued
}
