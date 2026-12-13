// handlerfacts.go gathers the facts the broker's rules read from reed, fabric, shuttle's config and the run directories.

package strandbroker

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
	"github.com/Knatte18/loomyard/internal/tenting"
)

// facts gathers everything the rules read besides the request, the peer and the program claim.
// It reads the prime's reed server and identity records, and the hub's worktrees with their parents.
// It also reads the tenting switch and tenter, the registered provider engines and the brokered runs of this hub.
func (h *Handler) facts() (Facts, error) {
	prime, err := h.primeLocation()
	if err != nil {
		return Facts{}, err
	}
	engine, _, err := h.deps.Wire(prime)
	if err != nil {
		return Facts{}, fmt.Errorf("strand broker: wire the prime's reed engine: %w", err)
	}
	serverPanes, err := engine.ListServerPanes()
	if err != nil {
		return Facts{}, fmt.Errorf("strand broker: list the panes of reed's server: %w", err)
	}
	socket := reedengine.ServerSocketPath(engine.Socket())
	identities, err := reedengine.ScanStrandIdentities(socket)
	if err != nil {
		return Facts{}, err
	}
	worktrees, err := h.hubWorktrees(prime)
	if err != nil {
		return Facts{}, err
	}
	cfg, err := h.shuttleConfig(prime)
	if err != nil {
		return Facts{}, shuttleengine.TentingUnreadable(err)
	}
	runs, err := h.brokeredRuns()
	if err != nil {
		return Facts{}, err
	}
	facts := Facts{
		Tenting:         cfg.Tenting,
		TenterFound:     tenting.Look() != "",
		TenterAbsence:   tenting.Absence(),
		TentingKeyName:  configengine.KeyName(shuttleengine.ConfigSpec().Name, shuttleengine.TentingKey),
		ProviderEngines: shuttleengines.Names(),
		Socket:          socket,
		Records:         recordsOf(identities, worktrees),
		Worktrees:       worktrees,
		Runs:            runs,
	}
	for _, binding := range serverPanes.Bindings() {
		facts.Panes = append(facts.Panes, Pane{ID: binding.PaneID, PID: binding.PanePID})
	}
	return facts, nil
}

// shuttleConfig loads the shuttle config of the worktree at location.
func (h *Handler) shuttleConfig(location *lymcwd.Location) (shuttleengine.Config, error) {
	return shuttleengine.LoadConfig(fabricengine.ConfigDirs(location), shuttleengine.ConfigSpec().Name)
}

// shuttleRunRoot answers the directory under which shuttle creates the run directories of the worktree.
func (h *Handler) shuttleRunRoot(worktree Worktree) (string, error) {
	location, err := lymcwd.NamedWorktree(h.deps.HubPath, worktree.Name)
	if err != nil {
		return "", err
	}
	cfg, err := h.shuttleConfig(location)
	if err != nil {
		return "", err
	}
	return shuttleengine.RunDirRoot(cfg, location.AnchorPath()), nil
}

// hubWorktrees lists the hub's present worktrees, each non-prime one with the parent its origin record names.
// A worktree whose origin record cannot be read keeps no parent, so no orchestrator's scope reaches it.
func (h *Handler) hubWorktrees(prime *lymcwd.Location) ([]Worktree, error) {
	entries, err := fabricengine.List(prime.AnchorPath())
	if err != nil {
		return nil, fmt.Errorf("strand broker: list the hub's worktrees: %w", err)
	}
	var worktrees []Worktree
	for _, entry := range entries {
		if entry.Prunable || fabriclayout.InWorktreeStaging(entry.Path) {
			continue
		}
		path := filepath.Clean(filepath.FromSlash(entry.Path))
		if _, err := os.Stat(path); err != nil {
			continue
		}
		worktree := Worktree{Name: filepath.Base(path), Path: path}
		if !entry.Main {
			worktree.Slug = worktree.Name
			origin, found, err := fabricengine.ReadOriginFor(prime, worktree.Slug)
			if err != nil {
				logger.Warn("strand broker: a worktree's origin record could not be read, so no orchestrator parents it",
					"worktree", worktree.Name, "error", err)
			} else if found {
				worktree.Parent, worktree.Beam = origin.ParentWorktree, origin.Beam
			}
		}
		worktrees = append(worktrees, worktree)
	}
	return worktrees, nil
}

