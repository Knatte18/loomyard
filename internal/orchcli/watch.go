// watch.go implements the hidden `watch` orch verb:
// the detached daemon that `start` launches.
// It polls the orchestrator session and runs the handoff cycle until the strand is gone.

package orchcli

import (
	"errors"
	"fmt"
	"os/signal"
	"slices"
	"syscall"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/orchengine"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/parentlock"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/selfexec"
	"github.com/spf13/cobra"
)

// realClock is the wall clock.
type realClock struct{}

// Now returns the current time.
func (realClock) Now() time.Time { return time.Now() }

// orchAgentName returns the agent name of the orch this receiver's worktree hosts:
// `<shortname>:orch` in the prime and `<shortname>:<slug>:orch` in a beam.
// A hub with no recorded shortname yields the empty name, which the watcher reads as the prime's orch.
func (c *orchCLI) orchAgentName() (string, error) {
	shortname, found := fabricengine.ReadShortname(fabriclayout.BoltDir(c.location.HubPath))
	if !found {
		return "", nil
	}
	slug, err := c.beamSlug()
	if err != nil {
		return "", err
	}
	return agentname.Format(shortname, slug, agentname.RoleOrch)
}

// beamSlug returns the slug of the beam this receiver's worktree is, empty for the prime.
func (c *orchCLI) beamSlug() (string, error) {
	primeName, err := fabricengine.PrimeName(c.location)
	if err != nil {
		return "", err
	}
	if c.location.WorktreeName == primeName {
		return "", nil
	}
	return c.location.WorktreeName, nil
}

// beamOwnerElsewhere reads the owner of the worktree location on the hub's local board:
// the prime's owner for the prime, and for a beam its effective owner, resolved through `hubgeom.ParentOf`.
// elsewhere is true when that owner names a machine other than this one;
// a worktree with no owner recorded is owned by no other machine.
func beamOwnerElsewhere(location *lymcwd.Location) (owner string, elsewhere bool, err error) {
	here, err := machinename.ReadIdentity()
	if err != nil {
		return "", false, fmt.Errorf("orch: read this machine's name: %w", err)
	}
	owners, err := boardengine.ReadOwners(fabriclayout.BoardDir(location.HubPath))
	if err != nil {
		return "", false, fmt.Errorf("orch: read the board's owners: %w", err)
	}
	primeName, err := fabricengine.PrimeName(location)
	if err != nil {
		return "", false, err
	}
	if location.WorktreeName == primeName {
		owner = owners.Prime
	} else {
		prime, err := resolvePrime(location)
		if err != nil {
			return "", false, err
		}
		owner, err = owners.Effective(location.WorktreeName, func(slug string) (string, error) { return hubgeom.ParentOf(prime, slug) })
		if err != nil {
			return "", false, fmt.Errorf("orch: resolve the owner of %q: %w", location.WorktreeName, err)
		}
	}
	return owner, boardengine.OwnedElsewhere(owner, owners.Registry, here), nil
}

// UnderOwnHold returns the accessor of the hub of prime.
// The accessor reports whether a Bolt hold of this machine covers a worktree.
// For the worktree named slug, empty for the prime, it reads the hub's local Bolt and this machine's identity.
// The worktree's subject is `root` for the prime, else the beam subject `Owners.AdoptSubject` names.
// It moves up to the subject above while the beam records no owner of its own and the hold does not list it.
// It reports true only when a hold whose machine reads as this machine lists that subject.
// A beam that keeps its own owner outside the hold's subjects is not covered.
// A Bolt or identity that does not read counts as no hold, logged once per episode.
// The accessor is not safe for concurrent use.
func UnderOwnHold(prime *lymcwd.Location) func(slug string) bool {
	var failures logger.Episode
	return func(slug string) bool {
		covered, err := ownHoldCovers(prime, slug)
		if err != nil {
			failures.Fail("orch: the Bolt hold or the identity it is judged against does not read; they count as no hold", "hub", prime.HubPath, "error", err)
			return false
		}
		failures.Recover("orch: the Bolt hold and the identity read again", "hub", prime.HubPath)
		return covered
	}
}

