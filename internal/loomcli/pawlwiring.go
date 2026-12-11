// pawlwiring.go holds the wiring only a pawl run needs: the seams of Beam-Up, Beam-Await and Beam-Down over the hub;
// the drop of the accounts a new beam's beam.yaml forked with;
// the notice of Beam-Up's warnings; the landing re-check Beam-Await runs;
// and the blocker read that backstops the land check.

package loomcli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/battencli"
	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/orchcli"
	"github.com/Knatte18/loomyard/internal/pawlengine"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// pawlProgram is the program name the pawl rows sign their notices to the beam's orch with.
const pawlProgram = "PAWL"

// pawlDeps assembles the seams of the pawl producers for the beam pair at location, whose slug names its project entry.
// Every closure reads or writes on demand and opens nothing at build time, since wire also runs for status and pause.
// The run id is the seed's start time, left empty when the run has no seed yet;
// the producer's constructor refuses that, naming the field.
func pawlDeps(location *lymcwd.Location, slug string) (pawlengine.Deps, error) {
	seed, found, err := shedrun.ReadSeed(location, shedrun.SelfRunID)
	if err != nil {
		return pawlengine.Deps{}, err
	}
	runID := ""
	if found {
		runID = seed.StartedAt
	}

	prime := func() (*lymcwd.Location, error) { return primeOfHub(location) }
	notifyPosted := func(line string) (bool, error) { return orchcli.NotifyOrchAt(location, pawlProgram, line) }
	notify := func(line string) error {
		_, err := notifyPosted(line)
		return err
	}
	return pawlengine.Deps{
		Slug:  slug,
		Paths: hubgeom.PawlPaths(location),
		RunID: runID,
		SetStatus: func(producer string) error {
			board, err := boardengine.OpenHub(location.HubPath)
			if err != nil {
				return err
			}
			return board.SetRunStatus(slug, boardengine.RunStatus("running", producer))
		},
		EntryProducer: func() (string, error) {
			board, err := boardengine.OpenHub(location.HubPath)
			if err != nil {
				return "", err
			}
			task, found, err := board.GetTask(slug)
			if err != nil {
				return "", err
			}
			if !found {
				return "", fmt.Errorf("the board holds no entry %q", slug)
			}
			producer, _ := boardengine.RunStatusProducer(task.Status)
			return producer, nil
		},
		OwnedElsewhere: func() (bool, error) {
			here, err := machinename.ReadIdentity()
			if err != nil {
				return false, err
			}
			registry, err := hubRegistry(location)
			if err != nil {
				return false, err
			}
			owner, _, err := ownerOfSubject(location, slug)
			if err != nil {
				return false, err
			}
			return boardengine.OwnedElsewhere(owner, registry, here), nil
		},
		MarkBeam: func() error {
			hub, err := prime()
			if err != nil {
				return err
			}
			if err := dropForkedAccounts(hub, location, slug); err != nil {
				return err
			}
			_, err = fabricengine.MarkBeam(fabricengine.NewMutations(""), hub, slug)
			return err
		},
		SpawnPush: func() error { return fabricengine.SpawnPairPush(location) },
		RegenerateWorkspace: func() error {
			hub, err := prime()
			if err != nil {
				return err
			}
			_, err = fabricengine.RegenerateHubWorkspace(fabricengine.NewMutations(""), hub)
			return err
		},
		// A root-driven beam runs no dobby or orch of its own: the dobby that drives its tasks asks its landing.
		// StopDobby leaves that dobby running, since it drives the work of the worktree above the beam as well.
		// The beam's ready flag keeps a member from starting in the beam during the landing re-check.
		// StartDobby and DobbyLive act on the driving dobby.
		// StartDobby brings it up only while it is down, so an orch the operator left down above the beam stays down.
		Steps: []pawlengine.Step{{
			Name: "bring up the beam's dobby and orch",
			Run: func() error {
				if rootDriven, err := rootDrivenBeam(prime, slug); err != nil || rootDriven {
					return err
				}
				return runBeamUpStep(func() (orchcli.BeamUpReport, error) {
					return orchcli.BeamUp(location, orchcli.BeamUpOptions{Prepare: false})
				}, notify, slug)
			},
		}},
		StopDobby: func() error {
			hub, err := prime()
			if err != nil {
				return err
			}
			if rootDriven, err := hubgeom.RootDriven(hub, slug); err != nil || rootDriven {
				return err
			}
			return stopBeamDobby(hub, slug)
		},
		StartDobby: func() error {
			hub, err := prime()
			if err != nil {
				return err
			}
			worktree, err := landingDobbyWorktree(hub, slug)
			if err != nil {
				return err
			}
			if worktree != slug {
				geometry, err := hubgeom.DobbyGeometry(hub, worktree)
				if err != nil {
					return err
				}
				if live, err := dobbyengine.Live(geometry); err != nil || live {
					return err
				}
			}
			return orchcli.BeamUpWorktree(hub, worktree)
		},
		StartCommand: func() string {
			hub, err := prime()
			if err != nil {
				logger.Warn("loom: the prime did not resolve, so a notice names the beam's own start", "slug", slug, "error", err)
				return "lym beam start " + slug
			}
			return landingDobbyStartCommand(hub, slug)
		},
		DobbyLive: func() (bool, error) {
			hub, err := prime()
			if err != nil {
				return false, err
			}
			worktree, err := landingDobbyWorktree(hub, slug)
			if err != nil {
				return false, err
			}
			geometry, err := hubgeom.DobbyGeometry(hub, worktree)
			if err != nil {
				return false, err
			}
			return dobbyengine.Live(geometry)
		},
		Recheck: func() ([]string, error) { return pawlRecheck(location, slug) },
		HandOff: func() (string, bool, error) { return raddleHandOff(location, slug) },
		ReadyStands: func() (bool, error) {
			return pawlengine.ReadyFor(loomengine.BeamReadyPath(location), loomengine.BeamReadyLockPath(location), slug)
		},
		StampWake: func(at time.Time) error {
			return shedrun.WriteWakeStamp(shedrun.WakeRecord(location, shedrun.SelfRunID), pawlengine.NameBeamAwait, at)
		},
		Notify: notifyPosted,
		Autonomous: func() bool {
			return stopclass.Decide(stopclass.ActionBeamDrained,
				stopclass.Reading{Level: hubgeom.Autonomy(location, slug), Read: true}) == stopclass.VerdictLym
		},
		HoldsCommits: func() (bool, error) {
			hub, err := prime()
			if err != nil {
				return false, err
			}
			origin, found, err := fabricengine.ReadOriginFor(hub, slug)
			if err != nil {
				return false, err
			}
			if !found {
				return false, fmt.Errorf("the beam %s records no origin", slug)
			}
			beam, err := fabricengine.Open(location)
			if err != nil {
				return false, err
			}
			return beam.HeadHoldsCommitsNotIn("refs/heads/" + origin.ParentBranch)
		},
		WorkRemains: func() (bool, error) {
			hub, err := prime()
			if err != nil {
				return false, err
			}
			blockers, err := battencli.ReadBeamLandBlockers(hub, slug)
			if err != nil {
				return false, err
			}
			return !blockers.Empty(), nil
		},
		Down: func() error {
			_, err := orchcli.BeamDown(location)
			return err
		},
		Now:   time.Now,
		Sleep: sleepContext,
	}, nil
}

