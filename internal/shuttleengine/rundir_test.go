// rundir_test.go covers the run-dir lifecycle: default and configured root resolution, the run-state round-trip,
// strand lookup hits and misses, and the orphan sweep,
// which keeps young orphans, live-guid dirs and foreign folders and removes old orphans.

package shuttleengine

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/testkit/permkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRunDirRoot(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// A subpath of a worktree root: the default branch anchors at the anchor path, not the worktree root,
	// and the subpath makes that visible.
	defaultAnchor := filepath.Join(`C:\worktree`, "sub", "dir")
	// An OS-absolute RunDir must be returned verbatim, never re-joined against the anchor path.
	// t.TempDir() yields an absolute path on any host, so the row does not depend on one OS's notion of "absolute".
	abs := filepath.Join(t.TempDir(), "runs")

	tests := []struct {
		name       string
		runDir     string
		anchorPath string
		want       string
	}{
		{
			name:       "default uses dot-lym shuttle under the anchor path",
			anchorPath: defaultAnchor,
			want:       filepath.Join(defaultAnchor, lymdirs.DotLymDirName, "shuttle"),
		},
		{
			name:       "relative resolves against the anchor root",
			runDir:     "custom-runs",
			anchorPath: `C:\worktree`,
			want:       filepath.Join(`C:\worktree`, "custom-runs"),
		},
		{
			name:       "absolute is used verbatim",
			runDir:     abs,
			anchorPath: `C:\worktree`,
			want:       abs,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := runDirRoot(Config{RunDir: tt.runDir}, tt.anchorPath); got != tt.want {
				t.Errorf("runDirRoot() = %q, want %q", got, tt.want)
			}
		})
	}
}

//testtiming:keep pins that every RunState field survives save and load, and that an absent run.json reads as not found rather than as an error
func TestRunState_RoundTrip(t *testing.T) {
	tiergate.Require(t, 0)
	root := t.TempDir()
	runID, runDir, err := createRunDir(root)
	if err != nil {
		t.Fatalf("createRunDir() error: %v", err)
	}
	if runID == "" {
		t.Fatal("createRunDir() returned empty runID")
	}

	want := RunState{
		RunID:       runID,
		StrandGUID:  "strand-guid-1",
		SessionID:   "session-1",
		Interactive: true,
		OutputFiles: []string{filepath.Join(root, "out.md")},
		PromptPath:  filepath.Join(runDir, "prompt.md"),
		EventsPath:  filepath.Join(runDir, "events.jsonl"),
		CreatedAt:   time.Now().UTC().Format(time.RFC3339),
	}
	if err := saveRunState(runDir, want); err != nil {
		t.Fatalf("saveRunState() error: %v", err)
	}

	got, found, err := loadRunState(runDir)
	if err != nil {
		t.Fatalf("loadRunState() error: %v", err)
	}
	if !found {
		t.Fatal("loadRunState() found = false, want true")
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("loadRunState() = %+v, want %+v", got, want)
	}

	_, found, err = loadRunState(t.TempDir())
	if err != nil {
		t.Fatalf("loadRunState() error on an absent run.json: %v", err)
	}
	if found {
		t.Error("loadRunState() found = true, want false for absent run.json")
	}
}

func TestRunState_Relaunching(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	now := time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)
	bound := 10 * time.Minute
	tests := []struct {
		name          string
		relaunchingAt string
		wantWithin    bool
		wantPast      bool
	}{
		{"NoMark", "", false, false},
		{"MarkInsideTheBound", now.Add(-time.Minute).Format(time.RFC3339), true, false},
		{"MarkPastTheBound", now.Add(-time.Hour).Format(time.RFC3339), false, true},
		{"UnparsableMarkReadsPast", "not a time", false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			within, past := RunState{RelaunchingAt: tt.relaunchingAt}.relaunching(now, bound)
			if within != tt.wantWithin || past != tt.wantPast {
				t.Errorf("relaunching(%q) = (%v, %v); want (%v, %v)", tt.relaunchingAt, within, past, tt.wantWithin, tt.wantPast)
			}
		})
	}
}