// ownHoldCovers reads the local Bolt and this machine's identity.
// It judges whether a hold of this machine lists the subject of slug.
func ownHoldCovers(prime *lymcwd.Location, slug string) (bool, error) {
	here, err := machinename.ReadIdentity()
	if err != nil {
		return false, fmt.Errorf("read this machine's name: %w", err)
	}
	owners, err := boardengine.ReadOwners(fabriclayout.BoardDir(prime.HubPath))
	if err != nil {
		return false, fmt.Errorf("read the board's owners: %w", err)
	}
	var ownHolds []boardengine.Hold
	for _, hold := range owners.Holds {
		if owners.Registry.ReadsAsHere(hold.Machine, here) {
			ownHolds = append(ownHolds, hold)
		}
	}
	if len(ownHolds) == 0 {
		return false, nil
	}
	listed := func(subject string) bool {
		return slices.ContainsFunc(ownHolds, func(hold boardengine.Hold) bool {
			return slices.ContainsFunc(hold.Subjects, func(held boardengine.HoldSubject) bool { return held.Subject == subject })
		})
	}
	parentOf := func(entry string) (string, error) { return hubgeom.ParentOf(prime, entry) }
	subject := boardengine.RootSubject
	if slug != "" {
		if subject, err = owners.AdoptSubject(slug, parentOf); err != nil {
			return false, fmt.Errorf("resolve the adopt subject of %q: %w", slug, err)
		}
	}
	for {
		step := ownHoldStep(holdStepFacts{root: subject == boardengine.RootSubject, listed: listed(subject), ownOwner: owners.Entries[subject].Owner != ""})
		if step != holdUp {
			return step == holdCovered, nil
		}
		parent, err := parentOf(subject)
		if err != nil {
			return false, fmt.Errorf("resolve the parent of %q: %w", subject, err)
		}
		if parent == "" {
			subject = boardengine.RootSubject
			continue
		}
		if subject, err = owners.AdoptSubject(parent, parentOf); err != nil {
			return false, fmt.Errorf("resolve the adopt subject of %q: %w", parent, err)
		}
	}
}

// underAdoptWatch returns the Bolt-hold accessor of the receiver's hub and the slug it asks about:
// the beam's slug, empty for the prime.
func (c *orchCLI) underAdoptWatch() (func(slug string) bool, string, error) {
	prime, err := resolvePrime(c.location)
	if err != nil {
		return nil, "", err
	}
	slug := c.location.WorktreeName
	if slug == prime.WorktreeName {
		slug = ""
	}
	return UnderOwnHold(prime), slug, nil
}

// reapInheritedChildren waits on the children a watcher re-exec'd onto a new binary keeps from its old image.
// Nothing else waits on them.
func reapInheritedChildren() {
	if pids, err := proc.ReapInheritedChildren(); err != nil {
		logger.Warn("orch: the watcher's inherited children are not reaped", "error", err)
	} else if len(pids) > 0 {
		logger.Info("orch: the watcher reaps the children it inherited", "pids", pids)
	}
}

// relaunchAfterExit relaunches, for the watcher, the orch whose session asked records ended in its pane.
// slug names the beam the orch serves, empty for the prime's orch.
// The relaunch resumes the recorded session, so the orch keeps its conversation,
// and it launches fresh from the last handoff only where this machine holds no transcript of that session.
// Either prompt carries the note naming how to end the beam and the hub.
// The new session is recorded as an exit relaunch.
func (c *orchCLI) relaunchAfterExit(asked orchengine.State, slug string) (orchengine.State, error) {
	note, err := orchengine.RenderExitRelaunchNote(c.stencilsDir, slug)
	if err != nil {
		return asked, err
	}
	return c.restartForWatcher(asked, false, launchNote{text: note, onResume: true, exitRelaunch: true})
}

// restartWatchedOrch runs the watcher's restart of the orch session asked records:
// fresh when fresh is set, else a resume.
// A session not recorded as an exit relaunch restarts with no note.
// One that is records the new session as an exit relaunch too,
// and a fresh launch joins the note naming how to end the beam and the hub to its prompt.
// A resume's prompt carries none: the resumed conversation holds it, unless it began on a restart that left it out.
// readSlug names the beam the orch serves, empty for the prime's orch.
// A note that cannot be made is logged and left out, so it never stops the restart.
func (c *orchCLI) restartWatchedOrch(asked orchengine.State, fresh bool, readSlug func() (string, error)) (orchengine.State, error) {
	if !asked.ExitRelaunch {
		return c.restartForWatcher(asked, fresh, launchNote{})
	}
	var text string
	slug, err := readSlug()
	if err == nil {
		text, err = orchengine.RenderExitRelaunchNote(c.stencilsDir, slug)
	}
	if err != nil {
		logger.Warn("orch: the restart goes on without the exit note", "strandGUID", asked.Strand, "error", err)
	}
	return c.restartForWatcher(asked, fresh, launchNote{text: text, exitRelaunch: true})
}

// restartForWatcher runs the watcher's restart of the orch session asked records, under start.lock.
// note joins the launch's prompt as its onResume says.
// It returns the state the watcher goes on with.
// Whoever held the lock first may have replaced or removed the strand of asked;
// then nothing is relaunched, and the persisted state is returned.
func (c *orchCLI) restartForWatcher(asked orchengine.State, fresh bool, note launchNote) (orchengine.State, error) {
	startLock, err := lock.AcquireWriteLock(c.paths.StartLockPath)
	if err != nil {
		return asked, err
	}
	defer func() { _ = startLock.Release() }()

	persisted, err := orchengine.LoadState(c.paths)
	if err != nil {
		return asked, err
	}
	strands, err := c.strands.Strands()
	if err != nil {
		return asked, err
	}
	if _, listed := trackedStrand(strands, asked.Strand); !listed || persisted.Strand != asked.Strand {
		logger.Info("orch: the watcher's restart is dropped, since its strand was replaced or removed", "strandGUID", asked.Strand, "persistedStrandGUID", persisted.Strand)
		return persisted, nil
	}
	if _, err := c.relaunchOrch(asked, fresh, note); err != nil {
		return asked, err
	}
	return orchengine.LoadState(c.paths)
}