// rootDrivenBeam reports whether the local board of the hub prime resolves marks the beam slug root-driven.
func rootDrivenBeam(prime func() (*lymcwd.Location, error), slug string) (bool, error) {
	hub, err := prime()
	if err != nil {
		return false, err
	}
	return hubgeom.RootDriven(hub, slug)
}

// landingDobbyWorktree names the worktree whose dobby asks the landing of the beam slug in the hub of prime:
// the beam's own, or for a root-driven beam the worktree that drives its tasks.
func landingDobbyWorktree(prime *lymcwd.Location, slug string) (string, error) {
	rootDriven, err := hubgeom.RootDriven(prime, slug)
	if err != nil || !rootDriven {
		return slug, err
	}
	driver, err := hubgeom.DriverOf(prime, slug)
	if err != nil || driver != "" {
		return driver, err
	}
	return prime.WorktreeName, nil
}

// landingDobbyStartCommand returns the command that starts the dobby landingDobbyWorktree names for the beam slug:
// `lym beam start root` for the prime's, else `lym beam start <worktree>`.
// A worktree that does not resolve is logged, and the command names the beam itself.
func landingDobbyStartCommand(prime *lymcwd.Location, slug string) string {
	worktree, err := landingDobbyWorktree(prime, slug)
	switch {
	case err != nil:
		logger.Warn("loom: the worktree whose dobby lands the beam did not resolve, so a notice names the beam's own start", "slug", slug, "error", err)
		return "lym beam start " + slug
	case worktree == prime.WorktreeName:
		return "lym beam start root"
	}
	return "lym beam start " + worktree
}

