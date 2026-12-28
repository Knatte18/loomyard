// dobbygeom.go builds the dobby's paths for one worktree of a hub.
// It also fills the deps that start every dobby this machine owns.

package hubgeom

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/pawlengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
)

// DobbyGeometry returns the dobby's paths for the worktree named worktree, the prime's name or a beam's slug.
// The lock, state, log, output and tidy paths lie in the worktree's `.lym/beam/` directory.
// That directory is at the worktree's own anchor, and the batten runs directory lies under the prime.
// The slug is empty for the prime.
// The intake agent's record and reports lie in the prime's `.lym/beam/` directory, whichever worktree is named.
// The triage agent's record and attempts lie in the worktree's own `.lym/beam/` directory.
// So do the friction reflection's attempts.
// The hub friction directory's runs directory, lock, covered-notes record and retry state lie under the hub's `.lym`.
// MoveRecords holds the anchor-move record paths of the worktree's own records worktree and of the prime's.
// The prime's path appears once when the worktree is the prime.
func DobbyGeometry(prime *lymcwd.Location, worktree string) (dobbyengine.Geometry, error) {
	root := filepath.Join(prime.HubPath, worktree)
	if info, err := os.Stat(root); err != nil || !info.IsDir() {
		return dobbyengine.Geometry{}, fmt.Errorf("hubgeom: the worktree %q has no directory at %s", worktree, root)
	}
	executable, err := os.Executable()
	if err != nil {
		return dobbyengine.Geometry{}, fmt.Errorf("hubgeom: locate the lym executable: %w", err)
	}
	slug := worktree
	moveRecords := []string{fabriclayout.MoveRecordPath(fabricengine.RecordsWorktreePath(prime, prime.WorktreeName))}
	own := prime
	if worktree == prime.WorktreeName {
		slug = ""
	} else {
		var err error
		own, err = lymcwd.NamedWorktreeForWrite(prime.HubPath, worktree)
		if err != nil {
			return dobbyengine.Geometry{}, fmt.Errorf("hubgeom: read the anchor of the worktree %q: %w", worktree, err)
		}
		moveRecords = append([]string{fabriclayout.MoveRecordPath(fabricengine.RecordsWorktreePath(own, worktree))}, moveRecords...)
	}
	beamDir := DobbyBeamDir(own)
	hubFrictionDir := filepath.Join(fabriclayout.HubScratchDir(prime.HubPath), lymdirs.HubFrictionDirName)
	return dobbyengine.Geometry{
		HubRoot:        prime.HubPath,
		HubName:        strings.TrimSuffix(filepath.Base(prime.HubPath), fabriclayout.HubSuffix),
		BoardDir:       fabriclayout.BoardDir(prime.HubPath),
		PrimeAnchor:    prime.AnchorPath(),
		WorktreeRoot:   root,
		WorktreeName:   worktree,
		Slug:           slug,
		LockPath:       filepath.Join(beamDir, dobbyengine.LockFileName),
		StatePath:      filepath.Join(beamDir, dobbyengine.StateFileName),
		ListingPath:    filepath.Join(beamDir, dobbyengine.ListingFileName),
		ReportMarkPath: filepath.Join(beamDir, lymdirs.ReportMarkName),
		LogPath:        filepath.Join(beamDir, dobbyengine.LogFileName),
		OutPath:        filepath.Join(beamDir, dobbyengine.OutFileName),
		PrimeLogPath:   filepath.Join(DobbyBeamDir(prime), dobbyengine.LogFileName),
		TidyDir:        filepath.Join(beamDir, dobbyengine.TidyDirName),
		DescribeDir:    filepath.Join(beamDir, dobbyengine.DescribeDirName),
		PiecerDir:      filepath.Join(beamDir, dobbyengine.PiecerDirName),
		TriageRecord:   filepath.Join(beamDir, lymdirs.TriageRecordName),
		TriageAgentDir: filepath.Join(beamDir, dobbyengine.TriageAgentDirName),
		PrimeRunsDir:   shedrun.RunsRoot(prime),
		LymExecutable:  executable,
		MoveRecords:    moveRecords,
		IntakeRecord:   filepath.Join(DobbyBeamDir(prime), lymdirs.IntakeRecordName),
		IntakeReports:  IntakeReportDir(prime),

		HubFrictionRunsDir:    filepath.Join(hubFrictionDir, lymdirs.HubFrictionRunsDirName),
		HubFrictionLock:       filepath.Join(hubFrictionDir, lymdirs.HubFrictionLockName),
		FrictionReflectRecord: filepath.Join(hubFrictionDir, lymdirs.HubFrictionRecordName),
		FrictionReflectRetry:  filepath.Join(hubFrictionDir, lymdirs.HubFrictionRetryName),
		FrictionReflectDir:    filepath.Join(beamDir, lymdirs.FrictionReflectDirName),
	}, nil
}