// seedRun creates <root>/<id>/run.json with the given strand guid and returns the run directory path.
func seedRun(t *testing.T, root, id, strandGUID string) string {
	t.Helper()
	runDir := filepath.Join(root, id)
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatalf("mkdir run dir: %v", err)
	}
	if err := saveRunState(runDir, RunState{RunID: id, StrandGUID: strandGUID}); err != nil {
		t.Fatalf("saveRunState: %v", err)
	}
	return runDir
}

func TestFindRunByStrand(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		// seed creates the run dirs under root and returns the dir the lookup should hit, if any.
		seed       func(t *testing.T, root string) (wantDir string)
		strandGUID string
		// wantErrIn lists the fragments a miss error must name; empty means the lookup must hit.
		wantErrIn []string
		// wantErrNotIn is a fragment a miss error must not carry.
		wantErrNotIn string
	}{
		{
			name: "hit returns the run state and its directory",
			seed: func(t *testing.T, root string) string {
				seedRun(t, root, "run-a", "strand-a")
				return seedRun(t, root, "run-b", "strand-b")
			},
			strandGUID: "strand-b",
		},
		{
			// A clean scan must not hedge.
			// Every run.json was read, so "no run found" is the whole truth.
			// A could-not-be-read clause would make an ordinary miss read like possible corruption.
			name: "miss on a clean scan does not hedge",
			seed: func(t *testing.T, root string) string {
				seedRun(t, root, "run-a", "strand-a")
				return ""
			},
			strandGUID:   "does-not-exist",
			wantErrIn:    []string{"does-not-exist"},
			wantErrNotIn: "could not be read",
		},
		{
			// The directory of kept manifest copies holds no run.json, so it is skipped and never counted as unreadable.
			name: "a root holding only the manifests directory is a clean miss",
			seed: func(t *testing.T, root string) string {
				if err := os.MkdirAll(filepath.Join(root, manifestsDirName), 0o755); err != nil {
					t.Fatalf("mkdir manifests dir: %v", err)
				}
				return ""
			},
			strandGUID:   "does-not-exist",
			wantErrIn:    []string{"does-not-exist"},
			wantErrNotIn: "could not be read",
		},
		{
			// A truncated run.json is skipped so one damaged dir cannot abort the scan.
			// The resulting miss must say the scan was incomplete:
			// a bare miss reads as "not a shuttle strand", which sends an operator away from an agent that is still live in its pane.
			name: "miss names unreadable dirs",
			seed: func(t *testing.T, root string) string {
				seedRun(t, root, "run-a", "strand-a")
				damaged := seedRun(t, root, "run-damaged", "strand-damaged")
				if err := os.WriteFile(filepath.Join(damaged, runStateFileName), []byte(`{"strandGuid": "strand-dam`), 0o644); err != nil {
					t.Fatalf("truncate run.json: %v", err)
				}
				return ""
			},
			strandGUID: "strand-damaged",
			wantErrIn:  []string{"1 run directory", "could not be read", "still in its pane"},
		},
		{
			name: "a directory nothing shows to be made for a run does not count as unreadable",
			seed: func(t *testing.T, root string) string {
				// A directory where the lock file would be makes every load of a record there fail.
				if err := os.MkdirAll(filepath.Join(root, "foreign", runStateFileName+".lock"), 0o755); err != nil {
					t.Fatalf("mkdir foreign dir: %v", err)
				}
				return ""
			},
			strandGUID:   "does-not-exist",
			wantErrIn:    []string{"does-not-exist"},
			wantErrNotIn: "could not be read",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			wantDir := tt.seed(t, root)

			rs, dir, err := findRunByStrand(root, tt.strandGUID)
			if len(tt.wantErrIn) == 0 {
				if err != nil {
					t.Fatalf("findRunByStrand() error: %v", err)
				}
				if rs.StrandGUID != tt.strandGUID {
					t.Errorf("StrandGUID = %q, want %q", rs.StrandGUID, tt.strandGUID)
				}
				if dir != wantDir {
					t.Errorf("dir = %q, want %q", dir, wantDir)
				}
				return
			}
			if err == nil {
				t.Fatal("findRunByStrand() = nil error, want a miss")
			}
			for _, want := range tt.wantErrIn {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("findRunByStrand() error = %v; want it to name %q", err, want)
				}
			}
			if tt.wantErrNotIn != "" && strings.Contains(err.Error(), tt.wantErrNotIn) {
				t.Errorf("findRunByStrand() error = %v; want no %q clause", err, tt.wantErrNotIn)
			}
		})
	}
}