// dropForkedAccounts removes beam.account and beam.task_account from a new beam's worktree beam.yaml.
// It acts on the beam slug at location while the pair is not yet marked a beam,
// and it commits the removal on its records branch.
// Such a pair has its file committed even when no key is left to drop,
// so a removal whose commit failed is committed by the next call.
// A new beam's records branch forks from its parent's, so the file holds the parent's own values of both keys.
// Kept, they would hold the beam on those values, where a beam that sets neither follows the account set above it.
// A marked pair is left as it is, since the keys its file holds are its own.
// A value set in the unmarked pair is dropped as well, since a copy cannot be told from it;
// that can happen only while the setup before the first mark is halted.
// A key the worktree's local file holds is left too: that file wins over the worktree file.
// A pair with no origin record is left to the mark, which refuses it.
func dropForkedAccounts(hub, location *lymcwd.Location, slug string) error {
	origin, found, err := fabricengine.ReadOriginFor(hub, slug)
	if err != nil {
		return err
	}
	if !found || origin.Beam {
		return nil
	}
	anchor := location.AnchorPath()
	worktreeFile := configengine.ConfigFile(anchor, beamsetting.Module)
	var forked []string
	for _, key := range []string{beamsetting.AccountKey, beamsetting.TaskAccountKey} {
		file, err := dobbyengine.OwnAccountFile(configengine.Dirs{Anchor: anchor}, key)
		if err != nil {
			return fmt.Errorf("read where %s is set in the beam %s: %w", configengine.KeyName(beamsetting.Module, key), slug, err)
		}
		if file == worktreeFile {
			forked = append(forked, key)
		}
	}
	if len(forked) > 0 {
		if err := configengine.Unset(fabricengine.ConfigDirs(location), dobbyengine.ConfigSpec(), configengine.LayerWorktree, forked); err != nil {
			return fmt.Errorf("drop the accounts the beam %s forked with: %w", slug, err)
		}
	}
	// Git refuses a commit of a path that matches nothing, as in a beam that holds no beam.yaml.
	present, err := fabricengine.AnchoredPathHasContent(location, configengine.ConfigFileRel(beamsetting.Module))
	if err != nil {
		return fmt.Errorf("look for the beam.yaml of the beam %s: %w", slug, err)
	}
	if !present {
		return nil
	}
	// The subject names the file's state and no removal, since this call may have removed nothing.
	subject := fmt.Sprintf("loom: commit the beam.yaml of the new beam %s without the accounts it forked with", slug)
	if _, _, err := fabricengine.CommitRecordsPaths(fabricengine.NewMutations(""), fabricengine.RecordsWorktree(location), location.AnchorRel,
		[]string{configengine.ConfigFileRel(beamsetting.Module)}, subject, fabricengine.SyncOptions{}); err != nil {
		return fmt.Errorf("commit the drop of the accounts the beam %s forked with: %w", slug, err)
	}
	return nil
}

// runBeamUpStep brings the beam slug up through beamUp and surfaces the warnings of its report through notify.
// An error from beamUp is returned and halts the row; the warnings never do.
func runBeamUpStep(beamUp func() (orchcli.BeamUpReport, error), notify func(line string) error, slug string) error {
	report, err := beamUp()
	if err != nil {
		return err
	}
	surfaceBeamUpWarnings(notify, slug, report.Warnings)
	return nil
}

