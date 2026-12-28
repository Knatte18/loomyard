// deps.go fills adoptDeps over a real hub: the Bolt pull, the adopt write, the pair add, the takeover of a run,
// the catch-up, the deploy, the workspace, the adopt check, the beam steps,
// and the reads of whether an orch is live and whether a landing holds a beam.

package adoptcli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/battencli"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/orchcli"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
)

// hubDepsAs fills adoptDeps over the hub the prime belongs to, with the machine's name read through machine,
// so two clones of one host can stand for two machines.
// The identity carries the machine file's id only while machine names the machine's own name.
// Its HoldCheck runs the adopt check with the gate's output on the terminal and brings no subject up,
// and its BeamUp refuses under a test binary, which must start no session or process.
func hubDepsAs(prime *lymcwd.Location, machine func() (string, error)) (adoptDeps, error) {
	identity := func() (machinename.Identity, error) {
		name, err := machine()
		if err != nil {
			return machinename.Identity{}, err
		}
		own, err := machinename.ReadIdentity()
		if err != nil {
			return machinename.Identity{}, err
		}
		if own.Name != name {
			return machinename.Identity{Name: name}, nil
		}
		return own, nil
	}

	config, err := fabricengine.LoadConfig(fabricengine.ConfigDirs(prime))
	if err != nil {
		return adoptDeps{}, err
	}
	topology := fabricengine.NewTopology(config)
	boardDir := fabriclayout.BoardDir(prime.HubPath)

	return adoptDeps{
		Machine:    machine,
		Identity:   identity,
		ReadOwners: func() (boardengine.Owners, error) { return boardengine.ReadOwners(boardDir) },
		PullBolt:   func() error { return boardengine.PullBolt(context.Background(), boardDir) },
		ParentOf: func(slug string) (string, error) {
			return hubgeom.ParentOf(prime, slug)
		},
		RunRecord: func(slug string) (shedengine.Status, bool, error) {
			return readStatus(shedrun.StatusFile(prime, slug))
		},
		OriginRun: func(slug, parent string) (shedengine.Status, bool, error) {
			data, at, found, err := fabricengine.OriginParentRunStatus(prime, slug, parent)
			if err != nil || !found {
				return shedengine.Status{}, false, err
			}
			status, err := shedengine.ParseStatusTolerant(data)
			if err != nil {
				return shedengine.Status{}, false, fmt.Errorf("parse %s: %w", at, err)
			}
			return status, true, nil
		},
		LocalPair:      func(slug string) bool { return pairStands(prime, slug) },
		AddPair:        func(slug string) error { return addOrCompletePair(topology, prime, slug) },
		ResolveAccount: func(slug string) error { return battencli.CheckWorktreeAccount(prime, slug, false) },
		WriteAdopt: func(req boardengine.AdoptRequest) (boardengine.AdoptWrite, error) {
			own, err := boardengine.EnsureIdentity()
			if err != nil {
				return boardengine.AdoptWrite{}, err
			}
			// Only the machine's own name registers the machine, never another name a test stands for it.
			if req.Machine == own.Name {
				req.Identity = own
			}
			return boardengine.WriteAdopt(boardDir, req)
		},
		TakeOver: func(slug, subject string) (fabriclayout.TakeOverResult, error) {
			return takeOverRun(prime, machine, slug, subject)
		},
		CatchUp: func() error {
			report, err := dobbyengine.CatchUp(battencli.HubCatchUp(context.Background(), prime, func() ([]string, error) { return battencli.HubRunSlugs(prime, battencli.NewDobbyParents(prime)) }))
			battencli.TellDetachedRuns(prime, report.Detached)
			return err
		},
		MoveInProgress: func(worktree string) (string, bool, error) {
			if worktree == "" {
				worktree = prime.WorktreeName
			}
			pair, err := lymcwd.NamedWorktree(prime.HubPath, worktree)
			if err != nil {
				return "", false, err
			}
			return fabricengine.MoveInProgress(worktree, fabricengine.RecordsWorktreePath(pair, worktree))
		},
		DeployState: func() (deployState, error) { return readDeployState(prime, runningLymBuild) },
		RunDeploy:   func(command string) (string, error) { return runAdoptDeploy(prime, command) },
		Workspace: func() error {
			_, err := fabricengine.RegenerateHubWorkspace(fabricengine.NewMutations(prime.HubPath), prime)
			return err
		},
		HoldCheck: func(first string, noOrch bool) (holdCheckResult, error) {
			check, err := hubHoldCheckDeps(prime, os.Stdout, noOrch)
			if err != nil {
				return holdCheckResult{}, err
			}
			check.BeamUp = nil
			return runHoldCheck(context.Background(), check, first)
		},
		BeamUp: func(worktree string, noOrch bool) (orchcli.BeamUpReport, error) {
			if testing.Testing() {
				return orchcli.BeamUpReport{}, errors.New("the beam steps start a tmux session and detached processes, which a test binary must not")
			}
			location, err := lymcwd.ResolveWorktree(fabricengine.WorktreePath(prime, worktree))
			if err != nil {
				return orchcli.BeamUpReport{}, err
			}
			here, err := machine()
			if err != nil {
				return orchcli.BeamUpReport{}, err
			}
			return orchcli.BeamUp(location, orchcli.BeamUpOptions{Here: here, SkipOrch: noOrch})
		},
		OrchLive: func(worktree string) (bool, error) {
			location, err := lymcwd.ResolveWorktree(fabricengine.WorktreePath(prime, worktree))
			if err != nil {
				return false, err
			}
			return orchcli.OrchLive(location)
		},
		LandingHeld: func(slug string) (bool, error) {
			// The owners carry no run status, which this answer needs.
			tasks, err := boardengine.ReadTasks(boardDir)
			if err != nil {
				return false, err
			}
			for _, task := range tasks {
				if task.Slug == slug {
					return boardengine.RunHolds(task), nil
				}
			}
			return false, nil
		},
		PrimeName: prime.WorktreeName,
		HubPath:   prime.HubPath,
		Now:       time.Now,
	}, nil
}

