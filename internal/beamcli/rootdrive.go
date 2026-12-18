// rootdrive.go holds `lym beam root-drive`, which makes a self-driven beam root-driven again.
// It judges the beam's owners, takes the beam's orch and dobby down, then clears its owner and sets its root-driven mark.

package beamcli

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/battencli"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/orchcli"
	"github.com/spf13/cobra"
)

// rootDriveResult is the envelope of `beam root-drive`.
type rootDriveResult struct {
	Slug string `json:"slug"`
	// Stopped is what the stop of the beam's orch and dobby took down.
	Stopped orchcli.BeamDownReport `json:"stopped"`
	// RootDriven reports that the board write stood: the beam records no owner and carries the root-driven mark.
	RootDriven bool `json:"root_driven"`
	// Driver names the worktree whose dobby and orch drive the beam's tasks once the write stood, `root` for the prime.
	Driver     string `json:"driver,omitempty"`
	WayForward string `json:"way_forward,omitempty"`
}

// rootDriveCmd returns the `beam root-drive` verb.
func rootDriveCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "root-drive <slug>",
		Short:       "make a self-driven beam root-driven again, so the dobby and orch above it drive its tasks",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Makes the self-driven beam <slug> root-driven again, the reverse of
"lym adopt <slug>". It takes the beam's orch and dobby down as "lym beam stop <slug>"
does, then clears the beam's owner on the board and sets its root-driven mark in one
pushed commit. The beam then reads the owner of the worktree above it, and the dobby
and orch of the nearest self-driven worktree above it, the prime's at the top, drive
its tasks and ask its landing, as for a beam "lym beam create" made. Runs in flight
keep going: the dobby above picks them up, and nothing is restarted.

It runs from the hub's prime worktree or from any beam, on the machine that owns the
beam, and refuses, each naming its way forward:
  - root, a task pair, or a slug with no beam pair on this machine
  - an entry the board does not hold as an open beam project
  - a beam that is root-driven already
  - a beam another machine owns
  - a beam whose worktree above reads as owned by another machine, since a
    root-driven beam moves with that worktree
  - a run from the beam's own orch pane, which the stop ends before the board write
A stop that fails leaves the beam self-driven, and "lym beam start <slug>" brings
it back up.