// surfaceBeamUpWarnings logs each warning the bring-up of the beam slug reported.
// It posts them through notify as one notice to the beam's orch.
// A dobby that did not start or a missing overview then reaches the operator without halting the row.
// A notice that cannot be posted is logged, since the warnings are already in the log.
func surfaceBeamUpWarnings(notify func(line string) error, slug string, warnings []string) {
	line := beamUpWarningLine(slug, warnings)
	if line == "" {
		return
	}
	for _, warning := range warnings {
		logger.Warn("loom: Beam-Up brought the beam up with a warning", "slug", slug, "warning", warning)
	}
	if err := notify(line); err != nil {
		logger.Warn("loom: Beam-Up could not post its warnings to the beam's orch", "slug", slug, "cause", err)
	}
}

// beamUpWarningLine returns the notice of the warnings the bring-up of the beam slug reported.
// It returns the empty string when there are none.
func beamUpWarningLine(slug string, warnings []string) string {
	if len(warnings) == 0 {
		return ""
	}
	return fmt.Sprintf("Beam-Up brought the beam %s up with warnings: %s", slug, strings.Join(warnings, "; "))
}

// openLandRequestWatch returns a channel that delivers a value whenever the land request changes.
// It returns nil when no watch can be opened, which leaves Beam-Await on its timer.
// The directory is created when absent, since Beam-Await may start before the beam's dobby has made it.
// The watcher lives until the process ends.
func openLandRequestWatch(paths pawlengine.Paths) <-chan struct{} {
	dir := filepath.Dir(paths.LandRequest)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		logger.Warn("loom: the land request directory could not be created, so Beam-Await polls", "dir", dir, "error", err)
		return nil
	}
	changed, _ := watchFileChanges(paths.LandRequest, "Beam-Await")
	return changed
}

// ownerOfSubject returns the owner machine the board entry slug reads as, from the local board.
// It also returns the subject that `lym adopt` takes to move the entry.
// An empty slug is the root: its owner is the prime owner and its subject the root's.
func ownerOfSubject(location *lymcwd.Location, slug string) (owner, subject string, err error) {
	prime, err := primeOfHub(location)
	if err != nil {
		return "", "", err
	}
	owners, err := boardengine.ReadOwners(fabriclayout.BoardDir(location.HubPath))
	if err != nil {
		return "", "", err
	}
	if slug == "" {
		return owners.Prime, boardengine.RootSubject, nil
	}
	parentOf := func(entry string) (string, error) { return hubgeom.ParentOf(prime, entry) }
	if owner, err = owners.Effective(slug, parentOf); err != nil {
		return "", "", err
	}
	subject, err = owners.AdoptSubject(slug, parentOf)
	return owner, subject, err
}

// hubRegistry reads the machine registry the hub's local board records.
func hubRegistry(location *lymcwd.Location) (boardengine.Registry, error) {
	owners, err := boardengine.ReadOwners(fabriclayout.BoardDir(location.HubPath))
	if err != nil {
		return nil, err
	}
	return owners.Registry, nil
}

// pawlRecheck reads what the landing re-check judges for the beam slug at location.
// These are the members and pairs working under the beam, the beam's owner, the parent's owner and the ready record.
// It returns the lines naming each failed check, empty when the beam may land.
func pawlRecheck(location *lymcwd.Location, slug string) ([]string, error) {
	here, err := machinename.ReadIdentity()
	if err != nil {
		return nil, err
	}
	registry, err := hubRegistry(location)
	if err != nil {
		return nil, err
	}
	prime, err := primeOfHub(location)
	if err != nil {
		return nil, err
	}
	blockers, err := battencli.ReadBeamLandBlockers(prime, slug)
	if err != nil {
		return nil, err
	}
	refusal := battencli.BeamLandRefusal(prime, slug)
	beamOwner, beamSubject, err := ownerOfSubject(location, slug)
	if err != nil {
		return nil, err
	}
	parent, err := hubgeom.ParentOf(prime, slug)
	if err != nil {
		return nil, err
	}
	parentOwner, parentSubject, err := ownerOfSubject(location, parent)
	if err != nil {
		return nil, err
	}
	ready, err := pawlengine.ReadyFor(loomengine.BeamReadyPath(location), loomengine.BeamReadyLockPath(location), slug)
	if err != nil {
		return nil, err
	}
	return pawlRecheckLines(slug, ready, blockers, refusal, registry, here, beamOwner, beamSubject, parentOwner, parentSubject), nil
}