// watchCmd builds the `watch` subcommand, hidden because start launches it and an operator never needs to.
func (c *orchCLI) watchCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "watch",
		Short:       "run the orchestrator watcher daemon (launched by start)",
		Hidden:      true,
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceInternal, clihelp.WaitingProcessAnnotation: clihelp.AnnotationEnabled},
		Long: `watch polls the orchestrator session and runs the handoff cycle until the strand
is gone or it is signalled. start launches it detached with its output in watch.log.
A second watcher finding the first alive reports already_running and exits.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			out := cmd.OutOrStdout()
			c.reapInherited()

			st, err := orchengine.LoadState(c.paths)
			if err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, err.Error()))
				return nil
			}
			if st.Strand == "" {
				clihelp.SetExit(cmd.Context(), output.Err(out, "orch: no orchestrator strand is recorded; nothing to watch -- run `lym beam start` first"))
				return nil
			}

			ctx, stop := signal.NotifyContext(cmd.Context(), syscall.SIGINT, syscall.SIGTERM)
			defer stop()
			creel, err := c.newCreel()
			if err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, err.Error()))
				return nil
			}
			watcher := orchengine.NewWatcher(runnerSession{runner: c.runner, strands: c.strands}, creel, c.cfg, c.paths, c.stencilsDir, c.orchSkills, realClock{})
			readConfig := orchengine.ConfigReader(fabricengine.ConfigDirs(c.location))
			watcher.WatchConfig(func() (orchengine.Config, bool, error) {
				cfg, loaded, err := readConfig()
				if loaded {
					// The relaunches this watcher runs read the receiver's config.
					c.cfg = cfg
				}
				return cfg, loaded, err
			})
			pauseGeometry, err := hubgeom.PauseGeometry(c.location)
			if err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, err.Error()))
				return nil
			}
			watcher.WatchPause(orchengine.PauseWatch{RecordPath: pauseGeometry.RecordPath, Alive: parentlock.ProcessAlive})
			orchName, err := c.orchAgentName()
			if err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, err.Error()))
				return nil
			}
			watcher.SetOrchName(orchName)
			// The accessor resolves the hub's prime only when a foreign owner first makes the watcher ask.
			// Once built it is kept, so its read failures log once per episode.
			var underHold func(slug string) bool
			var holdSlug string
			var buildFailures logger.Episode
			watcher.WatchOwner(orchengine.OwnerWatch{
				Read: func() (string, bool, error) { return beamOwnerElsewhere(c.location) },
				End:  c.endSubject,
				Stop: c.strands.RemoveStrand,
				UnderAdopt: func() bool {
					if underHold == nil {
						built, slug, err := c.underAdoptWatch()
						if err != nil {
							buildFailures.Fail("orch: the Bolt-hold accessor could not be built; no hold covers the beam", "error", err)
							return false
						}
						buildFailures.Recover("orch: the Bolt-hold accessor is built")
						underHold, holdSlug = built, slug
					}
					return underHold(holdSlug)
				},
			})
			relaunch := func(fresh bool) func(orchengine.State) (orchengine.State, error) {
				return func(st orchengine.State) (orchengine.State, error) {
					return c.restartWatchedOrch(st, fresh, c.beamSlug)
				}
			}
			// The slug is read at the relaunch: a watcher that finds another one running needs no worktree list.
			exited := func(st orchengine.State) (orchengine.State, error) {
				slug, err := c.beamSlug()
				if err != nil {
					return st, err
				}
				return c.relaunchAfterExit(st, slug)
			}
			watcher.WatchRestart(orchengine.OrchRestart{Resume: relaunch(false), Fresh: relaunch(true), Exited: exited})
			binaryCheck := selfexec.New().Check
			// A step of the dobby check in flight puts the re-exec off to a later tick, so the watcher's cycle never waits on it.
			watcher.WatchBinary(func() {
				if !c.dobbyStep.TryLock() {
					return
				}
				defer c.dobbyStep.Unlock()
				binaryCheck()
			})
			stopDobbyWatch := c.startDobbyWatch(ctx)
			runErr := watcher.Run(ctx, c.sleep)
			stopDobbyWatch()

			if errors.Is(runErr, orchengine.ErrWatcherRunning) {
				clihelp.SetExit(cmd.Context(), output.Ok(out, map[string]any{"already_running": true}))
				return nil
			}
			exit := ""
			if final, loadErr := orchengine.LoadState(c.paths); loadErr == nil {
				exit = final.WatcherExit
			}
			if runErr != nil {
				clihelp.SetExit(cmd.Context(), output.ErrFields(out, runErr.Error(), map[string]any{"watcher_exit": exit}))
				return nil
			}
			clihelp.SetExit(cmd.Context(), output.Ok(out, map[string]any{
				"already_running": false,
				"watcher_exit":    exit,
			}))
			return nil
		},
	}
}