// recordsOf converts the identity records to the broker's Record, naming each record's worktree by its root.
// A record's worktree is the anchor of the engine that added the strand, which may lie below the worktree's root.
func recordsOf(identities []reedengine.StrandIdentity, worktrees []Worktree) []Record {
	records := make([]Record, 0, len(identities))
	for _, identity := range identities {
		record := Record{
			GUID: identity.GUID, Name: identity.Name, Worktree: rootOfAnchor(identity.Worktree, worktrees),
			Starter: identity.Starter, Socket: identity.Socket, Driver: loomengine.IsDriverStrand(identity.Name),
		}
		if identity.Binding != nil {
			record.PaneID, record.PanePID = identity.Binding.PaneID, identity.Binding.PanePID
		}
		records = append(records, record)
	}
	return records
}

// rootOfAnchor answers the root of the worktree that holds anchor, or anchor itself when none does.
func rootOfAnchor(anchor string, worktrees []Worktree) string {
	for _, worktree := range worktrees {
		relative, err := filepath.Rel(worktree.Path, anchor)
		if err == nil && filepath.IsLocal(relative) {
			return worktree.Path
		}
	}
	return anchor
}

// brokeredRuns reads every run of this hub under the broker run directory.
// Each comes with its result, its strand and whether its runner lives.
// A directory written for another hub's daemon is left out.
// So is one with no readable request, result or strand record, or no listable runner records.
func (h *Handler) brokeredRuns() ([]BrokeredRun, error) {
	root, err := RunDir("")
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(root)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("strand broker: list the broker run directory %s: %w", root, err)
	}
	var runs []BrokeredRun
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		dir := filepath.Join(root, entry.Name())
		request, _, err := ReadRunRequest(dir)
		if err != nil || request.Hub != h.deps.HubPath {
			continue
		}
		run := BrokeredRun{
			ID: entry.Name(), Kind: request.Kind, Target: request.Worktree, Attempt: request.Attempt, Starter: request.Starter,
			Envelope: request.Envelope,
		}
		if request.Spec != nil {
			run.OutputFiles = request.Spec.OutputFiles
		}
		// Liveness is read before the result: a runner writes its result before it exits,
		// so a runner read as gone here has its result there to read below.
		run.RunnerLive, err = h.runnerLive(request.Owner, dir)
		if err != nil {
			logger.Warn("strand broker: a run's runner records could not be listed, so the run is left out", "run", entry.Name(), "error", err)
			continue
		}
		result, found, err := ReadRunResult(dir)
		if err != nil {
			logger.Warn("strand broker: a run's result could not be read, so the run is left out", "run", entry.Name(), "error", err)
			continue
		}
		if found {
			run.Result = &result
		}
		run.Strand, _, err = ReadRunStrand(dir)
		if err != nil {
			logger.Warn("strand broker: a run's strand could not be read, so the run is left out", "run", entry.Name(), "error", err)
			continue
		}
		runs = append(runs, run)
	}
	return runs, nil
}

// runnerLive reports whether a live runner record under owner names the run directory dir.
func (h *Handler) runnerLive(owner, dir string) (bool, error) {
	records, err := runproc.List(fabriclayout.RunProcDir(h.deps.HubPath), owner)
	if err != nil {
		return false, fmt.Errorf("strand broker: list the processes of %s: %w", owner, err)
	}
	for _, record := range records {
		if record.Role == runproc.RoleBrokerRunner && slices.Contains(record.Argv, dir) {
			return true, nil
		}
	}
	return false, nil
}