// DobbyBeamDir returns the `.lym/beam/` directory of worktree, at the worktree's own anchor.
// The dobby keeps its lock, state, log and output files there.
func DobbyBeamDir(worktree *lymcwd.Location) string {
	return filepath.Join(worktree.HubPath, worktree.WorktreeName, worktree.AnchorRel, lymdirs.DotLymDirName, lymdirs.BeamDirName)
}

// IntakeRecordPath returns the path of the intake agent's record.
// It lies in the `.lym/beam/` directory of the prime of location's hub.
func IntakeRecordPath(location *lymcwd.Location) (string, error) {
	prime, err := PrimeWithoutGit(location)
	if err != nil {
		return "", err
	}
	return filepath.Join(DobbyBeamDir(prime), lymdirs.IntakeRecordName), nil
}

// TriageRecordPath returns the path of the triage agent's record that the dobby of one worktree of location's hub writes.
// slug names that worktree, a beam's slug, or is empty for the prime.
// The record lies in the worktree's own `.lym/beam/` directory, beside the dobby's other files.
func TriageRecordPath(location *lymcwd.Location, slug string) (string, error) {
	beamDir, err := namedDobbyBeamDir(location, slug)
	if err != nil {
		return "", err
	}
	return filepath.Join(beamDir, lymdirs.TriageRecordName), nil
}

// TriageAgentDirPath returns the directory of the triage agent's attempts in the worktree slug names in location's hub.
// slug is a beam's slug, or empty for the prime;
// the directory lies beside the worktree's triage record.
func TriageAgentDirPath(location *lymcwd.Location, slug string) (string, error) {
	beamDir, err := namedDobbyBeamDir(location, slug)
	if err != nil {
		return "", err
	}
	return filepath.Join(beamDir, dobbyengine.TriageAgentDirName), nil
}

// DobbyStatePath returns the path of the state record the dobby of one worktree of location's hub keeps.
// slug names that worktree, a beam's slug, or is empty for the prime.
// The record lies in the worktree's own `.lym/beam/` directory.
func DobbyStatePath(location *lymcwd.Location, slug string) (string, error) {
	beamDir, err := namedDobbyBeamDir(location, slug)
	if err != nil {
		return "", err
	}
	return filepath.Join(beamDir, dobbyengine.StateFileName), nil
}

// namedDobbyBeamDir returns the `.lym/beam/` directory of the worktree slug names in location's hub.
// An empty slug names the prime.
func namedDobbyBeamDir(location *lymcwd.Location, slug string) (string, error) {
	prime, err := PrimeWithoutGit(location)
	if err != nil {
		return "", err
	}
	if slug == "" {
		return DobbyBeamDir(prime), nil
	}
	worktree, err := lymcwd.NamedWorktreeForWrite(prime.HubPath, slug)
	if err != nil {
		return "", fmt.Errorf("hubgeom: read the anchor of the worktree %q: %w", slug, err)
	}
	return DobbyBeamDir(worktree), nil
}

// IntakeReportDir returns the directory of the intake agent's reports, in the `.lym/beam/` directory of prime.
func IntakeReportDir(prime *lymcwd.Location) string {
	return filepath.Join(DobbyBeamDir(prime), lymdirs.IntakeReportDirName)
}

// IntakeWaitingPath returns the path of the record of the issues waiting for the operator's vetting.
// It lies in the `.lym/beam/` directory of prime.
func IntakeWaitingPath(prime *lymcwd.Location) string {
	return filepath.Join(DobbyBeamDir(prime), lymdirs.IntakeWaitingName)
}