// pawlRecheckLines words the failed landing re-check of the beam slug as lines, empty when every check passes.
// Each way forward in a refusal is a line of its own; without a refusal, remaining work under the beam is one line.
// A beam this machine does not own names `lym adopt <beamSubject>`.
// That subject is the beam itself, or what a root-driven beam moves with.
// A parent another machine owns names `lym adopt <parentSubject>`, where the subject is `root` for the prime.
// A beam not flagged ready names `lym beam ready <slug>`.
func pawlRecheckLines(slug string, ready bool, blockers battencli.BeamLandBlockers, refusal error, registry boardengine.Registry, here machinename.Identity, beamOwner, beamSubject, parentOwner, parentSubject string) []string {
	var lines []string
	switch {
	case refusal != nil:
		lines = append(lines, refusalWays(refusal)...)
	case !blockers.Empty():
		lines = append(lines, fmt.Sprintf("work remains under the beam %s; run `lym beam land %s` again once it is gone", slug, slug))
	}
	if boardengine.OwnedElsewhere(beamOwner, registry, here) {
		lines = append(lines, fmt.Sprintf("the beam %s is owned by %s, not this machine (%s): run `lym adopt %s` to take it", slug, beamOwner, here.Name, beamSubject))
	}
	if boardengine.OwnedElsewhere(parentOwner, registry, here) {
		lines = append(lines, fmt.Sprintf("the beam's parent is owned by %s, not this machine (%s): run `lym adopt %s` to take it", parentOwner, here.Name, parentSubject))
	}
	if !ready {
		lines = append(lines, fmt.Sprintf("the beam %s is not flagged ready to merge: run `lym beam ready %s` to flag it", slug, slug))
	}
	return lines
}

// refusalWays splits the text of a land refusal into the ways forward it names, one string per way.
// A text that names no way forward is returned whole, as one string.
func refusalWays(refusal error) []string {
	text := refusal.Error()
	if _, ways, found := strings.Cut(text, "way forward: "); found {
		return strings.Split(ways, "; ")
	}
	return []string{text}
}

// pawlLandBlockers returns a function that reads the blockers of the beam slug for the land check.
// The blockers are the open members and the local pairs forked from the beam slug, read from the hub of prime.
func pawlLandBlockers(prime *lymcwd.Location, slug string) func() ([]landingshed.LandBlocker, error) {
	return func() ([]landingshed.LandBlocker, error) {
		found, err := battencli.ReadBeamLandBlockers(prime, slug)
		if err != nil {
			return nil, err
		}
		var blockers []landingshed.LandBlocker
		for _, member := range found.Members {
			blockers = append(blockers, landingshed.LandBlocker{Slug: member.Slug, HasPair: member.HasPair, Running: member.Running})
		}
		for _, pair := range found.ChildPairs {
			blockers = append(blockers, landingshed.LandBlocker{Slug: pair, Pair: true})
		}
		return blockers, nil
	}
}

// stopBeamDobby ends the dobby of the beam slug when its lock reads held.
// It ends the dobby through its `RoleDobby` record alone, so no other process of the beam is signalled.
func stopBeamDobby(prime *lymcwd.Location, slug string) error {
	geometry, err := hubgeom.DobbyGeometry(prime, slug)
	if err != nil {
		return err
	}
	live, err := dobbyengine.Live(geometry)
	if err != nil || !live {
		return err
	}
	_, err = runproc.EndRole(fabriclayout.RunProcDir(prime.HubPath), slug, runproc.RoleDobby, os.Getpid())
	return err
}

// beamParentWorktree returns the name of the parent worktree the beam slug records in its origin record.
// It returns the prime's name when the record names no parent worktree.
func beamParentWorktree(prime *lymcwd.Location, slug string) (string, error) {
	origin, found, err := fabricengine.ReadOriginFor(prime, slug)
	if err != nil {
		return "", err
	}
	if found && origin.ParentWorktree != "" {
		return origin.ParentWorktree, nil
	}
	return fabricengine.PrimeName(prime)
}