// isDirectory reports whether a directory stands at path.
func isDirectory(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// pairStands reports whether slug's pair is whole in the hub of prime: both worktrees stand and every link is in place.
func pairStands(prime *lymcwd.Location, slug string) bool {
	if !isDirectory(fabricengine.WorktreePath(prime, slug)) || !isDirectory(fabricengine.RecordsWorktreePath(prime, slug)) {
		return false
	}
	pair, err := lymcwd.NamedWorktree(prime.HubPath, slug)
	if err != nil {
		return false
	}
	linked, err := fabricengine.AllJunctionsWiredHere(pair)
	return err == nil && linked
}

// addOrCompletePair makes slug's pair whole in the hub of prime.
// It completes a pair whose code worktree stands, as an add that was cut short leaves it, and adds any other.
func addOrCompletePair(topology *fabricengine.Topology, prime *lymcwd.Location, slug string) error {
	if isDirectory(fabricengine.WorktreePath(prime, slug)) {
		result, err := topology.ReconcilePair(prime, slug)
		if err != nil {
			return halfPairError(slug, err)
		}
		// A directory that is no worktree is reported as no pair, and the add judges it.
		if len(result.Pairs) > 0 {
			pair := result.Pairs[0]
			if pair.Error != "" {
				return unrepairedPairError(prime, slug, errors.New(pair.Error))
			}
			if !pairStands(prime, slug) {
				return halfPairError(slug, errors.New(pair.Detail))
			}
			return nil
		}
	}
	_, err := topology.Add(prime, slug, fabricengine.AddOptions{})
	return err
}

// unrepairedPairError words the failed repair cause of slug's half-made pair in the hub of prime.
// A killed add can leave a staging worktree that holds the records branch.
// The error then names the command that removes that worktree.
// Otherwise it names the command that clears the pair.
func unrepairedPairError(prime *lymcwd.Location, slug string, cause error) error {
	repository, err := fabricengine.RecordsRepoRoot(prime)
	if err != nil {
		return halfPairError(slug, errors.Join(cause, err))
	}
	entries, err := fabricengine.List(repository)
	if err != nil {
		return halfPairError(slug, errors.Join(cause, err))
	}
	name := filepath.Base(fabricengine.RecordsWorktreePath(prime, slug))
	leftover := slices.IndexFunc(entries, func(entry fabriclayout.WorktreeEntry) bool {
		return fabriclayout.InWorktreeStaging(entry.Path) && filepath.Base(filepath.FromSlash(entry.Path)) == name
	})
	if leftover < 0 {
		return halfPairError(slug, cause)
	}
	return fmt.Errorf("the pair stands half-made and was not completed: %w; an add that was killed left the staging worktree %s, which holds the records branch; only when no `lym` command is making the pair, remove it with `git -C \"%s\" worktree remove --force --force \"%s\"`",
		cause, entries[leftover].Path, repository, entries[leftover].Path)
}

// halfPairError words the failure cause of completing slug's half-made pair, with the command that clears the pair.
func halfPairError(slug string, cause error) error {
	return fmt.Errorf("the pair stands half-made and was not completed: %w; fix what it names, or remove the half pair with `lym fabric remove --force %s`, which also discards uncommitted changes in it", cause, slug)
}

// takeOverRun moves the run slug, with subject the adopt subject that moves it, to the machine named by machine.
func takeOverRun(prime *lymcwd.Location, machine func() (string, error), slug, subject string) (fabriclayout.TakeOverResult, error) {
	name, err := machine()
	if err != nil {
		return fabriclayout.TakeOverResult{}, err
	}
	pair, err := lymcwd.NamedWorktree(prime.HubPath, slug)
	if err != nil {
		return fabriclayout.TakeOverResult{}, err
	}
	parentSlug, err := hubgeom.ParentOf(prime, slug)
	if err != nil {
		return fabriclayout.TakeOverResult{}, err
	}
	var parent *lymcwd.Location
	if parentSlug != "" {
		if parent, err = lymcwd.NamedWorktree(prime.HubPath, parentSlug); err != nil {
			return fabriclayout.TakeOverResult{}, err
		}
	}
	return fabricengine.TakeOverRun(prime, fabricengine.TakeOverRequest{
		Slug: slug, Subject: subject, Machine: name, Pair: pair, Parent: parent, At: time.Now(),
	})
}

// hubArchiveDeps fills archiveDeps over the hub the prime belongs to.
// In the archives it reads, `root` names the prime's pair.
func hubArchiveDeps(prime *lymcwd.Location) (archiveDeps, error) {
	config, err := fabricengine.LoadConfig(fabricengine.ConfigDirs(prime))
	if err != nil {
		return archiveDeps{}, err
	}
	topology := fabricengine.NewTopology(config)
	boardDir := fabriclayout.BoardDir(prime.HubPath)
	return archiveDeps{
		ReadOwners: func() (boardengine.Owners, error) { return boardengine.ReadOwners(boardDir) },
		ParentOf:   func(slug string) (string, error) { return hubgeom.ParentOf(prime, slug) },
		ReadArchives: func(keep func(slug string) bool) ([]fabriclayout.OwnerArchive, error) {
			return topology.ReadOwnerArchives(prime, boardengine.RootSubject, keep)
		},
	}, nil
}

// readStatus reads the status file at path, reporting false when it does not exist.
func readStatus(path string) (shedengine.Status, bool, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return shedengine.Status{}, false, nil
	}
	if err != nil {
		return shedengine.Status{}, false, err
	}
	status, err := shedengine.ParseStatusTolerant(data)
	if err != nil {
		return shedengine.Status{}, false, fmt.Errorf("decode %s: %w", path, err)
	}
	return status, true, nil
}

// suiteLogName is the file the adopt check's gate writes its output to.
const suiteLogName = "suite.log"