// PawlPaths returns the pawl paths of the beam whose pair is at beam.
// They are the land request, dobby-stop, await, hand-off and drain markers.
// They all lie directly in the `.lym/beam/` directory of the beam worktree, at its own anchor.
// The dobby's files lie in that directory too.
func PawlPaths(beam *lymcwd.Location) pawlengine.Paths {
	beamDir := filepath.Join(beam.AnchorPath(), lymdirs.DotLymDirName, lymdirs.BeamDirName)
	return pawlengine.Paths{
		LandRequest:     filepath.Join(beamDir, pawlengine.LandRequestFileName),
		DobbyStopMarker: filepath.Join(beamDir, pawlengine.DobbyStopMarkerName),
		AwaitMarker:     filepath.Join(beamDir, pawlengine.AwaitMarkerName),
		HandOffMarker:   filepath.Join(beamDir, pawlengine.HandOffMarkerName),
		DrainMarker:     filepath.Join(beamDir, pawlengine.DrainMarkerName),
	}
}

// DobbyStart fills dobbyengine.StartDeps over the hub of prime.
// The owners come from the board.
// Each is judged through the board's machine registry against this machine's identity.
// The Machine function returns this machine's name and writes the machine's id once.
// The prime owner claim names this machine.
// The local beams are the pairs whose origin record carries the beam mark.
// A pair that does not read for an invalid anchor marker is left out of them.
// Each carries the owner it effectively reads as through its parent, and whether that owner reads as another machine.
// The move check reads an anchor change standing on a worktree's own records worktree or on the prime's.
// A landing hold is read from the local board's entry of the worktree.
func DobbyStart(prime *lymcwd.Location) dobbyengine.StartDeps {
	boardDir := fabriclayout.BoardDir(prime.HubPath)
	return dobbyengine.StartDeps{
		Machine: func() (string, error) {
			identity, err := boardengine.EnsureIdentity()
			return identity.Name, err
		},
		PrimeOwner: func() (string, bool, error) {
			here, err := machinename.ReadIdentity()
			if err != nil {
				return "", false, err
			}
			owners, err := boardengine.ReadOwners(boardDir)
			if err != nil {
				return "", false, err
			}
			return owners.Prime, boardengine.OwnedElsewhere(owners.Prime, owners.Registry, here), nil
		},
		ClaimPrime: func(string) (string, error) {
			identity, err := boardengine.EnsureIdentity()
			if err != nil {
				return "", err
			}
			write, err := boardengine.SetOwners(boardDir, boardengine.OwnerRequest{Machine: identity.Name, Identity: identity, Prime: true})
			if err != nil {
				return "", err
			}
			return write.Lost[boardengine.OwnerWritePrime], nil
		},
		PrimeName: prime.WorktreeName,
		Beams:     func() ([]dobbyengine.BeamPair, error) { return localBeams(prime, boardDir, leaveOutInvalidAnchor) },
		Geometry:  func(worktree string) (dobbyengine.Geometry, error) { return DobbyGeometry(prime, worktree) },
		MoveInProgress: func(worktree string) (string, bool, error) {
			for _, slug := range moveGateSlugs(prime, worktree) {
				wayForward, standing, err := fabricengine.MoveInProgress(slug, fabricengine.RecordsWorktreePath(prime, slug))
				if err != nil || standing {
					return wayForward, standing, err
				}
			}
			return "", false, nil
		},
		LandingHeld: func(worktree string) (bool, error) { return LandingHeld(prime, worktree) },
		Live:        dobbyengine.Live,
		Spawn:       dobbyengine.SpawnDetached,
	}
}

// LandingHeld reports whether the board entry of the worktree named worktree is held by its run's landing hold,
// read from the local board.
// The prime is never held,
// and a worktree with no board entry reads as not held.
func LandingHeld(prime *lymcwd.Location, worktree string) (bool, error) {
	if worktree == prime.WorktreeName {
		return false, nil
	}
	tasks, err := boardengine.ReadTasks(fabriclayout.BoardDir(prime.HubPath))
	if err != nil {
		return false, fmt.Errorf("hubgeom: read the board: %w", err)
	}
	for _, task := range tasks {
		if task.Slug == worktree {
			return boardengine.RunHolds(task), nil
		}
	}
	return false, nil
}

// moveGateSlugs returns the worktrees whose anchor change stops the dobby of worktree:
// worktree itself, then the prime, once when they are the same.
func moveGateSlugs(prime *lymcwd.Location, worktree string) []string {
	if worktree == prime.WorktreeName {
		return []string{worktree}
	}
	return []string{worktree, prime.WorktreeName}
}

