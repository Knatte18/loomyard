// status.go implements `lym gate status`, a read-only view of the hub's gate-slot pool and farm.
// It shows which slots are held, on which machine, by which run and tier, and since when.
// It also shows what this worktree's runs wait for.

package gatecli

import (
	"context"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/gatecore"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/output"
)

// statusCmd builds `lym gate status`.
func statusCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "status",
		Short:       "show which gate slots are held, by which run and tier, and since when",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `status shows the hub's gate-slot pool: its slot count, whether a run that needs several slots holds the drain, which makes new single-slot runs wait even while a slot is free, and one entry per held slot with its slot number, the host it is on, the holding worktree, site and tier, its pid and when it took the slot.
Its waits list holds this worktree's runs that wait for slots, each with its site, pid, start and host, the farm's machine for a run queued on the farm.
Its farm object holds whether a farm listener is live, bind_cause when it could not bind, socket_cause when gate calls cannot reach it, and each connected farm's machine, slots and build_id.
It also holds up, and when the farm is not up its reason with the way forward, and refused when a second farm was turned away.
A farm that is up adds its slots, its holders with host, worktree, tier, started and expected_seconds, and queue, the count of queued requests.
It adds ram_root, the size_mb and free_mb of the farm's RAM root and the bound_mb its caches keep within, as the farm's last queue report read them, when the farm reports them.
It adds disk_root, the size_mb and free_mb of the disk the farm keeps files on, with the bound_mb the farm keeps within and the held_mb it holds now, when the farm machine allows disk.
A listener of more than one peer adds others, one entry per further peer with its peer, up and reason.
A farm that takes no run of some language rows adds row_refusals, the cause of each by row, on the farm object or that peer's entry.
It takes no slot and changes nothing.
Outside every hub it answers in_hub false, since the tiers run unslotted there.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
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
	return output.Ok(out, gatecore.StatusInHub(limits.Slots, draining, gatecore.StatusHeld(heldFacts, machine), gatecore.StatusWaits(waitFacts, machine), farm))
}