Example:
  lym beam root-drive payments`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			result, err := rootDrive(cmd, args[0])
			return finishVerb(cmd, result, err)
		},
	}
}

// rootDrive makes the beam slug root-driven and returns what it did.
// The beam's orch and dobby go down before the board write,
// so the beam's own dobby never drives its runs beside the dobby above it.
// A nil result is a refusal made before anything was stopped.
func rootDrive(cmd *cobra.Command, slug string) (*rootDriveResult, error) {
	location, err := actingLocation(cmd, "root-drive")
	if err != nil {
		return nil, err
	}
	target, err := resolveBeamTarget(location, slug)
	if err != nil {
		return nil, err
	}
	if target.Slug == "" {
		return nil, fmt.Errorf("lym beam root-drive: %s names the prime, which drives itself; way forward: name a self-driven beam", slug)
	}
	prime, err := battencli.ResolveBattenPrime(location)
	if err != nil {
		return nil, fmt.Errorf("lym beam root-drive: %w", err)
	}
	driver, err := judgeRootDrive(prime, slug)
	if err != nil {
		return nil, err
	}

	inOrchPane, err := orchcli.CallerInOrchPane(target.Location)
	if err != nil {
		return nil, fmt.Errorf("lym beam root-drive: %w", err)
	}
	if inOrchPane {
		return nil, fmt.Errorf("lym beam root-drive: this command runs in the orch pane of %s, which the stop ends before the board write; way forward: run `lym beam root-drive %s` from a shell outside that pane, such as the prime's orch or a terminal", slug, slug)
	}

	result := &rootDriveResult{Slug: slug}
	result.Stopped, err = orchcli.BeamDown(target.Location)
	if err != nil {
		return result, fmt.Errorf("lym beam root-drive: %w; way forward: fix the cause it names, then run `lym beam root-drive %s` again; the beam stays self-driven until then, and `lym beam start %s` brings it back up", err, slug, slug)
	}
	identity, err := boardengine.EnsureIdentity()
	if err != nil {
		return result, fmt.Errorf("lym beam root-drive: read this machine's identity: %w; way forward: fix the cause it names, then run `lym beam root-drive %s` again", err, slug)
	}
	parentOf := func(entry string) (string, error) { return hubgeom.ParentOf(prime, entry) }
	write, err := boardengine.SetOwners(fabriclayout.BoardDir(prime.HubPath), boardengine.OwnerRequest{
		Machine: identity.Name, Identity: identity, Slugs: []string{slug}, RootDrive: true, ParentOf: parentOf,
	})
	if err != nil {
		return result, fmt.Errorf("lym beam root-drive: clear the owner of %s and mark it root-driven: %w; way forward: fix the cause it names, then run `lym beam root-drive %s` again", slug, err, slug)
	}
	if owner, lost := write.Lost[slug]; lost {
		return result, fmt.Errorf("lym beam root-drive: the board reads %s as owned by machine %s after the write, which took the beam or the worktree above it over meanwhile; way forward: run `lym board list` to read the beam's owner, and `lym adopt %s` here to take it back", slug, owner, slug)
	}
	result.RootDriven = true
	result.Driver = driver
	result.WayForward = fmt.Sprintf("the dobby and orch of %s now drive the tasks of %s: run `lym beam start %s` if they are down; `lym adopt %s` and then `lym beam start %s` make the beam self-driven again", driver, slug, driver, slug, slug)
	return result, nil
}

// judgeRootDrive refuses the beam slug unless the board holds it as an open self-driven beam this machine owns.
// It also refuses the beam when another machine owns the worktree above it.
// It returns the worktree whose dobby and orch drive the beam once it is root-driven, `root` for the prime.
// Each refusal names its way forward.
func judgeRootDrive(prime *lymcwd.Location, slug string) (string, error) {
	owners, err := boardengine.ReadOwners(fabriclayout.BoardDir(prime.HubPath))
	if err != nil {
		return "", fmt.Errorf("lym beam root-drive: read the board's owners: %w", err)
	}
	here, err := machinename.ReadIdentity()
	if err != nil {
		return "", fmt.Errorf("lym beam root-drive: read this machine's identity: %w", err)
	}
	if err := boardengine.IdentityRefusal(); err != nil {
		return "", fmt.Errorf("lym beam root-drive: %w", err)
	}
	driver, err := hubgeom.DriverOf(prime, slug)
	if err != nil {
		return "", fmt.Errorf("lym beam root-drive: read the worktree above %s: %w", slug, err)
	}
	if driver == "" {
		driver = rootSlug
	}
	entry := owners.Entries[slug]
	switch {
	case !entry.IsProject || !entry.Beam || entry.Done:
		return "", fmt.Errorf("lym beam root-drive: the board holds no open beam project %s; way forward: run `lym board sync` to bring the board up to date, then run `lym beam root-drive %s` again", slug, slug)
	case entry.RootDriven:
		return "", fmt.Errorf("lym beam root-drive: the beam %s is root-driven already, and the dobby and orch of %s drive its tasks; way forward: none is needed, and `lym adopt %s` makes it self-driven", slug, driver, slug)
	case boardengine.OwnedElsewhere(entry.Owner, owners.Registry, here):
		return "", fmt.Errorf("lym beam root-drive: the beam %s is owned by machine %s; way forward: run `lym beam root-drive %s` on %s, or run `lym adopt %s` here and then `lym beam root-drive %s`", slug, entry.Owner, slug, entry.Owner, slug, slug)
	}

	parentOf := func(entry string) (string, error) { return hubgeom.ParentOf(prime, entry) }
	parent, err := parentOf(slug)
	if err != nil {
		return "", fmt.Errorf("lym beam root-drive: read the parent of %s: %w", slug, err)
	}
	aboveOwner, subject := owners.Prime, boardengine.RootSubject
	if parent != "" {
		if aboveOwner, err = owners.Effective(parent, parentOf); err != nil {
			return "", fmt.Errorf("lym beam root-drive: read the owner of %s: %w", parent, err)
		}
		if subject, err = owners.AdoptSubject(parent, parentOf); err != nil {
			return "", fmt.Errorf("lym beam root-drive: read what adopting %s takes: %w", parent, err)
		}
	}
	if boardengine.OwnedElsewhere(aboveOwner, owners.Registry, here) {
		return "", fmt.Errorf("lym beam root-drive: the worktree above %s is owned by machine %s, and a root-driven beam moves with it, so the beam's pair and runs here would go to that machine; way forward: run `lym adopt %s` here, then `lym beam root-drive %s`", slug, aboveOwner, subject, slug)
	}
	return driver, nil
}