// LocalBeams lists the pairs of the hub of prime present on this machine whose origin record carries the beam mark.
// Each pair carries the owner it effectively reads as and whether that owner reads as another machine.
// It leaves no pair out: a pair that does not read is an error.
func LocalBeams(prime *lymcwd.Location) ([]dobbyengine.BeamPair, error) {
	return localBeams(prime, fabriclayout.BoardDir(prime.HubPath), func(_ string, err error) error { return err })
}

// unreadableBeamPair keeps one failure episode per pair an invalid anchor marker hides from the local beams.
// It is keyed by slug, so a persistent failure logs one Warn, not one line per listing.
var unreadableBeamPair logger.EpisodeSet

// leaveOutInvalidAnchor returns nil when err is the invalid anchor marker of the pair slug, and err itself otherwise.
// It logs one Warn per episode of such a marker.
func leaveOutInvalidAnchor(slug string, err error) error {
	if !errors.Is(err, lymcwd.ErrInvalidAnchor) {
		return err
	}
	unreadableBeamPair.Fail(slug, "hubgeom: a pair does not read and is left out of the local beams", "slug", slug, "error", err)
	return nil
}

// localBeams lists the local beams as LocalBeams does.
// unreadable is given each pair that does not read, and returns nil to leave it out or the error that ends the listing.
func localBeams(prime *lymcwd.Location, boardDir string, unreadable func(slug string, err error) error) ([]dobbyengine.BeamPair, error) {
	entries, err := fabricengine.List(prime.AnchorPath())
	if err != nil {
		return nil, err
	}
	owners, err := boardengine.ReadOwners(boardDir)
	if err != nil {
		return nil, err
	}
	here, err := machinename.ReadIdentity()
	if err != nil {
		return nil, err
	}
	parentOf := func(slug string) (string, error) { return ParentOf(prime, slug) }
	var beams []dobbyengine.BeamPair
	for _, entry := range entries {
		if entry.Main || entry.Prunable {
			continue
		}
		slug := filepath.Base(filepath.Clean(filepath.FromSlash(entry.Path)))
		pair, isBeam, err := readBeamPair(prime, slug, owners, here, parentOf)
		if err != nil {
			if err := unreadable(slug, err); err != nil {
				return nil, err
			}
			continue
		}
		unreadableBeamPair.Recover(slug, "hubgeom: a pair reads again", "slug", slug)
		if isBeam {
			beams = append(beams, pair)
		}
	}
	return beams, nil
}

// readBeamPair reports whether the origin record of the pair slug carries the beam mark.
// It returns the beam's pair when it does.
func readBeamPair(prime *lymcwd.Location, slug string, owners boardengine.Owners, here machinename.Identity, parentOf func(slug string) (string, error)) (dobbyengine.BeamPair, bool, error) {
	origin, found, err := fabricengine.ReadOriginFor(prime, slug)
	if err != nil {
		return dobbyengine.BeamPair{}, false, fmt.Errorf("hubgeom: read origin record for %q: %w", slug, err)
	}
	if !found || !origin.Beam {
		return dobbyengine.BeamPair{}, false, nil
	}
	pair, err := beamPair(slug, owners, here, parentOf)
	return pair, err == nil, err
}

// beamPair returns the pair of the beam slug with the owner it effectively reads as through parentOf.
// The pair also carries whether the board marks the beam root-driven.
// Elsewhere is set when the board's registry reads that owner as a machine other than here,
// so an owner recorded under a former name of here's registry entry reads as here.
func beamPair(slug string, owners boardengine.Owners, here machinename.Identity, parentOf func(slug string) (string, error)) (dobbyengine.BeamPair, error) {
	owner, err := owners.Effective(slug, parentOf)
	if err != nil {
		return dobbyengine.BeamPair{}, fmt.Errorf("hubgeom: resolve the owner of %q: %w", slug, err)
	}
	return dobbyengine.BeamPair{
		Slug:       slug,
		Owner:      owner,
		Elsewhere:  boardengine.OwnedElsewhere(owner, owners.Registry, here),
		RootDriven: owners.Entries[slug].RootDriven,
	}, nil
}
