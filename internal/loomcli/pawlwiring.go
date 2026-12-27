// pawlwiring.go holds the wiring only a pawl run needs: the seams of Beam-Up, Beam-Await and Beam-Down over the hub;
// the settings a new beam's beam.yaml starts with; the notice of Beam-Up's warnings;
// the landing re-check of Beam-Await; and the blocker read that backstops the land check.

package loomcli

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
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
	"github.com/Knatte18/loomyard/internal/loomcore"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/orchcli"
	"github.com/Knatte18/loomyard/internal/pawlengine"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/slackcli"
	"github.com/Knatte18/loomyard/internal/slackengine"
	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

// pawlProgram is the program name that signs a pawl notice to the beam's orch.
const pawlProgram = "PAWL"

// pawlDeps assembles the seams of the pawl producers for the beam pair at location, whose slug names its project entry.
// No seam's closure may open anything at build time, since status and pause build the seams too.
// The run id is the seed's start time, left empty when the run has no seed yet.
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
			tellMoved := watchAwayOfOtherOrchs(hub, slug)
			if err := writeNewBeamSettings(hub, location, slug); err != nil {
				return err
			}
			if _, err := fabricengine.MarkBeam(fabricengine.NewMutations(""), hub, slug); err != nil {
				return err
			}
			// The pair is marked, so those below it follow it already, and a later call would see no change.
			defer tellMoved()
			return setMissedLevel(hub, location, slug)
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
				return loomcore.BeamStartCommand(slug)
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
			return beam.HeadHoldsCommitsNotIn(loomcore.LocalBranchRef(origin.ParentBranch))
		},
		WorkRemains: func() (bool, error) {
			hub, err := prime()
			if err != nil {
				return false, err
			}
			blockers, err := battencli.ReadBeamLandBlockers(hub, slug)
			if err != nil || !blockers.Empty() {
				return err == nil, err
			}
			return goalWorkGoes(hub, slug)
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
	if err != nil {
		return slug, err
	}
	driver := ""
	if rootDriven {
		if driver, err = hubgeom.DriverOf(prime, slug); err != nil {
			return driver, err
		}
	}
	return loomcore.LandingDobbyWorktree(slug, rootDriven, driver, prime.WorktreeName), nil
}

// landingDobbyStartCommand returns the command that starts the dobby asking the landing of the beam slug.
// For the prime's dobby it is `lym beam start root`.
// A worktree that does not resolve is logged, and the command names the beam itself.
func landingDobbyStartCommand(prime *lymcwd.Location, slug string) string {
	worktree, err := landingDobbyWorktree(prime, slug)
	if err != nil {
		logger.Warn("loom: the worktree whose dobby lands the beam did not resolve, so a notice names the beam's own start", "slug", slug, "error", err)
		return loomcore.BeamStartCommand(slug)
	}
	return loomcore.LandingDobbyStartCommand(worktree, prime.WorktreeName)
}

// writeNewBeamSettings gives a new beam's tracked beam.yaml the settings a beam starts with, and commits the file.
// It sets beam.pull_request to off, whatever value the file forked with.
// It removes the beam.account, beam.task_account and beam.autonomy the file forked with.
// It removes the away an earlier beam of the same slug left, so the new beam inherits it.
// A self-driven beam whose project's work under an approved goal goes on gets auto and away of the approved level.
// It acts on the beam slug at location only while the pair has an origin record and is not yet marked a beam.
// A value set in the unmarked pair is replaced as well.
// A key the worktree's local file holds is left, and wins over the tracked file.
func writeNewBeamSettings(hub, location *lymcwd.Location, slug string) error {
	origin, found, err := fabricengine.ReadOriginFor(hub, slug)
	if err != nil {
		return err
	}
	if !found || origin.Beam {
		return nil
	}
	away, orch, err := hubgeom.OrchAway(hub.HubPath, slug)
	if err != nil {
		return err
	}
	if err := away.Drop(orch); err != nil {
		return fmt.Errorf("drop the away an earlier beam %s left: %w", slug, err)
	}
	anchor := location.AnchorPath()
	worktreeFile := configengine.ConfigFile(anchor, beamsetting.Module)
	var forked []string
	for _, key := range []string{beamsetting.AccountKey, beamsetting.TaskAccountKey, beamsetting.AutonomyKey} {
		file, err := dobbyengine.OwnSettingFile(configengine.Dirs{Anchor: anchor}, key)
		if err != nil {
			return fmt.Errorf("read where %s is set in the beam %s: %w", configengine.KeyName(beamsetting.Module, key), slug, err)
		}
		if file == worktreeFile {
			forked = append(forked, key)
		}
	}
	if len(forked) > 0 {
		if err := configengine.Unset(fabricengine.ConfigDirs(location), dobbyengine.ConfigSpec(), configengine.LayerWorktree, forked); err != nil {
			return fmt.Errorf("drop the accounts and autonomy level the beam %s forked with: %w", slug, err)
		}
	}
	level, err := selfDrivenGoalLevel(hub, slug)
	if err != nil {
		return fmt.Errorf("read whether the beam %s works under an approved goal: %w", slug, err)
	}
	settings := []yamlengine.KV{{Key: beamsetting.PullRequestKey, Value: beamsetting.PullRequestOff}}
	return writeStartSettings(hub, location, slug, settings, level)
}