// setDirMTime backdates the modification time of dir by age relative to referenceNow.
// It simulates a run directory created age ago.
func setDirMTime(t *testing.T, dir string, referenceNow time.Time, age time.Duration) {
	t.Helper()
	mtime := referenceNow.Add(-age)
	if err := os.Chtimes(dir, mtime, mtime); err != nil {
		t.Fatalf("chtimes: %v", err)
	}
}

// newRunDir creates a run directory with no run.json under root, as a start does, and returns its path.
func newRunDir(t *testing.T, root string) string {
	t.Helper()
	_, runDir, err := createRunDir(root)
	if err != nil {
		t.Fatalf("createRunDir() error: %v", err)
	}
	return runDir
}

//testtiming:keep pins the age guard over orphans, a live strand guid keeping its dir, a run dir with no run.json being removed only when old, and a foreign folder being kept
func TestSweepOrphans_AgeGuardAndLiveGuid(t *testing.T) {
	tiergate.Require(t, 0)
	root := t.TempDir()
	now := time.Now()
	minAge := 90 * time.Second

	// A young dir with no run.json at all (unreadable state) must be kept.
	youngNoState := newRunDir(t, root)
	setDirMTime(t, youngNoState, now, 10*time.Second)

	// Same shape, but old: must be removed.
	oldNoState := newRunDir(t, root)
	setDirMTime(t, oldNoState, now, 10*time.Minute)

	// Old folders that no run made must be kept:
	// one with files of its own, and those whose run.json is another program's.
	var foreign []string
	for name, file := range map[string]struct{ name, content string }{
		"foreign-documents":     {"letter.txt", "dear reader"},
		"foreign-other-record":  {runStateFileName, `{"status": "ok"}`},
		"foreign-same-id-field": {runStateFileName, `{"runId": "foreign-same-id-field"}`},
		"foreign-not-json":      {runStateFileName, "plain text"},
	} {
		dir := filepath.Join(root, name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(filepath.Join(dir, file.name), []byte(file.content), 0o644); err != nil {
			t.Fatalf("write foreign file: %v", err)
		}
		setDirMTime(t, dir, now, 10*time.Minute)
		foreign = append(foreign, dir)
	}

	// A young orphan (StrandGUID not live, but the dir is younger than minAge) must survive the sweep.
	// It may be mid-startup.
	youngOrphan := seedRun(t, root, "young-orphan", "strand-gone")
	setDirMTime(t, youngOrphan, now, 10*time.Second)

	// An old orphan (older than minAge, StrandGUID not live) must be removed.
	oldOrphan := seedRun(t, root, "old-orphan", "strand-gone")
	setDirMTime(t, oldOrphan, now, 10*time.Minute)

	// A dir whose StrandGUID IS live must be kept regardless of age.
	liveDir := seedRun(t, root, "live-run", "strand-live")
	setDirMTime(t, liveDir, now, 10*time.Minute)

	// The directory of kept manifest copies holds no run.json and is old, yet it is no orphan.
	manifestsDir := filepath.Join(root, manifestsDirName)
	if err := os.MkdirAll(manifestsDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	// Of the files in it, the sweep removes only the old copies and their old lock files.
	const oldRunID, recentRunID = "0123456789abcdef0123456789abcdef", "fedcba9876543210fedcba9876543210"
	for name, age := range map[string]time.Duration{
		oldRunID + ".json":         40 * 24 * time.Hour,
		oldRunID + ".json.lock":    40 * 24 * time.Hour,
		recentRunID + ".json":      14 * 24 * time.Hour,
		recentRunID + ".json.lock": 14 * 24 * time.Hour,
		"foreign.json":             40 * 24 * time.Hour,
	} {
		path := filepath.Join(manifestsDir, name)
		if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
		setDirMTime(t, path, now, age)
	}
	setDirMTime(t, manifestsDir, now, 10*time.Minute)

	// A strandless record whose relaunching mark is inside the bound is kept, and one past it is swept like any orphan.
	bound := 5 * time.Minute
	seedRelaunching := func(id string, markedAt time.Time) string {
		runDir := filepath.Join(root, id)
		if err := os.MkdirAll(runDir, 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := saveRunState(runDir, RunState{RunID: id, StrandGUID: "strand-gone", RelaunchingAt: markedAt.Format(time.RFC3339)}); err != nil {
			t.Fatalf("saveRunState: %v", err)
		}
		setDirMTime(t, runDir, now, 10*time.Minute)
		return runDir
	}
	relaunchingWithin := seedRelaunching("relaunching-within", now.Add(-time.Minute))
	relaunchingPast := seedRelaunching("relaunching-past", now.Add(-time.Hour))

	// Of the old strandless runs that ended unfinished, the sweep keeps the one a stop recorded as interrupted.
	seedEnded := func(id, outcome string, interrupted bool) string {
		runDir := seedRun(t, root, id, "strand-gone")
		if err := saveRunState(runDir, RunState{RunID: id, StrandGUID: "strand-gone", SessionID: "session-1", Outcome: outcome, Interrupted: interrupted}); err != nil {
			t.Fatalf("saveRunState: %v", err)
		}
		setDirMTime(t, runDir, now, 10*time.Minute)
		return runDir
	}
	interrupted := seedEnded("interrupted-run", runOutcomeStopped, true)
	died := seedEnded("died-run", string(OutcomeDied), false)

	// Of two old dirs whose run.json does not decode, the one a strand's launch line names is kept.
	seedDamaged := func() string {
		runDir := newRunDir(t, root)
		if err := os.WriteFile(filepath.Join(runDir, runStateFileName), []byte(`{"strandGuid": "strand-da`), 0o644); err != nil {
			t.Fatalf("truncate run.json: %v", err)
		}
		setDirMTime(t, runDir, now, 10*time.Minute)
		return runDir
	}
	damagedNamed := seedDamaged()
	damagedEnded := seedDamaged()

	// A run.json that fails to read for another reason than its content is kept: here it is a directory.
	unread := newRunDir(t, root)
	if err := os.MkdirAll(filepath.Join(unread, runStateFileName), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	setDirMTime(t, unread, now, 10*time.Minute)

	strands := []reedengine.Strand{
		{GUID: "strand-live"},
		{GUID: "strand-damaged", Cmd: "claude --settings '" + filepath.Join(damagedNamed, "settings.json") + "'"},
	}
	removed, err := sweepOrphans(root, strands, minAge, now, bound, "")
	if err != nil {
		t.Fatalf("sweepOrphans() error: %v", err)
	}

	want := []string{damagedEnded, died, oldNoState, oldOrphan, relaunchingPast}
	slices.Sort(want)
	slices.Sort(removed)
	if !reflect.DeepEqual(removed, want) {
		t.Errorf("removed = %v, want %v", removed, want)
	}
	for _, dir := range foreign {
		if _, err := os.Stat(dir); err != nil {
			t.Errorf("foreign folder was removed, want kept: %v", err)
		}
	}
	for _, kept := range []string{damagedNamed, unread} {
		if _, err := os.Stat(kept); err != nil {
			t.Errorf("run dir with an unread record was removed, want kept: %v", err)
		}
	}
	if _, err := os.Stat(interrupted); err != nil {
		t.Errorf("interrupted run dir was removed, want kept: %v", err)
	}
	if _, err := os.Stat(relaunchingWithin); err != nil {
		t.Errorf("relaunching dir within its bound was removed, want kept: %v", err)
	}
	if _, err := os.Stat(youngOrphan); err != nil {
		t.Errorf("young orphan dir was removed, want kept: %v", err)
	}
	if _, err := os.Stat(liveDir); err != nil {
		t.Errorf("live-guid dir was removed, want kept: %v", err)
	}
	if _, err := os.Stat(oldOrphan); !os.IsNotExist(err) {
		t.Errorf("old orphan dir still exists, want removed")
	}
	if _, err := os.Stat(youngNoState); err != nil {
		t.Errorf("young no-state dir was removed, want kept: %v", err)
	}
	entries, err := os.ReadDir(manifestsDir)
	if err != nil {
		t.Fatalf("manifests dir was removed, want kept: %v", err)
	}
	var keptCopies []string
	for _, entry := range entries {
		keptCopies = append(keptCopies, entry.Name())
	}
	if want := []string{recentRunID + ".json", recentRunID + ".json.lock", "foreign.json"}; !slices.Equal(keptCopies, want) {
		t.Errorf("files left in the manifests dir = %v, want %v", keptCopies, want)
	}
}

func TestSweepOrphans_OneUndeletableDirDoesNotAbandonTheRest(t *testing.T) {
	// The sweep must not return on the first os.RemoveAll failure:
	// one undeletable directory would then stop every later sweep there, and orphan run dirs would pile up.
	tiergate.Require(t, 0)
	if os.Geteuid() == 0 {
		t.Skip("running as root: a read-only parent directory does not stop RemoveAll")
	}

	root := t.TempDir()
	// The undeletable directory sorts first, so os.ReadDir hands it back first.
	runDirs := []string{newRunDir(t, root), newRunDir(t, root)}
	slices.Sort(runDirs)
	stuck, sweepable := runDirs[0], runDirs[1]
	for _, dir := range []string{stuck, sweepable} {
		if err := os.MkdirAll(filepath.Join(dir, "child"), 0o755); err != nil {
			t.Fatalf("MkdirAll(%q) error = %v", dir, err)
		}
	}
	// A directory whose own write bit is cleared cannot have its child unlinked, so RemoveAll fails.
	permkit.Chmod(t, stuck, 0o500)

	// Neither dir carries a run.json, so both are orphans; both are old enough for the age guard.
	removed, err := sweepOrphans(root, nil, time.Minute, time.Now().Add(time.Hour), time.Minute, "")
	if err == nil {
		t.Error("sweepOrphans() error = nil; want the undeletable directory reported")
	}
	if len(removed) != 1 || removed[0] != sweepable {
		t.Errorf("sweepOrphans() removed = %v; want [%q] — one stuck directory must not abandon the rest of the sweep", removed, sweepable)
	}
	if _, statErr := os.Stat(sweepable); !os.IsNotExist(statErr) {
		t.Errorf("os.Stat(%q) = %v; want the sweepable orphan gone", sweepable, statErr)
	}
}

func TestPendingSend_RoundTrip(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	runDir := t.TempDir()
	if _, found, err := loadPendingSend(runDir); err != nil || found {
		t.Fatalf("loadPendingSend() on an absent file = found %v, error %v, want not found", found, err)
	}
	if err := clearPendingSend(runDir); err != nil {
		t.Fatalf("clearPendingSend() on an absent file error: %v", err)
	}

	want := pendingSend{Text: "run the suite", EventsOffset: 42}
	if err := savePendingSend(runDir, want); err != nil {
		t.Fatalf("savePendingSend() error: %v", err)
	}
	got, found, err := loadPendingSend(runDir)
	if err != nil || !found || got != want {
		t.Fatalf("loadPendingSend() = %+v, found %v, error %v, want %+v", got, found, err, want)
	}

	if err := clearPendingSend(runDir); err != nil {
		t.Fatalf("clearPendingSend() error: %v", err)
	}
	if _, found, _ := loadPendingSend(runDir); found {
		t.Error("loadPendingSend() found the record after clearPendingSend()")
	}

	if err := os.WriteFile(filepath.Join(runDir, pendingSendFileName), []byte("{not json"), 0o644); err != nil {
		t.Fatalf("write corrupt record: %v", err)
	}
	if _, _, err := loadPendingSend(runDir); err == nil {
		t.Error("loadPendingSend() on a corrupt file error = nil, want a decode error")
	}
}
