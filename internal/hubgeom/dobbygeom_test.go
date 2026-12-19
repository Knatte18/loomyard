// dobbygeom_test.go pins the paths DobbyGeometry tells dobby for the prime and a beam, over a temp layout with no git.

package hubgeom

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// dobbyHub lays out a hub of the prime "some-repo" and the beams "a-beam" and "other-beam" in a temp directory.
// The layout is plain directories with no git repository.
// The hub holds no board marker, so a beam's own anchor comes only from the marker in its records sibling.
func dobbyHub(t *testing.T) (hub string, prime *lymcwd.Location) {
	t.Helper()

	hub = filepath.Join(t.TempDir(), "some-hub-LYMHUB")
	prime = &lymcwd.Location{RepoName: "some-repo", HubPath: hub, WorktreeName: "some-repo", AnchorRel: "sub"}
	for name, marker := range map[string]string{"some-repo": "", "a-beam": "sub", "other-beam": "other"} {
		if err := os.MkdirAll(filepath.Join(hub, name), 0o755); err != nil {
			t.Fatal(err)
		}
		if marker == "" {
			continue
		}
		sibling := fabricengine.RecordsWorktreePath(prime, name)
		if err := os.MkdirAll(sibling, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(sibling, lymcwd.AnchorFileName), []byte(marker+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return hub, prime
}

// standMove writes a move record on the records worktree of the worktree named worktree and returns its path.
func standMove(t *testing.T, prime *lymcwd.Location, worktree string) string {
	t.Helper()

	records := fabricengine.RecordsWorktreePath(prime, worktree)
	if err := os.MkdirAll(fabriclayout.RecordsLockDirPath(records), 0o755); err != nil {
		t.Fatal(err)
	}
	record := fabriclayout.MoveRecordPath(records)
	if err := os.WriteFile(record, []byte(`{"a":".","b":"sub","kind":"move","pid":4242}`), 0o644); err != nil {
		t.Fatal(err)
	}
	return record
}

// TestBeamPair pins the owner a beam pair reads as and whether the registry reads it as another machine.
// An owner recorded under a former name of this machine's registry entry reads here.
// An unregistered machine reads no registered machine's current name as its own.
// A beam with no owner of its own reads its parent's.
func TestBeamPair(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	beamProject := func(owner string) boardengine.OwnerEntry {
		return boardengine.OwnerEntry{IsProject: true, Beam: true, Owner: owner}
	}
	tests := []struct {
		name          string
		owners        boardengine.Owners
		here          machinename.Identity
		wantOwner     string
		wantElsewhere bool
	}{
		{
			name: "AnOwnerUnderAFormerNameOfThisMachinesEntryReadsHere",
			owners: boardengine.Owners{
				Entries:  map[string]boardengine.OwnerEntry{"b": beamProject("old-name")},
				Registry: boardengine.Registry{"id1": {Name: "new-name", Former: []string{"old-name"}}},
			},
			here:      machinename.Identity{ID: "id1", Name: "new-name"},
			wantOwner: "old-name",
		},
		{
			name: "AnUnregisteredMachineReadsARegisteredMachinesCurrentNameElsewhere",
			owners: boardengine.Owners{
				Entries:  map[string]boardengine.OwnerEntry{"b": beamProject("other")},
				Registry: boardengine.Registry{"id2": {Name: "other"}},
			},
			here:          machinename.Identity{Name: "other"},
			wantOwner:     "other",
			wantElsewhere: true,
		},
		{
			name: "ABeamWithNoOwnerOfItsOwnReadsItsParentsOwner",
			owners: boardengine.Owners{
				Entries: map[string]boardengine.OwnerEntry{"b": beamProject(""), "p": beamProject("there")},
			},
			here:          machinename.Identity{Name: "here"},
			wantOwner:     "there",
			wantElsewhere: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			parentOf := func(slug string) (string, error) {
				if slug == "b" {
					return "p", nil
				}
				return "", nil
			}
			got, err := beamPair("b", tt.owners, tt.here, parentOf)
			if err != nil {
				t.Fatalf("beamPair() error = %v; want nil", err)
			}
			if got.Slug != "b" || got.Owner != tt.wantOwner || got.Elsewhere != tt.wantElsewhere {
				t.Errorf("beamPair() = %+v; want slug b, owner %q, elsewhere %v", got, tt.wantOwner, tt.wantElsewhere)
			}
		})
	}
}

// TestDobbyGeometry pins the paths each worktree's dobby uses and the move records that stop a dobby.
// The lock, state, log, output and tidy paths lie under the named worktree's `.lym/beam/` directory at its own anchor.
// The slug is empty for the prime, and the batten runs directory lies under the prime.
// A worktree with no directory is an error naming it.
// PawlPaths puts the pawl run's files in that same `.lym/beam/` directory at the beam's own anchor.
// This includes a beam anchored under a sub-directory.
// The move records that stop a dobby are the prime's alone for the prime.
// For a beam they are the beam's own record, then the prime's.
// DobbyStart reads a standing record the same way.
func TestDobbyGeometry(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	hub, prime := dobbyHub(t)

	// A worktree on disk with no marker, on a hub whose prime anchors at a subdirectory, gets no paths.
	// The anchor resolver takes the prime's name from the hub's, so the marker it reads is some-hub's.
	primeRecords := fabricengine.RecordsWorktreePath(prime, "some-hub")
	for _, dir := range []string{primeRecords, filepath.Join(hub, "unrecorded")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(primeRecords, lymcwd.AnchorFileName), []byte("sub\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := DobbyGeometry(prime, "unrecorded"); !errors.Is(err, lymcwd.ErrAnchorNotRecorded) {
		t.Errorf("DobbyGeometry(unrecorded) error = %v; want ErrAnchorNotRecorded", err)
	}

	tests := []struct {
		worktree   string
		wantSlug   string
		wantAnchor string
	}{
		{"some-repo", "", "sub"},
		{"a-beam", "a-beam", "sub"},
		{"other-beam", "other-beam", "other"},
	}
	for _, tt := range tests {
		t.Run(tt.worktree, func(t *testing.T) {
			t.Parallel()

			got, err := DobbyGeometry(prime, tt.worktree)
			if err != nil {
				t.Fatalf("DobbyGeometry(%q) = %v; want nil", tt.worktree, err)
			}

			root := filepath.Join(hub, tt.worktree)
			beamDir := filepath.Join(root, tt.wantAnchor, lymdirs.DotLymDirName, lymdirs.BeamDirName)
			if got.HubRoot != hub || got.BoardDir != fabriclayout.BoardDir(hub) || got.PrimeAnchor != prime.AnchorPath() {
				t.Errorf("DobbyGeometry(%q) hub paths = %q, %q, %q; want %q, %q, %q", tt.worktree, got.HubRoot, got.BoardDir, got.PrimeAnchor, hub, fabriclayout.BoardDir(hub), prime.AnchorPath())
			}
			if got.HubName != "some-hub" {
				t.Errorf("DobbyGeometry(%q).HubName = %q; want %q, the hub directory without its suffix", tt.worktree, got.HubName, "some-hub")
			}
			if got.WorktreeRoot != root || got.WorktreeName != tt.worktree || got.Slug != tt.wantSlug {
				t.Errorf("DobbyGeometry(%q) worktree = %q, %q, slug %q; want %q, %q, slug %q", tt.worktree, got.WorktreeRoot, got.WorktreeName, got.Slug, root, tt.worktree, tt.wantSlug)
			}
			for name, path := range map[string]string{"LockPath": got.LockPath, "StatePath": got.StatePath, "LogPath": got.LogPath, "OutPath": got.OutPath, "TidyDir": got.TidyDir} {
				if filepath.Dir(path) != beamDir {
					t.Errorf("DobbyGeometry(%q).%s = %q; want it directly under %q", tt.worktree, name, path, beamDir)
				}
			}
			if want := filepath.Join(beamDir, dobbyengine.OutFileName); got.OutPath != want || filepath.Dir(got.OutPath) != filepath.Dir(got.LogPath) {
				t.Errorf("DobbyGeometry(%q).OutPath = %q; want %q beside LogPath", tt.worktree, got.OutPath, want)
			}
			if want := filepath.Join(hub, prime.WorktreeName, prime.AnchorRel, lymdirs.DotLymDirName, lymdirs.BeamDirName, dobbyengine.LogFileName); got.PrimeLogPath != want {
				t.Errorf("DobbyGeometry(%q).PrimeLogPath = %q; want the prime's dobby.log %q", tt.worktree, got.PrimeLogPath, want)
			}
			if tt.wantSlug != "" {
				beam, err := lymcwd.NamedWorktree(hub, tt.worktree)
				if err != nil {
					t.Fatalf("NamedWorktree(%q) = %v; want nil", tt.worktree, err)
				}
				paths := PawlPaths(beam)
				for name, path := range map[string]string{"LandRequest": paths.LandRequest, "DobbyStopMarker": paths.DobbyStopMarker, "AwaitMarker": paths.AwaitMarker, "HandOffMarker": paths.HandOffMarker, "DrainMarker": paths.DrainMarker} {
					if filepath.Dir(path) != beamDir {
						t.Errorf("PawlPaths(%q).%s = %q; want it directly under the dobby's directory %q", tt.worktree, name, path, beamDir)
					}
				}
			}
			if want := shedrun.RunsRoot(prime); got.PrimeRunsDir != want {
				t.Errorf("DobbyGeometry(%q).PrimeRunsDir = %q; want %q, under the prime", tt.worktree, got.PrimeRunsDir, want)
			}
			if got.LymExecutable == "" || !filepath.IsAbs(got.LymExecutable) {
				t.Errorf("DobbyGeometry(%q).LymExecutable = %q; want an absolute path", tt.worktree, got.LymExecutable)
			}
			wantRecords := []string{fabriclayout.MoveRecordPath(fabricengine.RecordsWorktreePath(prime, prime.WorktreeName))}
			if tt.worktree != prime.WorktreeName {
				wantRecords = append([]string{fabriclayout.MoveRecordPath(fabricengine.RecordsWorktreePath(prime, tt.worktree))}, wantRecords...)
			}
			if !slices.Equal(got.MoveRecords, wantRecords) {
				t.Errorf("DobbyGeometry(%q).MoveRecords = %v; want %v, the worktree's own record and then the prime's", tt.worktree, got.MoveRecords, wantRecords)
			}
		})
	}

	t.Run("a standing move record reads for the worktree it is on, and the prime's for every beam", func(t *testing.T) {
		t.Parallel()

		_, prime := dobbyHub(t)
		start := DobbyStart(prime)
		standing := func(worktree string) (string, bool) {
			t.Helper()
			wayForward, stands, err := start.MoveInProgress(worktree)
			if err != nil {
				t.Fatalf("MoveInProgress(%q) = %v; want nil", worktree, err)
			}
			return wayForward, stands
		}

		for _, worktree := range []string{"some-repo", "a-beam", "other-beam"} {
			if _, stands := standing(worktree); stands {
				t.Errorf("MoveInProgress(%q) stands with no record; want it not", worktree)
			}
		}

		primeRecord := standMove(t, prime, "some-repo")
		for _, worktree := range []string{"some-repo", "a-beam", "other-beam"} {
			wayForward, stands := standing(worktree)
			if !stands || !strings.Contains(wayForward, "lym fabric anchor some-repo --set sub") {
				t.Errorf("MoveInProgress(%q) = (%q, %v) with the prime's record; want it standing, naming the prime's re-run", worktree, wayForward, stands)
			}
		}

		if err := os.Remove(primeRecord); err != nil {
			t.Fatal(err)
		}
		standMove(t, prime, "a-beam")
		for worktree, want := range map[string]bool{"some-repo": false, "a-beam": true, "other-beam": false} {
			if _, stands := standing(worktree); stands != want {
				t.Errorf("MoveInProgress(%q) standing = %v with the beam's record; want %v", worktree, stands, want)
			}
		}
	})

	t.Run("a worktree with no directory is an error naming it", func(t *testing.T) {
		t.Parallel()

		if _, err := DobbyGeometry(prime, "no-such-beam"); err == nil || !strings.Contains(err.Error(), `"no-such-beam"`) {
			t.Errorf("DobbyGeometry(no-such-beam) = %v; want an error naming the worktree", err)
		}
	})
}