// watchAwayOfOtherOrchs returns a function that mails the orchs of hub the operator has since left or gone away from.
// The comparison is with the state at the time of this call, and the orch of the beam slug gets no mail.
// A read that fails is logged, and nobody is then mailed.
func watchAwayOfOtherOrchs(hub *lymcwd.Location, slug string) (tell func()) {
	warn := func(err error) {
		logger.Warn("loom: the orchs that follow the new beam are not told whether the operator is away", "slug", slug, "error", err)
	}
	record, own, err := hubgeom.OrchAway(hub.HubPath, slug)
	if err != nil {
		warn(err)
		return func() {}
	}
	before, err := record.AwayOrchs()
	if err != nil {
		warn(err)
		return func() {}
	}
	return func() {
		after, err := record.AwayOrchs()
		if err != nil {
			warn(err)
			return
		}
		var changes slackengine.AwayChanges
		for _, orch := range slices.Concat(before, after) {
			if slices.Contains(before, orch) == slices.Contains(after, orch) {
				continue
			}
			away, err := record.Read(orch)
			if err != nil {
				warn(err)
				return
			}
			changes = append(changes, slackengine.AwayChange{Orch: orch, Away: away})
		}
		changes.TellOthers(own, slackcli.NoticePoster(hub))
	}
}

// setMissedLevel gives the beam slug at location auto and away of the level its goal was approved at.
// It does so only while the board of hub reads the work under an approved goal as going on.
// A beam whose files set auto, or whose work under the goal is recorded, is left as it is.
// It covers a board write that came after the beam's start settings were written.
func setMissedLevel(hub, location *lymcwd.Location, slug string) error {
	level, err := selfDrivenGoalLevel(hub, slug)
	if err != nil {
		return fmt.Errorf("read whether the beam %s works under an approved goal: %w", slug, err)
	}
	if level == "" {
		return nil
	}
	file, err := dobbyengine.OwnSettingFile(configengine.Dirs{Anchor: location.AnchorPath()}, beamsetting.AutonomyKey)
	if err != nil {
		return fmt.Errorf("read where %s is set in the beam %s: %w", configengine.KeyName(beamsetting.Module, beamsetting.AutonomyKey), slug, err)
	}
	if file != "" {
		return nil
	}
	// A recorded state means the level was set or the dobby read the goal, so a change since then is the operator's.
	geometry, err := hubgeom.DobbyGeometry(hub, slug)
	if err != nil {
		return err
	}
	record, _, err := dobbyengine.ReadState(geometry.StatePath)
	if err != nil {
		return fmt.Errorf("read the state record of the beam %s: %w", slug, err)
	}
	if record.GoalWork != "" {
		return nil
	}
	return writeStartSettings(hub, location, slug, nil, level)
}

// writeStartSettings sets settings in the tracked beam.yaml of the beam slug at location, and commits the file.
// level is the level the beam's goal was approved at, empty for a beam with no work under a goal.
// With a level it also gives the beam auto and away of that level, and records that the work under the goal goes on.
func writeStartSettings(hub, location *lymcwd.Location, slug string, settings []yamlengine.KV, level stopclass.BeamLevel) error {
	if level != "" {
		// Away goes first, since a beam whose file sets auto counts as one that has its level.
		if err := setStartAway(hub, slug, level); err != nil {
			return fmt.Errorf("set away of the beam %s for the level %s: %w", slug, level, err)
		}
		settings = append(settings, yamlengine.KV{Key: beamsetting.AutonomyKey, Value: string(level.Autonomy())})
	}
	if _, err := configengine.Set(fabricengine.ConfigDirs(location), dobbyengine.ConfigSpec(), configengine.LayerWorktree, settings); err != nil {
		return fmt.Errorf("write the start settings of the beam %s: %w", slug, err)
	}
	// An earlier call may have written the file and failed to commit it, so this commits even when nothing changed.
	subject := loomcore.NewBeamSettingsSubject(slug)
	if _, _, err := fabricengine.CommitRecordsPaths(fabricengine.NewMutations(""), fabricengine.RecordsWorktree(location), location.AnchorRel,
		[]string{configengine.ConfigFileRel(beamsetting.Module)}, subject, fabricengine.SyncOptions{}); err != nil {
		return fmt.Errorf("commit the start settings of the beam %s: %w", slug, err)
	}
	if level == "" {
		return nil
	}
	geometry, err := hubgeom.DobbyGeometry(hub, slug)
	if err != nil {
		return err
	}
	if err := dobbyengine.RecordGoalWorkGoing(geometry.StatePath); err != nil {
		return fmt.Errorf("record that the work under the goal of the beam %s goes on: %w", slug, err)
	}
	return nil
}

// setStartAway gives the beam slug of hub a value of its own of whether the operator is away, as level has it.
// It mails no one, since the beam's orch is not up yet.
func setStartAway(hub *lymcwd.Location, slug string, level stopclass.BeamLevel) error {
	record, orch, err := hubgeom.OrchAway(hub.HubPath, slug)
	if err != nil {
		return err
	}
	_, _, err = record.Set(orch, slackengine.AwaySettingOf(level.Away()), time.Now())
	return err
}

// selfDrivenGoalLevel returns the level the operator approved the goal of the beam slug at, read from the board of hub.
// It is empty for a root-driven beam, and for one with no work that goes on under a goal of its own:
// the approval does not stand, the goal is reached, or a limit of its budget is.
func selfDrivenGoalLevel(hub *lymcwd.Location, slug string) (stopclass.BeamLevel, error) {
	project, err := boardEntry(hub, slug)
	if err != nil || project.RootDriven || !boardengine.GoalWorkGoes(project, time.Now()) {
		return "", err
	}
	return project.ApprovedLevel(), nil
}

// goalWorkGoes reports whether the board of hub holds an approved goal of the project slug that work still goes towards:
// the goal is not reached, and no limit has stopped the work.
func goalWorkGoes(hub *lymcwd.Location, slug string) (bool, error) {
	project, err := boardEntry(hub, slug)
	return boardengine.GoalWorkGoes(project, time.Now()), err
}

// boardEntry returns the entry slug of the board of hub, the zero entry when there is none.
func boardEntry(hub *lymcwd.Location, slug string) (boardengine.Task, error) {
	tasks, err := boardengine.ReadTasks(fabriclayout.BoardDir(hub.HubPath))
	if err != nil {
		return boardengine.Task{}, err
	}
	index := slices.IndexFunc(tasks, func(task boardengine.Task) bool { return task.Slug == slug })
	if index < 0 {
		return boardengine.Task{}, nil
	}
	return tasks[index], nil
}

// runBeamUpStep brings the beam slug up through beamUp and surfaces the warnings of its report through notify.
// The warnings never make it return an error.
func runBeamUpStep(beamUp func() (orchcli.BeamUpReport, error), notify func(line string) error, slug string) error {
	report, err := beamUp()
	if err != nil {
		return err
	}
	surfaceBeamUpWarnings(notify, slug, report.Warnings)
	return nil
}

// surfaceBeamUpWarnings logs each warning the bring-up of the beam slug reported.
// It posts them through notify as one notice to the beam's orch, so they reach the operator.
// A notice that cannot be posted is logged, since the warnings are already in the log.
func surfaceBeamUpWarnings(notify func(line string) error, slug string, warnings []string) {
	line := loomcore.BeamUpWarningLine(slug, warnings)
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

// openLandRequestWatch returns a channel that delivers a value whenever the land request changes.
// It returns nil when no watch can be opened.
// It creates the land request's directory when absent, since the watch may be opened before the beam's dobby has made it.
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
	facts := loomcore.LandRecheckFacts{
		Slug:            slug,
		Ready:           ready,
		WorkRemains:     !blockers.Empty(),
		MachineName:     here.Name,
		BeamOwner:       beamOwner,
		BeamSubject:     beamSubject,
		BeamElsewhere:   boardengine.OwnedElsewhere(beamOwner, registry, here),
		ParentOwner:     parentOwner,
		ParentSubject:   parentSubject,
		ParentElsewhere: boardengine.OwnedElsewhere(parentOwner, registry, here),
	}
	if refusal != nil {
		facts.Refused, facts.RefusalText = true, refusal.Error()
	}
	return loomcore.LandRecheckLines(facts), nil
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

// stopBeamDobby ends the dobby of the beam slug when that dobby is live.
// It signals no other process of the beam.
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
